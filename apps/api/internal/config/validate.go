package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// enumSet 是枚举型设置项的取值集合，判定与错误文案都从它生成。
type enumSet []string

func (e enumSet) contains(v string) bool {
	for _, x := range e {
		if x == v {
			return true
		}
	}
	return false
}

func (e enumSet) list() string {
	return strings.Join(e, "|")
}

var (
	sessionCookieSecureEnum = enumSet{"auto", "true", "false"}
	cacheDriverEnum         = enumSet{"local", "redis"}
	storageDriverEnum       = enumSet{"local", "db", "s3"}
	passwordModeEnum        = enumSet{"plaintext", "required"}
	logLevelEnum            = enumSet{"debug", "info", "warn", "warning", "error"}
	logOutputEnum           = enumSet{"console", "file", "both"}
	logRotateEnum           = enumSet{"daily", "size"}
	twoFactorModeEnum       = enumSet{TwoFactorModeNone, TwoFactorModeMFA, TwoFactorModeEmail}
	mailSecurityEnum        = enumSet{"none", "starttls", "tls"}
)

// Validate 校验配置并一次列全所有错误。
// 只管取值合法、必填齐全；取值范围由设置层的 SettingDef 负责。
func Validate(c *Config) error {
	var errs []error

	u, err := url.Parse(c.Core.PublicURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		errs = append(errs, fmt.Errorf("core.public_url 必须是绝对 URL（http/https）：%q", c.Core.PublicURL))
	}

	if strings.TrimSpace(c.Core.SystemTitle) == "" {
		errs = append(errs, fmt.Errorf("core.system_title 不能为空"))
	}

	if !sessionCookieSecureEnum.contains(c.Core.SessionCookieSecure) {
		errs = append(errs, fmt.Errorf("core.session_cookie_secure 非法: %q（支持 %s）",
			c.Core.SessionCookieSecure, sessionCookieSecureEnum.list()))
	}

	// 配置文件与 env 的值不经过设置层，必须在这里挡住；续签阈值必须严格小于有效期。
	if c.Core.JWTTTLSeconds < MinJWTTTLSeconds || c.Core.JWTTTLSeconds > MaxJWTTTLSeconds {
		errs = append(errs, fmt.Errorf("core.jwt_ttl_seconds 必须在 %d..%d 之间（实际 %d）",
			MinJWTTTLSeconds, MaxJWTTTLSeconds, c.Core.JWTTTLSeconds))
	}
	if c.Core.JWTRenewThresholdSeconds < MinJWTRenewThresholdSeconds ||
		c.Core.JWTRenewThresholdSeconds > MaxJWTRenewThresholdSeconds {
		errs = append(errs, fmt.Errorf("core.jwt_renew_threshold_seconds 必须在 %d..%d 之间（实际 %d）",
			MinJWTRenewThresholdSeconds, MaxJWTRenewThresholdSeconds, c.Core.JWTRenewThresholdSeconds))
	} else if c.Core.JWTRenewThresholdSeconds >= c.Core.JWTTTLSeconds {
		errs = append(errs, fmt.Errorf("core.jwt_renew_threshold_seconds（%d）必须小于 core.jwt_ttl_seconds（%d）",
			c.Core.JWTRenewThresholdSeconds, c.Core.JWTTTLSeconds))
	}

	// 配置文件与 env 的值不经过设置层，必须在这里挡住。
	if c.Core.MaxUploadBytes < MinUploadBytes || c.Core.MaxUploadBytes > MaxUploadBytes {
		errs = append(errs, fmt.Errorf("core.max_upload_bytes 必须在 %d..%d 之间（实际 %d）",
			MinUploadBytes, MaxUploadBytes, c.Core.MaxUploadBytes))
	}
	if c.Core.MaxJSONBodyBytes < MinJSONBodyBytes || c.Core.MaxJSONBodyBytes > MaxJSONBodyBytes {
		errs = append(errs, fmt.Errorf("core.max_json_body_bytes 必须在 %d..%d 之间（实际 %d）",
			MinJSONBodyBytes, MaxJSONBodyBytes, c.Core.MaxJSONBodyBytes))
	}

	errs = append(errs, validateServer(c)...)
	errs = append(errs, validateDatabase(c)...)

	if !cacheDriverEnum.contains(c.Cache.Driver) {
		errs = append(errs, fmt.Errorf("cache.driver 非法: %q（支持 %s）", c.Cache.Driver, cacheDriverEnum.list()))
	} else if c.Cache.Driver == "redis" {
		if c.Cache.Redis.Host == "" {
			errs = append(errs, fmt.Errorf("cache.driver=redis 时 cache.redis.host 必填"))
		}
		// go-redis 拿到非法端口只会报拨号失败，分不清是端口错还是 Redis 没开。
		if c.Cache.Redis.Port < 1 || c.Cache.Redis.Port > 65535 {
			errs = append(errs, fmt.Errorf("cache.driver=redis 时 cache.redis.port 必须是 1..65535 的整数（实际 %d）",
				c.Cache.Redis.Port))
		}
	}

	if !storageDriverEnum.contains(c.Storage.Driver) {
		errs = append(errs, fmt.Errorf("storage.driver 非法: %q（支持 %s）", c.Storage.Driver, storageDriverEnum.list()))
	} else if c.Storage.Driver == "s3" && c.Storage.S3.Bucket == "" {
		errs = append(errs, fmt.Errorf("storage.driver=s3 时 storage.s3.bucket 必填"))
	}

	if !passwordModeEnum.contains(c.Password.Mode) {
		errs = append(errs, fmt.Errorf("password_transport.mode 非法: %q（支持 %s）",
			c.Password.Mode, passwordModeEnum.list()))
	}

	if c.LDAP.Enabled {
		if c.LDAP.URL == "" {
			errs = append(errs, fmt.Errorf("ldap.enabled=true 时 ldap.url 必填"))
		}
		// 必须恰好一个 {0}，与 internal/ldap.BuildBindDN 的判定一致。
		if n := strings.Count(c.LDAP.UserSegment, "{0}"); n != 1 {
			errs = append(errs, fmt.Errorf("ldap.user_segment 必须且只能包含一个 {0} 占位符（实际 %d 个）", n))
		}
	}

	errs = append(errs, validateLogging(c)...)
	errs = append(errs, validateAudit(c)...)
	errs = append(errs, validateTwoFactor(c)...)
	errs = append(errs, validateMail(c)...)
	errs = append(errs, validateCachePool(c)...)
	errs = append(errs, validateOps(c)...)

	return errors.Join(errs...)
}

