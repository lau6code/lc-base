// Package file 是文件的上传与下载的 HTTP 端点。
package file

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
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/files", h.handleUploadFile)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/files", h.handleListFiles)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/files/{id}", h.handleGetFile)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/files/{id}/content", h.handleDownloadFile)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Delete("/files/{id}", h.handleDeleteFile)
}
