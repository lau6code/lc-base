// Package user 是用户与角色的增删改查；角色以键名表示，改角色前要先确认不会让实例失去最后一个管理员。

package user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesession "github.com/lau6code/lc-base/apps/api/internal/service/session"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
	servicetoken "github.com/lau6code/lc-base/apps/api/internal/service/token"
	servicetwofactor "github.com/lau6code/lc-base/apps/api/internal/service/twofactor"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// AdminRoleKey 是系统管理员角色键；「最后一个启用的管理员」= 拥有它且未禁用。
const AdminRoleKey = "admin"

// DefaultUserRoleKey 是 LDAP 自动建号时授予的默认角色：目录只管身份，权限仍由本地角色决定。
const DefaultUserRoleKey = "user"

// UserService 是业务规则的唯一定义处：HTTP handler 与 admin CLI 共用，避免 CLI 绕过守卫。
// LoginFailureGuard 是登录失败计数的清理接口；user 包不能反向依赖 auth（auth 已依赖 user）。
type LoginFailureGuard interface {
	Reset(ctx context.Context, username string) error
}

type UserService struct {
	db       *store.DB
	tokens   *servicetoken.UserTokenService
	sessions *servicesession.SessionService
	guard    LoginFailureGuard
	logger   *slog.Logger
}

type UserServiceOptions struct {
	// Tokens 用于重置口令后吊销全部令牌；可为 nil，但需要吊销时返回 faults.ErrTokensUnavailable。
	Tokens *servicetoken.UserTokenService
	// Sessions 用于禁用账号、重置二次认证、重置口令后吊销全部 Web 会话；可为 nil，但需要吊销时返回 faults.ErrSessionsUnavailable。
	Sessions *servicesession.SessionService
	// Guard 用于重置口令后清除登录失败计数；可为 nil，但接线缺失时不会清理。
	Guard  LoginFailureGuard
	Logger *slog.Logger
}

func NewUserService(db *store.DB, o UserServiceOptions) *UserService {
	return &UserService{db: db, tokens: o.Tokens, sessions: o.Sessions, guard: o.Guard, logger: o.Logger}
}

type CreateUserInput struct {
	Username    string
	DisplayName string
	Email       string
	// Password 是本地账号初始明文口令；Source=ldap 时必须为空（目录管口令）。
	Password string
	// Source 是身份来源：local | ldap，空 = local。
	Source   string
	RoleKeys []string
	ActorID  *int64
}

// UpdateUserInput 用指针字段区分「没传」与「传零值」。
type UpdateUserInput struct {
	DisplayName *string
	Email       *string
	Disabled    *bool
	// RoleKeys nil = 不改角色；非 nil（含空切片）= 覆盖（空切片清空全部）。
	RoleKeys []string
	// TwoFAPolicy 为 nil 则不修改。
	TwoFAPolicy *string
	ActorID     *int64
}

func (s *UserService) Create(ctx context.Context, in CreateUserInput) (*domain.User, error) {
	username := strings.TrimSpace(in.Username)
	if username == "" {
		return nil, fmt.Errorf("%w: 用户名不能为空", faults.ErrInvalidUserInput)
	}
	source := in.Source
	if source == "" {
		source = "local"
	}
	if source != "local" && source != "ldap" {
		return nil, fmt.Errorf("%w: 用户来源只能是 local 或 ldap，收到 %q", faults.ErrInvalidUserInput, source)
	}

	// 口令散列先算好：不合规的口令不该在库里留下半个账号。
	hash, err := HashPasswordFor(source, in.Password)
	if err != nil {
		return nil, err
	}
	// 角色键先解析，未知键要在建用户之前报出。
	roleIDs, roleKeys, err := s.resolveRoleKeys(ctx, in.RoleKeys)
	if err != nil {
		return nil, err
	}

	u, err := s.db.CreateUser(ctx, username, hash, source, in.DisplayName, in.Email, in.ActorID)
	if err != nil {
		return nil, fmt.Errorf("创建用户 %q: %w", username, err)
	}
	if len(roleIDs) > 0 {
		if err := s.db.SetUserRoles(ctx, u.ID, roleIDs, in.ActorID); err != nil {
			// 赋角色失败时撤销已建账号，避免留下无角色的半成品。
			derr := s.db.DeleteUser(ctx, u.ID)
			if derr != nil {
				return nil, errors.Join(
					fmt.Errorf("给用户 %d 赋角色: %w", u.ID, err),
					fmt.Errorf("回滚创建（删除用户 %d）: %w", u.ID, derr),
				)
			}
			return nil, fmt.Errorf("给用户 %d 赋角色: %w", u.ID, err)
		}
	}
	u.Roles = roleKeys
	return u, nil
}

