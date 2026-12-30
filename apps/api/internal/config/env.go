package config

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// 未知的 LC_ 变量会让启动失败，避免写错的变量名被静默忽略。
const envPrefix = "LC_"

// LC_LIVE_ 是实库验证子命名空间，应用不读它；不豁免的话配好 test-live 的同一环境里应用起不来。
// 该命名空间内写错的变量名不在这里报错，由实库测试的 liveSkipGuard 兜"设了却没被读"。
const liveTestEnvPrefix = "LC_LIVE_"

const dataDirEnvVar = "LC_DATA_DIR"

type envOverride struct {
	Var  string
	Path []string
}

// envOverrides 是环境变量覆盖关系的唯一真源，设置层也靠它判断某项是否被环境变量钉死。
var envOverrides = []envOverride{
	{Var: "LC_LISTEN_ADDR", Path: []string{"server", "listen_addr"}},
	{Var: "LC_SERVER_READ_HEADER_TIMEOUT_SECONDS", Path: []string{"server", "read_header_timeout_seconds"}},
	{Var: "LC_SERVER_IDLE_TIMEOUT_SECONDS", Path: []string{"server", "idle_timeout_seconds"}},
	{Var: "LC_SERVER_REQUEST_TIMEOUT_SECONDS", Path: []string{"server", "request_timeout_seconds"}},
	{Var: "LC_DB_DRIVER", Path: []string{"database", "driver"}},
	{Var: "LC_DB_SQLITE_PATH", Path: []string{"database", "sqlite_path"}},
	{Var: "LC_DB_HOST", Path: []string{"database", "host"}},
	{Var: "LC_DB_PORT", Path: []string{"database", "port"}},
	{Var: "LC_DB_USERNAME", Path: []string{"database", "username"}},
	{Var: "LC_DB_PASSWORD", Path: []string{"database", "password"}},
	{Var: "LC_DB_NAME", Path: []string{"database", "name"}},
	{Var: "LC_DB_SCHEMA", Path: []string{"database", "schema"}},
	{Var: "LC_DB_SSL_MODE", Path: []string{"database", "ssl_mode"}},
	{Var: "LC_DB_QUERY_TIMEOUT_SECONDS", Path: []string{"database", "query_timeout_seconds"}},
	{Var: "LC_DB_TX_TIMEOUT_SECONDS", Path: []string{"database", "tx_timeout_seconds"}},
	{Var: "LC_DB_MAX_OPEN_CONNS", Path: []string{"database", "max_open_conns"}},
	{Var: "LC_DB_MAX_IDLE_CONNS", Path: []string{"database", "max_idle_conns"}},
	{Var: "LC_DB_CONN_MAX_LIFETIME_SECONDS", Path: []string{"database", "conn_max_lifetime_seconds"}},
	{Var: "LC_DB_CONN_MAX_IDLE_TIME_SECONDS", Path: []string{"database", "conn_max_idle_time_seconds"}},
	{Var: "LC_STORAGE_DRIVER", Path: []string{"storage", "driver"}},
	{Var: "LC_STORAGE_LOCAL_ROOT", Path: []string{"storage", "local", "root"}},
	{Var: "LC_S3_ENDPOINT", Path: []string{"storage", "s3", "endpoint"}},
	{Var: "LC_S3_REGION", Path: []string{"storage", "s3", "region"}},
	{Var: "LC_S3_BUCKET", Path: []string{"storage", "s3", "bucket"}},
	{Var: "LC_S3_ACCESS_KEY", Path: []string{"storage", "s3", "access_key"}},
	{Var: "LC_S3_SECRET_KEY", Path: []string{"storage", "s3", "secret_key"}},
	{Var: "LC_S3_PATH_STYLE", Path: []string{"storage", "s3", "path_style"}},
	{Var: "LC_CACHE_DRIVER", Path: []string{"cache", "driver"}},
	{Var: "LC_CACHE_LOCAL_MAX_ENTRIES", Path: []string{"cache", "local", "max_entries"}},
	{Var: "LC_REDIS_HOST", Path: []string{"cache", "redis", "host"}},
	{Var: "LC_REDIS_PORT", Path: []string{"cache", "redis", "port"}},
	{Var: "LC_REDIS_PASSWORD", Path: []string{"cache", "redis", "password"}},
	{Var: "LC_REDIS_DB", Path: []string{"cache", "redis", "db"}},
	{Var: "LC_REDIS_PREFIX", Path: []string{"cache", "redis", "prefix"}},
	{Var: "LC_REDIS_TLS", Path: []string{"cache", "redis", "tls"}},
	{Var: "LC_REDIS_POOL_SIZE", Path: []string{"cache", "redis", "pool_size"}},
	{Var: "LC_REDIS_MIN_IDLE_CONNS", Path: []string{"cache", "redis", "min_idle_conns"}},
	{Var: "LC_REDIS_MAX_ACTIVE_CONNS", Path: []string{"cache", "redis", "max_active_conns"}},
	{Var: "LC_REDIS_POOL_TIMEOUT_SECONDS", Path: []string{"cache", "redis", "pool_timeout_seconds"}},
	{Var: "LC_REDIS_CONN_MAX_LIFETIME_SECONDS", Path: []string{"cache", "redis", "conn_max_lifetime_seconds"}},
	{Var: "LC_REDIS_CONN_MAX_IDLE_TIME_SECONDS", Path: []string{"cache", "redis", "conn_max_idle_time_seconds"}},
	{Var: "LC_PUBLIC_URL", Path: []string{"core", "public_url"}},
	{Var: "LC_SYSTEM_TITLE", Path: []string{"core", "system_title"}},
	{Var: "LC_DOCS_URL", Path: []string{"core", "docs_url"}},
	{Var: "LC_JWT_TTL_SECONDS", Path: []string{"core", "jwt_ttl_seconds"}},
	{Var: "LC_JWT_RENEW_THRESHOLD_SECONDS", Path: []string{"core", "jwt_renew_threshold_seconds"}},
	{Var: "LC_SESSION_COOKIE_SECURE", Path: []string{"core", "session_cookie_secure"}},
	{Var: "LC_USER_TOKEN_TTL_SECONDS", Path: []string{"core", "user_token_ttl_seconds"}},
	{Var: "LC_MAX_UPLOAD_BYTES", Path: []string{"core", "max_upload_bytes"}},
	{Var: "LC_MAX_JSON_BODY_BYTES", Path: []string{"core", "max_json_body_bytes"}},
	{Var: "LC_LOGIN_FAIL_LIMIT", Path: []string{"access", "login_fail_limit"}},
	{Var: "LC_LOGIN_LOCK_SECONDS", Path: []string{"access", "login_lock_seconds"}},
	{Var: "LC_ALLOW_MULTI_SESSION", Path: []string{"access", "allow_multi_session"}},
	{Var: "LC_PASSWORD_MODE", Path: []string{"password_transport", "mode"}},
	{Var: "LC_LDAP_ENABLED", Path: []string{"ldap", "enabled"}},
	{Var: "LC_LDAP_URL", Path: []string{"ldap", "url"}},
	{Var: "LC_LDAP_DC", Path: []string{"ldap", "dc"}},
	{Var: "LC_LDAP_USER_SEGMENT", Path: []string{"ldap", "user_segment"}},
	{Var: "LC_LDAP_START_TLS", Path: []string{"ldap", "start_tls"}},
	{Var: "LC_LDAP_ALLOW_CREATE", Path: []string{"ldap", "allow_create"}},
	{Var: "LC_LDAP_TIMEOUT_SEC", Path: []string{"ldap", "timeout_sec"}},
	{Var: "LC_LOGGING_LEVEL", Path: []string{"logging", "level"}},
	{Var: "LC_LOGGING_OUTPUT", Path: []string{"logging", "output"}},
	{Var: "LC_LOGGING_FILE_ENABLED", Path: []string{"logging", "file", "enabled"}},
	{Var: "LC_LOGGING_FILE_DIR", Path: []string{"logging", "file", "dir"}},
	{Var: "LC_LOGGING_FILE_FILENAME", Path: []string{"logging", "file", "filename"}},
	{Var: "LC_LOGGING_FILE_MAX_SIZE_MB", Path: []string{"logging", "file", "max_size_mb"}},
	{Var: "LC_LOGGING_FILE_ROTATE", Path: []string{"logging", "file", "rotate"}},
	{Var: "LC_LOGGING_FILE_RETAIN_DAYS", Path: []string{"logging", "file", "retain_days"}},
	{Var: "LC_AUDIT_RETAIN_DAYS", Path: []string{"audit", "retain_days"}},
	{Var: "LC_TWOFACTOR_MODE", Path: []string{"twofactor", "mode"}},
	{Var: "LC_TWOFACTOR_EMAIL_CODE_TTL_SECONDS", Path: []string{"twofactor", "email_code_ttl_seconds"}},
	{Var: "LC_MAIL_SMTP_HOST", Path: []string{"mail", "smtp_host"}},
	{Var: "LC_MAIL_SMTP_PORT", Path: []string{"mail", "smtp_port"}},
	{Var: "LC_MAIL_SMTP_USERNAME", Path: []string{"mail", "smtp_username"}},
	{Var: "LC_MAIL_SMTP_PASSWORD", Path: []string{"mail", "smtp_password"}},
	{Var: "LC_MAIL_SMTP_SECURITY", Path: []string{"mail", "smtp_security"}},
	{Var: "LC_MAIL_FROM_ADDRESS", Path: []string{"mail", "from_address"}},
	{Var: "LC_OPS_METRICS_INTERVAL_SECONDS", Path: []string{"ops", "metrics_interval_seconds"}},
	{Var: "LC_OPS_METRICS_RETENTION_DAYS", Path: []string{"ops", "metrics_retention_days"}},
}

