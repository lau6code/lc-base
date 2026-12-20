package config

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/secret"
)

func SecretsKeyPath(dataDir string) string {
	return filepath.Join(dataDir, "config", "secrets.key")
}

// credentialPaths 是必须密文落盘的配置字段；漏一个凭据就会明文落盘。
var credentialPaths = [][]string{
	{"database", "password"},
	{"cache", "redis", "password"},
	{"storage", "s3", "access_key"},
	{"storage", "s3", "secret_key"},
	{"mail", "smtp_password"},
}

// credentialAAD 把密文与字段位置绑定，搬到别的字段上必然解密失败。
func credentialAAD(path []string) string {
	return "yaml:" + strings.Join(path, ".")
}

// 返回内部切片，调用方只读不改。
func CredentialPaths() [][]string { return credentialPaths }

// 必须与落盘那一侧逐字一致，否则备份贴回配置也解不开。
func CredentialAAD(path []string) string { return credentialAAD(path) }

func DecryptSecrets(c *Config, key *secret.Key) error {
	for _, path := range credentialPaths {
		f, ok := FieldByYAMLPath(c, path)
		if !ok {
			return fmt.Errorf("凭据路径 %v 在配置结构里不存在", path)
		}
		if f.Kind() != reflect.String {
			return fmt.Errorf("凭据路径 %v 不是字符串字段", path)
		}
		plain, err := key.Decrypt(credentialAAD(path), f.String())
		if err != nil {
			return err
		}
		f.SetString(plain)
	}
	return nil
}

// 返回凭据字段已加密的配置副本，原配置不动。
func SealedCopy(c *Config, key *secret.Key) (*Config, error) {
	cp := *c
	for _, path := range credentialPaths {
		f, ok := FieldByYAMLPath(&cp, path)
		if !ok {
			return nil, fmt.Errorf("凭据路径 %v 在配置结构里不存在", path)
		}
		if f.Kind() != reflect.String {
			return nil, fmt.Errorf("凭据路径 %v 不是字符串字段", path)
		}
		sealed, err := key.Encrypt(credentialAAD(path), f.String())
		if err != nil {
			return nil, err
		}
		f.SetString(sealed)
	}
	return &cp, nil
}

func hasSealedCredential(c *Config) bool {
	for _, path := range credentialPaths {
		f, ok := FieldByYAMLPath(c, path)
		if !ok || f.Kind() != reflect.String {
			continue
		}
		if secret.IsSealed(f.String()) {
			return true
		}
	}
	return false
}

// 在 env 覆盖之前解密 YAML 里的凭据。
func resolveYAMLSecrets(c *Config, dataDir string) error {
	if !hasSealedCredential(c) {
		// 没有密文也要跑一遍：明文凭据必须报错。
		return DecryptSecrets(c, nil)
	}
	key, err := secret.LoadKeyFile(SecretsKeyPath(dataDir))
	if err != nil {
		return fmt.Errorf("配置文件含密文凭据，但读不到配置密钥: %w", err)
	}
	return DecryptSecrets(c, key)
}
