package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

// mail_user_reject_rules 读取列，顺序须与 scanUserMailRejectRule 一致。
const userMailRejectRuleColumns = "id, user_id, kind, value, note, enabled, created_at, updated_at"

// ListUserMailRejectRules 列某人的全部个人拒收规则，按 id 升序。
func (d *DB) ListUserMailRejectRules(ctx context.Context, userID int64) ([]domain.MailUserRejectRule, error) {
	return d.listUserMailRejectRules(ctx, userID, false)
}

// ListEnabledUserMailRejectRules 列某人启用的个人拒收规则：RCPT 判定路径只用这一份。
func (d *DB) ListEnabledUserMailRejectRules(ctx context.Context, userID int64) ([]domain.MailUserRejectRule, error) {
	return d.listUserMailRejectRules(ctx, userID, true)
}

func (d *DB) listUserMailRejectRules(ctx context.Context, userID int64, onlyEnabled bool) ([]domain.MailUserRejectRule, error) {
	query := `SELECT ` + userMailRejectRuleColumns + ` FROM mail_user_reject_rules WHERE user_id = ?`
	args := []any{userID}
	if onlyEnabled {
		query += ` AND enabled = ?`
		args = append(args, true)
	}
	query += ` ORDER BY id ASC`

	rows, err := d.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("列用户 %d 的个人拒收规则: %w", userID, err)
	}
	defer rows.Close()

	out := []domain.MailUserRejectRule{}
	for rows.Next() {
		item, err := scanUserMailRejectRule(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("读用户 %d 的个人拒收规则: %w", userID, err)
		}
		out = append(out, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 %d 的个人拒收规则: %w", userID, err)
	}
	return out, nil
}

// GetUserMailRejectRule 取本人的一条个人拒收规则；不存在或不是本人的按 ErrNotFound 处理。
func (d *DB) GetUserMailRejectRule(ctx context.Context, userID, id int64) (*domain.MailUserRejectRule, error) {
	row := d.QueryRow(ctx, `SELECT `+userMailRejectRuleColumns+`
		FROM mail_user_reject_rules WHERE id = ? AND user_id = ?`, id, userID)
	item, err := scanUserMailRejectRule(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("取用户 %d 的个人拒收规则 %d: %w", userID, id, err)
	}
	return item, nil
}

// CreateUserMailRejectRule 建一条个人拒收规则，回填 ID 与时间戳。
// (user_id, kind, value) 唯一约束冲突时把原始错误返回给调用方，由服务层判定为「规则重复」。
func (d *DB) CreateUserMailRejectRule(ctx context.Context, item *domain.MailUserRejectRule) (int64, error) {
	if item.UserID <= 0 {
		return 0, fmt.Errorf("%w: 个人拒收规则的归属用户 ID 必须为正数，收到 %d", ErrInvalidValue, item.UserID)
	}
	now := Now()
	id, err := d.insertAndGetID(ctx, `INSERT INTO mail_user_reject_rules
		(user_id, kind, value, note, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		item.UserID, item.Kind, item.Value, item.Note, item.Enabled, now, now)
	if err != nil {
		return 0, fmt.Errorf("建个人拒收规则 %q: %w", item.Value, err)
	}
	item.ID = id
	item.CreatedAt = now
	item.UpdatedAt = now
	return id, nil
}

// UpdateUserMailRejectRule 整条替换本人的个人拒收规则内容；不改 created_at 与 user_id。
func (d *DB) UpdateUserMailRejectRule(ctx context.Context, item *domain.MailUserRejectRule) error {
	now := Now()
	res, err := d.Exec(ctx, `UPDATE mail_user_reject_rules
		SET kind = ?, value = ?, note = ?, enabled = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		item.Kind, item.Value, item.Note, item.Enabled, now, item.ID, item.UserID)
	if err != nil {
		return fmt.Errorf("更新个人拒收规则 %d: %w", item.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("更新个人拒收规则 %d: 取影响行数: %w", item.ID, err)
	}
	if n > 0 {
		item.UpdatedAt = now
		return nil
	}
	// mysql 的 RowsAffected 是实际改变行数，值没变时为 0：再查一次确认规则还在且属于本人。
	var exists int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM mail_user_reject_rules WHERE id = ? AND user_id = ?`,
		item.ID, item.UserID).Scan(&exists); err != nil {
		return fmt.Errorf("确认个人拒收规则 %d 是否属于用户 %d: %w", item.ID, item.UserID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	item.UpdatedAt = now
	return nil
}

// DeleteUserMailRejectRule 删本人的一条个人拒收规则；不存在或不是本人的按 ErrNotFound 处理。
func (d *DB) DeleteUserMailRejectRule(ctx context.Context, userID, id int64) error {
	res, err := d.Exec(ctx, `DELETE FROM mail_user_reject_rules WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("删个人拒收规则 %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删个人拒收规则 %d: 取影响行数: %w", id, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// 扫描一行个人拒收规则；布尔列在 sqlite/mysql 是 0/1、postgres 是 BOOLEAN。
func scanUserMailRejectRule(scan func(dest ...any) error) (*domain.MailUserRejectRule, error) {
	var item domain.MailUserRejectRule
	var enabled any
	if err := scan(&item.ID, &item.UserID, &item.Kind, &item.Value, &item.Note, &enabled,
		&item.CreatedAt, &item.UpdatedAt); err != nil {
		return nil, err
	}
	var err error
	if item.Enabled, err = toBool(enabled); err != nil {
		return nil, err
	}
	return &item, nil
}
