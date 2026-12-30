package mail

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTLSCertificateReload 守住「续签后运行中的端口用上新证书」这件事：
// 换了证书不生效，客户端就一直拿着过期的那张握手，直到证书到期才炸。
func TestTLSCertificateReload(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "certificate.pem")
	keyPath := filepath.Join(dir, "private.key")
	writeSelfSignedCert(t, certPath, keyPath, "first")

	certs, err := newTLSCertificate(certPath, keyPath)
	if err != nil {
		t.Fatalf("装载证书失败: %v", err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", certs.config())
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				tlsConn := conn.(*tls.Conn)
				_ = tlsConn.Handshake()
				tlsConn.Close()
			}()
		}
	}()

	if got := peerCommonName(t, listener.Addr().String()); got != "first" {
		t.Fatalf("首次握手拿到 %q，期望 first", got)
	}

	writeSelfSignedCert(t, certPath, keyPath, "second")
	if err := certs.reload(); err != nil {
		t.Fatalf("重载失败: %v", err)
	}
	if got := peerCommonName(t, listener.Addr().String()); got != "second" {
		t.Fatalf("重载后握手拿到 %q，期望 second", got)
	}

	// 证书与私钥对不上时必须报错，并且继续用原来那张：换不上不能装作换好了。
	writeSelfSignedCert(t, keyPath, keyPath, "other")
	if err := certs.reload(); err == nil {
		t.Fatalf("私钥与证书对不上时重载应当报错")
	}
	if got := peerCommonName(t, listener.Addr().String()); got != "second" {
		t.Fatalf("重载失败后握手拿到 %q，期望仍是 second", got)
	}
}

// writeSelfSignedCert 写一张自签证书与它的私钥：CN 用来看握到的到底是不是这张。
func writeSelfSignedCert(t *testing.T, certPath, keyPath, commonName string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成私钥失败: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("签发证书失败: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("编码私钥失败: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		t.Fatalf("写证书失败: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("写私钥失败: %v", err)
	}
}

// peerCommonName 连上去握手，取服务端证书的 CN。
func peerCommonName(t *testing.T, addr string) string {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("握手失败: %v", err)
	}
	defer conn.Close()
	peer := conn.ConnectionState().PeerCertificates
	if len(peer) == 0 {
		t.Fatalf("没拿到服务端证书")
	}
	return peer[0].Subject.CommonName
}
