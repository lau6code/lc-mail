package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// 外发的连接与握手超时：连不上或对端不回话都不能一直占着发信请求。
const outboundDialTimeout = 10 * time.Second

// transportSecurity 是外发时与对端之间的传输方式。
type transportSecurity int

const (
	// transportPlain 是明文传输。
	transportPlain transportSecurity = iota
	// transportStartTLS 是先明文握手再升级的 STARTTLS。
	transportStartTLS
	// transportImplicitTLS 是握手即加密的隐式 TLS（465）。
	transportImplicitTLS
)

// deliver 按外发方式投递：直投或中继。两条路径互不回退：配了哪种就只用哪种。
func (s *MailService) deliver(ctx context.Context, cfg config.MailServerConfig, from string,
	recipients []string, raw []byte) error {
	switch cfg.OutboundMode {
	case config.OutboundModeRelay:
		return s.deliverViaRelay(ctx, cfg, from, recipients, raw)
	case config.OutboundModeDirect:
		return s.deliverDirect(ctx, cfg, from, recipients, raw)
	default:
		return fmt.Errorf("%w: 未知的外发方式 %q", faults.ErrMailServerMisconfigured, cfg.OutboundMode)
	}
}

// deliverDirect 是 MX 直投：按收件人域名分组，每组一次连接、一次 DATA、多条 RCPT。
func (s *MailService) deliverDirect(ctx context.Context, cfg config.MailServerConfig, from string,
	recipients []string, raw []byte) error {
	groups := groupRecipientsByDomain(recipients)
	domains := make([]string, 0, len(groups))
	for domain := range groups {
		domains = append(domains, domain)
	}
	sort.Strings(domains)

	var failures []error
	for _, domain := range domains {
		hosts, lookupErr := lookupMXHosts(domain)
		if lookupErr != nil {
			// 查不到 MX 不等于不能投递：退回 smtp.<domain>，但查询失败要记下来。
			s.logger.Warn("查 MX 记录失败，改用约定的主机名", "domain", domain, "err", lookupErr)
		}
		err := s.deliverToMXHosts(ctx, cfg, domain, hosts, from, groups[domain], raw)
		if err == nil {
			continue
		}
		if lookupErr != nil {
			failures = append(failures, fmt.Errorf("域名 %s 投递失败: %w（MX 查询也失败: %v）", domain, err, lookupErr))
			continue
		}
		failures = append(failures, fmt.Errorf("域名 %s 投递失败: %w", domain, err))
	}
	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	return nil
}

// deliverToMXHosts 按优先级依次尝试同一个域名的多个 MX。
// 5xx 是收件人层面的拒绝，换主机也不会成功，因此不再换 MX。
func (s *MailService) deliverToMXHosts(ctx context.Context, cfg config.MailServerConfig, domain string,
	hosts []string, from string, recipients []string, raw []byte) error {
	var lastErr error
	for i, host := range hosts {
		if i > 0 {
			s.logger.Info("上一个 MX 投递失败，换下一个 MX", "domain", domain, "mx", host)
		}
		err := s.deliverToMX(ctx, cfg, host, domain, from, recipients, raw)
		if err == nil {
			return nil
		}
		lastErr = err
		if isPermanentSMTPError(err) {
			return err
		}
	}
	return lastErr
}

// transportAttempt 是一次投递尝试：连哪个端口、用哪种传输方式。
type transportAttempt struct {
	port     int
	security transportSecurity
}

// outboundAttempts 给出直投时的传输顺序：25 STARTTLS → 587 隐式 TLS → 465 隐式 TLS → 25 明文。
// 明文回退由 plaintext_fallback 控制：关掉后只走加密的传输方式。
func outboundAttempts(plaintextFallback bool) []transportAttempt {
	attempts := []transportAttempt{
		{25, transportStartTLS},
		{587, transportImplicitTLS},
		{465, transportImplicitTLS},
	}
	if plaintextFallback {
		attempts = append(attempts, transportAttempt{25, transportPlain})
	}
	return attempts
}

