// Package configfile 是配置文件与备份的统一读写入口：凭据字段落盘前加密、读回时解开，备份只保留最近若干份。
package configfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/secret"
)

const BackupKeep = 10

const backupMarker = ".bak."

const backupTimeLayout = "20060102150405"

const backupMaxSeq = 999

// configFileMode 固定 0600：凭据虽已加密，配置文件泄露也不该等于暴露全部配置。
const configFileMode os.FileMode = 0o600

const configDirMode os.FileMode = 0o750

// Export 是唯一写配置文件的实现：只把凭据字段落成密文，写前备份并保留最近 BackupKeep 份。
func Export(path string, cfg *config.Config, key *secret.Key) error {
	if path == "" {
		return fmt.Errorf("未指定配置文件路径")
	}
	if cfg == nil {
		return fmt.Errorf("配置不能为空")
	}
	sealed, err := config.SealedCopy(cfg, key)
	if err != nil {
		return fmt.Errorf("加密配置凭据: %w", err)
	}
	if err := Backup(path); err != nil {
		return err
	}
	b, err := yaml.Marshal(sealed)
	if err != nil {
		return fmt.Errorf("序列化配置: %w", err)
	}
	return writeBytesAtomic(path, b)
}

// WriteSealed 把已加密配置原子写到 path；不备份，避免备份文件再生成嵌套备份。
func WriteSealed(path string, sealed *config.Config) error {
	b, err := yaml.Marshal(sealed)
	if err != nil {
		return fmt.Errorf("序列化配置: %w", err)
	}
	return writeBytesAtomic(path, b)
}

// WriteRaw 把原始字节原子写到 path（回滚用：写回的就是备份文件的原文）。
func WriteRaw(path string, data []byte) error {
	return writeBytesAtomic(path, data)
}

// Load 用严格模式（KnownFields(true)）读配置文件，与 config.loadYAML 一致；
// base 提供 DataDir 等底稿，凭据用 key 解开。
func Load(path string, base *config.Config, key *secret.Key) (*config.Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读配置文件 %s: %w", path, err)
	}
	cfg := *base
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("配置文件 %s 是空的", path)
		}
		return nil, fmt.Errorf("解析配置文件 %s: %w", path, err)
	}
	if err := config.DecryptSecrets(&cfg, key); err != nil {
		return nil, fmt.Errorf("配置文件 %s: %w", path, err)
	}
	return &cfg, nil
}

// ResolveBackupPath 校验 path 是本配置文件的备份（同目录、文件名形如 <配置名>.bak.<时间戳>、存在）；
// 路径来自客户端，少一道关就能覆盖任意文件。
func ResolveBackupPath(configPath, path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("备份路径不能为空")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("解析备份路径 %s: %w", path, err)
	}
	absCfg, err := filepath.Abs(configPath)
	if err != nil {
		return "", fmt.Errorf("解析配置文件路径 %s: %w", configPath, err)
	}
	if filepath.Dir(abs) != filepath.Dir(absCfg) {
		return "", fmt.Errorf("备份 %s 不在配置文件目录 %s 里", abs, filepath.Dir(absCfg))
	}
	name := filepath.Base(abs)
	prefix := filepath.Base(absCfg) + backupMarker
	if !strings.HasPrefix(name, prefix) {
		return "", fmt.Errorf("备份文件名 %q 不合法（应当形如 %s<时间戳>）", name, prefix)
	}
	if _, _, ok := parseBackupSuffix(strings.TrimPrefix(name, prefix)); !ok {
		return "", fmt.Errorf("备份文件名 %q 不合法（时间戳应当形如 %s）", name, backupTimeLayout)
	}
	if _, err := os.Stat(abs); err != nil {
		return "", fmt.Errorf("备份文件 %s 不存在: %w", abs, err)
	}
	return abs, nil
}

func ListBackups(configPath string) ([]string, error) {
	if configPath == "" {
		return nil, fmt.Errorf("未配置配置文件路径，无法列出备份")
	}
	return listBackupFiles(configPath)
}