// HashPasswordFor 按来源算落库散列；LDAP 账号只存哨兵串。
func HashPasswordFor(source, password string) (string, error) {
	if source == "ldap" {
		if password != "" {
			return "", fmt.Errorf("%w: LDAP 账号的口令由目录管理，不接受本地口令", faults.ErrInvalidUserInput)
		}
		return faults.LDAPPasswordSentinel, nil
	}
	if err := servicesettings.ValidateNewPassword(password); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), faults.LocalPasswordCost)
	if err != nil {
		return "", fmt.Errorf("生成口令散列: %w", err)
	}
	return string(hash), nil
}

// Update 部分更新用户；字段、角色与禁用后的清理在同一事务内，失败不留半成品。
func (s *UserService) Update(ctx context.Context, id int64, in UpdateUserInput) error {
	patch := store.UserPatch{
		DisplayName: in.DisplayName,
		Email:       in.Email,
		Disabled:    in.Disabled,
		TwoFAPolicy: in.TwoFAPolicy,
	}
	hasFields := patch.DisplayName != nil || patch.Email != nil || patch.Disabled != nil ||
		patch.TwoFAPolicy != nil
	if !hasFields && in.RoleKeys == nil {
		return fmt.Errorf("%w: 用户 %d 的更新里没有任何内容", faults.ErrInvalidUserInput, id)
	}
	// 不能改自己的启用状态（禁用或启用都不行），避免把自己锁在门外。
	if in.Disabled != nil && in.ActorID != nil && *in.ActorID == id {
		return fmt.Errorf("%w: 用户 %d", faults.ErrCannotChangeOwnStatus, id)
	}
	// 二次认证策略先校验，非法值在动数据前报出。
	if in.TwoFAPolicy != nil || in.Email != nil {
		if err := s.checkTwoFA(ctx, id, in.TwoFAPolicy, in.Email); err != nil {
			return err
		}
	}
	// 不能调整自己的角色。
	if in.RoleKeys != nil && in.ActorID != nil && *in.ActorID == id {
		return fmt.Errorf("%w: 用户 %d", faults.ErrCannotChangeOwnRoles, id)
	}
	// 角色键先解析，未知键在动数据前报出。
	var roleIDs []int64
	var roleKeys []string
	if in.RoleKeys != nil {
		var err error
		roleIDs, roleKeys, err = s.resolveRoleKeys(ctx, in.RoleKeys)
		if err != nil {
			return err
		}
	}

	return s.inTx(ctx, func(tx *store.Tx) error {
		if in.Disabled != nil && *in.Disabled {
			if err := s.guardLastAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		if in.RoleKeys != nil {
			if err := s.guardRoleRemoval(ctx, tx, id, roleKeys); err != nil {
				return err
			}
		}
		if hasFields {
			if err := s.db.UpdateUserTx(ctx, tx, id, patch, in.ActorID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
				}
				return err
			}
		}
		if in.Disabled != nil && *in.Disabled {
			if s.sessions == nil {
				return fmt.Errorf("%w: 用户 %d 的 Web 会话没有被吊销", faults.ErrSessionsUnavailable, id)
			}
			if err := s.sessions.RevokeAll(ctx, id); err != nil {
				return err
			}
			if _, err := s.db.DeleteUserTokensOfUserTx(ctx, tx, id); err != nil {
				return err
			}
		}
		if in.RoleKeys != nil {
			if err := s.db.SetUserRolesTx(ctx, tx, id, roleIDs, in.ActorID); err != nil {
				return err
			}
		}
		return nil
	})
}

// checkTwoFA 校验策略与邮箱组合：强制邮件要求有邮箱，清空邮箱也要拦，否则会把用户锁在门外。
func (s *UserService) checkTwoFA(ctx context.Context, id int64, policy *string, email *string) error {
	u, err := s.db.UserByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
		}
		return err
	}
	effectivePolicy := u.TwoFAPolicy
	if policy != nil {
		effectivePolicy = *policy
	}
	switch effectivePolicy {
	case servicetwofactor.TwoFactorPolicyUnset, servicetwofactor.TwoFactorPolicyMFA, servicetwofactor.TwoFactorPolicyEmail, servicetwofactor.TwoFactorPolicyDisabled:
	default:
		return fmt.Errorf("%w：取值非法 %q", faults.ErrInvalidTwoFAPolicy, effectivePolicy)
	}
	effectiveEmail := u.Email
	if email != nil {
		effectiveEmail = *email
	}
	if effectivePolicy == servicetwofactor.TwoFactorPolicyEmail && strings.TrimSpace(effectiveEmail) == "" {
		return fmt.Errorf("%w（用户 %d）", faults.ErrTwoFAPolicyEmailMissing, id)
	}
	return nil
}

