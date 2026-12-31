package webapp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

type ctxKeyUser struct{}

// 只有 Bearer 令牌鉴权时有值；会话 Cookie 是浏览器登录态，不分只读/读写，没有这个键。
type ctxKeyTokenScope struct{}

type ctxKeyRequestID struct{}

// 注入请求 ID，让前端报错与后端日志能对上。
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := NewRequestID()
		w.Header().Set("X-Request-ID", id)
		ctx := context.WithValue(r.Context(), ctxKeyRequestID{}, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func NewRequestID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand 失败不可恢复：记日志并返回可辨识占位值，好过 panic 让所有请求 500。
		slog.Error("生成请求 ID 失败，用占位值", "err", err)
		return "unavailable"
	}
	return hex.EncodeToString(b)
}

type ctxKeyParent struct{}

// 返回去掉请求总时长上限的那层 context；超时是给一次请求多久算完成用的，长连接（SSE）不该被它掐断，
// 但客户端断开时又要立刻结束（DeadlineExceeded vs Canceled，只有这一层能区分）。
func ParentContext(ctx context.Context) context.Context {
	if parent, ok := ctx.Value(ctxKeyParent{}).(context.Context); ok {
		return parent
	}
	return ctx
}

// 给每个请求套 server.request_timeout_seconds 的总时长 deadline（T0 热生效），只取消下游操作、不掐断响应；
// 被取消的操作以 context.DeadlineExceeded 冒出，由 WriteErrorFor 统一映射成 504。
func (a *App) WithRequestTimeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		timeout := time.Duration(a.Settings.Snapshot().Server.RequestTimeoutSeconds) * time.Second
		if timeout <= 0 {
			next.ServeHTTP(w, r)
			return
		}
		parent := r.Context()
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		ctx = context.WithValue(ctx, ctxKeyParent{}, parent)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(ctxKeyRequestID{}).(string)
	return id
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

// Unwrap 让 http.NewResponseController 能穿过这层包装拿到真正的 Flush / Hijack：
// 包一层就把底层能力全丢掉，回滚配置这类"先回响应再退出"的端点会写不出去。
func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (a *App) AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			// handler 一个字节都没写时按 200 记，日志能看出是空响应。
			status = http.StatusOK
		}
		a.Logger.Info("请求已处理",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", RequestIDFrom(r.Context()),
		)
	})
}

func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// 把来源 IP 放进 context，供操作审计与登录日志记录客户端地址。
func (a *App) WithClientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := a.clientIP(r)
		ctx := WithClientIP(r.Context(), ip)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type sessionRenewal struct {
	token string
	ttl   time.Duration
}

