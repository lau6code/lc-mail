package cert

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"
)

const (
	// challengeTokenTTL 是挑战令牌在内存里的存活时间。
	challengeTokenTTL = 2 * time.Hour
)

// DNSRecord 是要发布到 DNS 的记录；type/host/value 原样给用户填。
// Role 说明这条记录干什么用，界面据此显示说明文字（文案在语言包里，这里只给稳定的标识）。
type DNSRecord struct {
	Type  string `json:"type"`
	Host  string `json:"host"`
	Value string `json:"value"`
	TTL   int    `json:"ttl"`
	Role  string `json:"role"`
}

// DNS 记录的用途标识；界面按它显示说明文字。
const (
	// DNSRoleARoot 是域名本身指向本实例的 A 记录。
	DNSRoleARoot = "a_root"
	// DNSRoleASMTP 是 smtp 主机的 A 记录。
	DNSRoleASMTP = "a_smtp"
	// DNSRoleAIMAP 是 imap 主机的 A 记录。
	DNSRoleAIMAP = "a_imap"
	// DNSRoleAPOP 是 pop 主机的 A 记录。
	DNSRoleAPOP = "a_pop"
	// DNSRoleAWeb 是 Web 主机指向本实例的 A 记录。
	DNSRoleAWeb = "a_web"
	// DNSRoleMX 是邮件路由记录。
	DNSRoleMX = "mx"
	// DNSRoleSPF 是发信授权记录。
	DNSRoleSPF = "spf"
	// DNSRoleDKIM 是签名公钥记录。
	DNSRoleDKIM = "dkim"
)

// JobState 是签发任务的状态。
type JobState string

const (
	// JobRunning 正在与签发机构交互。
	JobRunning JobState = "running"
	// JobSucceeded 证书已签发并落盘。
	JobSucceeded JobState = "succeeded"
	// JobFailed 签发失败，Message 里是真实原因。
	JobFailed JobState = "failed"
)

// Job 是一次证书签发任务的状态快照；向导靠轮询它显示进度。
type Job struct {
	ID      string   `json:"id"`
	Domains []string `json:"domains"`
	State   JobState `json:"state"`
	Message string   `json:"message"`
	Info    *Info    `json:"info,omitempty"`
	// UpdatedAt 是最后变化时间。
	UpdatedAt time.Time `json:"updated_at"`
}

type httpChallenge struct {
	keyAuth  string
	expireAt time.Time
}

// Options 是签发器的可选参数。
type Options struct {
	// CAURL 是证书签发机构的目录地址；留空用 lego 的默认（Let's Encrypt 生产环境）。
	// 换成 staging 环境可以在正式签发前把整条流程走一遍。
	CAURL string
	// ApplyCertificate 把运行中的证书换成磁盘上那张：签发或续签落盘后调用，
	// 之后每轮续签检查再调用一次（换上失败要靠下一轮重试）。
	// 返回错误表示没换上，签发任务与自动续签都按失败报出去。
	ApplyCertificate func() error
}

// Manager 管证书签发：ACME 账户密钥、挑战记录、签发任务。
type Manager struct {
	dataDir string
	logger  *slog.Logger
	caURL   string
	// applyCertificate 把运行中的证书换成磁盘上那张。
	applyCertificate func() error

	mu           sync.Mutex
	httpTokens   map[string]httpChallenge
	jobs         map[string]*Job
	jobSeq       int
	challengeTTL time.Duration
}

// NewManager 建签发管理器；logger 为空时用默认日志器。
func NewManager(dataDir string, logger *slog.Logger, opts Options) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	apply := opts.ApplyCertificate
	if apply == nil {
		// 没有调用方要换证书时不换：签发只管把证书落盘。
		apply = func() error { return nil }
	}
	return &Manager{
		dataDir:          dataDir,
		logger:           logger,
		caURL:            strings.TrimSpace(opts.CAURL),
		applyCertificate: apply,
		httpTokens:       map[string]httpChallenge{},
		jobs:             map[string]*Job{},
		challengeTTL:     challengeTokenTTL,
	}
}

// HTTPKeyAuth 取出 HTTP-01 挑战的应答内容；令牌不存在或过期返回 false。
func (m *Manager) HTTPKeyAuth(token string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.httpTokens[token]
	if !ok {
		return "", false
	}
	if time.Now().After(c.expireAt) {
		delete(m.httpTokens, token)
		return "", false
	}
	return c.keyAuth, true
}

func (m *Manager) setHTTPToken(token, keyAuth string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.httpTokens[token] = httpChallenge{keyAuth: keyAuth, expireAt: time.Now().Add(m.challengeTTL)}
}

func (m *Manager) clearHTTPToken(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.httpTokens, token)
}

// StartJob 起一个签发任务并立即返回；任务在后台跑，向导靠轮询 Job 拿进度。
// 挑战方式只有 HTTP-01：公网的 80 端口要把 /.well-known/acme-challenge/ 转到本实例。
func (m *Manager) StartJob(domains []string, contactEmail string) (*Job, error) {
	if len(domains) == 0 {
		return nil, fmt.Errorf("没有要签发的域名")
	}
	m.mu.Lock()
	m.jobSeq++
	job := &Job{
		ID:        fmt.Sprintf("cert-%d-%d", time.Now().Unix(), m.jobSeq),
		Domains:   append([]string{}, domains...),
		State:     JobRunning,
		Message:   "正在与证书签发机构交互",
		UpdatedAt: time.Now(),
	}
	m.jobs[job.ID] = job
	m.mu.Unlock()

	go m.run(job, contactEmail)
	return m.Job(job.ID), nil
}

