// Package mail 是邮件服务域的服务层：SMTP 收信（含 SPF/DKIM 校验与落库）与邮箱读写。
package mail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"

	"github.com/emersion/go-smtp"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	serviceauth "github.com/lau6code/lc-mail/apps/api/internal/service/auth"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	servicefile "github.com/lau6code/lc-mail/apps/api/internal/service/file"
	servicetoken "github.com/lau6code/lc-mail/apps/api/internal/service/token"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// MailService 是邮件服务域的服务层：对外提供邮箱读写，对内驱动 SMTP 收信与外发。
type MailService struct {
	db    *store.DB
	files *servicefile.FileService
	auth  *serviceauth.AuthService
	// tokens 可为 nil：此时令牌当口令的客户端登录直接报认证服务不可用，不会悄悄退回只认口令。
	tokens *servicetoken.UserTokenService
	// guard 是登录失败退避/锁定，与认证服务共用同一份计数键（裸用户名）。
	guard  *serviceauth.LoginGuard
	logger *slog.Logger
	// snapshot 返回当前设置快照：收信参数每次现取，改设置对下一封信立即生效。
	snapshot func() *config.Config

	mu     sync.Mutex
	server *smtp.Server
	// tlsCert 是对外的 TLS 端口共用的证书：续签换新后只换这一处，各端口一起生效。
	tlsCert *tlsCertificate
	// submissionServer 是提交端口的监听器：已认证的发信客户端用它把信交给本实例。
	submissionServer *smtp.Server
	// smtpsServer 是 SMTPS 提交端口的监听器：与提交端口同一套认证与发信链路，差别只在连接一开始就是 TLS。
	smtpsServer *smtp.Server
	// stopPOP3 / stopPOP3S / stopIMAP 是客户端访问端口的停止函数；未监听时为 nil。
	stopPOP3  func()
	stopPOP3S func()
	stopIMAP  func()

	startOnce sync.Once
	stopOnce  sync.Once
}

type MailServiceOptions struct {
	DB *store.DB
	// Files 是文件存储服务：附件字节存它那儿，邮件表只留引用。
	Files *servicefile.FileService
	// Auth 是认证服务：客户端端口的账号口令校验走它（本地口令 + LDAP）。
	Auth *serviceauth.AuthService
	// Tokens 与 Guard 支撑「读写个人令牌当邮件客户端口令」；Tokens 缺了令牌登录必失败，Guard 缺了不做锁定。
	Tokens *servicetoken.UserTokenService
	Guard  *serviceauth.LoginGuard
	// Snapshot 返回当前设置快照，不能为空：收信开关、域名与限额都从它读。
	Snapshot func() *config.Config
	Logger   *slog.Logger
}

func NewMailService(o MailServiceOptions) (*MailService, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("邮件服务必须有数据库句柄")
	}
	if o.Files == nil {
		return nil, fmt.Errorf("邮件服务必须有文件存储服务：附件走文件存储，邮件表只存引用")
	}
	if o.Auth == nil {
		return nil, fmt.Errorf("邮件服务必须有认证服务：提交端口靠它校验账号口令")
	}
	if o.Snapshot == nil {
		return nil, fmt.Errorf("邮件服务必须有设置快照读取函数")
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &MailService{
		db:       o.DB,
		files:    o.Files,
		auth:     o.Auth,
		tokens:   o.Tokens,
		guard:    o.Guard,
		logger:   logger,
		snapshot: o.Snapshot,
	}, nil
}

// settings 返回当前收信设置。
func (s *MailService) settings() config.MailServerConfig {
	return s.snapshot().MailServer
}

// backend 造 go-smtp 后端。
func (s *MailService) backend() *backend {
	return &backend{service: s}
}

// Start 起 SMTP 监听。端口占用或监听失败必须报错：静默不收信等于邮件凭空消失。
// 未启用或未配域名时不监听，这是正常状态不是故障。
func (s *MailService) Start(ctx context.Context) error {
	var err error
	s.startOnce.Do(func() {
		err = s.start(ctx)
	})
	return err
}

