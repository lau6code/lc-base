package user

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	serviceuser "github.com/lau6code/lc-base/apps/api/internal/service/user"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// UserListItem 是用户列表里的一项：用户本身再加登录锁定状态（在缓存里现算，不在库里）。
type UserListItem struct {
	domain.User
	// LoginLockedUntil 是登录锁定截止时间（unix 秒）；0 = 未锁定。
	LoginLockedUntil int64 `json:"login_locked_until"`
}

type ListUsersResponse struct {
	Items    []UserListItem `json:"items"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}

func (h *Handlers) handleListUsers(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	if h.Guard == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "登录退避服务未接线")
		return
	}
	page, pageSize, err := webapp.PaginationFromQuery(r)
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
	users, total, err := h.Users.List(r.Context(), page, pageSize, keyword)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	items := make([]UserListItem, 0, len(users))
	for _, u := range users {
		status, err := h.Guard.Inspect(r.Context(), u.Username)
		if err != nil {
			h.WriteErrorFor(w, r, err)
			return
		}
		items = append(items, UserListItem{User: u, LoginLockedUntil: status.LockedUntil})
	}
	webapp.WriteJSON(w, http.StatusOK, ListUsersResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	})
}

type CreateUserRequest struct {
	Username    string                   `json:"username"`
	DisplayName string                   `json:"display_name"`
	Email       string                   `json:"email"`
	Password    *string                  `json:"password"`
	Envelope    *crypto.PasswordEnvelope `json:"envelope"`
	Roles       []string                 `json:"roles"`
	Source      string                   `json:"source"`
}

func (h *Handlers) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req CreateUserRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少用户名")
		return
	}
	pair, err := h.ResolvePassword(r.Context(), webapp.PasswordInput{
		Username:  username,
		Plaintext: req.Password,
		Envelope:  req.Envelope,
	})
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	u, err := h.Users.Create(r.Context(), serviceuser.CreateUserInput{
		Username:    username,
		DisplayName: req.DisplayName,
		Email:       req.Email,
		Password:    pair.Password,
		Source:      req.Source,
		RoleKeys:    req.Roles,
		ActorID:     &actor.ID,
	})
	if err != nil {
		if store.IsDuplicate(err) {
			webapp.WriteError(w, http.StatusConflict, webapp.ErrCodeUsernameTaken, "用户名已存在")
			return
		}
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, u)
}

func (h *Handlers) handleGetUser(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	u, err := h.Users.Get(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, u)
}

// UpdateUserRequest 用指针区分「没传」与「传了零值」：Email 传空串=清空，不传=不动。
type UpdateUserRequest struct {
	DisplayName *string `json:"display_name"`
	Email       *string `json:"email"`
	Disabled    *bool   `json:"disabled"`
	// 指针：nil=不动，非 nil（含空数组）=覆盖角色。
	Roles *[]string `json:"roles"`
	// 指针：nil=不动，非 nil=覆盖（空串=跟随全局模式）。
	TwoFAPolicy *string `json:"twofa_policy"`
}

func (h *Handlers) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	var req UpdateUserRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	in := serviceuser.UpdateUserInput{
		DisplayName: req.DisplayName,
		Email:       req.Email,
		Disabled:    req.Disabled,
		TwoFAPolicy: req.TwoFAPolicy,
		ActorID:     &actor.ID,
	}
	if req.Roles != nil {
		in.RoleKeys = *req.Roles
	}
	if err := h.Users.Update(r.Context(), id, in); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	u, err := h.Users.Get(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, u)
}

func (h *Handlers) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	if err := h.Users.Delete(r.Context(), id, actor.ID); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type ResetPasswordRequest struct {
	Password *string                  `json:"password"`
	Envelope *crypto.PasswordEnvelope `json:"envelope"`
}

// 管理员重置用户口令（不验旧口令）。
func (h *Handlers) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	var req ResetPasswordRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	// 信封的口令用**目标用户的用户名**派生：先把他查出来。
	target, err := h.Users.Get(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	pair, err := h.ResolvePassword(r.Context(), webapp.PasswordInput{
		Username:  target.Username,
		Plaintext: req.Password,
		Envelope:  req.Envelope,
	})
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if err := h.Users.ResetPassword(r.Context(), id, pair.Password, &actor.ID); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"reset": true})
}

// handleAdminResetMFA 重置用户的认证器绑定；服务层同事务吊销该用户会话与令牌。
func (h *Handlers) handleAdminResetMFA(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	if err := h.Users.ResetTwoFactor(r.Context(), id, &actor.ID); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAdminResetLoginFailures 清除该账号的登录失败计数，被锁用户立刻恢复可登录。
func (h *Handlers) handleAdminResetLoginFailures(w http.ResponseWriter, r *http.Request) {
	if h.Users == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "用户管理服务未接线")
		return
	}
	if h.Guard == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "登录退避服务未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	if id == actor.ID {
		h.WriteErrorFor(w, r, fmt.Errorf("%w: 用户 %d", faults.ErrCannotResetOwnLoginFailures, id))
		return
	}
	target, err := h.Users.Get(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if err := h.Guard.Reset(r.Context(), target.Username); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type RevokeTokensResponse struct {
	Revoked int64 `json:"revoked"`
}

// handleRevokeUserTokens 吊销某用户的全部令牌；管理员可吊销任何人，普通用户只能吊销自己。
func (h *Handlers) handleRevokeUserTokens(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	if id != actor.ID {
		isAdmin, err := h.Auth.HasRole(r.Context(), actor.ID, "admin")
		if err != nil {
			h.WriteErrorFor(w, r, err)
			return
		}
		if !isAdmin {
			webapp.WriteError(w, http.StatusForbidden, webapp.ErrCodeForbidden, "只能吊销自己的令牌")
			return
		}
	}
	n, err := h.Tokens.RevokeAll(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, RevokeTokensResponse{Revoked: n})
}

type ListRolesResponse struct {
	Items []domain.Role `json:"items"`
}

func (h *Handlers) handleListRoles(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "数据库句柄未接线")
		return
	}
	roles, err := h.DB.ListRoles(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, ListRolesResponse{Items: roles})
}

func (h *Handlers) handleGetRole(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "数据库句柄未接线")
		return
	}
	key := chi.URLParam(r, "key")
	if key == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少角色键")
		return
	}
	role, err := h.DB.RoleByKey(r.Context(), key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			webapp.WriteError(w, http.StatusNotFound, webapp.ErrCodeNotFound, "角色不存在")
			return
		}
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, role)
}
