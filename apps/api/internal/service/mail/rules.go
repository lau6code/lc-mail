package mail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

// 规则条件字段、匹配方式与动作类型的合法取值（与邮件服务规格 §6.5 一致）。
const (
	ruleFieldFrom    = "from"
	ruleFieldTo      = "to"
	ruleFieldSubject = "subject"
	ruleFieldText    = "text"
	ruleFieldContent = "content"

	ruleOpContains = "contains"
	ruleOpEquals   = "equals"
	ruleOpRegex    = "regex"

	ruleActionMarkRead = "mark_read"
	ruleActionDelete   = "delete"
	ruleActionMove     = "move"
	ruleActionForward  = "forward"
)

// RuleInput 是建规则与整条替换规则的入参。
type RuleInput struct {
	Name       string
	Priority   int
	Enabled    bool
	Conditions []domain.MailRuleCondition
	Actions    []domain.MailRuleAction
}

// ListRules 列本人全部收信规则：priority 降序、id 升序。
func (s *MailService) ListRules(ctx context.Context, userID int64) ([]domain.MailRule, error) {
	rules, err := s.db.ListMailRules(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("列收信规则: %w", err)
	}
	return rules, nil
}

// CreateRule 校验并保存一条收信规则。
func (s *MailService) CreateRule(ctx context.Context, userID int64, input RuleInput) (*domain.MailRule, error) {
	rule := &domain.MailRule{
		UserID:     userID,
		Name:       input.Name,
		Priority:   input.Priority,
		Enabled:    input.Enabled,
		Conditions: input.Conditions,
		Actions:    input.Actions,
	}
	if err := s.validateRule(ctx, userID, rule); err != nil {
		return nil, err
	}
	if _, err := s.db.CreateMailRule(ctx, rule); err != nil {
		return nil, fmt.Errorf("建收信规则: %w", err)
	}
	return rule, nil
}

// UpdateRule 整条替换本人的收信规则：name / priority / enabled / conditions / actions 全量覆盖。
func (s *MailService) UpdateRule(ctx context.Context, userID, ruleID int64, input RuleInput) (*domain.MailRule, error) {
	rule, err := s.db.GetMailRule(ctx, userID, ruleID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 规则 %d", faults.ErrMailRuleNotFound, ruleID)
		}
		return nil, fmt.Errorf("取收信规则 %d: %w", ruleID, err)
	}
	rule.Name = input.Name
	rule.Priority = input.Priority
	rule.Enabled = input.Enabled
	rule.Conditions = input.Conditions
	rule.Actions = input.Actions
	if err := s.validateRule(ctx, userID, rule); err != nil {
		return nil, err
	}
	if err := s.db.UpdateMailRule(ctx, rule); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 规则 %d", faults.ErrMailRuleNotFound, ruleID)
		}
		return nil, fmt.Errorf("更新收信规则 %d: %w", ruleID, err)
	}
	return rule, nil
}

// DeleteRule 删本人的收信规则；别人的规则按不存在处理。
func (s *MailService) DeleteRule(ctx context.Context, userID, ruleID int64) error {
	if err := s.db.DeleteMailRule(ctx, userID, ruleID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 规则 %d", faults.ErrMailRuleNotFound, ruleID)
		}
		return fmt.Errorf("删收信规则 %d: %w", ruleID, err)
	}
	return nil
}

