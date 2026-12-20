# 邮件重置口令 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让本地账号凭邮箱 6 位验证码自助重置口令（LDAP 与无邮箱账号不可用），成功后吊销该账号全部会话与令牌。

**Architecture:** 新增 service 包 `service/passwordreset` 承载全部状态（验证码、试错计数、冷却）与改密动作；HTTP 层 `server/auth/passwordreset.go` 只做请求解析与错误映射；前端在登录页内新增第三步「重置」，通过 `buildEnvelope` 走既有加密信封。

**Tech Stack:** Go 1.26（标准库 `net/http`、`go-chi`）、`golang.org/x/crypto/bcrypt`、Vue 3.5 + TypeScript + Element Plus + vue-i18n。

## Global Constraints

- **本项目没有单测框架**：后端交付前的验证只有 `make vet`（可选 `make fmt`）、`make build`；前端是 `make build-web`（含 `vue-tsc`）。改文案还要 `make check-i18n`。每个任务的"验证"步骤按此执行，**不许**用"应该没问题"代替实测。
- 六条硬规则（`AGENTS.md`）：不兜底、不猜测、不静默异常、不留历史与兼容层、代码便于阅读、不写兼容代码。
- 错误一律用 `errors.Is` 与哨兵判定，不比对文本；对外错误码是机器可读契约，文案由前端语言包覆盖。
- 口令写入底层只有一条口径：`servicesettings.ValidateNewPassword`（8..72 字节）。
- 前端表单带 `rules` 时必须设 `validate-on-rule-change="false"`；`ElDialog` 必须 `:close-on-click-modal="false"`（本计划不新增弹窗）。
- 文档与实现冲突以文档为准；本计划对应设计文档 `docs/design/09-password-reset.md`（已提交在工作区）。
- 临时脚本与验证数据放 `.dev-scratch/`，交付前清掉；**绝不删 `./data`**。

---

## File Structure

| 文件 | 责任 |
|---|---|
| `apps/api/internal/service/passwordreset/passwordreset.go`（新建） | 验证码签发/校验、冷却、试错计数、账号可重置性判定、改密与吊销 |
| `apps/api/internal/server/auth/passwordreset.go`（新建） | 两个端点的 handler 与错误映射 |
| `apps/api/internal/server/auth/passwordreset_pubkey.go`（新建） | `password_reset_available` 的可用性判定（只读配置） |
| `apps/api/internal/server/auth/domain.go`（修改） | 挂载两个公开端点 |
| `apps/api/internal/server/auth/login.go`（修改） | `PubKeyResponse` 增加字段并在 handler 里填充 |
| `apps/api/internal/server/webapp/app.go`（修改） | `Options`/`App` 增加 `PasswordReset`，`New()` 里赋值 |
| `apps/api/internal/server/webapp/errors.go`（修改） | 3 个新错误码常量 + 哨兵映射 |
| `apps/api/internal/service/faults/faults.go`（修改） | 新增 4 个哨兵 |
| `apps/api/internal/bootstrap/app.go`（修改） | 构造 `PasswordReset` 服务并传给 `server.Options` |
| `apps/web/src/api/auth.ts`（修改） | `PubKeyInfo` 增加 `password_reset_available`；新增两个 API 函数 |
| `apps/web/src/views/LoginView.vue`（修改） | 「忘记口令？」入口与重置步骤 |
| `apps/web/src/locales/{zh-CN,zh-TW,en}.ts`（修改） | `login.*` 新增键、`errors.*` 新增 3 个错误码文案 |
| `README.md`（修改） | 功能清单补一行 |
| `CHANGELOG.md`（修改） | 新增条目 |

---

### Task 1: 错误哨兵与对外错误码

**Files:**
- Modify: `apps/api/internal/service/faults/faults.go`（在 `ErrTwoFAPolicyEmailMissing` 之后追加以 `Err` 开头的段落）
- Modify: `apps/api/internal/server/webapp/errors.go:110-125`（错误码常量区）、`errors.go:300-330`（`errorResponses` 表）

**Interfaces:**
- Produces: 哨兵 `faults.ErrPasswordResetInvalid`、`faults.ErrPasswordResetExpired`、`faults.ErrPasswordResetMailFailed`、`faults.ErrPasswordResetUnavailable`；常量 `webapp.ErrCodePasswordResetInvalid`、`webapp.ErrCodePasswordResetExpired`、`webapp.ErrCodePasswordResetMailFailed`。Task 3/4 依赖这些名字。

- [ ] **Step 1: 加哨兵**

在 `apps/api/internal/service/faults/faults.go` 的 `ErrTwoFAPolicyEmailMissing` 声明之后追加：

```go
// ErrPasswordResetInvalid 表示重置码不对，或该账号不可重置（不存在 / 已禁用 / LDAP / 无邮箱）。
// 两类合成一个哨兵，确认端点才不会被用来探测账号是否存在。
var ErrPasswordResetInvalid = errors.New("重置码不正确或账号不可重置")

// ErrPasswordResetExpired 表示重置码已过期、被新码覆盖，或试错次数耗尽。
// 与 ErrPasswordResetInvalid 分开，是为了告诉用户「该重新申请」而不是「该重输」。
var ErrPasswordResetExpired = errors.New("重置码已过期或已作废")

// ErrPasswordResetMailFailed 表示重置邮件发不出去；这是服务故障，与账号是否存在无关。
var ErrPasswordResetMailFailed = errors.New("重置邮件发送失败")

// ErrPasswordResetUnavailable 表示缓存或短信依赖未接线，重置流程无法进行。
var ErrPasswordResetUnavailable = errors.New("口令重置服务不可用")
```

- [ ] **Step 2: 加对外错误码常量**

在 `apps/api/internal/server/webapp/errors.go` 的 `ErrCodeTwoFAMailFailed` 常量之后追加：

