package mail

import (
	"fmt"
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// 站内邮箱地址由账号和收信域名拼出来，不看用户资料里的邮箱：
// 用户在这个邮件服务里的身份就是账号，admin 的邮箱就是 admin@主域名。

// mailboxAddress 拼出用户的站内邮箱地址：用户名@主域名。
// 没配收信域名就没有主域名，发信地址无从确定，直接失败。
func (s *MailService) mailboxAddress(user *domain.User) (string, error) {
	primary := primaryDomain(s.settings().Domains)
	if primary == "" {
		return "", fmt.Errorf("%w: 没有配置收信域名，发件人地址无从确定", faults.ErrMailFromUnusable)
	}
	return strings.TrimSpace(user.Username) + "@" + primary, nil
}

// primaryDomain 取收信域名列表里的第一个作为主域名：发件人地址固定用它。
func primaryDomain(domains []string) string {
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" {
			return d
		}
	}
	return ""
}
