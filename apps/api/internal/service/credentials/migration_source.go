package credentials

// 迁移的「源」是当前生效实例，「目标」是备份配置指向的新地方；两者相同必须挡住，否则数据库段会删光生效实例的表。
// 判定要归一化路径、回环地址、默认端口与 schema，不能只比配置字符串。

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

type SameTargetError struct {
	Source string
	Target string
}

func (e *SameTargetError) Error() string {
	return fmt.Sprintf("%s：源与目标都是 %s", faults.ErrMigrationTargetIsSource, e.Source)
}

func (e *SameTargetError) Unwrap() error { return faults.ErrMigrationTargetIsSource }

// sameDatabasePlace 判断源库与目标库是不是同一个地方，并返回双方位置描述。
func sameDatabasePlace(live, target config.DatabaseConfig) (bool, string, string) {
	source := describeDatabasePlace(live)
	dest := describeDatabasePlace(target)
	if live.Driver != target.Driver {
		return false, source, dest
	}
	switch live.Driver {
	case "sqlite":
		return sameFilePlace(live.SQLitePath, target.SQLitePath), source, dest
	default:
		return sameServerPlace(live, target), source, dest
	}
}

func sameStoragePlace(live, target config.StorageConfig) (bool, string, string) {
	source := describeStoragePlace(live)
	dest := describeStoragePlace(target)
	if live.Driver != target.Driver {
		return false, source, dest
	}
	switch target.Driver {
	case "s3":
		return sameS3Place(live.S3, target.S3), source, dest
	case "db":
		// db 后端就是当前这个库，永远是同一个地方。
		return true, source, dest
	default:
		return sameFilePlace(live.Local.Root, target.Local.Root), source, dest
	}
}

// sameFilePlace 判断两个路径是不是同一个地方：先比解析后的绝对路径，
// 再比文件系统身份（同一份文件可能挂在不同路径下：软链、bind mount）。
func sameFilePlace(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	ra, rb := resolvePath(a), resolvePath(b)
	if ra != "" && ra == rb {
		return true
	}
	statA, err := os.Stat(a)
	if err != nil {
		return false
	}
	statB, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(statA, statB)
}

// resolvePath 把路径解析成绝对路径并解开目录软链（文件本身的软链交给 os.Stat 比）。
func resolvePath(p string) string {
	abs, err := filepath.Abs(strings.TrimSpace(p))
	if err != nil {
		return ""
	}
	dir, base := filepath.Split(abs)
	if resolved, err := filepath.EvalSymlinks(strings.TrimSpace(dir)); err == nil {
		abs = filepath.Join(resolved, base)
	}
	return filepath.Clean(abs)
}

func sameServerPlace(a, b config.DatabaseConfig) bool {
	if normalizeHost(a.Host) != normalizeHost(b.Host) {
		return false
	}
	if normalizePort(a.Driver, a.Port) != normalizePort(b.Driver, b.Port) {
		return false
	}
	if !sameDatabaseName(a.Driver, a.Name, b.Name) {
		return false
	}
	return normalizeSchema(a.Schema) == normalizeSchema(b.Schema)
}

// normalizeHost 归一主机名：大小写无关；localhost 与回环地址是同一台机器。
func normalizeHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	switch h {
	case "localhost", "127.0.0.1", "::1", "0:0:0:0:0:0:0:1":
		return "loopback"
	}
	return h
}

// normalizePort 归一端口：留空用驱动默认端口，空串与默认端口是同一个地方。
func normalizePort(driver, port string) string {
	p := strings.TrimSpace(port)
	p = strings.TrimPrefix(p, ":")
	if p == "" {
		switch driver {
		case "mysql":
			return "3306"
		case "postgres":
			return "5432"
		}
		return ""
	}
	return p
}

// sameDatabaseName 归一库名：postgres 的未加引号标识符会折成小写，mysql 在 Linux 上区分大小写。
func sameDatabaseName(driver, a, b string) bool {
	na, nb := strings.TrimSpace(a), strings.TrimSpace(b)
	if driver == "postgres" {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

// normalizeSchema 归一 schema：postgres 留空即 public。
func normalizeSchema(schema string) string {
	s := strings.TrimSpace(schema)
	if s == "" {
		return "public"
	}
	return s
}

func sameS3Place(a, b config.S3Storage) bool {
	if endpointHostPort(a.Endpoint) != endpointHostPort(b.Endpoint) {
		return false
	}
	if a.Bucket != b.Bucket {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(a.Region), strings.TrimSpace(b.Region)) {
		return false
	}
	return a.PathStyle == b.PathStyle
}

// endpointHostPort 取对象存储地址的主机与端口（忽略 scheme：同一台服务器换协议仍是同一个地方）。
func endpointHostPort(endpoint string) string {
	e := strings.TrimSpace(endpoint)
	if e == "" {
		return ""
	}
	parsed, err := url.Parse(e)
	if err != nil || parsed.Host == "" {
		// 没写 scheme 的地址（minio:9000）按 host:port 整体处理。
		return normalizeHostPort(e)
	}
	return normalizeHostPort(parsed.Host)
}

func normalizeHostPort(hostPort string) string {
	hp := strings.ToLower(strings.TrimSpace(hostPort))
	host, port, found := strings.Cut(hp, ":")
	if !found {
		return normalizeHost(host)
	}
	return normalizeHost(host) + ":" + port
}

func describeStoragePlace(cfg config.StorageConfig) string {
	switch cfg.Driver {
	case "s3":
		return fmt.Sprintf("s3:%s@%s", cfg.S3.Bucket, endpointHostPort(cfg.S3.Endpoint))
	case "db":
		return "db"
	default:
		return "local:" + resolvePath(cfg.Local.Root)
	}
}
