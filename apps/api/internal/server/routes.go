package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/lau6code/lc-base/apps/api/internal/server/admin"
	"github.com/lau6code/lc-base/apps/api/internal/server/auth"
	"github.com/lau6code/lc-base/apps/api/internal/server/credentials"
	"github.com/lau6code/lc-base/apps/api/internal/server/file"
	"github.com/lau6code/lc-base/apps/api/internal/server/ops"
	"github.com/lau6code/lc-base/apps/api/internal/server/settings"
	"github.com/lau6code/lc-base/apps/api/internal/server/setup"
	"github.com/lau6code/lc-base/apps/api/internal/server/token"
	"github.com/lau6code/lc-base/apps/api/internal/server/user"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
)

// 中间件链：Recoverer → WithRequestTimeout → RequestID → AccessLog → SecurityHeaders
// → WithClientIP → WithSession → [路由级] Login / RoleAdmin / 令牌范围 → SetupDone。
// WithSession 不返回错误，只把当前用户放进 context；未登录由 Login 拦，公开端点不因认证解析失败而 500。
func (a *App) Routes() http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.Recoverer)
	r.Use(a.WithRequestTimeout)
	r.Use(webapp.RequestID)
	r.Use(a.AccessLog)
	r.Use(webapp.SecurityHeaders)
	r.Use(a.WithClientIP)
	r.Use(a.WithSession)

	// 未匹配路由：API 回 JSON 404，其余回 SPA；必须在挂载子路由前设，chi 的 Mount 会继承父路由的 NotFound 处理器。
	r.NotFound(a.HandleStatic)

	// 同样必须在挂载子路由前设，否则 chi 默认回 405 空 body、无 Content-Type，违反统一错误形状。
	r.MethodNotAllowed(a.HandleMethodNotAllowed)

	a.mountPublicRoutes(r)
	a.mountAPIRoutes(r)

	// 静态资源（SPA fallback）：chi 静态路由优先于通配符，放最后不会抢 API。
	r.Get("/*", a.HandleStatic)

	return r
}

func (a *App) mountPublicRoutes(r chi.Router) {
	r.Get("/healthz", a.HandleHealthz)
	r.Get("/readyz", a.HandleReadyz)
	r.Get("/api/v1/system-info", a.HandleSystemInfo)

	settings.New(a.App).RegisterPublic(r)
	setup.New(a.App).RegisterPublic(r)
}

func (a *App) mountAPIRoutes(r chi.Router) {
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(a.WithAudit)

		g := a.Guards()

		auth.New(a.App).Register(r, g)
		token.New(a.App).Register(r, g)
		settings.New(a.App).Register(r, g)
		user.New(a.App).Register(r, g)
		file.New(a.App).Register(r, g)
		credentials.New(a.App).Register(r, g)
		admin.New(a.App).Register(r, g)
		ops.New(a.App, a.Metrics, a.LogHub).Register(r, g)
	})
}