// validateRule 校验规则并在原对象上规整名称与动作字段；不合法一律回 mail_rule_invalid。
func (s *MailService) validateRule(ctx context.Context, userID int64, rule *domain.MailRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" {
		return fmt.Errorf("%w: 规则名不能为空", faults.ErrMailRuleInvalid)
	}
	if len(rule.Conditions) == 0 {
		return fmt.Errorf("%w: 至少要有一条条件", faults.ErrMailRuleInvalid)
	}
	for i := range rule.Conditions {
		if err := validateRuleCondition(rule.Conditions[i]); err != nil {
			return fmt.Errorf("%w: 条件 %d: %v", faults.ErrMailRuleInvalid, i+1, err)
		}
	}
	if len(rule.Actions) == 0 {
		return fmt.Errorf("%w: 至少要有一条动作", faults.ErrMailRuleInvalid)
	}
	for i := range rule.Actions {
		action := &rule.Actions[i]
		switch action.Type {
		case ruleActionMarkRead, ruleActionDelete:
			continue
		case ruleActionMove:
			action.Folder = strings.TrimSpace(action.Folder)
			if err := s.validateRuleMoveFolder(ctx, userID, action.Folder); err != nil {
				return fmt.Errorf("%w: 动作 %d: %v", faults.ErrMailRuleInvalid, i+1, err)
			}
		case ruleActionForward:
			addresses, err := normalizeForwardAddresses(action.Addresses)
			if err != nil {
				return fmt.Errorf("%w: 动作 %d: %v", faults.ErrMailRuleInvalid, i+1, err)
			}
			action.Addresses = addresses
		default:
			return fmt.Errorf("%w: 动作 %d 的类型 %q 不在枚举内", faults.ErrMailRuleInvalid, i+1, action.Type)
		}
	}
	return nil
}

// validateRuleCondition 校验一条条件的字段、匹配方式、取值与正则能否编译。
func validateRuleCondition(cond domain.MailRuleCondition) error {
	switch cond.Field {
	case ruleFieldFrom, ruleFieldTo, ruleFieldSubject, ruleFieldText, ruleFieldContent:
	default:
		return fmt.Errorf("字段 %q 不在枚举内", cond.Field)
	}
	switch cond.Op {
	case ruleOpContains, ruleOpEquals:
	case ruleOpRegex:
		if _, err := regexp.Compile(regexPattern(cond.Value)); err != nil {
			return fmt.Errorf("正则 %q 编译失败: %w", cond.Value, err)
		}
	default:
		return fmt.Errorf("匹配方式 %q 不在枚举内", cond.Op)
	}
	if strings.TrimSpace(cond.Value) == "" {
		return errors.New("取值不能为空")
	}
	return nil
}

// validateRuleMoveFolder 校验 move 目标：系统文件夹或本人自定义文件夹。
func (s *MailService) validateRuleMoveFolder(ctx context.Context, userID int64, folder string) error {
	return s.checkFolder(ctx, userID, folder)
}

// normalizeForwardAddresses 规整转发动作的目标地址：至少一个，每个都是纯邮箱地址。
// 重复地址只保留第一次，投递两遍没有意义。
func normalizeForwardAddresses(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("转发动作至少要有一个目标地址")
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		address, err := normalizeForwardAddress(item)
		if err != nil {
			return nil, err
		}
		if seen[address] {
			continue
		}
		seen[address] = true
		out = append(out, address)
	}
	return out, nil
}

// normalizeForwardAddress 只接受纯邮箱地址，不接受带显示名的写法。
func normalizeForwardAddress(raw string) (string, error) {
	address := strings.TrimSpace(raw)
	if address == "" {
		return "", errors.New("转发地址不能为空")
	}
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address {
		return "", fmt.Errorf("转发地址 %q 不是合法的邮箱地址", raw)
	}
	return parsed.Address, nil
}

func regexPattern(value string) string {
	return "(?i)" + value
}

