// Package token 是用户令牌的签发与吊销的 HTTP 端点。
package token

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

func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/auth/tokens", h.handleListTokens)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/auth/tokens", h.handleCreateToken)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Patch("/auth/tokens/{id}", h.handlePatchToken)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Delete("/auth/tokens/{id}", h.handleDeleteToken)
}
