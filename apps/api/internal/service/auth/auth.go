// Package auth 是口令校验与登录失败退避：本地口令走 bcrypt，LDAP 账号只比对哨兵串；
// 登录失败按账号计数退避，来源 IP 只记进操作审计。

package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"golang.org/x/crypto/bcrypt"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/ldap"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesession "github.com/lau6code/lc-base/apps/api/internal/service/session"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
	servicetoken "github.com/lau6code/lc-base/apps/api/internal/service/token"
	serviceuser "github.com/lau6code/lc-base/apps/api/internal/service/user"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// dummyHash 用于时序均衡：用户不存在时也跑一次 bcrypt，使响应耗时与口令错误不可区分；cost 必须与 faults.LocalPasswordCost 一致。
var dummyHash = []byte("$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy")

// burnTiming 跑一次注定失败的 bcrypt 比较，补齐拒绝路径的时序开销；仅 ErrMismatchedHashAndPassword 是预期结果，其他错误说明 dummy 散列损坏。
func burnTiming(password string) {
	if err := bcrypt.CompareHashAndPassword(dummyHash, []byte(password)); !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		slog.Error("dummy 口令散列不可用，时序均衡失效", "err", err)
	}
}

type AuthResult struct {
	User            *domain.User
	AutoProvisioned bool
}

type AuthService struct {
	db         *store.DB
	ldapFn     func() ldap.Authenticator
	ldapEnabFn func() bool
	allowCrtFn func() bool
	guard      *LoginGuard
	// tokens 可为 nil，但改密时若为 nil 会以 faults.ErrTokensUnavailable 失败：改密必须吊销旧令牌。
	tokens *servicetoken.UserTokenService
	// sessions 可为 nil，但改密时若为 nil 会以 faults.ErrSessionsUnavailable 失败：必须删掉会话密钥包才算吊销。
	sessions *servicesession.SessionService
	logger   *slog.Logger
}

type AuthOptions struct {
	// LDAP 返回当前生效的 LDAP 认证器；用函数以跟随热生效的设置，否则设置页开关是假开关。
	LDAP        func() ldap.Authenticator
	LDAPEnabled func() bool
	AllowCreate func() bool
	// Guard 可选：登录失败退避 / 锁定（access.login_fail_limit、login_lock_seconds）。
	Guard *LoginGuard
	// Tokens 可为 nil，但需要吊销时调用会失败（faults.ErrTokensUnavailable）：改密不吊销旧令牌等于白改。
	Tokens *servicetoken.UserTokenService
	// Sessions 可为 nil，但需要吊销时调用会失败（faults.ErrSessionsUnavailable）。
	Sessions *servicesession.SessionService
	Logger   *slog.Logger
}

func NewAuthService(db *store.DB, o AuthOptions) *AuthService {
	return &AuthService{
		db:         db,
		ldapFn:     o.LDAP,
		ldapEnabFn: o.LDAPEnabled,
		allowCrtFn: o.AllowCreate,
		guard:      o.Guard,
		tokens:     o.Tokens,
		sessions:   o.Sessions,
		logger:     o.Logger,
	}
}

// VerifyCredentials 校验用户名口令，并按 source 分派：source=local 的账号绝不回退到 LDAP。
func (s *AuthService) VerifyCredentials(ctx context.Context, username, password string) (*AuthResult, error) {
	// 锁定期直接拒掉，并单独回 login_locked 提示用户等一会儿（见 webapp 的错误码映射）。
	if err := s.guard.Check(ctx, username); err != nil {
		return nil, err
	}

	res, err := s.verifyCredentials(ctx, username, password)
	if err != nil {
		// 只有口令错误计入失败计数：禁用账号与 LDAP 不可达等服务故障不能算。
		if errors.Is(err, faults.ErrInvalidCredentials) && !errors.Is(err, faults.ErrDisabled) {
			if ferr := s.guard.RecordFailure(ctx, username); ferr != nil && s.logger != nil {
				s.logger.Error("记录登录失败计数失败", "user", username, "err", ferr)
			}
		}
		return nil, err
	}
	if serr := s.guard.RecordSuccess(ctx, username); serr != nil && s.logger != nil {
		s.logger.Error("清除登录失败计数失败", "user", username, "err", serr)
	}
	return res, nil
}