// applyRules 在邮件落库后对每个收件人执行其启用中的规则。
// 规则执行失败只记 ERROR 日志，不影响已落库的邮件与收信结果（原因见规格 §6.5）。
func (s *MailService) applyRules(ctx context.Context, msg *domain.MailMessage, targets []deliveryTarget) {
	cfg := s.settings()
	for _, target := range targets {
		rules, err := s.db.ListEnabledMailRules(ctx, target.UserID)
		if err != nil {
			s.logger.Error("读取收信规则失败，跳过该用户的规则",
				"message_id", msg.ID, "user_id", target.UserID, "err", err)
			continue
		}
		for i := range rules {
			rule := &rules[i]
			matched, err := ruleMatches(rule, msg)
			if err != nil {
				s.logger.Error("收信规则匹配失败，跳过该规则",
					"rule_id", rule.ID, "message_id", msg.ID, "user_id", target.UserID, "err", err)
				continue
			}
			if !matched {
				continue
			}
			s.applyRuleActions(ctx, cfg, rule, msg, target.UserID)
		}
	}
}

func ruleMatches(rule *domain.MailRule, msg *domain.MailMessage) (bool, error) {
	for _, cond := range rule.Conditions {
		ok, err := conditionMatches(cond, msg)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func conditionMatches(cond domain.MailRuleCondition, msg *domain.MailMessage) (bool, error) {
	if cond.Field == ruleFieldTo && cond.Op == ruleOpEquals {
		for _, address := range ruleRecipientAddresses(msg) {
			if strings.EqualFold(address, cond.Value) {
				return true, nil
			}
		}
		return false, nil
	}
	return matchText(cond, ruleFieldValue(cond.Field, msg))
}

func ruleRecipientAddresses(msg *domain.MailMessage) []string {
	out := make([]string, 0, len(msg.ToAddress)+len(msg.CcAddress))
	out = append(out, msg.ToAddress...)
	out = append(out, msg.CcAddress...)
	return out
}

func ruleFieldValue(field string, msg *domain.MailMessage) string {
	switch field {
	case ruleFieldFrom:
		return msg.FromAddress
	case ruleFieldTo:
		return strings.Join(ruleRecipientAddresses(msg), ",")
	case ruleFieldSubject:
		return msg.Subject
	case ruleFieldText:
		return msg.TextBody
	case ruleFieldContent:
		return msg.TextBody + msg.HtmlBody
	default:
		return ""
	}
}

func matchText(cond domain.MailRuleCondition, fieldValue string) (bool, error) {
	switch cond.Op {
	case ruleOpContains:
		return strings.Contains(strings.ToLower(fieldValue), strings.ToLower(cond.Value)), nil
	case ruleOpEquals:
		return strings.EqualFold(fieldValue, cond.Value), nil
	case ruleOpRegex:
		re, err := regexp.Compile(regexPattern(cond.Value))
		if err != nil {
			return false, fmt.Errorf("正则 %q 编译失败: %w", cond.Value, err)
		}
		return re.MatchString(fieldValue), nil
	default:
		return false, fmt.Errorf("未知的匹配方式 %q", cond.Op)
	}
}

func (s *MailService) applyRuleActions(ctx context.Context, cfg config.MailServerConfig,
	rule *domain.MailRule, msg *domain.MailMessage, userID int64) {
	for _, action := range rule.Actions {
		if action.Type == ruleActionForward {
			s.applyForwardAction(ctx, cfg, rule, msg, userID, action)
			continue
		}
		if err := s.applyRuleAction(ctx, action, msg, userID); err != nil {
			s.logger.Error("执行收信规则动作失败",
				"rule_id", rule.ID, "message_id", msg.ID, "user_id", userID,
				"action", action.Type, "err", err)
		}
	}
}

// applyForwardAction 执行转发动作并维护规则上的失败统计。
// 统计写失败只记 ERROR 日志：邮件已经落库，转发统计写不进去不影响投递结论。
func (s *MailService) applyForwardAction(ctx context.Context, cfg config.MailServerConfig,
	rule *domain.MailRule, msg *domain.MailMessage, userID int64, action domain.MailRuleAction) {
	failed, lastErr := s.forwardMessage(ctx, cfg, userID, msg, action)
	if failed == 0 {
		if err := s.db.ClearMailRuleForwardFailure(ctx, rule.ID); err != nil {
			s.logger.Error("清空转发失败统计失败",
				"rule_id", rule.ID, "message_id", msg.ID, "user_id", userID, "err", err)
		}
		return
	}
	reason := "转发失败"
	if lastErr != nil {
		reason = lastErr.Error()
	}
	if err := s.db.RecordMailRuleForwardFailure(ctx, rule.ID, failed, reason); err != nil {
		s.logger.Error("记录转发失败统计失败",
			"rule_id", rule.ID, "message_id", msg.ID, "user_id", userID, "err", err)
	}
}

func (s *MailService) applyRuleAction(ctx context.Context,
	action domain.MailRuleAction, msg *domain.MailMessage, userID int64) error {
	switch action.Type {
	case ruleActionMarkRead:
		if err := s.db.SetMailMessageRead(ctx, userID, msg.ID, true); err != nil {
			return fmt.Errorf("标记已读: %w", err)
		}
		return nil
	case ruleActionDelete:
		if err := s.db.DeleteMailMessage(ctx, userID, msg.ID); err != nil {
			return fmt.Errorf("移到已删除: %w", err)
		}
		return nil
	case ruleActionMove:
		if err := s.checkFolder(ctx, userID, action.Folder); err != nil {
			return fmt.Errorf("目标文件夹 %q 不可用: %w", action.Folder, err)
		}
		if err := s.db.MoveMailMessage(ctx, userID, msg.ID, action.Folder); err != nil {
			return fmt.Errorf("移到文件夹 %q: %w", action.Folder, err)
		}
		return nil
	default:
		return fmt.Errorf("未知的动作类型 %q", action.Type)
	}
}

// forwardMessage 把命中的邮件转发到动作里的每个目标地址：本域地址直接落收信记录，
// 外域走外发链路。各地址独立投递，一个失败不影响其它地址。
// 返回失败次数与最近一次失败原因。
func (s *MailService) forwardMessage(ctx context.Context, cfg config.MailServerConfig,
	ownerID int64, msg *domain.MailMessage, action domain.MailRuleAction) (int, error) {
	if len(action.Addresses) == 0 {
		return 1, errors.New("转发动作没有目标地址")
	}
	owner, err := s.db.UserByID(ctx, ownerID)
	if err != nil {
		return 1, fmt.Errorf("查规则所属用户 %d: %w", ownerID, err)
	}
	from, err := s.mailboxAddress(owner)
	if err != nil {
		return 1, err
	}
	attachments, err := s.loadForwardAttachments(ctx, msg.ID)
	if err != nil {
		return 1, err
	}

	failed := 0
	var lastErr error
	for _, address := range action.Addresses {
		forwarded := &composeMessage{
			FromName:    owner.DisplayName,
			From:        from,
			ReplyTo:     from,
			To:          []string{address},
			Subject:     msg.Subject,
			TextBody:    msg.TextBody,
			HtmlBody:    msg.HtmlBody,
			Attachments: attachments,
		}
		var deliverErr error
		if containsDomain(cfg.Domains, mailDomain(address)) {
			deliverErr = s.forwardLocal(ctx, forwarded, address)
		} else {
			deliverErr = s.forwardExternal(ctx, cfg, forwarded, address)
		}
		if deliverErr == nil {
			continue
		}
		failed++
		lastErr = fmt.Errorf("转发到 %q: %w", address, deliverErr)
		s.logger.Error("转发到目标地址失败",
			"message_id", msg.ID, "user_id", ownerID, "address", address, "err", deliverErr)
	}

	if failed > 0 || !action.RemoveOriginal {
		return failed, lastErr
	}
	// 只有全部地址都投递成功才删原件：否则会出现信没转出去、原件也没了的情况。
	if err := s.db.DeleteMailRecipient(ctx, ownerID, msg.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// 原件已经不在了（同一条规则里有多个移走原件的动作），要的就是这个结果。
			return failed, nil
		}
		s.logger.Error("转发成功后删原件失败",
			"message_id", msg.ID, "user_id", ownerID, "err", err)
		return failed + 1, fmt.Errorf("删原件: %w", err)
	}
	return failed, nil
}

// forwardLocal 给本域目标用户落一封收信记录，不外发。
func (s *MailService) forwardLocal(ctx context.Context, forwarded *composeMessage, address string) error {
	recipient, err := s.db.MailboxOwner(ctx, localPart(address))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("转发目标 %q 没有对应的邮箱账号", address)
		}
		return fmt.Errorf("查转发目标 %q: %w", address, err)
	}
	now := time.Now().Unix()
	record := &domain.MailMessage{
		Direction:   0,
		Subject:     forwarded.Subject,
		FromName:    forwarded.FromName,
		FromAddress: forwarded.From,
		ReplyTo:     forwarded.ReplyTo,
		ToAddress:   forwarded.To,
		TextBody:    forwarded.TextBody,
		HtmlBody:    forwarded.HtmlBody,
		MessageID:   newMessageID(mailDomain(forwarded.From)),
		ReceivedAt:  now,
	}
	recipients := []domain.MailRecipient{{
		UserID: recipient.ID,
		Folder: FolderInbox,
		Status: recipientStatusNormal,
	}}
	storedID, err := s.db.CreateMailMessage(ctx, record, recipients)
	if err != nil {
		return fmt.Errorf("保存本地转发记录: %w", err)
	}
	if err := s.storeMessageAttachments(ctx, storedID, forwarded.Attachments); err != nil {
		return err
	}
	return nil
}

