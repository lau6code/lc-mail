package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

// mail_rules 读取列，顺序须与 scanMailRule 一致。
const mailRuleColumns = "id, user_id, name, priority, enabled, conditions, actions, " +
	"forward_fail_count, forward_last_error, forward_last_error_at, created_at, updated_at"

// ListMailRules 列某人的全部收信规则：priority 降序、id 升序。
func (d *DB) ListMailRules(ctx context.Context, userID int64) ([]domain.MailRule, error) {
	return d.listMailRules(ctx, userID, false)
}

// ListEnabledMailRules 列某人启用的收信规则，顺序与 ListMailRules 一致（执行路径只用这一份）。
func (d *DB) ListEnabledMailRules(ctx context.Context, userID int64) ([]domain.MailRule, error) {
	return d.listMailRules(ctx, userID, true)
}

func (d *DB) listMailRules(ctx context.Context, userID int64, onlyEnabled bool) ([]domain.MailRule, error) {
	query := `SELECT ` + mailRuleColumns + ` FROM mail_rules WHERE user_id = ?`
	args := []any{userID}
	if onlyEnabled {
		query += ` AND enabled = ?`
		args = append(args, true)
	}
	query += ` ORDER BY priority DESC, id ASC`

	rows, err := d.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("列用户 %d 的收信规则: %w", userID, err)
	}
	defer rows.Close()

	out := []domain.MailRule{}
	for rows.Next() {
		rule, err := scanMailRule(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("读用户 %d 的收信规则: %w", userID, err)
		}
		out = append(out, *rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 %d 的收信规则: %w", userID, err)
	}
	return out, nil
}

// GetMailRule 取本人的一条收信规则；不存在或不是本人的按不存在处理。
func (d *DB) GetMailRule(ctx context.Context, userID, ruleID int64) (*domain.MailRule, error) {
	row := d.QueryRow(ctx, `SELECT `+mailRuleColumns+` FROM mail_rules WHERE id = ? AND user_id = ?`,
		ruleID, userID)
	rule, err := scanMailRule(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("取用户 %d 的收信规则 %d: %w", userID, ruleID, err)
	}
	return rule, nil
}

// CreateMailRule 建一条收信规则，回填 ID 与时间戳。
func (d *DB) CreateMailRule(ctx context.Context, rule *domain.MailRule) (int64, error) {
	if rule.UserID <= 0 {
		return 0, fmt.Errorf("%w: 规则的归属用户 ID 必须为正数，收到 %d", ErrInvalidValue, rule.UserID)
	}
	conditions, err := encodeRuleJSON(rule.Conditions, "条件")
	if err != nil {
		return 0, err
	}
	actions, err := encodeRuleJSON(rule.Actions, "动作")
	if err != nil {
		return 0, err
	}
	now := Now()
	// forward_* 三列一起写入：mysql 的 TEXT 列不能带 DEFAULT，漏写会直接报错。
	id, err := d.insertAndGetID(ctx, `INSERT INTO mail_rules
		(user_id, name, priority, enabled, conditions, actions,
		 forward_fail_count, forward_last_error, forward_last_error_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, '', 0, ?, ?)`,
		rule.UserID, rule.Name, rule.Priority, rule.Enabled, conditions, actions, now, now)
	if err != nil {
		return 0, fmt.Errorf("建收信规则 %q: %w", rule.Name, err)
	}
	rule.ID = id
	rule.CreatedAt = now
	rule.UpdatedAt = now
	return id, nil
}

