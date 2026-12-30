package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// TokenPrefix 是用户令牌的固定前缀，认证路径据此区分令牌与会话/口令。
const TokenPrefix = "lc_"

// 用户令牌格式：lc_ + 32 字节随机数的 base64 RawURL 编码（无填充）。
// 判定必须与生成格式完全一致：只认前缀会把恰好以 lc_ 开头的登录口令
// 误路由进令牌分支——必然认证失败，还会被计入账号锁定。
const (
	userTokenRandomBytes = 32
	// base64.RawURLEncoding.EncodedLen(userTokenRandomBytes) 的结果。
	userTokenBodyLen = 43
)

// base64RawURLChars 是 base64 RawURL 的字符集：'-' 与 '_' 替代标准 base64 的 '+' 与 '/'。
const base64RawURLChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// 返回原始令牌、散列与展示前缀；原始令牌只出现这一次。
func GenerateUserToken() (raw, hash, prefix string, err error) {
	b := make([]byte, userTokenRandomBytes)
	if _, err := rand.Read(b); err != nil {
		return "", "", "", fmt.Errorf("生成用户令牌: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(b)
	raw = TokenPrefix + encoded
	hash = HashUserToken(raw)
	prefix = TokenPrefix + encoded[:6]
	return raw, hash, prefix, nil
}

// 用 SHA-256 而不是 bcrypt：令牌是 256 bit 随机数且每次 API 调用都要算，慢散列会打垮吞吐。
func HashUserToken(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

// IsUserToken 判定输入是否是完整格式的用户令牌：前缀、长度、字符集三者都必须吻合。
func IsUserToken(raw string) bool {
	if !strings.HasPrefix(raw, TokenPrefix) {
		return false
	}
	body := raw[len(TokenPrefix):]
	if len(body) != userTokenBodyLen {
		return false
	}
	for i := 0; i < len(body); i++ {
		if strings.IndexByte(base64RawURLChars, body[i]) < 0 {
			return false
		}
	}
	return true
}