func (s *MailService) start(ctx context.Context) error {
	cfg := s.settings()
	if len(cfg.Domains) == 0 {
		s.logger.Info("未配置收信域名，不监听收信端口")
		return nil
	}
	for _, d := range cfg.Domains {
		if err := validateDomain(d); err != nil {
			return fmt.Errorf("%w: 收信域名 %q 非法: %w", faults.ErrMailServerMisconfigured, d, err)
		}
	}
	addr := fmt.Sprintf(":%d", cfg.SMTPPort)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听收信端口 %s: %w", addr, err)
	}
	server := smtp.NewServer(s.backend())
	server.Addr = addr
	server.Domain = cfg.Domains[0]
	server.ErrorLog = &smtpErrorLog{logger: s.logger}
	server.ReadTimeout = smtpReadTimeout
	server.WriteTimeout = smtpWriteTimeout
	server.MaxLineLength = smtpMaxLineLength

	s.mu.Lock()
	s.server = server
	s.mu.Unlock()

	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
			s.logger.Error("SMTP 收信服务退出", "addr", addr, "err", err)
		}
	}()
	s.logger.Info("SMTP 收信服务已启动", "addr", addr, "domains", cfg.Domains)

	certs, err := s.loadTLSCertificate(cfg)
	if err != nil {
		return err
	}
	if err := s.startSubmission(cfg, certs); err != nil {
		return err
	}
	if err := s.startSMTPS(cfg, certs); err != nil {
		return err
	}
	return s.startMailboxAccess(cfg, certs)
}

// loadTLSCertificate 装载对外提供的证书：提交端口的 STARTTLS、POP3 的 STLS 与
// IMAP、SMTPS、POP3S 的隐式 TLS 共用这一份，证书换新时只换这一处。
// 需要证书的端口都没开时不读盘：没有端口要证书，证书路径配错了也不该挡住实例启动。
func (s *MailService) loadTLSCertificate(cfg config.MailServerConfig) (*tlsCertificate, error) {
	if cfg.SubmissionPort == 0 && cfg.SMTPSPort == 0 && cfg.IMAPPort == 0 &&
		cfg.POP3Port == 0 && cfg.POP3SPort == 0 {
		return nil, nil
	}
	certs, err := tlsCertificateFor(cfg)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.tlsCert = certs
	s.mu.Unlock()
	return certs, nil
}

// ReloadTLS 换上磁盘上的新证书：证书重新签发或自动续签落盘后调用。
// 对外的 TLS 端口共用同一份证书，换一次各端口一起生效，不用重启实例。
// 本实例没有对外提供 TLS 时没有证书要换：落盘的那张下次启动会用上。
func (s *MailService) ReloadTLS() error {
	s.mu.Lock()
	certs := s.tlsCert
	s.mu.Unlock()
	if certs == nil {
		return nil
	}
	return certs.reload()
}

// startMailboxAccess 起 POP3、POP3S 与 IMAP 端口；端口配了 0 就不监听。
// 任一端口起不来都要让启动失败：只起一半的邮箱访问等于客户端连上来才发现不可用。
func (s *MailService) startMailboxAccess(cfg config.MailServerConfig, certs *tlsCertificate) error {
	stopPOP3, err := s.startPOP3(cfg, certs)
	if err != nil {
		return err
	}
	stopPOP3S, err := s.startPOP3S(cfg, certs)
	if err != nil {
		if stopPOP3 != nil {
			stopPOP3()
		}
		return err
	}
	stopIMAP, err := s.startIMAP(cfg, certs)
	if err != nil {
		if stopPOP3S != nil {
			stopPOP3S()
		}
		if stopPOP3 != nil {
			stopPOP3()
		}
		return err
	}
	s.mu.Lock()
	s.stopPOP3 = stopPOP3
	s.stopPOP3S = stopPOP3S
	s.stopIMAP = stopIMAP
	s.mu.Unlock()
	return nil
}

// startSubmission 起提交端口的监听；提交端口配了 0 就不监听。
func (s *MailService) startSubmission(cfg config.MailServerConfig, certs *tlsCertificate) error {
	if cfg.SubmissionPort == 0 {
		return nil
	}
	server, listener, err := s.listenSubmission(cfg, certs)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.submissionServer = server
	s.mu.Unlock()

	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
			s.logger.Error("SMTP 提交服务退出", "addr", server.Addr, "err", err)
		}
	}()
	s.logger.Info("SMTP 提交服务已启动", "addr", server.Addr)
	return nil
}