```go
	// 重置码错与账号不可重置合成一个码：分开就成了账号枚举接口。
	ErrCodePasswordResetInvalid = "password_reset_invalid"

	// 与 invalid 分开，让界面能说「该重新申请」而不是「该重输」。
	ErrCodePasswordResetExpired = "password_reset_expired"

	// 上游 SMTP 失败用 502，回 400 会让用户以为用户名填错了。
	ErrCodePasswordResetMailFailed = "password_reset_mail_failed"
```

- [ ] **Step 3: 加映射表条目**

在 `apps/api/internal/server/webapp/errors.go` 的 `errorResponses` 表里，紧跟 `{faults.ErrTwoFAPolicyEmailMissing, ...}` 那条之后插入：

```go
	{faults.ErrPasswordResetInvalid, http.StatusBadRequest, ErrCodePasswordResetInvalid,
		"重置码不正确或该账号不能通过邮件重置口令", false},
	{faults.ErrPasswordResetExpired, http.StatusBadRequest, ErrCodePasswordResetExpired,
		"重置码已过期，请重新申请", false},
	{faults.ErrPasswordResetMailFailed, http.StatusBadGateway, ErrCodePasswordResetMailFailed,
		"重置邮件发送失败", false},
	{faults.ErrPasswordResetUnavailable, http.StatusServiceUnavailable, ErrCodeServiceUnavailable,
		"口令重置服务暂时不可用", false},
```

- [ ] **Step 4: 静态检查**

Run: `cd apps/api && go build ./... && cd ../.. && make vet`
Expected: 无输出、退出码 0。（此时哨兵还没人用，`go build` 通过即说明语法与包引用正确。）

- [ ] **Step 5: 提交**

```bash
git add apps/api/internal/service/faults/faults.go apps/api/internal/server/webapp/errors.go
git commit -m "feat(auth): 增加邮件重置口令的错误哨兵与对外错误码"
```

---

### Task 2: 重置服务（验证码、冷却、改密）

**Files:**
- Create: `apps/api/internal/service/passwordreset/passwordreset.go`

**Interfaces:**
- Consumes: `servicesettings.ValidateNewPassword(string) error`、`faults.LocalPasswordCost`、`faults.LDAPPasswordSentinel`、`store.DB` 的 `UserByUsername(ctx, string) (*domain.User, error)` 与 `UpdatePassword(ctx, int64, string, *int64) error`、`servicetoken.UserTokenService.RevokeAll(ctx, int64) (int64, error)`、`servicesession.SessionService.RevokeAll(ctx, int64) error`、`serviceauth.LoginGuard.Reset(ctx, string) error`、`cache.Cache`。
- Produces:
  - `type Service struct`
  - `type Options struct { DB *store.DB; Cache func() cache.Cache; Settings *servicesettings.SettingsManager; Guard *serviceauth.LoginGuard; Sessions *servicesession.SessionService; Tokens *servicetoken.UserTokenService; Logger *slog.Logger }`
  - `func New(o Options) *Service`
  - `func (s *Service) Request(ctx context.Context, username string) error`
  - `func (s *Service) Confirm(ctx context.Context, username, code, newPassword string) (int64, error)`
  - `func SMTPReady(cfg *config.Config) bool`
  - `const CooldownTTL`

- [ ] **Step 1: 写服务实现**

新建 `apps/api/internal/service/passwordreset/passwordreset.go`：

