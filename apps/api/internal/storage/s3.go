package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

type S3Options struct {
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	PathStyle bool
	Secure    bool
	// Logger 记后端内部的降级（如判重查询失败仍按新对象写入）；nil 时用 slog.Default()。
	Logger *slog.Logger
}

type S3 struct {
	store  objectStore
	bucket string
	// 从错误信息里清洗掉的片段：凭据、桶名、端点主机。
	secrets []string
	log     *slog.Logger
}

// s3Credentials 解析 S3 凭据：两把钥匙都填用静态凭据，都留空走环境变量与实例角色链，
// 只填一把是配置错误（minio-go 遇到 nil Creds 会在首次请求时解引用空指针）。
func s3Credentials(accessKey, secretKey string) (*credentials.Credentials, error) {
	switch {
	case accessKey != "" && secretKey != "":
		return credentials.NewStaticV4(accessKey, secretKey, ""), nil
	case accessKey != "" || secretKey != "":
		return nil, fmt.Errorf("storage.s3.access_key 与 storage.s3.secret_key 必须同时配置或同时留空")
	default:
		return credentials.NewChainCredentials([]credentials.Provider{
			&credentials.EnvAWS{},
			&credentials.EnvMinio{},
			&credentials.IAM{},
		}), nil
	}
}

// 抽成接口只为测试注入假实现。
type objectStore interface {
	put(ctx context.Context, bucket, key string, r io.Reader, size int64) error
	get(ctx context.Context, bucket, key string) (io.ReadCloser, error)
	remove(ctx context.Context, bucket, key string) error
	stat(ctx context.Context, bucket, key string) (int64, error)
	list(ctx context.Context, bucket, prefix string, fn func(key string) error) error
}

func NewS3(o S3Options) (*S3, error) {
	if o.Bucket == "" {
		return nil, fmt.Errorf("storage.s3.bucket 不能为空")
	}
	host, secure, err := splitEndpoint(o.Endpoint, o.Secure)
	if err != nil {
		return nil, err
	}
	creds, err := s3Credentials(o.AccessKey, o.SecretKey)
	if err != nil {
		return nil, err
	}
	opts := &minio.Options{
		Secure:       secure,
		Region:       o.Region,
		BucketLookup: bucketLookup(o.PathStyle),
		Creds:        creds,
	}
	client, err := minio.New(host, opts)
	if err != nil {
		return nil, fmt.Errorf("连接对象存储 %q: %w", host, err)
	}
	return &S3{
		store:   &minioStore{client: client},
		bucket:  o.Bucket,
		secrets: []string{o.AccessKey, o.SecretKey, o.Bucket, host},
		log:     o.Logger,
	}, nil
}

func (s *S3) logger() *slog.Logger {
	if s.log == nil {
		return slog.Default()
	}
	return s.log
}

func (s *S3) Driver() string { return "s3" }

// 按 S3 协议错误码判定，不按 SDK 错误文本（会随版本变）。
var s3AuthErrorCodes = map[string]bool{
	"AccessDenied":            true,
	"InvalidAccessKeyId":      true,
	"SignatureDoesNotMatch":   true,
	"InvalidSecurity":         true,
	"AccountProblem":          true,
	"CredentialsNotSupported": true,
}

// 参数填错误重试也没用，与「连不上」分开。
var s3InvalidParamErrorCodes = map[string]bool{
	"InvalidBucketName":    true,
	"InvalidArgument":      true,
	"InvalidRequest":       true,
	"InvalidObjectName":    true,
	"InvalidPart":          true,
	"InvalidRange":         true,
	"InvalidRegion":        true,
	"InvalidBucketState":   true,
	"MissingContentLength": true,
}

func IsAuthFailure(err error) bool {
	return s3ErrorCodeIn(err, s3AuthErrorCodes)
}

func IsInvalidParams(err error) bool {
	return s3ErrorCodeIn(err, s3InvalidParamErrorCodes)
}

// 提前挡住 SDK 无协议错误码可认的桶名错误。
func ValidateBucketName(bucket string) error {
	if err := s3utils.CheckValidBucketName(bucket); err != nil {
		return fmt.Errorf("桶名不合法: %w", err)
	}
	return nil
}

func s3ErrorCodeIn(err error, codes map[string]bool) bool {
	var resp minio.ErrorResponse
	if !errors.As(err, &resp) {
		return false
	}
	return codes[resp.Code]
}

// 先把内容落到临时文件算出摘要：摘要决定对象键，键定下来才能判断这份内容是不是已经在桶里。
// 直接流式上传的话键只能事后才知道。
func (s *S3) Put(ctx context.Context, r io.Reader, size int64, meta PutMeta) (Blob, error) {
	tmp, err := os.CreateTemp("", "lc-s3-upload-*")
	if err != nil {
		return Blob{}, fmt.Errorf("建临时文件: %w", err)
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()

	counter := &hashCounter{h: sha256.New()}
	written, err := io.Copy(io.MultiWriter(tmp, counter), r)
	if err != nil {
		return Blob{}, fmt.Errorf("读入文件内容: %w", err)
	}
	if size >= 0 && written != size {
		return Blob{}, fmt.Errorf("文件内容长度 = %d, 与声明的 %d 不符", written, size)
	}
	checksum := hex.EncodeToString(counter.h.Sum(nil))
	key := BlobKey(checksum)

	// 桶里已有这个键就是同一份字节，不重复上传。
	// 查失败（权限不足、桶没建好、网络抖动）不等于对象不存在：照样写——键由内容摘要决定，
	// 写同一个键就是同一份字节；而因为查不到就拒绝写，会让只给了写权限的凭据传不了文件。
	if _, statErr := s.store.stat(ctx, s.bucket, key); statErr == nil {
		return Blob{Key: key, ChecksumSHA256: checksum, Size: written}, nil
	} else if !isS3NotFound(statErr) {
		s.logger().Warn("查对象失败，仍按新对象写入", "key", key, "err", s.scrubError(statErr))
	}

	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return Blob{}, fmt.Errorf("回到临时文件开头: %w", err)
	}
	sent := &countingReader{r: tmp}
	if err := s.store.put(ctx, s.bucket, key, sent, written); err != nil {
		return Blob{}, fmt.Errorf("写对象 %q: %w", key, s.scrubError(err))
	}
	// SDK 会静默截掉超出声明长度的内容，须自己核对。
	if sent.n != written {
		return Blob{}, fmt.Errorf("对象 %q 实际写入 %d 字节, 与预期 %d 不符", key, sent.n, written)
	}
	return Blob{Key: key, ChecksumSHA256: checksum, Size: written, Created: true}, nil
}

