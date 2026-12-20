package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/ldap"
	"github.com/lau6code/lc-base/apps/api/internal/mail"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	"github.com/lau6code/lc-base/apps/api/internal/storage"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

type StorageTestResult struct {
	// 软失败：连不上时返回 OK=false 并把原因写进 Warnings，不堵死向导（管理网可能访问不到对象存储）。
	OK        bool     `json:"ok"`
	Detail    string   `json:"detail"`
	LatencyMS int64    `json:"latency_ms"`
	Warnings  []string `json:"warnings"`
}

// TestDatabase 连不上必然初始化失败。
func (s *SetupService) TestDatabase(ctx context.Context, in servicesegment.DatabaseInput) error {
	target := targetFromInput(in, s.databasePassword(in))
	if err := target.Validate(); err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidProbeInput, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// store.Open 会跑迁移：连得上但建不出表的库同样起不来实例。
	db, err := store.Open(target, store.PoolOptions{MaxOpen: 20, MaxIdle: 10})
	if err != nil {
		return fmt.Errorf("%w: 连接数据库（%s）: %w", faults.ErrProbeFailed, target.Driver, err)
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("%w: 关闭测试连接: %w", faults.ErrProbeFailed, err)
	}
	return nil
}

// TestCache 选了 redis 却连不上，重启后实例起不来。
func (s *SetupService) TestCache(ctx context.Context, in servicesegment.CacheInput) (err error) {
	switch strings.TrimSpace(in.Driver) {
	case "local", "":
		return nil
	case "redis":
	default:
		return fmt.Errorf("%w: 缓存后端非法: %q（支持 local|redis）",
			faults.ErrInvalidProbeInput, in.Driver)
	}
	if in.Redis.DB == nil {
		return fmt.Errorf("%w: 选了 redis 就必须填 cache.redis.db（没有默认 0）",
			faults.ErrInvalidProbeInput)
	}
	host, port, err := servicesegment.RedisHostPort(in.Redis)
	if err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidProbeInput, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	redisPassword := s.redisPassword(in.Redis)
	r, err := cache.NewRedis(cache.RedisOptions{
		Host:     host,
		Port:     port,
		Password: redisPassword,
		DB:       *in.Redis.DB,
		Prefix:   in.Redis.Prefix,
	})
	if err != nil {
		return err
	}
	defer func() {
		if cerr := r.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("%w: 关闭测试连接: %w", faults.ErrProbeFailed, cerr))
		}
	}()
	if err := r.Ping(ctx); err != nil {
		return fmt.Errorf("%w: ping Redis %s: %w", faults.ErrProbeFailed, net.JoinHostPort(host, strconv.Itoa(port)), err)
	}
	return nil
}

// TestStorage 软失败：失败证据放 OK=false 与 Warnings，不阻断向导；凭据只给一半是参数错误，直接报错。
func (s *SetupService) TestStorage(ctx context.Context, in servicesegment.StorageInput) (*StorageTestResult, error) {
	driver := strings.TrimSpace(in.Driver)
	switch driver {
	case "local", "db", "s3":
	default:
		return nil, fmt.Errorf("%w: 存储后端非法: %q（支持 local|db|s3）",
			faults.ErrInvalidProbeInput, driver)
	}
	start := time.Now()
	res, err := s.probeStorage(ctx, driver, in)
	if err != nil {
		if errors.Is(err, errS3CredentialPair) {
			return nil, err
		}
		return &StorageTestResult{
			OK:        false,
			Detail:    fmt.Sprintf("%s 后端不可用", driver),
			LatencyMS: time.Since(start).Milliseconds(),
			Warnings:  []string{err.Error()},
		}, nil
	}
	res.LatencyMS = time.Since(start).Milliseconds()
	return res, nil
}

func (s *SetupService) probeStorage(ctx context.Context, driver string, in servicesegment.StorageInput) (*StorageTestResult, error) {
	switch driver {
	case "local":
		return s.probeStorageLocal(ctx, in)
	case "db":
		return s.probeStorageDB(ctx, in)
	default:
		return s.probeStorageS3(ctx, in)
	}
}

