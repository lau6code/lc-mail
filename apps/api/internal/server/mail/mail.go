package mail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	servicemail "github.com/lau6code/lc-mail/apps/api/internal/service/mail"
)

// CreateFolderRequest 是建自定义文件夹的请求体；parent_id 缺省 0 = 顶层。
type CreateFolderRequest struct {
	Name     string `json:"name"`
	ParentID int64  `json:"parent_id"`
}

// RenameFolderRequest 是重命名自定义文件夹的请求体。
type RenameFolderRequest struct {
	Name string `json:"name"`
}

// RuleRequest 是建规则与整条替换规则的请求体；enabled 缺省 true。
type RuleRequest struct {
	Name       string                     `json:"name"`
	Priority   int                        `json:"priority"`
	Enabled    *bool                      `json:"enabled"`
	Conditions []domain.MailRuleCondition `json:"conditions"`
	Actions    []domain.MailRuleAction    `json:"actions"`
}

func (r RuleRequest) enabledOrDefault() bool {
	if r.Enabled == nil {
		return true
	}
	return *r.Enabled
}

func (r RuleRequest) ruleInput() servicemail.RuleInput {
	return servicemail.RuleInput{
		Name:       r.Name,
		Priority:   r.Priority,
		Enabled:    r.enabledOrDefault(),
		Conditions: r.Conditions,
		Actions:    r.Actions,
	}
}

// ListMessagesResponse 是邮件列表的响应体；响应项用 domain.MailItem（邮件本体 + 已读状态 + 附件清单）。
type ListMessagesResponse struct {
	Items    []domain.MailItem `json:"items"`
	Total    int               `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
}

// SetReadRequest 是标记已读 / 未读的请求体。
type SetReadRequest struct {
	Read bool `json:"read"`
}

// MoveRequest 是移动邮件的请求体。
type MoveRequest struct {
	Folder string `json:"folder"`
}

// BatchRequest 是批量处理邮件的请求体：动作在 read / unread / move / delete 里。
type BatchRequest struct {
	IDs    []int64 `json:"ids"`
	Action string  `json:"action"`
	// Folder 只在 action=move 时用。
	Folder string `json:"folder"`
}

// SendMessageRequest 是写信请求体。发件人不在请求里：它固定取当前用户的邮箱地址。
type SendMessageRequest struct {
	To                []string `json:"to"`
	Cc                []string `json:"cc"`
	Bcc               []string `json:"bcc"`
	Subject           string   `json:"subject"`
	TextBody          string   `json:"text_body"`
	HtmlBody          string   `json:"html_body"`
	ReplyTo           string   `json:"reply_to"`
	AttachmentFileIDs []int64  `json:"attachment_file_ids"`
}

// SendMessageResponse 是写信成功的响应体。
type SendMessageResponse struct {
	// ID 为 null = 发件人设置了不保留发件副本，「已发送」里没有这条记录。
	ID       *int64 `json:"id"`
	SentAt   int64  `json:"sent_at"`
	Delivery string `json:"delivery"`
}

// AttachmentUploadResponse 是附件上传的响应体。
type AttachmentUploadResponse struct {
	FileID      int64  `json:"file_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
}

func (h *Handlers) handleListMessages(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	page, pageSize, err := webapp.PaginationFromQuery(r)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	folder := strings.TrimSpace(r.URL.Query().Get("folder"))
	keyword := strings.TrimSpace(r.URL.Query().Get("q"))

	items, total, err := h.Mail.ListItems(r.Context(), u.ID, folder, page, pageSize, keyword)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if items == nil {
		items = []domain.MailItem{}
	}
	for i := range items {
		normalizeItem(&items[i])
	}
	webapp.WriteJSON(w, http.StatusOK, ListMessagesResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	})
}

func (h *Handlers) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	msg, recipient, err := h.Mail.GetMessage(r.Context(), u.ID, id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	item, err := h.buildItem(r.Context(), *msg, recipient)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, item)
}