```go
// Package passwordreset 是本地账号凭邮箱验证码自助重置口令。
//
// 判定口径：只有本地账号、有邮箱、未禁用才发信；对外一律报同一结果，
// 不泄露账号是否存在、是否有邮箱、来源是 local 还是 ldap。
package passwordreset

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/mail"
	serviceauth "github.com/lau6code/lc-base/apps/api/internal/service/auth"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesession "github.com/lau6code/lc-base/apps/api/internal/service/session"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
	servicetoken "github.com/lau6code/lc-base/apps/api/internal/service/token"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

const (
	// CooldownTTL 是同一账号两次申请之间的间隔：够挡住连点与脚本骚扰，又不会让输错用户名的真人干等。
	CooldownTTL = 60 * time.Second

	maxCodeAttempts = 5
	codeDigits      = 6

	cacheKeyCodePrefix      = "reset-code:"
	cacheKeyAttemptsPrefix  = "reset-code-attempts:"
	cacheKeyCooldownPrefix  = "reset-code-cooldown:"
)

// dummyHash 用于时序均衡：账号不可重置时也跑一次 bcrypt，使「发信」与「不发信」不可按耗时区分。
// cost 必须与 faults.LocalPasswordCost 一致，改一处就要改另一处。
var dummyHash = []byte("$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy")

type Service struct {
	db       *store.DB
	cache    func() cache.Cache
	settings *servicesettings.SettingsManager
	guard    *serviceauth.LoginGuard
	sessions *servicesession.SessionService
	tokens   *servicetoken.UserTokenService
	logger   *slog.Logger
}

type Options struct {
	DB       *store.DB
	Cache    func() cache.Cache
	Settings *servicesettings.SettingsManager
	Guard    *serviceauth.LoginGuard
	Sessions *servicesession.SessionService
	Tokens   *servicetoken.UserTokenService
	Logger   *slog.Logger
}

func New(o Options) *Service {
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		db:       o.DB,
		cache:    o.Cache,
		settings: o.Settings,
		guard:    o.Guard,
		sessions: o.Sessions,
		tokens:   o.Tokens,
		logger:   logger,
	}
}

// Request 给可重置账号的邮箱发验证码。
// 账号不存在 / 已禁用 / 是 LDAP / 没有邮箱 / 处于冷却期时**什么也不做并返回 nil**：
// 这些情况对外必须与「已发信」不可区分。只有 SMTP 发信失败才返回错误。
func (s *Service) Request(ctx context.Context, username string) error {
	u, resettable, err := s.resettableUser(ctx, username)
	if err != nil {
		return err
	}
	if !resettable {
		burnTiming()
		return nil
	}

	backend := s.backend()
	if backend == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrPasswordResetUnavailable)
	}
	cooldownKey := cacheKeyCooldownPrefix + strconv.FormatInt(u.ID, 10)
	fresh, err := backend.SetNX(ctx, cooldownKey, []byte("1"), CooldownTTL)
	if err != nil {
		return fmt.Errorf("%w: 写重发冷却: %w", faults.ErrPasswordResetUnavailable, err)
	}
	if !fresh {
		s.logger.Info("重置邮件处于冷却期，本次不发信",
			"user_id", u.ID, "username", u.Username)
		return nil
	}

	ttl, err := s.codeTTL()
	if err != nil {
		return err
	}
	code, err := randomDigits(codeDigits)
	if err != nil {
		return err
	}
	if err := backend.Set(ctx, cacheKeyCodePrefix+strconv.FormatInt(u.ID, 10), []byte(code), ttl); err != nil {
		return fmt.Errorf("%w: 写入重置码: %w", faults.ErrPasswordResetUnavailable, err)
	}
	// 新码意味着旧码作废，旧的试错次数不再有意义。
	attemptsKey := cacheKeyAttemptsPrefix + strconv.FormatInt(u.ID, 10)
	if err := backend.Delete(ctx, attemptsKey); err != nil {
		return fmt.Errorf("%w: 清空重置码试错次数: %w", faults.ErrPasswordResetUnavailable, err)
	}

	if err := s.sendMail(ctx, u.Email, code, ttl); err != nil {
		// 发不出去就把冷却与码一起撤掉，用户立刻重试还能再发一次。
		if derr := backend.Delete(ctx, cooldownKey); derr != nil {
			s.logger.Error("发送失败后撤销冷却标记失败", "user_id", u.ID, "err", derr)
		}
		if derr := backend.Delete(ctx, cacheKeyCodePrefix+strconv.FormatInt(u.ID, 10)); derr != nil {
			s.logger.Error("发送失败后撤销重置码失败", "user_id", u.ID, "err", derr)
		}
		return fmt.Errorf("%w: %w", faults.ErrPasswordResetMailFailed, err)
	}
	return nil
}

// Confirm 校验重置码并设置新口令；成功后吊销该账号全部会话与令牌并清空登录失败计数。
// 返回吊销的令牌条数（会话吊销不返回条数）。
func (s *Service) Confirm(ctx context.Context, username, code, newPassword string) (int64, error) {
	u, resettable, err := s.resettableUser(ctx, username)
	if err != nil {
		return 0, err
	}
	if !resettable {
		return 0, faults.ErrPasswordResetInvalid
	}

	// 新口令合规要先判：不合规不该烧掉用户手里的码。
	if err := servicesettings.ValidateNewPassword(newPassword); err != nil {
		return 0, err
	}
	if err := s.verifyCode(ctx, u.ID, code); err != nil {
		return 0, err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), faults.LocalPasswordCost)
	if err != nil {
		return 0, fmt.Errorf("生成新口令散列: %w", err)
	}
	if err := s.db.UpdatePassword(ctx, u.ID, string(hash), &u.ID); err != nil {
		return 0, fmt.Errorf("更新用户 %d 的口令: %w", u.ID, err)
	}

	// 口令已改：旧会话与旧令牌必须立刻失效，否则等于门锁换了钥匙还在别人手上。
	if s.sessions == nil {
		return 0, fmt.Errorf("%w: 用户 %d 的 Web 会话没有被吊销", faults.ErrSessionsUnavailable, u.ID)
	}
	if err := s.sessions.RevokeAll(ctx, u.ID); err != nil {
		return 0, fmt.Errorf("%w: 用户 %d 的 Web 会话没有吊销成功: %w", faults.ErrSessionsUnavailable, u.ID, err)
	}
	if s.tokens == nil {
		return 0, fmt.Errorf("%w: 用户 %d 的令牌没有被吊销", faults.ErrTokensUnavailable, u.ID)
	}
	revoked, err := s.tokens.RevokeAll(ctx, u.ID)
	if err != nil {
		return 0, fmt.Errorf("%w: 用户 %d 的令牌没有吊销成功: %w", faults.ErrTokensUnavailable, u.ID, err)
	}

	// 口令换了，旧的登录失败计数不再代表任何人。锁定期的用户正是靠这一步被解锁，
	// 所以它失败必须报出来，不能当成已重置。
	if s.guard != nil {
		if err := s.guard.Reset(ctx, u.Username); err != nil {
			return 0, fmt.Errorf("清空用户 %d 的登录失败计数失败（口令已重置）: %w", u.ID, err)
		}
	}

	backend := s.backend()
	if backend == nil {
		return revoked, fmt.Errorf("%w: 缓存不可用，重置码没有被清理", faults.ErrPasswordResetUnavailable)
	}
	for _, key := range []string{
		cacheKeyCodePrefix + strconv.FormatInt(u.ID, 10),
		cacheKeyAttemptsPrefix + strconv.FormatInt(u.ID, 10),
		cacheKeyCooldownPrefix + strconv.FormatInt(u.ID, 10),
	} {
		if err := backend.Delete(ctx, key); err != nil {
			return revoked, fmt.Errorf("%w: 清理重置码状态失败（口令已重置）: %w", faults.ErrPasswordResetUnavailable, err)
		}
	}

	if len(u.Roles) > 0 && containsString(u.Roles, "admin") {
		s.logger.Info("管理员账号经邮件重置了口令，已吊销其全部会话与令牌",
			"user_id", u.ID, "username", u.Username)
	}
	return revoked, nil
}

// resettableUser 判定一个用户名能不能走邮件重置；查库失败必须报错，不能当成「不能重置」。
func (s *Service) resettableUser(ctx context.Context, username string) (*domain.User, bool, error) {
	u, err := s.db.UserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("按用户名查用户 %q: %w", username, err)
	}
	if u.Disabled || u.Source != "local" || u.PasswordHash == faults.LDAPPasswordSentinel {
		return nil, false, nil
	}
	if strings.TrimSpace(u.Email) == "" {
		return nil, false, nil
	}
	roles, err := s.db.UserRoleKeys(ctx, u.ID)
	if err != nil {
		return nil, false, fmt.Errorf("查用户 %d 的角色: %w", u.ID, err)
	}
	u.Roles = roles
	return u, true, nil
}

// verifyCode 校验重置码：码不存在或非码错原因一律可分辨（invalid / expired），试错次数耗尽即作废。
func (s *Service) verifyCode(ctx context.Context, userID int64, code string) error {
	backend := s.backend()
	if backend == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrPasswordResetUnavailable)
	}
	idKey := strconv.FormatInt(userID, 10)
	raw, ok, err := backend.Get(ctx, cacheKeyCodePrefix+idKey)
	if err != nil {
		return fmt.Errorf("%w: 读重置码: %w", faults.ErrPasswordResetUnavailable, err)
	}
	if !ok {
		return faults.ErrPasswordResetExpired
	}
	attempts, err := s.attempts(ctx, idKey)
	if err != nil {
		return err
	}
	if attempts >= maxCodeAttempts {
		if err := backend.Delete(ctx, cacheKeyCodePrefix+idKey); err != nil {
			return fmt.Errorf("%w: 作废重置码: %w", faults.ErrPasswordResetUnavailable, err)
		}
		return faults.ErrPasswordResetExpired
	}
	if subtle.ConstantTimeCompare(raw, []byte(strings.TrimSpace(code))) != 1 {
		if err := s.recordFailure(ctx, idKey); err != nil {
			return err
		}
		return faults.ErrPasswordResetInvalid
	}
	return nil
}

func (s *Service) attempts(ctx context.Context, idKey string) (int, error) {
	backend := s.backend()
	raw, ok, err := backend.Get(ctx, cacheKeyAttemptsPrefix+idKey)
	if err != nil {
		return 0, fmt.Errorf("%w: 读试错次数: %w", faults.ErrPasswordResetUnavailable, err)
	}
	if !ok {
		return 0, nil
	}
	n, err := strconv.Atoi(string(raw))
	if err != nil {
		// 计数坏了不该把人永久锁在门外，按 0 次处理；最多多试几次。
		s.logger.Warn("重置码试错次数读不出来，按 0 次处理", "err", err)
		return 0, nil
	}
	return n, nil
}

func (s *Service) recordFailure(ctx context.Context, idKey string) error {
	backend := s.backend()
	attempts, err := s.attempts(ctx, idKey)
	if err != nil {
		return err
	}
	ttl, err := s.codeTTL()
	if err != nil {
		return err
	}
	if err := backend.Set(ctx, cacheKeyAttemptsPrefix+idKey, []byte(strconv.Itoa(attempts+1)), ttl); err != nil {
		return fmt.Errorf("%w: 记录试错次数: %w", faults.ErrPasswordResetUnavailable, err)
	}
	return nil
}

func (s *Service) sendMail(ctx context.Context, to, code string, ttl time.Duration) error {
	cfg, err := s.mailConfig()
	if err != nil {
		return err
	}
	subject := "重置口令验证码"
	body := fmt.Sprintf("您的口令重置验证码是：%s\n\n%s内有效。如果不是你本人操作，请忽略这封邮件，你的口令不会被修改。",
		code, ttlText(ttl))
	if err := mail.Send(ctx, cfg, to, subject, body); err != nil {
		return fmt.Errorf("发送重置邮件失败: %w", err)
	}
	return nil
}

// ttlText 把有效期写成人能读懂的时长：邮件里写死「5 分钟」而配置不是 5 分钟，用户会以为邮件在骗人。
func ttlText(ttl time.Duration) string {
	if ttl%time.Minute == 0 {
		return fmt.Sprintf("%d 分钟", int(ttl/time.Minute))
	}
	return fmt.Sprintf("%d 秒", int(ttl/time.Second))
}

func (s *Service) codeTTL() (time.Duration, error) {
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return 0, fmt.Errorf("%w: 设置快照不可用", faults.ErrPasswordResetUnavailable)
	}
	seconds := cfg.TwoFactor.EmailCodeTTLSeconds
	if seconds < config.MinEmailCodeTTLSeconds || seconds > config.MaxEmailCodeTTLSeconds {
		return 0, fmt.Errorf("%w: 重置码有效期非法: %d 秒", faults.ErrPasswordResetUnavailable, seconds)
	}
	return time.Duration(seconds) * time.Second, nil
}

func (s *Service) mailConfig() (mail.Config, error) {
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return mail.Config{}, fmt.Errorf("%w: 设置快照不可用", faults.ErrPasswordResetUnavailable)
	}
	return mail.Config{
		Host:        cfg.Mail.SMTPHost,
		Port:        cfg.Mail.SMTPPort,
		Username:    cfg.Mail.SMTPUsername,
		Password:    cfg.Mail.SMTPPassword,
		Security:    cfg.Mail.SMTPSecurity,
		FromAddress: cfg.Mail.FromAddress,
	}, nil
}

func (s *Service) backend() cache.Cache {
	if s.cache == nil {
		return nil
	}
	return s.cache()
}

// SMTPReady 判断 mail.* 是否配得完整到能发信。这是静态判断，不连服务器：
// 登录页每次打开都去连一次 SMTP 会把慢 SMTP 拖到首屏。
func SMTPReady(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	m := cfg.Mail
	if strings.TrimSpace(m.SMTPHost) == "" || strings.TrimSpace(m.FromAddress) == "" {
		return false
	}
	switch m.SMTPSecurity {
	case mail.SecurityNone, mail.SecurityStartTLS, mail.SecurityTLS:
	default:
		return false
	}
	if m.SMTPPort < 1 || m.SMTPPort > 65535 {
		return false
	}
	// 认证账号没有口令必然发不出去。
	if strings.TrimSpace(m.SMTPUsername) != "" && m.SMTPPassword == "" {
		return false
	}
	return true
}

func burnTiming() {
	if err := bcrypt.CompareHashAndPassword(dummyHash, []byte("timing-equalizer")); !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		slog.Error("dummy 口令散列不可用，重置流程的时序均衡失效", "err", err)
	}
}

func randomDigits(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("验证码位数非法: %d", n)
	}
	buf := make([]byte, n)
	random := make([]byte, n)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("生成验证码: %w", err)
	}
	for i := range buf {
		buf[i] = '0' + random[i]%10
	}
	return string(buf), nil
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}
```

