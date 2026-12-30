package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// IMAP 邮箱名与内部文件夹的映射：系统邮箱名大小写不敏感，自定义文件夹按用户文件夹 name 匹配。
const (
	imapMailboxInbox = "INBOX"
	imapMailboxSent  = "Sent"
	imapMailboxJunk  = "Junk"
	imapMailboxTrash = "Trash"
	imapMailboxAds   = "Ads"

	imapMailboxDelimiter rune = '/'

	// UID 取 mail_message_recipients.message_id（全局单调递增、不复用），
	// 因此 UIDVALIDITY 固定为 1，不会出现同一 UID 指向不同邮件的情况。
	imapUIDValidity uint32 = 1
)

// imapSystemMailbox 描述一个系统邮箱到内部文件夹的映射。
type imapSystemMailbox struct {
	Name   string
	Folder string
	Attrs  []imap.MailboxAttr
}

var imapSystemMailboxes = []imapSystemMailbox{
	{Name: imapMailboxInbox, Folder: FolderInbox, Attrs: []imap.MailboxAttr{imap.MailboxAttrHasNoChildren}},
	{Name: imapMailboxSent, Folder: FolderSent, Attrs: []imap.MailboxAttr{imap.MailboxAttrSent, imap.MailboxAttrHasNoChildren}},
	{Name: imapMailboxJunk, Folder: FolderJunk, Attrs: []imap.MailboxAttr{imap.MailboxAttrJunk, imap.MailboxAttrHasNoChildren}},
	{Name: imapMailboxTrash, Folder: FolderDeleted, Attrs: []imap.MailboxAttr{imap.MailboxAttrTrash, imap.MailboxAttrHasNoChildren}},
	{Name: imapMailboxAds, Folder: FolderAds, Attrs: []imap.MailboxAttr{imap.MailboxAttrHasNoChildren}},
}

// imapLogger 把 imapserver 的日志转给服务日志。
type imapLogger struct {
	logger *slog.Logger
}

func (l *imapLogger) Printf(format string, args ...interface{}) {
	l.logger.Warn(fmt.Sprintf(format, args...))
}

// startIMAP 起 IMAP 监听（隐式 TLS），返回停止函数；
// 端口为 0 或没有收信域名时返回 (nil, nil)。
func (s *MailService) startIMAP(cfg config.MailServerConfig, certs *tlsCertificate) (func(), error) {
	if cfg.IMAPPort == 0 || len(cfg.Domains) == 0 {
		return nil, nil
	}
	tlsConfig := certs.config()
	if tlsConfig == nil {
		return nil, fmt.Errorf("%w: IMAP 必须配置 tls_cert 与 tls_key", faults.ErrMailServerMisconfigured)
	}
	addr := fmt.Sprintf(":%d", cfg.IMAPPort)
	listener, err := tls.Listen("tcp", addr, tlsConfig)
	if err != nil {
		return nil, fmt.Errorf("监听 IMAP 端口 %s: %w", addr, err)
	}
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return newIMAPSession(s), nil, nil
		},
		Caps: imap.CapSet{
			imap.CapIMAP4rev1:  {},
			imap.CapUIDPlus:    {},
			imap.CapMove:       {},
			imap.CapNamespace:  {},
			imap.CapSpecialUse: {},
		},
		// 隐式 TLS 下 conn 是 *tls.Conn，imapserver 据此允许 LOGIN，无需 InsecureAuth。
		InsecureAuth: false,
		Logger:       &imapLogger{logger: s.logger},
	})
	go func() {
		if err := server.Serve(listener); err != nil {
			s.logger.Error("IMAP 服务退出", "addr", addr, "err", err)
		}
	}()
	s.logger.Info("IMAP 服务已启动", "addr", addr)
	stop := func() {
		if err := server.Close(); err != nil {
			s.logger.Error("关闭 IMAP 服务失败", "err", err)
		}
	}
	return stop, nil
}

// imapSession 是一次 IMAP 连接；命令由 imapserver 顺序处理，会话状态只在当前连接内有效。
type imapSession struct {
	service *MailService
	user    *domain.User

	selectedFolder string
	// readOnly 为 true 表示当前邮箱是用 EXAMINE 打开的，只允许读，不允许改状态。
	readOnly bool
	// deleted 是当前选中邮箱里标了 \Deleted 的 message_id；只在会话内有效。
	deleted map[int64]bool
	// unsubscribed 记录本会话退订过的邮箱名；未记录的邮箱默认已订阅（订阅不落库）。
	unsubscribed map[string]bool
}

