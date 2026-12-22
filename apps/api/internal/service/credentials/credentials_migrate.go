package credentials

// 备份配置调整页的「迁移数据」：把真实数据搬到备份配置指向的新目标，生效实例的数据不动。
// 数据库：目标已有数据时须管理员确认后删表重建；存储：按同一个键复制对象，files 表不重写。

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/datacopy"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	"github.com/lau6code/lc-base/apps/api/internal/storage"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// TargetNotEmptyError 带目标库各表的行数，让管理员看清要抹掉多少东西。
type TargetNotEmptyError struct {
	Tables []datacopy.TableCount
}

func (e *TargetNotEmptyError) Error() string {
	return fmt.Sprintf("%s：%d 张表有数据，同步会删掉目标库的所有表", faults.ErrTargetNotEmpty, len(e.Tables))
}

func (e *TargetNotEmptyError) Unwrap() error { return faults.ErrTargetNotEmpty }

type DatabaseMigrationResult struct {
	Target        string               `json:"target"`
	DroppedTables int                  `json:"dropped_tables"`
	Tables        []datacopy.TableCopy `json:"tables"`
	TotalRows     int                  `json:"total_rows"`
}

type StorageMigrationResult struct {
	Driver string `json:"driver"`
	Copied int    `json:"copied"`
	Bytes  int64  `json:"bytes"`
}

// MigrateDatabaseData 把运行中实例的数据整库复制到备份配置指向的数据库。
// 目标库已有数据时除非 force 为真，否则只报 TargetNotEmptyError 并附各表行数。
func (s *Service) MigrateDatabaseData(
	ctx context.Context, backupPath string, in servicesegment.DatabaseInput, force bool,
) (DatabaseMigrationResult, error) {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return DatabaseMigrationResult{}, err
	}
	merged := mergeDatabaseSection(cfg.Database, in)
	target, err := databaseTargetOf(merged)
	if err != nil {
		return DatabaseMigrationResult{}, err
	}
	if err := probeDatabase(ctx, target); err != nil {
		return DatabaseMigrationResult{}, err
	}
	// 「源」取进程实际连着的库而非设置快照：快照可能与启动时打开的句柄不是同一个地方，
	// 拿快照判定会把源和目标看成两个地方，删表重建会删光生效实例的库。
	liveTarget, ok := s.db.Target()
	if !ok {
		return DatabaseMigrationResult{}, fmt.Errorf("数据库连接已关闭，无法判断源与目标是否同一个地方")
	}
	if same, source, dest := sameDatabasePlace(databaseConfigOf(liveTarget), merged); same {
		return DatabaseMigrationResult{}, &SameTargetError{Source: source, Target: dest}
	}

	// 单连接：删表时要改会话级开关（外键强制 / 外键检查），多连接会改到别的连接上。
	dst, err := store.Open(target, store.PoolOptions{MaxOpen: 1, MaxIdle: 1})
	if err != nil {
		return DatabaseMigrationResult{}, fmt.Errorf("打开目标数据库: %w", err)
	}
	defer func() {
		if cerr := dst.Close(); cerr != nil {
			s.logger.Error("关闭目标数据库失败", "err", cerr)
		}
	}()

	existing, err := datacopy.ExistingRows(ctx, dst)
	if err != nil {
		return DatabaseMigrationResult{}, err
	}
	if !force {
		if rows := totalRows(existing); rows > 0 {
			return DatabaseMigrationResult{}, &TargetNotEmptyError{Tables: existing}
		}
	}

	dropped := 0
	if force {
		if err := datacopy.DropAllTables(ctx, dst); err != nil {
			return DatabaseMigrationResult{}, err
		}
		dropped = len(existing)
	}

	copied, err := datacopy.CopyDatabase(ctx, s.db, dst)
	if err != nil {
		return DatabaseMigrationResult{}, err
	}
	return DatabaseMigrationResult{
		Target:        describeDatabasePlace(merged),
		DroppedTables: dropped,
		Tables:        copied.Tables,
		TotalRows:     copied.TotalRows,
	}, nil
}

