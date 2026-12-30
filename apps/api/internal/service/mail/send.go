package mail

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"mime"
	"strings"
	"time"

	"github.com/emersion/go-message"
	"github.com/emersion/go-msgauth/dkim"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// 投递结果：写信成功后告诉调用方这封信投递到了什么程度。
const (
	// deliverySent 表示全部收件人投递成功。
	deliverySent = "sent"
	// deliveryPartial 表示本地收件人已收到、外部收件人投递失败。
	deliveryPartial = "partial"
	// deliveryFailed 表示只有外部收件人且投递失败。
	deliveryFailed = "failed"
)

// 正文部件的 MIME 类型。
const (
	contentTypeTextPlain = "text/plain"
	contentTypeTextHTML  = "text/html"
	contentTypeOctet     = "application/octet-stream"
)

// SendResult 是一次写信的结果。
type SendResult struct {
	// MessageID 是发件人「已发送」里那封邮件的 ID；用户设置了不保留发件副本时为 nil。
	MessageID *int64
	// SentAt 是发信时间（unix 秒）。
	SentAt int64
	// Delivery 是投递结果：sent / partial / failed。
	Delivery string
}

// Compose 写信：校验请求、外发或本地投递、落库。
// 发件人固定取当前用户的邮箱地址，客户端不能自选。
func (s *MailService) Compose(ctx context.Context, user *domain.User, req ComposeRequest) (*SendResult, error) {
	cfg := s.settings()
	msg, err := s.prepareCompose(ctx, user, req)
	if err != nil {
		return nil, err
	}
	return s.dispatch(ctx, user, msg, cfg)
}

// dispatch 把一封写信请求跑完：拼报文、投外部收件人、落本地收件人与发件人副本。
func (s *MailService) dispatch(ctx context.Context, user *domain.User, msg *composeMessage,
	cfg config.MailServerConfig) (*SendResult, error) {
	settings, err := s.db.GetMailUserSettings(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("发信前读取用户 %d 的邮件设置: %w", user.ID, err)
	}
	sentAt := time.Now()
	messageID := newMessageID(mailDomain(msg.From))
	raw, err := buildMIMEMessage(msg, messageID, sentAt)
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > int64(cfg.MaxMessageBytes) {
		return nil, fmt.Errorf("%w: 邮件大小 %d 字节超过上限 %d 字节",
			faults.ErrInvalidUserInput, len(raw), cfg.MaxMessageBytes)
	}

	localTargets, external, err := s.splitRecipients(ctx, cfg, msg)
	if err != nil {
		return nil, err
	}

	var deliveryErr error
	if len(external) > 0 {
		signed, err := s.signOutgoing(cfg, raw, mailDomain(msg.From))
		if err != nil {
			return nil, err
		}
		raw = signed
		deliveryErr = s.deliver(ctx, cfg, msg.From, external, raw)
	}

	result := &SendResult{SentAt: sentAt.Unix(), Delivery: deliverySent}
	if deliveryErr != nil {
		if len(localTargets) > 0 {
			result.Delivery = deliveryPartial
		} else {
			result.Delivery = deliveryFailed
		}
	}

	// 不保留发件副本时成功与失败都不落：失败原因只存在于错误响应与运行日志。
	if settings.KeepSentCopy {
		storedID, err := s.storeSentMessage(ctx, user, msg, messageID, raw, result.SentAt, deliveryErr)
		if err != nil {
			return nil, err
		}
		result.MessageID = &storedID
	}

	if len(localTargets) > 0 {
		if err := s.storeLocalDelivery(ctx, msg, messageID, localTargets, sentAt.Unix()); err != nil {
			return nil, err
		}
	}

	if deliveryErr != nil {
		s.logger.Warn("外发投递失败",
			"from", msg.From,
			"external_recipients", external,
			"keep_sent_copy", settings.KeepSentCopy,
			"err", deliveryErr)
		return result, fmt.Errorf("%w: %w", faults.ErrMailDeliveryFailed, deliveryErr)
	}
	logArgs := []any{
		"from", msg.From,
		"recipients", msg.AllRecipients(),
		"local_recipients", len(localTargets),
		"external_recipients", len(external),
	}
	if result.MessageID != nil {
		logArgs = append(logArgs, "message_id", *result.MessageID)
	}
	s.logger.Info("邮件已发出", logArgs...)
	return result, nil
}

