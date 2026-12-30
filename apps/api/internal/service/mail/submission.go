package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// submissionBackend 是提交端口的后端：会话必须认证，认证后的发信走与写信页同一条链路。
type submissionBackend struct {
	service *MailService
}

func (b *submissionBackend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	remote := ""
	if c.Conn() != nil {
		remote = c.Conn().RemoteAddr().String()
	}
	return &submissionSession{
		service:    b.service,
		remoteAddr: remote,
		started:    time.Now(),
	}, nil
}

// submissionSession 是一次提交端口会话：认证之前不能发信。
type submissionSession struct {
	service    *MailService
	remoteAddr string
	started    time.Time
	// user 是认证通过的用户；发件人固定取他的邮箱地址。
	user *domain.User
	// recipients 是信封收件人（RCPT TO），谁收到这封信由它决定。
	recipients []string
}

// AuthMechanisms 声明支持的认证方式：只给 PLAIN 与 LOGIN。
func (s *submissionSession) AuthMechanisms() []string {
	return []string{sasl.Plain, sasl.Login}
}

// Auth 造认证会话。
func (s *submissionSession) Auth(mechanism string) (sasl.Server, error) {
	switch strings.ToUpper(mechanism) {
	case sasl.Plain:
		return sasl.NewPlainServer(s.authenticatePlain), nil
	case sasl.Login:
		return &loginServer{authenticate: s.authenticate}, nil
	}
	return nil, smtp.ErrAuthUnknownMechanism
}

// authenticatePlain 校验 PLAIN 的账号口令；口令校验走既有的认证服务（本地口令与 LDAP）。
func (s *submissionSession) authenticatePlain(_ string, username, password string) error {
	return s.authenticate(username, password)
}

// authenticate 校验账号口令并记下认证通过的用户。
func (s *submissionSession) authenticate(username, password string) error {
	if s.user != nil {
		return errors.New("该会话已经认证过")
	}
	if strings.TrimSpace(username) == "" {
		return smtp.ErrAuthFailed
	}
	user, err := s.service.verifyClientLogin(context.Background(), username, password)
	if err != nil {
		// go-smtp 会把非 SMTPError 的错误文本原样写进响应，内部错误必须在这里收敛成对外话术：
		// 凭据类失败只回「认证失败」，锁定与认证服务故障分开提示，后者同时记日志。
		switch {
		case errors.Is(err, faults.ErrLoginLocked):
			return &smtp.SMTPError{Code: 535, EnhancedCode: smtp.EnhancedCode{5, 7, 0},
				Message: "账号因连续认证失败被暂时锁定，请稍后再试"}
		case errors.Is(err, faults.ErrInvalidCredentials):
			return smtp.ErrAuthFailed
		default:
			s.service.logger.Error("提交端口认证出错", "username", username, "remote", s.remoteAddr, "err", err)
			return &smtp.SMTPError{Code: 454, EnhancedCode: smtp.EnhancedCode{4, 7, 0},
				Message: "认证服务暂不可用"}
		}
	}
	s.user = user
	return nil
}

func (s *submissionSession) Mail(_ string, _ *smtp.MailOptions) error {
	if s.user == nil {
		return &smtp.SMTPError{Code: 530, Message: "必须先认证"}
	}
	s.recipients = nil
	return nil
}

func (s *submissionSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	if s.user == nil {
		return &smtp.SMTPError{Code: 530, Message: "必须先认证"}
	}
	limit := s.service.settings().MaxRecipients
	if limit > 0 && len(s.recipients) >= limit {
		return &smtp.SMTPError{Code: 452, Message: fmt.Sprintf("收件人数超过上限 %d", limit)}
	}
	s.recipients = append(s.recipients, strings.TrimSpace(to))
	return nil
}

func (s *submissionSession) Data(r io.Reader) error {
	return s.service.submitMessage(s, r)
}

func (s *submissionSession) Reset() {
	s.recipients = nil
}

func (s *submissionSession) Logout() error { return nil }

