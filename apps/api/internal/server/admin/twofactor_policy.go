package admin

import (
	"net/http"

	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
)

type TwoFactorImpactResponse struct {
	UsersWithoutEmail int `json:"users_without_email"`
}

// handleTwoFactorImpact 报告切到邮件模式会挡住多少用户：没有邮箱的用户在邮件模式下登不进来。
func (h *Handlers) handleTwoFactorImpact(w http.ResponseWriter, r *http.Request) {
	n, err := h.TwoFactor.CountUsersWithoutEmail(r.Context())
	if err != nil {
		h.Logger.Error("统计没有邮箱的用户失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	webapp.WriteJSON(w, http.StatusOK, TwoFactorImpactResponse{UsersWithoutEmail: n})
}
