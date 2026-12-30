package setup

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/cert"
	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// MailServerInfo 是向导预填用的邮件服务配置快照；密文项只回「有没有值」，不回内容。
type MailServerInfo struct {
	Domains           []string `json:"domains"`
	SMTPPort          int      `json:"smtp_port"`
	MaxMessageBytes   int      `json:"max_message_bytes"`
	MaxRecipients     int      `json:"max_recipients"`
	SpamFilterLevel   int      `json:"spam_filter_level"`
	SubmissionPort    int      `json:"submission_port"`
	SMTPSPort         int      `json:"smtps_port"`
	IMAPPort          int      `json:"imap_port"`
	POP3Port          int      `json:"pop3_port"`
	POP3SPort         int      `json:"pop3s_port"`
	OutboundMode      string   `json:"outbound_mode"`
	RelayHost         string   `json:"relay_host"`
	RelayPort         int      `json:"relay_port"`
	RelayUsername     string   `json:"relay_username"`
	RelaySecurity     string   `json:"relay_security"`
	PlaintextFallback bool     `json:"plaintext_fallback"`
	DKIMSelector      string   `json:"dkim_selector"`
	TLSCert           string   `json:"tls_cert"`
	TLSKey            string   `json:"tls_key"`
	// RelayPasswordSet / DKIMPrivateKeySet 表示密文项当前有没有值。
	RelayPasswordSet  bool `json:"relay_password_set"`
	DKIMPrivateKeySet bool `json:"dkim_private_key_set"`
	// Certificate 是当前落盘的证书信息；没有证书时为 nil。
	Certificate *cert.Info `json:"certificate"`
}

// MailServerDNSGroup 是某个域名下要发布到 DNS 的记录清单。
type MailServerDNSGroup struct {
	Domain string `json:"domain"`
	// Zone 是主机列相对的 DNS 区域：域名没有父域在收信域名清单里时就是它自己；
	// 域名是清单里另一个域名的子域时是那个父域，主机列已经按父区域补上子域前缀。
	Zone    string           `json:"zone"`
	Records []cert.DNSRecord `json:"records"`
}

// MailServerInfo 返回邮件服务域的生效配置（不含密文）。
func (s *SetupService) MailServerInfo() (*MailServerInfo, error) {
	if s.settings == nil {
		return nil, fmt.Errorf("初始化向导未接线设置管理器")
	}
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return nil, fmt.Errorf("设置快照为空")
	}
	m := cfg.MailServer
	info := &MailServerInfo{
		Domains:           append([]string{}, m.Domains...),
		SMTPPort:          m.SMTPPort,
		MaxMessageBytes:   m.MaxMessageBytes,
		MaxRecipients:     m.MaxRecipients,
		SpamFilterLevel:   m.SpamFilterLevel,
		SubmissionPort:    m.SubmissionPort,
		SMTPSPort:         m.SMTPSPort,
		IMAPPort:          m.IMAPPort,
		POP3Port:          m.POP3Port,
		POP3SPort:         m.POP3SPort,
		OutboundMode:      m.OutboundMode,
		RelayHost:         m.RelayHost,
		RelayPort:         m.RelayPort,
		RelayUsername:     m.RelayUsername,
		RelaySecurity:     m.RelaySecurity,
		PlaintextFallback: m.PlaintextFallback,
		DKIMSelector:      m.DKIMSelector,
		TLSCert:           m.TLSCert,
		TLSKey:            m.TLSKey,
		RelayPasswordSet:  m.RelayPassword != "",
		DKIMPrivateKeySet: m.DKIMPrivateKey != "",
	}
	if s.certs != nil {
		certInfo, err := cert.ReadInfo(s.dataDir)
		if err != nil {
			return nil, err
		}
		info.Certificate = certInfo
	}
	return info, nil
}

