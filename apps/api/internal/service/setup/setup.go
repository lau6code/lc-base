// Package setup 是初始化向导：配置收集、连通性探测与提交；建管理员、写配置文件、写存储配置必须原子，完成后 setup 端点关闭。

package setup

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/ldap"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// 初始化向导的错误哨兵；HTTP 层用 errors.Is 把它们映射成状态码（409 / 401 / 500）。
var (

	// 半套凭据是参数不合法（带 faults.ErrInvalidProbeInput），不是探测失败。
	errS3CredentialPair = fmt.Errorf("%w: access_key 与 secret_key 必须成对提供",
		faults.ErrInvalidProbeInput)
)

const (
	// 下限防穷举，上限防把整份配置塞进令牌字段。
	minBootstrapTokenLen = 16
	maxBootstrapTokenLen = 128
)

type SetupDeps struct {
	DB       *store.DB
	Settings *servicesettings.SettingsManager
	// 不从 servicesettings.SettingsManager 取：向导的配置文件路径与设置页的可能不是同一个。
	YAMLPath string
	// 初始化时由引导令牌派生并落盘，之后启动只读该文件。
	SecretsKeyPath string
	// 搬不可丢的键（含口令加密私钥）在钩子里做，漏搬会导致重启后 kid 变化、全体登录失败；为 nil 且需要切缓存时报错。
	ReloadCache func(cfg *config.Config) error
	// 为 nil 用真实 ldap.Client；测试注入假实现。
	LDPAuthenticator func(cfg ldap.Config) ldap.Authenticator
}

type SetupService struct {
	db                *store.DB
	settings          *servicesettings.SettingsManager
	yamlPath          string
	secretsKeyPath    string
	reloadCache       func(cfg *config.Config) error
	ldapAuthenticator func(ldap.Config) ldap.Authenticator
}

func NewSetupService(d SetupDeps) *SetupService {
	return &SetupService{
		db:                d.DB,
		settings:          d.Settings,
		yamlPath:          d.YAMLPath,
		secretsKeyPath:    d.SecretsKeyPath,
		reloadCache:       d.ReloadCache,
		ldapAuthenticator: d.LDPAuthenticator,
	}
}

type EnvPinnedItem struct {
	Key    string `json:"key"`
	EnvVar string `json:"env_var"`
	// 密文项不给值：/setup/status 是公开端点，放进响应等于泄密。
	Value any `json:"value,omitempty"`
}

// 只在真的被盖掉（填了且与生效值不同）时才出现。
type IgnoredEnvPinnedItem struct {
	Key    string `json:"key"`
	EnvVar string `json:"env_var"`
}

type SetupStatus struct {
	Initialized           bool   `json:"initialized"`
	SetupAvailable        bool   `json:"setup_available"`
	RequireBootstrapToken bool   `json:"require_bootstrap_token"`
	DatabaseDriver        string `json:"database_driver"`
	// 取值：database / cache / storage / ldap / mail / admin。
	StepsCompleted []string        `json:"steps_completed"`
	EnvPinned      []EnvPinnedItem `json:"env_pinned"`
	PublicURL      string          `json:"public_url"`
	StorageDriver  string          `json:"storage_driver"`
	CacheDriver    string          `json:"cache_driver"`
	CacheRedisDB   *int            `json:"cache_redis_db"`
}

type SetupInput struct {
	BootstrapToken   string
	PublicURL        string
	AdminUsername    string
	AdminDisplayName string
	AdminEmail       string
	// 明文口令；信封解密在 HTTP 层做，service 层不碰信封。
	AdminPassword string
	// nil = 向导没碰这一段；「没问」与「显式关掉」必须分得开，否则跑一次向导会悄悄关掉 LDAP。
	Database *servicesegment.DatabaseInput
	Cache    *servicesegment.CacheInput
	Storage  *servicesegment.StorageInput
	LDAP     *servicesegment.LDAPInput
	Mail     *servicesegment.MailInput
}