- [ ] **Step 2: 编译**

Run: `cd apps/api && go build ./... && cd ../.. && make vet`
Expected: 退出码 0。若报 "app/../service/auth 循环引用"，说明 import 有误——`passwordreset` 只应 import `service/auth`、`service/session`、`service/token`、`service/settings`，不得被它们 import。

- [ ] **Step 3: 提交**

```bash
git add apps/api/internal/service/passwordreset/passwordreset.go
git commit -m "feat(auth): 新增口令重置服务（验证码、冷却、改密与吊销）"
```

---

### Task 3: 装配到 HTTP 运行时

**Files:**
- Modify: `apps/api/internal/server/webapp/app.go:36-56`（`Options`）、`:110-125`（`App`）、`:176-200`（`New` 里的赋值）
- Modify: `apps/api/internal/bootstrap/app.go:340-395`（`initTwoFactor` 之后新增构造，`initServer` 的 `server.Options` 增加字段）

**Interfaces:**
- Consumes: `passwordreset.New(passwordreset.Options) *passwordreset.Service`（Task 2）
- Produces: `App.PasswordReset *passwordreset.Service`，供 Task 4 的 handler 使用。

- [ ] **Step 1: 给 Options 与 App 加字段**

在 `apps/api/internal/server/webapp/app.go` 的 `Options` 结构里，`TwoFactor` 字段之后插入：