var _ imapserver.SessionIMAP4rev2 = (*imapSession)(nil)

func newIMAPSession(service *MailService) *imapSession {
	return &imapSession{
		service:      service,
		deleted:      make(map[int64]bool),
		unsubscribed: make(map[string]bool),
	}
}

func (s *imapSession) Close() error {
	s.selectedFolder = ""
	s.readOnly = false
	s.deleted = make(map[int64]bool)
	return nil
}

func (s *imapSession) Login(username, password string) error {
	if s.user != nil {
		return imapCannot("该会话已经认证过")
	}
	if strings.TrimSpace(username) == "" {
		return imapserver.ErrAuthFailed
	}
	user, err := s.service.verifyClientLogin(context.Background(), username, password)
	if err != nil {
		// ErrLoginLocked 包裹 ErrInvalidCredentials，必须先判锁定：客户端要能看到「等一会」而不是「密码错」。
		if errors.Is(err, faults.ErrLoginLocked) {
			return imapNo(imap.ResponseCodeAlert, "账号因连续认证失败被暂时锁定，请稍后再试")
		}
		if errors.Is(err, faults.ErrInvalidCredentials) {
			return imapserver.ErrAuthFailed
		}
		s.service.logger.Error("IMAP 认证失败", "username", username, "err", err)
		return imapNo(imap.ResponseCodeUnavailable, "认证服务不可用")
	}
	s.user = user
	return nil
}

// resolvedMailbox 是把 IMAP 邮箱名解析成内部文件夹后的结果。
type resolvedMailbox struct {
	Folder string
	Name   string
	System bool
}

// systemFolderForName 按大小写不敏感匹配四个系统邮箱名。
func systemFolderForName(name string) (folder, canonical string, ok bool) {
	for _, m := range imapSystemMailboxes {
		if strings.EqualFold(name, m.Name) {
			return m.Folder, m.Name, true
		}
	}
	return "", "", false
}

func (s *imapSession) resolveMailbox(ctx context.Context, name string) (resolvedMailbox, error) {
	if folder, canonical, ok := systemFolderForName(name); ok {
		return resolvedMailbox{Folder: folder, Name: canonical, System: true}, nil
	}
	folders, err := s.service.db.ListMailFolders(ctx, s.user.ID)
	if err != nil {
		return resolvedMailbox{}, fmt.Errorf("列文件夹: %w", err)
	}
	for _, f := range folders {
		if strings.EqualFold(f.Name, name) {
			return resolvedMailbox{Folder: strconv.FormatInt(f.ID, 10), Name: f.Name}, nil
		}
	}
	return resolvedMailbox{}, imapNo(imap.ResponseCodeNonExistent, "邮箱不存在")
}

func (s *imapSession) Select(mailbox string, options *imap.SelectOptions) (*imap.SelectData, error) {
	ctx := context.Background()
	resolved, err := s.resolveMailbox(ctx, mailbox)
	if err != nil {
		return nil, err
	}
	recipients, err := s.service.db.ListMailRecipients(ctx, s.user.ID, resolved.Folder)
	if err != nil {
		return nil, fmt.Errorf("列邮箱 %q 的邮件: %w", resolved.Name, err)
	}
	s.selectedFolder = resolved.Folder
	s.readOnly = options != nil && options.ReadOnly
	s.deleted = make(map[int64]bool)
	permanentFlags := []imap.Flag{imap.FlagSeen}
	if s.readOnly {
		// 只读邮箱不允许设置永久标志：如实回报，客户端据此不再尝试 STORE。
		permanentFlags = nil
	}
	return &imap.SelectData{
		Flags:          []imap.Flag{imap.FlagSeen, imap.FlagDeleted},
		PermanentFlags: permanentFlags,
		NumMessages:    uint32(len(recipients)),
		UIDNext:        uidNextFor(recipients),
		UIDValidity:    imapUIDValidity,
	}, nil
}

// rejectIfReadOnly 在当前邮箱是 EXAMINE 打开的只读邮箱时拒绝改动其状态的命令。
// RFC 9051 §6.3.3：只读邮箱的永久状态（含每用户状态）不允许改变。
func (s *imapSession) rejectIfReadOnly(command string) error {
	if !s.readOnly {
		return nil
	}
	return imapCannot(fmt.Sprintf("邮箱是只读的（EXAMINE 打开），不能执行 %s", command))
}

