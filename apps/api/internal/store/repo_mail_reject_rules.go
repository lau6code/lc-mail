package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

// mail_reject_rules 读取列，顺序须与 scanMailRejectRule 一致。
const mailRejectRuleColumns = "id, kind, value, note, enabled, created_by, created_at, updated_at"

// ListMailRejectRules 列全部拒收规则，按 id 升序。
func (d *DB) ListMailRejectRules(ctx context.Context) ([]domain.MailRejectRule, error) {
	return d.listMailRejectRules(ctx, false)
}

// ListEnabledMailRejectRules 列启用的拒收规则：判定路径只用这一份。
func (d *DB) ListEnabledMailRejectRules(ctx context.Context) ([]domain.MailRejectRule, error) {
	return d.listMailRejectRules(ctx, true)
}

func (d *DB) listMailRejectRules(ctx context.Context, onlyEnabled bool) ([]domain.MailRejectRule, error) {
	query := `SELECT ` + mailRejectRuleColumns + ` FROM mail_reject_rules`
	args := []any{}
	if onlyEnabled {
		query += ` WHERE enabled = ?`
		args = append(args, true)
	}
	query += ` ORDER BY id ASC`

	rows, err := d.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("列拒收规则: %w", err)
	}
	defer rows.Close()

	out := []domain.MailRejectRule{}
	for rows.Next() {
		item, err := scanMailRejectRule(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("读拒收规则: %w", err)
		}
		out = append(out, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历拒收规则: %w", err)
	}
	return out, nil
}

// GetMailRejectRule 取一条拒收规则；不存在按 ErrNotFound 处理。
func (d *DB) GetMailRejectRule(ctx context.Context, id int64) (*domain.MailRejectRule, error) {
	row := d.QueryRow(ctx, `SELECT `+mailRejectRuleColumns+` FROM mail_reject_rules WHERE id = ?`, id)
	item, err := scanMailRejectRule(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("取拒收规则 %d: %w", id, err)
	}
	return item, nil
}

// CreateMailRejectRule 建一条拒收规则，回填 ID 与时间戳。
// (kind, value) 唯一约束冲突时把原始错误返回给调用方，由服务层判定为「规则重复」。
func (d *DB) CreateMailRejectRule(ctx context.Context, item *domain.MailRejectRule) (int64, error) {
	if item.CreatedBy <= 0 {
		return 0, fmt.Errorf("%w: 拒收规则的操作者 ID 必须为正数，收到 %d", ErrInvalidValue, item.CreatedBy)
	}
	now := Now()
	id, err := d.insertAndGetID(ctx, `INSERT INTO mail_reject_rules
		(kind, value, note, enabled, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		item.Kind, item.Value, item.Note, item.Enabled, item.CreatedBy, now, now)
	if err != nil {
		return 0, fmt.Errorf("建拒收规则 %q: %w", item.Value, err)
	}
	item.ID = id
	item.CreatedAt = now
	item.UpdatedAt = now
	return id, nil
}

// UpdateMailRejectRule 整条替换拒收规则内容；不改 created_at 与 created_by。
func (d *DB) UpdateMailRejectRule(ctx context.Context, item *domain.MailRejectRule) error {
	now := Now()
	res, err := d.Exec(ctx, `UPDATE mail_reject_rules
		SET kind = ?, value = ?, note = ?, enabled = ?, updated_at = ?
		WHERE id = ?`,
		item.Kind, item.Value, item.Note, item.Enabled, now, item.ID)
	if err != nil {
		return fmt.Errorf("更新拒收规则 %d: %w", item.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("更新拒收规则 %d: 取影响行数: %w", item.ID, err)
	}
	if n > 0 {
		item.UpdatedAt = now
		return nil
	}
	// mysql 的 RowsAffected 是实际改变行数，值没变时为 0：再查一次确认规则还在。
	var exists int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM mail_reject_rules WHERE id = ?`, item.ID).Scan(&exists); err != nil {
		return fmt.Errorf("确认拒收规则 %d 是否存在: %w", item.ID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	item.UpdatedAt = now
	return nil
}

// DeleteMailRejectRule 删一条拒收规则；不存在按 ErrNotFound 处理。
func (d *DB) DeleteMailRejectRule(ctx context.Context, id int64) error {
	res, err := d.Exec(ctx, `DELETE FROM mail_reject_rules WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("删拒收规则 %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删拒收规则 %d: 取影响行数: %w", id, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// 扫描一行拒收规则；布尔列在 sqlite/mysql 是 0/1、postgres 是 BOOLEAN。
func scanMailRejectRule(scan func(dest ...any) error) (*domain.MailRejectRule, error) {
	var item domain.MailRejectRule
	var enabled any
	if err := scan(&item.ID, &item.Kind, &item.Value, &item.Note, &enabled,
		&item.CreatedBy, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return nil, err
	}
	var err error
	if item.Enabled, err = toBool(enabled); err != nil {
		return nil, err
	}
	return &item, nil
}
