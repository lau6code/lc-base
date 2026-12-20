package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/service/configfile"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

func (m *SettingsManager) exportYAMLDoc(cfg *config.Config) error {
	return configfile.Export(m.yamlPath, cfg, m.SecretsKey())
}

func (m *SettingsManager) Export() error {
	return m.exportYAMLDoc(m.Snapshot())
}

func (m *SettingsManager) ListBackups() ([]string, error) {
	if m.yamlPath == "" {
		return nil, fmt.Errorf("未配置配置文件路径，无法列出备份")
	}
	return configfile.ListBackups(m.yamlPath)
}

// rollbackClearedSettingPrefixes 是回滚时必须清空设置表行的分组：这五段的表行优先级高于文件，
// 不清掉回滚进来的连接参数会被旧值盖住。
var rollbackClearedSettingPrefixes = []string{"database.", "cache.", "storage.", "mail.", "ldap."}

// rollbackClearsSetting 判断表里的键是否属于回滚要清空的分组；只认已注册的设置项。
func rollbackClearsSetting(key string) bool {
	if _, ok := DefByKey(key); !ok {
		return false
	}
	for _, prefix := range rollbackClearedSettingPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// Rollback 回滚到本配置文件的备份并清掉服务段的表行，让回滚值真正生效；启动期依赖需重启实例。
func (m *SettingsManager) Rollback(ctx context.Context, path string) error {
	if m.yamlPath == "" {
		return fmt.Errorf("%w: 未配置配置文件路径", faults.ErrInvalidRollbackTarget)
	}
	abs, err := configfile.ResolveBackupPath(m.yamlPath, path)
	if err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidRollbackTarget, err)
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("%w: 读备份 %s: %w", faults.ErrInvalidRollbackTarget, abs, err)
	}
	// 备份必须能严格读回并自洽，起不来的配置不能覆盖现行配置。
	cfg, err := configfile.Load(abs, m.base, m.SecretsKey())
	if err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidRollbackTarget, err)
	}
	if err := config.Validate(cfg); err != nil {
		return fmt.Errorf("%w: 备份 %s 的配置不自洽: %w", faults.ErrInvalidRollbackTarget, abs, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	rows, err := m.readSettings(ctx)
	if err != nil {
		return err
	}
	remaining := make(map[string]storedSetting, len(rows))
	cleared := make([]string, 0, len(rows))
	for key, row := range rows {
		if rollbackClearsSetting(key) {
			cleared = append(cleared, key)
			continue
		}
		remaining[key] = row
	}
	sort.Strings(cleared)

	// 回滚后的生效配置要在写盘前算出：准备缓存切换要用它探活，探不通就不覆盖现行配置。
	newCfg, err := m.rebuildWithBase(cfg, remaining)
	if err != nil {
		return err
	}
	plan, err := m.prepareCacheSwitch(m.Snapshot(), newCfg)
	if err != nil {
		return err
	}
	switched := false
	defer func() {
		if !switched {
			m.discardCacheSwitch(plan)
		}
	}()

	tx, err := m.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			m.logger.Error("回滚配置事务失败", "err", rbErr)
		}
	}()
	for _, key := range cleared {
		if err := tx.DeleteSetting(ctx, key); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("清设置 %q: %w", key, err)
		}
	}
	if err := configfile.Backup(m.yamlPath); err != nil {
		return err
	}
	if err := configfile.WriteRaw(m.yamlPath, raw); err != nil {
		return err
	}
	// 先写文件再提交删表：写文件失败就整体不动，表里那些行还在。
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交回滚事务: %w", err)
	}

	m.base = cfg
	m.publishSnapshot(newCfg)
	// 缓存后端变了要当场切：私钥不搬到新权威源，重启后会换 kid 导致全体登录失败。
	if err := m.commitCacheSwitch(plan); err != nil {
		return err
	}
	switched = true
	if len(cleared) > 0 {
		m.logger.Info("配置回滚已清空设置表里的服务段，改用回滚后的配置文件值", "keys", cleared)
	}
	return nil
}