func (s *SetupService) probeStorageLocal(ctx context.Context, in servicesegment.StorageInput) (res *StorageTestResult, err error) {
	root := strings.TrimSpace(in.Local.Root)
	if root == "" {
		return nil, fmt.Errorf("local 后端需要根目录（storage.local.root）")
	}
	st, err := storage.New(storage.Options{
		Driver: "local",
		Local:  storage.LocalOptions{Root: root},
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("关闭测试连接: %w", cerr))
		}
	}()
	key := storage.GenerateKey(time.Now())
	content := []byte("lc-base 初始化向导存储连通性测试")
	if err := putGetDelete(ctx, st, key, content, storage.PutMeta{}); err != nil {
		return nil, err
	}
	return &StorageTestResult{OK: true, Detail: "本地文件系统可用", Warnings: []string{}}, nil
}

// 先建 files 行拿 file_id（file_contents 外键引用它），最后两行都删；走存储层验证后端可用性。
func (s *SetupService) probeStorageDB(ctx context.Context, in servicesegment.StorageInput) (res *StorageTestResult, err error) {
	if s.db == nil {
		return nil, fmt.Errorf("初始化向导未接线数据库句柄")
	}
	st, err := storage.New(storage.Options{Driver: "db", DB: storage.DBOptions{DB: s.db}})
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("关闭测试连接: %w", cerr))
		}
	}()

	key := storage.GenerateKey(time.Now())
	content := []byte("lc-base 初始化向导存储连通性测试")
	sum := sha256.Sum256(content)
	checksum := hex.EncodeToString(sum[:])
	file := &domain.File{
		StorageKey:     key,
		Backend:        "db",
		Filename:       "setup-probe",
		ContentType:    "text/plain",
		SizeBytes:      int64(len(content)),
		ChecksumSHA256: checksum,
	}
	if err := s.db.CreateFile(ctx, file, nil); err != nil {
		return nil, fmt.Errorf("建测试文件行: %w", err)
	}
	fileID := file.ID
	defer func() {
		// 测试行必须删掉：DeleteFile 会连 file_contents 一起清。
		if derr := s.db.DeleteFile(ctx, fileID); derr != nil {
			err = errors.Join(err, fmt.Errorf("清理测试文件行 %d: %w", fileID, derr))
		}
	}()

	if err := putGetDelete(ctx, st, key, content, storage.PutMeta{FileID: fileID}); err != nil {
		return nil, err
	}
	return &StorageTestResult{OK: true, Detail: "数据库 BLOB 后端可用", Warnings: []string{}}, nil
}

// 存储层没导出 HeadBucket，用写入代替问桶是否存在（桶不存在时写入必失败）。
func (s *SetupService) probeStorageS3(ctx context.Context, in servicesegment.StorageInput) (res *StorageTestResult, err error) {
	if strings.TrimSpace(in.S3.Bucket) == "" {
		return nil, fmt.Errorf("s3 后端需要桶名（storage.s3.bucket）")
	}
	accessKey, secretKey, err := s.s3Credentials(in.S3)
	if err != nil {
		return nil, err
	}
	st, err := storage.New(storage.Options{
		Driver: "s3",
		S3: storage.S3Options{
			Endpoint:  strings.TrimSpace(in.S3.Endpoint),
			Region:    strings.TrimSpace(in.S3.Region),
			Bucket:    strings.TrimSpace(in.S3.Bucket),
			AccessKey: accessKey,
			SecretKey: secretKey,
			PathStyle: in.S3.PathStyle,
		},
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("关闭测试连接: %w", cerr))
		}
	}()

	warnings := []string{}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(in.S3.Endpoint)), "http://") {
		warnings = append(warnings, "endpoint 使用 http://，凭据以明文传输")
	}
	key := storage.GenerateKey(time.Now())
	content := []byte("lc-base 初始化向导存储连通性测试")
	if err := putGetDelete(ctx, st, key, content, storage.PutMeta{}); err != nil {
		return nil, err
	}
	return &StorageTestResult{OK: true, Detail: "对象存储可用", Warnings: warnings}, nil
}