// nil = 没填，回退当前生效值（env 口令已在快照里，拿空口令连必认证失败）。
// s.settings 为 nil（单测未装设置管理器）时按空串处理。
func (s *SetupService) effectiveCredential(given *string, current func(*config.Config) string) string {
	if given != nil {
		return *given
	}
	if s.settings == nil {
		return ""
	}
	cfg := s.settings.Snapshot()
	if cfg == nil {
		return ""
	}
	return current(cfg)
}

func (s *SetupService) databasePassword(in servicesegment.DatabaseInput) string {
	return s.effectiveCredential(in.Password, func(c *config.Config) string {
		return c.Database.Password
	})
}

func (s *SetupService) redisPassword(in servicesegment.CacheRedisInput) string {
	return s.effectiveCredential(in.Password, func(c *config.Config) string {
		return c.Cache.Redis.Password
	})
}

// 回退生效值后若只剩一个就点名报错：拿半套凭据试连只会得到看不懂的「认证失败」。
func (s *SetupService) s3Credentials(in servicesegment.StorageS3Input) (string, string, error) {
	accessKey := s.effectiveCredential(in.AccessKey, func(c *config.Config) string {
		return c.Storage.S3.AccessKey
	})
	secretKey := s.effectiveCredential(in.SecretKey, func(c *config.Config) string {
		return c.Storage.S3.SecretKey
	})
	if (accessKey == "") != (secretKey == "") {
		return "", "", fmt.Errorf("%w（当前 access_key=%v、secret_key=%v）",
			errS3CredentialPair, accessKey != "", secretKey != "")
	}
	return accessKey, secretKey, nil
}

type SetupResult struct {
	Initialized      bool                   `json:"initialized"`
	AdminUsername    string                 `json:"admin_username"`
	AdminUserID      int64                  `json:"admin_user_id"`
	IgnoredEnvPinned []IgnoredEnvPinnedItem `json:"ignored_env_pinned"`
	YAMLPath         string                 `json:"yaml_path"`
	DatabaseDriver   string                 `json:"database_driver"`
	CacheDriver      string                 `json:"cache_driver"`
	StorageDriver    string                 `json:"storage_driver"`
	LDAPEnabled      bool                   `json:"ldap_enabled"`
}

// 公开端点（GET /setup/status）：返回内容里不能有密文。
func (s *SetupService) Status(ctx context.Context) (*SetupStatus, error) {
	if s.settings == nil {
		return nil, fmt.Errorf("初始化向导未接线设置管理器")
	}
	initialized, err := s.isInitialized(ctx)
	if err != nil {
		return nil, err
	}
	cfg := s.settings.Snapshot()
	stepsCompleted, err := s.stepsCompleted(ctx, cfg)
	if err != nil {
		return nil, err
	}
	st := &SetupStatus{
		Initialized:           initialized,
		SetupAvailable:        !initialized,
		RequireBootstrapToken: !initialized,
		DatabaseDriver:        cfg.Database.Driver,
		PublicURL:             cfg.Core.PublicURL,
		StorageDriver:         cfg.Storage.Driver,
		CacheDriver:           cfg.Cache.Driver,
		EnvPinned:             envPinnedItems(cfg),
		StepsCompleted:        stepsCompleted,
	}
	if cfg.Cache.Driver == "redis" {
		db := cfg.Cache.Redis.DB
		st.CacheRedisDB = &db
	}
	return st, nil
}

