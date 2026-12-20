// Package secret 负责配置文件与设置表里凭据的静态加密；密钥由引导令牌经 HKDF-SHA256 派生并落成 0600 文件。
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/hkdf"

	"crypto/sha256"

	"github.com/lau6code/lc-base/apps/api/internal/fsatomic"
)

const (
	Prefix = "enc:v1:"
	keyLen = 32
	// 把派生出的密钥与其它用途隔开。
	hkdfSalt = "lc-base/config-secrets/v1/salt"
	hkdfInfo = "lc-base/config-secrets/v1"

	keyFileMode os.FileMode = 0o600
	keyDirMode  os.FileMode = 0o750
)

// ErrPlaintextCredential：不做明文兼容，读到明文即失败。
var ErrPlaintextCredential = errors.New("凭据必须密文存储（enc:v1:），发现明文；请清空数据目录重新初始化")

type Key struct {
	raw []byte
}

// 派生是确定性的：同一个令牌得到同一把密钥。
func DeriveKey(bootstrapToken string) (*Key, error) {
	if bootstrapToken == "" {
		return nil, fmt.Errorf("引导令牌为空，无法派生配置密钥")
	}
	r := hkdf.New(sha256.New, []byte(bootstrapToken), []byte(hkdfSalt), []byte(hkdfInfo))
	raw := make([]byte, keyLen)
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, fmt.Errorf("派生配置密钥: %w", err)
	}
	return &Key{raw: raw}, nil
}

func IsSealed(v string) bool { return strings.HasPrefix(v, Prefix) }

func (k *Key) Equal(o *Key) bool {
	if k == nil || o == nil {
		return false
	}
	return subtle.ConstantTimeCompare(k.raw, o.raw) == 1
}

// 输出 enc:v1:<base64(nonce||ciphertext)>；aad 绑定字段位置。
func (k *Key) Encrypt(aad, plaintext string) (string, error) {
	if k == nil {
		return "", fmt.Errorf("配置密钥未就绪，无法加密 %s", aad)
	}
	if plaintext == "" {
		return "", nil
	}
	gcm, err := k.gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("生成 nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
	return Prefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// 错误信息不含字段值（明文与密文都不打印）。
func (k *Key) Decrypt(aad, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if !IsSealed(value) {
		return "", fmt.Errorf("%w（位置 %s）", ErrPlaintextCredential, aad)
	}
	if k == nil {
		return "", fmt.Errorf("配置密钥未就绪，无法解密 %s", aad)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, Prefix))
	if err != nil {
		return "", fmt.Errorf("凭据 %s 的密文不是合法 base64: %w", aad, err)
	}
	gcm, err := k.gcm()
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("凭据 %s 的密文长度不足", aad)
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("凭据 %s 解密失败（密钥不匹配或数据损坏）: %w", aad, err)
	}
	return string(plain), nil
}

func (k *Key) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(k.raw)
	if err != nil {
		return nil, fmt.Errorf("构造 AES: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("构造 GCM: %w", err)
	}
	return gcm, nil
}

// 文件不存在时返回包装了 os.ErrNotExist 的错误。
func LoadKeyFile(path string) (*Key, error) {
	if path == "" {
		return nil, fmt.Errorf("未指定配置密钥文件路径")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("配置密钥文件 %s 不存在: %w", path, err)
		}
		return nil, fmt.Errorf("读配置密钥文件 %s: %w", path, err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, fmt.Errorf("配置密钥文件 %s 不是合法 base64: %w", path, err)
	}
	if len(raw) != keyLen {
		return nil, fmt.Errorf("配置密钥文件 %s 的密钥长度是 %d 字节，应为 %d", path, len(raw), keyLen)
	}
	return &Key{raw: raw}, nil
}

func WriteKeyFile(path string, k *Key) error {
	if path == "" {
		return fmt.Errorf("未指定配置密钥文件路径")
	}
	if k == nil {
		return fmt.Errorf("配置密钥为空，不能写文件")
	}
	if err := os.MkdirAll(filepath.Dir(path), keyDirMode); err != nil {
		return fmt.Errorf("创建配置密钥目录 %s: %w", filepath.Dir(path), err)
	}
	enc := base64.StdEncoding.EncodeToString(k.raw)
	if err := fsatomic.WriteFileAtomic(path, []byte(enc+"\n"), keyFileMode); err != nil {
		return fmt.Errorf("写配置密钥文件 %s: %w", path, err)
	}
	return nil
}