```go
	// 必填：邮件重置口令的验证码、冷却与改密都走它。
	PasswordReset *passwordreset.Service
```

在 `App` 结构里 `TwoFactor` 字段之后插入同样的字段（导出，供各业务域 handler 使用）：

```go
	PasswordReset *passwordreset.Service
```

import 块加：

```go
	"github.com/lau6code/lc-base/apps/api/internal/service/passwordreset"
```

- [ ] **Step 2: 在 New 里校验必填并赋值**

在 `New(o Options)` 的必填校验段里，紧跟 `if o.TwoFactor == nil { ... }` 之后加（与相邻项同风格）：

```go
	if o.PasswordReset == nil {
		return nil, fmt.Errorf("HTTP 层缺少口令重置服务")
	}
```

在同一个 `New` 末尾 `return &App{...}` 的结构体字面量里，`TwoFactor:   o.TwoFactor,` 之后加：

```go
		PasswordReset: o.PasswordReset,
```

（该字面量是按字段逐项赋值的，不存在"找到赋值语句追加"的写法。）

- [ ] **Step 3: bootstrap 里构造服务**

在 `apps/api/internal/bootstrap/app.go` 的 `initTwoFactor` 函数之后新增：

```go
func (a *app) initPasswordReset(cacheHandle *cacheHandle, logger *log.Logger) *passwordreset.Service {
	return passwordreset.New(passwordreset.Options{
		DB:       a.db,
		Cache:    cacheHandle.get,
		Settings: a.settings,
		Guard:    a.guard,
		Sessions: a.sessions,
		Tokens:   a.tokens,
		Logger:   logger.Logger,
	})
}
```

在调用 `a.initTwoFactor(...)` 的地方（`apps/api/internal/bootstrap/app.go:133`）之后新增一行：

```go
	passwordReset := a.initPasswordReset(cacheHandle, logger)
```

并把 `apps/api/internal/bootstrap/app.go:139` 的调用改成：

```go
	if err := a.initServer(cfg, logger, cacheHandle, avatar, icons, twofactor, passwordReset); err != nil {
```

在 `initServer` 的 `server.Options{}` 字面量里 `TwoFactor:` 之后加：

```go
		PasswordReset: passwordReset,
```

`initServer` 的函数签名增加一个参数 `passwordReset *passwordreset.Service`（放在 `twofactor` 之后），import 块加 `"github.com/lau6code/lc-base/apps/api/internal/service/passwordreset"`。

- [ ] **Step 4: 编译并确认没有 nil 传递**

Run: `cd apps/api && go build ./... && cd ../.. && make vet`
Expected: 退出码 0。

再确认装配链路没有断：

Run: `cd apps/api && grep -n "initPasswordReset\|PasswordReset:" internal/bootstrap/app.go internal/server/webapp/app.go`
Expected: 能看到构造函数定义、调用点、以及 `server.Options` 里的 `PasswordReset: passwordReset` 三处。

- [ ] **Step 5: 提交**

```bash
git add apps/api/internal/server/webapp/app.go apps/api/internal/bootstrap/app.go
git commit -m "feat(auth): 把口令重置服务装配进 HTTP 运行时"
```

---

### Task 4: 两个公开端点与 pubkey 可用性字段

**Files:**
- Create: `apps/api/internal/server/auth/passwordreset.go`
- Modify: `apps/api/internal/server/auth/domain.go:23-38`
- Modify: `apps/api/internal/server/auth/login.go:199-227`（`PubKeyResponse` 与 `handlePasswordPubKey`）

**Interfaces:**
- Consumes: `h.PasswordReset.Request/Confirm`（Task 2）、`h.ResolvePassword(ctx, webapp.PasswordInput) (webapp.PasswordPair, error)`、`passwordreset.SMTPReady(cfg)`、`h.Settings.Snapshot()`。
- Produces:
  - `POST /api/v1/auth/password-reset/request` → `200 {"sent": true}`
  - `POST /api/v1/auth/password-reset/confirm` → `200 {"revoked_tokens": N}`
  - `GET /api/v1/auth/pubkey` → 增加 `"password_reset_available": bool`

- [ ] **Step 1: 写 handler**

新建 `apps/api/internal/server/auth/passwordreset.go`：

