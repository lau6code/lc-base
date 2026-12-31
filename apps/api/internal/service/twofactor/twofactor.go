// Package twofactor 是二次认证：挑战下发、验证码校验与策略影响面；挑战码一次性有效且短时效。

package twofactor

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/mail"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
	"github.com/lau6code/lc-base/apps/api/internal/store"
	"github.com/lau6code/lc-base/apps/api/internal/totp"
)

const (
	TwoFactorChannelMFA   = "mfa"
	TwoFactorChannelEmail = "email"
	TwoFactorChannelSetup = "setup"
)

// 管理员策略优先于全局模式（twofactor.mode）：管理员指定即生效，用户侧没有自助开关。
const (
	TwoFactorPolicyUnset    = ""
	TwoFactorPolicyMFA      = "mfa"
	TwoFactorPolicyEmail    = "email"
	TwoFactorPolicyDisabled = "disabled"
)

const (
	// challengeTTL 120 秒够用户切到邮箱收验证码，又不够拿来爆破。
	challengeTTL = 120 * time.Second

	maxCodeAttempts = 5
	emailCodeDigits = 6

	cacheKeyChallengePrefix         = "mfa:"
	cacheKeyEmailCodePrefix         = "email-code:"
	cacheKeyEmailCodeAttemptsPrefix = "email-code-attempts:"
	cacheKeyMFAAttemptsPrefix       = "mfa-attempts:"
	// challengeConsumedMarker 原子替换已消费的挑战内容：并发消费只有一个能读到原值。
	challengeConsumedMarker = "consumed"
)

const (
	// TOTP 锁定从 60 秒起步按失败次数翻倍，封顶 15 分钟；与登录失败退避各自独立计数。
	mfaLockBase = 60 * time.Second
	mfaLockCap  = 15 * time.Minute
	// 尝试计数 TTL 必须长于最长封顶锁定时长，成功的校验会立即删除。
	mfaAttemptsTTL = time.Hour
)

var ()

// Challenge 是预认证令牌承载的内容；UserID 必须绑定，否则令牌泄漏就等于拿到别人的会话。
type Challenge struct {
	UserID  int64  `json:"user_id"`
	Channel string `json:"channel"`
	// SetupSecret 只在绑定流程的短命令牌里存在，确认后随令牌一起消失。
	SetupSecret string `json:"setup_secret,omitempty"`
}

// TwoFactor 是「要不要过第二道门」的唯一判定入口，登录、绑定、自助开关三处共用。
type TwoFactor struct {
	db       *store.DB
	cache    func() cache.Cache
	settings *servicesettings.SettingsManager
	logger   *slog.Logger
}

type TwoFactorDeps struct {
	DB *store.DB
	// Cache 用函数以跟随运行期热切换的缓存后端（cache.driver），拿在手里的实例会变旧。
	Cache    func() cache.Cache
	Settings *servicesettings.SettingsManager
	Logger   *slog.Logger
}

func NewTwoFactor(d TwoFactorDeps) *TwoFactor {
	return &TwoFactor{
		db:       d.DB,
		cache:    d.Cache,
		settings: d.Settings,
		logger:   d.Logger,
	}
}

// Mode 读不到配置就报错，不能默认成 none：那等于把二次认证静默关掉。
func (t *TwoFactor) Mode(ctx context.Context) (string, error) {
	cfg := t.settings.Snapshot()
	if cfg == nil {
		return "", fmt.Errorf("%w: 设置快照不可用", faults.ErrTwoFAUnavailable)
	}
	mode := cfg.TwoFactor.Mode
	switch mode {
	case config.TwoFactorModeNone, config.TwoFactorModeMFA, config.TwoFactorModeEmail:
		return mode, nil
	}
	return "", fmt.Errorf("%w: 二次认证模式非法: %q", faults.ErrTwoFAUnavailable, mode)
}

// EmailCodeTTL 读当前生效的邮件验证码有效期；快照不可用或取值越界必须报错，不能悄悄换成默认时长。
func (t *TwoFactor) EmailCodeTTL(ctx context.Context) (time.Duration, error) {
	cfg := t.settings.Snapshot()
	if cfg == nil {
		return 0, fmt.Errorf("%w: 设置快照不可用", faults.ErrTwoFAUnavailable)
	}
	seconds := cfg.TwoFactor.EmailCodeTTLSeconds
	if seconds < config.MinEmailCodeTTLSeconds || seconds > config.MaxEmailCodeTTLSeconds {
		return 0, fmt.Errorf("%w: 邮件验证码有效期非法: %d 秒（应在 %d..%d 之间）",
			faults.ErrTwoFAUnavailable, seconds, config.MinEmailCodeTTLSeconds, config.MaxEmailCodeTTLSeconds)
	}
	return time.Duration(seconds) * time.Second, nil
}

