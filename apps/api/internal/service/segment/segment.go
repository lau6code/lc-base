// Package segment 是数据库、缓存、存储、LDAP、邮件的连接参数段，初始化向导与备份凭据共用；nil 表示「没填」，与显式空串不同。

package segment

import (
	"fmt"
	"strconv"
	"strings"
)

type DatabaseInput struct {
	Driver     string
	SQLitePath string
	Host       string
	Port       string
	Username   string
	// nil = 没填（保留当前值 / 走 env）；非 nil 含空串 = 显式给了（空串 = 显式无口令）。
	// 探测路径的没填回退当前生效值，提交路径的没填不写配置。
	Password *string
	Name     string
	Schema   string
	// 留空 = 驱动默认（pgconn 的 prefer）。
	SSLMode     string
	TablePrefix string
}
type CacheInput struct {
	Driver string
	Local  CacheLocalInput
	Redis  CacheRedisInput
}
type CacheLocalInput struct {
	// nil = 没填：0 会被设置层判越界，没填不该覆盖当前值。
	MaxEntries *int
}
type CacheRedisInput struct {
	Host string
	// host 与 port 分开收，不接受整条 host:port；校验在 redisHostPort。
	Port     string
	Password *string
	// 选 redis 时必填，没有默认 0：共享 Redis 上 db 0 常被别的应用占用。
	DB     *int
	Prefix string
}

// 端口必须是 1..65535：非法端口交给 go-redis 只得到拨号失败，分不清是端口填错还是 Redis 没开。
func RedisHostPort(in CacheRedisInput) (string, int, error) {
	host := strings.TrimSpace(in.Host)
	if host == "" {
		return "", 0, fmt.Errorf("redis 需要主机地址（cache.redis.host）")
	}
	port := strings.TrimSpace(in.Port)
	if port == "" {
		return "", 0, fmt.Errorf("redis 需要端口（cache.redis.port）")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", 0, fmt.Errorf("redis 端口非法: %q（必须是 1..65535 的整数）", port)
	}
	return host, n, nil
}

type StorageInput struct {
	Driver string
	Local  StorageLocalInput
	S3     StorageS3Input
}
type StorageLocalInput struct {
	Root string
}
type StorageS3Input struct {
	Endpoint string
	Region   string
	Bucket   string
	// nil = 没填（走 env）。
	AccessKey *string
	// nil = 没填（走 env）。
	SecretKey *string
	// MinIO / Ceph 必为 true。
	PathStyle bool
}

// 构造「显式给了这个值」的入参：nil 与空串语义不同（没填 vs 显式空）。
func StrPtr(s string) *string { return &s }

type LDAPInput struct {
	Enabled     bool
	URL         string
	DC          string
	UserSegment string
	StartTLS    bool
	AllowCreate bool
	// nil = 没填（保留当前值）。
	TimeoutSec *int
	// 仅用于当次认证测试，不是配置。
	TestUsername string
	TestPassword string
}

// 没开邮件服务时这段为 nil，不会抹掉已有邮件配置。
type MailInput struct {
	SMTPHost     string
	SMTPPort     string
	SMTPUsername string
	// nil = 没填（保留当前值）。
	SMTPPassword *string
	SMTPSecurity string
	FromAddress  string
}