func putGetDelete(ctx context.Context, st storage.Storage, key string, content []byte, meta storage.PutMeta) error {
	sum, err := st.Put(ctx, key, bytes.NewReader(content), int64(len(content)), meta)
	if err != nil {
		return fmt.Errorf("写测试对象: %w", err)
	}
	want := sha256.Sum256(content)
	if sum != hex.EncodeToString(want[:]) {
		return fmt.Errorf("写测试对象的摘要不对（期望 %s，实际 %s）",
			hex.EncodeToString(want[:]), sum)
	}
	rc, err := st.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("读测试对象: %w", err)
	}
	got, err := io.ReadAll(rc)
	if cerr := rc.Close(); cerr != nil {
		return errors.Join(fmt.Errorf("读测试对象: %w", err), fmt.Errorf("关闭测试对象: %w", cerr))
	}
	if err != nil {
		return fmt.Errorf("读测试对象: %w", err)
	}
	if !bytes.Equal(got, content) {
		return fmt.Errorf("读回来的测试对象内容不对（期望 %d 字节，实际 %d 字节）", len(content), len(got))
	}
	if err := st.Delete(ctx, key); err != nil {
		return fmt.Errorf("删测试对象: %w", err)
	}
	return nil
}

// TestMail 配了邮件服务却发不出信，登录验证码就发不出去；失败分为连不上 / 认证失败 / 发不出去三类。
func (s *SetupService) TestMail(ctx context.Context, in servicesegment.MailInput, recipient string) error {
	if strings.TrimSpace(recipient) == "" {
		return fmt.Errorf("%w: 缺少测试收件人（recipient）", faults.ErrInvalidProbeInput)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	password := s.effectiveCredential(in.SMTPPassword, func(c *config.Config) string {
		return c.Mail.SMTPPassword
	})
	cfg, err := mailConfigFromInput(in, password)
	if err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidProbeInput, err)
	}
	if err := mail.Send(ctx, cfg, strings.TrimSpace(recipient),
		"lc-base 初始化向导连通性测试",
		"这是一封初始化向导的连通性测试邮件：收到即说明 SMTP 参数可用。"); err != nil {
		return faults.ClassifyMailProbeError(err)
	}
	return nil
}

// TestLDAP 测不通就是登不上；失败同时包 faults.ErrProbeFailed 与 ldap 包哨兵，供调用方区分「凭据无效」与「目录不可达」。
func (s *SetupService) TestLDAP(ctx context.Context, in servicesegment.LDAPInput) error {
	url := strings.TrimSpace(in.URL)
	if url == "" {
		return fmt.Errorf("LDAP 需要目录地址（ldap.url）")
	}
	username := strings.TrimSpace(in.TestUsername)
	if username == "" {
		return fmt.Errorf("LDAP 需要测试账号（test_username）")
	}
	if in.TestPassword == "" {
		return fmt.Errorf("LDAP 需要测试口令（test_password）")
	}
	timeout := 5 * time.Second
	if in.TimeoutSec != nil {
		timeout = time.Duration(*in.TimeoutSec) * time.Second
	}
	c := s.ldapAuthenticatorOf(ldap.Config{
		URL:         url,
		DC:          strings.TrimSpace(in.DC),
		UserSegment: strings.TrimSpace(in.UserSegment),
		StartTLS:    in.StartTLS,
		Timeout:     timeout,
	})
	// 走与登录同一条路径（bind + 读目录属性）：只测 bind 会放行登录仍 503 的实例。
	if _, err := c.Profile(ctx, username, in.TestPassword); err != nil {
		return fmt.Errorf("%w: LDAP 认证测试: %w", faults.ErrProbeFailed, err)
	}
	return nil
}

func (s *SetupService) ldapAuthenticatorOf(cfg ldap.Config) ldap.Authenticator {
	if s.ldapAuthenticator != nil {
		return s.ldapAuthenticator(cfg)
	}
	return ldap.New(cfg)
}
