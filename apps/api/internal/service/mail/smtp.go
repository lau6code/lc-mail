package mail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/mail"
	"strings"
	"time"

	"github.com/emersion/go-smtp"
)

// SMTP 会话的超时：慢速连接不能一直占着收信端口。
const (
	smtpReadTimeout  = 60 * time.Second
	smtpWriteTimeout = 60 * time.Second
)

// smtpMaxLineLength 是 SMTP 会话里一行的字节上限。
//
// RFC 5321 规定正文行不超过 1000 字节，但真实世界的邮件常有更长的行：
// 未折行的 JSON 正文、整段没断行的正文、没折行的附件 base64 都见过。
// go-smtp 的默认上限是 2000 字节，撞上就整封拒收，对端拿到 4xx 会一直重试同一封发不进来的信。
//
// 上限不能取消：命令行与正文行共用这一个计数器，取消后未认证的连接能用一条超长行
// 把服务端内存吃满。1 MiB 兼顾两头——真实邮件的行长远小于它，
// 单连接能占住的内存又被它限死。
const smtpMaxLineLength = 1024 * 1024

// smtpDataReadError 把读报文阶段的错误映射成 SMTP 应答。
//
// 行过长是报文本身的问题，重试多少次都不会变，回 552（永久失败）让对端停止重试；
// 其余读失败（连接断了、对端超时）是暂时故障，回 451 让对端稍后重试。
func smtpDataReadError(err error) error {
	if errors.Is(err, smtp.ErrTooLongLine) {
		return &smtp.SMTPError{
			Code:         552,
			EnhancedCode: smtp.EnhancedCode{5, 3, 4},
			Message:      fmt.Sprintf("邮件里有超过 %d 字节的行，无法接收", smtpMaxLineLength),
		}
	}
	return smtpError(451, fmt.Sprintf("读邮件内容失败: %v", err))
}

// backend 把 go-smtp 的连接转成收信会话。
type backend struct {
	service *MailService
}

func (b *backend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	remote := ""
	if c.Conn() != nil {
		remote = c.Conn().RemoteAddr().String()
	}
	return &session{
		service:    b.service,
		remoteAddr: remote,
		remoteIP:   remoteIP(remote),
		helo:       c.Hostname(),
		started:    time.Now(),
	}, nil
}

// session 是一次 SMTP 会话：记录信封发件人与收件人，报文在 DATA 阶段一次性处理。
type session struct {
	service    *MailService
	remoteAddr string
	remoteIP   net.IP
	helo       string
	started    time.Time

	from       string
	recipients []string
}

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	from = strings.TrimSpace(from)
	if from != "" {
		addr, err := mail.ParseAddress(from)
		if err != nil {
			return &smtp.SMTPError{Code: 501, Message: "发件人地址格式非法"}
		}
		from = addr.Address
	}
	// 拒收判定放在 MAIL 阶段：信封发件人与对端 IP 此时都已确定，不用读完报文。
	kind, err := s.service.rejectRuleSender(context.Background(), from, s.remoteIP)
	if err != nil {
		// 读不到名单就不能放行：回临时失败让对端稍后重试。
		s.service.logger.Error("读拒收规则失败，暂拒这次投递",
			"remote", s.remoteAddr, "from", from, "err", err)
		return &smtp.SMTPError{Code: 451, Message: "暂时无法处理这次投递，请稍后重试"}
	}
	if kind != "" {
		// 文案固定：不透露命中的是哪一条，也不回显命中的取值。
		s.service.logger.Info("拒收命中拒收规则",
			"remote", s.remoteAddr, "from", from, "kind", kind)
		return &smtp.SMTPError{Code: 550, Message: "发件方在拒收规则中"}
	}
	s.from = from
	s.recipients = nil
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	to = strings.TrimSpace(to)
	addr, err := mail.ParseAddress(to)
	if err != nil {
		return &smtp.SMTPError{Code: 501, Message: "收件人地址格式非法"}
	}
	cfg := s.service.settings()
	if domain := mailDomain(addr.Address); !containsDomain(cfg.Domains, domain) {
		return &smtp.SMTPError{Code: 550,
			Message: fmt.Sprintf("收件域名 %q 不是本域的收信域名", domain)}
	}
	limit := cfg.MaxRecipients
	if limit > 0 && len(s.recipients) >= limit {
		return &smtp.SMTPError{Code: 452, Message: fmt.Sprintf("收件人数超过上限 %d", limit)}
	}
	// 个人拒收判定只能在 RCPT 阶段做：此时才知道这封信要投给哪个用户，按收件人各自判定。
	kind, err := s.service.rejectRecipientSender(context.Background(), addr.Address, s.from, s.remoteIP)
	if err != nil {
		// 读不到规则就不能放行：回临时失败让对端稍后重试。
		s.service.logger.Error("读个人拒收规则失败，暂拒这个收件人",
			"remote", s.remoteAddr, "from", s.from, "to", addr.Address, "err", err)
		return &smtp.SMTPError{Code: 451, Message: "暂时无法处理这次投递，请稍后重试"}
	}
	if kind != "" {
		// 文案与全局规则一致：不透露命中的是哪一条，也不回显命中的取值。
		s.service.logger.Info("拒收命中个人拒收规则",
			"remote", s.remoteAddr, "from", s.from, "to", addr.Address, "kind", kind)
		return &smtp.SMTPError{Code: 550, Message: "发件方在拒收规则中"}
	}
	s.recipients = append(s.recipients, addr.Address)
	return nil
}

func (s *session) Data(r io.Reader) error {
	return s.service.receive(s, r)
}

func (s *session) Reset() {
	s.from = ""
	s.recipients = nil
}

func (s *session) Logout() error { return nil }

// remoteIP 从远端地址里取出 IP；取不出就返回 nil，SPF 校验据此按失败处理。
func remoteIP(remoteAddr string) net.IP {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}

// smtpErrorLog 把 go-smtp 的内部错误接到 slog 上。
type smtpErrorLog struct {
	logger *slog.Logger
}

func (l *smtpErrorLog) Printf(format string, v ...any) {
	l.logger.Error("SMTP 服务内部错误", "detail", fmt.Sprintf(format, v...))
}

func (l *smtpErrorLog) Println(v ...any) {
	l.logger.Error("SMTP 服务内部错误", "detail", fmt.Sprint(v...))
}
