package credentials

// 把一段服务配置写进备份配置文件，不动生效配置；字段与初始化向导同段一致。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/ldap"
	"github.com/lau6code/lc-base/apps/api/internal/mail"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	"github.com/lau6code/lc-base/apps/api/internal/storage"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// databaseProbeTimeout 不能太长：管理页面在同步等待这个结果。
const databaseProbeTimeout = 10 * time.Second

const s3ProbeContent = "lc-base 备份配置调整对象存储连通性测试"

// ── 各段的当前值（响应形态；口令不回显，只给"是否已设置"）────────────────

// DatabaseSection 是数据库这一段。口令不回显：留空即沿用备份里的现口令。
type DatabaseSection struct {
	Driver      string `json:"driver"`
	SQLitePath  string `json:"sqlite_path"`
	Host        string `json:"host"`
	Port        string `json:"port"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	Schema      string `json:"schema"`
	SSLMode     string `json:"ssl_mode"`
	TablePrefix string `json:"table_prefix"`
	PasswordSet bool   `json:"password_set"`
}

// CacheSection 是缓存这一段；max_entries 与 db 是指针语义（0 是合法值）。
type CacheSection struct {
	Driver string `json:"driver"`
	Local  struct {
		MaxEntries *int `json:"max_entries"`
	} `json:"local"`
	Redis struct {
		Host        string `json:"host"`
		Port        string `json:"port"`
		Prefix      string `json:"prefix"`
		DB          *int   `json:"db"`
		PasswordSet bool   `json:"password_set"`
	} `json:"redis"`
}

type StorageSection struct {
	Driver string `json:"driver"`
	Local  struct {
		Root string `json:"root"`
	} `json:"local"`
	S3 struct {
		Endpoint     string `json:"endpoint"`
		Region       string `json:"region"`
		Bucket       string `json:"bucket"`
		PathStyle    bool   `json:"path_style"`
		AccessKeySet bool   `json:"access_key_set"`
		SecretKeySet bool   `json:"secret_key_set"`
	} `json:"s3"`
}

// LDAPSection 是 LDAP 这一段；timeout_sec 是指针语义（没填 = 沿用现值）。
type LDAPSection struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	DC          string `json:"dc"`
	UserSegment string `json:"user_segment"`
	StartTLS    bool   `json:"start_tls"`
	AllowCreate bool   `json:"allow_create"`
	TimeoutSec  *int   `json:"timeout_sec"`
}

type MailSection struct {
	SMTPHost     string `json:"smtp_host"`
	SMTPPort     string `json:"smtp_port"`
	SMTPUsername string `json:"smtp_username"`
	SMTPSecurity string `json:"smtp_security"`
	FromAddress  string `json:"from_address"`
	PasswordSet  bool   `json:"password_set"`
}

type BackupSections struct {
	Database DatabaseSection `json:"database"`
	Cache    CacheSection    `json:"cache"`
	Storage  StorageSection  `json:"storage"`
	LDAP     LDAPSection     `json:"ldap"`
	Mail     MailSection     `json:"mail"`
}

// BackupSectionsOf 读出备份配置里五段的当前值；读不回来就不给，免得显示成"没有配置"。
func (s *Service) BackupSectionsOf(backupPath string) (BackupSections, error) {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return BackupSections{}, err
	}
	var out BackupSections
	out.Database = DatabaseSection{
		Driver:      cfg.Database.Driver,
		SQLitePath:  cfg.Database.SQLitePath,
		Host:        cfg.Database.Host,
		Port:        cfg.Database.Port,
		Username:    cfg.Database.Username,
		Name:        cfg.Database.Name,
		Schema:      cfg.Database.Schema,
		SSLMode:     cfg.Database.SSLMode,
		TablePrefix: cfg.Database.TablePrefix,
		PasswordSet: cfg.Database.Password != "",
	}
	out.Cache.Driver = cfg.Cache.Driver
	if cfg.Cache.Local.MaxEntries > 0 {
		entries := cfg.Cache.Local.MaxEntries
		out.Cache.Local.MaxEntries = &entries
	}
	out.Cache.Redis.Host = cfg.Cache.Redis.Host
	out.Cache.Redis.Port = strconv.Itoa(cfg.Cache.Redis.Port)
	out.Cache.Redis.Prefix = cfg.Cache.Redis.Prefix
	if cfg.Cache.Driver == "redis" {
		db := cfg.Cache.Redis.DB
		out.Cache.Redis.DB = &db
	}
	out.Cache.Redis.PasswordSet = cfg.Cache.Redis.Password != ""
	out.Storage.Driver = cfg.Storage.Driver
	out.Storage.Local.Root = cfg.Storage.Local.Root
	out.Storage.S3.Endpoint = cfg.Storage.S3.Endpoint
	out.Storage.S3.Region = cfg.Storage.S3.Region
	out.Storage.S3.Bucket = cfg.Storage.S3.Bucket
	out.Storage.S3.PathStyle = cfg.Storage.S3.PathStyle
	out.Storage.S3.AccessKeySet = cfg.Storage.S3.AccessKey != ""
	out.Storage.S3.SecretKeySet = cfg.Storage.S3.SecretKey != ""
	out.LDAP.Enabled = cfg.LDAP.Enabled
	out.LDAP.URL = cfg.LDAP.URL
	out.LDAP.DC = cfg.LDAP.DC
	out.LDAP.UserSegment = cfg.LDAP.UserSegment
	out.LDAP.StartTLS = cfg.LDAP.StartTLS
	out.LDAP.AllowCreate = cfg.LDAP.AllowCreate
	if cfg.LDAP.TimeoutSec > 0 {
		timeout := cfg.LDAP.TimeoutSec
		out.LDAP.TimeoutSec = &timeout
	}
	out.Mail.SMTPHost = cfg.Mail.SMTPHost
	out.Mail.SMTPPort = strconv.Itoa(cfg.Mail.SMTPPort)
	out.Mail.SMTPUsername = cfg.Mail.SMTPUsername
	out.Mail.SMTPSecurity = cfg.Mail.SMTPSecurity
	out.Mail.FromAddress = cfg.Mail.FromAddress
	out.Mail.PasswordSet = cfg.Mail.SMTPPassword != ""
	return out, nil
}

// ── 数据库 ────────────────────────────────────────────────────────────────

// WriteDatabaseSectionIntoBackup 把数据库这一段写进备份配置；写前先实测连通性，探测不过就不写。
func (s *Service) WriteDatabaseSectionIntoBackup(
	ctx context.Context, backupPath string, in servicesegment.DatabaseInput,
) (DatabaseSection, []string, error) {
	cfg, abs, key, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return DatabaseSection{}, nil, err
	}
	merged := mergeDatabaseSection(cfg.Database, in)
	target, err := databaseTargetOf(merged)
	if err != nil {
		return DatabaseSection{}, nil, err
	}
	if err := probeDatabase(ctx, target); err != nil {
		return DatabaseSection{}, nil, err
	}

	cfg.Database = merged
	warnings, err := s.shadowedSettingKeys(ctx, []string{
		"database.driver", "database.sqlite_path", "database.host", "database.port",
		"database.username", "database.password", "database.name", "database.schema", "database.ssl_mode",
		"database.table_prefix",
	})
	if err != nil {
		return DatabaseSection{}, nil, err
	}
	if err := writeBackupAfterRewrite(abs, cfg, key); err != nil {
		return DatabaseSection{}, nil, err
	}
	return databaseSectionOf(merged), warnings, nil
}

// TestDatabaseSection 按「备份现值 + 这次填的」实测数据库连通性，不写回备份。
func (s *Service) TestDatabaseSection(ctx context.Context, backupPath string, in servicesegment.DatabaseInput) error {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return err
	}
	target, err := databaseTargetOf(mergeDatabaseSection(cfg.Database, in))
	if err != nil {
		return err
	}
	return probeDatabase(ctx, target)
}

// mergeDatabaseSection 合成新参数与备份现值：留空沿用现值，口令给了才换，其余字段原样保留。
func mergeDatabaseSection(current config.DatabaseConfig, in servicesegment.DatabaseInput) config.DatabaseConfig {
	out := current
	out.Driver = pickNonEmpty(in.Driver, current.Driver)
	out.SQLitePath = pickNonEmpty(in.SQLitePath, current.SQLitePath)
	out.Host = pickNonEmpty(in.Host, current.Host)
	out.Port = pickNonEmpty(in.Port, current.Port)
	out.Username = pickNonEmpty(in.Username, current.Username)
	out.Name = pickNonEmpty(in.Name, current.Name)
	out.Schema = pickNonEmpty(in.Schema, current.Schema)
	out.SSLMode = pickNonEmpty(in.SSLMode, current.SSLMode)
	out.TablePrefix = pickNonEmpty(in.TablePrefix, current.TablePrefix)
	if in.Password != nil {
		out.Password = *in.Password
	}
	return out
}

func databaseSectionOf(cfg config.DatabaseConfig) DatabaseSection {
	return DatabaseSection{
		Driver:      cfg.Driver,
		SQLitePath:  cfg.SQLitePath,
		Host:        cfg.Host,
		Port:        cfg.Port,
		Username:    cfg.Username,
		Name:        cfg.Name,
		Schema:      cfg.Schema,
		SSLMode:     cfg.SSLMode,
		TablePrefix: cfg.TablePrefix,
		PasswordSet: cfg.Password != "",
	}
}

// databaseConfigOf 把句柄实际打开的位置翻成配置形状，交给同一套同库判定。
func databaseConfigOf(t store.Target) config.DatabaseConfig {
	return config.DatabaseConfig{
		Driver:      t.Driver,
		SQLitePath:  t.SQLitePath,
		Host:        t.Params.Host,
		Port:        t.Params.Port,
		Username:    t.Params.Username,
		Password:    t.Params.Password,
		Name:        t.Params.Name,
		Schema:      t.Params.Schema,
		SSLMode:     t.Params.SSLMode,
		TablePrefix: t.TablePrefix,
	}
}

func databaseTargetOf(cfg config.DatabaseConfig) (store.Target, error) {
	target := store.Target{
		Driver:      cfg.Driver,
		SQLitePath:  cfg.SQLitePath,
		TablePrefix: cfg.TablePrefix,
		Params: store.ConnParams{
			Host:     cfg.Host,
			Port:     cfg.Port,
			Username: cfg.Username,
			Password: cfg.Password,
			Name:     cfg.Name,
			Schema:   cfg.Schema,
			SSLMode:  cfg.SSLMode,
		},
	}
	if err := target.Validate(); err != nil {
		return store.Target{}, fmt.Errorf("%w: %w", faults.ErrInvalidConnParams, err)
	}
	return target, nil
}

// probeDatabase 建连接并 ping（不跑迁移）；认证失败与连不上必须区分，两者修法不同。
func probeDatabase(ctx context.Context, target store.Target) (err error) {
	db, err := target.OpenSQL()
	if err != nil {
		return faults.NewProbeError(faults.ErrDatabaseUnreachable, err.Error())
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("关闭测试连接: %w", cerr))
		}
	}()
	pingCtx, cancel := context.WithTimeout(ctx, databaseProbeTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		kind := faults.ErrDatabaseUnreachable
		if isAuthFailure(err) {
			kind = faults.ErrDatabaseAuthFailed
		}
		return faults.NewProbeError(kind, err.Error())
	}
	return nil
}

// isAuthFailure 按驱动错误码判定认证失败，不比对错误文本（文本会随版本/语言变化而漏判）。
func isAuthFailure(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		// 1045 = ER_ACCESS_DENIED_ERROR（账号或口令错）
		// 1044 = ER_DBACCESS_DENIED_ERROR（这个库没权限）
		return mysqlErr.Number == 1045 || mysqlErr.Number == 1044
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// 28P01 = invalid_password，28000 = invalid_authorization_specification
		return pgErr.Code == "28P01" || pgErr.Code == "28000"
	}
	return false
}

// ── 缓存 ──────────────────────────────────────────────────────────────────

// WriteCacheSectionIntoBackup 把缓存这一段写进备份配置；写前先 PING，探测不过就不写。
func (s *Service) WriteCacheSectionIntoBackup(
	ctx context.Context, backupPath string, in servicesegment.CacheInput,
) (CacheSection, []string, error) {
	cfg, abs, key, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return CacheSection{}, nil, err
	}
	merged, err := mergeCacheSection(cfg.Cache, in)
	if err != nil {
		return CacheSection{}, nil, err
	}
	if err := probeCache(ctx, merged); err != nil {
		return CacheSection{}, nil, err
	}

	cfg.Cache = merged
	warnings, err := s.shadowedSettingKeys(ctx, []string{
		"cache.driver", "cache.local.max_entries",
		"cache.redis.host", "cache.redis.port", "cache.redis.db",
		"cache.redis.prefix", "cache.redis.password",
	})
	if err != nil {
		return CacheSection{}, nil, err
	}
	if err := writeBackupAfterRewrite(abs, cfg, key); err != nil {
		return CacheSection{}, nil, err
	}
	return cacheSectionOf(merged), warnings, nil
}

// TestCacheSection 实测缓存连通性，不写回备份。
func (s *Service) TestCacheSection(ctx context.Context, backupPath string, in servicesegment.CacheInput) error {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return err
	}
	merged, err := mergeCacheSection(cfg.Cache, in)
	if err != nil {
		return err
	}
	return probeCache(ctx, merged)
}

// mergeCacheSection 合成缓存参数；redis 的 db 必须是合法编号，没有默认 0。
func mergeCacheSection(current config.CacheConfig, in servicesegment.CacheInput) (config.CacheConfig, error) {
	out := current
	out.Driver = pickNonEmpty(in.Driver, current.Driver)
	switch out.Driver {
	case "local", "":
		out.Local.MaxEntries = current.Local.MaxEntries
		if in.Local.MaxEntries != nil {
			out.Local.MaxEntries = *in.Local.MaxEntries
		}
		return out, nil
	case "redis":
	default:
		return config.CacheConfig{}, fmt.Errorf("%w: 缓存后端非法: %q（支持 local|redis）",
			faults.ErrInvalidConnParams, out.Driver)
	}

	host := pickNonEmpty(in.Redis.Host, current.Redis.Host)
	if host == "" {
		return config.CacheConfig{}, fmt.Errorf("%w: 需要主机地址（cache.redis.host）", faults.ErrInvalidConnParams)
	}
	port := current.Redis.Port
	if p := strings.TrimSpace(in.Redis.Port); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return config.CacheConfig{}, fmt.Errorf("%w: cache.redis.port 必须是 1..65535 的整数（实际 %q）",
				faults.ErrInvalidConnParams, p)
		}
		port = n
	}
	db := current.Redis.DB
	if in.Redis.DB != nil {
		db = *in.Redis.DB
	}
	// 从现值拷贝起步：超时与池参数等这一段不改的字段必须原样保留。
	out.Redis = current.Redis
	out.Redis.Host = host
	out.Redis.Port = port
	out.Redis.DB = db
	out.Redis.Prefix = pickNonEmpty(in.Redis.Prefix, current.Redis.Prefix)
	if in.Redis.Password != nil {
		out.Redis.Password = *in.Redis.Password
	}
	return out, nil
}

func cacheSectionOf(cfg config.CacheConfig) CacheSection {
	var out CacheSection
	out.Driver = cfg.Driver
	if cfg.Local.MaxEntries > 0 {
		entries := cfg.Local.MaxEntries
		out.Local.MaxEntries = &entries
	}
	out.Redis.Host = cfg.Redis.Host
	out.Redis.Port = strconv.Itoa(cfg.Redis.Port)
	out.Redis.Prefix = cfg.Redis.Prefix
	if cfg.Driver == "redis" {
		db := cfg.Redis.DB
		out.Redis.DB = &db
	}
	out.Redis.PasswordSet = cfg.Redis.Password != ""
	return out
}

// probeCache 实测缓存连通性：local 是进程内缓存，没有可测的东西；redis 跑一次 PING。
func probeCache(ctx context.Context, cfg config.CacheConfig) (err error) {
	if cfg.Driver != "redis" {
		return nil
	}
	r, err := cache.NewRedis(cache.RedisOptions{
		Host:     cfg.Redis.Host,
		Port:     cfg.Redis.Port,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
		Prefix:   cfg.Redis.Prefix,
		TLS:      cfg.Redis.TLS,
	})
	if err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidConnParams, err)
	}
	defer func() {
		if cerr := r.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("关闭测试连接: %w", cerr))
		}
	}()
	if err := r.Ping(ctx); err != nil {
		kind := faults.ErrRedisUnreachable
		if isRedisAuthFailure(err) {
			kind = faults.ErrRedisAuthFailed
		}
		return faults.NewProbeError(kind, err.Error())
	}
	return nil
}

// redisAuthErrorCodes 是 Redis 协议定义的认证失败错误码，不匹配错误文本（文本会随版本/语言变化）。
var redisAuthErrorCodes = []string{
	"WRONGPASS",            // 口令不对
	"NOAUTH",               // 没认证就发命令
	"NOPERM",               // 这个用户没权限
	"ERR invalid password", // Redis 6 的 ACL 报错
}

func isRedisAuthFailure(err error) bool {
	msg := err.Error()
	for _, code := range redisAuthErrorCodes {
		if strings.Contains(msg, code) {
			return true
		}
	}
	return false
}

// ── 存储 ──────────────────────────────────────────────────────────────────

// WriteStorageSectionIntoBackup 把存储这一段写进备份配置；写前先实测，探测不过就不写。
func (s *Service) WriteStorageSectionIntoBackup(
	ctx context.Context, backupPath string, in servicesegment.StorageInput,
) (StorageSection, []string, error) {
	cfg, abs, key, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return StorageSection{}, nil, err
	}
	merged, err := mergeStorageSection(cfg.Storage, in)
	if err != nil {
		return StorageSection{}, nil, err
	}
	if err := probeStorageSection(ctx, merged); err != nil {
		return StorageSection{}, nil, err
	}

	cfg.Storage = merged
	warnings, err := s.shadowedSettingKeys(ctx, []string{
		"storage.driver", "storage.local.root",
		"storage.s3.endpoint", "storage.s3.region", "storage.s3.bucket",
		"storage.s3.path_style", "storage.s3.access_key", "storage.s3.secret_key",
	})
	if err != nil {
		return StorageSection{}, nil, err
	}
	if err := writeBackupAfterRewrite(abs, cfg, key); err != nil {
		return StorageSection{}, nil, err
	}
	return storageSectionOf(merged), warnings, nil
}

// TestStorageSection 实测存储连通性，不写回备份。
func (s *Service) TestStorageSection(ctx context.Context, backupPath string, in servicesegment.StorageInput) error {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return err
	}
	merged, err := mergeStorageSection(cfg.Storage, in)
	if err != nil {
		return err
	}
	return probeStorageSection(ctx, merged)
}

// mergeStorageSection 合成存储参数；两把钥匙要么都给要么都不给。
func mergeStorageSection(current config.StorageConfig, in servicesegment.StorageInput) (config.StorageConfig, error) {
	out := config.StorageConfig{
		Driver: pickNonEmpty(in.Driver, current.Driver),
		Local:  config.LocalStorage{Root: pickNonEmpty(in.Local.Root, current.Local.Root)},
		S3: config.S3Storage{
			Endpoint:  pickNonEmpty(in.S3.Endpoint, current.S3.Endpoint),
			Region:    pickNonEmpty(in.S3.Region, current.S3.Region),
			Bucket:    pickNonEmpty(in.S3.Bucket, current.S3.Bucket),
			AccessKey: current.S3.AccessKey,
			SecretKey: current.S3.SecretKey,
			PathStyle: current.S3.PathStyle,
		},
	}
	switch out.Driver {
	case "local", "db", "s3":
	default:
		return config.StorageConfig{}, fmt.Errorf("%w: 存储后端非法: %q（支持 local|db|s3）",
			faults.ErrInvalidConnParams, out.Driver)
	}
	if in.S3.AccessKey != nil {
		out.S3.AccessKey = *in.S3.AccessKey
	}
	if in.S3.SecretKey != nil {
		out.S3.SecretKey = *in.S3.SecretKey
	}
	if (out.S3.AccessKey == "") != (out.S3.SecretKey == "") {
		return config.StorageConfig{}, fmt.Errorf("%w: access_key 与 secret_key 必须成对给",
			faults.ErrInvalidConnParams)
	}
	return out, nil
}

func storageSectionOf(cfg config.StorageConfig) StorageSection {
	var out StorageSection
	out.Driver = cfg.Driver
	out.Local.Root = cfg.Local.Root
	out.S3.Endpoint = cfg.S3.Endpoint
	out.S3.Region = cfg.S3.Region
	out.S3.Bucket = cfg.S3.Bucket
	out.S3.PathStyle = cfg.S3.PathStyle
	out.S3.AccessKeySet = cfg.S3.AccessKey != ""
	out.S3.SecretKeySet = cfg.S3.SecretKey != ""
	return out
}

// probeStorageSection 实测存储后端：local 写文件再删，s3 写对象再删；db 后端没有独立连接可测。
func probeStorageSection(ctx context.Context, cfg config.StorageConfig) error {
	switch cfg.Driver {
	case "local":
		return probeLocalStorage(ctx, cfg.Local.Root)
	case "s3":
		return probeS3(ctx, S3ConnView{
			Endpoint:  cfg.S3.Endpoint,
			Region:    cfg.S3.Region,
			Bucket:    cfg.S3.Bucket,
			PathStyle: cfg.S3.PathStyle,
			AccessKey: cfg.S3.AccessKey,
			SecretKey: cfg.S3.SecretKey,
		})
	case "db":
		return nil
	default:
		return fmt.Errorf("%w: 存储后端非法: %q（支持 local|db|s3）", faults.ErrInvalidConnParams, cfg.Driver)
	}
}

// probeLocalStorage 往根目录写一个测试文件再删掉：证明这个目录真能落文件。
func probeLocalStorage(ctx context.Context, root string) (err error) {
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("%w: 需要根目录（storage.local.root）", faults.ErrInvalidConnParams)
	}
	st, err := storage.New(storage.Options{Driver: "local", Local: storage.LocalOptions{Root: root}})
	if err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidConnParams, err)
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("关闭测试连接: %w", cerr))
		}
	}()
	key := storage.GenerateKey(time.Now())
	content := []byte("lc-base 备份配置调整连通性测试")
	if _, err := st.Put(ctx, key, strings.NewReader(string(content)), int64(len(content)), storage.PutMeta{}); err != nil {
		return faults.NewProbeError(faults.ErrS3Unreachable, err.Error())
	}
	defer func() {
		if derr := st.Delete(ctx, key); derr != nil {
			err = errors.Join(err, fmt.Errorf("清理测试文件 %s: %w", key, derr))
		}
	}()
	return nil
}

// S3ConnView 是合成后的对象存储参数；两把钥匙不序列化，不能出现在响应里。
type S3ConnView struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	PathStyle bool   `json:"path_style"`
	AccessKey string `json:"-"`
	SecretKey string `json:"-"`
}

// probeS3 写测试对象→读回→删掉：只发请求证明不了这个身份能写这个桶。
func probeS3(ctx context.Context, view S3ConnView) (err error) {
	st, err := storage.New(storage.Options{
		Driver: "s3",
		S3: storage.S3Options{
			Endpoint:  view.Endpoint,
			Region:    view.Region,
			Bucket:    view.Bucket,
			AccessKey: view.AccessKey,
			SecretKey: view.SecretKey,
			PathStyle: view.PathStyle,
		},
	})
	if err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidConnParams, err)
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("关闭测试连接: %w", cerr))
		}
	}()
	key := storage.GenerateKey(time.Now())
	content := []byte(s3ProbeContent)
	if _, err := st.Put(ctx, key, strings.NewReader(string(content)), int64(len(content)), storage.PutMeta{}); err != nil {
		return s3ProbeError(err)
	}
	defer func() {
		// 测试对象必须删掉：留着就是一条谁也说不清来源的文件。
		if derr := st.Delete(ctx, key); derr != nil {
			err = errors.Join(err, fmt.Errorf("清理测试对象 %s: %w", key, derr))
		}
	}()
	rc, err := st.Get(ctx, key)
	if err != nil {
		return s3ProbeError(err)
	}
	got, readErr := io.ReadAll(rc)
	if closeErr := rc.Close(); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("关闭测试对象: %w", closeErr))
	}
	if readErr != nil {
		return s3ProbeError(readErr)
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(got, content) {
		return faults.NewProbeError(faults.ErrS3Unreachable, fmt.Sprintf("读回来的测试对象内容不对（期望 %d 字节，实际 %d 字节）", len(content), len(got)))
	}
	return nil
}

// s3ProbeError 按 S3 协议错误码（非错误文本）分类：参数错、认证失败、连不上，修法不同。
func s3ProbeError(err error) error {
	switch {
	case storage.IsInvalidParams(err):
		return fmt.Errorf("%w: %w", faults.ErrInvalidConnParams, err)
	case storage.IsAuthFailure(err):
		return faults.NewProbeError(faults.ErrS3AuthFailed, err.Error())
	default:
		return faults.NewProbeError(faults.ErrS3Unreachable, err.Error())
	}
}

// ── LDAP ──────────────────────────────────────────────────────────────────

// WriteLDAPSectionIntoBackup 把 LDAP 这一段写进备份配置；LDAP 没有凭据可落盘，测试账号只用于当次探测。
func (s *Service) WriteLDAPSectionIntoBackup(
	ctx context.Context, backupPath string, in servicesegment.LDAPInput,
) (LDAPSection, []string, error) {
	cfg, abs, key, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return LDAPSection{}, nil, err
	}
	merged, err := mergeLDAPSection(cfg.LDAP, in)
	if err != nil {
		return LDAPSection{}, nil, err
	}

	cfg.LDAP = merged
	warnings, err := s.shadowedSettingKeys(ctx, []string{
		"ldap.enabled", "ldap.url", "ldap.dc", "ldap.user_segment",
		"ldap.start_tls", "ldap.allow_create", "ldap.timeout_sec",
	})
	if err != nil {
		return LDAPSection{}, nil, err
	}
	if err := writeBackupAfterRewrite(abs, cfg, key); err != nil {
		return LDAPSection{}, nil, err
	}
	return ldapSectionOf(merged), warnings, nil
}

// TestLDAPSection 用测试账号走与登录相同的 bind+读目录路径，不写回备份。
func (s *Service) TestLDAPSection(
	ctx context.Context, backupPath string, in servicesegment.LDAPInput,
) error {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return err
	}
	merged, err := mergeLDAPSection(cfg.LDAP, in)
	if err != nil {
		return err
	}
	if strings.TrimSpace(merged.URL) == "" {
		return fmt.Errorf("%w: 需要目录地址（ldap.url）", faults.ErrInvalidConnParams)
	}
	username := strings.TrimSpace(in.TestUsername)
	if username == "" {
		return fmt.Errorf("%w: 缺少 LDAP 测试账号（test_username）", faults.ErrInvalidConnParams)
	}
	if in.TestPassword == "" {
		return fmt.Errorf("%w: 缺少 LDAP 测试口令", faults.ErrInvalidConnParams)
	}
	client := ldap.New(ldap.Config{
		URL:         merged.URL,
		DC:          merged.DC,
		UserSegment: merged.UserSegment,
		StartTLS:    merged.StartTLS,
		Timeout:     time.Duration(merged.TimeoutSec) * time.Second,
	})
	if _, err := client.Profile(ctx, username, in.TestPassword); err != nil {
		return fmt.Errorf("%w: %w", faults.ErrProbeFailed, err)
	}
	return nil
}

// mergeLDAPSection 合成并校验 LDAP 参数，口径与 config.Validate 及设置项定义一致。
func mergeLDAPSection(current config.LDAPConfig, in servicesegment.LDAPInput) (config.LDAPConfig, error) {
	out := config.LDAPConfig{
		Enabled:     in.Enabled,
		URL:         pickNonEmpty(in.URL, current.URL),
		DC:          pickNonEmpty(in.DC, current.DC),
		UserSegment: pickNonEmpty(in.UserSegment, current.UserSegment),
		StartTLS:    in.StartTLS,
		AllowCreate: in.AllowCreate,
		TimeoutSec:  current.TimeoutSec,
	}
	if in.TimeoutSec != nil {
		out.TimeoutSec = *in.TimeoutSec
	}
	if out.TimeoutSec < 1 || out.TimeoutSec > 60 {
		return config.LDAPConfig{}, fmt.Errorf("%w: ldap.timeout_sec 必须在 1..60 之间（实际 %d）",
			faults.ErrInvalidConnParams, out.TimeoutSec)
	}
	if out.Enabled {
		if strings.TrimSpace(out.URL) == "" {
			return config.LDAPConfig{}, fmt.Errorf("%w: 启用 LDAP 时 ldap.url 必填", faults.ErrInvalidConnParams)
		}
		if n := strings.Count(out.UserSegment, "{0}"); n != 1 {
			return config.LDAPConfig{}, fmt.Errorf("%w: ldap.user_segment 必须且只能包含一个 {0} 占位符（实际 %d 个）",
				faults.ErrInvalidConnParams, n)
		}
	}
	return out, nil
}

func ldapSectionOf(cfg config.LDAPConfig) LDAPSection {
	out := LDAPSection{
		Enabled:     cfg.Enabled,
		URL:         cfg.URL,
		DC:          cfg.DC,
		UserSegment: cfg.UserSegment,
		StartTLS:    cfg.StartTLS,
		AllowCreate: cfg.AllowCreate,
	}
	if cfg.TimeoutSec > 0 {
		timeout := cfg.TimeoutSec
		out.TimeoutSec = &timeout
	}
	return out
}

// ── 邮件 ──────────────────────────────────────────────────────────────────

// WriteMailSectionIntoBackup 把邮件这一段写进备份配置；保存只校验连接与认证，不重复投递。
func (s *Service) WriteMailSectionIntoBackup(
	ctx context.Context, backupPath string, in servicesegment.MailInput, recipient string,
) (MailSection, []string, error) {
	cfg, abs, key, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return MailSection{}, nil, err
	}
	merged, err := mergeMailSection(cfg.Mail, in)
	if err != nil {
		return MailSection{}, nil, err
	}
	if err := probeMailConfig(ctx, merged, recipient); err != nil {
		return MailSection{}, nil, err
	}

	cfg.Mail = merged
	warnings, err := s.shadowedSettingKeys(ctx, []string{
		"mail.smtp_host", "mail.smtp_port", "mail.smtp_username",
		"mail.smtp_password", "mail.smtp_security", "mail.from_address",
	})
	if err != nil {
		return MailSection{}, nil, err
	}
	if err := writeBackupAfterRewrite(abs, cfg, key); err != nil {
		return MailSection{}, nil, err
	}
	return mailSectionOf(merged), warnings, nil
}

// TestMailSection 真发一封测试邮件，不写回备份。
func (s *Service) TestMailSection(ctx context.Context, backupPath string, in servicesegment.MailInput, recipient string) error {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return err
	}
	merged, err := mergeMailSection(cfg.Mail, in)
	if err != nil {
		return err
	}
	return probeMail(ctx, merged, recipient)
}

// mergeMailSection 合成参数；口令不裁空白（首尾空格有意义）。
func mergeMailSection(current config.MailConfig, in servicesegment.MailInput) (config.MailConfig, error) {
	out := config.MailConfig{
		SMTPHost:     pickNonEmpty(in.SMTPHost, current.SMTPHost),
		SMTPPort:     current.SMTPPort,
		SMTPUsername: pickNonEmpty(in.SMTPUsername, current.SMTPUsername),
		SMTPPassword: current.SMTPPassword,
		SMTPSecurity: pickNonEmpty(in.SMTPSecurity, current.SMTPSecurity),
		FromAddress:  pickNonEmpty(in.FromAddress, current.FromAddress),
	}
	if p := strings.TrimSpace(in.SMTPPort); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return config.MailConfig{}, fmt.Errorf("%w: mail.smtp_port 必须是 1..65535 的整数（实际 %q）",
				faults.ErrInvalidConnParams, p)
		}
		out.SMTPPort = n
	}
	if in.SMTPPassword != nil {
		out.SMTPPassword = *in.SMTPPassword
	}
	return out, nil
}

func mailSectionOf(cfg config.MailConfig) MailSection {
	return MailSection{
		SMTPHost:     cfg.SMTPHost,
		SMTPPort:     strconv.Itoa(cfg.SMTPPort),
		SMTPUsername: cfg.SMTPUsername,
		SMTPSecurity: cfg.SMTPSecurity,
		FromAddress:  cfg.FromAddress,
		PasswordSet:  cfg.SMTPPassword != "",
	}
}

func probeMail(ctx context.Context, cfg config.MailConfig, recipient string) error {
	err := mail.Send(ctx, mailConfigOf(cfg), recipient,
		"lc-base 备份配置调整连通性测试", "这是一封连通性测试邮件：收到即说明 SMTP 参数可用。")
	return faults.ClassifyMailProbeError(err)
}

// probeMailConfig 校验但不投递邮件（保存配置时用）。
func probeMailConfig(ctx context.Context, cfg config.MailConfig, recipient string) error {
	return faults.ClassifyMailProbeError(mail.Verify(ctx, mailConfigOf(cfg), recipient))
}

func mailConfigOf(cfg config.MailConfig) mail.Config {
	return mail.Config{
		Host:        cfg.SMTPHost,
		Port:        cfg.SMTPPort,
		Username:    cfg.SMTPUsername,
		Password:    cfg.SMTPPassword,
		Security:    cfg.SMTPSecurity,
		FromAddress: cfg.FromAddress,
	}
}

func pickNonEmpty(submitted, current string) string {
	if strings.TrimSpace(submitted) != "" {
		return submitted
	}
	return current
}