func (s *imapSession) Unselect() error {
	s.selectedFolder = ""
	s.readOnly = false
	s.deleted = make(map[int64]bool)
	return nil
}

func (s *imapSession) Create(mailbox string, _ *imap.CreateOptions) error {
	name := strings.TrimSpace(mailbox)
	if isReservedMailboxName(name) {
		return imapCannot(fmt.Sprintf("邮箱名 %q 是系统邮箱保留名", name))
	}
	ctx := context.Background()
	_, err := s.service.CreateFolder(ctx, s.user.ID, name, 0)
	return mapMailFolderError(err)
}

func (s *imapSession) Delete(mailbox string) error {
	ctx := context.Background()
	resolved, err := s.resolveMailbox(ctx, mailbox)
	if err != nil {
		return err
	}
	if resolved.System {
		return imapCannot(fmt.Sprintf("系统邮箱 %q 不能删除", resolved.Name))
	}
	if resolved.Folder == s.selectedFolder {
		return imapCannot("不能删除当前选中的邮箱")
	}
	folderID, err := parseFolderID(resolved)
	if err != nil {
		return err
	}
	return mapMailFolderError(s.service.DeleteFolder(ctx, s.user.ID, folderID))
}

func (s *imapSession) Rename(mailbox, newName string) error {
	ctx := context.Background()
	resolved, err := s.resolveMailbox(ctx, mailbox)
	if err != nil {
		return err
	}
	if resolved.System {
		return imapCannot(fmt.Sprintf("系统邮箱 %q 不能改名", resolved.Name))
	}
	newName = strings.TrimSpace(newName)
	if isReservedMailboxName(newName) {
		return imapCannot(fmt.Sprintf("邮箱名 %q 是系统邮箱保留名", newName))
	}
	folderID, err := parseFolderID(resolved)
	if err != nil {
		return err
	}
	_, err = s.service.RenameFolder(ctx, s.user.ID, folderID, newName)
	return mapMailFolderError(err)
}

func (s *imapSession) Subscribe(mailbox string) error {
	resolved, err := s.resolveMailbox(context.Background(), mailbox)
	if err != nil {
		return err
	}
	delete(s.unsubscribed, resolved.Name)
	return nil
}

func (s *imapSession) Unsubscribe(mailbox string) error {
	resolved, err := s.resolveMailbox(context.Background(), mailbox)
	if err != nil {
		return err
	}
	s.unsubscribed[resolved.Name] = true
	return nil
}

// imapMailboxEntry 是 LIST 输出的一行邮箱。
type imapMailboxEntry struct {
	Name   string
	Folder string
	Attrs  []imap.MailboxAttr
}

func (s *imapSession) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	if len(patterns) == 0 {
		return w.WriteList(&imap.ListData{
			Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect},
			Delim: imapMailboxDelimiter,
		})
	}
	ctx := context.Background()
	entries, err := s.listMailboxEntries(ctx)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if options != nil && options.SelectSubscribed && s.unsubscribed[entry.Name] {
			continue
		}
		if !matchesAnyPattern(entry.Name, ref, patterns) {
			continue
		}
		data := &imap.ListData{Attrs: entry.Attrs, Delim: imapMailboxDelimiter, Mailbox: entry.Name}
		if options != nil && options.ReturnStatus != nil {
			status, err := s.statusForFolder(ctx, entry.Folder, entry.Name, options.ReturnStatus)
			if err != nil {
				return err
			}
			data.Status = status
		}
		if err := w.WriteList(data); err != nil {
			return err
		}
	}
	return nil
}

func (s *imapSession) listMailboxEntries(ctx context.Context) ([]imapMailboxEntry, error) {
	entries := make([]imapMailboxEntry, 0, len(imapSystemMailboxes))
	for _, m := range imapSystemMailboxes {
		entries = append(entries, imapMailboxEntry{Name: m.Name, Folder: m.Folder, Attrs: m.Attrs})
	}
	folders, err := s.service.db.ListMailFolders(ctx, s.user.ID)
	if err != nil {
		return nil, fmt.Errorf("列文件夹: %w", err)
	}
	for _, f := range folders {
		entries = append(entries, imapMailboxEntry{
			Name:   f.Name,
			Folder: strconv.FormatInt(f.ID, 10),
			Attrs:  []imap.MailboxAttr{imap.MailboxAttrHasNoChildren},
		})
	}
	return entries, nil
}

