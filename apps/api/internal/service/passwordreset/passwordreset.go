// Package passwordreset 是本地账号凭邮箱验证码自助重置口令；只有本地账号、有邮箱、未禁用才发信，对外一律报同一结果。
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

	cacheKeyCodePrefix     = "reset-code:"
	cacheKeyAttemptsPrefix = "reset-code-attempts:"
	cacheKeyCooldownPrefix = "reset-cooldown:"
	cacheKeySMTPDown       = "reset-smtp-down"

	// smtpDownTTL 是「SMTP 故障中」标记的存活时间：短到故障恢复后能重试，长到同一批探测请求不会逐个试出账号。
	smtpDownTTL = 60 * time.Second
)

// dummyHash 用于时序均衡：账号不可重置时也跑一次 bcrypt，使「发信」与「不发信」不可按耗时区分；cost 必须与 faults.LocalPasswordCost 一致。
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

// Request 给可重置账号的邮箱发验证码；账号不存在 / 已禁用 / LDAP / 无邮箱 / 冷却期时什么也不做并返回 nil，
// 对外必须与「已发信」不可区分；发不出邮件的错误必须与账号无关，否则会成为账号存在性的探测口。
func (s *Service) Request(ctx context.Context, username string) error {
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return fmt.Errorf("%w: 设置快照不可用", faults.ErrPasswordResetUnavailable)
	}
	if !SMTPReady(cfg) {
		return fmt.Errorf("%w: SMTP 配置不完整，发不出重置邮件", faults.ErrPasswordResetMailFailed)
	}

	backend := s.backend()
	if backend == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrPasswordResetUnavailable)
	}
	// SMTP 服务器刚失败过：服务器级故障与账号无关，期间所有用户名都回同一个错。
	_, down, err := backend.Get(ctx, cacheKeySMTPDown)
	if err != nil {
		return fmt.Errorf("%w: 读 SMTP 故障标记: %w", faults.ErrPasswordResetUnavailable, err)
	}
	if down {
		return fmt.Errorf("%w: SMTP 服务器当前不可用", faults.ErrPasswordResetMailFailed)
	}

	u, resettable, err := s.resettableUser(ctx, username)
	if err != nil {
		return err
	}
	if !resettable {
		burnTiming()
		return nil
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

	if err := s.sendMail(ctx, u.Email, code, ttl, s.mailConfig(cfg)); err != nil {
		// 发不出去就把冷却与码一起撤掉，用户立刻重试还能再发一次。
		if derr := backend.Delete(ctx, cooldownKey); derr != nil {
			s.logger.Error("发送失败后撤销冷却标记失败", "user_id", u.ID, "key", cooldownKey, "err", derr)
		}
		codeKey := cacheKeyCodePrefix + strconv.FormatInt(u.ID, 10)
		if derr := backend.Delete(ctx, codeKey); derr != nil {
			s.logger.Error("发送失败后撤销重置码失败", "user_id", u.ID, "key", codeKey, "err", derr)
		}
		// 服务器级故障对所有账号一视同仁，记短标记让期间所有用户名都拿同一个 502。
		if serverLevelSMTPFailure(err) {
			if serr := backend.Set(ctx, cacheKeySMTPDown, []byte("1"), smtpDownTTL); serr != nil {
				s.logger.Error("记录 SMTP 故障标记失败", "err", serr)
			}
		}
		return fmt.Errorf("%w: %w", faults.ErrPasswordResetMailFailed, err)
	}
	return nil
}

