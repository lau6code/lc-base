package setup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/mail"
	"github.com/lau6code/lc-base/apps/api/internal/secret"
	"github.com/lau6code/lc-base/apps/api/internal/service/configfile"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
	serviceuser "github.com/lau6code/lc-base/apps/api/internal/service/user"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// storageSettingKeys 是写存储配置进库的清单，漏一项会让运行期还拿着旧值。
var storageSettingKeys = []string{
	"storage.driver",
	"storage.local.root",
	"storage.s3.endpoint",
	"storage.s3.region",
	"storage.s3.bucket",
	"storage.s3.access_key",
	"storage.s3.secret_key",
	"storage.s3.path_style",
}

type configChange struct {
	// 注册过的设置项用设置项键，配置文件专有路径用 YAML 路径。
	key   string
	path  []string
	value any
	// nil = 配置文件专有路径（不在设置项体系里）。
	def *servicesettings.SettingDef
}

type settingRow struct {
	key   string
	value any
}

// 步骤顺序固定：校验令牌/public_url/管理员→合成并校验配置→换库→写 YAML→切缓存→事务提交→重建快照。
func (s *SetupService) Submit(ctx context.Context, in SetupInput) (SetupResult, error) {
	if s.db == nil || s.settings == nil {
		return SetupResult{}, fmt.Errorf("初始化向导未接线完整（缺数据库句柄或设置管理器）")
	}

	digest, err := s.validateSubmitRequest(ctx, in)
	if err != nil {
		return SetupResult{}, err
	}

	merged, ignored, err := s.mergeAndValidateConfig(in)
	if err != nil {
		return SetupResult{}, err
	}

	// 所有无副作用校验都通过后才派生并落盘配置密钥：失败请求不能污染未初始化实例。
	secretsKey, err := s.ensureSecretsKey(in.BootstrapToken)
	if err != nil {
		return SetupResult{}, err
	}
	s.settings.SetSecretsKey(secretsKey)

	cur := s.settings.Snapshot()
	if err := s.switchDatabaseIfNeeded(ctx, cur, merged); err != nil {
		return SetupResult{}, err
	}
	if err := writeMergedConfig(s.yamlPath, merged, secretsKey); err != nil {
		return SetupResult{}, err
	}
	if err := s.reloadCacheIfNeeded(cur, merged); err != nil {
		return SetupResult{}, err
	}

	adminUserID, err := s.commitWithStorage(ctx, in, digest, merged, secretsKey)
	if err != nil {
		return SetupResult{}, err
	}

	// 事务已提交但运行期配置仍是旧值，失败必须报出来，不能报假成功。
	if err := s.settings.SetBase(merged); err != nil {
		return SetupResult{}, fmt.Errorf("%w: %w", faults.ErrSetupConfigReloadFailed, err)
	}

	return SetupResult{
		Initialized:      true,
		AdminUsername:    strings.TrimSpace(in.AdminUsername),
		AdminUserID:      adminUserID,
		IgnoredEnvPinned: ignored,
		YAMLPath:         s.yamlPath,
		DatabaseDriver:   merged.Database.Driver,
		CacheDriver:      merged.Cache.Driver,
		StorageDriver:    merged.Storage.Driver,
		LDAPEnabled:      merged.LDAP.Enabled,
	}, nil
}

func (s *SetupService) validateSubmitRequest(ctx context.Context, in SetupInput) (string, error) {
	// 令牌校验排在「已初始化」判定之前：令牌不匹配必须报令牌不匹配（令牌是唯一凭证）。
	digest, err := s.checkBootstrapToken(ctx, in.BootstrapToken)
	if err != nil {
		return "", err
	}

	// setup 端点初始化后必须整体关闭：它们能连任意目标，留着就是长期探测面。
	initialized, err := s.isInitialized(ctx)
	if err != nil {
		return "", err
	}
	if initialized {
		return "", fmt.Errorf("%w：setup 端点在实例初始化后关闭", faults.ErrSetupAlreadyDone)
	}

	if err := validatePublicURL(in.PublicURL); err != nil {
		return "", fmt.Errorf("%w: %w", faults.ErrInvalidUserInput, err)
	}

	if err := ValidateAdminCredentials(
		in.AdminUsername, in.AdminPassword, in.AdminDisplayName, in.AdminEmail,
	); err != nil {
		return "", fmt.Errorf("%w: %w", faults.ErrInvalidUserInput, err)
	}
	return digest, nil
}

