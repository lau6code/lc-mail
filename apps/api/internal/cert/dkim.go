package cert

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
)

// DKIM 密钥默认用 Ed25519：签名的私钥短（几十字节），配置项与备份都好带；
// 私钥编码统一用 PKCS#8 的 PEM（"PRIVATE KEY" 头）。
const (
	dkimKeyTypeEd25519 = "ed25519"
	dkimKeyTypeRSA     = "rsa"
)

// GenerateDKIMKey 生成一对 DKIM 密钥：返回私钥 PEM 与可发布到 DNS 的公钥记录。
func GenerateDKIMKey() (privatePEM string, publicRecord string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("生成 Ed25519 密钥: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", fmt.Errorf("编码 DKIM 私钥: %w", err)
	}
	privatePEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	publicRecord = "v=DKIM1; k=" + dkimKeyTypeEd25519 + "; p=" +
		base64.StdEncoding.EncodeToString(pub)
	return privatePEM, publicRecord, nil
}

// DKIMPublicRecord 从私钥推出 DNS 要发布的 DKIM 公钥记录；
// 私钥不是受支持的格式就直接报错——猜不出公钥就等于让用户发一封签不出名的信。
func DKIMPublicRecord(privatePEM string) (string, error) {
	key, err := parsePrivateKey(privatePEM)
	if err != nil {
		return "", err
	}
	switch k := key.(type) {
	case ed25519.PrivateKey:
		pub, ok := k.Public().(ed25519.PublicKey)
		if !ok {
			return "", fmt.Errorf("Ed25519 私钥推导不出公钥")
		}
		return "v=DKIM1; k=" + dkimKeyTypeEd25519 + "; p=" +
			base64.StdEncoding.EncodeToString(pub), nil
	case *rsa.PrivateKey:
		der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			return "", fmt.Errorf("编码 RSA 公钥: %w", err)
		}
		return "v=DKIM1; k=" + dkimKeyTypeRSA + "; p=" +
			base64.StdEncoding.EncodeToString(der), nil
	default:
		return "", fmt.Errorf("不支持的 DKIM 私钥类型 %T（支持 Ed25519 与 RSA）", key)
	}
}

func parsePrivateKey(privatePEM string) (any, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(privatePEM)))
	if block == nil {
		return nil, fmt.Errorf("DKIM 私钥不是合法的 PEM")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	return nil, fmt.Errorf("解析 DKIM 私钥: 只支持 PKCS#8 与 PKCS#1 的 RSA 私钥、Ed25519 私钥")
}