// Job 取任务状态；任务不存在返回 nil。
func (m *Manager) Job(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[id]
	if !ok {
		return nil
	}
	cp := *job
	return &cp
}

func (m *Manager) updateJob(id string, fn func(job *Job)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[id]
	if !ok {
		return
	}
	fn(job)
	job.UpdatedAt = time.Now()
}

func (m *Manager) run(job *Job, contactEmail string) {
	if err := m.issueCertificate(job.Domains, contactEmail); err != nil {
		m.logger.Error("证书签发任务失败", "err", err)
		m.updateJob(job.ID, func(j *Job) {
			j.State = JobFailed
			j.Message = err.Error()
		})
		return
	}
	info, err := ReadInfo(m.dataDir)
	if err != nil {
		m.logger.Error("读回证书信息失败", "err", err)
	}
	m.updateJob(job.ID, func(j *Job) {
		j.State = JobSucceeded
		j.Message = "证书已签发"
		j.Info = info
	})
}

// issueCertificate 签发一张证书：拿到证书材料后落盘，再让运行中的证书换上新的。
// 落盘成功但换证书失败时报错：新证书已经在盘上，对外提供的还是旧的，
// 这件事必须报出去——只写盘不算换好了。
func (m *Manager) issueCertificate(domains []string, contactEmail string) error {
	certs, err := m.obtain(domains, contactEmail)
	if err != nil {
		return err
	}
	if err := Write(m.dataDir, certs.Certificate, certs.PrivateKey, certs.IssuerCertificate); err != nil {
		return fmt.Errorf("落盘证书: %w", err)
	}
	if err := m.applyCertificate(); err != nil {
		return fmt.Errorf("证书已落盘，但运行中的服务没能换上新证书: %w", err)
	}
	return nil
}

// Obtain 签发一张证书并落盘，返回落盘后读回的证书信息。自动续签走这条。
func (m *Manager) Obtain(domains []string, contactEmail string) (*Info, error) {
	if err := m.issueCertificate(domains, contactEmail); err != nil {
		return nil, err
	}
	return ReadInfo(m.dataDir)
}

func (m *Manager) obtain(domains []string, contactEmail string) (*certificate.Resource, error) {
	user, err := m.accountUser(contactEmail)
	if err != nil {
		return nil, err
	}
	cfg := lego.NewConfig(user)
	cfg.UserAgent = "lc-mail"
	cfg.Certificate.KeyType = certcrypto.EC256
	if m.caURL != "" {
		cfg.CADirURL = m.caURL
	}
	client, err := lego.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("初始化 ACME 客户端: %w", err)
	}
	if err := client.Challenge.SetHTTP01Provider(&httpProvider{m: m}); err != nil {
		return nil, fmt.Errorf("挂 HTTP-01 挑战: %w", err)
	}
	reg, regErr := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
	if regErr != nil {
		// 账户已存在时注册会失败：解析已有账户即可，不当成致命错误。
		existing, resolveErr := client.Registration.ResolveAccountByKey()
		if resolveErr != nil {
			// 两个错误都要给：只报后一个会把「注册被拒」的真实原因盖掉。
			return nil, fmt.Errorf("注册 ACME 账户失败: %w（解析已有账户也失败: %v）", regErr, resolveErr)
		}
		reg = existing
	}
	user.registration = reg

	certs, err := client.Certificate.Obtain(certificate.ObtainRequest{
		Domains: domains,
		Bundle:  true,
	})
	if err != nil {
		return nil, fmt.Errorf("签发证书: %w", err)
	}
	return certs, nil
}

// acmeUser 是 lego 要求的账户对象；注册信息保存在 ACME 账户密钥对应的服务器端。
type acmeUser struct {
	email        string
	registration *registration.Resource
	key          crypto.PrivateKey
}

func (u *acmeUser) GetEmail() string                        { return u.email }
func (u *acmeUser) GetRegistration() *registration.Resource { return u.registration }
func (u *acmeUser) GetPrivateKey() crypto.PrivateKey        { return u.key }

// accountUser 读账户密钥（没有就生成一对并落盘），再组装 ACME 账户对象。
func (m *Manager) accountUser(contactEmail string) (*acmeUser, error) {
	key, err := m.loadOrCreateAccountKey()
	if err != nil {
		return nil, err
	}
	email := contactEmail
	if email == "" {
		email = "postmaster@localhost"
	}
	return &acmeUser{email: email, key: key}, nil
}

func (m *Manager) loadOrCreateAccountKey() (crypto.PrivateKey, error) {
	path := AccountKeyPath(m.dataDir)
	raw, err := os.ReadFile(path)
	if err == nil {
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil, fmt.Errorf("ACME 账户密钥 %s 不是合法的 PEM", path)
		}
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析 ACME 账户密钥 %s: %w", path, err)
		}
		return key, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读 ACME 账户密钥 %s: %w", path, err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("生成 ACME 账户密钥: %w", err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("编码 ACME 账户密钥: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("建目录 %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), secretFileMode); err != nil {
		return nil, fmt.Errorf("写 ACME 账户密钥 %s: %w", path, err)
	}
	return key, nil
}

// httpProvider 把 HTTP-01 挑战的应答记在内存里，由 /.well-known/acme-challenge/ 端点回给签发机构。
type httpProvider struct {
	m *Manager
}

func (p *httpProvider) Present(domain, token, keyAuth string) error {
	p.m.setHTTPToken(token, keyAuth)
	return nil
}

func (p *httpProvider) CleanUp(domain, token, keyAuth string) error {
	p.m.clearHTTPToken(token)
	return nil
}
