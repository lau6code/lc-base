// Package config 加载配置：默认值 → YAML → 环境变量；system_settings 由 settings 服务运行期叠加。
package config

import "time"

type Config struct {
	DataDir   string          `yaml:"-"`
	Server    ServerConfig    `yaml:"server"`
	Database  DatabaseConfig  `yaml:"database"`
	Storage   StorageConfig   `yaml:"storage"`
	Cache     CacheConfig     `yaml:"cache"`
	Core      CoreConfig      `yaml:"core"`
	Access    AccessConfig    `yaml:"access"`
	Session   SessionConfig   `yaml:"session"`
	Password  PasswordConfig  `yaml:"password_transport"`
	LDAP      LDAPConfig      `yaml:"ldap"`
	Logging   LoggingConfig   `yaml:"logging"`
	Audit     AuditConfig     `yaml:"audit"`
	TwoFactor TwoFactorConfig `yaml:"twofactor"`
	Mail      MailConfig      `yaml:"mail"`
	Ops       OpsConfig       `yaml:"ops"`
}

type ServerConfig struct {
	ListenAddr string `yaml:"listen_addr"`
	// ReadHeaderTimeoutSeconds 是请求头的读取时限（秒），挡慢速头攻击。
	// http.Server 字段启动时读一次，改它要重启（设置层标 T1）。
	ReadHeaderTimeoutSeconds int `yaml:"read_header_timeout_seconds"`
	// IdleTimeoutSeconds 是空闲连接的保留时长（秒），同样是启动时读一次的 T1 项。
	IdleTimeoutSeconds int `yaml:"idle_timeout_seconds"`
	// RequestTimeoutSeconds 是单个请求从进入到响应完成的总时长上限（秒）。
	// 由请求中间件按设置快照逐请求套 deadline，T0 热生效。
	RequestTimeoutSeconds int `yaml:"request_timeout_seconds"`
}

// HTTP 超时（秒）：配置层与设置层共用这一份范围。
const (
	MinReadHeaderTimeoutSeconds = 1
	MaxReadHeaderTimeoutSeconds = 300
	MinIdleTimeoutSeconds       = 1
	MaxIdleTimeoutSeconds       = 86400
	MinRequestTimeoutSeconds    = 1
	MaxRequestTimeoutSeconds    = 86400
)

type DatabaseConfig struct {
	Driver     string `yaml:"driver"`
	SQLitePath string `yaml:"sqlite_path"`
	// 只把 Password 当密文凭据，拆字段存是为了排查时能看见主机与库名。
	Host     string `yaml:"host"`
	Port     string `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Name     string `yaml:"name"`
	Schema   string `yaml:"schema"`
	SSLMode  string `yaml:"ssl_mode"`
	// TablePrefix 原样拼在表名前（不自动补 `_`），空串 = 无前缀；建表时固化。
	TablePrefix string `yaml:"table_prefix"`
	// QueryTimeoutSeconds 是单条 SQL 语句的时限（秒），store 层逐条套 deadline。
	QueryTimeoutSeconds int `yaml:"query_timeout_seconds"`
	// TxTimeoutSeconds 是整个事务的时限（秒），从 BEGIN 起算。
	TxTimeoutSeconds int `yaml:"tx_timeout_seconds"`
	// MaxOpenConns / MaxIdleConns 是连接池的打开/空闲上限；sqlite 强制走 1/1（单写者）。
	MaxOpenConns int `yaml:"max_open_conns"`
	MaxIdleConns int `yaml:"max_idle_conns"`
	// ConnMaxLifetimeSeconds / ConnMaxIdleTimeSeconds 是连接存活/空闲上限（秒），0 表示不限制。
	ConnMaxLifetimeSeconds int `yaml:"conn_max_lifetime_seconds"`
	ConnMaxIdleTimeSeconds int `yaml:"conn_max_idle_time_seconds"`
}

// 数据库语句/事务超时（秒）：配置层与设置层共用这一份范围。
const (
	MinQueryTimeoutSeconds = 1
	MaxQueryTimeoutSeconds = 3600
	MinTxTimeoutSeconds    = 1
	MaxTxTimeoutSeconds    = 86400
)

// 数据库连接池范围：配置层与设置层共用。
const (
	MinDatabaseMaxOpenConns           = 1
	MaxDatabaseMaxOpenConns           = 1000
	MinDatabaseMaxIdleConns           = 0
	MaxDatabaseMaxIdleConns           = 1000
	MinDatabaseConnMaxLifetimeSeconds = 0
	MaxDatabaseConnMaxLifetimeSeconds = 86400
	MinDatabaseConnMaxIdleTimeSeconds = 0
	MaxDatabaseConnMaxIdleTimeSeconds = 86400
)

type StorageConfig struct {
	Driver string       `yaml:"driver"`
	Local  LocalStorage `yaml:"local"`
	S3     S3Storage    `yaml:"s3"`
}

type LocalStorage struct {
	Root string `yaml:"root"`
}

type S3Storage struct {
	Endpoint  string `yaml:"endpoint"`
	Region    string `yaml:"region"`
	Bucket    string `yaml:"bucket"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	PathStyle bool   `yaml:"path_style"`
}

