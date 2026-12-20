package credentials

// 备份配置调整的公共骨架：读备份→合成→实测连通性→加密写回，并提醒设置表会覆盖的键。

import (
	"context"
	"fmt"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/secret"
	"github.com/lau6code/lc-base/apps/api/internal/service/configfile"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

// loadBackupForRewrite 读出备份配置并解密；读不回来就不改。
func (s *Service) loadBackupForRewrite(
	backupPath string,
) (*config.Config, string, *secret.Key, error) {
	key := s.settings.SecretsKey()
	if key == nil {
		return nil, "", nil, faults.ErrCredentialKeyUnavailable
	}
	abs, err := s.resolveBackupPath(backupPath)
	if err != nil {
		return nil, "", nil, err
	}
	cfg, err := configfile.Load(abs, s.settings.Base(), key)
	if err != nil {
		return nil, "", nil, fmt.Errorf("%w: %v", faults.ErrCredentialBackupUnreadable, err)
	}
	return cfg, abs, key, nil
}

// resolveBackupPath 校验 path 是本配置文件的备份。
func (s *Service) resolveBackupPath(path string) (string, error) {
	return configfile.ResolveBackupPath(s.settings.ConfigPath(), path)
}

// writeBackupAfterRewrite 加密后写回备份，凭据仍是密文。
func writeBackupAfterRewrite(abs string, cfg *config.Config, key *secret.Key) error {
	sealed, err := config.SealedCopy(cfg, key)
	if err != nil {
		return fmt.Errorf("加密配置凭据: %w", err)
	}
	return configfile.WriteSealed(abs, sealed)
}

// shadowedSettingKeys 返回设置表里已有行的键：表值优先于配置文件，写进备份后回滚不生效，必须提醒。
func (s *Service) shadowedSettingKeys(ctx context.Context, keys []string) ([]string, error) {
	list, err := s.db.ListSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("读设置表: %w", err)
	}
	existing := make(map[string]bool, len(list))
	for _, s := range list {
		existing[s.Key] = true
	}
	var out []string
	for _, k := range keys {
		if existing[k] {
			out = append(out, k)
		}
	}
	return out, nil
}
