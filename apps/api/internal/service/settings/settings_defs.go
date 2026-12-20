package settings

import "github.com/lau6code/lc-base/apps/api/internal/config"

// i64 返回指针；Min/Max 无限制时必须是 nil，0 会变成下限 0。
func i64(v int64) *int64 { return &v }

// redisDBMin/Max 是 db 编号范围，上限 1023 是防手滑，不是 Redis 限制。
const (
	redisDBMin = 0
	redisDBMax = 1023
)

// AllSettingDefs 是设置页与导出的唯一真源；新增设置项须同步前端 SettingsView.vue 的 GROUPS 并运行 make check-settings-keys。
func AllSettingDefs() []SettingDef {
	var defs []SettingDef
	defs = append(defs, coreSettingDefs()...)
	defs = append(defs, serverSettingDefs()...)
	defs = append(defs, accessSettingDefs()...)
	defs = append(defs, passwordTransportSettingDefs()...)
	defs = append(defs, loggingSettingDefs()...)
	defs = append(defs, auditSettingDefs()...)
	defs = append(defs, cacheSettingDefs()...)
	defs = append(defs, storageSettingDefs()...)
	defs = append(defs, ldapSettingDefs()...)
	defs = append(defs, databaseSettingDefs()...)
	defs = append(defs, twoFactorSettingDefs()...)
	defs = append(defs, mailSettingDefs()...)
	defs = append(defs, opsSettingDefs()...)
	for i := range defs {
		defs[i].EnvVar = config.EnvVarFor(defs[i].YAMLPath)
	}
	return defs
}

func coreSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "core.system_title", Type: "string", Default: "lc-base",
			YAMLPath: []string{"core", "system_title"},
			Tier:     TierHot, Editable: true,
			Description: "界面上显示的系统标题（顶栏品牌、浏览器标签页标题）",
		},
		{
			Key: "core.public_url", Type: "string", Default: "http://localhost:8082",
			YAMLPath: []string{"core", "public_url"},
			Tier:     TierHot, Editable: true,
			Description: "外部访问根 URL",
		},
		{
			Key: "core.jwt_ttl_seconds", Type: "int", Default: 21600,
			YAMLPath: []string{"core", "jwt_ttl_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinJWTTTLSeconds), Max: i64(config.MaxJWTTTLSeconds),
			Description: "Web 会话 JWT 有效期（秒，默认 6 小时）。范围 300..2592000",
		},
		{
			Key: "core.jwt_renew_threshold_seconds", Type: "int", Default: 1800,
			YAMLPath: []string{"core", "jwt_renew_threshold_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinJWTRenewThresholdSeconds), Max: i64(config.MaxJWTRenewThresholdSeconds),
			Description: "JWT 剩余有效期低于该值（秒，默认 30 分钟）时，任意请求都会触发续签。必须小于 JWT 有效期",
		},
		{
			Key: "core.session_cookie_secure", Type: "string", Default: "auto",
			YAMLPath: []string{"core", "session_cookie_secure"},
			Tier:     TierHot, Editable: true,
			Enum:        []string{"auto", "true", "false"},
			Description: "Cookie 的 Secure 属性。`auto`|`true`|`false`",
		},
		{
			Key: "core.user_token_ttl_seconds", Type: "int", Default: 2592000,
			YAMLPath: []string{"core", "user_token_ttl_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(300), Max: i64(2592000),
			Description: "用户令牌的**默认**有效期（秒，默认 30 天）。范围 300..2592000",
		},
		{
			// 范围引用 config 包常量，与 config.Validate 同源，避免设置页能填、启动就报错。
			Key: "core.max_upload_bytes", Type: "int", Default: config.DefaultUploadBytes,
			YAMLPath: []string{"core", "max_upload_bytes"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinUploadBytes), Max: i64(config.MaxUploadBytes),
			Description: "单个上传文件的大小上限（字节，默认 100 MiB）。超出回 `413 文件过大`。范围 1048576..1073741824",
		},
		{
			Key: "core.max_json_body_bytes", Type: "int", Default: config.DefaultJSONBodyBytes,
			YAMLPath: []string{"core", "max_json_body_bytes"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinJSONBodyBytes), Max: i64(config.MaxJSONBodyBytes),
			Description: "JSON 请求体的上限（字节，默认 32 MiB）。超出回 `413 请求体过大`。范围 65536..1073741824",
		},
	}
}

// serverSettingDefs 是 HTTP 连接层的超时项；启动时读入的值必须标 TierRestart，否则页面会谎称已生效。
func serverSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "server.read_header_timeout_seconds", Type: "int", Default: 15,
			YAMLPath: []string{"server", "read_header_timeout_seconds"},
			Tier:     TierRestart, Editable: true,
			Min: i64(config.MinReadHeaderTimeoutSeconds), Max: i64(config.MaxReadHeaderTimeoutSeconds),
			Description: "请求头的读取时限（秒，默认 15）。挡慢速头攻击。**需重启生效**。范围 1..300",
		},
		{
			Key: "server.idle_timeout_seconds", Type: "int", Default: 120,
			YAMLPath: []string{"server", "idle_timeout_seconds"},
			Tier:     TierRestart, Editable: true,
			Min: i64(config.MinIdleTimeoutSeconds), Max: i64(config.MaxIdleTimeoutSeconds),
			Description: "空闲连接的保留时长（秒，默认 120）。**需重启生效**。范围 1..86400",
		},
		{
			Key: "server.request_timeout_seconds", Type: "int", Default: 600,
			YAMLPath: []string{"server", "request_timeout_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinRequestTimeoutSeconds), Max: i64(config.MaxRequestTimeoutSeconds),
			Description: "单个请求从进入到响应完成的总时长上限（秒，默认 600）。超时的请求回 `504 请求处理超时`。范围 1..86400",
		},
	}
}

func accessSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "access.login_fail_limit", Type: "int", Default: 5,
			YAMLPath: []string{"access", "login_fail_limit"},
			Tier:     TierHot, Editable: true,
			Min: i64(1), Max: i64(100),
			Description: "连续登录失败多少次后开始退避。范围 1..100",
		},
		{
			Key: "access.login_lock_seconds", Type: "int", Default: 300,
			YAMLPath: []string{"access", "login_lock_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(60), Max: i64(86400),
			Description: "退避锁定时长的**上限**（秒）。实际锁定时长按失败次数指数增长" +
				"（60s 起步、每次翻倍），到达上限即封顶。范围 60..86400",
		},
		{
			Key: "access.allow_multi_session", Type: "bool", Default: true,
			YAMLPath: []string{"access", "allow_multi_session"},
			Tier:     TierHot, Editable: true,
			Description: "是否允许同一账号多端同时登录。关闭后新登录会把该账号其他已登录会话挤下线",
		},
	}
}

func passwordTransportSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "password_transport.mode", Type: "string", Default: "required",
			YAMLPath: []string{"password_transport", "mode"},
			Tier:     TierHot, Editable: true,
			Enum:        []string{"plaintext", "required"},
			Description: "口令传输模式。`plaintext`|`required`",
		},
	}
}