func matchesAnyPattern(name, ref string, patterns []string) bool {
	for _, pattern := range patterns {
		if imapserver.MatchList(name, imapMailboxDelimiter, ref, pattern) {
			return true
		}
	}
	return false
}

func (s *imapSession) Status(mailbox string, options *imap.StatusOptions) (*imap.StatusData, error) {
	ctx := context.Background()
	resolved, err := s.resolveMailbox(ctx, mailbox)
	if err != nil {
		return nil, err
	}
	return s.statusForFolder(ctx, resolved.Folder, resolved.Name, options)
}

func (s *imapSession) statusForFolder(ctx context.Context, folder, canonical string, options *imap.StatusOptions) (*imap.StatusData, error) {
	recipients, err := s.service.db.ListMailRecipients(ctx, s.user.ID, folder)
	if err != nil {
		return nil, fmt.Errorf("列邮箱 %q 的邮件: %w", canonical, err)
	}
	data := &imap.StatusData{Mailbox: canonical, UIDValidity: imapUIDValidity}
	if options.NumMessages {
		num := uint32(len(recipients))
		data.NumMessages = &num
	}
	if options.UIDNext {
		data.UIDNext = uidNextFor(recipients)
	}
	if options.NumUnseen {
		var unseen uint32
		for _, r := range recipients {
			if !r.IsRead {
				unseen++
			}
		}
		data.NumUnseen = &unseen
	}
	if options.NumDeleted {
		var deleted uint32
		data.NumDeleted = &deleted
	}
	if options.Size {
		size, err := s.totalSize(ctx, recipients)
		if err != nil {
			return nil, err
		}
		data.Size = &size
	}
	return data, nil
}

func (s *imapSession) totalSize(ctx context.Context, recipients []domain.MailRecipient) (int64, error) {
	var total int64
	for _, r := range recipients {
		msg, _, err := s.service.db.GetMailMessage(ctx, s.user.ID, r.MessageID)
		if err != nil {
			return 0, fmt.Errorf("取邮件 %d 的大小: %w", r.MessageID, err)
		}
		total += msg.SizeBytes
	}
	return total, nil
}

func (s *imapSession) Append(mailbox string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	ctx := context.Background()
	resolved, err := s.resolveMailbox(ctx, mailbox)
	if err != nil {
		return nil, err
	}
	// APPEND 是认证态命令，往别的邮箱追加不涉及只读约束；但往当前用 EXAMINE 打开的
	// 只读邮箱追加就是改它的状态，必须拒绝。
	if s.readOnly && resolved.Folder == s.selectedFolder {
		return nil, imapCannot("邮箱是只读的（EXAMINE 打开），不能执行 APPEND")
	}
	seen := false
	if options != nil {
		for _, flag := range options.Flags {
			if strings.EqualFold(string(flag), string(imap.FlagSeen)) {
				seen = true
				continue
			}
			return nil, imapCannot(fmt.Sprintf("不支持的邮件标志 %q", flag))
		}
	}
	cfg := s.service.settings()
	maxBytes := int64(cfg.MaxMessageBytes)
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读 APPEND 报文: %w", err)
	}
	if int64(len(raw)) > maxBytes {
		return nil, imapNo(imap.ResponseCodeTooBig, fmt.Sprintf("邮件超过大小上限 %d 字节", maxBytes))
	}
	parsed, err := parseMessage(raw)
	if err != nil {
		return nil, imapNo(imap.ResponseCodeParse, fmt.Sprintf("解析邮件失败: %v", err))
	}
	attachments, err := s.uploadAppendAttachments(ctx, parsed.Attachments)
	if err != nil {
		return nil, err
	}

	stamp := time.Now()
	if options != nil && !options.Time.IsZero() {
		stamp = options.Time
	}
	direction := 0
	var receivedAt, sentAt int64
	if resolved.Folder == FolderSent {
		direction = 1
		sentAt = stamp.Unix()
	} else {
		receivedAt = stamp.Unix()
	}
	record := &domain.MailMessage{
		Direction:   direction,
		Subject:     parsed.Subject,
		FromName:    parsed.FromName,
		FromAddress: parsed.FromAddress,
		ReplyTo:     parsed.ReplyTo,
		ToAddress:   parsed.To,
		CcAddress:   parsed.Cc,
		BccAddress:  parsed.Bcc,
		TextBody:    parsed.TextBody,
		HtmlBody:    sanitizeHTML(parsed.HtmlBody),
		SizeBytes:   int64(len(raw)),
		MessageID:   parsed.MessageID,
		ReceivedAt:  receivedAt,
		SentAt:      sentAt,
	}
	recipients := []domain.MailRecipient{{
		UserID: s.user.ID,
		Folder: resolved.Folder,
		IsRead: seen,
		Status: recipientStatusForFolder(resolved.Folder),
	}}
	messageID, err := s.service.db.CreateMailMessage(ctx, record, recipients)
	if err != nil {
		return nil, fmt.Errorf("保存 APPEND 邮件到 %q: %w", resolved.Name, err)
	}
	for _, att := range attachments {
		if _, err := s.service.db.CreateMailAttachment(ctx, &domain.MailAttachment{
			MessageID:   messageID,
			FileID:      att.FileID,
			Filename:    att.Filename,
			ContentType: att.ContentType,
			SizeBytes:   att.SizeBytes,
		}); err != nil {
			return nil, fmt.Errorf("登记 APPEND 邮件 %d 的附件 %q: %w", messageID, att.Filename, err)
		}
	}
	return &imap.AppendData{UID: imap.UID(messageID), UIDValidity: imapUIDValidity}, nil
}

