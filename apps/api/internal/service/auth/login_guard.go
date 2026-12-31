package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

// loginBackoffBase 是指数退避的起始时长；lockFor 是上限，不是固定时长。
const loginBackoffBase = 60 * time.Second

type loginFailState struct {
	Failures    int   `json:"failures"`
	LockedUntil int64 `json:"locked_until"`
}

type LoginFailStatus struct {
	Failures    int
	LockedUntil int64
}

type LoginGuard struct {
	cache     func() cache.Cache
	failLimit func() int
	lockFor   func() time.Duration
	logger    *slog.Logger
	// warnOnce 保证接线错误只报一次，避免每次登录刷屏淹没真正的错误。
	warnOnce sync.Once
}

// NewLoginGuard 构造登录退避守卫；failLimit / lockFor 传 nil 时退避不生效并报错，不能悄悄放行。
func NewLoginGuard(
	c func() cache.Cache,
	failLimit func() int,
	lockFor func() time.Duration,
	logger *slog.Logger,
) *LoginGuard {
	return &LoginGuard{cache: c, failLimit: failLimit, lockFor: lockFor, logger: logger}
}

// failLimitValue nil 表示退避没接线而不是阈值为 0，必须报出来。
func (g *LoginGuard) failLimitValue() int {
	if g.failLimit == nil {
		g.warnMisconfig("登录退避未接线：缺少失败阈值函数")
		return 0
	}
	return g.failLimit()
}

// lockCap nil 表示退避没接线而不是上限为 0，必须报出来。
func (g *LoginGuard) lockCap() time.Duration {
	if g.lockFor == nil {
		g.warnMisconfig("登录退避未接线：缺少锁定时长函数")
		return 0
	}
	return g.lockFor()
}

func (g *LoginGuard) warnMisconfig(msg string) {
	g.warnOnce.Do(func() {
		if g.logger != nil {
			g.logger.Error(msg)
		}
	})
}

// Check 检查账号是否处在锁定期。
// 缓存不可用时不拦截但记 error 日志：拒掉所有登录是更大事故，但退避没生效必须留痕。
func (g *LoginGuard) Check(ctx context.Context, username string) error {
	if g == nil || g.cache == nil {
		return nil
	}
	limit := g.failLimitValue()
	if limit <= 0 {
		return nil
	}
	state, err := g.read(ctx, g.accountKey(username))
	if err != nil {
		if g.logger != nil {
			g.logger.Error("读登录失败计数失败", "err", err)
		}
		return nil
	}
	if state.LockedUntil > time.Now().Unix() {
		return faults.ErrLoginLocked
	}
	return nil
}

// RecordFailure 记一次登录失败。
//
// 计数用缓存的原子读改写：并发失败不能互相覆盖，否则锁定阈值会被绕过。
func (g *LoginGuard) RecordFailure(ctx context.Context, username string) error {
	if g == nil || g.cache == nil {
		return nil
	}
	limit := g.failLimitValue()
	if limit <= 0 {
		return nil
	}
	key := g.accountKey(username)
	err := g.cached().Update(ctx, key, func(old []byte, ok bool) ([]byte, time.Duration, error) {
		state := loginFailState{}
		if ok {
			state = g.parseState(old, key)
		}
		state.Failures++
		if state.Failures >= limit {
			state.LockedUntil = time.Now().Add(g.backoff(state.Failures, limit)).Unix()
		}
		raw, err := json.Marshal(state)
		if err != nil {
			return nil, 0, fmt.Errorf("序列化登录失败计数失败: %w", err)
		}
		return raw, g.stateTTL(), nil
	})
	if err != nil {
		return fmt.Errorf("写登录失败计数失败: %w", err)
	}
	return nil
}

func (g *LoginGuard) RecordSuccess(ctx context.Context, username string) error {
	if g == nil || g.cache == nil {
		return nil
	}
	if err := g.cached().Delete(ctx, g.accountKey(username)); err != nil {
		return fmt.Errorf("清登录失败计数失败: %w", err)
	}
	return nil
}

func (g *LoginGuard) backoff(failures, limit int) time.Duration {
	cap := g.lockCap()
	if cap <= 0 {
		return loginBackoffBase
	}
	d := loginBackoffBase
	for i := limit; i < failures; i++ {
		d *= 2
		if d >= cap {
			return cap
		}
	}
	if d > cap {
		return cap
	}
	return d
}

// Reset 清除某账号的失败计数；缓存失败必须返回错误，否则用户还是登不进来。
func (g *LoginGuard) Reset(ctx context.Context, username string) error {
	if g == nil || g.cache == nil {
		return nil
	}
	if err := g.cached().Delete(ctx, g.accountKey(username)); err != nil {
		return fmt.Errorf("删除登录失败计数失败: %w", err)
	}
	return nil
}

// Inspect 读某账号当前的失败次数与锁定截止时间；缓存读失败返回错误，不能当成"未锁定"。
func (g *LoginGuard) Inspect(ctx context.Context, username string) (LoginFailStatus, error) {
	if g == nil || g.cache == nil {
		return LoginFailStatus{}, nil
	}
	state, err := g.read(ctx, g.accountKey(username))
	if err != nil {
		return LoginFailStatus{}, err
	}
	status := LoginFailStatus{Failures: state.Failures, LockedUntil: state.LockedUntil}
	if status.LockedUntil <= time.Now().Unix() {
		status.LockedUntil = 0
	}
	return status, nil
}

// accountKey 用 sha256 摘要而不是明文账号名，避免 Redis 键泄露个人信息；命名空间前缀由缓存后端负责。
// 账号先按大小写不敏感规范化：MySQL 排序规则与 LDAP 都不区分大小写，admin / Admin 是同一账号，
// 不规范化会让大小写变体各自计数、绕过锁定。
func (g *LoginGuard) accountKey(username string) string {
	return "login-fail:" + hashKey(strings.ToLower(strings.TrimSpace(username)))
}

func (g *LoginGuard) read(ctx context.Context, key string) (loginFailState, error) {
	raw, ok, err := g.cached().Get(ctx, key)
	if err != nil {
		return loginFailState{}, fmt.Errorf("读登录失败计数失败: %w", err)
	}
	if !ok {
		return loginFailState{}, nil
	}
	return g.parseState(raw, key), nil
}

// parseState 解析失败计数；存坏了按 0 次处理，但必须记日志。
func (g *LoginGuard) parseState(raw []byte, key string) loginFailState {
	var state loginFailState
	if err := json.Unmarshal(raw, &state); err != nil {
		if g.logger != nil {
			g.logger.Error("登录失败计数解析失败，按 0 次处理", "key", key, "err", err)
		}
		return loginFailState{}
	}
	return state
}

func (g *LoginGuard) stateTTL() time.Duration {
	ttl := g.lockCap() * 2
	if ttl < time.Hour {
		ttl = time.Hour
	}
	return ttl
}

func (g *LoginGuard) cached() cache.Cache {
	return g.cache()
}

func hashKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
}
