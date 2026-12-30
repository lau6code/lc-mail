package mail

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/netip"
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// RejectRuleInput 是建拒收规则与整条替换规则的入参。
type RejectRuleInput struct {
	Kind    string
	Value   string
	Note    string
	Enabled bool
}

// ListRejects 列全部拒收规则。
func (s *MailService) ListRejectRules(ctx context.Context) ([]domain.MailRejectRule, error) {
	items, err := s.db.ListMailRejectRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("列拒收规则: %w", err)
	}
	return items, nil
}

// CreateReject 校验并保存一条拒收规则。
func (s *MailService) CreateRejectRule(ctx context.Context, actorID int64, input RejectRuleInput) (*domain.MailRejectRule, error) {
	kind, value, note, err := normalizeRejectRuleInput(input)
	if err != nil {
		return nil, err
	}
	item := &domain.MailRejectRule{
		Kind:      kind,
		Value:     value,
		Note:      note,
		Enabled:   input.Enabled,
		CreatedBy: actorID,
	}
	if _, err := s.db.CreateMailRejectRule(ctx, item); err != nil {
		if store.IsDuplicate(err) {
			return nil, fmt.Errorf("%w: 已存在同类型的同名规则 %q", faults.ErrMailRejectRuleInvalid, value)
		}
		return nil, fmt.Errorf("建拒收规则 %q: %w", value, err)
	}
	return item, nil
}

// UpdateReject 整条替换一条拒收规则；created_by 记录首建人，更新不改它。
func (s *MailService) UpdateRejectRule(ctx context.Context, id int64, input RejectRuleInput) (*domain.MailRejectRule, error) {
	item, err := s.db.GetMailRejectRule(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: %d", faults.ErrMailRejectRuleNotFound, id)
		}
		return nil, fmt.Errorf("取拒收规则 %d: %w", id, err)
	}
	kind, value, note, err := normalizeRejectRuleInput(input)
	if err != nil {
		return nil, err
	}
	item.Kind = kind
	item.Value = value
	item.Note = note
	item.Enabled = input.Enabled
	if err := s.db.UpdateMailRejectRule(ctx, item); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: %d", faults.ErrMailRejectRuleNotFound, id)
		}
		if store.IsDuplicate(err) {
			return nil, fmt.Errorf("%w: 已存在同类型的同名规则 %q", faults.ErrMailRejectRuleInvalid, value)
		}
		return nil, fmt.Errorf("更新拒收规则 %d: %w", id, err)
	}
	return item, nil
}

// DeleteReject 删一条拒收规则。
func (s *MailService) DeleteRejectRule(ctx context.Context, id int64) error {
	if err := s.db.DeleteMailRejectRule(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: %d", faults.ErrMailRejectRuleNotFound, id)
		}
		return fmt.Errorf("删拒收规则 %d: %w", id, err)
	}
	return nil
}

// normalizeRejectRuleInput 校验并规整一条拒收规则：类型、取值、备注。
func normalizeRejectRuleInput(input RejectRuleInput) (kind string, value string, note string, err error) {
	kind = strings.TrimSpace(input.Kind)
	switch kind {
	case domain.MailRejectRuleKindDomain, domain.MailRejectRuleKindEmail, domain.MailRejectRuleKindIP:
	default:
		return "", "", "", fmt.Errorf("%w: 类型 %q 不在枚举内（domain / email / ip）",
			faults.ErrMailRejectRuleInvalid, input.Kind)
	}

	raw := strings.TrimSpace(input.Value)
	if raw == "" {
		return "", "", "", fmt.Errorf("%w: 取值不能为空", faults.ErrMailRejectRuleInvalid)
	}
	switch kind {
	case domain.MailRejectRuleKindDomain:
		value, err = normalizeRejectRuleDomain(raw)
	case domain.MailRejectRuleKindEmail:
		value, err = normalizeRejectRuleEmail(raw)
	case domain.MailRejectRuleKindIP:
		value, err = normalizeRejectRuleIP(raw)
	}
	if err != nil {
		return "", "", "", fmt.Errorf("%w: %v", faults.ErrMailRejectRuleInvalid, err)
	}

	note = strings.TrimSpace(input.Note)
	return kind, value, note, nil
}

// normalizeRejectRuleDomain 规整域名取值：不能带 @ 与空白，统一小写。
func normalizeRejectRuleDomain(raw string) (string, error) {
	if strings.ContainsAny(raw, "@ \t\r\n:") {
		return "", fmt.Errorf("域名 %q 不能带 @、冒号或空白", raw)
	}
	if !strings.Contains(raw, ".") {
		return "", fmt.Errorf("域名 %q 至少要有一段域名加顶级域", raw)
	}
	return strings.ToLower(raw), nil
}

