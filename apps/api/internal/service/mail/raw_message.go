package mail

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

// rawMessage 把落库的邮件重新拼成 RFC 5322 报文（含附件），供 IMAP 的 FETCH 与 POP3 的 RETR 使用。
// 库里不另存原始报文：正文与附件引用已经能还原出同一封信，多存一份就会有两份真相。
func (s *MailService) rawMessage(ctx context.Context, msg *domain.MailMessage) ([]byte, error) {
	attachments, err := s.loadMessageAttachments(ctx, msg.ID)
	if err != nil {
		return nil, err
	}
	composed := &composeMessage{
		FromName:    msg.FromName,
		From:        msg.FromAddress,
		ReplyTo:     msg.ReplyTo,
		To:          msg.ToAddress,
		Cc:          msg.CcAddress,
		Subject:     msg.Subject,
		TextBody:    msg.TextBody,
		HtmlBody:    msg.HtmlBody,
		Attachments: attachments,
	}
	messageID := strings.TrimSpace(msg.MessageID)
	if messageID == "" {
		messageID = newMessageID(mailDomain(msg.FromAddress))
	}
	raw, err := buildMIMEMessage(composed, messageID, rawMessageDate(msg))
	if err != nil {
		return nil, fmt.Errorf("拼邮件 %d 的报文: %w", msg.ID, err)
	}
	return raw, nil
}

// rawMessageDate 取报文的 Date：收信时间优先，其次是发信时间，最后是建档时间。
func rawMessageDate(msg *domain.MailMessage) time.Time {
	stamp := msg.ReceivedAt
	if stamp == 0 {
		stamp = msg.SentAt
	}
	if stamp == 0 {
		stamp = msg.CreatedAt
	}
	return time.Unix(stamp, 0)
}

// loadMessageAttachments 把某封邮件的附件从文件存储服务读进内存。
func (s *MailService) loadMessageAttachments(ctx context.Context, messageID int64) ([]composeAttachment, error) {
	records, err := s.db.ListMailAttachments(ctx, messageID)
	if err != nil {
		return nil, fmt.Errorf("列邮件 %d 的附件: %w", messageID, err)
	}
	out := make([]composeAttachment, 0, len(records))
	for _, record := range records {
		rc, _, err := s.files.Open(ctx, record.FileID)
		if err != nil {
			return nil, fmt.Errorf("打开邮件 %d 的附件 %q（文件 %d）: %w",
				messageID, record.Filename, record.FileID, err)
		}
		data, readErr := io.ReadAll(rc)
		if closeErr := rc.Close(); closeErr != nil {
			s.logger.Error("关附件内容流失败", "file_id", record.FileID, "err", closeErr)
		}
		if readErr != nil {
			return nil, fmt.Errorf("读邮件 %d 的附件 %q（文件 %d）: %w",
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