// MigrateStorageData 把文件对象按同一个键复制一份到备份配置指向的存储里。
// files 表不重写：生效实例照样读自己的后端，回滚后靠 files 表里的键读新存储。
func (s *Service) MigrateStorageData(
	ctx context.Context, backupPath string, in servicesegment.StorageInput,
) (StorageMigrationResult, error) {
	cfg, _, _, err := s.loadBackupForRewrite(backupPath)
	if err != nil {
		return StorageMigrationResult{}, err
	}
	merged, err := mergeStorageSection(cfg.Storage, in)
	if err != nil {
		return StorageMigrationResult{}, err
	}
	if err := probeStorageSection(ctx, merged); err != nil {
		return StorageMigrationResult{}, err
	}
	if merged.Driver == "db" {
		// db 后端的字节存在数据库里，随数据库迁移一起搬走，存储段没有独立对象可复制。
		return StorageMigrationResult{Driver: merged.Driver}, nil
	}
	if same, source, dest := sameStoragePlace(s.settings.Snapshot().Storage, merged); same {
		return StorageMigrationResult{}, &SameTargetError{Source: source, Target: dest}
	}

	dst, err := storage.New(storageOptionsFor(merged, merged.Driver, s.db, s.logger))
	if err != nil {
		return StorageMigrationResult{}, fmt.Errorf("%w: 构造目标存储后端: %w", faults.ErrInvalidConnParams, err)
	}
	defer func() {
		if cerr := dst.Close(); cerr != nil {
			s.logger.Error("关闭目标存储后端失败", "err", cerr)
		}
	}()

	files, err := s.allFiles(ctx)
	if err != nil {
		return StorageMigrationResult{}, err
	}
	result := StorageMigrationResult{Driver: merged.Driver}
	live := s.settings.Snapshot().Storage
	for _, backend := range distinctBackends(files) {
		src, err := storage.New(storageOptionsFor(live, backend, s.db, s.logger))
		if err != nil {
			return result, fmt.Errorf("%w: 构造 %s 源后端: %w", faults.ErrInvalidConnParams, backend, err)
		}
		objects := make([]datacopy.ObjectCopy, 0, len(files))
		// 多个文件行可能指着同一个键：同一个对象只复制一次。
		copiedKeys := map[string]bool{}
		for _, f := range files {
			if f.Backend != backend || copiedKeys[f.StorageKey] {
				continue
			}
			copiedKeys[f.StorageKey] = true
			objects = append(objects, datacopy.ObjectCopy{
				Key:            f.StorageKey,
				ChecksumSHA256: f.ChecksumSHA256,
			})
		}
		copied, err := datacopy.CopyObjects(ctx, src, dst, objects)
		if err != nil {
			return result, err
		}
		result.Copied += copied.Copied
		result.Bytes += copied.Bytes
		if cerr := src.Close(); cerr != nil {
			return result, fmt.Errorf("关闭 %s 源后端: %w", backend, cerr)
		}
	}
	return result, nil
}

func (s *Service) allFiles(ctx context.Context) ([]domain.File, error) {
	const pageSize = 200
	out := []domain.File{}
	for page := 1; ; page++ {
		files, total, err := s.db.ListFiles(ctx, page, pageSize, nil)
		if err != nil {
			return nil, fmt.Errorf("列文件: %w", err)
		}
		out = append(out, files...)
		if len(files) == 0 || len(out) >= total {
			return out, nil
		}
	}
}

func distinctBackends(files []domain.File) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range files {
		if seen[f.Backend] {
			continue
		}
		seen[f.Backend] = true
		out = append(out, f.Backend)
	}
	return out
}

func storageOptionsFor(cfg config.StorageConfig, driver string, db *store.DB, logger *slog.Logger) storage.Options {
	switch driver {
	case "db":
		// db 后端把字节存 file_contents 表，句柄就是当前库的句柄。
		return storage.Options{Driver: driver, DB: storage.DBOptions{DB: db}}
	case "s3":
		return storage.Options{
			Driver: driver,
			Logger:   logger,
			S3: storage.S3Options{
				Endpoint:  cfg.S3.Endpoint,
				Region:    cfg.S3.Region,
				Bucket:    cfg.S3.Bucket,
				AccessKey: cfg.S3.AccessKey,
				SecretKey: cfg.S3.SecretKey,
				PathStyle: cfg.S3.PathStyle,
				// endpoint 带 scheme 时以 scheme 为准，不带时按 http 处理。
				Secure: strings.HasPrefix(strings.TrimSpace(cfg.S3.Endpoint), "https://"),
			},
		}
	default:
		return storage.Options{Driver: driver, Local: storage.LocalOptions{Root: cfg.Local.Root}}
	}
}

func describeDatabasePlace(cfg config.DatabaseConfig) string {
	if cfg.Driver == "sqlite" {
		return "sqlite:" + cfg.SQLitePath
	}
	return cfg.Driver + "://" + cfg.Host + ":" + cfg.Port + "/" + cfg.Name
}

func totalRows(counts []datacopy.TableCount) int {
	total := 0
	for _, c := range counts {
		total += c.Rows
	}
	return total
}