// Backup 备份现有配置文件并裁剪旧备份；文件不存在视为首次生成，直接成功。
func Backup(path string) error {
	old, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("读取配置 %s 以备份: %w", path, err)
	}
	backup, err := backupPathFor(path, time.Now())
	if err != nil {
		return err
	}
	if err := os.WriteFile(backup, old, configFileMode); err != nil {
		return fmt.Errorf("写备份 %s: %w", backup, err)
	}
	return pruneBackups(path)
}

// writeBytesAtomic 先写临时文件再改名，避免崩溃留下半截配置。
func writeBytesAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, configDirMode); err != nil {
		return fmt.Errorf("创建配置目录 %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	// 清理上次崩溃残留的临时文件，保证按 0600 新建。
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("清理临时文件 %s: %w", tmp, err)
	}
	if err := writeFile(tmp, b); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		rmErr := os.Remove(tmp)
		if rmErr != nil {
			return fmt.Errorf("替换配置文件 %s: %w（临时文件 %s 清理失败: %v）",
				path, err, tmp, rmErr)
		}
		return fmt.Errorf("替换配置文件 %s: %w", path, err)
	}
	return nil
}

// writeFile 固定 0600：os.WriteFile 对已存在文件不改权限，需显式 Chmod。
func writeFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, configFileMode); err != nil {
		return fmt.Errorf("写配置文件 %s: %w", path, err)
	}
	if err := os.Chmod(path, configFileMode); err != nil {
		return fmt.Errorf("设置配置文件权限 %s: %w", path, err)
	}
	return nil
}

// backupPathFor 用可读时间戳命名备份；同秒撞名加 .2/.3 序号，否则会互相覆盖导致"保留最近 10 份"失效。
func backupPathFor(path string, t time.Time) (string, error) {
	base := path + backupMarker + t.Format(backupTimeLayout)
	candidate := base
	for seq := 1; seq <= backupMaxSeq; seq++ {
		if seq > 1 {
			candidate = fmt.Sprintf("%s.%d", base, seq)
		}
		_, err := os.Stat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("查备份文件名 %s 是否已存在: %w", candidate, err)
		}
	}
	return "", fmt.Errorf("同一秒内的备份超过 %d 份，写不出备份文件名", backupMaxSeq)
}

// parseBackupSuffix 解析 <YYYYMMDDHHMMSS>[.<序号>]；序号从 2 起。
func parseBackupSuffix(suffix string) (time.Time, int, bool) {
	parts := strings.Split(suffix, ".")
	if len(parts) > 2 {
		return time.Time{}, 0, false
	}
	ts, err := time.ParseInLocation(backupTimeLayout, parts[0], time.Local)
	if err != nil {
		return time.Time{}, 0, false
	}
	seq := 1
	if len(parts) == 2 {
		n, err := strconv.Atoi(parts[1])
		if err != nil || n < 2 {
			return time.Time{}, 0, false
		}
		seq = n
	}
	return ts, seq, true
}

func pruneBackups(path string) error {
	backups, err := listBackupFiles(path)
	if err != nil {
		return err
	}
	if len(backups) <= BackupKeep {
		return nil
	}
	var errs []error
	for _, b := range backups[BackupKeep:] {
		if err := os.Remove(b); err != nil {
			errs = append(errs, fmt.Errorf("删除旧备份 %s: %w", b, err))
		}
	}
	return errors.Join(errs...)
}

// listBackupFiles 从新到旧列出备份；目录不存在视为没有备份。
func listBackupFiles(configPath string) ([]string, error) {
	dir := filepath.Dir(configPath)
	prefix := filepath.Base(configPath) + backupMarker
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("读配置目录 %s: %w", dir, err)
	}
	type stamped struct {
		path string
		ts   time.Time
		seq  int
	}
	var found []stamped
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		ts, seq, ok := parseBackupSuffix(strings.TrimPrefix(name, prefix))
		if !ok {
			continue
		}
		found = append(found, stamped{
			path: filepath.Join(dir, name),
			ts:   ts,
			seq:  seq,
		})
	}
	sort.Slice(found, func(i, j int) bool {
		if !found[i].ts.Equal(found[j].ts) {
			return found[i].ts.After(found[j].ts)
		}
		return found[i].seq > found[j].seq
	})
	out := make([]string, 0, len(found))
	for _, f := range found {
		out = append(out, f.path)
	}
	return out, nil
}
