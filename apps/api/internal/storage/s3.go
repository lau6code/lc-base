package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/url"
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
}

type S3 struct {
	store  objectStore
	bucket string
	// 从错误信息里清洗掉的片段：凭据、桶名、端点主机。
	secrets []string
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
	opts := &minio.Options{
		Secure:       secure,
		Region:       o.Region,
		BucketLookup: bucketLookup(o.PathStyle),
	}
	if o.AccessKey != "" || o.SecretKey != "" {
		opts.Creds = credentials.NewStaticV4(o.AccessKey, o.SecretKey, "")
	}
	client, err := minio.New(host, opts)
	if err != nil {
		return nil, fmt.Errorf("连接对象存储 %q: %w", host, err)
	}
	return &S3{
		store:   &minioStore{client: client},
		bucket:  o.Bucket,
		secrets: []string{o.AccessKey, o.SecretKey, o.Bucket, host},
	}, nil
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

// 本地算摘要：S3 的 ETag 不是 sha256。
func (s *S3) Put(ctx context.Context, key string, r io.Reader, size int64, meta PutMeta) (string, error) {
	counter := &hashCounter{h: sha256.New()}
	if err := s.store.put(ctx, s.bucket, key, io.TeeReader(r, counter), size); err != nil {
		return "", fmt.Errorf("写对象 %q: %w", key, s.scrubError(err))
	}
	// SDK 会静默截掉超出声明长度的内容，须自己核对。
	if size >= 0 && counter.n != size {
		return "", fmt.Errorf("对象 %q 实际写入 %d 字节, 与声明的 %d 不符", key, counter.n, size)
	}
	var probe [1]byte
	n, err := r.Read(probe[:])
	if n > 0 {
		return "", fmt.Errorf("对象 %q 的内容比声明的 %d 字节长", key, size)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("读对象 %q 的内容: %w", key, err)
	}
	return hex.EncodeToString(counter.h.Sum(nil)), nil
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
