// Package auth 是登录、会话与二次认证的 HTTP 端点。
package auth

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

// 口令公钥不能挂在 SetupDone 分组里：setup 阶段前端就要用它加密管理员口令，否则 required 的实例永远初始化不了。
func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	r.Get("/auth/pubkey", h.handlePasswordPubKey)

	// 二次认证公开端点：凭据是登录时的预认证令牌，还没有身份，不能挂令牌范围守卫。
	r.With(g.SetupDone).Post("/auth/mfa/verify", h.handleMFAVerify)
	r.With(g.SetupDone).Get("/auth/mfa/setup", h.handleMFASetup)
	r.With(g.SetupDone).Post("/auth/mfa/setup/confirm", h.handleMFASetupConfirm)

	r.With(g.SetupDone).Post("/auth/login", h.handleLogin)

	// 重置口令：凭邮件验证码，此刻没有身份，不能挂令牌范围守卫。
	r.With(g.SetupDone).Post("/auth/password-reset/request", h.handlePasswordResetRequest)
	r.With(g.SetupDone).Post("/auth/password-reset/confirm", h.handlePasswordResetConfirm)

	// 登出是幂等的：没有会话也算成功。
	r.With(g.ReadWriteToken, g.SetupDone).Post("/auth/logout", h.handleLogout)
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/auth/me", h.handleMe)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Post("/auth/password", h.handleChangePassword)
}