func loggingSettingDefs() []SettingDef {
	return []SettingDef{
		{
			// warning 是 warn 的别名（internal/log 的 parseLevel 认它），少了它会与配置文件口径对不上。
			Key: "logging.level", Type: "string", Default: "info",
			YAMLPath: []string{"logging", "level"},
			Tier:     TierHot, Editable: true,
			Enum: []string{"debug", "info", "warn", "warning", "error"},
			Description: "日志级别。`debug`|`info`|`warn`|`warning`|`error`" +
				"（`warning` 是 `warn` 的别名）",
		},
		{
			Key: "logging.output", Type: "string", Default: "both",
			YAMLPath: []string{"logging", "output"},
			Tier:     TierHot, Editable: true,
			Enum:        []string{"console", "file", "both"},
			Description: "日志输出目标。`console`|`file`|`both`",
		},
		{
			Key: "logging.file.enabled", Type: "bool", Default: true,
			YAMLPath: []string{"logging", "file", "enabled"},
			Tier:     TierHot, Editable: true,
			Description: "是否允许写文件日志。`output` 含 `file` 时必须为 true",
		},
		{
			Key: "logging.file.dir", Type: "string", Default: "/data/logs",
			YAMLPath: []string{"logging", "file", "dir"},
			Tier:     TierHot, Editable: true,
			Description: "日志目录",
		},
		{
			Key: "logging.file.filename", Type: "string", Default: "lc-base.log",
			YAMLPath: []string{"logging", "file", "filename"},
			Tier:     TierHot, Editable: true,
			Description: "日志文件名。实际落盘带日期后缀",
		},
		{
			Key: "logging.file.max_size_mb", Type: "int", Default: 64,
			YAMLPath: []string{"logging", "file", "max_size_mb"},
			Tier:     TierHot, Editable: true,
			Min: i64(1), Max: i64(4096),
			Description: "单文件大小上限（MB），超出即滚动。范围 1..4096",
		},
		{
			Key: "logging.file.rotate", Type: "string", Default: "daily",
			YAMLPath: []string{"logging", "file", "rotate"},
			Tier:     TierHot, Editable: true,
			Enum:        []string{"daily", "size"},
			Description: "滚动方式。`daily`（按天）|`size`（只按大小）",
		},
		{
			Key: "logging.file.retain_days", Type: "int", Default: 7,
			YAMLPath: []string{"logging", "file", "retain_days"},
			Tier:     TierHot, Editable: true,
			Min: i64(1), Max: i64(365),
			Description: "日志保留天数，超期文件被删除。范围 1..365",
		},
	}
}

func auditSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "audit.retain_days", Type: "int", Default: 7,
			YAMLPath: []string{"audit", "retain_days"},
			Tier:     TierHot, Editable: true,
			Min: i64(1), Max: i64(365),
			Description: "操作审计事件保留天数，超期记录被删除。范围 1..365",
		},
	}
}

func cacheSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "cache.driver", Type: "string", Default: "local",
			YAMLPath: []string{"cache", "driver"},
			Tier:     TierHot, Editable: true,
			Enum:        []string{"local", "redis"},
			Description: "缓存后端。`local`|`redis`",
		},
		{
			Key: "cache.local.max_entries", Type: "int", Default: 10000,
			YAMLPath: []string{"cache", "local", "max_entries"},
			Tier:     TierHot, Editable: true,
			Min: i64(100), Max: i64(1000000),
			Description: "进程内缓存条目上限。范围 100..1000000",
		},
		{
			Key: "cache.redis.host", Type: "string", Default: "",
			YAMLPath: []string{"cache", "redis", "host"},
			Tier:     TierHot, Editable: true,
			Description: "Redis 主机（IP 或域名）",
		},
		{
			Key: "cache.redis.port", Type: "int", Default: 6379,
			YAMLPath: []string{"cache", "redis", "port"},
			Tier:     TierHot, Editable: true,
			Min: i64(1), Max: i64(65535),
			Description: "Redis 端口。范围 1..65535",
		},
		{
			Key: "cache.redis.password", Type: "string", Default: "",
			YAMLPath: []string{"cache", "redis", "password"},
			Tier:     TierHot, Editable: true,
			Secret:      true,
			Description: "Redis 口令。**密文存储，API 响应打码**",
		},
		{
			Key: "cache.redis.db", Type: "int", Default: 0,
			YAMLPath: []string{"cache", "redis", "db"},
			Tier:     TierHot, Editable: true,
			Min: i64(redisDBMin), Max: i64(redisDBMax),
			Description: "Redis 数据库编号。范围 0..1023",
		},
		{
			Key: "cache.redis.prefix", Type: "string", Default: "lc:",
			YAMLPath: []string{"cache", "redis", "prefix"},
			Tier:     TierHot, Editable: true,
			Description: "Redis 键前缀",
		},
		{
			Key: "cache.redis.pool_size", Type: "int", Default: 0,
			YAMLPath: []string{"cache", "redis", "pool_size"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinRedisPoolSize), Max: i64(config.MaxRedisPoolSize),
			Description: "Redis 连接池基础连接数（默认 0=跟随 go-redis 默认 10×CPU 核数）。范围 0..10000",
		},
		{
			Key: "cache.redis.min_idle_conns", Type: "int", Default: 0,
			YAMLPath: []string{"cache", "redis", "min_idle_conns"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinRedisMinIdleConns), Max: i64(config.MaxRedisMinIdleConns),
			Description: "Redis 连接池最小空闲连接数。pool_size>0 时不得大于 pool_size；max_active_conns>0 时不得大于 max_active_conns。范围 0..10000",
		},
		{
			Key: "cache.redis.max_active_conns", Type: "int", Default: 0,
			YAMLPath: []string{"cache", "redis", "max_active_conns"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinRedisMaxActiveConns), Max: i64(config.MaxRedisMaxActiveConns),
			Description: "Redis 连接池最大活跃连接数（硬上限，0 表示不限制）。范围 0..10000",
		},
		{
			Key: "cache.redis.pool_timeout_seconds", Type: "int", Default: 3,
			YAMLPath: []string{"cache", "redis", "pool_timeout_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinRedisPoolTimeoutSeconds), Max: i64(config.MaxRedisPoolTimeoutSeconds),
			Description: "从 Redis 连接池取连接的等待上限（秒，默认 3）。范围 1..300",
		},
		{
			Key: "cache.redis.conn_max_lifetime_seconds", Type: "int", Default: 0,
			YAMLPath: []string{"cache", "redis", "conn_max_lifetime_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinRedisConnMaxLifetimeSeconds), Max: i64(config.MaxRedisConnMaxLifetimeSeconds),
			Description: "Redis 连接最大存活时间（秒，默认 0=不限制）。范围 0..86400",
		},
		{
			Key: "cache.redis.conn_max_idle_time_seconds", Type: "int", Default: 3600,
			YAMLPath: []string{"cache", "redis", "conn_max_idle_time_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinRedisConnMaxIdleTimeSeconds), Max: i64(config.MaxRedisConnMaxIdleTimeSeconds),
			Description: "Redis 连接最大空闲时间（秒，默认 3600 即 60 分钟，0 表示不限制）。范围 0..86400",
		},
	}
}

func storageSettingDefs() []SettingDef {
	return []SettingDef{
		{
			// 只读：换后端必须走迁移端点（迁移阶段 2 在同一事务切 storage.driver 与 files.backend），直接改会让读写后端分叉。
			Key: "storage.driver", Type: "string", Default: "local",
			YAMLPath: []string{"storage", "driver"},
			Tier:     TierHot, Editable: false,
			Enum:        []string{"local", "db", "s3"},
			Description: "文件存储后端。`local`|`db`|`s3`。**不可编辑**：换后端必须走迁移端点，迁移成功时自动切换",
			Hint: "换文件存储后端必须走迁移端点 " +
				"POST /api/v1/admin/storage/migrate，迁移成功时自动切换。",
		},
		{
			Key: "storage.local.root", Type: "string", Default: "/data/files",
			YAMLPath: []string{"storage", "local", "root"},
			Tier:     TierHot, Editable: true,
			Description: "local 后端的根目录",
		},
		{
			Key: "storage.s3.endpoint", Type: "string", Default: "",
			YAMLPath: []string{"storage", "s3", "endpoint"},
			Tier:     TierHot, Editable: true,
			Description: "S3 端点。scheme 决定是否走 HTTPS",
		},
		{
			Key: "storage.s3.region", Type: "string", Default: "us-east-1",
			YAMLPath: []string{"storage", "s3", "region"},
			Tier:     TierHot, Editable: true,
			Description: "S3 区域",
		},
		{
			Key: "storage.s3.bucket", Type: "string", Default: "",
			YAMLPath: []string{"storage", "s3", "bucket"},
			Tier:     TierHot, Editable: true,
			Description: "S3 桶名",
		},
		{
			Key: "storage.s3.access_key", Type: "string", Default: "",
			YAMLPath: []string{"storage", "s3", "access_key"},
			Tier:     TierHot, Editable: true,
			Secret:      true,
			Description: "Access Key。**密文存储，API 响应打码**",
		},
		{
			Key: "storage.s3.secret_key", Type: "string", Default: "",
			YAMLPath: []string{"storage", "s3", "secret_key"},
			Tier:     TierHot, Editable: true,
			Secret:      true,
			Description: "Secret Key。**密文存储，API 响应打码**",
		},
		{
			Key: "storage.s3.path_style", Type: "bool", Default: true,
			YAMLPath: []string{"storage", "s3", "path_style"},
			Tier:     TierHot, Editable: true,
			Description: "MinIO 必须 true；AWS S3 通常 false",
		},
	}
}

func ldapSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "ldap.enabled", Type: "bool", Default: false,
			YAMLPath: []string{"ldap", "enabled"},
			Tier:     TierHot, Editable: true,
			Description: "启用 LDAP 认证。关闭后已有 LDAP 账号将无法登录",
		},
		{
			Key: "ldap.url", Type: "string", Default: "",
			YAMLPath: []string{"ldap", "url"},
			Tier:     TierHot, Editable: true,
			Description: "`ldap://host:389` 或 `ldaps://host:636`",
		},
		{
			Key: "ldap.dc", Type: "string", Default: "",
			YAMLPath: []string{"ldap", "dc"},
			Tier:     TierHot, Editable: true,
			Description: "如 `dc=example,dc=com`",
		},
		{
			Key: "ldap.user_segment", Type: "string", Default: "uid={0},ou=people",
			YAMLPath: []string{"ldap", "user_segment"},
			Tier:     TierHot, Editable: true,
			Description: "必须且只能包含**一个** `{0}` 占位符",
		},
		{
			Key: "ldap.start_tls", Type: "bool", Default: false,
			YAMLPath: []string{"ldap", "start_tls"},
			Tier:     TierHot, Editable: true,
			Description: "`ldap://` 时是否升级 TLS。为 false 且用 `ldap://` 则口令明文传输",
		},
		{
			Key: "ldap.allow_create", Type: "bool", Default: true,
			YAMLPath: []string{"ldap", "allow_create"},
			Tier:     TierHot, Editable: true,
			Description: "首次 bind 成功是否自动建影子账号",
		},
		{
			Key: "ldap.timeout_sec", Type: "int", Default: 5,
			YAMLPath: []string{"ldap", "timeout_sec"},
			Tier:     TierHot, Editable: true,
			Min: i64(1), Max: i64(60),
			Description: "dial + bind 超时（秒）。范围 1..60",
		},
	}
}

