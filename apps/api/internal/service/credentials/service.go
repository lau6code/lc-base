package credentials

import (
	"log/slog"

	"github.com/lau6code/lc-base/apps/api/internal/service/settings"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// Service 负责备份凭据的分段配置、探测与数据迁移。
type Service struct {
	settings *settings.SettingsManager
	db       *store.DB
	logger   *slog.Logger
}

func NewService(settings *settings.SettingsManager, db *store.DB, logger *slog.Logger) *Service {
	return &Service{settings: settings, db: db, logger: logger}
}