func (s *AuthService) verifyCredentials(ctx context.Context, username, password string) (*AuthResult, error) {
	// 空口令必须在查用户前拦截：大量 LDAP 服务器空口令会匿名 bind 并返回成功，不拦就是认证绕过。
	if password == "" {
		burnTiming(password)
		return nil, faults.ErrInvalidCredentials
	}

	user, err := s.db.UserByUsername(ctx, username)
	if err == store.ErrNotFound {
		return s.provision(ctx, username, password)
	}
	if err != nil {
		return nil, fmt.Errorf("按用户名查用户 %q: %w", username, err)
	}

	if user.Disabled {
		burnTiming(password)
		return nil, faults.ErrDisabled
	}

	switch user.Source {
	case "local":
		if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
			return nil, faults.ErrInvalidCredentials
		}
		return &AuthResult{User: user}, nil

	case "ldap":
		auth := s.ldapAuthenticator()
		if !s.ldapEnabled() || auth == nil {
			// LDAP 未启用但本地行标了 ldap → 保守拒绝，不能降级成本地口令登录。
			burnTiming(password)
			return nil, faults.ErrInvalidCredentials
		}
		profile, err := auth.Profile(ctx, username, password)
		if err != nil {
			return nil, classifyLDAPError(err)
		}
		if err := s.syncLDAPProfile(ctx, user, profile); err != nil {
			return nil, err
		}
		return &AuthResult{User: user}, nil

	default:
		// source 被 DB CHECK 约束与 CreateUser 校验封死，这里兜底拒绝脏数据。
		burnTiming(password)
		return nil, faults.ErrInvalidCredentials
	}
}

func (s *AuthService) ldapAuthenticator() ldap.Authenticator {
	if s.ldapFn == nil {
		return nil
	}
	return s.ldapFn()
}

func (s *AuthService) ldapEnabled() bool {
	if s.ldapEnabFn == nil {
		return false
	}
	return s.ldapEnabFn()
}

func (s *AuthService) allowCreate() bool {
	if s.allowCrtFn == nil {
		return false
	}
	return s.allowCrtFn()
}

// classifyLDAPError 把 LDAP 失败翻译成认证层错误：只有凭据无效才算口令错，目录不可达是服务故障，不能计入锁定（用 errors.Is，不做文本匹配）。
func classifyLDAPError(err error) error {
	if errors.Is(err, ldap.ErrInvalidCredentials) {
		return faults.ErrInvalidCredentials
	}
	return fmt.Errorf("%w: %w", faults.ErrAuthUnavailable, err)
}

// provision 在 LDAP bind 成功且允许自动建号时创建影子账号；必须先 bind 再判断能否建号，目录故障不能与口令错混淆。
func (s *AuthService) provision(ctx context.Context, username, password string) (*AuthResult, error) {
	auth := s.ldapAuthenticator()
	if !s.ldapEnabled() || auth == nil {
		// LDAP 未启用，这条路径不存在目录用户。
		burnTiming(password)
		return nil, faults.ErrInvalidCredentials
	}
	profile, err := auth.Profile(ctx, username, password)
	if err != nil {
		if errors.Is(err, ldap.ErrInvalidCredentials) {
			burnTiming(password)
			return nil, faults.ErrInvalidCredentials
		}
		return nil, classifyLDAPError(err)
	}
	if !s.allowCreate() {
		burnTiming(password)
		return nil, faults.ErrInvalidCredentials
	}
	// 角色缺失必须报错，不能建出没有角色的半成品账号。
	role, err := s.db.RoleByKey(ctx, serviceuser.DefaultUserRoleKey)
	if err != nil {
		return nil, fmt.Errorf("查内置角色 %q: %w", serviceuser.DefaultUserRoleKey, err)
	}
	displayName := profile.DisplayName
	if displayName == "" {
		displayName = username
	}
	// 建号与赋角色在同一事务，避免留下有账号没角色的半成品。
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("开启事务: %w", err)
	}
	id, err := s.db.CreateUserTx(ctx, tx, username, faults.LDAPPasswordSentinel, "ldap", displayName, profile.Email, nil)
	if err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, errors.Join(fmt.Errorf("创建影子账号: %w", err), fmt.Errorf("回滚事务: %w", rbErr))
		}
		if store.IsDuplicate(err) {
			// 并发：另一个请求抢先建好了，查回来用。
			other, gerr := s.db.UserByUsername(ctx, username)
			if gerr != nil {
				return nil, fmt.Errorf("查回影子账号 %q: %w", username, gerr)
			}
			if other.Source == "ldap" && !other.Disabled {
				return &AuthResult{User: other, AutoProvisioned: true}, nil
			}
			// 抢到的是 local 行 → 运维错配，拒绝。
			return nil, faults.ErrInvalidCredentials
		}
		return nil, fmt.Errorf("创建影子账号: %w", err)
	}
	if err := s.db.SetUserRolesTx(ctx, tx, id, []int64{role.ID}, nil); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, errors.Join(fmt.Errorf("给影子账号 %d 赋角色: %w", id, err), fmt.Errorf("回滚事务: %w", rbErr))
		}
		return nil, fmt.Errorf("给影子账号 %d 赋角色: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交事务: %w", err)
	}
	u, err := s.db.UserByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("读回影子账号 %d: %w", id, err)
	}
	u.Roles = []string{serviceuser.DefaultUserRoleKey}
	return &AuthResult{User: u, AutoProvisioned: true}, nil
}

