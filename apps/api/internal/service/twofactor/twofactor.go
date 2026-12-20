// Package twofactor 是二次认证：挑战下发、验证码校验与策略影响面；挑战码一次性有效且短时效。

package twofactor

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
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

// ConsumeChallenge 消费预认证令牌；令牌单次使用，读出来就删掉。
func (t *TwoFactor) ConsumeChallenge(ctx context.Context, token string) (Challenge, error) {
	c, ok, err := t.readChallenge(ctx, token)
	if err != nil {
		return Challenge{}, err
	}
	if !ok {
		return Challenge{}, faults.ErrChallengeInvalid
	}
	if err := t.backend().Delete(ctx, cacheKeyChallengePrefix+token); err != nil {
		// 删不掉就不能算已消费，否则同一个令牌能用两次。
		return Challenge{}, fmt.Errorf("%w: 删除预认证令牌: %w", faults.ErrTwoFAUnavailable, err)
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
	if !ok {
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
	attempts, err := t.emailCodeAttempts(ctx, key)
	if err != nil {
		return err
	}
	if attempts >= maxCodeAttempts {
		// 次数耗尽：连码一起作废，用户必须重新登录。
		if err := t.backend().Delete(ctx, cacheKeyEmailCodePrefix+key); err != nil {
			return fmt.Errorf("%w: 作废邮件验证码: %w", faults.ErrTwoFAUnavailable, err)
		}
		return faults.ErrCodeExpired
	}
	if subtle.ConstantTimeCompare(raw, []byte(strings.TrimSpace(code))) != 1 {
		if err := t.recordEmailCodeFailure(ctx, key); err != nil {
			return err
		}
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

func (t *TwoFactor) emailCodeAttempts(ctx context.Context, key string) (int, error) {
	raw, ok, err := t.backend().Get(ctx, cacheKeyEmailCodeAttemptsPrefix+key)
	if err != nil {
		return 0, fmt.Errorf("%w: 读验证码尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	if !ok {
		return 0, nil
	}
	n, err := strconv.Atoi(string(raw))
	if err != nil {
		// 计数坏了不该把人永久锁在门外，按 0 次处理并记日志；最多多试几次。
		t.logger.Warn("验证码尝试次数读不出来，按 0 次处理", "err", err)
		return 0, nil
	}
	return n, nil
}

func (t *TwoFactor) recordEmailCodeFailure(ctx context.Context, key string) error {
	attempts, err := t.emailCodeAttempts(ctx, key)
	if err != nil {
		return err
	}
	attempts++
	ttl, err := t.EmailCodeTTL(ctx)
	if err != nil {
		return err
	}
	if err := t.backend().Set(ctx, cacheKeyEmailCodeAttemptsPrefix+key,
		[]byte(strconv.Itoa(attempts)), ttl); err != nil {
		return fmt.Errorf("%w: 记录验证码尝试次数: %w", faults.ErrTwoFAUnavailable, err)
	}
	return nil
}

func (t *TwoFactor) VerifyTOTPCode(ctx context.Context, secretValue, code string) (bool, error) {
	return totp.Validate(secretValue, code, time.Now())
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