func (s *SetupService) mergeAndValidateConfig(in SetupInput) (*config.Config, []IgnoredEnvPinnedItem, error) {
	merged, ignored, err := s.mergeConfig(in)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", faults.ErrInvalidUserInput, err)
	}
	if err := config.Validate(merged); err != nil {
		return nil, nil, fmt.Errorf("%w: 合成后的配置不自洽: %w", faults.ErrInvalidUserInput, err)
	}
	if merged.Storage.Driver == "local" && merged.Storage.Local.Root == "" {
		// config.Validate 不管这条，但空根目录会让 storage.New 失败、实例起不来。
		return nil, nil, fmt.Errorf("%w: storage.local.root 不能为空", faults.ErrInvalidUserInput)
	}
	return merged, ignored, nil
}

func (s *SetupService) switchDatabaseIfNeeded(ctx context.Context, cur, merged *config.Config) error {
	// 必须先切库再建管理员：标记落旧库会让实例变回未初始化、/setup 重新开放。
	curTarget := dbTarget(cur)
	newTarget := dbTarget(merged)
	if curTarget.Same(newTarget) {
		return nil
	}
	if err := s.db.SwitchTo(ctx, newTarget); err != nil {
		return fmt.Errorf("换库（%s → %s）: %w", curTarget.Driver, newTarget.Driver, err)
	}
	return nil
}

func writeMergedConfig(yamlPath string, merged *config.Config, secretsKey *secret.Key) error {
	// 复用唯一的配置文件写出实现：手拼 map 会多出结构体没有的键，严格模式解析会启动失败。
	if err := configfile.Export(yamlPath, merged, secretsKey); err != nil {
		return fmt.Errorf("写配置文件 %s: %w", yamlPath, err)
	}
	return nil
}

func (s *SetupService) reloadCacheIfNeeded(cur, merged *config.Config) error {
	// 搬不可丢的键（含口令加密私钥）在 ReloadCache 钩子里做，不在这里做。
	if !cur.Cache.ConnChanged(merged.Cache) {
		return nil
	}
	if s.reloadCache == nil {
		return fmt.Errorf("缓存后端要切换，但缓存热切换钩子未接线")
	}
	if err := s.reloadCache(merged); err != nil {
		return fmt.Errorf("切换缓存后端: %w", err)
	}
	return nil
}

func (s *SetupService) commitWithStorage(
	ctx context.Context, in SetupInput, digest string, merged *config.Config, secretsKey *secret.Key,
) (int64, error) {
	// 管理员、角色、初始化标记、令牌摘要、存储配置五件事必须原子：建了管理员却没写标记 = 半初始化。
	var storageRows []settingRow
	if in.Storage != nil {
		var err error
		storageRows, err = storageSettingRows(merged, secretsKey)
		if err != nil {
			return 0, err
		}
	}
	return s.commitSetup(ctx, in, digest, storageRows)
}

// 首次初始化库里没有令牌，校验格式后返回摘要；重新初始化必须匹配，否则任何人都能重初始化运行中的实例。
func (s *SetupService) checkBootstrapToken(ctx context.Context, raw string) (string, error) {
	if err := checkBootstrapTokenFormat(raw); err != nil {
		return "", err
	}
	digest := bootstrapTokenDigest(raw)
	stored, err := s.db.GetSetting(ctx, servicesettings.SettingKeyBootstrapToken)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return digest, nil
		}
		// 表不存在 = 这个库一定没初始化过 → 当作首次初始化。
		if store.IsTableMissing(err) {
			return digest, nil
		}
		return "", fmt.Errorf("读引导令牌摘要: %w", err)
	}
	want, ok := stored.Value.(string)
	if !ok {
		return "", fmt.Errorf("引导令牌摘要不是字符串（实际 %T）", stored.Value)
	}
	if !sameBootstrapToken(want, digest) {
		return "", fmt.Errorf("%w：重新初始化必须用同一个引导令牌", faults.ErrBadBootstrapToken)
	}
	return digest, nil
}

