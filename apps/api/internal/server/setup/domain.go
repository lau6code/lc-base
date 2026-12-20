// Package setup 是初始化向导与连通性探测的 HTTP 端点。
package setup

import (
	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
)

type Handlers struct {
	*webapp.App
}

func New(app *webapp.App) *Handlers {
	return &Handlers{App: app}
}

// 挂载初始化向导端点；引导端点自身不拦「未初始化」。
func (h *Handlers) RegisterPublic(r chi.Router) {
	r.Get("/setup/status", h.handleSetupStatus)
	r.Post("/setup", h.handleSetupSubmit)
	r.Post("/setup/test/database", h.handleSetupTestDatabase)
	r.Post("/setup/test/cache", h.handleSetupTestCache)
	r.Post("/setup/test/storage", h.handleSetupTestStorage)
	r.Post("/setup/test/ldap", h.handleSetupTestLDAP)
	r.Post("/setup/test/mail", h.handleSetupTestMail)
	r.Get("/setup/database", h.handleSetupDatabase)
	r.Get("/setup/storage", h.handleSetupStorage)
	r.Get("/setup/mail", h.handleSetupMail)
}
