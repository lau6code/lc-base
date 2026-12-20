package config

import "time"

const defaultDataDir = "/data"

func Default() *Config {
	return &Config{
		DataDir: defaultDataDir,
		Server: ServerConfig{
			ListenAddr:               "0.0.0.0:8082",
			ReadHeaderTimeoutSeconds: 15,
			IdleTimeoutSeconds:       120,
			RequestTimeoutSeconds:    600,
		},
		Database: DatabaseConfig{
			Driver:                 "sqlite",
			SQLitePath:             SQLitePath(defaultDataDir),
			QueryTimeoutSeconds:    60,
			TxTimeoutSeconds:       600,
			MaxOpenConns:           50,
			MaxIdleConns:           10,
			ConnMaxLifetimeSeconds: 3600,
		},
		Storage: StorageConfig{
			Driver: "local",
			Local:  LocalStorage{Root: FilesDir(defaultDataDir)},
			S3:     S3Storage{Region: "us-east-1", PathStyle: true},
		},
		Cache: CacheConfig{
			Driver: "local",
			Local:  LocalCache{MaxEntries: 10000},
			Redis: RedisCache{
				Port:                   6379,
				Prefix:                 "lc:",
				DialTimeout:            3 * time.Second,
				ReadTimeout:            2 * time.Second,
				PoolTimeoutSeconds:     3,
				ConnMaxIdleTimeSeconds: 3600,
			},
		},
		Core: CoreConfig{
			SystemTitle:              "lc-base",
			PublicURL:                "http://localhost:8082",
			JWTTTLSeconds:            21600, // 6 小时
			JWTRenewThresholdSeconds: 1800,  // 30 分钟
			SessionCookieSecure:      "auto",
			UserTokenTTLSeconds:      2592000, // 30 天
			MaxUploadBytes:           DefaultUploadBytes,
			MaxJSONBodyBytes:         DefaultJSONBodyBytes,
		},
		Access: AccessConfig{
			LoginFailLimit:    5,
			LoginLockSeconds:  300,
			AllowMultiSession: true,
		},
		Session:  SessionConfig{CookieName: "lc_session"},
		Password: PasswordConfig{Mode: "required"},
		Audit:    AuditConfig{RetainDays: 7},
		Ops: OpsConfig{
			MetricsIntervalSeconds: 30,
			MetricsRetentionDays:   7,
		},
		TwoFactor: TwoFactorConfig{Mode: TwoFactorModeNone, EmailCodeTTLSeconds: DefaultEmailCodeTTLSeconds},
		Mail: MailConfig{
			SMTPPort:     587,
			SMTPSecurity: "starttls",
		},
		LDAP: LDAPConfig{UserSegment: "uid={0},ou=people", AllowCreate: true, TimeoutSec: 5},
		Logging: LoggingConfig{
			Level:  "info",
			Output: "both",
			File: FileLogConfig{
				Enabled:    true,
				Dir:        LogDir(defaultDataDir),
				Filename:   "lc-base.log",
				MaxSizeMB:  64,
				Rotate:     "daily",
				RetainDays: 7,
			},
		},
	}
}