// uploadedAttachment 是已经写进文件存储、等待登记引用的附件。
type uploadedAttachment struct {
	FileID      int64
	Filename    string
	ContentType string
	SizeBytes   int64
}

// uploadAppendAttachments 把 APPEND 报文里的附件逐个写进文件存储；任一步失败都让 APPEND 失败。
func (s *imapSession) uploadAppendAttachments(ctx context.Context, attachments []parsedAttachment) ([]uploadedAttachment, error) {
	out := make([]uploadedAttachment, 0, len(attachments))
	for _, att := range attachments {
		filename := safeFilename(att.Filename)
		file, err := s.service.files.Upload(ctx, filename, att.ContentType,
			bytes.NewReader(att.Data), int64(len(att.Data)), s.user.ID)
		if err != nil {
			return nil, fmt.Errorf("保存附件 %q: %w", filename, err)
		}
		out = append(out, uploadedAttachment{
			FileID:      file.ID,
			Filename:    filename,
			ContentType: att.ContentType,
			SizeBytes:   int64(len(att.Data)),
		})
	}
	return out, nil
}

func (s *imapSession) Copy(numSet imap.NumSet, dest string) (*imap.CopyData, error) {
	// COPY 会在源邮箱里清掉 \Deleted 标志，等于改了只读邮箱的每用户状态。
	if err := s.rejectIfReadOnly("COPY"); err != nil {
		return nil, err
	}
	ctx := context.Background()
	resolvedDest, err := s.resolveMailbox(ctx, dest)
	if err != nil {
		return nil, err
	}
	if resolvedDest.Folder == s.selectedFolder {
		return nil, imapCannot("源邮箱与目标邮箱相同")
	}
	recipients, err := s.selectedRecipients(ctx)
	if err != nil {
		return nil, err
	}
	normalized, err := normalizeNumSet(numSet, uint32(len(recipients)), maxUID(recipients))
	if err != nil {
		return nil, err
	}
	var sourceUIDs, destUIDs imap.UIDSet
	for i, r := range recipients {
		if !numSetContains(normalized, uint32(i+1), imap.UID(r.MessageID)) {
			continue
		}
		newID, err := s.copyMessageToFolder(ctx, r.MessageID, resolvedDest.Folder)
		if err != nil {
			return nil, err
		}
		sourceUIDs.AddNum(imap.UID(r.MessageID))
		destUIDs.AddNum(imap.UID(newID))
	}
	if len(sourceUIDs) == 0 {
		return nil, nil
	}
	return &imap.CopyData{
		UIDValidity: imapUIDValidity,
		SourceUIDs:  sourceUIDs,
		DestUIDs:    destUIDs,
	}, nil
}

