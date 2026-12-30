package mail

import (
	"context"
	"fmt"

	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// MailSettingsResult 是发信设置的读写返回体。
type MailSettingsResult struct {
	KeepSentCopy bool `json:"keep_sent_copy"`
}

// GetMailSettings 取本人邮件设置；库里无行时返回默认值（保留发件副本）。
func (s *MailService) GetMailSettings(ctx context.Context, userID int64) (MailSettingsResult, error) {
	settings, err := s.db.GetMailUserSettings(ctx, userID)
	if err != nil {
		return MailSettingsResult{}, err
	}
	return MailSettingsResult{KeepSentCopy: settings.KeepSentCopy}, nil
}

// UpdateMailSettings 整份写回本人邮件设置。缺 keep_sent_copy 字段按非法输入拒绝：
// 当成 false 会静默改掉用户没打算改的行为。
func (s *MailService) UpdateMailSettings(ctx context.Context, userID int64, keepSentCopy *bool) (MailSettingsResult, error) {
	if keepSentCopy == nil {
		return MailSettingsResult{}, fmt.Errorf("%w: 缺少 keep_sent_copy 字段", faults.ErrInvalidUserInput)
	}
	if err := s.db.UpsertMailUserSettings(ctx, userID, *keepSentCopy); err != nil {
		return MailSettingsResult{}, err
	}
	return MailSettingsResult{KeepSentCopy: *keepSentCopy}, nil
}
