package mail

import (
	"crypto/tls"
	"fmt"
	"strings"
	"sync"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// tlsCertificate 持有对外提供的 TLS 证书：提交端口的 STARTTLS、POP3 的 STLS 与
// IMAP、SMTPS、POP3S 的隐式 TLS 共用这一份。
// 证书换新后只换这里：新的连接立刻用新证书，已经建好的连接继续用旧证书——
// 这是 TLS 的既有语义，换证书不踢已经连上的客户端。
type tlsCertificate struct {
	mu sync.RWMutex
	// certPath 与 keyPath 是证书与私钥的文件路径：装载时定下，换证书时照着重读。
	certPath string
	keyPath  string
	// current 是当前对外提供的证书。
	current *tls.Certificate
	// serverConfig 是交给 TLS 栈的配置：握手时按 GetCertificate 取当前证书。
	serverConfig *tls.Config
}

// newTLSCertificate 读盘上的证书与私钥，备着对外提供。
func newTLSCertificate(certPath, keyPath string) (*tlsCertificate, error) {
	certs := &tlsCertificate{certPath: certPath, keyPath: keyPath}
	certs.serverConfig = &tls.Config{
		GetCertificate: certs.getCertificate,
		MinVersion:     tls.VersionTLS12,
	}
	if err := certs.reload(); err != nil {
		return nil, fmt.Errorf("%w: %w", faults.ErrMailServerMisconfigured, err)
	}
	return certs, nil
}

// getCertificate 交出当前证书：TLS 栈每次握手都问一次，所以换证书后新连接立刻用新的。
func (t *tlsCertificate) getCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.current, nil
}

// config 交出交给 TLS 栈的配置；没配证书时是 nil，表示这个端口不提供 TLS。
func (t *tlsCertificate) config() *tls.Config {
	if t == nil {
		return nil
	}
	return t.serverConfig
}

// reload 重读盘上的证书与私钥并换上新的：证书重新签发或续签落盘后调用。
// 读不出来保留旧的那张并报错：旧的那张还没过期，端口还能继续用，
// 但换不上这件事必须报出去，不能装作换好了。
func (t *tlsCertificate) reload() error {
	pair, err := tls.LoadX509KeyPair(t.certPath, t.keyPath)
	if err != nil {
		return fmt.Errorf("读 TLS 证书 %s: %w", t.certPath, err)
	}
	t.mu.Lock()
	t.current = &pair
	t.mu.Unlock()
	return nil
}

// tlsCertificateFor 按配置装载对外提供的证书；两项路径都留空表示不提供 TLS。
func tlsCertificateFor(cfg config.MailServerConfig) (*tlsCertificate, error) {
	certPath := strings.TrimSpace(cfg.TLSCert)
	keyPath := strings.TrimSpace(cfg.TLSKey)
	if certPath == "" && keyPath == "" {
		return nil, nil
	}
	if certPath == "" || keyPath == "" {
		return nil, fmt.Errorf("%w: tls_cert 与 tls_key 必须同时配置", faults.ErrMailServerMisconfigured)
	}
	return newTLSCertificate(certPath, keyPath)
}
