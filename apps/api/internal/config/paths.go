package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func ConfigPath(dataDir string) string { return filepath.Join(dataDir, "config", "application.yaml") }

func LogDir(dataDir string) string { return filepath.Join(dataDir, "logs") }

func PasswordKeyPath(dataDir string) string {
	return filepath.Join(dataDir, "config", "password-key.pem")
}

func FilesDir(dataDir string) string { return filepath.Join(dataDir, "files") }

func SQLitePath(dataDir string) string { return filepath.Join(dataDir, "db", "lc-base.db") }

// Load 按优先级合并配置：内置默认值 → YAML → 环境变量。
func Load(dataDir string) (*Config, error) {
	c := Default()
	if dataDir == "" {
		dataDir = c.DataDir
	}
	if v := dataDirFromEnv(); v != "" {
		dataDir = v
	}
	c.DataDir = dataDir
	// 必须在 YAML / env 覆盖之前重定位，否则会压过环境变量显式钉死的路径。
	relocateDefaultPaths(c, dataDir)
	if err := loadYAML(c, ConfigPath(dataDir)); err != nil {
		return nil, err
	}
	if err := resolveYAMLSecrets(c, dataDir); err != nil {
		return nil, err
	}
	if err := c.applyEnv(); err != nil {
		return nil, err
	}
	if err := Validate(c); err != nil {
		return nil, err
	}
	return c, nil
}

// 只重定位内置默认值里的路径；新加路径字段须同步加这里（测试用反射守着）。
func relocateDefaultPaths(c *Config, dataDir string) {
	if dataDir == "" {
		return
	}
	c.Database.SQLitePath = SQLitePath(dataDir)
	c.Storage.Local.Root = FilesDir(dataDir)
	c.Logging.File.Dir = LogDir(dataDir)
}

// loadYAML 把 YAML 覆盖到 c 上：文件不存在保留默认值，存在但解析失败必须报错。
func loadYAML(c *Config, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("读取配置 %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	// 严格模式：写错的键直接报错。
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("解析配置 %s: %w", path, err)
	}
	return nil
}