```go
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

// handlePasswordResetRequest 申请重置码。
// 对外恒回 200：账号不存在 / 已禁用 / 是 LDAP / 没邮箱 / 冷却期内都不该让调用方看出来。
// 只有 SMTP 发信失败才回 502，那是服务故障，与账号信息无关。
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

// handlePasswordResetConfirm 校验重置码并设置新口令；成功后不签发会话。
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
	webapp.SetAuditUsername(r.Context(), username)
	if strings.TrimSpace(req.Code) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少验证码")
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
	revoked, err := h.PasswordReset.Confirm(r.Context(), username, req.Code, pair.Password)
	if err != nil {
		webapp.SetAuditUsername(r.Context(), username)
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, PasswordResetConfirmResponse{RevokedTokens: revoked})
}
```

- [ ] **Step 2: 挂路由**

在 `apps/api/internal/server/auth/domain.go` 的 `Register` 里，`/auth/login` 那行之后插入：

```go
	// 重置口令：凭邮件验证码，此刻没有身份，不能挂令牌范围守卫。
	r.With(g.SetupDone).Post("/auth/password-reset/request", h.handlePasswordResetRequest)
	r.With(g.SetupDone).Post("/auth/password-reset/confirm", h.handlePasswordResetConfirm)
```

- [ ] **Step 3: pubkey 增加可用性字段**

在 `apps/api/internal/server/auth/login.go` 的 `PubKeyResponse` 里加字段：

```go
	// PasswordResetAvailable 决定登录页显不显示「忘记口令？」：mail.* 配不完整时为 false。
	PasswordResetAvailable bool `json:"password_reset_available"`
```

在 `handlePasswordPubKey` 的 `webapp.WriteJSON(...)` 里补上该字段（其余字段保持不变）：

```go
	webapp.WriteJSON(w, http.StatusOK, PubKeyResponse{
		Kid:                    h.Keys.KID(),
		Alg:                    crypto.PasswordAlg,
		Pub:                    h.Keys.PublicBase64(),
		Mode:                   mode,
		PasswordResetAvailable: passwordreset.SMTPReady(h.Settings.Snapshot()),
	})
```

import 块加：

```go
	"github.com/lau6code/lc-base/apps/api/internal/service/passwordreset"
```

- [ ] **Step 4: 编译并核对路由已注册**

Run: `cd apps/api && go build ./... && cd ../.. && make vet`
Expected: 退出码 0。

Run: `cd apps/api && grep -n "password-reset" internal/server/auth/domain.go`
Expected: 两行，分别是 `request` 与 `confirm`。

- [ ] **Step 5: 起实例手工走查（后端半程）**

```bash
make run   # 前台运行，数据目录默认在 .dev-scratch/data
```

另一终端：

```bash
curl -s localhost:8082/api/v1/auth/pubkey | head -c 400; echo
# 未配 SMTP 时应看到 "password_reset_available": false
curl -s -o /dev/null -w '%{http_code}\n' -X POST localhost:8082/api/v1/auth/password-reset/request \
  -H 'Content-Type: application/json' -d '{"username":"nobody"}'
# 期望 200（账号不存在也必须 200）
curl -s -X POST localhost:8082/api/v1/auth/password-reset/confirm \
  -H 'Content-Type: application/json' -d '{"username":"nobody","code":"123456","envelope":{"kid":"x","epk":"x","nonce":"x","ct":"x"}}'
# 期望 400 + password_envelope_invalid（先过信封校验，再到 invalid），不是 500
```

走查完 `Ctrl-C` 停掉服务，并删掉本次产生的临时数据：`rm -rf .dev-scratch/data`（只碰 `.dev-scratch`，**不要**碰仓库根的 `data`）。

- [ ] **Step 6: 提交**

```bash
git add apps/api/internal/server/auth/passwordreset.go apps/api/internal/server/auth/domain.go apps/api/internal/server/auth/login.go
git commit -m "feat(auth): 新增邮件重置口令端点，pubkey 上报可用性"
```

---

### Task 5: 前端 API 与登录页重置步骤

**Files:**
- Modify: `apps/web/src/api/auth.ts`（`PubKeyInfo` 结构在 `api/passwordCrypto.ts`，一起看）
- Modify: `apps/web/src/views/LoginView.vue`

**Interfaces:**
- Consumes: `POST /api/v1/auth/password-reset/{request,confirm}`（Task 4）、`fetchPasswordTransport()`、`buildEnvelope()`。
- Produces: `requestPasswordReset(username)`、`confirmPasswordReset(username, code, envelope)`；`PubKeyInfo.password_reset_available: boolean`。

- [ ] **Step 1: 确认 PubKeyInfo 定义位置**

Run: `grep -n "interface PubKeyInfo" -A 12 apps/web/src/api/passwordCrypto.ts`
Expected: 看到 `kid` / `alg` / `x25519_pub` 三个字段。在它里面追加：

```ts
  /** 邮件重置口令是否可用；服务端按 mail.* 配置完整度给值。 */
  password_reset_available?: boolean
```

- [ ] **Step 2: 写两个 API 函数**

在 `apps/web/src/api/auth.ts` 的 `changePassword` 之后追加：

```ts
/** 申请口令重置验证码。后端恒回 200，不泄露账号是否存在。 */
export const requestPasswordReset = (username: string) =>
  post<{ sent: boolean }>('/api/v1/auth/password-reset/request', { username })

/**
 * 用验证码设置新口令。
 *
 * 注意：与新口令一起提交的是**加密信封**，不降级成明文；
 *    成功后后端吊销该用户全部会话与令牌，但**不签发新会话**，用户要回登录页重新登录。
 */
export const confirmPasswordReset = async (
  username: string,
  code: string,
  password: string,
) => {
  const transport = await fetchPasswordTransport()
  if (transport.mode === 'plaintext') {
    throw new PasswordTransportError('plaintextRejected')
  }
  const envelope = await buildEnvelope(transport.key, username, password)
  return post<{ revoked_tokens: number }>('/api/v1/auth/password-reset/confirm', {
    username,
    code,
    envelope,
  })
}
```

- [ ] **Step 3: 登录页加重置步骤**

在 `apps/web/src/views/LoginView.vue`：

1. 顶部 import 增加 `requestPasswordReset`、`confirmPasswordReset`（与现有 `@/api/auth` 引用合并）。
2. `const step = ref<'credentials' | 'verify' | 'setup'>('credentials')` 改为：