func (h *Handlers) handleSetRead(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	var req SetReadRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if err := h.Mail.SetRead(r.Context(), u.ID, id, req.Read); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	if err := h.Mail.Delete(r.Context(), u.ID, id); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) handleMoveMessage(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	var req MoveRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if err := h.Mail.Move(r.Context(), u.ID, id, req.Folder); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRecallMessage 撤回发件人发出去的信。
// 站内收件人撤得回来，站外收件人撤不回来：撤不回来时把逐个收件人的结果放进 details，
// 不能只回一句「失败」让调用方猜是哪几个。
func (h *Handlers) handleRecallMessage(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	result, err := h.Mail.Recall(r.Context(), u.ID, id)
	if err != nil {
		if errors.Is(err, faults.ErrMailRecallNotPossible) {
			webapp.WriteErrorDetails(w, http.StatusConflict, webapp.ErrCodeMailRecallNotPossible,
				"这封信撤不回来", result)
			return
		}
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, result)
}

// handleBatchMessages 批量处理邮件：标记已读 / 未读、移动、删除。
func (h *Handlers) handleBatchMessages(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req BatchRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	affected, err := h.Mail.BatchMessages(r.Context(), u.ID, req.IDs, req.Action, req.Folder)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]int{"affected": int(affected)})
}

func (h *Handlers) handleDownloadAttachment(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	attID, ok := attachmentID(w, r)
	if !ok {
		return
	}
	attachment, err := h.Mail.GetAttachment(r.Context(), u.ID, id, attID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	rc, file, err := h.Mail.OpenAttachment(r.Context(), attachment.FileID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	defer rc.Close()

	contentType := attachment.ContentType
	if contentType == "" {
		contentType = file.ContentType
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		mime.FormatMediaType("attachment", map[string]string{"filename": attachment.Filename}))
	if _, err := io.Copy(w, rc); err != nil {
		// 响应头已发出，只能留日志：调用方看到的会是截断的附件。
		h.Logger.Error("写附件响应失败", "attachment_id", attachmentID, "err", err)
	}
}

// handleListFolders 列系统文件夹与自定义文件夹。
func (h *Handlers) handleListFolders(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	folders, err := h.Mail.FolderViews(r.Context(), u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, folders)
}

// handleListFolderStats 列各文件夹的邮件数量、未读数量与占用大小。
func (h *Handlers) handleListFolderStats(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	stats, err := h.Mail.FolderStats(r.Context(), u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, stats)
}

func (h *Handlers) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req CreateFolderRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	folder, err := h.Mail.CreateFolder(r.Context(), u.ID, req.Name, req.ParentID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, folder)
}

func (h *Handlers) handleRenameFolder(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := folderID(w, r)
	if !ok {
		return
	}
	var req RenameFolderRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	folder, err := h.Mail.RenameFolder(r.Context(), u.ID, id, req.Name)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, folder)
}

// handleClearFolder 清空一个文件夹：删掉该文件夹下本人的全部邮件。
func (h *Handlers) handleClearFolder(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	if err := h.Mail.ClearFolder(r.Context(), u.ID, chi.URLParam(r, "id")); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleMarkFolderRead 把一个文件夹下本人的邮件全部标为已读。
func (h *Handlers) handleMarkFolderRead(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	if err := h.Mail.MarkFolderRead(r.Context(), u.ID, chi.URLParam(r, "id")); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := folderID(w, r)
	if !ok {
		return
	}
	if err := h.Mail.DeleteFolder(r.Context(), u.ID, id); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) handleListRules(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	rules, err := h.Mail.ListRules(r.Context(), u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if rules == nil {
		rules = []domain.MailRule{}
	}
	webapp.WriteJSON(w, http.StatusOK, rules)
}

func (h *Handlers) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req RuleRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	rule, err := h.Mail.CreateRule(r.Context(), u.ID, req.ruleInput())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, rule)
}

func (h *Handlers) handleUpdateRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "id", "规则")
	if !ok {
		return
	}
	var req RuleRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	rule, err := h.Mail.UpdateRule(r.Context(), u.ID, id, req.ruleInput())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, rule)
}

func (h *Handlers) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "id", "规则")
	if !ok {
		return
	}
	if err := h.Mail.DeleteRule(r.Context(), u.ID, id); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSendMessage 写信：发件人固定为当前用户的邮箱地址。
