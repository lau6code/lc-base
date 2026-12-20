package webapp

import (
	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
)

type SetupDatabaseRequest struct {
	Driver     string `json:"driver"`
	SQLitePath string `json:"sqlite_path"`
	Host       string `json:"host"`
	Port       string `json:"port"`
	Username   string `json:"username"`
	// 指针：「没给」（nil = 保留当前值 / 走环境变量）与「给了空串」必须分得开。
	Password *string `json:"password"`
	// 与 password 二选一：放行哪一种由口令传输模式闸门决定。
	PasswordEnvelope *crypto.PasswordEnvelope `json:"password_envelope"`
	Name             string                   `json:"name"`
	Schema           string                   `json:"schema"`
	SSLMode          string                   `json:"ssl_mode"`
	TablePrefix      string                   `json:"table_prefix"`
}

// 把请求段翻译成服务层入参；不含口令——明文口令必须先过口令传输模式闸门。
func (r SetupDatabaseRequest) DatabaseInput() servicesegment.DatabaseInput {
	return servicesegment.DatabaseInput{
		Driver:      r.Driver,
		SQLitePath:  r.SQLitePath,
		Host:        r.Host,
		Port:        r.Port,
		Username:    r.Username,
		Name:        r.Name,
		Schema:      r.Schema,
		SSLMode:     r.SSLMode,
		TablePrefix: r.TablePrefix,
	}
}

// 向导的缓存段；嵌套形状必须与前端 SetupCache 及服务层 CacheInput 一致，扁平形状会让前端发来的值静默丢失；
// Redis 的 host 与 port 分开收，拼 "host:port" 是服务层的事。
type SetupCacheRequest struct {
	Driver string `json:"driver"`
	Local  struct {
		// 指针：0 是合法值，「没填」与「填了 0」必须分得开。
		MaxEntries *int `json:"max_entries"`
	} `json:"local"`
	Redis SetupRedisRequest `json:"redis"`
}

type SetupRedisRequest struct {
	Host string `json:"host"`
	Port string `json:"port"`
	// nil = 没给。
	Password *string `json:"password"`
	// 与 password 二选一：放行哪一种由口令传输模式闸门决定。
	PasswordEnvelope *crypto.PasswordEnvelope `json:"password_envelope"`
	Prefix           string                   `json:"prefix"`
	// 指针：选 redis 时必填，0 是合法编号，不能与「没填」混同。
	DB *int `json:"db"`
}

// 把请求段翻译成服务层入参；不含口令——明文口令必须先过口令传输模式闸门，直接抄进来等于绕过闸门。
func (r SetupCacheRequest) CacheInput() servicesegment.CacheInput {
	return servicesegment.CacheInput{
		Driver: r.Driver,
		Local:  servicesegment.CacheLocalInput{MaxEntries: r.Local.MaxEntries},
		Redis: servicesegment.CacheRedisInput{
			Host:   r.Redis.Host,
			Port:   r.Redis.Port,
			DB:     r.Redis.DB,
			Prefix: r.Redis.Prefix,
		},
	}
}

// 向导的文件存储段；嵌套形状必须与服务层 StorageInput 及前端 SetupStorage 一致。
type SetupStorageRequest struct {
	Driver string `json:"driver"`
	Local  struct {
		Root string `json:"root"`
	} `json:"local"`
	S3 SetupS3Request `json:"s3"`
}

type SetupS3Request struct {
	Endpoint  string  `json:"endpoint"`
	Region    string  `json:"region"`
	Bucket    string  `json:"bucket"`
	PathStyle bool    `json:"path_style"`
	AccessKey *string `json:"access_key"`
	// 与 access_key 二选一：放行哪一种由口令传输模式闸门决定。
	AccessKeyEnvelope *crypto.PasswordEnvelope `json:"access_key_envelope"`
	SecretKey         *string                  `json:"secret_key"`
	SecretKeyEnvelope *crypto.PasswordEnvelope `json:"secret_key_envelope"`
}

// 把请求段翻译成服务层入参；不含凭据——明文凭据必须先过口令传输模式闸门，直接抄进来等于绕过闸门。
func (r SetupStorageRequest) StorageInput() servicesegment.StorageInput {
	return servicesegment.StorageInput{
		Driver: r.Driver,
		Local:  servicesegment.StorageLocalInput{Root: r.Local.Root},
		S3: servicesegment.StorageS3Input{
			Endpoint:  r.S3.Endpoint,
			Region:    r.S3.Region,
			Bucket:    r.S3.Bucket,
			PathStyle: r.S3.PathStyle,
		},
	}
}

type SetupLDAPRequest struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	DC          string `json:"dc"`
	UserSegment string `json:"user_segment"`
	StartTLS    bool   `json:"start_tls"`
	AllowCreate bool   `json:"allow_create"`
	TimeoutSec  *int   `json:"timeout_sec"`
	// 测试专用账号（不落库、不进配置）：LDAP 测试要用真实账号跑一次登录 bind，
	// 只测连通性测不出「口令不对」「DN 拼错」「目录里没这个账号」；只用于 POST /setup/test/ldap。
	TestUsername string  `json:"test_username"`
	Password     *string `json:"password"`
	// 与 password 二选一：放行哪一种由口令传输模式闸门决定。
	Envelope *crypto.PasswordEnvelope `json:"envelope"`
}

// 把请求段翻译成服务层入参；不含测试口令——明文口令必须先过口令传输模式闸门。
func (r SetupLDAPRequest) LDAPInput() servicesegment.LDAPInput {
	return servicesegment.LDAPInput{
		Enabled:      r.Enabled,
		URL:          r.URL,
		DC:           r.DC,
		UserSegment:  r.UserSegment,
		StartTLS:     r.StartTLS,
		AllowCreate:  r.AllowCreate,
		TimeoutSec:   r.TimeoutSec,
		TestUsername: r.TestUsername,
	}
}

type SetupMailRequest struct {
	SMTPHost     string  `json:"smtp_host"`
	SMTPPort     string  `json:"smtp_port"`
	SMTPUsername string  `json:"smtp_username"`
	SMTPPassword *string `json:"smtp_password"`
	// 与 smtp_password 二选一：放行哪一种由口令传输模式闸门决定。
	SMTPPasswordEnvelope *crypto.PasswordEnvelope `json:"smtp_password_envelope"`
	SMTPSecurity         string                   `json:"smtp_security"`
	FromAddress          string                   `json:"from_address"`
}

func (r SetupMailRequest) MailInput() servicesegment.MailInput {
	return servicesegment.MailInput{
		SMTPHost:     r.SMTPHost,
		SMTPPort:     r.SMTPPort,
		SMTPUsername: r.SMTPUsername,
		SMTPSecurity: r.SMTPSecurity,
		FromAddress:  r.FromAddress,
	}
}