```ts
const step = ref<'credentials' | 'verify' | 'setup' | 'reset'>('credentials')
```

3. 新增状态（放在 `form` 之后）：

```ts
/** mail.* 配得完整才有「忘记口令？」入口。 */
const passwordResetAvailable = ref(false)
/** 重置步骤当前阶段：先申请验证码，再填验证码与新口令。 */
const resetPhase = ref<'request' | 'confirm'>('request')
const resetUsername = ref('')
const resetPassword = ref('')
const resetPasswordConfirm = ref('')
```

4. 在 `onMounted` 的预检里补一行（`fetchPasswordTransport()` 之后）：

```ts
    passwordResetAvailable.value = (await getPasswordPubKey()).password_reset_available === true
```

并在 import 里补 `getPasswordPubKey`（`@/api/auth`）。
**注意**：这一句失败必须让整个预检失败（现有 `catch` 已经把错误写进 `transportError`），不要单独 `catch` 吞掉。

5. 新增两个提交函数（放在 `backToCredentials` 之前）：

```ts
function startReset(): void {
  step.value = 'reset'
  resetPhase.value = 'request'
  resetUsername.value = form.username
  resetPassword.value = ''
  resetPasswordConfirm.value = ''
  submitError.value = ''
}

async function submitResetRequest(): Promise<void> {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return
  submitting.value = true
  submitError.value = ''
  try {
    await requestPasswordReset(resetUsername.value.trim())
    resetPhase.value = 'confirm'
  } catch (err) {
    console.warn('[login] 申请重置验证码失败', err)
    submitError.value = messageFor(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}

async function submitResetConfirm(): Promise<void> {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return
  if (resetPassword.value !== resetPasswordConfirm.value) {
    submitError.value = t('passwordReset.mismatch')
    return
  }
  submitting.value = true
  submitError.value = ''
  try {
    const res = await confirmPasswordReset(resetUsername.value.trim(), form.code, resetPassword.value)
    step.value = 'credentials'
    form.code = ''
    resetPassword.value = ''
    resetPasswordConfirm.value = ''
    ElMessage.success(t('passwordReset.done', { count: res.revoked_tokens }))
  } catch (err) {
    console.warn('[login] 重置口令失败', err)
    submitError.value = messageFor(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}
```

6. 模板里在口令表单的提交按钮之后加入口（仅 `passwordResetAvailable` 为真时显示）：

```vue
          <div v-if="passwordResetAvailable" class="login__back">
            <el-button link type="primary" @click="startReset">
              {{ t('login.forgotPassword') }}
            </el-button>
          </div>
```

7. 模板里在 `step === 'setup'` 的 `div` 之前插入重置分支：

```vue
        <div v-else-if="step === 'reset'">
          <p class="login__hint">{{ t('passwordReset.hint') }}</p>
          <el-form
            ref="formRef"
            :model="form"
            :rules="rules"
            :validate-on-rule-change="false"
            label-position="top"
            @submit.prevent
          >
            <el-form-item :label="t('login.username')" prop="username">
              <el-input v-model="resetUsername" autocomplete="username" />
            </el-form-item>
            <template v-if="resetPhase === 'confirm'">
              <el-alert
                class="login__alert"
                type="info"
                :title="t('passwordReset.codeSent')"
                show-icon
                :closable="false"
              />
              <el-form-item :label="t('login.code')" prop="code">
                <el-input
                  v-model="form.code"
                  autocomplete="one-time-code"
                  inputmode="numeric"
                  maxlength="6"
                />
              </el-form-item>
              <el-form-item :label="t('passwordReset.newPassword')">
                <el-input v-model="resetPassword" type="password" autocomplete="new-password" show-password />
              </el-form-item>
              <el-form-item :label="t('passwordReset.confirmPassword')">
                <el-input v-model="resetPasswordConfirm" type="password" autocomplete="new-password" show-password />
              </el-form-item>
              <el-button type="primary" class="login__submit" :loading="submitting" @click="submitResetConfirm">
                {{ t('passwordReset.submit') }}
              </el-button>
            </template>
            <el-button v-else type="primary" class="login__submit" :loading="submitting" @click="submitResetRequest">
              {{ t('passwordReset.sendCode') }}
            </el-button>
            <div class="login__back">
              <IconButton :label="t('login.backToLogin')" :icon="ArrowLeft" @click="backToCredentials" />
            </div>
          </el-form>
        </div>
```

模板里那行 `<el-form v-if="step === 'credentials'">` / `v-else-if="step === 'verify'"` / `v-else`（setup）的链式分支要相应调整：`setup` 分支改成显式 `v-else-if="step === 'setup'"`，新增的 reset 分支用 `v-else-if="step === 'reset'"`，末尾不要留裸 `v-else`（否则顺序变了会串）。

- [ ] **Step 4: 加语言包文案**

三个语言包**键结构必须一致**，在 `login` 段末尾加 `forgotPassword`，并新增顶层 `passwordReset` 段、在 `errors` 段加 3 个码：

`apps/web/src/locales/zh-CN.ts`：

```ts
    forgotPassword: '忘记口令？',
```

```ts
  /** 邮件重置口令（LoginView 的重置步骤）。 */
  passwordReset: {
    hint: '输入账号并申请验证码。只有绑定邮箱的本地账号能收到。',
    sendCode: '发送验证码',
    codeSent: '验证码已发送。没收到请检查垃圾邮件，或稍后重试。',
    newPassword: '新口令',
    confirmPassword: '确认新口令',
    mismatch: '两次输入的口令不一致',
    submit: '重置口令',
    done: '口令已重置，已吊销 {count} 个访问令牌。请用新口令登录。',
  },
```

```ts
    password_reset_invalid: '验证码不正确，或该账号不能通过邮件重置口令',
    password_reset_expired: '验证码已过期，请重新申请',
    password_reset_mail_failed: '重置邮件发送失败，请稍后重试或联系管理员',
```

`apps/web/src/locales/zh-TW.ts`：

```ts
    forgotPassword: '忘記密碼？',
```

