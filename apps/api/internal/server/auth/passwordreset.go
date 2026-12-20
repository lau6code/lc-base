package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

type PasswordResetRequest struct {
	Username string `json:"username"`
}

type PasswordResetConfirmRequest struct {
	Username string                   `json:"username"`
	Code     string                   `json:"code"`
	Password *string                  `json:"password"`
	Envelope *crypto.PasswordEnvelope `json:"envelope"`
}

type PasswordResetConfirmResponse struct {
	RevokedTokens int64 `json:"revoked_tokens"`
}

// 对外恒回 200：账号不存在 / 已禁用 / 是 LDAP / 没邮箱 / 冷却期内都不该让调用方看出来，
// 否则这个端点就成了账号枚举接口；只有 SMTP 发信失败才回 502，与账号信息无关。
func (h *Handlers) handlePasswordResetRequest(w http.ResponseWriter, r *http.Request) {
	var req PasswordResetRequest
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
	if err := h.PasswordReset.Request(r.Context(), username); err != nil {
		// 发信失败要留痕：运维得能从日志里看出 SMTP 出了什么问题。
		if errors.Is(err, faults.ErrPasswordResetMailFailed) {
			h.Logger.Error("发送重置邮件失败", "username", username,
				"client_ip", webapp.ClientIPFromContext(r.Context()),
				"request_id", webapp.RequestIDFrom(r.Context()), "err", err)
		}
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// 校验重置码并设置新口令；成功后不签发会话，用户回登录页用新口令登录。
func (h *Handlers) handlePasswordResetConfirm(w http.ResponseWriter, r *http.Request) {
	var req PasswordResetConfirmRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少用户名")
		return
	}
	if strings.TrimSpace(req.Code) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少验证码")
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
	revoked, err := h.PasswordReset.Confirm(r.Context(), username, req.Code, pair.Password)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, PasswordResetConfirmResponse{RevokedTokens: revoked})
}