// ResetTwoFactor 重置认证器绑定，并在同一事务内吊销会话与令牌。
func (s *UserService) ResetTwoFactor(ctx context.Context, id int64, actorID *int64) error {
	return s.inTx(ctx, func(tx *store.Tx) error {
		u, err := s.db.UserByIDTx(ctx, tx, id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
			}
			return err
		}
		if u.MFASecret == "" {
			return fmt.Errorf("%w: 用户 %d", faults.ErrTwoFANotBound, id)
		}
		if err := s.db.SetUserMFASecretTx(ctx, tx, id, "", actorID); err != nil {
			return err
		}
		if s.sessions == nil {
			return fmt.Errorf("%w: 用户 %d 的 Web 会话没有被吊销", faults.ErrSessionsUnavailable, id)
		}
		if err := s.sessions.RevokeAll(ctx, id); err != nil {
			return err
		}
		if _, err := s.db.DeleteUserTokensOfUserTx(ctx, tx, id); err != nil {
			return err
		}
		return nil
	})
}

// Delete 删除用户；先判不能删自己（400），再判最后一个管理员（409）。
func (s *UserService) Delete(ctx context.Context, id int64, byUserID int64) error {
	return s.inTx(ctx, func(tx *store.Tx) error {
		if id == byUserID {
			return fmt.Errorf("%w: 用户 %d", faults.ErrCannotDeleteSelf, id)
		}
		if err := s.guardLastAdmin(ctx, tx, id); err != nil {
			return err
		}
		if err := s.db.DeleteUserTx(ctx, tx, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
			}
			return err
		}
		return nil
	})
}

// ResetPassword 由管理员重置本地用户口令，吊销其全部会话与令牌并清空登录失败计数。
func (s *UserService) ResetPassword(ctx context.Context, id int64, newPassword string, actorID *int64) error {
	// 吊销依赖缺失时先失败：没吊销就改口令比不改更糟。
	if s.tokens == nil {
		return fmt.Errorf("%w: 用户 %d 的口令没有被重置", faults.ErrTokensUnavailable, id)
	}
	if s.sessions == nil {
		return fmt.Errorf("%w: 用户 %d 的口令没有被重置", faults.ErrSessionsUnavailable, id)
	}

	u, err := s.db.UserByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
		}
		return fmt.Errorf("查用户 %d: %w", id, err)
	}

	// 管理员口令只能本人修改。
	keys, err := s.db.UserRoleKeys(ctx, id)
	if err != nil {
		return fmt.Errorf("查用户 %d 的角色: %w", id, err)
	}
	if containsString(keys, AdminRoleKey) {
		return fmt.Errorf("%w: 用户 %d", faults.ErrCannotResetAdminPassword, id)
	}

	// 来源与散列形态都查，与自助改密同口径。
	if u.Source != "local" || u.PasswordHash == faults.LDAPPasswordSentinel {
		return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotLocal, id)
	}
	if err := servicesettings.ValidateNewPassword(newPassword); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), faults.LocalPasswordCost)
	if err != nil {
		return fmt.Errorf("生成新口令散列: %w", err)
	}
	if err := s.db.UpdatePassword(ctx, id, string(hash), actorID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
		}
		return fmt.Errorf("更新用户 %d 的口令: %w", id, err)
	}
	// 口令已改，必须立刻清掉会话与令牌，否则旧凭据仍可用。
	if err := s.sessions.RevokeAll(ctx, id); err != nil {
		return fmt.Errorf("%w: 用户 %d 的 Web 会话未吊销: %w", faults.ErrPasswordChangedRevokeFailed, id, err)
	}
	if _, err := s.tokens.RevokeAll(ctx, id); err != nil {
		return fmt.Errorf("%w: 用户 %d 的令牌未吊销: %w", faults.ErrPasswordChangedRevokeFailed, id, err)
	}
	// 口令已换，旧登录失败计数不再有意义：不清理会让刚重置完的用户仍被 login_locked 挡住。
	if s.guard != nil {
		if err := s.guard.Reset(ctx, u.Username); err != nil {
			return fmt.Errorf("清空用户 %d 的登录失败计数失败（口令已重置）: %w", id, err)
		}
	}
	return nil
}