func databaseSettingDefs() []SettingDef {
	return []SettingDef{
		{
			// 只读：本基座不提供数据库切换流程，换库要停机迁移，初始化后即锁定。
			Key: "database.driver", Type: "string", Default: "sqlite",
			YAMLPath: []string{"database", "driver"},
			Tier:     TierHot, Editable: false,
			Description: "数据库后端。初始化后锁定——换库要走迁移，不是改个设置就能换的",
			Hint: "切换数据库后端需要迁移全部数据并停机，" +
				"本基座不提供数据库切换流程，database.driver 初始化后即锁定。",
		},
		{
			Key: "database.query_timeout_seconds", Type: "int", Default: 60,
			YAMLPath: []string{"database", "query_timeout_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinQueryTimeoutSeconds), Max: i64(config.MaxQueryTimeoutSeconds),
			Description: "单条 SQL 语句的时限（秒，默认 60）。超时的语句随请求回 `504 请求处理超时`。范围 1..3600",
		},
		{
			Key: "database.tx_timeout_seconds", Type: "int", Default: 600,
			YAMLPath: []string{"database", "tx_timeout_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinTxTimeoutSeconds), Max: i64(config.MaxTxTimeoutSeconds),
			Description: "整个事务的时限（秒，默认 600），从 BEGIN 起算。范围 1..86400",
		},
		{
			Key: "database.max_open_conns", Type: "int", Default: 50,
			YAMLPath: []string{"database", "max_open_conns"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinDatabaseMaxOpenConns), Max: i64(config.MaxDatabaseMaxOpenConns),
			Description: "连接池最大打开连接数（默认 50；sqlite 强制为 1）。范围 1..1000",
		},
		{
			Key: "database.max_idle_conns", Type: "int", Default: 10,
			YAMLPath: []string{"database", "max_idle_conns"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinDatabaseMaxIdleConns), Max: i64(config.MaxDatabaseMaxIdleConns),
			Description: "连接池最大空闲连接数（默认 10；不得大于 max_open_conns；sqlite 强制为 1）。范围 0..1000",
		},
		{
			Key: "database.conn_max_lifetime_seconds", Type: "int", Default: 3600,
			YAMLPath: []string{"database", "conn_max_lifetime_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinDatabaseConnMaxLifetimeSeconds), Max: i64(config.MaxDatabaseConnMaxLifetimeSeconds),
			Description: "数据库连接最大存活时间（秒，默认 3600 即 60 分钟，0 表示不限制）。范围 0..86400",
		},
		{
			Key: "database.conn_max_idle_time_seconds", Type: "int", Default: 0,
			YAMLPath: []string{"database", "conn_max_idle_time_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinDatabaseConnMaxIdleTimeSeconds), Max: i64(config.MaxDatabaseConnMaxIdleTimeSeconds),
			Description: "数据库连接最大空闲时间（秒，默认 0=不限制）。范围 0..86400",
		},
	}
}

func twoFactorSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "twofactor.mode", Type: "string", Default: config.TwoFactorModeNone,
			YAMLPath: []string{"twofactor", "mode"},
			Tier:     TierHot, Editable: true,
			Enum: []string{
				config.TwoFactorModeNone,
				config.TwoFactorModeMFA,
				config.TwoFactorModeEmail,
			},
			Description: "登录二次认证模式。`none`|`mfa`|`email`。" +
				"用户可在个人设置里自助关闭自己的二次认证",
		},
		{
			Key: "twofactor.email_code_ttl_seconds", Type: "int", Default: config.DefaultEmailCodeTTLSeconds,
			YAMLPath: []string{"twofactor", "email_code_ttl_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinEmailCodeTTLSeconds), Max: i64(config.MaxEmailCodeTTLSeconds),
			Description: "邮件二次认证验证码的有效期（秒，默认 5 分钟）。范围 60..3600",
		},
	}
}

func mailSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "mail.smtp_host", Type: "string", Default: "",
			YAMLPath: []string{"mail", "smtp_host"},
			Tier:     TierHot, Editable: true,
			Description: "SMTP 主机（IP 或域名）",
		},
		{
			Key: "mail.smtp_port", Type: "int", Default: 587,
			YAMLPath: []string{"mail", "smtp_port"},
			Tier:     TierHot, Editable: true,
			Min: i64(1), Max: i64(65535),
			Description: "SMTP 端口。范围 1..65535",
		},
		{
			Key: "mail.smtp_username", Type: "string", Default: "",
			YAMLPath: []string{"mail", "smtp_username"},
			Tier:     TierHot, Editable: true,
			Description: "SMTP 账号。留空表示不做 SMTP 认证",
		},
		{
			Key: "mail.smtp_password", Type: "string", Default: "",
			YAMLPath: []string{"mail", "smtp_password"},
			Tier:     TierHot, Editable: true,
			Secret:      true,
			Description: "SMTP 口令。**密文存储，API 响应打码**",
		},
		{
			Key: "mail.smtp_security", Type: "string", Default: "starttls",
			YAMLPath: []string{"mail", "smtp_security"},
			Tier:     TierHot, Editable: true,
			Enum:        []string{"none", "starttls", "tls"},
			Description: "SMTP 传输安全。`none`|`starttls`|`tls`（465 隐式 TLS）",
		},
		{
			Key: "mail.from_address", Type: "string", Default: "",
			YAMLPath: []string{"mail", "from_address"},
			Tier:     TierHot, Editable: true,
			Description: "发件人地址",
		},
	}
}

func opsSettingDefs() []SettingDef {
	return []SettingDef{
		{
			Key: "ops.metrics_interval_seconds", Type: "int", Default: 30,
			YAMLPath: []string{"ops", "metrics_interval_seconds"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinMetricsIntervalSeconds), Max: i64(config.MaxMetricsIntervalSeconds),
			Description: "运行指标采样间隔（秒，默认 30）。范围 10..3600",
		},
		{
			Key: "ops.metrics_retention_days", Type: "int", Default: 7,
			YAMLPath: []string{"ops", "metrics_retention_days"},
			Tier:     TierHot, Editable: true,
			Min: i64(config.MinMetricsRetentionDays), Max: i64(config.MaxMetricsRetentionDays),
			Description: "运行指标保留天数，超期记录被删除。范围 1..365",
		},
	}
}