var envVarByPath = func() map[string]string {
	m := make(map[string]string, len(envOverrides))
	for _, o := range envOverrides {
		m[strings.Join(o.Path, ".")] = o.Var
	}
	return m
}()

var knownEnvVars = func() map[string]struct{} {
	m := make(map[string]struct{}, len(envOverrides)+1)
	for _, o := range envOverrides {
		m[o.Var] = struct{}{}
	}
	m[dataDirEnvVar] = struct{}{}
	return m
}()

func unknownEnvVars() []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, envPrefix) {
			continue
		}
		if strings.HasPrefix(name, liveTestEnvPrefix) {
			continue
		}
		if _, ok := knownEnvVars[name]; ok {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func EnvVarFor(path []string) string {
	return envVarByPath[strings.Join(path, ".")]
}

func dataDirFromEnv() string {
	if v, ok := os.LookupEnv(dataDirEnvVar); ok && v != "" {
		return v
	}
	return ""
}

// 用环境变量覆盖配置；未知或写错的 LC_ 变量一次性全部报出。
func (c *Config) applyEnv() error {
	var errs []error

	if v := dataDirFromEnv(); v != "" {
		c.DataDir = v
	}

	if unknown := unknownEnvVars(); len(unknown) > 0 {
		errs = append(errs, fmt.Errorf("未知的 %s 环境变量: %s（%s 是本项目的保留前缀，只接受已知的变量名）",
			envPrefix, strings.Join(unknown, ", "), envPrefix))
	}

	for _, o := range envOverrides {
		raw, ok := os.LookupEnv(o.Var)
		// 空串与未设置等价。
		if !ok || raw == "" {
			continue
		}
		f, ok := FieldByYAMLPath(c, o.Path)
		if !ok {
			errs = append(errs, fmt.Errorf("环境变量 %s 对应的配置路径 %v 不存在", o.Var, o.Path))
			continue
		}
		if err := setFieldFromString(f, raw); err != nil {
			errs = append(errs, fmt.Errorf("环境变量 %s=%s %w", o.Var, raw, err))
		}
	}

	return errors.Join(errs...)
}