// List 分页列用户；批量补齐角色键，无角色返回空切片而非 nil。
func (s *UserService) List(ctx context.Context, page, pageSize int, keyword string) ([]domain.User, int, error) {
	users, total, err := s.db.ListUsers(ctx, page, pageSize, keyword)
	if err != nil {
		return nil, 0, fmt.Errorf("列用户: %w", err)
	}

	ids := make([]int64, 0, len(users))
	for i := range users {
		ids = append(ids, users[i].ID)
	}
	rolesByUser, err := s.db.RoleKeysForUsers(ctx, ids)
	if err != nil {
		return nil, 0, fmt.Errorf("列用户角色: %w", err)
	}
	for i := range users {
		keys := rolesByUser[users[i].ID]
		if keys == nil {
			keys = []string{}
		}
		users[i].Roles = keys
	}
	return users, total, nil
}

func (s *UserService) Get(ctx context.Context, id int64) (*domain.User, error) {
	u, err := s.db.UserByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
		}
		return nil, fmt.Errorf("查用户 %d: %w", id, err)
	}
	keys, err := s.db.UserRoleKeys(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("查用户 %d 的角色: %w", id, err)
	}
	u.Roles = keys
	return u, nil
}

// SetRoles 覆盖式设置用户角色；不能改自己的，也不能摘掉最后一个启用管理员的 admin。
func (s *UserService) SetRoles(ctx context.Context, id int64, roleKeys []string, actorID *int64) error {
	if actorID != nil && *actorID == id {
		return fmt.Errorf("%w: 用户 %d", faults.ErrCannotChangeOwnRoles, id)
	}
	ids, keys, err := s.resolveRoleKeys(ctx, roleKeys)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *store.Tx) error {
		if err := s.guardRoleRemoval(ctx, tx, id, keys); err != nil {
			return err
		}
		exists, err := s.db.UserExistsTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, id)
		}
		if err := s.db.SetUserRolesTx(ctx, tx, id, ids, actorID); err != nil {
			return err
		}
		return nil
	})
}

// resolveRoleKeys 解析角色键为 id 与去重排序后的键集合，未知键直接报错。
func (s *UserService) resolveRoleKeys(ctx context.Context, keys []string) ([]int64, []string, error) {
	ids := make([]int64, 0, len(keys))
	uniq := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			return nil, nil, fmt.Errorf("%w: 角色键不能为空", faults.ErrUnknownRole)
		}
		if seen[k] {
			continue
		}
		r, err := s.db.RoleByKey(ctx, k)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, nil, fmt.Errorf("%w: %q", faults.ErrUnknownRole, k)
			}
			return nil, nil, fmt.Errorf("按 key 查角色 %q: %w", k, err)
		}
		seen[k] = true
		ids = append(ids, r.ID)
		uniq = append(uniq, r.Key)
	}
	sort.Strings(uniq)
	return ids, uniq, nil
}

// guardLastAdmin 在同一事务内判定目标是否为最后一个启用的管理员，防止并发绕过。
func (s *UserService) guardLastAdmin(ctx context.Context, tx *store.Tx, id int64) error {
	n, err := s.db.CountEnabledAdminsTx(ctx, tx)
	if err != nil {
		return err
	}
	if n > 1 {
		return nil
	}
	isAdmin, err := s.db.IsEnabledAdminTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if isAdmin {
		return fmt.Errorf("%w: 用户 %d", faults.ErrLastAdmin, id)
	}
	return nil
}

// guardRoleRemoval 在同一事务内判定改角色是否会让最后一个启用管理员失去 admin。
func (s *UserService) guardRoleRemoval(ctx context.Context, tx *store.Tx, id int64, newRoleKeys []string) error {
	isAdmin, err := s.db.IsEnabledAdminTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if !isAdmin {
		return nil
	}
	if containsString(newRoleKeys, AdminRoleKey) {
		return nil
	}
	n, err := s.db.CountEnabledAdminsTx(ctx, tx)
	if err != nil {
		return err
	}
	if n <= 1 {
		return fmt.Errorf("%w: 用户 %d", faults.ErrLastAdmin, id)
	}
	return nil
}

// inTx 在事务里执行 fn：出错回滚，回滚失败一并报出（连接状态异常）。
func (s *UserService) inTx(ctx context.Context, fn func(tx *store.Tx) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return errors.Join(err, fmt.Errorf("回滚事务: %w", rbErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
