package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

// 系统文件夹名；自定义文件夹用 mail_folders.id 的十进制字符串，与系统文件夹共用 folder 列。
const (
	MailFolderInbox   = "inbox"
	MailFolderSent    = "sent"
	MailFolderDeleted = "deleted"
	MailFolderJunk    = "junk"
	MailFolderAds     = "ads"
)

// 收件关联的状态。
const (
	MailRecipientStatusNormal  = 0
	MailRecipientStatusDeleted = 1
	MailRecipientStatusJunk    = 2
)

// ErrMailFolderNameTaken 表示同一用户下已有同名文件夹。
var ErrMailFolderNameTaken = errors.New("mail folder name taken")

// mail_messages 读取列，顺序须与 scanMailMessage 一致。
var mailMessageColumns = "m.id, m.direction, m.subject, m.from_name, m.from_address, m.reply_to, " +
	"m.to_address, m.cc_address, m.bcc_address, m.text_body, m.html_body, m.size_bytes, " +
	"m.message_id, m.spf_pass, m.dkim_pass, m.delivery_error, m.received_at, m.sent_at, " +
	"m.created_at, m.updated_at, m.recalled_at"

// 写一封邮件及其全部收件关联；邮件与收件关联必须同事务，
// 否则会出现「邮件已落库但没有收件人」的半截状态。
func (d *DB) CreateMailMessage(ctx context.Context, m *domain.MailMessage, recipients []domain.MailRecipient) (int64, error) {
	if m.Direction != 0 && m.Direction != 1 {
		return 0, fmt.Errorf("%w: 邮件方向只能是 0（收信）或 1（发信），收到 %d", ErrInvalidValue, m.Direction)
	}
	if len(recipients) == 0 {
		return 0, fmt.Errorf("%w: 邮件至少要有一个收件人", ErrInvalidValue)
	}
	toAddress, err := encodeAddressList(m.ToAddress)
	if err != nil {
		return 0, err
	}
	ccAddress, err := encodeAddressList(m.CcAddress)
	if err != nil {
		return 0, err
	}
	bccAddress, err := encodeAddressList(m.BccAddress)
	if err != nil {
		return 0, err
	}

	tx, err := d.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("开启事务: %w", err)
	}
	now := Now()
	messageID, err := insertAndGetIDTx(ctx, tx, `INSERT INTO mail_messages
		(direction, subject, from_name, from_address, reply_to, to_address, cc_address, bcc_address,
		 text_body, html_body, size_bytes, message_id, spf_pass, dkim_pass, delivery_error,
		 received_at, sent_at, created_at, updated_at, created_by, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL)`,
		m.Direction, m.Subject, m.FromName, m.FromAddress, m.ReplyTo, toAddress, ccAddress, bccAddress,
		m.TextBody, m.HtmlBody, m.SizeBytes, m.MessageID, m.SPFPass, m.DKIMPass, m.DeliveryError,
		m.ReceivedAt, m.SentAt, now, now)
	if err != nil {
		return 0, rollbackTx(tx, fmt.Errorf("写邮件: %w", err))
	}
	for _, r := range recipients {
		if r.UserID <= 0 {
			return 0, rollbackTx(tx, fmt.Errorf("%w: 收件人用户 ID 必须为正数，收到 %d", ErrInvalidValue, r.UserID))
		}
		if r.Folder == "" {
			r.Folder = MailFolderInbox
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail_message_recipients
			(message_id, user_id, folder, is_read, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			messageID, r.UserID, r.Folder, r.IsRead, r.Status, now); err != nil {
			return 0, rollbackTx(tx, fmt.Errorf("写邮件 %d 的收件关联（用户 %d）: %w", messageID, r.UserID, err))
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交事务: %w", err)
	}
	m.ID = messageID
	m.CreatedAt = now
	m.UpdatedAt = now
	return messageID, nil
}

// 列某人在某文件夹里的邮件；keyword 对主题、发件人与正文做大小写不敏感子串匹配。
func (d *DB) ListMailMessages(ctx context.Context, userID int64, folder string, page, pageSize int, keyword string) ([]domain.MailMessage, int, error) {
	if err := checkPagination(page, pageSize); err != nil {
		return nil, 0, err
	}
	if folder == "" {
		return nil, 0, fmt.Errorf("%w: 文件夹不能为空", ErrInvalidValue)
	}
	where, args := mailMessageFilter(userID, folder, keyword)

	var total int
	if err := d.QueryRow(ctx, `SELECT COUNT(*)
		FROM mail_messages m JOIN mail_message_recipients r ON r.message_id = m.id`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("统计邮件数: %w", err)
	}

	listArgs := append([]any{}, args...)
	listArgs = append(listArgs, pageSize, (page-1)*pageSize)
	rows, err := d.Query(ctx, `SELECT `+mailMessageColumns+`
		FROM mail_messages m JOIN mail_message_recipients r ON r.message_id = m.id`+where+
		` ORDER BY m.created_at DESC, m.id DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("列邮件: %w", err)
	}
	defer rows.Close()

	out := []domain.MailMessage{}
	for rows.Next() {
		m, err := scanMailMessage(rows.Scan)
		if err != nil {
			return nil, 0, fmt.Errorf("读邮件: %w", err)
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("遍历邮件: %w", err)
	}
	return out, total, nil
}

// ListMailItems 列当前用户某文件夹下的邮件，带已读状态与附件清单。
// 一次查询取邮件与收件关联（含 is_read），再一次查询批量取这页邮件的附件，
// 不按邮件逐条查（那是 N+1）。
func (d *DB) ListMailItems(ctx context.Context, userID int64, folder string, page, pageSize int, keyword string) ([]domain.MailItem, int, error) {
	if err := checkPagination(page, pageSize); err != nil {
		return nil, 0, err
	}
	if folder == "" {
		return nil, 0, fmt.Errorf("%w: 文件夹不能为空", ErrInvalidValue)
	}
	where, args := mailMessageFilter(userID, folder, keyword)

	var total int
	if err := d.QueryRow(ctx, `SELECT COUNT(*)
		FROM mail_messages m JOIN mail_message_recipients r ON r.message_id = m.id`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("统计邮件数: %w", err)
	}

	listArgs := append([]any{}, args...)
	listArgs = append(listArgs, pageSize, (page-1)*pageSize)
	rows, err := d.Query(ctx, `SELECT `+mailMessageColumns+`, r.is_read
		FROM mail_messages m JOIN mail_message_recipients r ON r.message_id = m.id`+where+
		` ORDER BY m.created_at DESC, m.id DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("列邮件: %w", err)
	}
	defer rows.Close()

	out := []domain.MailItem{}
	messageIDs := []int64{}
	for rows.Next() {
		item, err := scanMailItem(rows.Scan)
		if err != nil {
			return nil, 0, fmt.Errorf("读邮件: %w", err)
		}
		out = append(out, *item)
		messageIDs = append(messageIDs, item.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("遍历邮件: %w", err)
	}
	if err := d.fillMailAttachments(ctx, out, messageIDs); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// 把这一页邮件的附件一次查回来，按 message_id 分组装进各项。
func (d *DB) fillMailAttachments(ctx context.Context, items []domain.MailItem, messageIDs []int64) error {
	byMessage := map[int64][]domain.MailAttachment{}
	for i := range items {
		items[i].Attachments = []domain.MailAttachment{}
	}
	if len(messageIDs) == 0 {
		return nil
	}
	args := make([]any, 0, len(messageIDs))
	for _, id := range messageIDs {
		args = append(args, id)
	}
	rows, err := d.Query(ctx, `SELECT id, message_id, file_id, filename, content_type, size_bytes, created_at
		FROM mail_attachments WHERE message_id IN (`+Placeholders(len(messageIDs))+`) ORDER BY id`, args...)
	if err != nil {
		return fmt.Errorf("批量查邮件附件: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var a domain.MailAttachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.FileID, &a.Filename, &a.ContentType,
			&a.SizeBytes, &a.CreatedAt); err != nil {
			return fmt.Errorf("读邮件附件: %w", err)
		}
		byMessage[a.MessageID] = append(byMessage[a.MessageID], a)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历邮件附件: %w", err)
	}
	for i := range items {
		if attachments, ok := byMessage[items[i].ID]; ok {
			items[i].Attachments = attachments
		}
	}
	return nil
}

// 取一封邮件与该用户在这封邮件上的收件关联；查不到本人的关联按不存在处理。
func (d *DB) GetMailMessage(ctx context.Context, userID int64, messageID int64) (*domain.MailMessage, *domain.MailRecipient, error) {
	row := d.QueryRow(ctx, `SELECT `+mailMessageColumns+`,
		r.message_id, r.user_id, r.folder, r.is_read, r.status, r.created_at
		FROM mail_messages m JOIN mail_message_recipients r ON r.message_id = m.id
		WHERE m.id = ? AND r.user_id = ?`, messageID, userID)
	m, r, err := scanMailMessageWithRecipient(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("取邮件 %d: %w", messageID, err)
	}
	return m, r, nil
}

// 标记已读或未读；只动该用户自己的收件关联行。
func (d *DB) SetMailMessageRead(ctx context.Context, userID, messageID int64, read bool) error {
	res, err := d.Exec(ctx, `UPDATE mail_message_recipients SET is_read = ?
		WHERE message_id = ? AND user_id = ?`, read, messageID, userID)
	if err != nil {
		return fmt.Errorf("标记邮件 %d 的已读状态: %w", messageID, err)
	}
	return checkMailRecipientUpdated(ctx, d, res, messageID, userID)
}

// ListMailRecipients 列某人在某个文件夹里的全部收件关联，按 message_id 升序。
// IMAP 的序号与 UID 顺序、POP3 的会话快照都依赖这个顺序，所以不分页。
func (d *DB) ListMailRecipients(ctx context.Context, userID int64, folder string) ([]domain.MailRecipient, error) {
	if folder == "" {
		return nil, fmt.Errorf("%w: 文件夹不能为空", ErrInvalidValue)
	}
	rows, err := d.Query(ctx, `SELECT message_id, user_id, folder, is_read, status, created_at
		FROM mail_message_recipients WHERE user_id = ? AND folder = ? ORDER BY message_id`, userID, folder)
	if err != nil {
		return nil, fmt.Errorf("列用户 %d 在文件夹 %q 的收件关联: %w", userID, folder, err)
	}
	defer rows.Close()

	out := []domain.MailRecipient{}
	for rows.Next() {
		var r domain.MailRecipient
		var isRead any
		if err := rows.Scan(&r.MessageID, &r.UserID, &r.Folder, &isRead, &r.Status, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("读用户 %d 在文件夹 %q 的收件关联: %w", userID, folder, err)
		}
		read, err := toBool(isRead)
		if err != nil {
			return nil, fmt.Errorf("解析邮件 %d 的已读状态: %w", r.MessageID, err)
		}
		r.IsRead = read
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 %d 在文件夹 %q 的收件关联: %w", userID, folder, err)
	}
	return out, nil
}

// DeleteMailRecipient 永久删掉某封邮件对某个用户的关联行；邮件本体与别人的关联不动。
// IMAP 在「已删除」文件夹里 EXPUNGE 才走到这里。
func (d *DB) DeleteMailRecipient(ctx context.Context, userID, messageID int64) error {
	res, err := d.Exec(ctx, `DELETE FROM mail_message_recipients WHERE message_id = ? AND user_id = ?`,
		messageID, userID)
	if err != nil {
		return fmt.Errorf("删邮件 %d 的收件关联: %w", messageID, err)
	}
	return checkMailRecipientUpdated(ctx, d, res, messageID, userID)
}

// SetMailMessagesRead 批量设置某人多封邮件的已读状态，返回改动的行数。
func (d *DB) SetMailMessagesRead(ctx context.Context, userID int64, messageIDs []int64, read bool) (int64, error) {
	if len(messageIDs) == 0 {
		return 0, fmt.Errorf("%w: 邮件 ID 列表不能为空", ErrInvalidValue)
	}
	args := make([]any, 0, len(messageIDs)+2)
	args = append(args, read, userID)
	for _, id := range messageIDs {
		args = append(args, id)
	}
	res, err := d.Exec(ctx, `UPDATE mail_message_recipients SET is_read = ?
		WHERE user_id = ? AND message_id IN (`+Placeholders(len(messageIDs))+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("批量标记邮件的已读状态: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("批量标记邮件的已读状态: 取影响行数: %w", err)
	}
	return n, nil
}

// MoveMailMessages 批量把某人多封邮件移到目标文件夹，返回改动的行数。
func (d *DB) MoveMailMessages(ctx context.Context, userID int64, messageIDs []int64, folder string) (int64, error) {
	if len(messageIDs) == 0 {
		return 0, fmt.Errorf("%w: 邮件 ID 列表不能为空", ErrInvalidValue)
	}
	if folder == "" {
		return 0, fmt.Errorf("%w: 目标文件夹不能为空", ErrInvalidValue)
	}
	args := make([]any, 0, len(messageIDs)+3)
	args = append(args, folder, mailFolderStatus(folder), userID)
	for _, id := range messageIDs {
		args = append(args, id)
	}
	res, err := d.Exec(ctx, `UPDATE mail_message_recipients SET folder = ?, status = ?
		WHERE user_id = ? AND message_id IN (`+Placeholders(len(messageIDs))+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("批量移动邮件到文件夹 %q: %w", folder, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("批量移动邮件到文件夹 %q: 取影响行数: %w", folder, err)
	}
	return n, nil
}

// ClearMailFolderMessages 删掉某人在某个文件夹下的全部收件关联行，返回删掉的行数。
// folder 是系统文件夹名或自定义文件夹 ID 的十进制字符串。
func (d *DB) ClearMailFolderMessages(ctx context.Context, userID int64, folder string) (int64, error) {
	res, err := d.Exec(ctx, `DELETE FROM mail_message_recipients WHERE user_id = ? AND folder = ?`,
		userID, folder)
	if err != nil {
		return 0, fmt.Errorf("清空文件夹 %s 的邮件: %w", folder, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("清空文件夹 %s 的邮件: 取影响行数: %w", folder, err)
	}
	return n, nil
}

// MarkMailFolderRead 把某人在某个文件夹下的未读邮件全部标为已读，返回改动的行数。
func (d *DB) MarkMailFolderRead(ctx context.Context, userID int64, folder string) (int64, error) {
	res, err := d.Exec(ctx, `UPDATE mail_message_recipients SET is_read = ?
		WHERE user_id = ? AND folder = ? AND is_read = ?`,
		true, userID, folder, false)
	if err != nil {
		return 0, fmt.Errorf("把文件夹 %s 的邮件标为已读: %w", folder, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("把文件夹 %s 的邮件标为已读: 取影响行数: %w", folder, err)
	}
	return n, nil
}

// RecallMailMessage 撤回发件人的一封信：站内收件人的副本移进已删除，发件人的副本记下撤回时间。
// 站内收件人是同一封报文落的那条收信记录上的关联行，靠 RFC Message-ID 对上。
// 返回被撤掉的站内收件人用户 ID 与撤回时间；站内没有收件人时不记撤回时间——撤不回来就不能算撤回过。
func (d *DB) RecallMailMessage(ctx context.Context, userID, messageID int64) ([]int64, int64, error) {
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("开启事务: %w", err)
	}
	var rfcMessageID string
	if err := tx.QueryRow(ctx, `SELECT m.message_id FROM mail_messages m
		JOIN mail_message_recipients r ON r.message_id = m.id
		WHERE m.id = ? AND r.user_id = ?`, messageID, userID).Scan(&rfcMessageID); err != nil {
		return nil, 0, rollbackTx(tx, fmt.Errorf("取发件人 %d 的邮件 %d: %w", userID, messageID, err))
	}

	rows, err := tx.QueryRows(ctx, `SELECT m.id, r.user_id FROM mail_messages m
		JOIN mail_message_recipients r ON r.message_id = m.id
		WHERE m.message_id = ? AND m.direction = 0`, rfcMessageID)
	if err != nil {
		return nil, 0, rollbackTx(tx, fmt.Errorf("查站内收件人: %w", err))
	}
	type localRecipient struct {
		messageID int64
		userID    int64
	}
	locals := []localRecipient{}
	for rows.Next() {
		var l localRecipient
		if err := rows.Scan(&l.messageID, &l.userID); err != nil {
			rows.Close()
			return nil, 0, rollbackTx(tx, fmt.Errorf("读站内收件人: %w", err))
		}
		locals = append(locals, l)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, rollbackTx(tx, fmt.Errorf("遍历站内收件人: %w", err))
	}
	rows.Close()

	if len(locals) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, 0, fmt.Errorf("提交事务: %w", err)
		}
		return nil, 0, nil
	}

	now := Now()
	recalledUserIDs := make([]int64, 0, len(locals))
	for _, l := range locals {
		if _, err := tx.Exec(ctx, `UPDATE mail_message_recipients SET folder = ?, status = ?
			WHERE message_id = ? AND user_id = ?`,
			MailFolderDeleted, MailRecipientStatusDeleted, l.messageID, l.userID); err != nil {
			return nil, 0, rollbackTx(tx, fmt.Errorf("撤掉站内收件人 %d 的副本: %w", l.userID, err))
		}
		recalledUserIDs = append(recalledUserIDs, l.userID)
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_messages SET recalled_at = ?, updated_at = ? WHERE id = ?`,
		now, now, messageID); err != nil {
		return nil, 0, rollbackTx(tx, fmt.Errorf("给邮件 %d 记撤回时间: %w", messageID, err))
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, fmt.Errorf("提交事务: %w", err)
	}
	return recalledUserIDs, now, nil
}

// PurgeMailRecipientIfDeleted 收件关联已在「已删除」时永久删掉这一行，返回是否删了。
// 邮件本体与别人的关联不动（同 IMAP Trash 里 EXPUNGE）；不在「已删除」时什么都不做。
func (d *DB) PurgeMailRecipientIfDeleted(ctx context.Context, userID, messageID int64) (bool, error) {
	res, err := d.Exec(ctx, `DELETE FROM mail_message_recipients
		WHERE message_id = ? AND user_id = ? AND folder = ?`, messageID, userID, MailFolderDeleted)
	if err != nil {
		return false, fmt.Errorf("永久删除邮件 %d 对应用户 %d 的收件关联: %w", messageID, userID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("永久删除邮件 %d 的收件关联: 取影响行数: %w", messageID, err)
	}
	return n > 0, nil
}

// PurgeMailRecipientsIfDeleted 永久删掉指定邮件里已在「已删除」的那几封的收件关联行，返回删掉的行数。
func (d *DB) PurgeMailRecipientsIfDeleted(ctx context.Context, userID int64, messageIDs []int64) (int64, error) {
	if len(messageIDs) == 0 {
		return 0, fmt.Errorf("%w: 邮件 ID 列表不能为空", ErrInvalidValue)
	}
	args := make([]any, 0, len(messageIDs)+2)
	args = append(args, userID, MailFolderDeleted)
	for _, id := range messageIDs {
		args = append(args, id)
	}
	res, err := d.Exec(ctx, `DELETE FROM mail_message_recipients
		WHERE user_id = ? AND folder = ? AND message_id IN (`+Placeholders(len(messageIDs))+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("批量永久删除已删除文件夹中的邮件: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("批量永久删除已删除文件夹中的邮件: 取影响行数: %w", err)
	}
	return n, nil
}

// 删邮件：移进已删除并标记删除状态，邮件本体保留（软删）。
func (d *DB) DeleteMailMessage(ctx context.Context, userID, messageID int64) error {
	res, err := d.Exec(ctx, `UPDATE mail_message_recipients SET folder = ?, status = ?
		WHERE message_id = ? AND user_id = ?`,
		MailFolderDeleted, MailRecipientStatusDeleted, messageID, userID)
	if err != nil {
		return fmt.Errorf("删邮件 %d: %w", messageID, err)
	}
	return checkMailRecipientUpdated(ctx, d, res, messageID, userID)
}

// 移动邮件到目标文件夹；目标只能是系统文件夹名或自定义文件夹 ID 的十进制字符串。
func (d *DB) MoveMailMessage(ctx context.Context, userID, messageID int64, folder string) error {
	if folder == "" {
		return fmt.Errorf("%w: 目标文件夹不能为空", ErrInvalidValue)
	}
	res, err := d.Exec(ctx, `UPDATE mail_message_recipients SET folder = ?, status = ?
		WHERE message_id = ? AND user_id = ?`,
		folder, mailFolderStatus(folder), messageID, userID)
	if err != nil {
		return fmt.Errorf("移动邮件 %d 到文件夹 %q: %w", messageID, folder, err)
	}
	return checkMailRecipientUpdated(ctx, d, res, messageID, userID)
}

// 写一条附件引用；字节由文件存储服务持有。
func (d *DB) CreateMailAttachment(ctx context.Context, a *domain.MailAttachment) (int64, error) {
	if a.MessageID <= 0 {
		return 0, fmt.Errorf("%w: 附件的邮件 ID 必须为正数，收到 %d", ErrInvalidValue, a.MessageID)
	}
	if a.FileID <= 0 {
		return 0, fmt.Errorf("%w: 附件的文件 ID 必须为正数，收到 %d", ErrInvalidValue, a.FileID)
	}
	now := Now()
	id, err := d.insertAndGetID(ctx, `INSERT INTO mail_attachments
		(message_id, file_id, filename, content_type, size_bytes, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		a.MessageID, a.FileID, a.Filename, a.ContentType, a.SizeBytes, now)
	if err != nil {
		return 0, fmt.Errorf("写邮件 %d 的附件: %w", a.MessageID, err)
	}
	a.ID = id
	a.CreatedAt = now
	return id, nil
}

// 列一封邮件的全部附件。
func (d *DB) ListMailAttachments(ctx context.Context, messageID int64) ([]domain.MailAttachment, error) {
	rows, err := d.Query(ctx, `SELECT id, message_id, file_id, filename, content_type, size_bytes, created_at
		FROM mail_attachments WHERE message_id = ? ORDER BY id`, messageID)
	if err != nil {
		return nil, fmt.Errorf("列邮件 %d 的附件: %w", messageID, err)
	}
	defer rows.Close()

	out := []domain.MailAttachment{}
	for rows.Next() {
		var a domain.MailAttachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.FileID, &a.Filename, &a.ContentType,
			&a.SizeBytes, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("读邮件 %d 的附件: %w", messageID, err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历邮件 %d 的附件: %w", messageID, err)
	}
	return out, nil
}

// 取一个附件；附件必须属于该用户可见的邮件，否则按不存在处理。
func (d *DB) GetMailAttachment(ctx context.Context, userID, messageID, attachmentID int64) (*domain.MailAttachment, error) {
	row := d.QueryRow(ctx, `SELECT a.id, a.message_id, a.file_id, a.filename, a.content_type, a.size_bytes, a.created_at
		FROM mail_attachments a
		JOIN mail_message_recipients r ON r.message_id = a.message_id
		WHERE a.id = ? AND a.message_id = ? AND r.user_id = ?`, attachmentID, messageID, userID)
	var a domain.MailAttachment
	err := row.Scan(&a.ID, &a.MessageID, &a.FileID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("取邮件 %d 的附件 %d: %w", messageID, attachmentID, err)
	}
	return &a, nil
}

// 按文件夹统计某人的邮件数量、未读数量与占用字节数；只统计收件关联行还在的邮件。
// 文件夹键就是收件关联里的 folder：系统文件夹用名字，自定义文件夹用十进制 ID。
func (d *DB) MailFolderStats(ctx context.Context, userID int64) ([]domain.MailFolderStat, error) {
	// is_read 在 SQLite/MySQL 是 0/1 整数、在 Postgres 是 BOOLEAN，
	// CASE WHEN 按真值判断，三种方言都能数出未读行数。
	rows, err := d.Query(ctx, `SELECT r.folder, COUNT(*), SUM(CASE WHEN r.is_read THEN 0 ELSE 1 END), COALESCE(SUM(m.size_bytes), 0)
		FROM mail_message_recipients r JOIN mail_messages m ON m.id = r.message_id
		WHERE r.user_id = ? GROUP BY r.folder`, userID)
	if err != nil {
		return nil, fmt.Errorf("统计用户 %d 的邮件文件夹占用: %w", userID, err)
	}
	defer rows.Close()

	out := []domain.MailFolderStat{}
	for rows.Next() {
		var s domain.MailFolderStat
		if err := rows.Scan(&s.Folder, &s.Count, &s.UnreadCount, &s.SizeBytes); err != nil {
			return nil, fmt.Errorf("读用户 %d 的邮件文件夹统计: %w", userID, err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 %d 的邮件文件夹统计: %w", userID, err)
	}
	return out, nil
}

// 列某人的自定义文件夹。
func (d *DB) ListMailFolders(ctx context.Context, userID int64) ([]domain.MailFolder, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, name, parent_id, created_at, updated_at
		FROM mail_folders WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, fmt.Errorf("列用户 %d 的邮件文件夹: %w", userID, err)
	}
	defer rows.Close()

	out := []domain.MailFolder{}
	for rows.Next() {
		var f domain.MailFolder
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.ParentID, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, fmt.Errorf("读用户 %d 的邮件文件夹: %w", userID, err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 %d 的邮件文件夹: %w", userID, err)
	}
	return out, nil
}

// GetMailFolder 取本人的一个自定义文件夹；不存在或不是本人的按不存在处理。
func (d *DB) GetMailFolder(ctx context.Context, userID, folderID int64) (*domain.MailFolder, error) {
	return getMailFolderOn(ctx, d, userID, folderID)
}

func getMailFolderOn(ctx context.Context, h rowQuerier, userID, folderID int64) (*domain.MailFolder, error) {
	row := h.QueryRow(ctx, `SELECT id, user_id, name, parent_id, created_at, updated_at
		FROM mail_folders WHERE id = ? AND user_id = ?`, folderID, userID)
	f, err := scanMailFolder(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("取用户 %d 的邮件文件夹 %d: %w", userID, folderID, err)
	}
	return f, nil
}

// 同一用户下文件夹名唯一（大小写不敏感）；excludeID 用于改名时排除自己。
// 比较在 Go 里做：各方言的字符串排序规则不同（MySQL 默认不区分大小写，SQLite/Postgres 区分），
// 放在 SQL 里会让同一个产品在不同后端上行为不一样。
func checkMailFolderNameFree(ctx context.Context, h rowsQuerier, userID int64, name string, excludeID int64) error {
	rows, err := h.QueryRows(ctx, `SELECT id, name FROM mail_folders
		WHERE user_id = ? AND id <> ?`, userID, excludeID)
	if err != nil {
		return fmt.Errorf("列同名文件夹 %q: %w", name, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var existing string
		if err := rows.Scan(&id, &existing); err != nil {
			return fmt.Errorf("读同名文件夹 %q: %w", name, err)
		}
		if strings.EqualFold(existing, name) {
			return fmt.Errorf("%w: 文件夹 %q 已存在", ErrMailFolderNameTaken, name)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历同名文件夹 %q: %w", name, err)
	}
	return nil
}

// 建自定义文件夹；父文件夹必须属于同一用户，0 表示顶层；同一用户下不许重名。
func (d *DB) CreateMailFolder(ctx context.Context, f *domain.MailFolder) (int64, error) {
	name := strings.TrimSpace(f.Name)
	if name == "" {
		return 0, fmt.Errorf("%w: 文件夹名不能为空", ErrInvalidValue)
	}
	if f.UserID <= 0 {
		return 0, fmt.Errorf("%w: 文件夹的归属用户 ID 必须为正数，收到 %d", ErrInvalidValue, f.UserID)
	}
	if f.ParentID < 0 {
		return 0, fmt.Errorf("%w: 父文件夹 ID 不能为负数，收到 %d", ErrInvalidValue, f.ParentID)
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("开启事务: %w", err)
	}
	if f.ParentID != 0 {
		var owner int64
		err := tx.QueryRow(ctx, `SELECT user_id FROM mail_folders WHERE id = ?`, f.ParentID).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, rollbackTx(tx, fmt.Errorf("%w: 父文件夹 %d 不存在", ErrInvalidValue, f.ParentID))
		}
		if err != nil {
			return 0, rollbackTx(tx, fmt.Errorf("查父文件夹 %d: %w", f.ParentID, err))
		}
		if owner != f.UserID {
			return 0, rollbackTx(tx, fmt.Errorf("%w: 父文件夹 %d 不属于该用户", ErrInvalidValue, f.ParentID))
		}
	}
	if err := checkMailFolderNameFree(ctx, tx, f.UserID, name, 0); err != nil {
		return 0, rollbackTx(tx, err)
	}
	now := Now()
	id, err := insertAndGetIDTx(ctx, tx, `INSERT INTO mail_folders
		(user_id, name, parent_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		f.UserID, name, f.ParentID, now, now)
	if err != nil {
		return 0, rollbackTx(tx, fmt.Errorf("建邮件文件夹 %q: %w", name, err))
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交事务: %w", err)
	}
	f.ID = id
	f.Name = name
	f.CreatedAt = now
	f.UpdatedAt = now
	return id, nil
}

// RenameMailFolder 改名本人的自定义文件夹；同一用户下不许重名。
func (d *DB) RenameMailFolder(ctx context.Context, userID, folderID int64, name string) (*domain.MailFolder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: 文件夹名不能为空", ErrInvalidValue)
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("开启事务: %w", err)
	}
	folder, err := getMailFolderOn(ctx, tx, userID, folderID)
	if err != nil {
		return nil, rollbackTx(tx, err)
	}
	if err := checkMailFolderNameFree(ctx, tx, userID, name, folderID); err != nil {
		return nil, rollbackTx(tx, err)
	}
	now := Now()
	if _, err := tx.Exec(ctx, `UPDATE mail_folders SET name = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		name, now, folderID, userID); err != nil {
		return nil, rollbackTx(tx, fmt.Errorf("改邮件文件夹 %d 的名字: %w", folderID, err))
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交事务: %w", err)
	}
	folder.Name = name
	folder.UpdatedAt = now
	return folder, nil
}

// 删自定义文件夹；只删本人的，里面的邮件移回收件箱，不删邮件本身。
func (d *DB) DeleteMailFolder(ctx context.Context, userID, folderID int64) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	res, err := tx.Exec(ctx, `DELETE FROM mail_folders WHERE id = ? AND user_id = ?`, folderID, userID)
	if err != nil {
		return rollbackTx(tx, fmt.Errorf("删邮件文件夹 %d: %w", folderID, err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return rollbackTx(tx, fmt.Errorf("删邮件文件夹 %d: 取影响行数: %w", folderID, err))
	}
	if n == 0 {
		return rollbackTx(tx, ErrNotFound)
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_message_recipients SET folder = ?, status = ?
		WHERE user_id = ? AND folder = ?`,
		MailFolderInbox, MailRecipientStatusNormal, userID, strconv.FormatInt(folderID, 10)); err != nil {
		return rollbackTx(tx, fmt.Errorf("把文件夹 %d 里的邮件移回收件箱: %w", folderID, err))
	}
	// 子文件夹提到顶层：父文件夹没了，parent_id 指向不存在的行会算成孤儿。
	if _, err := tx.Exec(ctx, `UPDATE mail_folders SET parent_id = 0 WHERE user_id = ? AND parent_id = ?`,
		userID, folderID); err != nil {
		return rollbackTx(tx, fmt.Errorf("把文件夹 %d 的子文件夹提到顶层: %w", folderID, err))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

// 扫描一行自定义文件夹。
func scanMailFolder(scan func(dest ...any) error) (*domain.MailFolder, error) {
	var f domain.MailFolder
	if err := scan(&f.ID, &f.UserID, &f.Name, &f.ParentID, &f.CreatedAt, &f.UpdatedAt); err != nil {
		return nil, err
	}
	return &f, nil
}

// 找邮箱归属人：账号（用户名）匹配即本人。
// 站内邮箱地址就是「用户名@收信域名」，归属只按账号判；域名是否属于本实例由调用方按收信域名列表校验。
func (d *DB) MailboxOwner(ctx context.Context, account string) (*domain.User, error) {
	if account == "" {
		return nil, fmt.Errorf("%w: 邮箱账号不能为空", ErrInvalidValue)
	}
	u, err := d.UserByUsername(ctx, account)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按账号 %q 查用户: %w", account, err)
	}
	return u, nil
}

// 拼邮件列表的过滤条件：收件人、文件夹与关键词；计数与列表共用同一条件。
func mailMessageFilter(userID int64, folder, keyword string) (string, []any) {
	where := " WHERE r.user_id = ? AND r.folder = ?"
	args := []any{userID, folder}
	if keyword == "" {
		return where, args
	}
	like := "%" + escapeLike(strings.ToLower(keyword)) + "%"
	where += ` AND (LOWER(m.subject) LIKE ? ESCAPE '!'
		OR LOWER(m.from_name) LIKE ? ESCAPE '!'
		OR LOWER(m.from_address) LIKE ? ESCAPE '!'
		OR LOWER(m.text_body) LIKE ? ESCAPE '!'
		OR LOWER(m.html_body) LIKE ? ESCAPE '!')`
	args = append(args, like, like, like, like, like)
	return where, args
}

// 目标文件夹对应的收件关联状态：垃圾箱标垃圾，已删除标删除，其余为正常。
func mailFolderStatus(folder string) int {
	switch folder {
	case MailFolderJunk:
		return MailRecipientStatusJunk
	case MailFolderDeleted:
		return MailRecipientStatusDeleted
	default:
		return MailRecipientStatusNormal
	}
}

// 确认这次更新确实落在该用户的收件关联行上；没有行说明邮件不属于该用户。
func checkMailRecipientUpdated(ctx context.Context, d *DB, res sql.Result, messageID, userID int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("取影响行数: %w", err)
	}
	if n > 0 {
		return nil
	}
	var exists int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM mail_message_recipients
		WHERE message_id = ? AND user_id = ?`, messageID, userID).Scan(&exists); err != nil {
		return fmt.Errorf("确认邮件 %d 是否属于用户 %d: %w", messageID, userID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}

// 地址列表列存 JSON 数组字符串；空列表存 "[]"，读出来仍是空数组而不是 null。
func encodeAddressList(addresses []string) (string, error) {
	if len(addresses) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(addresses)
	if err != nil {
		return "", fmt.Errorf("序列化地址列表: %w", err)
	}
	return string(raw), nil
}

// 解析地址列表列；解析失败必须报错，不能当成空列表糊过去。
func decodeAddressList(raw string) ([]string, error) {
	var addresses []string
	if err := json.Unmarshal([]byte(raw), &addresses); err != nil {
		return nil, fmt.Errorf("解析地址列表 %q: %w", raw, err)
	}
	if addresses == nil {
		addresses = []string{}
	}
	return addresses, nil
}

// 扫描一行邮件；地址列在库里是 JSON 数组字符串，要解出来。
func scanMailMessage(scan func(dest ...any) error) (*domain.MailMessage, error) {
	var m domain.MailMessage
	var toAddress, ccAddress, bccAddress string
	var spfPass, dkimPass any
	if err := scan(&m.ID, &m.Direction, &m.Subject, &m.FromName, &m.FromAddress, &m.ReplyTo,
		&toAddress, &ccAddress, &bccAddress, &m.TextBody, &m.HtmlBody, &m.SizeBytes, &m.MessageID,
		&spfPass, &dkimPass, &m.DeliveryError, &m.ReceivedAt, &m.SentAt, &m.CreatedAt, &m.UpdatedAt,
		&m.RecalledAt); err != nil {
		return nil, err
	}
	var err error
	if m.ToAddress, err = decodeAddressList(toAddress); err != nil {
		return nil, err
	}
	if m.CcAddress, err = decodeAddressList(ccAddress); err != nil {
		return nil, err
	}
	if m.BccAddress, err = decodeAddressList(bccAddress); err != nil {
		return nil, err
	}
	if m.SPFPass, err = toBool(spfPass); err != nil {
		return nil, err
	}
	if m.DKIMPass, err = toBool(dkimPass); err != nil {
		return nil, err
	}
	return &m, nil
}

// 扫描一行邮件与它的收件关联已读状态。
func scanMailItem(scan func(dest ...any) error) (*domain.MailItem, error) {
	var m domain.MailMessage
	var toAddress, ccAddress, bccAddress string
	var spfPass, dkimPass, isRead any
	if err := scan(&m.ID, &m.Direction, &m.Subject, &m.FromName, &m.FromAddress, &m.ReplyTo,
		&toAddress, &ccAddress, &bccAddress, &m.TextBody, &m.HtmlBody, &m.SizeBytes, &m.MessageID,
		&spfPass, &dkimPass, &m.DeliveryError, &m.ReceivedAt, &m.SentAt, &m.CreatedAt, &m.UpdatedAt,
		&m.RecalledAt, &isRead); err != nil {
		return nil, err
	}
	var err error
	if m.ToAddress, err = decodeAddressList(toAddress); err != nil {
		return nil, err
	}
	if m.CcAddress, err = decodeAddressList(ccAddress); err != nil {
		return nil, err
	}
	if m.BccAddress, err = decodeAddressList(bccAddress); err != nil {
		return nil, err
	}
	if m.SPFPass, err = toBool(spfPass); err != nil {
		return nil, err
	}
	if m.DKIMPass, err = toBool(dkimPass); err != nil {
		return nil, err
	}
	read, err := toBool(isRead)
	if err != nil {
		return nil, err
	}
	return &domain.MailItem{MailMessage: m, IsRead: read, Attachments: []domain.MailAttachment{}}, nil
}

// 扫描一行邮件加上该用户在这封邮件上的收件关联。
func scanMailMessageWithRecipient(scan func(dest ...any) error) (*domain.MailMessage, *domain.MailRecipient, error) {
	var m domain.MailMessage
	var toAddress, ccAddress, bccAddress string
	var spfPass, dkimPass any
	var r domain.MailRecipient
	var isRead any
	if err := scan(&m.ID, &m.Direction, &m.Subject, &m.FromName, &m.FromAddress, &m.ReplyTo,
		&toAddress, &ccAddress, &bccAddress, &m.TextBody, &m.HtmlBody, &m.SizeBytes, &m.MessageID,
		&spfPass, &dkimPass, &m.DeliveryError, &m.ReceivedAt, &m.SentAt, &m.CreatedAt, &m.UpdatedAt,
		&m.RecalledAt, &r.MessageID, &r.UserID, &r.Folder, &isRead, &r.Status, &r.CreatedAt); err != nil {
		return nil, nil, err
	}
	var err error
	if m.ToAddress, err = decodeAddressList(toAddress); err != nil {
		return nil, nil, err
	}
	if m.CcAddress, err = decodeAddressList(ccAddress); err != nil {
		return nil, nil, err
	}
	if m.BccAddress, err = decodeAddressList(bccAddress); err != nil {
		return nil, nil, err
	}
	if m.SPFPass, err = toBool(spfPass); err != nil {
		return nil, nil, err
	}
	if m.DKIMPass, err = toBool(dkimPass); err != nil {
		return nil, nil, err
	}
	if r.IsRead, err = toBool(isRead); err != nil {
		return nil, nil, err
	}
	return &m, &r, nil
}
