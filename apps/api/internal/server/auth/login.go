package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/service/passwordreset"
)

type LoginRequest struct {
	// Username 加密模式下也必须明文放在请求体里（HKDF info 绑定了它）。
	Username string                   `json:"username"`
	Password *string                  `json:"password"`
	Envelope *crypto.PasswordEnvelope `json:"envelope"`
}

type LoginResponse struct {
	User           *domain.User `json:"user,omitempty"`
	Status         string       `json:"status,omitempty"`
	ChallengeToken string       `json:"challenge_token,omitempty"`
	// Channel 是二次认证通道：mfa | email，前端据此区分输入界面。
	Channel    string `json:"channel,omitempty"`
	SetupToken string `json:"setup_token,omitempty"`
}

// 签发会话 JWT；登录成功与二次认证通过共用这条路径，签发方式必须一致。
func (h *Handlers) CompleteLogin(w http.ResponseWriter, r *http.Request, u *domain.User) {
	secure, err := h.CookieSecure(r)
	if err != nil {
		h.Logger.Error("算会话 Cookie 属性失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	webapp.SetAuditActor(r.Context(), u)
	user, err := h.UserWithRoles(r.Context(), u)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	raw, ttl, err := h.Sessions.Issue(r.Context(), u.ID, u.PasswordHash)
	if err != nil {
		h.Logger.Error("签发会话失败", "user_id", u.ID, "err", err)
		h.WriteErrorFor(w, r, err)
		return
	}
	h.SetSessionCookie(w, h.CookieName, raw, ttl, secure)
	webapp.WriteJSON(w, http.StatusOK, LoginResponse{User: user})
}

func (h *Handlers) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少用户名")
		return
	}
	webapp.SetAuditUsername(r.Context(), username)
	pair, err := h.ResolvePassword(r.Context(), webapp.PasswordInput{
		Username:  username,
		Plaintext: req.Password,
		Envelope:  req.Envelope,
	})
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	// 客户端 IP 须在 context 里：登录日志与操作审计要记来源地址。
	res, err := h.Auth.VerifyCredentials(r.Context(), username, pair.Password)
	if err != nil {
		// 禁用 / 锁定的具体原因只进日志；对外必须一致，否则成了账号枚举接口。
		h.LogAuthFailure(r, username, err)
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.SetAuditActor(r.Context(), res.User)
	channel, required, err := h.TwoFactor.Required(r.Context(), res.User)
	if err != nil {
		if errors.Is(err, faults.ErrEmailMissing) {
			// 没有邮箱不能回退成跳过二次认证，否则等于关掉第二道门。
			webapp.WriteError(w, http.StatusForbidden, webapp.ErrCodeTwoFAEmailMissing,
				"该账号未配置邮箱，无法使用邮件二次认证")
			return
		}
		h.Logger.Error("二次认证判定失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	if required {
		h.IssueChallenge(w, r, res.User, channel)
		return
	}
	h.CompleteLogin(w, r, res.User)
}

func (h *Handlers) LogAuthFailure(r *http.Request, username string, err error) {
	attrs := []any{
		"username", username,
		"client_ip", webapp.ClientIPFromContext(r.Context()),
		"request_id", webapp.RequestIDFrom(r.Context()),
		"err", err,
	}
	switch {
	case errors.Is(err, faults.ErrDisabled):
		h.Logger.Info("登录被拒：账号已禁用", attrs...)
	case errors.Is(err, faults.ErrLoginLocked):
		h.Logger.Info("登录被拒：处于锁定期", attrs...)
	case errors.Is(err, faults.ErrAuthUnavailable):
		h.Logger.Error("登录失败：认证后端不可用", attrs...)
	default:
		h.Logger.Info("登录失败：凭据无效", attrs...)
	}
}

// 删除该会话密钥并清 Cookie；token 已无效时幂等回 204，缓存写失败回 503 且不清 Cookie。
func (h *Handlers) handleLogout(w http.ResponseWriter, r *http.Request) {
	// Cookie 属性先算：算不出来就别动会话，否则吊销了会话清不掉 Cookie。
	secure, err := h.CookieSecure(r)
	if err != nil {
		h.Logger.Error("算会话 Cookie 属性失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	cookie, err := r.Cookie(h.CookieName)
	if err == nil && cookie.Value != "" {
		if err := h.Sessions.Revoke(r.Context(), cookie.Value); err != nil {
			h.Logger.Error("吊销会话失败", "err", err)
			h.WriteErrorFor(w, r, err)
			return
		}
	}
	h.ClearSessionCookie(w, secure)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) handleMe(w http.ResponseWriter, r *http.Request) {
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	user, err := h.UserWithRoles(r.Context(), u)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, webapp.MeResponse{User: user})
}

type ChangePasswordRequest struct {
	Password    *string                  `json:"password"`
	OldPassword *string                  `json:"old_password"`
	Envelope    *crypto.PasswordEnvelope `json:"envelope"`
}

type ChangePasswordResponse struct {
	RevokedTokens int64 `json:"revoked_tokens"`
}

func (h *Handlers) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req ChangePasswordRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	pair, err := h.ResolvePassword(r.Context(), webapp.PasswordInput{
		Username:     u.Username,
		Plaintext:    req.Password,
		OldPlaintext: req.OldPassword,
		Envelope:     req.Envelope,
	})
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if pair.OldPassword == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodePasswordMissing, "缺少旧口令")
		return
	}
	// 吊销令牌必须在 service 层做（CLI 也走同一套方法），放 HTTP 层会漏掉。
	n, err := h.Auth.ChangeLocalPassword(r.Context(), u.ID, pair.OldPassword, pair.Password)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, ChangePasswordResponse{RevokedTokens: n})
}

type PubKeyResponse struct {
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Pub string `json:"x25519_pub"`
	// Mode 是 password_transport.mode；客户端据此决定能否发信封，只收明文时不许静默降级。
	Mode string `json:"mode"`
	// PasswordResetAvailable 决定登录页显不显示「忘记口令？」：mail.* 配不完整时为 false。
	PasswordResetAvailable bool `json:"password_reset_available"`
}

func (h *Handlers) handlePasswordPubKey(w http.ResponseWriter, r *http.Request) {
	if h.Keys == nil {
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodePasswordKeystoreMissing,
			"口令加密密钥库未初始化")
		return
	}
	mode, err := h.PasswordMode()
	if err != nil {
		// 模式算不出来就不能发空模式：客户端会无从判断而撞 400。
		h.Logger.Error("读取口令传输模式失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	webapp.WriteJSON(w, http.StatusOK, PubKeyResponse{
		Kid:                    h.Keys.KID(),
		Alg:                    crypto.PasswordAlg,
		Pub:                    h.Keys.PublicBase64(),
		Mode:                   mode,
		PasswordResetAvailable: passwordreset.SMTPReady(h.Settings.Snapshot()),
	})
}