// 外部收件人投递失败时回 502 并在 details 里带上落库的邮件 ID：失败的邮件仍留在「已发送」里。
func (h *Handlers) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req SendMessageRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	result, err := h.Mail.Compose(r.Context(), u, servicemail.ComposeRequest{
		To:                req.To,
		Cc:                req.Cc,
		Bcc:               req.Bcc,
		Subject:           req.Subject,
		TextBody:          req.TextBody,
		HtmlBody:          req.HtmlBody,
		ReplyTo:           req.ReplyTo,
		AttachmentFileIDs: req.AttachmentFileIDs,
	})
	if err != nil {
		if errors.Is(err, faults.ErrMailDeliveryFailed) && result != nil {
			// 本域收件人已收到、外部收件人没送到时要说清区别：
			// 「本地已送达，外部失败」与「全部失败」对用户是两件事。
			message := "邮件投递失败"
			if result.Delivery == "partial" {
				message = "本域收件人已收到，外部收件人投递失败"
			}
			details := map[string]any{"delivery": result.Delivery}
			if result.MessageID != nil {
				details["id"] = *result.MessageID
			}
			webapp.WriteErrorDetails(w, http.StatusBadGateway, webapp.ErrCodeMailDeliveryFailed,
				message, details)
			return
		}
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, SendMessageResponse{
		ID:       result.MessageID,
		SentAt:   result.SentAt,
		Delivery: result.Delivery,
	})
}

// handleUploadAttachment 上传写信用的附件：二进制进文件存储服务，邮件表只留引用。
func (h *Handlers) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	if h.Files == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "文件服务不可用")
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	limit, err := h.uploadLimitBytes()
	if err != nil {
		h.Logger.Error("读上传大小上限失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	// multipart 体也要有上限：不限的话登录用户能写满磁盘。
	r.Body = http.MaxBytesReader(w, r.Body, limit+webapp.MultipartFramingAllowance)
	content, header, err := r.FormFile("file")
	if err != nil {
		if webapp.IsPayloadTooLarge(err) {
			webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodePayloadTooLarge, "文件过大")
			return
		}
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"请求里没有名为 file 的上传字段")
		return
	}
	defer func() {
		if cerr := content.Close(); cerr != nil {
			h.Logger.Error("关上传的内容流失败", "err", cerr)
		}
	}()
	if header.Size > limit {
		webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodePayloadTooLarge, "文件过大")
		return
	}
	if !webapp.ValidUploadFilename(header.Filename) {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidFilename,
			"文件名不能为空，也不能含路径分隔符")
		return
	}
	file, err := h.Files.Upload(r.Context(), header.Filename, header.Header.Get("Content-Type"),
		content, header.Size, u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, AttachmentUploadResponse{
		FileID:      file.ID,
		Filename:    file.Filename,
		ContentType: file.ContentType,
		SizeBytes:   file.SizeBytes,
	})
}

// uploadLimitBytes 取上传大小上限。
func (h *Handlers) uploadLimitBytes() (int64, error) {
	n := h.Settings.Snapshot().Core.MaxUploadBytes
	if n <= 0 {
		// 0 既可能表示禁止上传也可能表示不限，都不安全，所以报错不猜。
		return 0, fmt.Errorf("core.max_upload_bytes 的值非法: %d", n)
	}
	return int64(n), nil
}

// buildItem 组装详情响应项：已读状态取自当前用户的收件关联，附件清单取自邮件。
func (h *Handlers) buildItem(ctx context.Context, msg domain.MailMessage, recipient *domain.MailRecipient) (domain.MailItem, error) {
	item := domain.MailItem{
		MailMessage: msg,
		IsRead:      false,
		Attachments: []domain.MailAttachment{},
	}
	normalizeItem(&item)
	if recipient != nil {
		item.IsRead = recipient.IsRead
	}
	attachments, err := h.Mail.ListAttachments(ctx, msg.ID)
	if err != nil {
		return item, err
	}
	if len(attachments) > 0 {
		item.Attachments = attachments
	}
	return item, nil
}

// normalizeItem 把空地址列表补成空数组：前端要直接遍历，null 会让它崩。
func normalizeItem(item *domain.MailItem) {
	if item.ToAddress == nil {
		item.ToAddress = []string{}
	}
	if item.CcAddress == nil {
		item.CcAddress = []string{}
	}
	if item.BccAddress == nil {
		item.BccAddress = []string{}
	}
	if item.Attachments == nil {
		item.Attachments = []domain.MailAttachment{}
	}
}

// requireMail 检查邮件服务是否接线；没接线回 503，不能当作空邮箱糊过去。
func (h *Handlers) requireMail(w http.ResponseWriter) bool {
	if h.Mail == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable,
			"邮件服务不可用")
		return false
	}
	return true
}