// Required 判断用户这次登录要不要过二次认证：管理员策略优先于全局模式；邮件通道缺邮箱返回 faults.ErrEmailMissing，不能回退成跳过二次认证。
func (t *TwoFactor) Required(ctx context.Context, u *domain.User) (string, bool, error) {
	policy, err := twoFAPolicyOf(u)
	if err != nil {
		return "", false, err
	}
	switch policy {
	case TwoFactorPolicyDisabled:
		return "", false, nil
	case TwoFactorPolicyMFA:
		return mfaChannelOf(u), true, nil
	case TwoFactorPolicyEmail:
		if strings.TrimSpace(u.Email) == "" {
			return "", false, faults.ErrEmailMissing
		}
		return TwoFactorChannelEmail, true, nil
	}

	mode, err := t.Mode(ctx)
	if err != nil {
		return "", false, err
	}
	if mode == config.TwoFactorModeNone {
		return "", false, nil
	}
	switch mode {
	case config.TwoFactorModeMFA:
		return mfaChannelOf(u), true, nil
	case config.TwoFactorModeEmail:
		if strings.TrimSpace(u.Email) == "" {
			return "", false, faults.ErrEmailMissing
		}
		return TwoFactorChannelEmail, true, nil
	}
	return "", false, fmt.Errorf("%w: 二次认证模式非法: %q", faults.ErrTwoFAUnavailable, mode)
}

func mfaChannelOf(u *domain.User) string {
	if u.MFASecret == "" {
		return TwoFactorChannelSetup
	}
	return TwoFactorChannelMFA
}

// twoFAPolicyOf 非法策略必须报错：当成「未指定」会让管理员的强制要求悄悄失效。
func twoFAPolicyOf(u *domain.User) (string, error) {
	switch u.TwoFAPolicy {
	case TwoFactorPolicyUnset, TwoFactorPolicyMFA, TwoFactorPolicyEmail, TwoFactorPolicyDisabled:
		return u.TwoFAPolicy, nil
	}
	return "", fmt.Errorf("%w: 二次认证策略非法: %q", faults.ErrTwoFAUnavailable, u.TwoFAPolicy)
}

func (t *TwoFactor) IssueSignInChallenge(ctx context.Context, userID int64, channel string) (string, error) {
	return t.issueChallenge(ctx, userID, channel)
}

func (t *TwoFactor) issueChallenge(ctx context.Context, userID int64, channel string) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	c := Challenge{UserID: userID, Channel: channel}
	if err := t.storeChallenge(ctx, token, c); err != nil {
		return "", err
	}
	return token, nil
}

// AttachSetupSecret 把待绑定密钥挂到绑定令牌上。
func (t *TwoFactor) AttachSetupSecret(ctx context.Context, token, setupSecret string) error {
	c, ok, err := t.readChallenge(ctx, token)
	if err != nil {
		return err
	}
	if !ok {
		return faults.ErrChallengeInvalid
	}
	c.SetupSecret = setupSecret
	return t.storeChallenge(ctx, token, c)
}

// ConsumeChallenge 消费预认证令牌；用原子读改写把内容替换成已消费标记，并发请求只有一个能拿到原 challenge。
func (t *TwoFactor) ConsumeChallenge(ctx context.Context, token string) (Challenge, error) {
	if token == "" {
		return Challenge{}, faults.ErrChallengeInvalid
	}
	if t.backend() == nil {
		return Challenge{}, fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	var c Challenge
	err := t.backend().Update(ctx, cacheKeyChallengePrefix+token,
		func(old []byte, ok bool) ([]byte, time.Duration, error) {
			if !ok || string(old) == challengeConsumedMarker {
				return nil, 0, faults.ErrChallengeInvalid
			}
			if err := json.Unmarshal(old, &c); err != nil {
				return nil, 0, fmt.Errorf("%w: 预认证令牌内容损坏: %w", faults.ErrTwoFAUnavailable, err)
			}
			return []byte(challengeConsumedMarker), challengeTTL, nil
		})
	if err != nil {
		if errors.Is(err, faults.ErrChallengeInvalid) {
			return Challenge{}, faults.ErrChallengeInvalid
		}
		if errors.Is(err, faults.ErrTwoFAUnavailable) {
			return Challenge{}, err
		}
		return Challenge{}, fmt.Errorf("%w: 消费预认证令牌: %w", faults.ErrTwoFAUnavailable, err)
	}
	return c, nil
}

func (t *TwoFactor) backend() cache.Cache {
	if t.cache == nil {
		return nil
	}
	return t.cache()
}

func (t *TwoFactor) storeChallenge(ctx context.Context, token string, c Challenge) error {
	if t.backend() == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("序列化二次认证挑战: %w", err)
	}
	if err := t.backend().Set(ctx, cacheKeyChallengePrefix+token, raw, challengeTTL); err != nil {
		return fmt.Errorf("%w: 写入预认证令牌: %w", faults.ErrTwoFAUnavailable, err)
	}
	return nil
}