// 起点是生效快照（env > 表 > 文件 > 默认值），不能把没提交的部分重置回默认。
func (s *SetupService) mergeConfig(in SetupInput) (*config.Config, []IgnoredEnvPinnedItem, error) {
	base := s.settings.Snapshot()
	cfg := *base
	ignored := []IgnoredEnvPinnedItem{}

	changes, err := collectConfigChanges(in)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", faults.ErrInvalidUserInput, err)
	}
	for _, ch := range changes {
		item, err := applyConfigChange(&cfg, ch)
		if err != nil {
			if errors.Is(err, faults.ErrInvalidUserInput) {
				return nil, nil, err
			}
			return nil, nil, fmt.Errorf("%w: %w", faults.ErrInvalidUserInput, err)
		}
		if item != nil {
			ignored = append(ignored, *item)
		}
	}
	return &cfg, ignored, nil
}

func collectConfigChanges(in SetupInput) ([]configChange, error) {
	changes := []configChange{{
		key:   "core.public_url",
		path:  []string{"core", "public_url"},
		value: strings.TrimSpace(in.PublicURL),
		def:   defPtr("core.public_url"),
	}}

	databaseChanges, err := collectDatabaseChanges(in.Database)
	if err != nil {
		return nil, err
	}
	changes = append(changes, databaseChanges...)

	cacheChanges, err := collectCacheChanges(in.Cache)
	if err != nil {
		return nil, err
	}
	changes = append(changes, cacheChanges...)

	storageChanges, err := collectStorageChanges(in.Storage)
	if err != nil {
		return nil, err
	}
	changes = append(changes, storageChanges...)

	changes = append(changes, collectLDAPChanges(in.LDAP)...)

	mailChanges, err := collectMailChanges(in.Mail)
	if err != nil {
		return nil, err
	}
	changes = append(changes, mailChanges...)
	return changes, nil
}

func collectDatabaseChanges(in *servicesegment.DatabaseInput) ([]configChange, error) {
	if in == nil {
		return nil, nil
	}
	changes := []configChange{}
	driver := strings.TrimSpace(in.Driver)
	switch driver {
	case "sqlite", "mysql", "postgres":
	default:
		return nil, fmt.Errorf("数据库驱动非法: %q（支持 sqlite|mysql|postgres）", driver)
	}
	changes = append(changes, configChange{
		key: "database.driver", path: []string{"database", "driver"}, value: driver,
		def: defPtr("database.driver"),
	})
	tablePrefix := strings.TrimSpace(in.TablePrefix)
	if err := store.ValidateTablePrefix(tablePrefix); err != nil {
		return nil, err
	}
	changes = append(changes, configChange{
		key: "database.table_prefix", path: []string{"database", "table_prefix"},
		value: tablePrefix,
	})
	// 用入参口令（nil 为空串）：不因当前生效值有口令而误判用户漏填了用户名。
	if err := targetFromInput(*in, inputPassword(in.Password)).Validate(); err != nil {
		return nil, err
	}
	if driver == "sqlite" {
		changes = append(changes, configChange{
			key: "database.sqlite_path", path: []string{"database", "sqlite_path"},
			value: strings.TrimSpace(in.SQLitePath),
		})
		return changes, nil
	}
	// 只有 database.password 是密文凭据，主机 / 端口 / 用户名 / 库名保持明文。
	for _, f := range []struct {
		key   string
		path  []string
		value string
	}{
		{"database.host", []string{"database", "host"}, strings.TrimSpace(in.Host)},
		{"database.port", []string{"database", "port"}, strings.TrimSpace(in.Port)},
		{"database.username", []string{"database", "username"}, strings.TrimSpace(in.Username)},
		{"database.name", []string{"database", "name"}, strings.TrimSpace(in.Name)},
		{"database.schema", []string{"database", "schema"}, strings.TrimSpace(in.Schema)},
		{"database.ssl_mode", []string{"database", "ssl_mode"}, strings.TrimSpace(in.SSLMode)},
	} {
		changes = append(changes, configChange{key: f.key, path: f.path, value: f.value})
	}
	if in.Password != nil {
		changes = append(changes, configChange{
			key: "database.password", path: []string{"database", "password"},
			value: *in.Password,
		})
	}
	return changes, nil
}

