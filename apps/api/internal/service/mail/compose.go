package mail

import (
	"context"
	"fmt"
	"io"
	"net/mail"
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// ComposeRequest 是一次写信请求的入参。发件人不在入参里：它固定取当前用户的站内邮箱地址，
// 客户端不能自选发件人。
type ComposeRequest struct {
	To                []string
	Cc                []string
	Bcc               []string
	Subject           string
	TextBody          string
	HtmlBody          string
	ReplyTo           string
	AttachmentFileIDs []int64
}

// composeAttachment 是读进内存的附件字节：外发时整封拼进 MIME 报文。
type composeAttachment struct {
	FileID      int64
	Filename    string
	ContentType string
	Data        []byte
}

// composeMessage 是校验并装配好的写信内容。
type composeMessage struct {
	FromName    string
	From        string
	ReplyTo     string
	To          []string
	Cc          []string
	Bcc         []string
	Subject     string
	TextBody    string
	HtmlBody    string
	Attachments []composeAttachment
}

// AllRecipients 返回全部收件人（收件、抄送、密送），顺序与请求一致。
func (m *composeMessage) AllRecipients() []string {
	out := make([]string, 0, len(m.To)+len(m.Cc)+len(m.Bcc))
	out = append(out, m.To...)
	out = append(out, m.Cc...)
	out = append(out, m.Bcc...)
	return out
}

// prepareCompose 校验写信请求并把附件读进内存。
// 发件人固定取用户的站内邮箱地址：用户名@主域名。
func (s *MailService) prepareCompose(ctx context.Context, user *domain.User, req ComposeRequest) (*composeMessage, error) {
	cfg := s.settings()

	from, err := s.mailboxAddress(user)
	if err != nil {
		return nil, err
	}

	to, err := parseRecipientList(req.To, "收件人")
	if err != nil {
		return nil, err
	}
	if len(to) == 0 {
		return nil, fmt.Errorf("%w: 至少要有一个收件人", faults.ErrInvalidUserInput)
	}
	cc, err := parseRecipientList(req.Cc, "抄送")
	if err != nil {
		return nil, err
	}
	bcc, err := parseRecipientList(req.Bcc, "密送")
	if err != nil {
		return nil, err
	}

	total := len(to) + len(cc) + len(bcc)
	if cfg.MaxRecipients > 0 && total > cfg.MaxRecipients {
		return nil, fmt.Errorf("%w: 收件人数 %d 超过上限 %d", faults.ErrInvalidUserInput, total, cfg.MaxRecipients)
	}

	if strings.TrimSpace(req.TextBody) == "" && strings.TrimSpace(req.HtmlBody) == "" {
		return nil, fmt.Errorf("%w: 正文不能为空（text_body 与 html_body 至少填一个）", faults.ErrInvalidUserInput)
	}

	replyTo := from
	if strings.TrimSpace(req.ReplyTo) != "" {
		addr, err := mail.ParseAddress(strings.TrimSpace(req.ReplyTo))
		if err != nil {
			return nil, fmt.Errorf("%w: 回复地址 %q 解析失败: %w", faults.ErrInvalidUserInput, req.ReplyTo, err)
		}
		replyTo = addr.Address
	}

	attachments, err := s.loadAttachments(ctx, user.ID, req.AttachmentFileIDs)
	if err != nil {
		return nil, err
	}

	return &composeMessage{
		FromName:    user.DisplayName,
		From:        from,
		ReplyTo:     replyTo,
		To:          to,
		Cc:          cc,
		Bcc:         bcc,
		Subject:     req.Subject,
		TextBody:    req.TextBody,
		HtmlBody:    sanitizeHTML(req.HtmlBody),
		Attachments: attachments,
	}, nil
}

// parseRecipientList 解析一批收件人地址；地址非法直接报错，不能当作没有收件人。
func parseRecipientList(raw []string, what string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		addr, err := mail.ParseAddress(item)
		if err != nil {
			return nil, fmt.Errorf("%w: %s地址 %q 解析失败: %w", faults.ErrInvalidUserInput, what, item, err)
		}
		out = append(out, addr.Address)
	}
	return out, nil
}

// loadAttachments 读出附件字节。附件文件必须由当前用户上传：别人的文件不能被当成自己的附件发出去。
func (s *MailService) loadAttachments(ctx context.Context, userID int64, fileIDs []int64) ([]composeAttachment, error) {
	out := make([]composeAttachment, 0, len(fileIDs))
	for _, fileID := range fileIDs {
		if fileID <= 0 {
			return nil, fmt.Errorf("%w: 附件文件 ID 必须是正数，收到 %d", faults.ErrInvalidUserInput, fileID)
		}
		file, err := s.files.Get(ctx, fileID)
		if err != nil {
			return nil, fmt.Errorf("%w: 文件 %d", faults.ErrMailAttachmentNotFound, fileID)
		}
		if file.CreatedBy == nil || *file.CreatedBy != userID {
			return nil, fmt.Errorf("%w: 文件 %d", faults.ErrMailAttachmentNotFound, fileID)
		}
		rc, _, err := s.files.Open(ctx, fileID)
		if err != nil {
			return nil, fmt.Errorf("%w: 文件 %d", faults.ErrMailAttachmentNotFound, fileID)
		}
		data, err := io.ReadAll(rc)
		if cerr := rc.Close(); cerr != nil {
			s.logger.Error("关附件内容流失败", "file_id", fileID, "err", cerr)
		}
		if err != nil {
			return nil, fmt.Errorf("读附件文件 %d 的内容: %w", fileID, err)
		}
		out = append(out, composeAttachment{
			FileID:      file.ID,
			Filename:    safeFilename(file.Filename),
			ContentType: file.ContentType,
			Data:        data,
		})
	}
	return out, nil
}
