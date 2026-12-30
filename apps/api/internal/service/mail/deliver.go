package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-smtp"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// 收件状态：0 正常、1 已删除、2 垃圾（与 mail_message_recipients.status 一致）。
const (
	recipientStatusNormal = 0
)

// deliveryTarget 是邮件的一个投递目标用户。
type deliveryTarget struct {
	UserID int64
	// Folder 是收件人侧的文件夹。
	Folder string
	// Forwarded 标记这封信是因为收件人未知才转给管理员的。
	Forwarded bool
}

// receive 是 DATA 阶段的处理：读报文、解析、消毒、校验、解析收件人、落库。
func (s *MailService) receive(sess *session, r io.Reader) error {
	cfg := s.settings()
	if err := s.EnsureReceiving(); err != nil {
		return smtpError(550, err.Error())
	}

	maxBytes := int64(cfg.MaxMessageBytes)
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return smtpDataReadError(err)
	}
	if int64(len(raw)) > maxBytes {
		return smtpError(552, fmt.Sprintf("邮件超过大小上限 %d 字节", maxBytes))
	}

	parsed, err := parseMessage(raw)
	if err != nil {
		return smtpError(550, fmt.Sprintf("解析邮件失败: %v", err))
	}

	// 没有 From 头时用信封发件人兜底，界面上不能显示空发件人。
	fromAddress := parsed.FromAddress
	if fromAddress == "" {
		fromAddress = sess.from
	}

	spfPass, spfResult := checkSPF(sess.remoteIP, sess.from, sess.helo)
	dkimPass, dkimNote := checkDKIM(raw)
	// 发件人冒充自己的域却过不了 SPF 时，DKIM 结果不可信，一律按未通过记。
	if !spfPass && containsDomain(cfg.Domains, mailDomain(fromAddress)) {
		dkimPass = false
		dkimNote = "发件域名是本域但 SPF 未通过，DKIM 结果作废"
	}

	ctx := context.Background()
	targets, err := s.resolveRecipients(ctx, sess.recipients, spfPass, dkimPass, isAdvertisement(cfg, parsed))
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return smtpError(550, "没有可投递的收件人")
	}

	messageID, stored, err := s.storeMessage(ctx, parsed, fromAddress, raw, targets, spfPass, dkimPass)
	if err != nil {
		// 落库失败回临时错误，让对端重试；回成功等于邮件凭空消失。
		return smtpError(451, fmt.Sprintf("保存邮件失败: %v", err))
	}

	s.applyRules(ctx, stored, targets)
	s.logDelivery(sess, fromAddress, targets, spfResult, dkimNote, messageID, time.Since(sess.started))
	return nil
}

// resolveRecipients 把信封收件人解析成投递目标；未知收件人按垃圾过滤强度决定丢弃还是转交管理员。
// 广告邮件投到广告箱而不是收件箱。
func (s *MailService) resolveRecipients(ctx context.Context, recipients []string, spfPass, dkimPass, advertisement bool) ([]deliveryTarget, error) {
	cfg := s.settings()
	var targets []deliveryTarget
	var unknown []string

	for _, addr := range recipients {
		domain := mailDomain(addr)
		if !containsDomain(cfg.Domains, domain) {
			return nil, smtpError(550, fmt.Sprintf("收件域名 %q 不是本域的收信域名", domain))
		}
		user, err := s.db.MailboxOwner(ctx, localPart(addr))
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				return nil, smtpError(451, fmt.Sprintf("查收件人 %q 失败: %v", addr, err))
			}
			unknown = append(unknown, addr)
			continue
		}
		targets = append(targets, deliveryTarget{UserID: user.ID, Folder: deliveryFolder(advertisement)})
	}

	if len(unknown) == 0 {
		return dedupeDeliveryTargets(targets), nil
	}
	if shouldDropUnknown(cfg.SpamFilterLevel, spfPass, dkimPass) {
		return nil, smtpError(550, fmt.Sprintf("收件人 %s 未知，且 SPF/DKIM 校验未通过，按垃圾邮件丢弃",
			strings.Join(unknown, ", ")))
	}

	admins, err := s.adminUsers(ctx)
	if err != nil {
		return nil, smtpError(451, fmt.Sprintf("查管理员失败: %v", err))
	}
	if len(admins) == 0 {
		return nil, smtpError(550, fmt.Sprintf("%v：收件人 %s 未知，且找不到管理员可转交，拒收",
			faults.ErrMailDeliveryFailed, strings.Join(unknown, ", ")))
	}
	for _, admin := range admins {
		targets = append(targets, deliveryTarget{UserID: admin.ID, Folder: deliveryFolder(advertisement), Forwarded: true})
	}
	return dedupeDeliveryTargets(targets), nil
}

// deliveryFolder 广告邮件进广告箱，其余进收件箱。
func deliveryFolder(advertisement bool) string {
	if advertisement {
		return FolderAds
	}
	return FolderInbox
}

// shouldDropUnknown 按垃圾过滤强度判断未知收件人的邮件要不要丢。
func shouldDropUnknown(level int, spfPass, dkimPass bool) bool {
	switch level {
	case 1:
		return !spfPass && !dkimPass
	case 2:
		return !spfPass
	case 3:
		return !dkimPass
	default:
		return false
	}
}