// splitRecipients 把收件人拆成本域收件人与外部收件人。
// 本域收件人直接落库，不出网；本域里没有对应邮箱的地址按无效收件人拒绝。
func (s *MailService) splitRecipients(ctx context.Context, cfg config.MailServerConfig,
	msg *composeMessage) ([]deliveryTarget, []string, error) {
	var local []deliveryTarget
	var external []string
	for _, addr := range msg.AllRecipients() {
		domain := mailDomain(addr)
		if !containsDomain(cfg.Domains, domain) {
			external = append(external, addr)
			continue
		}
		user, err := s.db.MailboxOwner(ctx, localPart(addr))
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				return nil, nil, fmt.Errorf("查收件人 %q 的邮箱归属: %w", addr, err)
			}
			return nil, nil, fmt.Errorf("%w: 收件人 %q 没有对应的邮箱账号", faults.ErrInvalidUserInput, addr)
		}
		local = append(local, deliveryTarget{UserID: user.ID, Folder: FolderInbox})
	}
	return dedupeDeliveryTargets(local), dedupeExternalAddresses(external), nil
}

// dedupeDeliveryTargets 按用户去重投递目标：同一个用户在一次投递里只能有一条收件人关联，
// 重复插入会撞 mail_message_recipients 的唯一约束，把整封邮件的落库打回。
// 同一地址同时出现在 To 与 Cc 是合法语义，去重后只留一条关联，收件人仍能看到这封信。
func dedupeDeliveryTargets(targets []deliveryTarget) []deliveryTarget {
	seen := make(map[int64]bool, len(targets))
	out := make([]deliveryTarget, 0, len(targets))
	for _, target := range targets {
		if seen[target.UserID] {
			continue
		}
		seen[target.UserID] = true
		out = append(out, target)
	}
	return out
}

// dedupeExternalAddresses 按地址去重站外收件人：重复地址不该让对端收到两封一样的信。
func dedupeExternalAddresses(addresses []string) []string {
	seen := make(map[string]bool, len(addresses))
	out := make([]string, 0, len(addresses))
	for _, addr := range addresses {
		key := strings.ToLower(strings.TrimSpace(addr))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, addr)
	}
	return out
}

// storeSentMessage 落发件人的「已发送」副本：direction=1、文件夹 sent。
// 投递失败也落库：失败原因写进 delivery_error，用户在「已发送」里能看到这封信没送到。
func (s *MailService) storeSentMessage(ctx context.Context, user *domain.User, msg *composeMessage,
	messageID string, raw []byte, sentAt int64, deliveryErr error) (int64, error) {
	deliveryError := ""
	if deliveryErr != nil {
		deliveryError = deliveryErr.Error()
	}
	record := &domain.MailMessage{
		Direction:     1,
		Subject:       msg.Subject,
		FromName:      msg.FromName,
		FromAddress:   msg.From,
		ReplyTo:       msg.ReplyTo,
		ToAddress:     msg.To,
		CcAddress:     msg.Cc,
		BccAddress:    msg.Bcc,
		TextBody:      msg.TextBody,
		HtmlBody:      msg.HtmlBody,
		SizeBytes:     int64(len(raw)),
		MessageID:     messageID,
		DeliveryError: deliveryError,
		SentAt:        sentAt,
	}
	recipients := []domain.MailRecipient{{UserID: user.ID, Folder: FolderSent, Status: recipientStatusNormal}}
	storedID, err := s.db.CreateMailMessage(ctx, record, recipients)
	if err != nil {
		return 0, fmt.Errorf("保存发件记录: %w", err)
	}
	if err := s.storeMessageAttachments(ctx, storedID, msg.Attachments); err != nil {
		return 0, err
	}
	return storedID, nil
}

// storeLocalDelivery 给本域收件人落一封收信记录：direction=0、收件箱。
// 密送名单不写进这封记录：收件人看不到别人的密送地址。
func (s *MailService) storeLocalDelivery(ctx context.Context, msg *composeMessage, messageID string,
	targets []deliveryTarget, sentAt int64) error {
	record := &domain.MailMessage{
		Direction:   0,
		Subject:     msg.Subject,
		FromName:    msg.FromName,
		FromAddress: msg.From,
		ReplyTo:     msg.ReplyTo,
		ToAddress:   msg.To,
		CcAddress:   msg.Cc,
		TextBody:    msg.TextBody,
		HtmlBody:    msg.HtmlBody,
		MessageID:   messageID,
		ReceivedAt:  sentAt,
	}
	recipients := make([]domain.MailRecipient, 0, len(targets))
	for _, t := range targets {
		recipients = append(recipients, domain.MailRecipient{
			UserID: t.UserID,
			Folder: t.Folder,
			Status: recipientStatusNormal,
		})
	}
	storedID, err := s.db.CreateMailMessage(ctx, record, recipients)
	if err != nil {
		return fmt.Errorf("保存本域收件记录: %w", err)
	}
	return s.storeMessageAttachments(ctx, storedID, msg.Attachments)
}