// 解析身份放进 context；无效凭据按未登录处理，由 requireLogin 决定拦不拦；会话 JWT 剩余有效期低于阈值时轮换密钥、签发新 token 并写回 Cookie。
// 缓存或数据库故障不回退成未登录，而是返回 503/500，避免伪装成登录过期。
func (a *App) WithSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		u, scope, renewal, err := a.resolveIdentity(ctx, r)
		if err != nil {
			a.Logger.Error("解析身份失败", "err", err, "path", r.URL.Path, "request_id", RequestIDFrom(ctx))
			WriteError(w, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "会话服务暂时不可用")
			return
		}
		if renewal != nil {
			secure, err := a.CookieSecure(r)
			if err != nil {
				a.Logger.Error("算会话 Cookie 属性失败", "err", err)
				WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
				return
			}
			a.SetSessionCookie(w, a.CookieName, renewal.token, renewal.ttl, secure)
		}
		if u != nil {
			ctx = context.WithValue(ctx, ctxKeyUser{}, u)
			if scope != "" {
				ctx = context.WithValue(ctx, ctxKeyTokenScope{}, scope)
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// isLogoutRequest 判定登出请求：这类请求必须完全跳过续签。
// 续签会轮换该 sid 的密钥，登出再拿旧 token 验签就失败，密钥条目删不掉，接口却回 204。
func isLogoutRequest(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/logout"
}

// 解析当前用户、令牌范围与续签结果；返回 nil 用户表示没有身份而非错误，scope 仅 Bearer 非空。
func (a *App) resolveIdentity(ctx context.Context, r *http.Request) (*domain.User, string, *sessionRenewal, error) {
	if raw := bearerToken(r.Header.Get("Authorization")); raw != "" {
		u, tok, err := a.Tokens.Verify(ctx, raw)
		if err == nil {
			return u, tok.Scope, nil, nil
		}
		if errors.Is(err, faults.ErrInvalidToken) {
			// 令牌无效按未登录处理，由 requireLogin/requireRole 判 401/403；原因只进日志不进响应体。
			a.Logger.Debug("Bearer 令牌无效，按未登录处理", "err", err)
			return nil, "", nil, nil
		}
		// 查库失败等服务故障必须交给上层回 503，不能伪装成未登录。
		return nil, "", nil, err
	}
	cookie, err := r.Cookie(a.CookieName)
	if err != nil || cookie.Value == "" {
		return nil, "", nil, nil
	}
	authenticate := a.Sessions.Authenticate
	if isLogoutRequest(r) {
		authenticate = a.Sessions.AuthenticateWithoutRenew
	}
	auth, err := authenticate(ctx, cookie.Value)
	if err != nil {
		if errors.Is(err, faults.ErrInvalidSession) {
			a.Logger.Debug("会话无效，按未登录处理", "err", err)
			return nil, "", nil, nil
		}
		return nil, "", nil, err
	}
	var renewal *sessionRenewal
	if auth.RenewedToken != "" {
		renewal = &sessionRenewal{token: auth.RenewedToken, ttl: auth.RenewedTTL}
	}
	return auth.User, "", renewal, nil
}

// tokenScopeFrom 取令牌范围；第二个返回值为 false 表示不是令牌鉴权（会话或未登录）。
func tokenScopeFrom(ctx context.Context) (string, bool) {
	scope, ok := ctx.Value(ctxKeyTokenScope{}).(string)
	return scope, ok
}

// allowReadOnlyToken 放行只读令牌调用的白名单读端点；它不做鉴权，身份由 requireLogin/requireRole 判。
func (a *App) allowReadOnlyToken(next http.Handler) http.Handler {
	return a.checkTokenScope(next, true)
}

// requireReadWriteToken 只放行读写令牌；漏挂守卫默认拒绝（安全方向），不会放行只读令牌。
func (a *App) requireReadWriteToken(next http.Handler) http.Handler {
	return a.checkTokenScope(next, false)
}

// checkTokenScope：allowReadOnly 为 true 时只读与读写都放行，否则只放读写；会话鉴权一律放行。
// 库中出现未知 scope 时拒绝并记日志——认不出权限范围的凭据不能当读写用。
func (a *App) checkTokenScope(next http.Handler, allowReadOnly bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope, ok := tokenScopeFrom(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		switch scope {
		case domain.TokenScopeReadWrite:
			next.ServeHTTP(w, r)
		case domain.TokenScopeReadOnly:
			if allowReadOnly {
				next.ServeHTTP(w, r)
				return
			}
			WriteError(w, http.StatusForbidden, ErrCodeTokenReadOnly, "该令牌为只读令牌，不能执行此操作")
		default:
			a.Logger.Error("令牌权限范围无法识别，按拒绝处理", "scope", scope, "path", r.URL.Path)
			WriteError(w, http.StatusForbidden, ErrCodeTokenReadOnly, "该令牌的权限范围无法识别")
		}
	})
}

func bearerToken(header string) string {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

func (a *App) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if CurrentUser(r.Context()) == nil {
			WriteError(w, http.StatusUnauthorized, ErrCodeUnauthenticated, "请先登录")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) requireRole(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u := CurrentUser(r.Context())
			if u == nil {
				WriteError(w, http.StatusUnauthorized, ErrCodeUnauthenticated, "请先登录")
				return
			}
			has, err := a.Auth.HasRole(r.Context(), u.ID, key)
			if err != nil {
				a.Logger.Error("查角色失败", "user_id", u.ID, "role", key, "err", err)
				WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
				return
			}
			if !has {
				WriteError(w, http.StatusForbidden, ErrCodeForbidden, "权限不足")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (a *App) requireSetupDone(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		initialized, err := a.Initialized(r.Context())
		if err != nil {
			a.Logger.Error("读初始化状态失败", "err", err)
			WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
			return
		}
		if !initialized {
			WriteError(w, http.StatusConflict, ErrCodeSetupRequired, "实例尚未初始化")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) Initialized(ctx context.Context) (bool, error) {
	st, err := a.Setup.Status(ctx)
	if err != nil {
		return false, err
	}
	return st.Initialized, nil
}

// clientIP 取直连对端地址作为来源 IP；X-Forwarded-For 一律不信——无条件读这个头，
// 攻击者就能伪造来源地址，审计里记下的客户端地址也就不作数。
func (a *App) clientIP(r *http.Request) string {
	peer := peerIP(r.RemoteAddr)
	if peer == nil {
		// RemoteAddr 解析不出 IP 时交出空串：来源 IP 只进操作审计与登录日志，解析不出不影响鉴权结论。
		a.Logger.Warn("请求的远端地址解析不出 IP", "remote_addr", r.RemoteAddr)
		return ""
	}
	return peer.String()
}

func peerIP(remoteAddr string) net.IP {
	if remoteAddr == "" {
		return nil
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		// 没有端口号（Unix socket 之类）：整串当主机名试。
		host = remoteAddr
	}
	return net.ParseIP(strings.Trim(host, "[]"))
}

func (a *App) RequestUser(w http.ResponseWriter, r *http.Request) (*domain.User, bool) {
	u := CurrentUser(r.Context())
	if u == nil {
		WriteError(w, http.StatusUnauthorized, ErrCodeUnauthenticated, "请先登录")
		return nil, false
	}
	return u, true
}

// errCacheUnavailable 在口令信封路径上是 fail-closed 触发条件：查不到 nonce 当未用过等于没有重放防护。
var errCacheUnavailable = errors.New("缓存后端不可用")