// deliverToMX 对单个 MX 依次尝试各传输方式。
func (s *MailService) deliverToMX(ctx context.Context, cfg config.MailServerConfig, host, recipientDomain,
	from string, recipients []string, raw []byte) error {
	var lastErr error
	for _, attempt := range outboundAttempts(cfg.PlaintextFallback) {
		err := s.smtpDeliver(ctx, host, attempt.port, attempt.security, recipientDomain, from, recipients, raw, nil)
		if err == nil {
			return nil
		}
		lastErr = err
		if isPermanentSMTPError(err) {
			return err
		}
		s.logger.Info("这次传输方式投递失败，换下一种", "mx", host, "port", attempt.port, "err", err)
	}
	return lastErr
}

// deliverViaRelay 是中继投递：整封邮件一次交给中继服务器，传输方式由 relay_security 决定。
func (s *MailService) deliverViaRelay(ctx context.Context, cfg config.MailServerConfig, from string,
	recipients []string, raw []byte) error {
	host := strings.TrimSpace(cfg.RelayHost)
	if host == "" {
		return fmt.Errorf("%w: 中继模式没有配置中继主机", faults.ErrMailServerMisconfigured)
	}
	var security transportSecurity
	switch cfg.RelaySecurity {
	case config.RelaySecurityNone:
		security = transportPlain
	case config.RelaySecurityStartTLS:
		security = transportStartTLS
	case config.RelaySecurityTLS:
		security = transportImplicitTLS
	default:
		return fmt.Errorf("%w: 未知的继传输安全 %q", faults.ErrMailServerMisconfigured, cfg.RelaySecurity)
	}
	return s.smtpDeliver(ctx, host, cfg.RelayPort, security, host, from, recipients, raw,
		relayAuthenticator(cfg))
}

// relayAuthenticator 按配置造中继认证器；没配账号就是不认证。
func relayAuthenticator(cfg config.MailServerConfig) smtp.Auth {
	if strings.TrimSpace(cfg.RelayUsername) == "" {
		return nil
	}
	return &relayAuth{username: cfg.RelayUsername, password: cfg.RelayPassword}
}

// smtpDeliver 向一台服务器投递一封报文。
// 证书主机名与连接的主机不符时，按证书里的 SAN 换名重连一次：不少自建 MX 的证书签的是别的名字。
func (s *MailService) smtpDeliver(ctx context.Context, host string, port int, security transportSecurity,
	recipientDomain, from string, recipients []string, raw []byte, auth smtp.Auth) error {
	err := s.smtpDeliverOnce(ctx, host, port, security, host, from, recipients, raw, auth)
	if err == nil {
		return nil
	}
	serverName, ok := tlsServerNameFromError(recipientDomain, err)
	if !ok || serverName == host {
		return err
	}
	s.logger.Info("证书主机名与服务器不符，按证书里的名字重试",
		"host", host, "server_name", serverName)
	return s.smtpDeliverOnce(ctx, host, port, security, serverName, from, recipients, raw, auth)
}