func collectCacheChanges(in *servicesegment.CacheInput) ([]configChange, error) {
	if in == nil {
		return nil, nil
	}
	changes := []configChange{}
	driver := strings.TrimSpace(in.Driver)
	switch driver {
	case "local", "redis":
	default:
		return nil, fmt.Errorf("缓存后端非法: %q（支持 local|redis）", driver)
	}
	changes = append(changes, configChange{
		key: "cache.driver", path: []string{"cache", "driver"}, value: driver,
		def: defPtr("cache.driver"),
	})
	if in.Local.MaxEntries != nil {
		changes = append(changes, configChange{
			key: "cache.local.max_entries", path: []string{"cache", "local", "max_entries"},
			value: *in.Local.MaxEntries, def: defPtr("cache.local.max_entries"),
		})
	}
	if driver != "redis" {
		return changes, nil
	}
	// db 必填无默认 0：共享 Redis 上 db 0 常被别的应用占用。
	if in.Redis.DB == nil {
		return nil, fmt.Errorf("选了 redis 就必须填 cache.redis.db（没有默认 0）")
	}
	host, port, err := servicesegment.RedisHostPort(in.Redis)
	if err != nil {
		return nil, err
	}
	changes = append(changes,
		configChange{
			key: "cache.redis.host", path: []string{"cache", "redis", "host"},
			value: host, def: defPtr("cache.redis.host"),
		},
		configChange{
			key: "cache.redis.port", path: []string{"cache", "redis", "port"},
			value: port, def: defPtr("cache.redis.port"),
		},
		configChange{
			key: "cache.redis.db", path: []string{"cache", "redis", "db"},
			value: *in.Redis.DB, def: defPtr("cache.redis.db"),
		},
		configChange{
			key: "cache.redis.prefix", path: []string{"cache", "redis", "prefix"},
			value: in.Redis.Prefix, def: defPtr("cache.redis.prefix"),
		},
	)
	if in.Redis.Password != nil {
		changes = append(changes, configChange{
			key: "cache.redis.password", path: []string{"cache", "redis", "password"},
			value: *in.Redis.Password, def: defPtr("cache.redis.password"),
		})
	}
	return changes, nil
}

func collectStorageChanges(in *servicesegment.StorageInput) ([]configChange, error) {
	if in == nil {
		return nil, nil
	}
	driver := strings.TrimSpace(in.Driver)
	switch driver {
	case "local", "db", "s3":
	default:
		return nil, fmt.Errorf("存储后端非法: %q（支持 local|db|s3）", driver)
	}
	changes := []configChange{
		{
			key: "storage.driver", path: []string{"storage", "driver"}, value: driver,
			def: defPtr("storage.driver"),
		},
		{
			key: "storage.local.root", path: []string{"storage", "local", "root"},
			value: strings.TrimSpace(in.Local.Root), def: defPtr("storage.local.root"),
		},
		{
			key: "storage.s3.endpoint", path: []string{"storage", "s3", "endpoint"},
			value: strings.TrimSpace(in.S3.Endpoint), def: defPtr("storage.s3.endpoint"),
		},
		{
			key: "storage.s3.region", path: []string{"storage", "s3", "region"},
			value: strings.TrimSpace(in.S3.Region), def: defPtr("storage.s3.region"),
		},
		{
			key: "storage.s3.bucket", path: []string{"storage", "s3", "bucket"},
			value: strings.TrimSpace(in.S3.Bucket), def: defPtr("storage.s3.bucket"),
		},
		{
			key: "storage.s3.path_style", path: []string{"storage", "s3", "path_style"},
			value: in.S3.PathStyle, def: defPtr("storage.s3.path_style"),
		},
	}
	if in.S3.AccessKey != nil {
		changes = append(changes, configChange{
			key: "storage.s3.access_key", path: []string{"storage", "s3", "access_key"},
			value: *in.S3.AccessKey, def: defPtr("storage.s3.access_key"),
		})
	}
	if in.S3.SecretKey != nil {
		changes = append(changes, configChange{
			key: "storage.s3.secret_key", path: []string{"storage", "s3", "secret_key"},
			value: *in.S3.SecretKey, def: defPtr("storage.s3.secret_key"),
		})
	}
	return changes, nil
}