// storeMessageAttachments 登记邮件的附件引用；附件字节仍在文件存储服务里。
func (s *MailService) storeMessageAttachments(ctx context.Context, messageID int64,
	attachments []composeAttachment) error {
	for _, att := range attachments {
		if _, err := s.db.CreateMailAttachment(ctx, &domain.MailAttachment{
			MessageID:   messageID,
			FileID:      att.FileID,
			Filename:    att.Filename,
			ContentType: att.ContentType,
			SizeBytes:   int64(len(att.Data)),
		}); err != nil {
			return fmt.Errorf("登记邮件 %d 的附件 %q: %w", messageID, att.Filename, err)
		}
	}
	return nil
}

// signOutgoing 给外发报文加 DKIM 签名。
// 选择器与私钥同时为空时不签名（结果里说明未签名）；私钥配错时报错：
// 把「私钥解析不了」当成「没配私钥」悄悄发出去，邮件会以未签名状态送到对端。
func (s *MailService) signOutgoing(cfg config.MailServerConfig, raw []byte, domain string) ([]byte, error) {
	selector := strings.TrimSpace(cfg.DKIMSelector)
	privateKey := strings.TrimSpace(cfg.DKIMPrivateKey)
	if selector == "" || privateKey == "" {
		s.logger.Info("未配置 DKIM 选择器或私钥，这封邮件不签名", "domain", domain)
		return raw, nil
	}
	signer, err := parseDKIMPrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	var signed bytes.Buffer
	err = dkim.Sign(&signed, bytes.NewReader(raw), &dkim.SignOptions{
		Domain:     domain,
		Selector:   selector,
		Signer:     signer,
		Hash:       crypto.SHA256,
		HeaderKeys: []string{"From", "To", "Cc", "Reply-To", "Subject", "Date", "Message-ID"},
	})
	if err != nil {
		return nil, fmt.Errorf("DKIM 签名失败: %w", err)
	}
	return signed.Bytes(), nil
}

// parseDKIMPrivateKey 解析 DKIM 私钥：PEM 包裹的 PKCS#8 RSA 或 Ed25519 私钥。
func parseDKIMPrivateKey(privateKey string) (crypto.Signer, error) {
	block, _ := pem.Decode([]byte(privateKey))
	if block == nil {
		return nil, fmt.Errorf("%w: DKIM 私钥不是合法的 PEM 文本", faults.ErrMailServerMisconfigured)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: 解析 DKIM 私钥: %w", faults.ErrMailServerMisconfigured, err)
	}
	switch k := key.(type) {
	case *rsa.PrivateKey:
		return k, nil
	case ed25519.PrivateKey:
		return k, nil
	default:
		return nil, fmt.Errorf("%w: 不支持的 DKIM 私钥类型 %T", faults.ErrMailServerMisconfigured, key)
	}
}

// buildMIMEMessage 拼一封 MIME 报文：正文是 multipart/alternative（有附件时外层再套 multipart/mixed）。
func buildMIMEMessage(msg *composeMessage, messageID string, sentAt time.Time) ([]byte, error) {
	header := message.Header{}
	header.Set("From", formatFromHeader(msg.FromName, msg.From))
	header.Set("To", joinAddresses(msg.To))
	if len(msg.Cc) > 0 {
		header.Set("Cc", joinAddresses(msg.Cc))
	}
	if msg.ReplyTo != "" {
		header.Set("Reply-To", quotedAddress(msg.ReplyTo))
	}
	header.Set("Subject", encodeHeaderText(msg.Subject))
	header.Set("Date", sentAt.Format(time.RFC1123Z))
	header.Set("Message-ID", messageID)

	var buf bytes.Buffer
	hasText := msg.TextBody != ""
	hasHTML := msg.HtmlBody != ""

	switch {
	case len(msg.Attachments) == 0 && hasText && hasHTML:
		header.SetContentType("multipart/alternative", nil)
		w, err := message.CreateWriter(&buf, header)
		if err != nil {
			return nil, fmt.Errorf("建 MIME 报文: %w", err)
		}
		if err := writeTextPart(w, contentTypeTextPlain, msg.TextBody); err != nil {
			return nil, err
		}
		if err := writeTextPart(w, contentTypeTextHTML, msg.HtmlBody); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, fmt.Errorf("写 MIME 报文: %w", err)
		}
	case len(msg.Attachments) == 0:
		contentType, body := contentTypeTextPlain, msg.TextBody
		if !hasText {
			contentType, body = contentTypeTextHTML, msg.HtmlBody
		}
		header.SetContentType(contentType, map[string]string{"charset": "utf-8"})
		header.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err := message.CreateWriter(&buf, header)
		if err != nil {
			return nil, fmt.Errorf("建 MIME 报文: %w", err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return nil, fmt.Errorf("写 MIME 正文: %w", err)
		}
		if err := w.Close(); err != nil {
			return nil, fmt.Errorf("写 MIME 报文: %w", err)
		}
	default:
		header.SetContentType("multipart/mixed", nil)
		w, err := message.CreateWriter(&buf, header)
		if err != nil {
			return nil, fmt.Errorf("建 MIME 报文: %w", err)
		}
		if hasText && hasHTML {
			altHeader := message.Header{}
			altHeader.SetContentType("multipart/alternative", nil)
			alt, err := w.CreatePart(altHeader)
			if err != nil {
				return nil, fmt.Errorf("建 MIME 正文部件: %w", err)
			}
			if err := writeTextPart(alt, contentTypeTextPlain, msg.TextBody); err != nil {
				return nil, err
			}
			if err := writeTextPart(alt, contentTypeTextHTML, msg.HtmlBody); err != nil {
				return nil, err
			}
			if err := alt.Close(); err != nil {
				return nil, fmt.Errorf("写 MIME 正文部件: %w", err)
			}
		} else {
			contentType, body := contentTypeTextPlain, msg.TextBody
			if !hasText {
				contentType, body = contentTypeTextHTML, msg.HtmlBody
			}
			if err := writeTextPart(w, contentType, body); err != nil {
				return nil, err
			}
		}
		for _, att := range msg.Attachments {
			if err := writeAttachmentPart(w, att); err != nil {
				return nil, err
			}
		}
		if err := w.Close(); err != nil {
			return nil, fmt.Errorf("写 MIME 报文: %w", err)
		}
	}
	return normalizeCRLF(buf.Bytes()), nil
}