// adminUsers 列启用中的管理员，用于把未知收件人的邮件转交出去。
func (s *MailService) adminUsers(ctx context.Context) ([]*domain.User, error) {
	const pageSize = 100
	var admins []*domain.User
	for page := 1; ; page++ {
		users, total, err := s.db.ListUsers(ctx, page, pageSize, "")
		if err != nil {
			return nil, fmt.Errorf("列用户: %w", err)
		}
		if len(users) > 0 {
			ids := make([]int64, 0, len(users))
			for _, u := range users {
				ids = append(ids, u.ID)
			}
			roles, err := s.db.RoleKeysForUsers(ctx, ids)
			if err != nil {
				return nil, fmt.Errorf("列用户角色: %w", err)
			}
			for i := range users {
				u := users[i]
				if u.Disabled {
					continue
				}
				if containsString(roles[u.ID], "admin") {
					admins = append(admins, &u)
				}
			}
		}
		if page*pageSize >= total {
			return admins, nil
		}
	}
}

// containsString 判断字符串是否在列表里。
func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// storeMessage 落库：邮件本体一行，每个收件人一行关联，随后写附件。
func (s *MailService) storeMessage(
	ctx context.Context,
	parsed *parsedMessage,
	fromAddress string,
	raw []byte,
	targets []deliveryTarget,
	spfPass, dkimPass bool,
) (int64, *domain.MailMessage, error) {
	msg := &domain.MailMessage{
		Direction:   0,
		Subject:     parsed.Subject,
		FromName:    parsed.FromName,
		FromAddress: fromAddress,
		ReplyTo:     parsed.ReplyTo,
		ToAddress:   parsed.To,
		CcAddress:   parsed.Cc,
		BccAddress:  parsed.Bcc,
		TextBody:    parsed.TextBody,
		HtmlBody:    sanitizeHTML(parsed.HtmlBody),
		SizeBytes:   int64(len(raw)),
		MessageID:   parsed.MessageID,
		SPFPass:     spfPass,
		DKIMPass:    dkimPass,
		ReceivedAt:  time.Now().Unix(),
	}
	recipients := make([]domain.MailRecipient, 0, len(targets))
	for _, t := range targets {
		recipients = append(recipients, domain.MailRecipient{
			UserID: t.UserID,
			Folder: t.Folder,
			Status: recipientStatusNormal,
		})
	}
	messageID, err := s.db.CreateMailMessage(ctx, msg, recipients)
	if err != nil {
		return 0, nil, fmt.Errorf("保存邮件: %w", err)
	}
	s.storeAttachments(ctx, messageID, parsed.Attachments, targets[0].UserID)
	return messageID, msg, nil
}

// storeAttachments 把附件转存到文件存储服务并登记引用。
// 附件写盘失败不判整封收信失败：邮件已经入库，附件缺失只少一行引用，日志里留痕。
func (s *MailService) storeAttachments(ctx context.Context, messageID int64, attachments []parsedAttachment, uploadedBy int64) {
	for _, a := range attachments {
		filename := safeFilename(a.Filename)
		file, err := s.files.Upload(ctx, filename, a.ContentType, bytes.NewReader(a.Data), int64(len(a.Data)), uploadedBy)
		if err != nil {
			s.logger.Error("写附件失败，该附件不随邮件入库", "message_id", messageID,
				"filename", filename, "err", err)
			continue
		}
		if _, err := s.db.CreateMailAttachment(ctx, &domain.MailAttachment{
			MessageID:   messageID,
			FileID:      file.ID,
			Filename:    filename,
			ContentType: a.ContentType,
			SizeBytes:   int64(len(a.Data)),
		}); err != nil {
			s.logger.Error("登记附件失败，该附件不随邮件入库", "message_id", messageID,
				"filename", filename, "err", err)
		}
	}
}

// safeFilename 把附件名里的路径分隔符换掉：文件名只是元数据，不能带路径。
func safeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "..", "_")
	if name == "" {
		return "attachment"
	}
	return name
}

// logDelivery 记一次收信结果：远端地址、发件人、收件人、校验结果、最终去向与耗时。
func (s *MailService) logDelivery(sess *session, fromAddress string, targets []deliveryTarget,
	spfResult, dkimNote string, messageID int64, elapsed time.Duration) {
	userIDs := make([]int64, 0, len(targets))
	forwarded := false
	for _, t := range targets {
		userIDs = append(userIDs, t.UserID)
		if t.Forwarded {
			forwarded = true
		}
	}
	destination := "落库"
	if forwarded {
		destination = "转交管理员"
	}
	s.logger.Info("收到邮件",
		"message_id", messageID,
		"remote", sess.remoteAddr,
		"from", fromAddress,
		"recipients", sess.recipients,
		"target_user_ids", userIDs,
		"spf", spfResult,
		"dkim", dkimNote,
		"destination", destination,
		"elapsed_ms", elapsed.Milliseconds())
}

// smtpError 造一个 SMTP 错误响应。
func smtpError(code int, message string) error {
	return &smtp.SMTPError{Code: code, Message: message}
}