func collectMailChanges(in *servicesegment.MailInput) ([]configChange, error) {
	if in == nil {
		return nil, nil
	}
	cfg, err := mailConfigFromInput(*in, inputPassword(in.SMTPPassword))
	if err != nil {
		return nil, fmt.Errorf("邮件服务配置不合法: %w", err)
	}
	changes := []configChange{
		{
			key: "mail.smtp_host", path: []string{"mail", "smtp_host"}, value: cfg.Host,
			def: defPtr("mail.smtp_host"),
		},
		{
			key: "mail.smtp_port", path: []string{"mail", "smtp_port"}, value: cfg.Port,
			def: defPtr("mail.smtp_port"),
		},
		{
			key: "mail.smtp_username", path: []string{"mail", "smtp_username"}, value: cfg.Username,
			def: defPtr("mail.smtp_username"),
		},
		{
			key: "mail.smtp_security", path: []string{"mail", "smtp_security"}, value: cfg.Security,
			def: defPtr("mail.smtp_security"),
		},
		{
			key: "mail.from_address", path: []string{"mail", "from_address"}, value: cfg.FromAddress,
			def: defPtr("mail.from_address"),
		},
	}
	if in.SMTPPassword != nil {
		changes = append(changes, configChange{
			key: "mail.smtp_password", path: []string{"mail", "smtp_password"},
			value: *in.SMTPPassword, def: defPtr("mail.smtp_password"),
		})
	}
	return changes, nil
}

// 口令不参与结构校验。
func mailConfigFromInput(in servicesegment.MailInput, password string) (mail.Config, error) {
	host := strings.TrimSpace(in.SMTPHost)
	portText := strings.TrimSpace(in.SMTPPort)
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return mail.Config{}, fmt.Errorf("mail.smtp_port 必须是 1..65535 的整数（实际 %q）", portText)
	}
	cfg := mail.Config{
		Host:        host,
		Port:        port,
		Username:    strings.TrimSpace(in.SMTPUsername),
		Password:    password,
		Security:    strings.TrimSpace(in.SMTPSecurity),
		FromAddress: strings.TrimSpace(in.FromAddress),
	}
	if err := cfg.Validate(); err != nil {
		return mail.Config{}, err
	}
	return cfg, nil
}

func collectLDAPChanges(in *servicesegment.LDAPInput) []configChange {
	if in == nil {
		return nil
	}
	changes := []configChange{
		{
			key: "ldap.enabled", path: []string{"ldap", "enabled"}, value: in.Enabled,
			def: defPtr("ldap.enabled"),
		},
	}
	// 文本字段空串不抹掉已有值：env 启用 LDAP 而 URL 来自配置文件时，
	// 抹掉会让后续校验报「启用 LDAP 时 url 不能为空」卡死初始化。
	if v := strings.TrimSpace(in.URL); v != "" {
		changes = append(changes, configChange{
			key: "ldap.url", path: []string{"ldap", "url"}, value: v, def: defPtr("ldap.url"),
		})
	}
	if v := strings.TrimSpace(in.DC); v != "" {
		changes = append(changes, configChange{
			key: "ldap.dc", path: []string{"ldap", "dc"}, value: v, def: defPtr("ldap.dc"),
		})
	}
	if v := strings.TrimSpace(in.UserSegment); v != "" {
		changes = append(changes, configChange{
			key: "ldap.user_segment", path: []string{"ldap", "user_segment"}, value: v,
			def: defPtr("ldap.user_segment"),
		})
	}
	changes = append(changes,
		configChange{
			key: "ldap.start_tls", path: []string{"ldap", "start_tls"}, value: in.StartTLS,
			def: defPtr("ldap.start_tls"),
		},
		configChange{
			key: "ldap.allow_create", path: []string{"ldap", "allow_create"}, value: in.AllowCreate,
			def: defPtr("ldap.allow_create"),
		},
	)
	if in.TimeoutSec != nil {
		changes = append(changes, configChange{
			key: "ldap.timeout_sec", path: []string{"ldap", "timeout_sec"}, value: *in.TimeoutSec,
			def: defPtr("ldap.timeout_sec"),
		})
	}
	return changes
}

