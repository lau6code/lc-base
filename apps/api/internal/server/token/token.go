package token

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	servicetoken "github.com/lau6code/lc-base/apps/api/internal/service/token"
)

type ListTokensResponse struct {
	Items []domain.UserToken `json:"items"`
}

func (h *Handlers) handleListTokens(w http.ResponseWriter, r *http.Request) {
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	tokens, err := h.Tokens.List(r.Context(), u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, ListTokensResponse{Items: tokens})
}

type CreateTokenRequest struct {
	Name string `json:"name"`
	// Scope 是权限范围：readonly | readwrite；必填无默认值，不传就是 400。
	Scope string `json:"scope"`
	// NeverExpires 为 true 表示永久有效；「永久」必须显式声明，否则走默认 TTL。
	NeverExpires bool   `json:"never_expires"`
	ExpiresAt    *int64 `json:"expires_at"`
}

type CreateTokenResponse struct {
	// Token 是只此一次可见的原始令牌，库里只有 SHA-256 散列，之后无法还原。
	Token string            `json:"token"`
	Item  *domain.UserToken `json:"item"`
}

func (h *Handlers) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req CreateTokenRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if req.NeverExpires && req.ExpiresAt != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"never_expires 与 expires_at 不能同时给")
		return
	}
	raw, item, err := h.Tokens.Create(r.Context(), u.ID, req.Name, req.Scope, servicetoken.ExpiryPolicy{
		NeverExpires: req.NeverExpires,
		ExpiresAt:    req.ExpiresAt,
	}, &u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, CreateTokenResponse{Token: raw, Item: item})
}

type PatchTokenRequest struct {
	NeverExpires *bool  `json:"never_expires"`
	ExpiresAt    *int64 `json:"expires_at"`
}

func (h *Handlers) handlePatchToken(w http.ResponseWriter, r *http.Request) {
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := TokenID(w, r)
	if !ok {
		return
	}
	var req PatchTokenRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if req.NeverExpires != nil && *req.NeverExpires && req.ExpiresAt != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"never_expires 与 expires_at 不能同时给")
		return
	}
	var policy servicetoken.ExpiryPolicy
	switch {
	case req.NeverExpires != nil && *req.NeverExpires:
		policy = servicetoken.ExpiryPolicy{NeverExpires: true}
	case req.ExpiresAt != nil:
		policy = servicetoken.ExpiryPolicy{ExpiresAt: req.ExpiresAt}
	case req.NeverExpires != nil:
		// never_expires=false 且没给失效时间 = 取消永久 → 走系统默认 TTL。
		policy = servicetoken.ExpiryPolicy{}
	default:
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"必须给出 never_expires 或 expires_at 之一")
		return
	}
	if err := h.Tokens.SetExpiry(r.Context(), id, u.ID, policy, &u.ID); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"updated": true})
}

func (h *Handlers) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := TokenID(w, r)
	if !ok {
		return
	}
	if err := h.Tokens.Revoke(r.Context(), id, u.ID); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func TokenID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "id 必须是正整数")
		return 0, false
	}
	return id, true
}
