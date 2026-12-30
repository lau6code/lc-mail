package mail

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// ListUserRejectRules 列本人的个人拒收规则。
func (s *MailService) ListUserRejectRules(ctx context.Context, userID int64) ([]domain.MailUserRejectRule, error) {
	items, err := s.db.ListUserMailRejectRules(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("列个人拒收规则: %w", err)
	}
	return items, nil
}

// CreateUserRejectRule 校验并保存本人的一条个人拒收规则；取值校验与全局规则共用一份。
func (s *MailService) CreateUserRejectRule(ctx context.Context, userID int64, input RejectRuleInput) (*domain.MailUserRejectRule, error) {
	kind, value, note, err := normalizeRejectRuleInput(input)
	if err != nil {
		return nil, err
	}
	item := &domain.MailUserRejectRule{
		UserID:  userID,
		Kind:    kind,
		Value:   value,
		Note:    note,
		Enabled: input.Enabled,
	}
	if _, err := s.db.CreateUserMailRejectRule(ctx, item); err != nil {
		if store.IsDuplicate(err) {
			return nil, fmt.Errorf("%w: 已存在同类型的同名规则 %q", faults.ErrMailRejectRuleInvalid, value)
		}
		return nil, fmt.Errorf("建个人拒收规则 %q: %w", value, err)
	}
	return item, nil
}

// UpdateUserRejectRule 整条替换本人的一条个人拒收规则；不是本人的按不存在处理。
func (s *MailService) UpdateUserRejectRule(ctx context.Context, userID, id int64, input RejectRuleInput) (*domain.MailUserRejectRule, error) {
	item, err := s.db.GetUserMailRejectRule(ctx, userID, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: %d", faults.ErrMailRejectRuleNotFound, id)
		}
		return nil, fmt.Errorf("取个人拒收规则 %d: %w", id, err)
	}
	kind, value, note, err := normalizeRejectRuleInput(input)
	if err != nil {
		return nil, err
	}
	item.Kind = kind
	item.Value = value
	item.Note = note
	item.Enabled = input.Enabled
	if err := s.db.UpdateUserMailRejectRule(ctx, item); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: %d", faults.ErrMailRejectRuleNotFound, id)
		}
		if store.IsDuplicate(err) {
			return nil, fmt.Errorf("%w: 已存在同类型的同名规则 %q", faults.ErrMailRejectRuleInvalid, value)
		}
		return nil, fmt.Errorf("更新个人拒收规则 %d: %w", id, err)
	}
	return item, nil
}

// DeleteUserRejectRule 删本人的一条个人拒收规则；不是本人的按不存在处理。
func (s *MailService) DeleteUserRejectRule(ctx context.Context, userID, id int64) error {
	if err := s.db.DeleteUserMailRejectRule(ctx, userID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: %d", faults.ErrMailRejectRuleNotFound, id)
		}
		return fmt.Errorf("删个人拒收规则 %d: %w", id, err)
	}
	return nil
}

// rejectRecipientSender 判定某个信封收件人是否命中其归属用户的个人拒收规则。
// 收件人解析不出归属用户时没有个人规则可判，返回空串交给现有未知收件人流程处理。
func (s *MailService) rejectRecipientSender(ctx context.Context, recipient, from string, remoteIP net.IP) (string, error) {
	owner, err := s.db.MailboxOwner(ctx, localPart(recipient))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", nil
		}
		return "", fmt.Errorf("查收件人 %q 的邮箱归属: %w", recipient, err)
	}
	return s.userRejectRuleSender(ctx, owner.ID, from, remoteIP)
}

// userRejectRuleSender 判定某用户是否命中其个人拒收规则：返回命中的类型，未命中返回空串。
// 查库失败把错误返回给调用方——查不到规则不等于没有规则，不能放行。
func (s *MailService) userRejectRuleSender(ctx context.Context, userID int64, from string, remoteIP net.IP) (string, error) {
	items, err := s.db.ListEnabledUserMailRejectRules(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("读用户 %d 的个人拒收规则: %w", userID, err)
	}
	entries := make([]rejectRuleEntry, 0, len(items))
	for _, item := range items {
		entries = append(entries, rejectRuleEntry{ID: item.ID, Kind: item.Kind, Value: item.Value})
	}
	matcher, err := newRejectRuleMatcher(entries)
	if err != nil {
		return "", err
	}
	return matcher.match(from, remoteIP), nil
}