// startSMTPS 起 SMTPS 提交端口的监听（隐式 TLS）；端口配了 0 就不监听。
// 与提交端口共用认证与发信链路，差别只在连接一开始就是 TLS，因此必须有证书。
func (s *MailService) startSMTPS(cfg config.MailServerConfig, certs *tlsCertificate) error {
	if cfg.SMTPSPort == 0 {
		return nil
	}
	server, listener, err := s.listenSMTPS(cfg, certs)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.smtpsServer = server
	s.mu.Unlock()

	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
			s.logger.Error("SMTPS 提交服务退出", "addr", server.Addr, "err", err)
		}
	}()
	s.logger.Info("SMTPS 提交服务已启动", "addr", server.Addr)
	return nil
}

// Stop 停 SMTP 监听并等它退出。
func (s *MailService) Stop() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		server := s.server
		submission := s.submissionServer
		smtps := s.smtpsServer
		stopPOP3 := s.stopPOP3
		stopPOP3S := s.stopPOP3S
		stopIMAP := s.stopIMAP
		s.mu.Unlock()
		if server != nil {
			if err := server.Close(); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
				s.logger.Error("关闭 SMTP 收信服务失败", "err", err)
			}
		}
		if submission != nil {
			if err := submission.Close(); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
				s.logger.Error("关闭 SMTP 提交服务失败", "err", err)
			}
		}
		if smtps != nil {
			if err := smtps.Close(); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
				s.logger.Error("关闭 SMTPS 提交服务失败", "err", err)
			}
		}
		if stopIMAP != nil {
			stopIMAP()
		}
		if stopPOP3S != nil {
			stopPOP3S()
		}
		if stopPOP3 != nil {
			stopPOP3()
		}
	})
}

// EnsureReceiving 校验当前设置还能收信：域名清空时拒收，不让邮件悄悄进黑洞。
func (s *MailService) EnsureReceiving() error {
	cfg := s.settings()
	if len(cfg.Domains) == 0 {
		return faults.ErrMailServerMisconfigured
	}
	return nil
}

// ListItems 分页列某用户在某文件夹的邮件；folder 为空按收件箱处理。
// 一次查询带回已读状态与附件清单，避免逐条再查。
func (s *MailService) ListItems(ctx context.Context, userID int64, folder string, page, pageSize int, keyword string) ([]domain.MailItem, int, error) {
	if folder == "" {
		folder = FolderInbox
	}
	items, total, err := s.db.ListMailItems(ctx, userID, folder, page, pageSize, keyword)
	if err != nil {
		return nil, 0, fmt.Errorf("列邮件: %w", err)
	}
	return items, total, nil
}

// GetMessage 取邮件与当前用户在该邮件上的状态；不是本人的邮件按不存在处理。
func (s *MailService) GetMessage(ctx context.Context, userID, messageID int64) (*domain.MailMessage, *domain.MailRecipient, error) {
	msg, recipient, err := s.db.GetMailMessage(ctx, userID, messageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, fmt.Errorf("%w: 邮件 %d", faults.ErrMailMessageNotFound, messageID)
		}
		return nil, nil, fmt.Errorf("取邮件 %d: %w", messageID, err)
	}
	return msg, recipient, nil
}

// SetRead 标记已读 / 未读。
func (s *MailService) SetRead(ctx context.Context, userID, messageID int64, read bool) error {
	if err := s.db.SetMailMessageRead(ctx, userID, messageID, read); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 邮件 %d", faults.ErrMailMessageNotFound, messageID)
		}
		return fmt.Errorf("标记邮件 %d 的已读状态: %w", messageID, err)
	}
	return nil
}