// validateOps 挡住 yaml/env 写进来的非法采集参数；设置页的值由 SettingDef 的 Min/Max 管。
func validateOps(c *Config) []error {
	var errs []error
	if c.Ops.MetricsIntervalSeconds < MinMetricsIntervalSeconds ||
		c.Ops.MetricsIntervalSeconds > MaxMetricsIntervalSeconds {
		errs = append(errs, fmt.Errorf("ops.metrics_interval_seconds 必须在 %d..%d 之间（实际 %d）",
			MinMetricsIntervalSeconds, MaxMetricsIntervalSeconds, c.Ops.MetricsIntervalSeconds))
	}
	if c.Ops.MetricsRetentionDays < MinMetricsRetentionDays ||
		c.Ops.MetricsRetentionDays > MaxMetricsRetentionDays {
		errs = append(errs, fmt.Errorf("ops.metrics_retention_days 必须在 %d..%d 之间（实际 %d）",
			MinMetricsRetentionDays, MaxMetricsRetentionDays, c.Ops.MetricsRetentionDays))
	}
	return errs
}

// 挡住 yaml/env 写进来的非法超时值；设置页的值由 SettingDef 的 Min/Max 管，两条路径共用这里的常量。
func validateServer(c *Config) []error {
	var errs []error
	if c.Server.ReadHeaderTimeoutSeconds < MinReadHeaderTimeoutSeconds ||
		c.Server.ReadHeaderTimeoutSeconds > MaxReadHeaderTimeoutSeconds {
		errs = append(errs, fmt.Errorf("server.read_header_timeout_seconds 必须在 %d..%d 之间（实际 %d）",
			MinReadHeaderTimeoutSeconds, MaxReadHeaderTimeoutSeconds, c.Server.ReadHeaderTimeoutSeconds))
	}
	if c.Server.IdleTimeoutSeconds < MinIdleTimeoutSeconds ||
		c.Server.IdleTimeoutSeconds > MaxIdleTimeoutSeconds {
		errs = append(errs, fmt.Errorf("server.idle_timeout_seconds 必须在 %d..%d 之间（实际 %d）",
			MinIdleTimeoutSeconds, MaxIdleTimeoutSeconds, c.Server.IdleTimeoutSeconds))
	}
	if c.Server.RequestTimeoutSeconds < MinRequestTimeoutSeconds ||
		c.Server.RequestTimeoutSeconds > MaxRequestTimeoutSeconds {
		errs = append(errs, fmt.Errorf("server.request_timeout_seconds 必须在 %d..%d 之间（实际 %d）",
			MinRequestTimeoutSeconds, MaxRequestTimeoutSeconds, c.Server.RequestTimeoutSeconds))
	}
	return errs
}

