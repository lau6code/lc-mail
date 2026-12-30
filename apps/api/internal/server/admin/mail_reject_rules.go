package admin

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
	servicemail "github.com/lau6code/lc-mail/apps/api/internal/service/mail"
)

// RejectRuleRequest 是建拒收规则与整条替换规则的请求体；enabled 缺省 true。
type RejectRuleRequest struct {
	Kind    string `json:"kind"`
	Value   string `json:"value"`
	Note    string `json:"note"`
	Enabled *bool  `json:"enabled"`
}

func (r RejectRuleRequest) enabledOrDefault() bool {
	if r.Enabled == nil {
		return true
	}
	return *r.Enabled
}

func (r RejectRuleRequest) rejectInput() servicemail.RejectRuleInput {
	return servicemail.RejectRuleInput{
		Kind:    r.Kind,
		Value:   r.Value,
		Note:    r.Note,
		Enabled: r.enabledOrDefault(),
	}
}

func (h *Handlers) handleListRejectRules(w http.ResponseWriter, r *http.Request) {
	if !h.requireMailService(w) {
		return
	}
	items, err := h.Mail.ListRejectRules(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if items == nil {
		items = []domain.MailRejectRule{}
	}
	webapp.WriteJSON(w, http.StatusOK, items)
}

func (h *Handlers) handleCreateRejectRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMailService(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req RejectRuleRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	item, err := h.Mail.CreateRejectRule(r.Context(), u.ID, req.rejectInput())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, item)
}

func (h *Handlers) handleUpdateRejectRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMailService(w) {
		return
	}
	id, ok := rejectRuleID(w, r)
	if !ok {
		return
	}
	var req RejectRuleRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	item, err := h.Mail.UpdateRejectRule(r.Context(), id, req.rejectInput())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, item)
}

func (h *Handlers) handleDeleteRejectRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMailService(w) {
		return
	}
	id, ok := rejectRuleID(w, r)
	if !ok {
		return
	}
	if err := h.Mail.DeleteRejectRule(r.Context(), id); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// requireMailService 检查邮件服务是否接线；没接线回 503，不能当作没有规则糊过去。
func (h *Handlers) requireMailService(w http.ResponseWriter) bool {
	if h.Mail == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable,
			"邮件服务不可用")
		return false
	}
	return true
}

// rejectID 取路径里的拒收规则 ID。
func rejectRuleID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "规则 ID 非法")
		return 0, false
	}
	return id, true
}