// smtpDeliverOnce 建立一次连接并投递；serverName 是 TLS 校验用的主机名，明文传输时忽略它。
func (s *MailService) smtpDeliverOnce(ctx context.Context, host string, port int, security transportSecurity,
	serverName, from string, recipients []string, raw []byte, auth smtp.Auth) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: outboundDialTimeout}

	var conn net.Conn
	var err error
	if security == transportImplicitTLS {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12},
		}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("连 %s: %w", addr, err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("连 %s: %w", addr, err)
	}
	defer client.Close()

	if err := client.Hello(mailDomain(from)); err != nil {
		return fmt.Errorf("与 %s 打招呼: %w", addr, err)
	}
	if security == transportStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("%s 不支持 STARTTLS", addr)
		}
		if err := client.StartTLS(&tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("对 %s 启用 STARTTLS: %w", addr, err)
		}
	}
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("对 %s 认证: %w", addr, err)
		}
	}
	if err := client.Mail(quotedAddress(from)); err != nil {
		return fmt.Errorf("对 %s 发 MAIL FROM: %w", addr, err)
	}
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient); err != nil {
			return fmt.Errorf("对 %s 发 RCPT TO: %w", addr, err)
		}
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("对 %s 发 DATA: %w", addr, err)
	}
	if _, err := writer.Write(raw); err != nil {
		return fmt.Errorf("向 %s 写报文: %w", addr, err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("对 %s 结束 DATA: %w", addr, err)
	}
	// 报文已经被对端接收，之后的 QUIT 失败不影响投递结果，但要留下痕迹。
	if err := client.Quit(); err != nil {
		s.logger.Warn("SMTP QUIT 失败（报文已投递）", "addr", addr, "err", err)
	}
	return nil
}

// lookupMXHosts 查域名的 MX 主机；查不到时退回 smtp.<domain> 并把查询错误一并返回。
func lookupMXHosts(domain string) ([]string, error) {
	records, err := net.LookupMX(domain)
	if err != nil {
		return []string{"smtp." + domain}, err
	}
	hosts := make([]string, 0, len(records))
	for _, record := range records {
		hosts = append(hosts, record.Host)
	}
	if len(hosts) == 0 {
		return []string{"smtp." + domain}, errors.New("MX 记录为空")
	}
	return hosts, nil
}

// groupRecipientsByDomain 按收件人域名分组，保持组内地址顺序。
func groupRecipientsByDomain(recipients []string) map[string][]string {
	groups := map[string][]string{}
	for _, recipient := range recipients {
		domain := mailDomain(recipient)
		groups[domain] = append(groups[domain], recipient)
	}
	return groups
}

// isPermanentSMTPError 判断是不是 5xx 永久错误：换主机或重试都不会成功。
func isPermanentSMTPError(err error) bool {
	var protoErr *textproto.Error
	if !errors.As(err, &protoErr) {
		return false
	}
	return protoErr.Code >= 500 && protoErr.Code <= 599
}

// tlsServerNameFromError 从证书校验错误里取出证书里的主机名，用于换名重连。
func tlsServerNameFromError(recipientDomain string, err error) (string, bool) {
	var hostnameErr x509.HostnameError
	if !errors.As(err, &hostnameErr) {
		return "", false
	}
	name := tlsServerName(recipientDomain, hostnameErr.Certificate)
	if name == "" {
		return "", false
	}
	return name, true
}

// tlsServerName 从证书的 SAN 里挑一个主机名：先看收件域名，再看带 smtp 的名字，最后取第一个 SAN。
func tlsServerName(recipientDomain string, cert *x509.Certificate) string {
	if cert == nil || len(cert.DNSNames) == 0 {
		return ""
	}
	for _, name := range cert.DNSNames {
		if strings.EqualFold(name, recipientDomain) {
			return name
		}
	}
	for _, name := range cert.DNSNames {
		if strings.Contains(strings.ToLower(name), "smtp") {
			return name
		}
	}
	return cert.DNSNames[0]
}

// relayAuth 是中继用的 SASL 认证：优先 PLAIN，服务器只支持 LOGIN 时用 LOGIN。
type relayAuth struct {
	username string
	password string
}

func (a *relayAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	for _, mechanism := range server.Auth {
		switch strings.ToUpper(mechanism) {
		case "PLAIN":
			return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
		case "LOGIN":
			return "LOGIN", []byte(a.username), nil
		}
	}
	return "", nil, fmt.Errorf("中继服务器不支持 PLAIN 或 LOGIN 认证（可用：%s）",
		strings.Join(server.Auth, ", "))
}

func (a *relayAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	return []byte(a.password), nil
}