func validateDatabase(c *Config) []error {
	var errs []error
	if c.Database.QueryTimeoutSeconds < MinQueryTimeoutSeconds ||
		c.Database.QueryTimeoutSeconds > MaxQueryTimeoutSeconds {
		errs = append(errs, fmt.Errorf("database.query_timeout_seconds 必须在 %d..%d 之间（实际 %d）",
			MinQueryTimeoutSeconds, MaxQueryTimeoutSeconds, c.Database.QueryTimeoutSeconds))
	}
	if c.Database.TxTimeoutSeconds < MinTxTimeoutSeconds ||
		c.Database.TxTimeoutSeconds > MaxTxTimeoutSeconds {
		errs = append(errs, fmt.Errorf("database.tx_timeout_seconds 必须在 %d..%d 之间（实际 %d）",
			MinTxTimeoutSeconds, MaxTxTimeoutSeconds, c.Database.TxTimeoutSeconds))
	}
	if c.Database.MaxOpenConns < MinDatabaseMaxOpenConns ||
		c.Database.MaxOpenConns > MaxDatabaseMaxOpenConns {
		errs = append(errs, fmt.Errorf("database.max_open_conns 必须在 %d..%d 之间（实际 %d）",
			MinDatabaseMaxOpenConns, MaxDatabaseMaxOpenConns, c.Database.MaxOpenConns))
	}
	if c.Database.MaxIdleConns < MinDatabaseMaxIdleConns ||
		c.Database.MaxIdleConns > MaxDatabaseMaxIdleConns {
		errs = append(errs, fmt.Errorf("database.max_idle_conns 必须在 %d..%d 之间（实际 %d）",
			MinDatabaseMaxIdleConns, MaxDatabaseMaxIdleConns, c.Database.MaxIdleConns))
	} else if c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		errs = append(errs, fmt.Errorf("database.max_idle_conns（%d）不得大于 database.max_open_conns（%d）",
			c.Database.MaxIdleConns, c.Database.MaxOpenConns))
	}
	if c.Database.ConnMaxLifetimeSeconds < MinDatabaseConnMaxLifetimeSeconds ||
		c.Database.ConnMaxLifetimeSeconds > MaxDatabaseConnMaxLifetimeSeconds {
		errs = append(errs, fmt.Errorf("database.conn_max_lifetime_seconds 必须在 %d..%d 之间（实际 %d）",
			MinDatabaseConnMaxLifetimeSeconds, MaxDatabaseConnMaxLifetimeSeconds, c.Database.ConnMaxLifetimeSeconds))
	}
	if c.Database.ConnMaxIdleTimeSeconds < MinDatabaseConnMaxIdleTimeSeconds ||
		c.Database.ConnMaxIdleTimeSeconds > MaxDatabaseConnMaxIdleTimeSeconds {
		errs = append(errs, fmt.Errorf("database.conn_max_idle_time_seconds 必须在 %d..%d 之间（实际 %d）",
			MinDatabaseConnMaxIdleTimeSeconds, MaxDatabaseConnMaxIdleTimeSeconds, c.Database.ConnMaxIdleTimeSeconds))
	}
	if err := store.ValidateTablePrefix(c.Database.TablePrefix); err != nil {
		errs = append(errs, err)
	}
	return errs
}

// 校验 Redis 连接池参数；范围与跨字段规则和设置层共用同一份常量。
func validateCachePool(c *Config) []error {
	var errs []error
	r := c.Cache.Redis
	if r.PoolSize < MinRedisPoolSize || r.PoolSize > MaxRedisPoolSize {
		errs = append(errs, fmt.Errorf("cache.redis.pool_size 必须在 %d..%d 之间（实际 %d）",
			MinRedisPoolSize, MaxRedisPoolSize, r.PoolSize))
	}
	if r.MinIdleConns < MinRedisMinIdleConns || r.MinIdleConns > MaxRedisMinIdleConns {
		errs = append(errs, fmt.Errorf("cache.redis.min_idle_conns 必须在 %d..%d 之间（实际 %d）",
			MinRedisMinIdleConns, MaxRedisMinIdleConns, r.MinIdleConns))
	} else {
		if r.PoolSize > 0 && r.MinIdleConns > r.PoolSize {
			errs = append(errs, fmt.Errorf("cache.redis.min_idle_conns（%d）不得大于 cache.redis.pool_size（%d）",
				r.MinIdleConns, r.PoolSize))
		}
		if r.MaxActiveConns > 0 && r.MinIdleConns > r.MaxActiveConns {
			errs = append(errs, fmt.Errorf("cache.redis.min_idle_conns（%d）不得大于 cache.redis.max_active_conns（%d）",
				r.MinIdleConns, r.MaxActiveConns))
		}
	}
	if r.MaxActiveConns < MinRedisMaxActiveConns || r.MaxActiveConns > MaxRedisMaxActiveConns {
		errs = append(errs, fmt.Errorf("cache.redis.max_active_conns 必须在 %d..%d 之间（实际 %d）",
			MinRedisMaxActiveConns, MaxRedisMaxActiveConns, r.MaxActiveConns))
	}
	if r.PoolTimeoutSeconds < MinRedisPoolTimeoutSeconds || r.PoolTimeoutSeconds > MaxRedisPoolTimeoutSeconds {
		errs = append(errs, fmt.Errorf("cache.redis.pool_timeout_seconds 必须在 %d..%d 之间（实际 %d）",
			MinRedisPoolTimeoutSeconds, MaxRedisPoolTimeoutSeconds, r.PoolTimeoutSeconds))
	}
	if r.ConnMaxLifetimeSeconds < MinRedisConnMaxLifetimeSeconds ||
		r.ConnMaxLifetimeSeconds > MaxRedisConnMaxLifetimeSeconds {
		errs = append(errs, fmt.Errorf("cache.redis.conn_max_lifetime_seconds 必须在 %d..%d 之间（实际 %d）",
			MinRedisConnMaxLifetimeSeconds, MaxRedisConnMaxLifetimeSeconds, r.ConnMaxLifetimeSeconds))
	}
	if r.ConnMaxIdleTimeSeconds < MinRedisConnMaxIdleTimeSeconds ||
		r.ConnMaxIdleTimeSeconds > MaxRedisConnMaxIdleTimeSeconds {
		errs = append(errs, fmt.Errorf("cache.redis.conn_max_idle_time_seconds 必须在 %d..%d 之间（实际 %d）",
			MinRedisConnMaxIdleTimeSeconds, MaxRedisConnMaxIdleTimeSeconds, r.ConnMaxIdleTimeSeconds))
	}
	return errs
}