// Delete 删除邮件：普通邮件移进已删除；已在「已删除」里的再删就彻底删除（只删本人收件关联行）。
func (s *MailService) Delete(ctx context.Context, userID, messageID int64) error {
	purged, err := s.db.PurgeMailRecipientIfDeleted(ctx, userID, messageID)
	if err != nil {
		return fmt.Errorf("彻底删除邮件 %d: %w", messageID, err)
	}
	if purged {
		return nil
	}
	if err := s.db.DeleteMailMessage(ctx, userID, messageID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 邮件 %d", faults.ErrMailMessageNotFound, messageID)
		}
		return fmt.Errorf("删除邮件 %d: %w", messageID, err)
	}
	return nil
}

// Move 把邮件移到目标文件夹；文件夹必须存在且属于当前用户。
func (s *MailService) Move(ctx context.Context, userID, messageID int64, folder string) error {
	if err := s.checkFolder(ctx, userID, folder); err != nil {
		return err
	}
	if err := s.db.MoveMailMessage(ctx, userID, messageID, folder); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 邮件 %d", faults.ErrMailMessageNotFound, messageID)
		}
		return fmt.Errorf("移动邮件 %d 到文件夹 %q: %w", messageID, folder, err)
	}
	return nil
}

// RecallResult 是一次撤回的结果：每个收件人撤没撤回来。
type RecallResult struct {
	// RecalledAt 是撤回时间（unix 秒）；一个站内收件人都没撤回来时为 0。
	RecalledAt int64 `json:"recalled_at"`
	// Recipients 逐个说明每个收件人的撤回结果。
	Recipients []domain.MailRecallRecipient `json:"recipients"`
}

// Recall 撤回发件人发出去的信。
// 站内收件人的副本在本实例库里，撤得回来；站外收件人已经收到邮件，撤不回来，
// 结果里逐个说明谁撤回来了、谁没有，一个站内收件人都没撤回来时报错。
func (s *MailService) Recall(ctx context.Context, userID, messageID int64) (*RecallResult, error) {
	msg, _, err := s.db.GetMailMessage(ctx, userID, messageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 邮件 %d", faults.ErrMailMessageNotFound, messageID)
		}
		return nil, fmt.Errorf("取邮件 %d: %w", messageID, err)
	}
	if msg.Direction != 1 {
		return nil, fmt.Errorf("%w: 只有发出去的信能撤回", faults.ErrMailRecallNotPossible)
	}

	cfg := s.settings()
	recalledUserIDs, recalledAt, err := s.db.RecallMailMessage(ctx, userID, messageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 邮件 %d", faults.ErrMailMessageNotFound, messageID)
		}
		return nil, fmt.Errorf("撤回邮件 %d: %w", messageID, err)
	}

	result := &RecallResult{RecalledAt: recalledAt, Recipients: []domain.MailRecallRecipient{}}
	addresses := append(append([]string{}, msg.ToAddress...), msg.CcAddress...)
	addresses = append(addresses, msg.BccAddress...)
	for _, address := range addresses {
		result.Recipients = append(result.Recipients, s.recallRecipient(ctx, cfg, address, recalledUserIDs))
	}
	if recalledAt == 0 {
		return result, fmt.Errorf("%w: 这封信没有站内收件人，撤不回来", faults.ErrMailRecallNotPossible)
	}
	return result, nil
}

// recallRecipient 判定一个收件人的撤回结果：站内看副本在不在，站外一律撤不回来。
func (s *MailService) recallRecipient(ctx context.Context, cfg config.MailServerConfig, address string,
	recalledUserIDs []int64) domain.MailRecallRecipient {
	if !containsDomain(cfg.Domains, mailDomain(address)) {
		return domain.MailRecallRecipient{Address: address, Reason: "站外收件人已经收到，撤不回来"}
	}
	owner, err := s.db.MailboxOwner(ctx, localPart(address))
	if err != nil {
		return domain.MailRecallRecipient{Address: address, Reason: "这个地址没有对应的站内邮箱，撤不回来"}
	}
	for _, id := range recalledUserIDs {
		if id == owner.ID {
			return domain.MailRecallRecipient{Address: address, Recalled: true}
		}
	}
	return domain.MailRecallRecipient{Address: address, Reason: "站内没有这封信的副本，撤不回来"}
}

// 批量动作的枚举：标记已读 / 未读 / 移动 / 删除。
const (
	BatchActionRead   = "read"
	BatchActionUnread = "unread"
	BatchActionMove   = "move"
	BatchActionDelete = "delete"
)

