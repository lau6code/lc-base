// Package user 是用户、角色与头像的 HTTP 端点。
package user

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
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/users", h.handleListUsers)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/users", h.handleCreateUser)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/users/{id}", h.handleGetUser)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Patch("/users/{id}", h.handleUpdateUser)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Delete("/users/{id}", h.handleDeleteUser)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Put("/users/{id}/password", h.handleAdminResetPassword)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/users/{id}/mfa/reset", h.handleAdminResetMFA)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/users/{id}/login-failures/reset", h.handleAdminResetLoginFailures)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/users/{id}/revoke-tokens", h.handleRevokeUserTokens)
	// 头像读取只要求登录：用户列表页与顶栏要显示别人的头像。
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/users/{id}/avatar", h.handleGetUserAvatar)

	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/roles", h.handleListRoles)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/roles/{key}", h.handleGetRole)

	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/auth/avatar", h.handleUploadAvatar)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Delete("/auth/avatar", h.handleDeleteAvatar)
}