// 与设置层 twofactor.mode 的 Enum 口径一致。
func validateTwoFactor(c *Config) []error {
	var errs []error
	if !twoFactorModeEnum.contains(c.TwoFactor.Mode) {
		errs = append(errs, fmt.Errorf("twofactor.mode 非法: %q（支持 %s）",
			c.TwoFactor.Mode, twoFactorModeEnum.list()))
	}
	// 配置文件与 env 的值不经过设置层，必须在这里挡住。
	if c.TwoFactor.EmailCodeTTLSeconds < MinEmailCodeTTLSeconds ||
		c.TwoFactor.EmailCodeTTLSeconds > MaxEmailCodeTTLSeconds {
		errs = append(errs, fmt.Errorf("twofactor.email_code_ttl_seconds 必须在 %d..%d 之间（实际 %d）",
			MinEmailCodeTTLSeconds, MaxEmailCodeTTLSeconds, c.TwoFactor.EmailCodeTTLSeconds))
	}
	return errs
}

// 只校验结构；主机/发件人留空由发信时再报错。
func validateMail(c *Config) []error {
	var errs []error
	if !mailSecurityEnum.contains(c.Mail.SMTPSecurity) {
		errs = append(errs, fmt.Errorf("mail.smtp_security 非法: %q（支持 %s）",
			c.Mail.SMTPSecurity, mailSecurityEnum.list()))
	}
	if c.Mail.SMTPPort < 1 || c.Mail.SMTPPort > 65535 {
		errs = append(errs, fmt.Errorf("mail.smtp_port 非法: %d", c.Mail.SMTPPort))
	}
	return errs
}

func validateAudit(c *Config) []error {
	var errs []error
	if c.Audit.RetainDays < 1 || c.Audit.RetainDays > 365 {
		errs = append(errs, fmt.Errorf("audit.retain_days 必须在 1..365 之间（实际 %d）", c.Audit.RetainDays))
	}
	return errs
}

// 口径与 internal/log 一致（大小写不敏感，warning 当 warn）。
func validateLogging(c *Config) []error {
	var errs []error

	if !logLevelEnum.contains(strings.ToLower(strings.TrimSpace(c.Logging.Level))) {
		errs = append(errs, fmt.Errorf("logging.level 非法: %q（支持 %s）", c.Logging.Level, logLevelEnum.list()))
	}

	if !logOutputEnum.contains(strings.ToLower(strings.TrimSpace(c.Logging.Output))) {
		errs = append(errs, fmt.Errorf("logging.output 非法: %q（支持 %s）", c.Logging.Output, logOutputEnum.list()))
	}

	if !logRotateEnum.contains(strings.ToLower(strings.TrimSpace(c.Logging.File.Rotate))) {
		errs = append(errs, fmt.Errorf("logging.file.rotate 非法: %q（支持 %s）",
			c.Logging.File.Rotate, logRotateEnum.list()))
	}

	output := strings.ToLower(strings.TrimSpace(c.Logging.Output))
	if (output == "file" || output == "both") && !c.Logging.File.Enabled {
		errs = append(errs, fmt.Errorf("logging.output=%q 要求 logging.file.enabled=true", c.Logging.Output))
	}

	return errs
}