```ts
  passwordReset: {
    hint: '輸入帳號並申請驗證碼。只有綁定信箱的本地帳號能收到。',
    sendCode: '寄送驗證碼',
    codeSent: '驗證碼已寄出。沒收到請檢查垃圾郵件，或稍後重試。',
    newPassword: '新密碼',
    confirmPassword: '確認新密碼',
    mismatch: '兩次輸入的密碼不一致',
    submit: '重設密碼',
    done: '密碼已重設，已撤銷 {count} 個存取權杖。請用新密碼登入。',
  },
```

```ts
    password_reset_invalid: '驗證碼不正確，或該帳號不能透過郵件重設密碼',
    password_reset_expired: '驗證碼已過期，請重新申請',
    password_reset_mail_failed: '重設郵件寄送失敗，請稍後重試或聯絡管理員',
```

`apps/web/src/locales/en.ts`：

```ts
    forgotPassword: 'Forgot password?',
```

```ts
  passwordReset: {
    hint: 'Enter your account and request a code. Only local accounts with an email receive it.',
    sendCode: 'Send code',
    codeSent: 'A code has been sent. Check your spam folder or retry shortly if it does not arrive.',
    newPassword: 'New password',
    confirmPassword: 'Confirm new password',
    mismatch: 'The two passwords do not match',
    submit: 'Reset password',
    done: 'Password reset. {count} access token(s) revoked. Please sign in with the new password.',
  },
```

```ts
    password_reset_invalid: 'Incorrect code, or this account cannot reset its password by email',
    password_reset_expired: 'The code has expired, please request a new one',
    password_reset_mail_failed: 'Failed to send the reset email, please retry later or contact an administrator',
```

- [ ] **Step 5: 构建与文案校验**

Run: `make build-web && make check-i18n`
Expected: 两条都退出码 0，`check-i18n` 打印通过，不出现「缺少键」或「占位符不一致」。

- [ ] **Step 6: 手工走查（前端）**

```bash
make run   # 另开终端
```

浏览器开 `http://localhost:8082`：

1. SMTP 未配置时登录页**没有**「忘记口令？」链接。
2. 设置页把 SMTP 主机与发件人填上一个可达地址后（`mail.smtp_security` 保持 `starttls`），重新打开登录页，链接出现。
3. 点开 → 输入不存在的账号 → 点「发送验证码」→ 界面只提示已发送，**不报账号不存在**。
4. 进入第二步填验证码 + 两个口令，故意让两次输入不一致 → 提示「两次输入的口令不一致」，且**没有**发出请求（Network 面板无 `confirm` 请求）。
5. 同账号 60 秒内再点「发送验证码」→ 不再收到第二封邮件（看实例日志里的「重置邮件处于冷却期」）。

走查完 `Ctrl-C`，`rm -rf .dev-scratch/data`。

- [ ] **Step 7: 提交**

```bash
git add apps/web/src/api/passwordCrypto.ts apps/web/src/api/auth.ts apps/web/src/views/LoginView.vue apps/web/src/locales
git commit -m "feat(web): 登录页新增凭邮箱验证码重置口令"
```

---

### Task 6: README 与 CHANGELOG

**Files:**
- Modify: `README.md:50-60`（功能清单表）
- Modify: `CHANGELOG.md`（文件顶部新增条目）

**Interfaces:**
- Consumes: 无（纯文档）。
- Produces: 无。

- [ ] **Step 1: README 功能清单补一行**

在 `README.md` 的功能表里 `口令加密传输` 那行之后加：

```markdown
| 邮件重置口令 | 本地账号忘记口令时，凭绑定邮箱收到的 6 位验证码自助重置；成功后吊销该账号全部会话与令牌。LDAP 账号与没有邮箱的账号不可用，SMTP 未配置时登录页不显示入口 |
```

- [ ] **Step 2: CHANGELOG 顶部加条目**

先看现有格式：`head -30 CHANGELOG.md`，按同样的标题层级与措辞风格在最上方加一节，内容至少包含：

- 新增 `POST /api/v1/auth/password-reset/request` 与 `POST /api/v1/auth/password-reset/confirm`；
- `GET /api/v1/auth/pubkey` 响应新增 `password_reset_available`；
- 新增错误码 `password_reset_invalid` / `password_reset_expired` / `password_reset_mail_failed`；
- 明确写清「不新增设置项，入口由 `mail.*` 配置完整度决定」。

- [ ] **Step 3: 提交**

```bash
git add README.md CHANGELOG.md
git commit -m "docs: README 与 CHANGELOG 补上邮件重置口令"
```

---

### Task 7: 收尾验证

**Files:** 无改动（只验证）。

**Interfaces:**
- Consumes: 前 6 个任务的全部产物。
- Produces: 交付前的验证结论。

- [ ] **Step 1: 跑全部静态与构建检查**

```bash
make vet
make check-i18n
make build VERSION=v0.0.0-plan-check
```

Expected: 三条都退出码 0。第二条不得出现「缺少键」；第三条产出 `bin/lc-base`。

- [ ] **Step 2: 对照设计文档核一遍**

逐条读 `docs/design/09-password-reset.md` 的 §2..§8，对照代码确认：

- 请求端点：账号不存在 / 已禁用 / LDAP / 无邮箱 / 冷却期 → 都返回 `200 {"sent": true}`；
- 确认端点：`invalid` 与 `expired` 分开；口令不合规**不消耗**验证码；
- 成功后吊销会话 + 令牌 + 清空登录失败计数；
- 管理员账号重置成功时日志里有那条 `INFO`；
- 入口可见性只看 `SMTPReady`，不做网络探测。

发现不一致就改代码，并同步文档（文档是权威规格）。

- [ ] **Step 3: 清理临时产物**

```bash
rm -rf .dev-scratch/data
git status --short
```

Expected: `git status` 干净（除本次提交的改动外无残留）。**绝不要**执行 `rm -rf data`。

- [ ] **Step 4: 提交（若有 Task 3 的修正）**

```bash
git add -A && git commit -m "chore: 邮件重置口令收尾核对"
```
