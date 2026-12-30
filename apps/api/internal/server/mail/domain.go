// Package mail 是邮件服务域（邮箱读写）的 HTTP 端点。
package mail

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
	servicemail "github.com/lau6code/lc-mail/apps/api/internal/service/mail"
)

type Handlers struct {
	*webapp.App
}

func New(app *webapp.App) *Handlers {
	return &Handlers{App: app}
}

// Register 注册邮件端点；读端点允许只读令牌，写端点要可写令牌。
func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/messages", h.handleListMessages)
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/messages/{id}", h.handleGetMessage)
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/messages/{id}/attachments/{attachment_id}",
		h.handleDownloadAttachment)
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/folders", h.handleListFolders)
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/folders/stats", h.handleListFolderStats)
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/rules", h.handleListRules)

	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/messages/{id}/read", h.handleSetRead)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Delete("/mail/messages/{id}", h.handleDeleteMessage)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/messages/{id}/move", h.handleMoveMessage)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/messages/{id}/recall", h.handleRecallMessage)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/messages/batch", h.handleBatchMessages)

	// 自定义文件夹管理：只对本人；系统文件夹不可改名/删除。
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/folders", h.handleCreateFolder)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Patch("/mail/folders/{id}", h.handleRenameFolder)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Delete("/mail/folders/{id}", h.handleDeleteFolder)
	// 清空与全部已读按文件夹键操作：系统文件夹用名字，自定义文件夹用 ID。
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Delete("/mail/folders/{id}/messages", h.handleClearFolder)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/folders/{id}/read-all", h.handleMarkFolderRead)

	// 收信规则：只对本人；整条替换用 PUT。
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/rules", h.handleCreateRule)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Put("/mail/rules/{id}", h.handleUpdateRule)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Delete("/mail/rules/{id}", h.handleDeleteRule)

	// 个人拒收规则：只对本人；GET 同时返回全局只读规则与本人个人规则。
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/reject-rules", h.handleListUserRejectRules)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/reject-rules", h.handleCreateUserRejectRule)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Put("/mail/reject-rules/{id}", h.handleUpdateUserRejectRule)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Delete("/mail/reject-rules/{id}", h.handleDeleteUserRejectRule)

	// 发信设置：只对本人；库里无设置行时 GET 返回默认值（保留发件副本）。
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/settings", h.handleGetMailSettings)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Put("/mail/settings", h.handleUpdateMailSettings)

	// 写信与附件上传：任何登录用户都能用，发件人固定为自己的邮箱地址。
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/messages", h.handleSendMessage)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/mail/attachments", h.handleUploadAttachment)
}

// messageID 解析路径里的邮件 ID。
func messageID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return pathID(w, r, "id", "邮件")
}

// attachmentID 解析路径里的附件 ID。
func attachmentID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return pathID(w, r, "attachment_id", "附件")
}

// folderID 解析路径里的自定义文件夹 ID。
// 系统文件夹（inbox / sent / deleted / junk）不是 mail_folders 的行，不可改名或删除：
// 按「文件夹不存在」处理，与「别人的文件夹按不存在处理」保持一致口径。
func folderID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := chi.URLParam(r, "id")
	if servicemail.IsSystemFolder(raw) {
		webapp.WriteError(w, http.StatusNotFound, webapp.ErrCodeMailFolderNotFound, "文件夹不存在")
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"文件夹 ID 必须是正整数")
		return 0, false
	}
	return id, true
}

// pathID 解析路径里的正整数 ID。
func pathID(w http.ResponseWriter, r *http.Request, name, what string) (int64, bool) {
	raw := chi.URLParam(r, name)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			what+" ID 必须是正整数")
		return 0, false
	}
	return id, true
}