// MailServerDNSResult 是 DNS 记录清单与本次生效的对端 IP。
type MailServerDNSResult struct {
	// PublicIP 是记录里用的对外 IP：调用方没给时由服务端探测得到。
	PublicIP string               `json:"public_ip"`
	Groups   []MailServerDNSGroup `json:"groups"`
}

// MailServerDNSRecords 列出收信域名要发布的 DNS 记录：A / MX / SPF / DKIM。
// domains 为空时按当前生效配置取；向导期配置还没落库，调用方要把用户填的域名传进来。
// subdomains 为 nil 时按域名清单自动判断子域；非 nil 时只有明确列入的域名按子域处理。
func (s *SetupService) MailServerDNSRecords(ip string, domains []string, subdomains []string) (*MailServerDNSResult, error) {
	if s.settings == nil {
		return nil, fmt.Errorf("初始化向导未接线设置管理器")
	}
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return nil, fmt.Errorf("设置快照为空")
	}
	if strings.TrimSpace(ip) == "" {
		detected, err := DetectPublicIP()
		if err != nil {
			return nil, err
		}
		ip = detected
	}
	dkimRecord := ""
	selector := strings.TrimSpace(cfg.MailServer.DKIMSelector)
	if selector != "" && strings.TrimSpace(cfg.MailServer.DKIMPrivateKey) != "" {
		record, err := cert.DKIMPublicRecord(cfg.MailServer.DKIMPrivateKey)
		if err != nil {
			return nil, fmt.Errorf("推导 DKIM 公钥记录: %w", err)
		}
		dkimRecord = record
	}
	if len(domains) == 0 {
		domains = cfg.MailServer.Domains
	}
	groups := []MailServerDNSGroup{}
	for _, domain := range domains {
		domain = strings.TrimSpace(domain)
		if domain == "" {
			continue
		}
		if err := validateMailDomain(domain); err != nil {
			return nil, fmt.Errorf("%w: 收信域名不合法: %q（%v）", faults.ErrInvalidUserInput, domain, err)
		}
		// 子域按父区域填写相对名：support.test.com 在 test.com 区域里是 support、smtp.support，
		// 否则两张表的主机列一模一样，照抄进同一个 DNS 区域会互相覆盖。
		zone := effectiveZone(domain, domains, subdomains)
		prefix := subdomainPrefix(domain, zone)
		records := []cert.DNSRecord{
			{Type: "A", Host: qualifyHost("@", prefix), Value: ip, TTL: 3600, Role: cert.DNSRoleARoot},
			{Type: "A", Host: qualifyHost("smtp", prefix), Value: ip, TTL: 3600, Role: cert.DNSRoleASMTP},
			{Type: "A", Host: qualifyHost("imap", prefix), Value: ip, TTL: 3600, Role: cert.DNSRoleAIMAP},
			{Type: "A", Host: qualifyHost("pop", prefix), Value: ip, TTL: 3600, Role: cert.DNSRoleAPOP},
			{Type: "MX", Host: qualifyHost("@", prefix), Value: "smtp." + domain, TTL: 3600, Role: cert.DNSRoleMX},
			{Type: "TXT", Host: qualifyHost("@", prefix), Value: "v=spf1 a mx ~all", TTL: 3600, Role: cert.DNSRoleSPF},
		}
		if dkimRecord != "" {
			records = append(records, cert.DNSRecord{
				Type: "TXT", Host: qualifyHost(selector+"._domainkey", prefix), Value: dkimRecord, TTL: 3600,
				Role: cert.DNSRoleDKIM,
			})
		}
		groups = append(groups, MailServerDNSGroup{Domain: domain, Zone: zone, Records: records})
	}
	// Web 主机的 A 记录只在它是真域名时才有意义：向导期 public_url 还是默认值（localhost），发出去是噪声。
	if host := publicURLHost(cfg); isPublicDomain(host) {
		groups = append(groups, MailServerDNSGroup{
			Domain: host,
			Zone:   host,
			Records: []cert.DNSRecord{
				{Type: "A", Host: host, Value: ip, TTL: 3600, Role: cert.DNSRoleAWeb},
			},
		})
	}
	return &MailServerDNSResult{PublicIP: ip, Groups: groups}, nil
}