type CacheConfig struct {
	Driver string     `yaml:"driver"`
	Local  LocalCache `yaml:"local"`
	Redis  RedisCache `yaml:"redis"`
}

type LocalCache struct {
	MaxEntries int `yaml:"max_entries"`
}

type RedisCache struct {
	Host        string        `yaml:"host"`
	Port        int           `yaml:"port"`
	Password    string        `yaml:"password"`
	DB          int           `yaml:"db"`
	Prefix      string        `yaml:"prefix"`
	TLS         bool          `yaml:"tls"`
	DialTimeout time.Duration `yaml:"dial_timeout"`
	ReadTimeout time.Duration `yaml:"read_timeout"`
	// PoolSize 是基础连接数，0 表示跟随 go-redis 默认（10×CPU 核数）。
	PoolSize int `yaml:"pool_size"`
	// MinIdleConns 是最小空闲连接数。
	MinIdleConns int `yaml:"min_idle_conns"`
	// MaxActiveConns 是最大活跃连接数（硬上限），0 表示不限制。
	MaxActiveConns int `yaml:"max_active_conns"`
	// PoolTimeoutSeconds 是取连接的等待上限（秒）。
	PoolTimeoutSeconds int `yaml:"pool_timeout_seconds"`
	// ConnMaxLifetimeSeconds / ConnMaxIdleTimeSeconds 是连接存活/空闲上限（秒），0 表示不限制。
	ConnMaxLifetimeSeconds int `yaml:"conn_max_lifetime_seconds"`
	ConnMaxIdleTimeSeconds int `yaml:"conn_max_idle_time_seconds"`
}

// Redis 连接池范围：配置层与设置层共用。
const (
	MinRedisPoolSize               = 0
	MaxRedisPoolSize               = 10000
	MinRedisMinIdleConns           = 0
	MaxRedisMinIdleConns           = 10000
	MinRedisMaxActiveConns         = 0
	MaxRedisMaxActiveConns         = 10000
	MinRedisPoolTimeoutSeconds     = 1
	MaxRedisPoolTimeoutSeconds     = 300
	MinRedisConnMaxLifetimeSeconds = 0
	MaxRedisConnMaxLifetimeSeconds = 86400
	MinRedisConnMaxIdleTimeSeconds = 0
	MaxRedisConnMaxIdleTimeSeconds = 86400
)

// ConnChanged 只看连接参数：重建 local 后端会清空缓存。
func (c CacheConfig) ConnChanged(o CacheConfig) bool {
	return c.Driver != o.Driver ||
		c.Redis.Host != o.Redis.Host ||
		c.Redis.Port != o.Redis.Port ||
		c.Redis.Password != o.Redis.Password ||
		c.Redis.DB != o.Redis.DB ||
		c.Redis.Prefix != o.Redis.Prefix ||
		c.Redis.TLS != o.Redis.TLS ||
		c.Redis.PoolSize != o.Redis.PoolSize ||
		c.Redis.MinIdleConns != o.Redis.MinIdleConns ||
		c.Redis.MaxActiveConns != o.Redis.MaxActiveConns ||
		c.Redis.PoolTimeoutSeconds != o.Redis.PoolTimeoutSeconds ||
		c.Redis.ConnMaxLifetimeSeconds != o.Redis.ConnMaxLifetimeSeconds ||
		c.Redis.ConnMaxIdleTimeSeconds != o.Redis.ConnMaxIdleTimeSeconds
}