// UpdateMailRule 整条替换本人的收信规则内容；不改 created_at。
func (d *DB) UpdateMailRule(ctx context.Context, rule *domain.MailRule) error {
	conditions, err := encodeRuleJSON(rule.Conditions, "条件")
	if err != nil {
		return err
	}
	actions, err := encodeRuleJSON(rule.Actions, "动作")
	if err != nil {
		return err
	}
	now := Now()
	res, err := d.Exec(ctx, `UPDATE mail_rules
		SET name = ?, priority = ?, enabled = ?, conditions = ?, actions = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		rule.Name, rule.Priority, rule.Enabled, conditions, actions, now, rule.ID, rule.UserID)
	if err != nil {
		return fmt.Errorf("更新收信规则 %d: %w", rule.ID, err)
	}
	if err := checkMailRuleUpdated(ctx, d, res, rule.ID, rule.UserID); err != nil {
		return err
	}
	rule.UpdatedAt = now
	return nil
}

// DeleteMailRule 删本人的收信规则；不是本人的按不存在处理。
func (d *DB) DeleteMailRule(ctx context.Context, userID, ruleID int64) error {
	res, err := d.Exec(ctx, `DELETE FROM mail_rules WHERE id = ? AND user_id = ?`, ruleID, userID)
	if err != nil {
		return fmt.Errorf("删收信规则 %d: %w", ruleID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删收信规则 %d: 取影响行数: %w", ruleID, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// 判断「限本人」的 UPDATE 是否命中；mysql 的 RowsAffected 是实际改变行数（值没变时为 0），
// 所以 0 时要再查一次确认存在。
func checkMailRuleUpdated(ctx context.Context, d *DB, res sql.Result, ruleID, userID int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("取影响行数: %w", err)
	}
	if n > 0 {
		return nil
	}
	var exists int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM mail_rules WHERE id = ? AND user_id = ?`,
		ruleID, userID).Scan(&exists); err != nil {
		return fmt.Errorf("确认收信规则 %d 是否属于用户 %d: %w", ruleID, userID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}

// RecordMailRuleForwardFailure 记一次转发失败：失败次数累加，写入最近失败原因与时间。
func (d *DB) RecordMailRuleForwardFailure(ctx context.Context, ruleID int64, failedCount int, reason string) error {
	if failedCount <= 0 {
		return fmt.Errorf("%w: 失败次数必须为正数，收到 %d", ErrInvalidValue, failedCount)
	}
	res, err := d.Exec(ctx, `UPDATE mail_rules
		SET forward_fail_count = forward_fail_count + ?,
			forward_last_error = ?,
			forward_last_error_at = ?
		WHERE id = ?`,
		failedCount, reason, Now(), ruleID)
	if err != nil {
		return fmt.Errorf("记规则 %d 的转发失败: %w", ruleID, err)
	}
	return checkMailRuleForwardStatUpdated(ctx, d, res, ruleID)
}

// ClearMailRuleForwardFailure 清空规则上的转发失败统计；成功转发后调用。
func (d *DB) ClearMailRuleForwardFailure(ctx context.Context, ruleID int64) error {
	res, err := d.Exec(ctx, `UPDATE mail_rules
		SET forward_fail_count = 0, forward_last_error = '', forward_last_error_at = 0
		WHERE id = ?`, ruleID)
	if err != nil {
		return fmt.Errorf("清空规则 %d 的转发失败统计: %w", ruleID, err)
	}
	return checkMailRuleForwardStatUpdated(ctx, d, res, ruleID)
}

// 转发失败统计写在规则上，规则被删后统计无处可查，更新命中 0 行按失败处理。
// mysql 的 RowsAffected 是实际改变行数（值没变时为 0），所以 0 时要再查一次确认规则还在。
func checkMailRuleForwardStatUpdated(ctx context.Context, d *DB, res sql.Result, ruleID int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("取影响行数: %w", err)
	}
	if n > 0 {
		return nil
	}
	var exists int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM mail_rules WHERE id = ?`, ruleID).Scan(&exists); err != nil {
		return fmt.Errorf("确认收信规则 %d 是否存在: %w", ruleID, err)
	}
	if exists == 0 {
		return fmt.Errorf("更新转发失败统计: 规则 %d 不存在", ruleID)
	}
	return nil
}

// 规则的条件 / 动作列存 JSON 数组文本。
func encodeRuleJSON(value any, what string) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("序列化规则%s: %w", what, err)
	}
	return string(raw), nil
}

// 扫描一行收信规则，并把条件 / 动作 JSON 解出来；解析失败必须报错。
func scanMailRule(scan func(dest ...any) error) (*domain.MailRule, error) {
	var rule domain.MailRule
	var enabled any
	var conditions, actions string
	if err := scan(&rule.ID, &rule.UserID, &rule.Name, &rule.Priority, &enabled,
		&conditions, &actions, &rule.ForwardFailCount, &rule.ForwardLastError,
		&rule.ForwardLastErrorAt, &rule.CreatedAt, &rule.UpdatedAt); err != nil {
		return nil, err
	}
	var err error
	if rule.Enabled, err = toBool(enabled); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(conditions), &rule.Conditions); err != nil {
		return nil, fmt.Errorf("解析规则 %d 的条件 JSON: %w", rule.ID, err)
	}
	if err := json.Unmarshal([]byte(actions), &rule.Actions); err != nil {
		return nil, fmt.Errorf("解析规则 %d 的动作 JSON: %w", rule.ID, err)
	}
	if rule.Conditions == nil {
		rule.Conditions = []domain.MailRuleCondition{}
	}
	if rule.Actions == nil {
		rule.Actions = []domain.MailRuleAction{}
	}
	return &rule, nil
}