func defPtr(key string) *servicesettings.SettingDef {
	d, ok := servicesettings.DefByKey(key)
	if !ok {
		return nil
	}
	return &d
}

// 被 env 钉死的项不改（否则重启后 env 盖回去，出现翻转）；返回值非 nil 表示真的被盖掉了。
func applyConfigChange(cfg *config.Config, ch configChange) (*IgnoredEnvPinnedItem, error) {
	f, ok := config.FieldByYAMLPath(cfg, ch.path)
	if !ok {
		return nil, fmt.Errorf("配置路径 %v 不存在", ch.path)
	}
	effective := servicesettings.ReadFieldValue(f)
	if envVar, pinned := envPinnedPath(ch.path); pinned {
		if sameConfigValue(ch.def, ch.value, effective) {
			return nil, nil
		}
		return &IgnoredEnvPinnedItem{Key: ch.key, EnvVar: envVar}, nil
	}
	if ch.def != nil {
		if err := servicesettings.ValidateSettingValue(*ch.def, ch.value); err != nil {
			return nil, fmt.Errorf("%w: %w", faults.ErrInvalidUserInput, err)
		}
		if err := servicesettings.SetFieldValue(f, *ch.def, ch.value); err != nil {
			return nil, fmt.Errorf("设置项 %s: %w", ch.key, err)
		}
		return nil, nil
	}
	// 配置文件专有路径（database.host / database.password / database.sqlite_path 等）：只有字符串类型。
	sv, ok := ch.value.(string)
	if !ok {
		return nil, fmt.Errorf("配置路径 %v 只接受字符串", ch.path)
	}
	if f.Kind() != reflect.String {
		return nil, fmt.Errorf("配置路径 %v 不是字符串字段", ch.path)
	}
	f.SetString(sv)
	return nil, nil
}

func sameConfigValue(def *servicesettings.SettingDef, submitted, effective any) bool {
	if def != nil {
		return servicesettings.SameValue(*def, submitted, effective)
	}
	s, ok1 := submitted.(string)
	e, ok2 := effective.(string)
	return ok1 && ok2 && s == e
}

// 已有密钥文件必须与本次派生的一致：覆盖会让旧密文全部解不开，所以当场报错中止。
func (s *SetupService) ensureSecretsKey(bootstrapToken string) (*secret.Key, error) {
	if s.secretsKeyPath == "" {
		return nil, fmt.Errorf("初始化向导未接线配置密钥文件路径")
	}
	key, err := secret.DeriveKey(bootstrapToken)
	if err != nil {
		return nil, err
	}
	existing, err := secret.LoadKeyFile(s.secretsKeyPath)
	switch {
	case err == nil:
		if !existing.Equal(key) {
			return nil, fmt.Errorf(
				"配置密钥文件 %s 与本次引导令牌派生的密钥不一致；"+
					"覆盖它会让已写出的密文全部解不开，请清空数据目录重新初始化",
				s.secretsKeyPath)
		}
	case errors.Is(err, os.ErrNotExist):
		// 首次初始化：没有密钥文件是正常的。
	default:
		return nil, fmt.Errorf("读配置密钥文件 %s: %w", s.secretsKeyPath, err)
	}
	if err := secret.WriteKeyFile(s.secretsKeyPath, key); err != nil {
		return nil, err
	}
	return key, nil
}

