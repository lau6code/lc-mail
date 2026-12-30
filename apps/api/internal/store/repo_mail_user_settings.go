package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

// GetMailUserSettings 取用户的邮件设置。库里没有行 = 用户从未配置，
// 返回默认值（保留发件副本）；查询本身失败必须报错，调用方不许拿默认值糊弄过去。
func (d *DB) GetMailUserSettings(ctx context.Context, userID int64) (*domain.MailUserSettings, error) {
	var keep any
	err := d.QueryRow(ctx, `SELECT keep_sent_copy FROM mail_user_settings WHERE user_id = ?`, userID).Scan(&keep)
	if errors.Is(err, sql.ErrNoRows) {
		return &domain.MailUserSettings{UserID: userID, KeepSentCopy: true}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读用户 %d 的邮件设置: %w", userID, err)
	}
	keepSentCopy, err := toBool(keep)
	if err != nil {
		return nil, fmt.Errorf("读用户 %d 的邮件设置: %w", userID, err)
	}
	return &domain.MailUserSettings{UserID: userID, KeepSentCopy: keepSentCopy}, nil
}

// UpsertMailUserSettings 整行写回用户的邮件设置；已有行按 user_id 覆盖。
func (d *DB) UpsertMailUserSettings(ctx context.Context, userID int64, keepSentCopy bool) error {
	now := Now()
	q := d.Dialect().UpsertOverwrite("mail_user_settings", "user_id",
		[]string{"user_id", "keep_sent_copy", "updated_at"},
		[]string{"keep_sent_copy", "updated_at"}, Placeholders(3))
	if _, err := d.Exec(ctx, q, userID, keepSentCopy, now); err != nil {
		return fmt.Errorf("写用户 %d 的邮件设置: %w", userID, err)
	}
	return nil
}
