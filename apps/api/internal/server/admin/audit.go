package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

type ListAuditsResponse struct {
	Items    []domain.OperationAudit `json:"items"`
	Total    int                     `json:"total"`
	Page     int                     `json:"page"`
	PageSize int                     `json:"page_size"`
}

func (h *Handlers) handleListAudits(w http.ResponseWriter, r *http.Request) {
	page, pageSize, err := webapp.PaginationFromQuery(r)
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	query := r.URL.Query()
	from, err := optionalUnixSeconds(query.Get("from"), "from")
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	to, err := optionalUnixSeconds(query.Get("to"), "to")
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	if from != nil && to != nil && *from > *to {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "from 不能大于 to")
		return
	}
	filter := store.AuditFilter{
		Username:    strings.TrimSpace(query.Get("username")),
		DisplayName: strings.TrimSpace(query.Get("display_name")),
		Path:        strings.TrimSpace(query.Get("path")),
		From:        from,
		To:          to,
		Page:        page,
		PageSize:    pageSize,
	}
	items, total, err := h.Audit.List(r.Context(), filter)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, ListAuditsResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	})
}

// optionalUnixSeconds 解析可选的 unix 秒时间参数；空串 = 不限。
func optionalUnixSeconds(raw, name string) (*int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, errors.New(name + " 必须是 unix 秒整数")
	}
	if v < 0 {
		return nil, errors.New(name + " 不能为负数")
	}
	return &v, nil
}