// 跳过被 env 钉死的项（写进表也不管用）；密文项落库前用配置密钥加密。
func storageSettingRows(cfg *config.Config, key *secret.Key) ([]settingRow, error) {
	rows := []settingRow{}
	for _, key2 := range storageSettingKeys {
		def, ok := servicesettings.DefByKey(key2)
		if !ok {
			return nil, fmt.Errorf("存储设置项 %s 未注册", key2)
		}
		if _, pinned := envPinnedPath(def.YAMLPath); pinned {
			continue
		}
		norm, err := servicesettings.NormalizeValue(def, servicesettings.ReadSetting(cfg, def))
		if err != nil {
			return nil, fmt.Errorf("归一化存储设置项 %s: %w", key2, err)
		}
		sv, err := servicesettings.StorageValue(def, norm)
		if err != nil {
			return nil, err
		}
		if def.Secret {
			s, ok := sv.(string)
			if !ok {
				return nil, fmt.Errorf("密文项 %s 的值不是字符串（实际 %T）", key2, sv)
			}
			sealed, err := key.Encrypt(servicesettings.SettingAAD(key2), s)
			if err != nil {
				return nil, fmt.Errorf("加密存储设置项 %s: %w", key2, err)
			}
			sv = sealed
		}
		rows = append(rows, settingRow{key: key2, value: sv})
	}
	return rows, nil
}

func (s *SetupService) commitSetup(
	ctx context.Context, in SetupInput, digest string, storageRows []settingRow,
) (adminUserID int64, err error) {
	// 先算口令散列：不合规口令不该留半个账号，且 bcrypt 慢，不能占着事务连接。
	hash, err := serviceuser.HashPasswordFor("local", in.AdminPassword)
	if err != nil {
		return 0, err
	}
	// 在事务外查角色：sqlite 强制单连接，事务里再查询会争同一条连接。
	role, err := s.db.RoleByKey(ctx, serviceuser.AdminRoleKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, fmt.Errorf("内置 %s 角色不存在（迁移没跑？）", serviceuser.AdminRoleKey)
		}
		return 0, fmt.Errorf("查 %s 角色: %w", serviceuser.AdminRoleKey, err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("开启事务: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		// 不能忽略回滚错误：回滚失败说明连接状态异常。
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("回滚事务: %w", rbErr))
			adminUserID = 0
		}
	}()

	username := strings.TrimSpace(in.AdminUsername)
	displayName := strings.TrimSpace(in.AdminDisplayName)
	email := strings.TrimSpace(in.AdminEmail)

	// 走事务变体：建用户与写初始化标记必须同事务。
	userID, err := s.db.CreateUserTx(ctx, tx, username, hash, "local", displayName, email, nil)
	if err != nil {
		return 0, err
	}
	if err := s.db.SetUserRolesTx(ctx, tx, userID, []int64{role.ID}, nil); err != nil {
		return 0, fmt.Errorf("给用户 %d 赋 %s 角色: %w", userID, serviceuser.AdminRoleKey, err)
	}
	if err := tx.UpsertSetting(ctx, servicesettings.SettingKeyInitialized, true, nil); err != nil {
		return 0, err
	}
	if err := tx.UpsertSetting(ctx, servicesettings.SettingKeyBootstrapToken, digest, nil); err != nil {
		return 0, err
	}
	for _, row := range storageRows {
		if err := tx.UpsertSetting(ctx, row.key, row.value, nil); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交事务: %w", err)
	}
	committed = true
	return userID, nil
}

// 清掉初始化标记并删掉 source=local 的管理员；保留引导令牌摘要（否则谁都能重初始化），
// 不清业务数据（reset 是重新配置连接与账号，不是清库）。
func (s *SetupService) Reset(ctx context.Context) error {
	if s.db == nil {
		return fmt.Errorf("初始化向导未接线数据库句柄")
	}
	// 要删的账号在事务里查：判定与变更必须同源，否则中间插入的账号会漏删。
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			slog.Error("回滚 setup reset 事务失败", "err", rbErr)
		}
	}()

	ids, err := s.db.UserIDsByRoleAndSourceTx(ctx, tx, serviceuser.AdminRoleKey, "local")
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.db.DeleteUserTx(ctx, tx, id); err != nil {
			return fmt.Errorf("删除初始化时创建的管理员 %d: %w", id, err)
		}
	}
	if err := tx.DeleteSetting(ctx, servicesettings.SettingKeyInitialized); err != nil {
		// 行本来就不在，状态已经是未初始化。
		if !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("清初始化标记: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	committed = true
	return nil
}