// subdomainPrefix 返回 domain 相对 parent 的子域前缀：support.test.com 相对 test.com 是 support。
// 不是 parent 的子域时返回空串。
func subdomainPrefix(domain, parent string) string {
	domain = strings.TrimSpace(domain)
	parent = strings.TrimSpace(parent)
	if domain == "" || parent == "" {
		return ""
	}
	suffix := "." + strings.ToLower(parent)
	if !strings.HasSuffix(strings.ToLower(domain), suffix) {
		return ""
	}
	return domain[:len(domain)-len(suffix)]
}

// zoneForDomain 在收信域名清单里找 domain 所在的 DNS 区域：取清单里最外层的父域，
// 让父域、子域、孙域都按同一个父区域的相对名填写；清单里没有父域时 domain 自己就是区域。
func zoneForDomain(domain string, domains []string) string {
	domain = strings.TrimSpace(domain)
	zone := ""
	for _, candidate := range domains {
		candidate = strings.TrimSpace(candidate)
		if subdomainPrefix(domain, candidate) == "" {
			continue
		}
		if zone == "" || len(candidate) < len(zone) {
			zone = candidate
		}
	}
	if zone == "" {
		return domain
	}
	return zone
}

// isSubdomainSelected 判断 domain 是否按子域处理：subdomains 为 nil 时按域名清单自动判断，
// 非 nil 时只有明确列入的域名才算子域。
func isSubdomainSelected(domain string, domains, subdomains []string) bool {
	domain = strings.TrimSpace(domain)
	if subdomains == nil {
		return !strings.EqualFold(zoneForDomain(domain, domains), domain)
	}
	for _, item := range subdomains {
		if strings.EqualFold(strings.TrimSpace(item), domain) {
			return true
		}
	}
	return false
}

// effectiveZone 返回 domain 实际写入的 DNS 区域。
func effectiveZone(domain string, domains, subdomains []string) string {
	domain = strings.TrimSpace(domain)
	if !isSubdomainSelected(domain, domains, subdomains) {
		return domain
	}
	if parent := zoneForDomain(domain, domains); !strings.EqualFold(parent, domain) {
		return effectiveZone(parent, domains, subdomains)
	}
	// 清单里没有父域时按直接父域算：support.test.com 相对 test.com；
	// 去掉最左标签后只剩一段（如 test.com 的 com）不算有效父域。
	if dot := strings.Index(domain, "."); dot > 0 {
		rest := domain[dot+1:]
		if strings.Contains(rest, ".") {
			return rest
		}
	}
	return domain
}

// qualifyHost 把相对主机名按父区域补上子域前缀：根记录 @ 变成前缀本身，
// 其余记录变成 <host>.<前缀>（smtp → smtp.support）。
func qualifyHost(host, prefix string) string {
	host = strings.TrimSpace(host)
	if prefix == "" {
		return host
	}
	if host == "@" {
		return prefix
	}
	return host + "." + prefix
}

// GenerateDKIMKey 生成一对 DKIM 密钥；私钥只在这里回给向导，随后进密文设置项。
func (s *SetupService) GenerateDKIMKey() (string, string, error) {
	privatePEM, publicRecord, err := cert.GenerateDKIMKey()
	if err != nil {
		return "", "", err
	}
	return privatePEM, publicRecord, nil
}