// normalizeRejectRuleEmail 规整邮箱取值：只接受纯邮箱地址，统一小写。
func normalizeRejectRuleEmail(raw string) (string, error) {
	parsed, err := mail.ParseAddress(raw)
	if err != nil || parsed.Address != raw {
		return "", fmt.Errorf("邮箱 %q 不是合法的邮箱地址", raw)
	}
	return strings.ToLower(raw), nil
}

// normalizeRejectRuleIP 规整 IP 取值：单个 IP 或 CIDR 网段。
func normalizeRejectRuleIP(raw string) (string, error) {
	if _, err := netip.ParsePrefix(raw); err == nil {
		return raw, nil
	}
	if _, err := netip.ParseAddr(raw); err == nil {
		return raw, nil
	}
	return "", fmt.Errorf("IP %q 不是合法的 IP 地址或 CIDR 网段", raw)
}

// rejectRuleEntry 是匹配器编译所需的最小规则形状：全局规则与个人规则都转成它再编译。
type rejectRuleEntry struct {
	ID    int64
	Kind  string
	Value string
}

// globalRejectRuleEntries 把全局拒收规则转成匹配器入参。
func globalRejectRuleEntries(items []domain.MailRejectRule) []rejectRuleEntry {
	entries := make([]rejectRuleEntry, 0, len(items))
	for _, item := range items {
		entries = append(entries, rejectRuleEntry{ID: item.ID, Kind: item.Kind, Value: item.Value})
	}
	return entries
}

// rejectRuleMatcher 是启用中的拒收规则编译后的匹配结构。
type rejectRuleMatcher struct {
	domains    map[string]struct{}
	emails     map[string]struct{}
	ipPrefixes []netip.Prefix
}

// newRejectRuleMatcher 把拒收规则编译成匹配结构；取值非法即报错，不静默跳过。
func newRejectRuleMatcher(items []rejectRuleEntry) (*rejectRuleMatcher, error) {
	matcher := &rejectRuleMatcher{
		domains: map[string]struct{}{},
		emails:  map[string]struct{}{},
	}
	for _, item := range items {
		value := strings.TrimSpace(item.Value)
		switch item.Kind {
		case domain.MailRejectRuleKindDomain:
			matcher.domains[strings.ToLower(value)] = struct{}{}
		case domain.MailRejectRuleKindEmail:
			matcher.emails[strings.ToLower(value)] = struct{}{}
		case domain.MailRejectRuleKindIP:
			prefix, err := netip.ParsePrefix(value)
			if err != nil {
				addr, addrErr := netip.ParseAddr(value)
				if addrErr != nil {
					return nil, fmt.Errorf("拒收规则 %d 的 IP %q 不合法: %w", item.ID, value, err)
				}
				prefix = netip.PrefixFrom(addr, addr.BitLen())
			}
			matcher.ipPrefixes = append(matcher.ipPrefixes, prefix.Masked())
		default:
			return nil, fmt.Errorf("拒收规则 %d 的类型 %q 不在枚举内", item.ID, item.Kind)
		}
	}
	return matcher, nil
}

// match 判定信封发件人与远端 IP 是否命中规则：先 IP，再邮箱，最后域名。
func (m *rejectRuleMatcher) match(from string, remoteIP net.IP) string {
	if remoteIP != nil {
		addr, ok := netip.AddrFromSlice(remoteIP)
		if ok {
			addr = addr.Unmap()
			for _, prefix := range m.ipPrefixes {
				if prefix.Contains(addr) {
					return domain.MailRejectRuleKindIP
				}
			}
		}
	}

	address := strings.TrimSpace(from)
	if address == "" {
		return ""
	}
	if _, ok := m.emails[strings.ToLower(address)]; ok {
		return domain.MailRejectRuleKindEmail
	}
	if _, ok := m.domains[strings.ToLower(mailDomain(address))]; ok {
		return domain.MailRejectRuleKindDomain
	}
	return ""
}

// rejectSender 判定这次投递是否命中拒收规则：返回命中的类型，未命中返回空串。
// 查库失败把错误返回给调用方——查不到规则不等于没有规则，不能放行。
func (s *MailService) rejectRuleSender(ctx context.Context, from string, remoteIP net.IP) (string, error) {
	items, err := s.db.ListEnabledMailRejectRules(ctx)
	if err != nil {
		return "", fmt.Errorf("读拒收规则: %w", err)
	}
	matcher, err := newRejectRuleMatcher(globalRejectRuleEntries(items))
	if err != nil {
		return "", err
	}
	return matcher.match(from, remoteIP), nil
}
