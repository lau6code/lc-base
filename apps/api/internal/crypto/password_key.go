// 口令加密密钥库（X25519）；Redis 模式以缓存为权威源，local 模式以文件为权威源。
package crypto

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/fsatomic"
)

// 键不带命名空间前缀，Redis 后端的 cache.redis.prefix 负责这一层。
const (
	CacheKeyPasswordKey         = "password-key"
	CacheKeyPasswordNoncePrefix = "password-nonce:"
)

const passwordKeyFileMode os.FileMode = 0o600

const passwordKeyDirMode os.FileMode = 0o700

// 私钥是唯一真源，公钥随时从私钥导出。
type PasswordKeyStore struct {
	priv *ecdh.PrivateKey
	pub  []byte
	kid  string
	// 新钥匙 = 换 kid = 全体客户端解不开信封，后果只有调用方判断得了。
	generated bool
}

type PasswordKeyOptions struct {
	PrivatePath string
	// redis 模式下缓存是权威源，连不上必须启动失败（fail-closed），
	// 降级生成新密钥会让每次缓存抖动都换密钥。
	Cache cache.Cache
}

func NewPasswordKeyStore(o PasswordKeyOptions) (*PasswordKeyStore, error) {
	if o.PrivatePath == "" {
		return nil, fmt.Errorf("口令加密私钥路径未配置")
	}
	ctx := context.Background()
	priv, generated, err := o.loadPrivateKey(ctx)
	if err != nil {
		return nil, err
	}
	pub := priv.PublicKey().Bytes()
	return &PasswordKeyStore{priv: priv, pub: pub, kid: passwordKeyID(pub), generated: generated}, nil
}

func (o PasswordKeyOptions) loadPrivateKey(ctx context.Context) (*ecdh.PrivateKey, bool, error) {
	return loadKey(ctx, o.Cache, keySource[*ecdh.PrivateKey]{
		label:    "口令加密密钥",
		cacheKey: CacheKeyPasswordKey,
		filePath: o.PrivatePath,
		parse:    parsePasswordPrivateKey,
		generate: generatePasswordPrivateKey,
		encode:   encodePasswordPrivateKey,
	})
}

// 只报告事实，是否告警由入口装配层判断。
func (s *PasswordKeyStore) GeneratedNew() bool {
	return s.generated
}

func (s *PasswordKeyStore) KID() string { return s.kid }

func (s *PasswordKeyStore) PublicBase64() string {
	return base64.RawURLEncoding.EncodeToString(s.pub)
}

func (s *PasswordKeyStore) Decrypt(
	env PasswordEnvelope,
	username string,
	now time.Time,
) (PasswordPayload, error) {
	return DecryptPassword(s.priv, s.kid, env, username, now)
}

// 换缓存后端时搬迁密钥，否则下次启动会生成新 kid。
func (s *PasswordKeyStore) SeedCache(ctx context.Context, c cache.Cache) error {
	if c == nil {
		return fmt.Errorf("写口令加密密钥到缓存: 缓存后端为空")
	}
	pemBytes, err := encodePasswordPrivateKey(s.priv)
	if err != nil {
		return err
	}
	// 不设 TTL：它是启动源。
	if err := c.Set(ctx, CacheKeyPasswordKey, pemBytes, 0); err != nil {
		return fmt.Errorf("写口令加密密钥到缓存: %w", err)
	}
	return nil
}

func (s *PasswordKeyStore) PersistPrivate(path string) error {
	if path == "" {
		return fmt.Errorf("口令加密私钥路径未配置")
	}
	pemBytes, err := encodePasswordPrivateKey(s.priv)
	if err != nil {
		return err
	}
	return writePasswordPrivateKey(path, pemBytes)
}

func writePasswordPrivateKey(path string, pemBytes []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, passwordKeyDirMode); err != nil {
		return fmt.Errorf("创建口令加密私钥目录 %s: %w", dir, err)
	}
	return fsatomic.WriteFileAtomic(path, pemBytes, passwordKeyFileMode)
}

func passwordKeyID(pub []byte) string {
	sum := sha256.Sum256(pub)
	return "pk-" + base64.RawURLEncoding.EncodeToString(sum[:])[:16]
}

func generatePasswordPrivateKey() (*ecdh.PrivateKey, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("生成 X25519 私钥: %w", err)
	}
	return priv, nil
}

func encodePasswordPrivateKey(priv *ecdh.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("编码口令加密私钥: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func parsePasswordPrivateKey(data []byte, source string) (*ecdh.PrivateKey, error) {
	blk, _ := pem.Decode(data)
	if blk == nil || blk.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("%s 的 PEM 格式不正确", source)
	}
	key, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("解析 %s 的私钥: %w", source, err)
	}
	priv, ok := key.(*ecdh.PrivateKey)
	if !ok || priv.Curve() != ecdh.X25519() {
		return nil, fmt.Errorf("%s 不是 X25519 私钥", source)
	}
	return priv, nil
}

type keySource[T any] struct {
	label    string
	cacheKey string
	filePath string
	parse    func(data []byte, source string) (T, error)
	generate func() (T, error)
	encode   func(T) ([]byte, error)
}

// 第二个返回值表示本次是否新生成。
func loadKey[T any](ctx context.Context, c cache.Cache, s keySource[T]) (T, bool, error) {
	var zero T
	if !cacheIsAuthoritative(c) {
		key, generated, err := loadKeyFromFile(s)
		return key, generated, err
	}

	raw, ok, err := c.Get(ctx, s.cacheKey)
	if err != nil {
		// fail-closed：连不上就启动失败，由容器编排重试。
		return zero, false, fmt.Errorf("从缓存读%s（Redis 不可达）: %w", s.label, err)
	}
	if ok {
		key, err := s.parse(raw, "缓存 "+s.cacheKey)
		return key, false, err
	}

	key, err := s.generate()
	if err != nil {
		return zero, false, err
	}
	pemBytes, err := s.encode(key)
	if err != nil {
		return zero, false, err
	}
	if err := c.Set(ctx, s.cacheKey, pemBytes, 0); err != nil {
		return zero, false, fmt.Errorf("写%s到缓存: %w", s.label, err)
	}
	// redis 模式下文件只是灾备与审计副本。
	if err := writePasswordPrivateKey(s.filePath, pemBytes); err != nil {
		return zero, false, err
	}
	return key, true, nil
}

func loadKeyFromFile[T any](s keySource[T]) (T, bool, error) {
	var zero T
	b, err := os.ReadFile(s.filePath)
	if err == nil {
		key, err := s.parse(b, s.filePath)
		return key, false, err
	}
	if !os.IsNotExist(err) {
		return zero, false, fmt.Errorf("读取%s %s: %w", s.label, s.filePath, err)
	}
	key, err := s.generate()
	if err != nil {
		return zero, false, err
	}
	pemBytes, err := s.encode(key)
	if err != nil {
		return zero, false, err
	}
	if err := writePasswordPrivateKey(s.filePath, pemBytes); err != nil {
		return zero, false, err
	}
	return key, true, nil
}

// 只有 redis 算权威源：local 进程一没就没了，每次重启都会换密钥。
func cacheIsAuthoritative(c cache.Cache) bool {
	return c != nil && c.Driver() == "redis"
}
