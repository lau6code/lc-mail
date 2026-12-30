// Package admin 是存储运维、邮件测试与操作审计的 HTTP 端点。
package admin

import (
	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
)

type Handlers struct {
	*webapp.App
}

func New(app *webapp.App) *Handlers {
	return &Handlers{App: app}
}

func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/storage/migrate", h.handleStorageMigrate)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/storage/test-target", h.handleStorageTestTarget)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/mail/test", h.handleMailTest)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/twofactor/impact", h.handleTwoFactorImpact)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/storage/purge-orphans", h.handleStoragePurgeOrphans)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/storage/status", h.handleStorageStatus)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/audit", h.handleListAudits)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/mail-reject-rules", h.handleListRejectRules)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/mail-reject-rules", h.handleCreateRejectRule)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Put("/admin/mail-reject-rules/{id}", h.handleUpdateRejectRule)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Delete("/admin/mail-reject-rules/{id}", h.handleDeleteRejectRule)
}