type CoreConfig struct {
	SystemTitle              string `yaml:"system_title"`
	DocsURL                  string `yaml:"docs_url"`
	PublicURL                string `yaml:"public_url"`
	JWTTTLSeconds            int    `yaml:"jwt_ttl_seconds"`
	JWTRenewThresholdSeconds int    `yaml:"jwt_renew_threshold_seconds"`
	SessionCookieSecure      string `yaml:"session_cookie_secure"`
	UserTokenTTLSeconds      int    `yaml:"user_token_ttl_seconds"`
	// 不限制上传等于任意登录用户都能写满磁盘。
	MaxUploadBytes int `yaml:"max_upload_bytes"`
	// MaxJSONBodyBytes 是 JSON 请求体的上限（字节），超出回 413。
	MaxJSONBodyBytes int `yaml:"max_json_body_bytes"`
}

const (
	MinJSONBodyBytes     = 1 << 16
	MaxJSONBodyBytes     = 1 << 30
	DefaultJSONBodyBytes = 32 << 20
)

const (
	MinJWTTTLSeconds            = 300
	MaxJWTTTLSeconds            = 2592000
	MinJWTRenewThresholdSeconds = 1
	MaxJWTRenewThresholdSeconds = 2592000
)

// 邮件验证码有效期（秒）：1 分钟到 1 小时。配置层与设置层共用这一份范围。
const (
	MinEmailCodeTTLSeconds = 60
	MaxEmailCodeTTLSeconds = 3600
	// DefaultEmailCodeTTLSeconds 是默认有效期：5 分钟。
	DefaultEmailCodeTTLSeconds = 300
)

// 上传大小上限（字节）：配置层与设置层共用这一份范围。
const (
	MinUploadBytes     = 1 << 20
	MaxUploadBytes     = 1 << 30
	DefaultUploadBytes = 100 << 20
)

type AccessConfig struct {
	LoginFailLimit    int  `yaml:"login_fail_limit"`
	LoginLockSeconds  int  `yaml:"login_lock_seconds"`
	AllowMultiSession bool `yaml:"allow_multi_session"`
}

type TwoFactorConfig struct {
	Mode string `yaml:"mode"`
	// EmailCodeTTLSeconds 是邮件验证码的有效期（秒）。
	EmailCodeTTLSeconds int `yaml:"email_code_ttl_seconds"`
}

// 二次认证模式的唯一真源。
const (
	TwoFactorModeNone  = "none"
	TwoFactorModeMFA   = "mfa"
	TwoFactorModeEmail = "email"
)

type MailConfig struct {
	SMTPHost     string `yaml:"smtp_host"`
	SMTPPort     int    `yaml:"smtp_port"`
	SMTPUsername string `yaml:"smtp_username"`
	SMTPPassword string `yaml:"smtp_password"`
	SMTPSecurity string `yaml:"smtp_security"`
	FromAddress  string `yaml:"from_address"`
}

type SessionConfig struct {
	// CookieName 不是设置项，只是配置文件专有字段。
	CookieName string `yaml:"cookie_name"`
}

type PasswordConfig struct {
	// 默认值必须与设置项 password_transport.mode 一致。
	Mode string `yaml:"mode"`
}

type LDAPConfig struct {
	Enabled     bool   `yaml:"enabled"`
	URL         string `yaml:"url"`
	DC          string `yaml:"dc"`
	UserSegment string `yaml:"user_segment"`
	StartTLS    bool   `yaml:"start_tls"`
	AllowCreate bool   `yaml:"allow_create"`
	TimeoutSec  int    `yaml:"timeout_sec"`
}

type AuditConfig struct {
	RetainDays int `yaml:"retain_days"`
}

// OpsConfig 是系统运维的运行期参数：只管本进程的指标采集，不涉及宿主机。
type OpsConfig struct {
	// MetricsIntervalSeconds 是指标采样间隔（秒）。
	MetricsIntervalSeconds int `yaml:"metrics_interval_seconds"`
	// MetricsRetentionDays 是指标保留天数，超期记录被删除。
	MetricsRetentionDays int `yaml:"metrics_retention_days"`
}

// 指标采集参数的取值范围：配置层与设置层共用这一份常量。
const (
	MinMetricsIntervalSeconds = 10
	MaxMetricsIntervalSeconds = 3600
	MinMetricsRetentionDays   = 1
	MaxMetricsRetentionDays   = 365
)

type LoggingConfig struct {
	Level  string        `yaml:"level"`
	Output string        `yaml:"output"`
	File   FileLogConfig `yaml:"file"`
}

type FileLogConfig struct {
	Enabled    bool   `yaml:"enabled"`
	Dir        string `yaml:"dir"`
	Filename   string `yaml:"filename"`
	MaxSizeMB  int    `yaml:"max_size_mb"`
	Rotate     string `yaml:"rotate"`
	RetainDays int    `yaml:"retain_days"`
}
