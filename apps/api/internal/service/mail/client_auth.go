package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/crypto"
	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// verifyClientLogin 是邮件客户端协议(IMAP LOGIN / POP3 PASS / SMTP AUTH)共用的认证入口。
// 账号 = users.username,也接受站内邮箱地址形式 users.username@收信域名;
// 凭据 = 登录口令(本地口令或 LDAP),或以 lc_ 前缀开头的读写个人令牌。
// 只读令牌不开放给邮件协议:IMAP/POP3 会话能改已读、删信,语义与读写令牌对齐,
// 只读令牌专供 HTTP API 的读端点。
func (s *MailService) verifyClientLogin(ctx context.Context, account, secret string) (*domain.User, error) {
	username := s.stripMailDomainSuffix(account)
	if crypto.IsUserToken(secret) {
		return s.verifyClientTokenLogin(ctx, username, secret)
	}
	result, err := s.auth.VerifyCredentials(ctx, username, secret)
	if err != nil {
		return nil, err
	}
	return result.User, nil
}

// stripMailDomainSuffix 只在账号形如 `本地部分@已配置收信域名` 时剥掉域名。
// 用户名本身允许含 @,不命中的域名一律原样保留,避免把别人的账号模糊剥成能登录的名字。
func (s *MailService) stripMailDomainSuffix(account string) string {
	local, domainPart := splitAddress(account)
	if local == "" || domainPart == "" {
		return account
	}
	for _, d := range s.settings().Domains {
		if strings.EqualFold(domainPart, d) {
			return local
		}
	}
	return account
}

// verifyClientTokenLogin 校验「个人令牌当邮件客户端口令」:令牌必须有效、属主与账号一致、范围是读写。
// 口令路径的失败计数与锁定由 VerifyCredentials 内部完成;令牌路径在这里接同一把 LoginGuard,
// 否则换成令牌就成了绕过锁定的旁路。
func (s *MailService) verifyClientTokenLogin(ctx context.Context, username, rawToken string) (*domain.User, error) {
	if s.tokens == nil {
		return nil, fmt.Errorf("%w: 邮件客户端令牌认证要求接线令牌服务", faults.ErrAuthUnavailable)
	}
	if err := s.guard.Check(ctx, username); err != nil {
		return nil, err
	}
	recordFailure := func() {
		if ferr := s.guard.RecordFailure(ctx, username); ferr != nil {
			s.logger.Error("记录登录失败计数失败", "user", username, "err", ferr)
		}
	}
	user, tok, err := s.tokens.Verify(ctx, rawToken)
	if err != nil {
		if errors.Is(err, faults.ErrInvalidToken) {
			recordFailure()
			return nil, fmt.Errorf("%w: 令牌无效", faults.ErrInvalidCredentials)
		}
		return nil, err
	}
	if user.Username != username {
		recordFailure()
		return nil, fmt.Errorf("%w: 令牌属主与账号不符", faults.ErrInvalidCredentials)
	}
	if tok.Scope != domain.TokenScopeReadWrite {
		// 令牌真实存在、只是范围不够,不构成暴力破解信号,不计入锁定失败,但要留下可观测记录。
		s.logger.Warn("邮件客户端登录被拒:只读令牌仅用于邮件 HTTP API", "username", username, "token_name", tok.Name)
		return nil, fmt.Errorf("%w: 只读令牌不能当邮件客户端口令", faults.ErrInvalidCredentials)
	}
	if serr := s.guard.RecordSuccess(ctx, username); serr != nil {
		s.logger.Error("清除登录失败计数失败", "user", username, "err", serr)
	}
	return user, nil
}
