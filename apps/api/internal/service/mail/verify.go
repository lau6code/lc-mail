package mail

import (
	"bytes"
	"errors"
	"net"
	"strings"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/mileusna/spf"
)

// verifyResult 是一次收信的校验结果。
type verifyResult struct {
	SPFPass   bool
	DKIMPass  bool
	SPFResult string
	DKIMNote  string
}

// checkSPF 校验发件人的 SPF：私网来源直接通过，没有 SPF 记录也按通过处理（与 PMail 一致）。
func checkSPF(ip net.IP, sender, helo string) (bool, string) {
	if ip == nil {
		return false, "取不到来源 IP"
	}
	if ip.IsPrivate() || ip.IsLoopback() {
		return true, "内网来源"
	}
	domain := mailDomain(sender)
	if domain == "" {
		domain = strings.TrimSpace(helo)
	}
	if domain == "" {
		return false, "取不到发件域名"
	}
	result := spf.CheckHost(ip, domain, sender, helo)
	switch result {
	case spf.Pass:
		return true, result.String()
	case spf.None:
		// 对方没发 SPF 记录，按放行处理；否则所有没配 SPF 的域都会被误杀。
		return true, result.String()
	default:
		return false, result.String()
	}
}

// checkDKIM 校验报文里的 DKIM 签名：没有签名或校验不通过都算未通过。
func checkDKIM(raw []byte) (bool, string) {
	verifications, err := dkim.Verify(bytes.NewReader(raw))
	if err != nil {
		return false, err.Error()
	}
	if len(verifications) == 0 {
		return false, errNoDKIMSignature.Error()
	}
	for _, v := range verifications {
		if v.Err == nil {
			return true, "签名 " + v.Domain
		}
	}
	return false, verifications[0].Err.Error()
}

// mailDomain 取地址的域名部分；地址为空或没有 @ 时返回空串。
// 域名是最后一个 @ 之后的部分：本地部分里可以出现 @（LDAP 账号名就是邮箱地址的情况），
// 按最后一个 @ 分才拆得开。
func mailDomain(address string) string {
	_, domain := splitAddress(address)
	return strings.ToLower(strings.TrimSpace(domain))
}

// localPart 取地址的本地部分；没有 @ 时返回原串。带引号的本地部分去掉引号。
func localPart(address string) string {
	local, _ := splitAddress(address)
	return unquoteLocalPart(local)
}

// splitAddress 按最后一个 @ 把地址拆成本地部分与域名部分。
func splitAddress(address string) (string, string) {
	address = strings.TrimSpace(address)
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return address, ""
	}
	return address[:at], address[at+1:]
}

// quotedAddress 把地址写成可以直接放进报文的形式：本地部分按需要加引号。
func quotedAddress(address string) string {
	local, domain := splitAddress(address)
	if domain == "" {
		return address
	}
	return quoteLocalPart(local) + "@" + domain
}

// quoteLocalPart 给本地部分按需要加引号（RFC 5321）：
// 本地部分里有 @、空白或特殊字符时，不加引号对方就没法正确解析。
func quoteLocalPart(local string) string {
	local = unquoteLocalPart(local)
	if local != "" && !strings.ContainsAny(local, "@ \t\r\n\"\\(),:;<>[]") &&
		!strings.HasPrefix(local, ".") && !strings.HasSuffix(local, ".") &&
		!strings.Contains(local, "..") {
		return local
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(local)
	return `"` + escaped + `"`
}

// unquoteLocalPart 去掉本地部分外面的双引号，并还原里面的转义。
func unquoteLocalPart(local string) string {
	local = strings.TrimSpace(local)
	if len(local) >= 2 && strings.HasPrefix(local, `"`) && strings.HasSuffix(local, `"`) {
		local = local[1 : len(local)-1]
	}
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(local)
}

// containsDomain 判断域名是否在收信域名列表里（大小写不敏感）。
func containsDomain(domains []string, domain string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return false
	}
	for _, d := range domains {
		if strings.EqualFold(strings.TrimSpace(d), domain) {
			return true
		}
	}
	return false
}

// errNoDKIMSignature 表示报文里没有 DKIM 签名。
var errNoDKIMSignature = errors.New("没有 DKIM 签名")