// copyMessageToFolder 复制邮件本体与附件引用到目标文件夹，返回新邮件 ID。
func (s *imapSession) copyMessageToFolder(ctx context.Context, messageID int64, destFolder string) (int64, error) {
	msg, recipient, err := s.service.db.GetMailMessage(ctx, s.user.ID, messageID)
	if err != nil {
		return 0, fmt.Errorf("取邮件 %d: %w", messageID, err)
	}
	attachments, err := s.service.db.ListMailAttachments(ctx, messageID)
	if err != nil {
		return 0, err
	}
	record := &domain.MailMessage{
		Direction:     msg.Direction,
		Subject:       msg.Subject,
		FromName:      msg.FromName,
		FromAddress:   msg.FromAddress,
		ReplyTo:       msg.ReplyTo,
		ToAddress:     msg.ToAddress,
		CcAddress:     msg.CcAddress,
		BccAddress:    msg.BccAddress,
		TextBody:      msg.TextBody,
		HtmlBody:      msg.HtmlBody,
		SizeBytes:     msg.SizeBytes,
		MessageID:     msg.MessageID,
		SPFPass:       msg.SPFPass,
		DKIMPass:      msg.DKIMPass,
		DeliveryError: msg.DeliveryError,
		ReceivedAt:    msg.ReceivedAt,
		SentAt:        msg.SentAt,
	}
	recipients := []domain.MailRecipient{{
		UserID: s.user.ID,
		Folder: destFolder,
		IsRead: recipient.IsRead,
		Status: recipientStatusForFolder(destFolder),
	}}
	newID, err := s.service.db.CreateMailMessage(ctx, record, recipients)
	if err != nil {
		return 0, fmt.Errorf("复制邮件 %d: %w", messageID, err)
	}
	for _, att := range attachments {
		if _, err := s.service.db.CreateMailAttachment(ctx, &domain.MailAttachment{
			MessageID:   newID,
			FileID:      att.FileID,
			Filename:    att.Filename,
			ContentType: att.ContentType,
			SizeBytes:   att.SizeBytes,
		}); err != nil {
			return 0, fmt.Errorf("复制邮件 %d 的附件 %q: %w", messageID, att.Filename, err)
		}
	}
	return newID, nil
}

func (s *imapSession) Move(w *imapserver.MoveWriter, numSet imap.NumSet, dest string) error {
	// MOVE 要把邮件从只读邮箱里移除，必须拒绝。
	if err := s.rejectIfReadOnly("MOVE"); err != nil {
		return err
	}
	ctx := context.Background()
	resolvedDest, err := s.resolveMailbox(ctx, dest)
	if err != nil {
		return err
	}
	if resolvedDest.Folder == s.selectedFolder {
		return imapCannot("源邮箱与目标邮箱相同")
	}
	recipients, err := s.selectedRecipients(ctx)
	if err != nil {
		return err
	}
	normalized, err := normalizeNumSet(numSet, uint32(len(recipients)), maxUID(recipients))
	if err != nil {
		return err
	}
	var sourceUIDs, destUIDs imap.UIDSet
	var expungeSeqNums []uint32
	removedBefore := uint32(0)
	for i, r := range recipients {
		seqNum := uint32(i + 1)
		if !numSetContains(normalized, seqNum, imap.UID(r.MessageID)) {
			continue
		}
		if err := s.service.Move(ctx, s.user.ID, r.MessageID, resolvedDest.Folder); err != nil {
			return err
		}
		delete(s.deleted, r.MessageID)
		sourceUIDs.AddNum(imap.UID(r.MessageID))
		// UID 就是 message_id，改收件关联的文件夹不改变它，所以目标 UID 与源 UID 相同。
		destUIDs.AddNum(imap.UID(r.MessageID))
		expungeSeqNums = append(expungeSeqNums, seqNum-removedBefore)
		removedBefore++
	}
	if len(expungeSeqNums) == 0 {
		return nil
	}
	if err := w.WriteCopyData(&imap.CopyData{
		UIDValidity: imapUIDValidity,
		SourceUIDs:  sourceUIDs,
		DestUIDs:    destUIDs,
	}); err != nil {
		return err
	}
	for _, seqNum := range expungeSeqNums {
		if err := w.WriteExpunge(seqNum); err != nil {
			return err
		}
	}
	return nil
}

func (s *imapSession) Namespace() (*imap.NamespaceData, error) {
	return &imap.NamespaceData{
		Personal: []imap.NamespaceDescriptor{{Delim: imapMailboxDelimiter}},
	}, nil
}

func (s *imapSession) Poll(*imapserver.UpdateWriter, bool) error {
	return nil
}