// StartCertificateJob 起一个证书签发任务；向导靠轮询任务状态看进度。
// 挑战方式只有 HTTP-01。
func (s *SetupService) StartCertificateJob(domains []string, contactEmail string) (*cert.Job, error) {
	if s.certs == nil {
		return nil, fmt.Errorf("证书签发未接线")
	}
	contactEmail = strings.TrimSpace(contactEmail)
	if contactEmail == "" {
		// 证书机构要一个能联系到人的邮箱；留空就用收信域名的 postmaster，
		// 留成 postmaster@localhost 会被机构以「联系邮箱非法」拒掉。
		if len(domains) == 0 {
			return nil, fmt.Errorf("没有可签发的域名，无法确定证书机构的联系邮箱")
		}
		contactEmail = "postmaster@" + strings.TrimSpace(domains[0])
	}
	job, err := s.certs.StartJob(domains, contactEmail)
	if err != nil {
		return nil, err
	}
	return job, nil
}

// CertificateJob 取签发任务状态；任务不存在返回错误。
func (s *SetupService) CertificateJob(id string) (*cert.Job, error) {
	if s.certs == nil {
		return nil, fmt.Errorf("证书签发未接线")
	}
	job := s.certs.Job(id)
	if job == nil {
		return nil, fmt.Errorf("证书签发任务 %s 不存在", id)
	}
	return job, nil
}

// publicURLHost 从公开访问 URL 里取主机名；取不到就是空串（没有 Web 域名可配 DNS）。
func publicURLHost(cfg *config.Config) string {
	raw := strings.TrimSpace(cfg.Core.PublicURL)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	return host
}

// isPublicDomain 判断主机名是不是可发布的真域名：localhost 与不带点的名字不是。
func isPublicDomain(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" || !strings.Contains(host, ".") {
		return false
	}
	return !strings.EqualFold(host, "localhost")
}

// DetectPublicIP 探测本机出网 IP：用 UDP 连接取本地地址，不发任何包。
// NAT 后面拿到的是内网地址，向导里让用户按实际对外地址改。
func DetectPublicIP() (string, error) {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "", fmt.Errorf("探测本机出网 IP 失败，请在表单里手填公网 IP: %w", err)
	}
	defer conn.Close()
	host, _, err := net.SplitHostPort(conn.LocalAddr().String())
	if err != nil {
		return "", fmt.Errorf("解析本机出网地址: %w", err)
	}
	if host == "" {
		return "", fmt.Errorf("探测不到本机出网 IP，请在表单里手填公网 IP")
	}
	return host, nil
}

// CertificateDomains 列出要签进证书的域名（按当前生效配置）。
func (s *SetupService) CertificateDomains() ([]string, error) {
	if s.settings == nil {
		return nil, fmt.Errorf("初始化向导未接线设置管理器")
	}
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return nil, fmt.Errorf("设置快照为空")
	}
	return s.CertificateDomainsFor(cfg.MailServer.Domains)
}

// CertificateDomainsFor 按传入的收信域名列出要签进证书的域名：每个收信域名的 smtp / imap / pop 子域。
// 收信域名本身不签：产品配套的 DNS 里 MX 指向 smtp.<域名>、客户端连 imap./pop./smtp.，
// TLS 对手方只会是这三个主机名。把 MX 指到裸域名属于自担后果——证书对不上所连主机名，STARTTLS 校验会失败。
// 公开访问 URL 的主机名也不在其中：Web 的 HTTPS 由前置代理终结。
// domains 为空时按当前生效配置取；向导期配置还没落库，调用方要把用户填的域名传进来。
func (s *SetupService) CertificateDomainsFor(domains []string) ([]string, error) {
	if s.settings == nil {
		return nil, fmt.Errorf("初始化向导未接线设置管理器")
	}
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return nil, fmt.Errorf("设置快照为空")
	}
	out := []string{}
	seen := map[string]bool{}
	add := func(domain string) {
		domain = strings.TrimSpace(domain)
		if domain == "" || seen[domain] {
			return
		}
		seen[domain] = true
		out = append(out, domain)
	}
	for _, domain := range domains {
		domain = strings.TrimSpace(domain)
		if domain == "" {
			continue
		}
		add("smtp." + domain)
		add("imap." + domain)
		add("pop." + domain)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("没有可签发的域名：先填收信域名")
	}
	return out, nil
}