// forwardExternal 拼 MIME 报文、按配置签名后走外发链路。
func (s *MailService) forwardExternal(ctx context.Context, cfg config.MailServerConfig,
	forwarded *composeMessage, address string) error {
	sentAt := time.Now()
	messageID := newMessageID(mailDomain(forwarded.From))
	raw, err := buildMIMEMessage(forwarded, messageID, sentAt)
	if err != nil {
		return err
	}
	if int64(len(raw)) > int64(cfg.MaxMessageBytes) {
		return fmt.Errorf("转发邮件大小 %d 字节超过上限 %d 字节", len(raw), cfg.MaxMessageBytes)
	}
	signed, err := s.signOutgoing(cfg, raw, mailDomain(forwarded.From))
	if err != nil {
		return err
	}
	if err := s.deliver(ctx, cfg, forwarded.From, []string{address}, signed); err != nil {
		return fmt.Errorf("转发到 %q: %w", address, err)
	}
	return nil
}

// loadForwardAttachments 把原邮件的附件从文件存储服务读进内存，供转发报文使用。
func (s *MailService) loadForwardAttachments(ctx context.Context, messageID int64) ([]composeAttachment, error) {
	records, err := s.db.ListMailAttachments(ctx, messageID)
	if err != nil {
		return nil, fmt.Errorf("列原邮件 %d 的附件: %w", messageID, err)
	}
	out := make([]composeAttachment, 0, len(records))
	for _, record := range records {
		rc, _, err := s.files.Open(ctx, record.FileID)
		if err != nil {
			return nil, fmt.Errorf("打开原邮件 %d 的附件 %q（文件 %d）: %w",
				messageID, record.Filename, record.FileID, err)
		}
		data, readErr := io.ReadAll(rc)
		closeErr := rc.Close()
		if closeErr != nil {
			s.logger.Error("关转发附件内容流失败", "file_id", record.FileID, "err", closeErr)
		}
		if readErr != nil {
			return nil, fmt.Errorf("读原邮件 %d 的附件 %q（文件 %d）: %w",
				messageID, record.Filename, record.FileID, readErr)
		}
		out = append(out, composeAttachment{
			FileID:      record.FileID,
			Filename:    record.Filename,
			ContentType: record.ContentType,
			Data:        data,
		})
	}
	return out, nil
}