func (s *imapSession) Idle(_ *imapserver.UpdateWriter, stop <-chan struct{}) error {
	<-stop
	return nil
}

func (s *imapSession) selectedRecipients(ctx context.Context) ([]domain.MailRecipient, error) {
	if s.selectedFolder == "" {
		return nil, imapCannot("没有选中的邮箱")
	}
	recipients, err := s.service.db.ListMailRecipients(ctx, s.user.ID, s.selectedFolder)
	if err != nil {
		return nil, fmt.Errorf("列选中邮箱的邮件: %w", err)
	}
	return recipients, nil
}

// uidNextFor 预测下一个 UID：UID 取 message_id，按升序排列，最后一条 +1 即下一条的起点。
func uidNextFor(recipients []domain.MailRecipient) imap.UID {
	if len(recipients) == 0 {
		return 1
	}
	return imap.UID(recipients[len(recipients)-1].MessageID + 1)
}

func maxUID(recipients []domain.MailRecipient) imap.UID {
	if len(recipients) == 0 {
		return 0
	}
	return imap.UID(recipients[len(recipients)-1].MessageID)
}

func parseFolderID(resolved resolvedMailbox) (int64, error) {
	id, err := strconv.ParseInt(resolved.Folder, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("文件夹 %q 的 ID 无法解析: %w", resolved.Name, err)
	}
	return id, nil
}

func recipientStatusForFolder(folder string) int {
	switch folder {
	case FolderJunk:
		return store.MailRecipientStatusJunk
	case FolderDeleted:
		return store.MailRecipientStatusDeleted
	default:
		return store.MailRecipientStatusNormal
	}
}

func mapMailFolderError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, faults.ErrMailFolderInvalid) {
		if errors.Is(err, store.ErrMailFolderNameTaken) {
			return imapNo(imap.ResponseCodeAlreadyExists, err.Error())
		}
		return imapCannot(err.Error())
	}
	if errors.Is(err, faults.ErrMailFolderNotFound) {
		return imapNo(imap.ResponseCodeNonExistent, err.Error())
	}
	return err
}

func imapCannot(text string) error {
	return imapNo(imap.ResponseCodeCannot, text)
}

func imapNo(code imap.ResponseCode, text string) error {
	return &imap.Error{Type: imap.StatusResponseTypeNo, Code: code, Text: text}
}

func normalizeNumSet(numSet imap.NumSet, maxSeq uint32, maxUID imap.UID) (imap.NumSet, error) {
	switch set := numSet.(type) {
	case imap.SeqSet:
		return normalizeSeqSet(set, maxSeq), nil
	case imap.UIDSet:
		if imap.IsSearchRes(set) {
			return nil, imapCannot("不支持 SEARCHRES")
		}
		return normalizeUIDSet(set, maxUID), nil
	default:
		return nil, fmt.Errorf("未知的数字集合类型 %T", numSet)
	}
}

func normalizeSeqSet(set imap.SeqSet, max uint32) imap.SeqSet {
	out := make(imap.SeqSet, len(set))
	copy(out, set)
	for i := range out {
		out[i].Start = resolveDynamicNum(out[i].Start, max)
		out[i].Stop = resolveDynamicNum(out[i].Stop, max)
		if out[i].Start > out[i].Stop {
			out[i].Start, out[i].Stop = out[i].Stop, out[i].Start
		}
	}
	return out
}

func normalizeUIDSet(set imap.UIDSet, max imap.UID) imap.UIDSet {
	out := make(imap.UIDSet, len(set))
	copy(out, set)
	for i := range out {
		start := resolveDynamicNum(uint32(out[i].Start), uint32(max))
		stop := resolveDynamicNum(uint32(out[i].Stop), uint32(max))
		if start > stop {
			start, stop = stop, start
		}
		out[i].Start = imap.UID(start)
		out[i].Stop = imap.UID(stop)
	}
	return out
}

// resolveDynamicNum 把 IMAP 数字集合里的 0（线上是 "*"）解析成邮箱里的最大值。
func resolveDynamicNum(num, max uint32) uint32 {
	if num == 0 {
		return max
	}
	return num
}

func numSetContains(set imap.NumSet, seqNum uint32, uid imap.UID) bool {
	switch set := set.(type) {
	case imap.SeqSet:
		return set.Contains(seqNum)
	case imap.UIDSet:
		return set.Contains(uid)
	default:
		return false
	}
}