// MaxBatchMessageCount 是一次批量操作最多处理的邮件数。
const MaxBatchMessageCount = 200

// BatchMessages 批量处理邮件：标记已读 / 未读、移动到文件夹、删除。
// 只影响本人名下的邮件：不是本人的那几封直接略过，不报错也不泄露它们的存在。
// 返回真正处理掉的邮件数。
func (s *MailService) BatchMessages(ctx context.Context, userID int64,
	messageIDs []int64, action, folder string) (int64, error) {
	if len(messageIDs) == 0 {
		return 0, fmt.Errorf("%w: 至少要选一封邮件", faults.ErrMailBatchInvalid)
	}
	if len(messageIDs) > MaxBatchMessageCount {
		return 0, fmt.Errorf("%w: 一次最多处理 %d 封邮件，收到 %d 封",
			faults.ErrMailBatchInvalid, MaxBatchMessageCount, len(messageIDs))
	}
	ids := make([]int64, 0, len(messageIDs))
	for _, id := range messageIDs {
		if id <= 0 {
			return 0, fmt.Errorf("%w: 邮件 ID 必须是正整数，收到 %d", faults.ErrMailBatchInvalid, id)
		}
		ids = append(ids, id)
	}

	switch action {
	case BatchActionRead, BatchActionUnread:
		affected, err := s.db.SetMailMessagesRead(ctx, userID, ids, action == BatchActionRead)
		if err != nil {
			return 0, fmt.Errorf("批量标记已读状态: %w", err)
		}
		return affected, nil
	case BatchActionMove:
		if err := s.checkFolder(ctx, userID, folder); err != nil {
			return 0, err
		}
		affected, err := s.db.MoveMailMessages(ctx, userID, ids, folder)
		if err != nil {
			return 0, fmt.Errorf("批量移动到文件夹 %q: %w", folder, err)
		}
		return affected, nil
	case BatchActionDelete:
		// 已在「已删除」里的先彻底删除，剩下的才移进已删除；与单封删除的行为一致。
		purged, err := s.db.PurgeMailRecipientsIfDeleted(ctx, userID, ids)
		if err != nil {
			return 0, fmt.Errorf("批量删除邮件: %w", err)
		}
		moved, err := s.db.MoveMailMessages(ctx, userID, ids, store.MailFolderDeleted)
		if err != nil {
			return 0, fmt.Errorf("批量删除邮件: %w", err)
		}
		return purged + moved, nil
	default:
		return 0, fmt.Errorf("%w: 批量动作 %q 不在枚举内", faults.ErrMailBatchInvalid, action)
	}
}

// ListFolders 列当前用户的自定义文件夹。
func (s *MailService) ListFolders(ctx context.Context, userID int64) ([]domain.MailFolder, error) {
	folders, err := s.db.ListMailFolders(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("列文件夹: %w", err)
	}
	return folders, nil
}

// ListAttachments 列某封邮件的附件清单。
func (s *MailService) ListAttachments(ctx context.Context, messageID int64) ([]domain.MailAttachment, error) {
	attachments, err := s.db.ListMailAttachments(ctx, messageID)
	if err != nil {
		return nil, fmt.Errorf("列邮件 %d 的附件: %w", messageID, err)
	}
	return attachments, nil
}

// GetAttachment 取附件；不是本人的邮件按不存在处理。
func (s *MailService) GetAttachment(ctx context.Context, userID, messageID, attachmentID int64) (*domain.MailAttachment, error) {
	attachment, err := s.db.GetMailAttachment(ctx, userID, messageID, attachmentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 附件 %d", faults.ErrMailMessageNotFound, attachmentID)
		}
		return nil, fmt.Errorf("取附件 %d: %w", attachmentID, err)
	}
	return attachment, nil
}

// OpenAttachment 打开附件内容流。
func (s *MailService) OpenAttachment(ctx context.Context, attachmentID int64) (io.ReadCloser, *domain.File, error) {
	rc, f, err := s.files.Open(ctx, attachmentID)
	if err != nil {
		return nil, nil, fmt.Errorf("打开附件文件 %d: %w", attachmentID, err)
	}
	return rc, f, nil
}
