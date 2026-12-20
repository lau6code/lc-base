package admin

import (
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
)

type MailTestRequest struct {
	// To 留空时发给发件人自己。
	To string `json:"to"`
}

func (h *Handlers) handleMailTest(w http.ResponseWriter, r *http.Request) {
	var req MailTestRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	to := strings.TrimSpace(req.To)
	if to == "" {
		cfg := h.Settings.Snapshot()
		if cfg == nil {
			webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "设置不可用")
			return
		}
		to = cfg.Mail.FromAddress
	}
	if to == "" {
		webapp.WriteError(
			w,
			http.StatusBadRequest,
			webapp.ErrCodeMailTestRecipientRequired,
			"缺少收件地址，且没有配置发件人地址",
		)
		return
	}
	if err := h.TwoFactor.SendTestEmail(r.Context(), to); err != nil {
		h.Logger.Error("发送测试邮件失败", "err", err)
		webapp.WriteErrorDetails(w, http.StatusBadGateway, webapp.ErrCodeTwoFAMailFailed, "测试邮件发送失败", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
