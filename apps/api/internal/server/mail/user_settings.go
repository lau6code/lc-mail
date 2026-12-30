package mail

import (
	"net/http"

	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
)

// MailSettingsRequest 是发信设置的请求体。指针使「没传字段」与「传了 false」可区分，
// 没传按非法输入拒绝，不按默认值处理。
type MailSettingsRequest struct {
	KeepSentCopy *bool `json:"keep_sent_copy"`
}

func (h *Handlers) handleGetMailSettings(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	settings, err := h.Mail.GetMailSettings(r.Context(), u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, settings)
}

func (h *Handlers) handleUpdateMailSettings(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req MailSettingsRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	settings, err := h.Mail.UpdateMailSettings(r.Context(), u.ID, req.KeepSentCopy)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, settings)
}