// 判定口径是配置本身（admin 例外查库）：database 有路径/主机库名；cache local 或有地址；storage 根目录/db/桶名；
// ldap 未启用或有 URL；mail 全空或 host+发件人都填。
// 查库失败必须返回错误，不能当成「还没有管理员」静默漏掉步骤。
func (s *SetupService) stepsCompleted(ctx context.Context, cfg *config.Config) ([]string, error) {
	out := []string{}
	switch cfg.Database.Driver {
	case "sqlite":
		if cfg.Database.SQLitePath != "" {
			out = append(out, "database")
		}
	default:
		if cfg.Database.Host != "" && cfg.Database.Name != "" {
			out = append(out, "database")
		}
	}
	if cfg.Cache.Driver == "local" ||
		(cfg.Cache.Driver == "redis" && cfg.Cache.Redis.Host != "" && cfg.Cache.Redis.Port != 0) {
		out = append(out, "cache")
	}
	switch cfg.Storage.Driver {
	case "local":
		if cfg.Storage.Local.Root != "" {
			out = append(out, "storage")
		}
	case "db":
		out = append(out, "storage")
	case "s3":
		if cfg.Storage.S3.Bucket != "" {
			out = append(out, "storage")
		}
	}
	if !cfg.LDAP.Enabled || cfg.LDAP.URL != "" {
		out = append(out, "ldap")
	}
	if (cfg.Mail.SMTPHost == "" && cfg.Mail.FromAddress == "") ||
		(cfg.Mail.SMTPHost != "" && cfg.Mail.FromAddress != "") {
		out = append(out, "mail")
	}
	if s.db != nil {
		n, err := s.db.CountEnabledAdmins(ctx)
		if err != nil {
			// 表不存在 = 这个库一定没初始化过 → 还没有管理员，不是错误。
			if !store.IsTableMissing(err) {
				return nil, fmt.Errorf("统计启用的管理员数: %w", err)
			}
		} else if n > 0 {
			out = append(out, "admin")
		}
	}
	return out, nil
}

func envPinnedItems(cfg *config.Config) []EnvPinnedItem {
	out := []EnvPinnedItem{}
	for _, def := range servicesettings.AllSettingDefs() {
		varName, pinned := envPinnedPath(def.YAMLPath)
		if !pinned {
			continue
		}
		item := EnvPinnedItem{Key: def.Key, EnvVar: varName}
		// 密文项不给值。
		if !def.Secret {
			item.Value = servicesettings.ReadSetting(cfg, def)
		}
		out = append(out, item)
	}
	return out
}

// 表不存在 = 一定没初始化过，不是错误：目标库还没跑迁移时向导应继续把表建出来。
func (s *SetupService) isInitialized(ctx context.Context) (bool, error) {
	if s.db == nil {
		return false, fmt.Errorf("初始化向导未接线数据库句柄")
	}
	_, err := s.db.GetSetting(ctx, servicesettings.SettingKeyInitialized)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if store.IsTableMissing(err) {
			return false, nil
		}
		return false, fmt.Errorf("读初始化标记: %w", err)
	}
	return true, nil
}

func ValidateAdminCredentials(username, password, displayName, email string) error {
	u := strings.TrimSpace(username)
	if n := utf8.RuneCountInString(u); n < 3 || n > 64 {
		return fmt.Errorf("管理员用户名长度须为 3..64 个字符（实际 %d）", n)
	}
	if !adminUsernamePattern.MatchString(u) {
		return fmt.Errorf("管理员用户名只能由字母、数字、下划线、点、连字符组成，且首字符必须是字母或数字：%q", u)
	}
	d := strings.TrimSpace(displayName)
	if n := utf8.RuneCountInString(d); n < 1 || n > 64 {
		return fmt.Errorf("管理员显示名长度须为 1..64 个字符（实际 %d）", n)
	}
	if e := strings.TrimSpace(email); e != "" {
		if !strings.Contains(e, "@") {
			return fmt.Errorf("管理员邮箱格式非法（应含 @）：%q", e)
		}
		if strings.ContainsAny(e, " \t\r\n") {
			return fmt.Errorf("管理员邮箱不能含空白：%q", e)
		}
	}
	return servicesettings.ValidateNewPassword(password)
}

var adminUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// 口径同 config.Validate 的 core.public_url；先单独判一次是为了给出指名道姓的早期错误。
func validatePublicURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("公共访问 URL 必须是绝对 URL（http/https）：%q", raw)
	}
	return nil
}

