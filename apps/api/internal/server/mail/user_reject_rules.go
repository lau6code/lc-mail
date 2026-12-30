package mail

import (
	"net/http"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
	servicemail "github.com/lau6code/lc-mail/apps/api/internal/service/mail"
)

// UserRejectRuleRequest 是建个人拒收规则与整条替换规则的请求体；enabled 缺省 true。
type UserRejectRuleRequest struct {
	Kind    string `json:"kind"`
	Value   string `json:"value"`
	Note    string `json:"note"`
	Enabled *bool  `json:"enabled"`
}

func (r UserRejectRuleRequest) enabledOrDefault() bool {
	if r.Enabled == nil {
		return true
	}
	return *r.Enabled
}

func (r UserRejectRuleRequest) rejectInput() servicemail.RejectRuleInput {
	return servicemail.RejectRuleInput{
		Kind:    r.Kind,
		Value:   r.Value,
		Note:    r.Note,
		Enabled: r.enabledOrDefault(),
	}
}

// UserRejectRulesResponse 是个人拒收规则页的并集视图：全局规则只读，个人规则归本人。
type UserRejectRulesResponse struct {
	Global   []domain.MailRejectRule     `json:"global"`
	Personal []domain.MailUserRejectRule `json:"personal"`
}

func (h *Handlers) handleListUserRejectRules(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	global, err := h.Mail.ListRejectRules(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	personal, err := h.Mail.ListUserRejectRules(r.Context(), u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if global == nil {
		global = []domain.MailRejectRule{}
	}
	if personal == nil {
		personal = []domain.MailUserRejectRule{}
	}
	webapp.WriteJSON(w, http.StatusOK, UserRejectRulesResponse{Global: global, Personal: personal})
}

func (h *Handlers) handleCreateUserRejectRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req UserRejectRuleRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	item, err := h.Mail.CreateUserRejectRule(r.Context(), u.ID, req.rejectInput())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, item)
}

func (h *Handlers) handleUpdateUserRejectRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "id", "拒收规则")
	if !ok {
		return
	}
	var req UserRejectRuleRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	item, err := h.Mail.UpdateUserRejectRule(r.Context(), u.ID, id, req.rejectInput())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, item)
}

func (h *Handlers) handleDeleteUserRejectRule(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "id", "拒收规则")
	if !ok {
		return
	}
	if err := h.Mail.DeleteUserRejectRule(r.Context(), u.ID, id); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