// submitMessage 处理提交端口的一次 DATA：解析报文、按认证用户重建报文、投递并落库。
// 报文体里的 From 被忽略：发件人固定是认证用户的站内邮箱地址。
func (s *MailService) submitMessage(sess *submissionSession, r io.Reader) error {
	cfg := s.settings()
	if sess.user == nil {
		return smtpError(530, "必须先认证")
	}
	if len(sess.recipients) == 0 {
		return smtpError(550, "没有收件人")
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

	msg, err := s.composeFromSubmission(sess, parsed)
	if err != nil {
		return smtpError(550, err.Error())
	}
	result, err := s.dispatch(context.Background(), sess.user, msg, cfg)
	if err != nil {
		if errors.Is(err, faults.ErrMailDeliveryFailed) {
			// 失败副本留不留由发件用户的设置决定，错误码都与投递结果对应，
			// 对端据错误码决定要不要重试。
			return smtpError(smtpCodeForDelivery(err), err.Error())
		}
		return smtpError(451, err.Error())
	}
	logArgs := []any{"remote", sess.remoteAddr, "username", sess.user.Username, "recipients", sess.recipients}
	if result.MessageID != nil {
		logArgs = append(logArgs, "message_id", *result.MessageID)
	}
	s.logger.Info("提交端口发出一封邮件", logArgs...)
	return nil
}

// composeFromSubmission 把客户端提交的报文改造成写信内容：发件人换成认证用户的站内邮箱地址。
func (s *MailService) composeFromSubmission(sess *submissionSession, parsed *parsedMessage) (*composeMessage, error) {
	from, err := s.mailboxAddress(sess.user)
	if err != nil {
		return nil, err
	}
	if parsed.TextBody == "" && parsed.HtmlBody == "" {
		return nil, fmt.Errorf("%w: 报文没有正文", faults.ErrInvalidUserInput)
	}

	attachments := make([]composeAttachment, 0, len(parsed.Attachments))
	for _, att := range parsed.Attachments {
		filename := safeFilename(att.Filename)
		file, err := s.files.Upload(context.Background(), filename, att.ContentType,
			bytes.NewReader(att.Data), int64(len(att.Data)), sess.user.ID)
		if err != nil {
			return nil, fmt.Errorf("保存附件 %q 失败: %w", filename, err)
		}
		attachments = append(attachments, composeAttachment{
			FileID:      file.ID,
			Filename:    filename,
			ContentType: att.ContentType,
			Data:        att.Data,
		})
	}

	return &composeMessage{
		FromName:    sess.user.DisplayName,
		From:        from,
		ReplyTo:     from,
		To:          sess.recipients,
		Subject:     parsed.Subject,
		TextBody:    parsed.TextBody,
		HtmlBody:    sanitizeHTML(parsed.HtmlBody),
		Attachments: attachments,
	}, nil
}

// smtpCodeForDelivery 把投递失败映射成 SMTP 响应码：对端永久拒绝回 5xx，临时故障回 4xx。
func smtpCodeForDelivery(err error) int {
	if isPermanentSMTPError(err) {
		return 550
	}
	return 451
}

// loginServer 是 SASL LOGIN 的服务端：先问用户名，再问口令。
type loginServer struct {
	authenticate func(username, password string) error
	username     string
	stage        int
}

func (l *loginServer) Next(response []byte) ([]byte, bool, error) {
	switch l.stage {
	case 0:
		l.stage = 1
		if response != nil {
			l.username = string(response)
			return []byte("Password:"), false, nil
		}
		return []byte("Username:"), false, nil
	case 1:
		l.stage = 2
		if err := l.authenticate(l.username, string(response)); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	return nil, false, sasl.ErrUnexpectedClientResponse
}

// submissionListener 监听提交端口；端口占用或监听失败必须报错，不能静默不收信。
func (s *MailService) listenSubmission(cfg config.MailServerConfig, certs *tlsCertificate) (*smtp.Server, net.Listener, error) {
	addr := fmt.Sprintf(":%d", cfg.SubmissionPort)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("监听提交端口 %s: %w", addr, err)
	}
	tlsConfig := certs.config()
	server := smtp.NewServer(&submissionBackend{service: s})
	server.Addr = addr
	server.Domain = firstDomain(cfg.Domains)
	server.ErrorLog = &smtpErrorLog{logger: s.logger}
	server.ReadTimeout = smtpReadTimeout
	server.WriteTimeout = smtpWriteTimeout
	server.MaxLineLength = smtpMaxLineLength
	server.TLSConfig = tlsConfig
	// 配了证书就要求先 STARTTLS 再认证；没配证书的实例只有明文 SMTP，允许明文认证。
	server.AllowInsecureAuth = tlsConfig == nil
	return server, listener, nil
}

// listenSMTPS 监听 SMTPS 提交端口（隐式 TLS）：连接建立即握手 TLS，
// go-smtp 据底层 *tls.Conn 认定会话已加密，不广播 STARTTLS，认证直接放行。
// 没有证书就没有隐式 TLS 可谈：必须报错，不能让端口以明文裸奔。
func (s *MailService) listenSMTPS(cfg config.MailServerConfig, certs *tlsCertificate) (*smtp.Server, net.Listener, error) {
	tlsConfig := certs.config()
	if tlsConfig == nil {
		return nil, nil, fmt.Errorf("%w: SMTPS 提交端口必须配置 tls_cert 与 tls_key", faults.ErrMailServerMisconfigured)
	}
	addr := fmt.Sprintf(":%d", cfg.SMTPSPort)
	listener, err := tls.Listen("tcp", addr, tlsConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("监听 SMTPS 端口 %s: %w", addr, err)
	}
	server := smtp.NewServer(&submissionBackend{service: s})
	server.Addr = addr
	server.Domain = firstDomain(cfg.Domains)
	server.ErrorLog = &smtpErrorLog{logger: s.logger}
	server.ReadTimeout = smtpReadTimeout
	server.WriteTimeout = smtpWriteTimeout
	server.MaxLineLength = smtpMaxLineLength
	return server, listener, nil
}

// firstDomain 取第一个收信域名作为 SMTP 会话域名；没有域名时用 localhost。
func firstDomain(domains []string) string {
	for _, domain := range domains {
		if strings.TrimSpace(domain) != "" {
			return domain
		}
	}
	return "localhost"
}