// Confirm 校验重置码并设置新口令；成功后吊销全部会话与令牌并清空登录失败计数，返回吊销的令牌条数。
func (s *Service) Confirm(ctx context.Context, username, code, newPassword string) (int64, error) {
	u, resettable, err := s.resettableUser(ctx, username)
	if err != nil {
		return 0, err
	}
	if !resettable {
		return 0, faults.ErrPasswordResetInvalid
	}

	// 接线漏传要在改密之前就失败：等到口令已经改了才发现，用户就卡在半截状态里。
	if s.sessions == nil {
		return 0, fmt.Errorf("%w: 用户 %d 的 Web 会话没有被吊销", faults.ErrSessionsUnavailable, u.ID)
	}
	if s.tokens == nil {
		return 0, fmt.Errorf("%w: 用户 %d 的令牌没有被吊销", faults.ErrTokensUnavailable, u.ID)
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

	// 口令已改，旧会话与旧令牌必须立刻失效；失败必须如实报出「口令已重置」。
	if err := s.sessions.RevokeAll(ctx, u.ID); err != nil {
		return 0, fmt.Errorf("%w: 用户 %d 的 Web 会话未吊销: %w", faults.ErrPasswordChangedRevokeFailed, u.ID, err)
	}
	revoked, err := s.tokens.RevokeAll(ctx, u.ID)
	if err != nil {
		return 0, fmt.Errorf("%w: 用户 %d 的令牌未吊销: %w", faults.ErrPasswordChangedRevokeFailed, u.ID, err)
	}

	// 口令换了，旧登录失败计数不再有意义；锁定期的用户靠这一步解锁，失败必须报出。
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
	// 先原子占用一次尝试额度：并发请求各自拿到不同序号，超过上限的直接作废，不能同时比对。
	attempts, err := s.bumpAttempts(ctx, idKey)
	if err != nil {
		return err
	}
	if attempts > maxCodeAttempts {
		if err := backend.Delete(ctx, cacheKeyCodePrefix+idKey); err != nil {
			return fmt.Errorf("%w: 作废重置码: %w", faults.ErrPasswordResetUnavailable, err)
		}
		return faults.ErrPasswordResetExpired
	}
	if subtle.ConstantTimeCompare(raw, []byte(strings.TrimSpace(code))) != 1 {
		return faults.ErrPasswordResetInvalid
	}
	// 校验通过即清掉计数，后续改密失败重试不消耗额度。
	if err := backend.Delete(ctx, cacheKeyAttemptsPrefix+idKey); err != nil {
		return fmt.Errorf("%w: 清空重置码试错次数: %w", faults.ErrPasswordResetUnavailable, err)
	}
	return nil
}

// bumpAttempts 原子累加重置码试错次数并返回累加后的值。
func (s *Service) bumpAttempts(ctx context.Context, idKey string) (int, error) {
	backend := s.backend()
	ttl, err := s.codeTTL()
	if err != nil {
		return 0, err
	}
	attempts := 0
	err = backend.Update(ctx, cacheKeyAttemptsPrefix+idKey,
		func(old []byte, ok bool) ([]byte, time.Duration, error) {
			attempts = 0
			if ok {
				n, err := strconv.Atoi(string(old))
				if err != nil {
					// 计数坏了不该把人永久锁在门外，按 0 次处理；最多多试几次。
					s.logger.Warn("重置码试错次数读不出来，按 0 次处理", "err", err)
				} else {
					attempts = n
				}
			}
			attempts++
			return []byte(strconv.Itoa(attempts)), ttl, nil
		})
	if err != nil {
		return 0, fmt.Errorf("%w: 记录试错次数: %w", faults.ErrPasswordResetUnavailable, err)
	}
	return attempts, nil
}

func (s *Service) sendMail(ctx context.Context, to, code string, ttl time.Duration, cfg mail.Config) error {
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

func (s *Service) mailConfig(cfg *config.Config) mail.Config {
	m := cfg.Mail
	return mail.Config{
		Host:        m.SMTPHost,
		Port:        m.SMTPPort,
		Username:    m.SMTPUsername,
		Password:    m.SMTPPassword,
		Security:    m.SMTPSecurity,
		FromAddress: m.FromAddress,
	}
}

func (s *Service) backend() cache.Cache {
	if s.cache == nil {
		return nil
	}
	return s.cache()
}

// SMTPReady 静态判断 mail.* 是否配得完整到能发信，不连服务器（登录页首屏不能等 SMTP）。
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

// randomDigits 生成 n 位十进制验证码；用拒绝采样避免直接取模带来的数字分布偏差。
func randomDigits(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("验证码位数非法: %d", n)
	}
	buf := make([]byte, 0, n)
	// 250 是 10 的整数倍，从 256 里取 250 个值可以均分到 10 个数字。
	limit := byte(256 - (256 % 10))
	random := make([]byte, n)
	for len(buf) < n {
		if _, err := rand.Read(random); err != nil {
			return "", fmt.Errorf("生成验证码: %w", err)
		}
		for _, b := range random {
			if b >= limit {
				continue
			}
			buf = append(buf, '0'+b%10)
			if len(buf) == n {
				break
			}
		}
	}
	return string(buf), nil
}

// serverLevelSMTPFailure 判断发信失败是不是服务器级问题；只有这类故障能让所有账号一起失败。
func serverLevelSMTPFailure(err error) bool {
	return errors.Is(err, mail.ErrUnreachable) ||
		errors.Is(err, mail.ErrAuthFailed) ||
		errors.Is(err, mail.ErrServerIncompatible)
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}
