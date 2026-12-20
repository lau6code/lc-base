// Package settings 是设置项、配置备份与站点图标的 HTTP 端点。
package settings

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

// 公开的站点图标端点：未登录页面也要显示图标；三个路径指向同一来源（/site-icon 是 index.html 引用，另两个是浏览器猜的路径）。
func (h *Handlers) RegisterPublic(r chi.Router) {
	r.Get("/site-icon", h.handleSiteIcon)
	r.Get("/favicon.svg", h.handleSiteIcon)
	r.Get("/favicon.ico", h.handleSiteIcon)
}

func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/settings", h.handleGetSettings)
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/settings/{key}", h.handleGetSetting)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Patch("/settings", h.handlePatchSettings)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/settings/{key}/reset", h.handleResetSetting)

	// 图标读端点只要求登录：顶栏和普通用户都要看到自己实例的图标。
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/site/icon", h.handleGetSiteIcon)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/site/icon", h.handleUploadSiteIcon)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Delete("/site/icon", h.handleDeleteSiteIcon)

	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/config/export", h.handleConfigExport)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/config/backups", h.handleConfigBackups)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/config/rollback", h.handleConfigRollback)
}
