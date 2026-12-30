// Package cert 是证书与签名密钥材料：ACME 自动签发（HTTP-01 挑战）、证书落盘与读取、DKIM 密钥生成。
package cert

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// 证书与密钥的落盘位置；都在数据目录下，容器重建不丢。
func AccountKeyPath(dataDir string) string {
	return filepath.Join(dataDir, "config", "acme", "account.key")
}

func CertificatePath(dataDir string) string {
	return filepath.Join(dataDir, "config", "tls", "certificate.pem")
}

func PrivateKeyPath(dataDir string) string {
	return filepath.Join(dataDir, "config", "tls", "private.key")
}

func IssuerPath(dataDir string) string {
	return filepath.Join(dataDir, "config", "tls", "issuer.pem")
}

// 私钥与证书是凭据，不能被同组用户读到。
const (
	secretFileMode os.FileMode = 0o600
	certFileMode   os.FileMode = 0o644
)

// RenewBefore 是提前续签的余量：证书只剩这么多天就重新签发，
// 免得续签请求卡在网络故障上时证书先过期。
const RenewBefore = 30 * 24 * time.Hour

// Info 是证书的对外描述；向导用它显示"证书还剩多少天"。
type Info struct {
	Domains   []string  `json:"domains"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	// DaysLeft 是剩余天数；负数表示已过期。
	DaysLeft int `json:"days_left"`
	// Issuer 是签发机构名。
	Issuer string `json:"issuer"`
}

// ReadInfo 读磁盘上的证书；没有证书不是错误，返回 nil。
func ReadInfo(dataDir string) (*Info, error) {
	pair, err := tls.LoadX509KeyPair(CertificatePath(dataDir), PrivateKeyPath(dataDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读证书与私钥: %w", err)
	}
	if len(pair.Certificate) == 0 {
		return nil, fmt.Errorf("证书文件里没有证书")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("解析证书: %w", err)
	}
	return &Info{
		Domains:   leaf.DNSNames,
		NotBefore: leaf.NotBefore,
		NotAfter:  leaf.NotAfter,
		DaysLeft:  int(time.Until(leaf.NotAfter).Hours() / 24),
		Issuer:    leaf.Issuer.CommonName,
	}, nil
}

// Write 落盘证书、私钥与签发机构证书；先写临时文件再改名，避免中断时留下半张证书。
func Write(dataDir string, certPEM, keyPEM, issuerPEM []byte) error {
	if err := writeFile(CertificatePath(dataDir), certPEM, certFileMode); err != nil {
		return err
	}
	if err := writeFile(PrivateKeyPath(dataDir), keyPEM, secretFileMode); err != nil {
		return err
	}
	if len(issuerPEM) > 0 {
		if err := writeFile(IssuerPath(dataDir), issuerPEM, certFileMode); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("建目录 %s: %w", filepath.Dir(path), err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return fmt.Errorf("写临时文件 %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("改名 %s → %s: %w", tmp, path, err)
	}
	return nil
}