// formatFromHeader 拼 From 头：显示名 + 尖括号里的地址。
// 地址自己加引号：本地部分里带 @ 的账号名（LDAP 用邮箱登录）不加引号对方解析不出来。
func formatFromHeader(name, address string) string {
	addr := quotedAddress(address)
	if name == "" {
		return addr
	}
	return encodeHeaderText(name) + " <" + addr + ">"
}

// joinAddresses 把地址列表拼成头字段的值。
func joinAddresses(addresses []string) string {
	parts := make([]string, 0, len(addresses))
	for _, address := range addresses {
		parts = append(parts, quotedAddress(address))
	}
	return strings.Join(parts, ", ")
}

// writeTextPart 写一个正文部件。
func writeTextPart(w *message.Writer, contentType, body string) error {
	header := message.Header{}
	header.SetContentType(contentType, map[string]string{"charset": "utf-8"})
	header.Set("Content-Transfer-Encoding", "quoted-printable")
	part, err := w.CreatePart(header)
	if err != nil {
		return fmt.Errorf("建正文部件: %w", err)
	}
	if _, err := part.Write([]byte(body)); err != nil {
		return fmt.Errorf("写正文部件: %w", err)
	}
	if err := part.Close(); err != nil {
		return fmt.Errorf("写正文部件: %w", err)
	}
	return nil
}

// writeAttachmentPart 写一个附件部件。
func writeAttachmentPart(w *message.Writer, att composeAttachment) error {
	contentType := att.ContentType
	if contentType == "" {
		contentType = contentTypeOctet
	}
	header := message.Header{}
	header.SetContentType(contentType, nil)
	header.SetContentDisposition("attachment", map[string]string{"filename": att.Filename})
	header.Set("Content-Transfer-Encoding", "base64")
	part, err := w.CreatePart(header)
	if err != nil {
		return fmt.Errorf("建附件部件: %w", err)
	}
	if _, err := part.Write(att.Data); err != nil {
		return fmt.Errorf("写附件部件: %w", err)
	}
	if err := part.Close(); err != nil {
		return fmt.Errorf("写附件部件: %w", err)
	}
	return nil
}

// encodeHeaderText 把非 ASCII 的头字段值编码成 RFC 2047 的 encoded-word。
func encodeHeaderText(value string) string {
	if isASCII(value) {
		return value
	}
	return mime.BEncoding.Encode("utf-8", value)
}

// isASCII 判断字符串是否全是 ASCII 字符。
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 127 {
			return false
		}
	}
	return true
}

// normalizeCRLF 把报文里的换行统一成 CRLF：SMTP 传输要求 CRLF 行尾。
func normalizeCRLF(raw []byte) []byte {
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	return []byte(strings.ReplaceAll(normalized, "\n", "\r\n"))
}

// newMessageID 生成 RFC 5322 的 Message-ID。
func newMessageID(domain string) string {
	if domain == "" {
		domain = "localhost"
	}
	return "<" + rand.Text() + "@" + domain + ">"
}