// syncLDAPProfile 把目录的邮箱与显示名同步到本地：目录是 LDAP 账号的权威来源，目录没给的属性不动本地值；同步失败必须报错。
func (s *AuthService) syncLDAPProfile(ctx context.Context, u *domain.User, p ldap.Profile) error {
	var emailPtr *string
	if p.Email != "" && p.Email != u.Email {
		email := p.Email
		emailPtr = &email
	}
	var displayName *string
	if p.DisplayName != "" && p.DisplayName != u.DisplayName {
		name := p.DisplayName
		displayName = &name
	}
	if emailPtr == nil && displayName == nil {
		return nil
	}
	if err := s.db.UpdateUser(ctx, u.ID, store.UserPatch{Email: emailPtr, DisplayName: displayName}, nil); err != nil {
		return fmt.Errorf("同步 LDAP 用户 %d 的资料: %w", u.ID, err)
	}
	if emailPtr != nil {
		u.Email = *emailPtr
	}
	if displayName != nil {
		u.DisplayName = *displayName
	}
	return nil
}

// ChangeLocalPassword 校验旧口令后修改本地账号口令，并吊销该用户的全部会话与令牌；只支持本地账号。
func (s *AuthService) ChangeLocalPassword(ctx context.Context, userID int64, oldPassword, newPassword string) (int64, error) {
	// 必须在改口令前判定：口令改了但令牌没吊销，比什么都不做更糟。
	if s.tokens == nil {
		return 0, fmt.Errorf("%w: 用户 %d 的口令没有被修改", faults.ErrTokensUnavailable, userID)
	}
	if s.sessions == nil {
		return 0, fmt.Errorf("%w: 用户 %d 的口令没有被修改", faults.ErrSessionsUnavailable, userID)
	}
	if err := servicesettings.ValidateNewPassword(newPassword); err != nil {
		return 0, err
	}
	u, err := s.db.UserByID(ctx, userID)
	if err != nil {
		return 0, err
	}
	// 只比对本地散列，绝不走登录路径。
	if u.PasswordHash == faults.LDAPPasswordSentinel {
		return 0, faults.ErrPasswordNotLocal
	}
	if u.Source != "local" {
		return 0, faults.ErrPasswordNotLocal
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(oldPassword)); err != nil {
		return 0, faults.ErrOldPasswordMismatch
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), faults.LocalPasswordCost)
	if err != nil {
		return 0, fmt.Errorf("生成新口令散列: %w", err)
	}
	if err := s.db.UpdatePassword(ctx, u.ID, string(hash), &u.ID); err != nil {
		return 0, fmt.Errorf("更新用户 %d 的口令: %w", u.ID, err)
	}
	// 口令已改，必须立刻清掉会话与令牌，否则旧凭据仍可用。
	if err := s.sessions.RevokeAll(ctx, u.ID); err != nil {
		return 0, fmt.Errorf("%w: 用户 %d 的 Web 会话未吊销: %w", faults.ErrPasswordChangedRevokeFailed, u.ID, err)
	}
	n, err := s.tokens.RevokeAll(ctx, u.ID)
	if err != nil {
		// 口令已改，吊销失败必须如实报出：旧令牌仍可用。
		return 0, fmt.Errorf("%w: 用户 %d 的令牌未吊销: %w", faults.ErrPasswordChangedRevokeFailed, u.ID, err)
	}
	// 口令已换，旧登录失败计数不再有意义：不清理会让锁定中的用户在改密后仍被 login_locked 挡住。
	if s.guard != nil {
		if err := s.guard.Reset(ctx, u.Username); err != nil {
			return 0, fmt.Errorf("清空用户 %d 的登录失败计数失败（口令已修改）: %w", u.ID, err)
		}
	}
	return n, nil
}

// HasRole 每次从库里读角色而不缓存进会话，否则改角色要等会话过期才生效。
func (s *AuthService) HasRole(ctx context.Context, userID int64, roleKey string) (bool, error) {
	keys, err := s.db.UserRoleKeys(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("查用户 %d 的角色: %w", userID, err)
	}
	for _, k := range keys {
		if k == roleKey {
			return true, nil
		}
	}
	return false, nil
}