// 引导令牌校验的唯一入口；首次无摘要只校验格式，重新初始化必须匹配，否则任何人都能重初始化跑着的实例。
func (s *SetupService) VerifyBootstrapToken(ctx context.Context, raw string) error {
	if s.db == nil {
		return fmt.Errorf("初始化向导未接线数据库句柄")
	}
	if err := checkBootstrapTokenFormat(raw); err != nil {
		return err
	}
	stored, err := s.db.GetSetting(ctx, servicesettings.SettingKeyBootstrapToken)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		// 表不存在 = 没初始化过 → 当作首次初始化。
		if store.IsTableMissing(err) {
			return nil
		}
		return fmt.Errorf("读引导令牌摘要: %w", err)
	}
	want, ok := stored.Value.(string)
	if !ok {
		return fmt.Errorf("引导令牌摘要不是字符串（实际 %T）", stored.Value)
	}
	if !sameBootstrapToken(want, bootstrapTokenDigest(raw)) {
		return fmt.Errorf("%w：引导令牌不匹配", faults.ErrBadBootstrapToken)
	}
	return nil
}

func bootstrapTokenDigest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// 按字节数判：令牌是随机 ASCII 串，字节数与字符数一致。
func checkBootstrapTokenFormat(raw string) error {
	if len(raw) < minBootstrapTokenLen || len(raw) > maxBootstrapTokenLen {
		return fmt.Errorf("%w（实际 %d 个字符，须为 %d..%d）",
			faults.ErrBadBootstrapTokenFormat, len(raw), minBootstrapTokenLen, maxBootstrapTokenLen)
	}
	return nil
}

// 常量时间比较：引导令牌是凭证，普通比较会泄漏前缀信息。
func sameBootstrapToken(stored, computed string) bool {
	return subtle.ConstantTimeCompare([]byte(stored), []byte(computed)) == 1
}

// 变量存在且非空才算钉死（`LC_X=` 与不写等价），变量名统一取自 config.EnvVarFor。
func envPinnedPath(path []string) (string, bool) {
	varName := config.EnvVarFor(path)
	if varName == "" {
		return "", false
	}
	raw, ok := os.LookupEnv(varName)
	if !ok || raw == "" {
		return "", false
	}
	return varName, true
}

func dbTarget(cfg *config.Config) store.Target {
	return store.Target{
		Driver:      cfg.Database.Driver,
		Params:      connParamsFromConfig(cfg),
		SQLitePath:  cfg.Database.SQLitePath,
		TablePrefix: cfg.Database.TablePrefix,
	}
}

// password 由调用方给：探测路径给生效值（没填时回退），提交路径给入参值（没填为空串）。
func targetFromInput(in servicesegment.DatabaseInput, password string) store.Target {
	return store.Target{
		Driver:      in.Driver,
		Params:      connParamsFromInput(in, password),
		SQLitePath:  in.SQLitePath,
		TablePrefix: in.TablePrefix,
	}
}

func connParamsFromConfig(cfg *config.Config) store.ConnParams {
	return store.ConnParams{
		Host:     cfg.Database.Host,
		Port:     cfg.Database.Port,
		Username: cfg.Database.Username,
		Password: cfg.Database.Password,
		Name:     cfg.Database.Name,
		Schema:   cfg.Database.Schema,
		SSLMode:  cfg.Database.SSLMode,
	}
}

func connParamsFromInput(in servicesegment.DatabaseInput, password string) store.ConnParams {
	return store.ConnParams{
		Host:     in.Host,
		Port:     in.Port,
		Username: in.Username,
		Password: password,
		Name:     in.Name,
		Schema:   in.Schema,
		SSLMode:  in.SSLMode,
	}
}

// 提交路径用：nil 返回空串，表示没填、不写这条配置。
func inputPassword(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
