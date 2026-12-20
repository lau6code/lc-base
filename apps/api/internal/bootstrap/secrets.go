package bootstrap

import (
	"errors"
	"fmt"
	"os"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/secret"
)

// 载入配置凭据密钥：文件不存在返回 nil（未初始化实例尚无密钥），存在但读不出来则报错。
func loadSecretsKey(dataDir string) (*secret.Key, error) {
	key, err := secret.LoadKeyFile(config.SecretsKeyPath(dataDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("载入配置凭据密钥: %w", err)
	}
	return key, nil
}