func (t *TwoFactor) readChallenge(ctx context.Context, token string) (Challenge, bool, error) {
	if t.cache == nil {
		return Challenge{}, false, fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	if token == "" {
		return Challenge{}, false, faults.ErrChallengeInvalid
	}
	raw, ok, err := t.backend().Get(ctx, cacheKeyChallengePrefix+token)
	if err != nil {
		return Challenge{}, false, fmt.Errorf("%w: 读预认证令牌: %w", faults.ErrTwoFAUnavailable, err)
	}
	if !ok || string(raw) == challengeConsumedMarker {
		return Challenge{}, false, nil
	}
	var c Challenge
	if err := json.Unmarshal(raw, &c); err != nil {
		return Challenge{}, false, fmt.Errorf("%w: 预认证令牌内容损坏: %w", faults.ErrTwoFAUnavailable, err)
	}
	return c, true, nil
}

// IssueEmailCode 发送失败必须报错，不能对用户谎称已发送。
func (t *TwoFactor) IssueEmailCode(ctx context.Context, userID int64, to string) error {
	code, err := randomDigits(emailCodeDigits)
	if err != nil {
		return err
	}
	if t.backend() == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	ttl, err := t.EmailCodeTTL(ctx)
	if err != nil {
		return err
	}
	if err := t.backend().Set(ctx, cacheKeyEmailCodePrefix+strconv.FormatInt(userID, 10),
		[]byte(code), ttl); err != nil {
		return fmt.Errorf("%w: 写入邮件验证码: %w", faults.ErrTwoFAUnavailable, err)
	}
	// 重新登录会拿到新码：旧的尝试次数不再有意义。
	if err := t.backend().Delete(ctx, cacheKeyEmailCodeAttemptsPrefix+strconv.FormatInt(userID, 10)); err != nil {
		return fmt.Errorf("%w: 清空验证码尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	return t.SendEmailCode(ctx, to, code)
}

func (t *TwoFactor) SendEmailCode(ctx context.Context, to, code string) error {
	mailCfg, err := t.mailConfig()
	if err != nil {
		return err
	}
	ttl, err := t.EmailCodeTTL(ctx)
	if err != nil {
		return err
	}
	subject := "登录验证码"
	body := fmt.Sprintf("您的登录验证码是：%s\n\n%s内有效。", code, ttlText(ttl))
	if err := mail.Send(ctx, mailCfg, to, subject, body); err != nil {
		return fmt.Errorf("发送验证码邮件失败: %w", err)
	}
	return nil
}

// ttlText 把有效期写成人能读懂的时长，避免邮件时长与实际配置不符。
func ttlText(ttl time.Duration) string {
	if ttl%time.Minute == 0 {
		return fmt.Sprintf("%d 分钟", int(ttl/time.Minute))
	}
	return fmt.Sprintf("%d 秒", int(ttl/time.Second))
}

// SendTestEmail 发不出去必须报错，否则管理员会误以为 SMTP 配置可用。
func (t *TwoFactor) SendTestEmail(ctx context.Context, to string) error {
	mailCfg, err := t.mailConfig()
	if err != nil {
		return err
	}
	subject := "SMTP 测试邮件"
	body := "这是一封来自 lc-base 的测试邮件。收到它说明 SMTP 配置可用。"
	if err := mail.Send(ctx, mailCfg, to, subject, body); err != nil {
		return fmt.Errorf("发送测试邮件失败: %w", err)
	}
	return nil
}

func (t *TwoFactor) mailConfig() (mail.Config, error) {
	cfg := t.settings.Snapshot()
	if cfg == nil {
		return mail.Config{}, fmt.Errorf("%w: 设置快照不可用", faults.ErrTwoFAUnavailable)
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

// VerifyEmailCode 错码返回 faults.ErrInvalidCode，次数耗尽返回 faults.ErrCodeExpired。
func (t *TwoFactor) VerifyEmailCode(ctx context.Context, userID int64, code string) error {
	if t.backend() == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	key := strconv.FormatInt(userID, 10)
	raw, ok, err := t.backend().Get(ctx, cacheKeyEmailCodePrefix+key)
	if err != nil {
		return fmt.Errorf("%w: 读邮件验证码: %w", faults.ErrTwoFAUnavailable, err)
	}
	if !ok {
		return faults.ErrCodeExpired
	}
	// 先原子占用一次尝试额度：并发请求各自拿到不同序号，超过上限的直接作废，不能同时比对。
	attempts, err := t.bumpEmailCodeAttempts(ctx, key)
	if err != nil {
		return err
	}
	if attempts > maxCodeAttempts {
		// 次数耗尽：连码一起作废，用户必须重新登录。
		if err := t.backend().Delete(ctx, cacheKeyEmailCodePrefix+key); err != nil {
			return fmt.Errorf("%w: 作废邮件验证码: %w", faults.ErrTwoFAUnavailable, err)
		}
		return faults.ErrCodeExpired
	}
	if subtle.ConstantTimeCompare(raw, []byte(strings.TrimSpace(code))) != 1 {
		return faults.ErrInvalidCode
	}
	if err := t.backend().Delete(ctx, cacheKeyEmailCodePrefix+key); err != nil {
		return fmt.Errorf("%w: 用掉邮件验证码: %w", faults.ErrTwoFAUnavailable, err)
	}
	if err := t.backend().Delete(ctx, cacheKeyEmailCodeAttemptsPrefix+key); err != nil {
		return fmt.Errorf("%w: 清空验证码尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	return nil
}

// bumpEmailCodeAttempts 原子累加验证码尝试次数并返回累加后的值。
func (t *TwoFactor) bumpEmailCodeAttempts(ctx context.Context, key string) (int, error) {
	ttl, err := t.EmailCodeTTL(ctx)
	if err != nil {
		return 0, err
	}
	attempts := 0
	err = t.backend().Update(ctx, cacheKeyEmailCodeAttemptsPrefix+key,
		func(old []byte, ok bool) ([]byte, time.Duration, error) {
			attempts = 0
			if ok {
				n, err := strconv.Atoi(string(old))
				if err != nil {
					// 计数坏了不该把人永久锁在门外，按 0 次处理并记日志；最多多试几次。
					if t.logger != nil {
						t.logger.Warn("验证码尝试次数读不出来，按 0 次处理", "err", err)
					}
				} else {
					attempts = n
				}
			}
			attempts++
			return []byte(strconv.Itoa(attempts)), ttl, nil
		})
	if err != nil {
		return 0, fmt.Errorf("%w: 记录验证码尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	return attempts, nil
}

func (t *TwoFactor) VerifyTOTPCode(ctx context.Context, secretValue, code string) (bool, error) {
	return totp.Validate(secretValue, code, time.Now())
}

// VerifyUserTOTP 校验用户的 TOTP 验证码。
//
// 失败次数单独计数并退避锁定，成功后清零；不能计入登录失败退避（口令已经对了）。
func (t *TwoFactor) VerifyUserTOTP(ctx context.Context, userID int64, code string) error {
	if err := t.checkMFALocked(ctx, userID); err != nil {
		return err
	}
	secret, err := t.LoadMFASecret(ctx, userID)
	if err != nil {
		if errors.Is(err, faults.ErrNotBound) {
			return faults.ErrInvalidCode
		}
		return err
	}
	ok, err := t.VerifyTOTPCode(ctx, secret, code)
	if err != nil {
		return err
	}
	if !ok {
		if err := t.recordMFAAttempt(ctx, userID); err != nil {
			return err
		}
		return faults.ErrInvalidCode
	}
	if err := t.resetMFAAttempts(ctx, userID); err != nil {
		return err
	}
	return nil
}

type mfaAttemptState struct {
	Failures    int   `json:"failures"`
	LockedUntil int64 `json:"locked_until"`
}

func mfaAttemptsKey(userID int64) string {
	return cacheKeyMFAAttemptsPrefix + strconv.FormatInt(userID, 10)
}

func (t *TwoFactor) checkMFALocked(ctx context.Context, userID int64) error {
	if t.backend() == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	raw, ok, err := t.backend().Get(ctx, mfaAttemptsKey(userID))
	if err != nil {
		return fmt.Errorf("%w: 读二次认证尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	if !ok {
		return nil
	}
	state := t.parseMFAAttempts(raw)
	if state.LockedUntil > time.Now().Unix() {
		return faults.ErrCodeExpired
	}
	return nil
}

func (t *TwoFactor) recordMFAAttempt(ctx context.Context, userID int64) error {
	if t.backend() == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	err := t.backend().Update(ctx, mfaAttemptsKey(userID),
		func(old []byte, ok bool) ([]byte, time.Duration, error) {
			state := mfaAttemptState{}
			if ok {
				state = t.parseMFAAttempts(old)
			}
			state.Failures++
			if state.Failures >= maxCodeAttempts {
				state.LockedUntil = time.Now().Add(mfaBackoff(state.Failures)).Unix()
			}
			raw, err := json.Marshal(state)
			if err != nil {
				return nil, 0, fmt.Errorf("%w: 序列化二次认证尝试次数: %w", faults.ErrTwoFAUnavailable, err)
			}
			return raw, mfaAttemptsTTL, nil
		})
	if err != nil {
		return fmt.Errorf("%w: 记录二次认证尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	return nil
}

func (t *TwoFactor) resetMFAAttempts(ctx context.Context, userID int64) error {
	if t.backend() == nil {
		return fmt.Errorf("%w: 缓存不可用", faults.ErrTwoFAUnavailable)
	}
	if err := t.backend().Delete(ctx, mfaAttemptsKey(userID)); err != nil {
		return fmt.Errorf("%w: 清空二次认证尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	return nil
}

// parseMFAAttempts 解析失败计数；存坏了按 0 次处理并记日志。
func (t *TwoFactor) parseMFAAttempts(raw []byte) mfaAttemptState {
	var state mfaAttemptState
	if err := json.Unmarshal(raw, &state); err != nil {
		if t.logger != nil {
			t.logger.Warn("二次认证尝试次数读不出来，按 0 次处理", "err", err)
		}
		return mfaAttemptState{}
	}
	return state
}

func mfaBackoff(failures int) time.Duration {
	d := mfaLockBase
	for i := maxCodeAttempts; i < failures; i++ {
		d *= 2
		if d >= mfaLockCap {
			return mfaLockCap
		}
	}
	return d
}

// BindTOTP 密钥密文落库，库被读走也拿不到可直接用的 TOTP 密钥。
func (t *TwoFactor) BindTOTP(ctx context.Context, userID int64, secretValue string) error {
	if secretValue == "" {
		return faults.ErrNotBound
	}
	key := t.settings.SecretsKey()
	if key == nil {
		return fmt.Errorf("%w: 配置密钥未就绪，无法加密认证器密钥", faults.ErrTwoFAUnavailable)
	}
	sealed, err := key.Encrypt(mfaSecretAAD(userID), secretValue)
	if err != nil {
		return fmt.Errorf("%w: 加密认证器密钥: %w", faults.ErrTwoFAUnavailable, err)
	}
	if err := t.db.SetUserMFASecret(ctx, userID, sealed, nil); err != nil {
		return err
	}
	return nil
}

// LoadMFASecret 密钥缺失或解不开都必须报错，不能当成验证通过。
func (t *TwoFactor) LoadMFASecret(ctx context.Context, userID int64) (string, error) {
	u, err := t.db.UserByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if u.MFASecret == "" {
		return "", faults.ErrNotBound
	}
	key := t.settings.SecretsKey()
	if key == nil {
		return "", fmt.Errorf("%w: 配置密钥未就绪，无法解密认证器密钥", faults.ErrTwoFAUnavailable)
	}
	plain, err := key.Decrypt(mfaSecretAAD(userID), u.MFASecret)
	if err != nil {
		return "", fmt.Errorf("%w: 解密认证器密钥失败: %w", faults.ErrTwoFAUnavailable, err)
	}
	return plain, nil
}

// CountUsersWithoutEmail 供设置页提醒管理员：邮件模式下没有邮箱的用户登不进来。
func (t *TwoFactor) CountUsersWithoutEmail(ctx context.Context) (int, error) {
	return t.db.CountUsersWithoutEmail(ctx)
}

// mfaSecretAAD 绑定用户 id，使密钥搬不到别人账号上。
func mfaSecretAAD(userID int64) string {
	return "user-mfa:" + strconv.FormatInt(userID, 10)
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成随机令牌: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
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

// PeekChallenge 只读不消费，绑定流程用它确认令牌的通道。
func (t *TwoFactor) PeekChallenge(ctx context.Context, token string) (Challenge, bool, error) {
	return t.readChallenge(ctx, token)
}

func (t *TwoFactor) Username(ctx context.Context, userID int64) (string, error) {
	u, err := t.db.UserByID(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("读用户 %d: %w", userID, err)
	}
	return u.Username, nil
}

func (t *TwoFactor) User(ctx context.Context, userID int64) (*domain.User, error) {
	return t.db.UserByID(ctx, userID)
}