// 桶里没有这个键：S3 用协议错误码表示不存在，不看错误文本。
func isS3NotFound(err error) bool {
	var resp minio.ErrorResponse
	if !errors.As(err, &resp) {
		return false
	}
	return resp.StatusCode == 404 ||
		resp.Code == "NoSuchKey" || resp.Code == "NoSuchObject" || resp.Code == "NotFound"
}

func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := s.store.get(ctx, s.bucket, key)
	if err != nil {
		return nil, fmt.Errorf("读对象 %q: %w", key, s.scrubError(err))
	}
	return rc, nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	if err := s.store.remove(ctx, s.bucket, key); err != nil {
		return fmt.Errorf("删对象 %q: %w", key, s.scrubError(err))
	}
	return nil
}

// 不重算摘要，摘要以 files 表里存的为准。
func (s *S3) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	size, err := s.store.stat(ctx, s.bucket, key)
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("取对象 %q 的信息: %w", key, s.scrubError(err))
	}
	return ObjectInfo{Size: size}, nil
}

func (s *S3) List(ctx context.Context, prefix string, fn func(key string) error) error {
	if err := s.store.list(ctx, s.bucket, prefix, fn); err != nil {
		return fmt.Errorf("列对象 %q: %w", prefix, s.scrubError(err))
	}
	return nil
}

// 把 SDK 错误里的凭据、桶名与主机名换成 ***，保留错误原因。
func (s *S3) scrubError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, secret := range s.secrets {
		if secret == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, "***")
	}
	if msg == err.Error() {
		return err
	}
	return &scrubbedError{msg: msg, err: err}
}

// 保留原始错误，errors.Is / As 仍可用。
type scrubbedError struct {
	msg string
	err error
}

func (e *scrubbedError) Error() string { return e.msg }

func (e *scrubbedError) Unwrap() error { return e.err }

// minio-go 客户端自己管连接池。
func (s *S3) Close() error { return nil }

type minioStore struct{ client *minio.Client }

func (m *minioStore) put(ctx context.Context, bucket, key string, r io.Reader, size int64) error {
	_, err := m.client.PutObject(ctx, bucket, key, r, size, minio.PutObjectOptions{})
	return err
}

func (m *minioStore) get(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	obj, err := m.client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	// GetObject 是惰性的：先 HEAD 一次，缺对象当场报错。
	if _, err := obj.Stat(); err != nil {
		return nil, errors.Join(err, obj.Close())
	}
	return obj, nil
}

func (m *minioStore) remove(ctx context.Context, bucket, key string) error {
	return m.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})
}

func (m *minioStore) stat(ctx context.Context, bucket, key string) (int64, error) {
	info, err := m.client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, err
	}
	return info.Size, nil
}

func (m *minioStore) list(ctx context.Context, bucket, prefix string, fn func(key string) error) error {
	for obj := range m.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{
		Prefix:    prefix,
		Recursive: true,
	}) {
		if obj.Err != nil {
			return obj.Err
		}
		if err := fn(obj.Key); err != nil {
			return err
		}
	}
	return nil
}

type hashCounter struct {
	h hash.Hash
	n int64
}

func (c *hashCounter) Write(p []byte) (int, error) {
	n, err := c.h.Write(p)
	c.n += int64(n)
	return n, err
}

// countingReader 数实际被读走的字节，用来核对 SDK 有没有把内容截短。
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// 带 scheme 时以 scheme 为准，不带时用 secure。
func splitEndpoint(endpoint string, secure bool) (host string, useTLS bool, err error) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return "", false, fmt.Errorf("storage.s3.endpoint 不能为空")
	}
	if !strings.Contains(ep, "://") {
		if strings.ContainsAny(ep, "/?#") {
			return "", false, fmt.Errorf("endpoint 格式不正确：%q", endpoint)
		}
		return ep, secure, nil
	}
	u, perr := url.Parse(ep)
	if perr != nil {
		return "", false, fmt.Errorf("endpoint 格式不正确：%w", perr)
	}
	if u.Host == "" {
		return "", false, fmt.Errorf("endpoint 缺少主机名：%q", endpoint)
	}
	if u.Path != "" && u.Path != "/" {
		return "", false, fmt.Errorf("endpoint 不能带路径：%q", endpoint)
	}
	switch u.Scheme {
	case "https":
		return u.Host, true, nil
	case "http":
		return u.Host, false, nil
	default:
		return "", false, fmt.Errorf("endpoint 的协议只能是 http 或 https：%q", endpoint)
	}
}

func bucketLookup(pathStyle bool) minio.BucketLookupType {
	if pathStyle {
		return minio.BucketLookupPath
	}
	return minio.BucketLookupDNS
}
