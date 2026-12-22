package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// "新文件往哪写"的默认后端，与 files.backend（文件实际在哪）不同。
const settingStorageDriver = "storage.driver"

type MigratorDeps struct {
	DB *store.DB
	// 按后端名取存储实例；迁移按 files.backend 逐行选源，"当前后端"不是全局一个。
	Current func(backend string) (Storage, error)
	// 按选项构造目标后端：目标参数（bucket、凭据）每次迁移可能不同。
	Target func(opts Options) (Storage, error)
	// 一个事务里切 storage.driver 与 files.backend（updates 是 fileID → 新对象键）：
	// 切一半会让读路径去错后端找文件。
	SwitchDriver func(ctx context.Context, driver string, updates map[int64]string, actorID *int64) error
	// 必须显式给出：扫哪些后端是部署事实（本地部署没有 s3），猜默认会构造失败或静默什么都没清。
	PurgeDrivers []string
	// nil 时用 slog.Default()。
	Logger *slog.Logger
}

type MigrationResult struct {
	TargetDriver string
	Migrated     int
	Failed       int
	Bytes        int64
	Switched     bool
}

type PurgeResult struct {
	Drivers []string
	Scanned int
	Deleted int
	// 删除时对象已不存在（并发删除竞态）而跳过的数量。
	Skipped int
	Bytes   int64
	// db 后端用 db:<内容摘要> 标识。
	Keys []string
}

type Migrator struct {
	deps MigratorDeps
	log  *slog.Logger
}

func NewMigrator(deps MigratorDeps) *Migrator {
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Migrator{deps: deps, log: log}
}

// 分两阶段且顺序不能反：先复制并暂存，再在一个事务里改 files 行与 storage.driver；
// 阶段 1 失败只标运行记录 failed，files 表与 driver 完全不动。
func (m *Migrator) Migrate(ctx context.Context, target string, targetOpts Options, actorID *int64) (*MigrationResult, error) {
	if target == "" {
		return nil, fmt.Errorf("目标后端不能为空")
	}
	if targetOpts.Driver != target {
		return nil, fmt.Errorf("目标后端 %q 与选项里的 driver %q 不一致", target, targetOpts.Driver)
	}
	if m.deps.DB == nil {
		return nil, fmt.Errorf("迁移器缺少数据库句柄")
	}
	if m.deps.Current == nil {
		return nil, fmt.Errorf("迁移器缺少源后端工厂")
	}
	if m.deps.Target == nil {
		return nil, fmt.Errorf("迁移器缺少目标后端工厂")
	}
	if m.deps.SwitchDriver == nil {
		return nil, fmt.Errorf("迁移器缺少切换后端的实现")
	}

	from, err := m.currentDriver(ctx)
	if err != nil {
		return nil, err
	}
	if from == target {
		// 迁到当前后端只会多出无人引用对象并把 files 行指向新键。
		return nil, fmt.Errorf("目标后端 %q 与当前后端相同：没有东西可迁", target)
	}
	if target == "db" {
		// db 后端就是当前连着的库，句柄由迁移器给出。
		targetOpts.DB = DBOptions{DB: m.deps.DB}
	}
	dst, err := m.deps.Target(targetOpts)
	if err != nil {
		return nil, fmt.Errorf("构造目标后端 %q: %w", target, err)
	}
	// 不关 dst：切完后它就是默认后端，生命周期归调用方。

	files, err := m.listAllFiles(ctx)
	if err != nil {
		return nil, err
	}
	run, err := m.deps.DB.CreateStorageMigrationRun(ctx, from, target, len(files), actorID)
	if err != nil {
		return nil, fmt.Errorf("建存储迁移记录: %w", err)
	}

	result := &MigrationResult{TargetDriver: target}
	updates := map[int64]string{}
	// 同一份内容在目标后端只写一次：键由内容摘要决定。
	copied := map[string]bool{}

	// 已暂存过的文件跳过（断点续跑）。
	staged, err := m.deps.DB.ListStagedFiles(ctx, run.ID)
	if err != nil {
		return nil, m.failRun(ctx, run.ID, 0, fmt.Errorf("列迁移暂存: %w", err), actorID)
	}
	done := map[int64]bool{}
	for _, s := range staged {
		done[s.FileID] = true
	}

	for _, f := range files {
		if done[f.ID] {
			continue
		}
		if err := m.copyFile(ctx, dst, f, run.ID, updates, copied, result, actorID); err != nil {
			result.Failed++
			return result, m.failRun(ctx, run.ID, result.Failed, err, actorID)
		}
	}

	if err := m.deps.SwitchDriver(ctx, target, updates, actorID); err != nil {
		return result, m.failRun(ctx, run.ID, result.Failed, fmt.Errorf("切到 %s 后端: %w", target, err), actorID)
	}
	result.Switched = true

	if err := m.deps.DB.FinishStorageMigrationRun(ctx, run.ID, result.Migrated, result.Failed, actorID); err != nil {
		return result, fmt.Errorf("结束存储迁移 %d: %w", run.ID, err)
	}
	if err := m.deps.DB.ClearMigrationStaging(ctx, run.ID); err != nil {
		return result, fmt.Errorf("清存储迁移 %d 的暂存: %w", run.ID, err)
	}
	return result, nil
}

// 孤儿口径：local/s3 是键在这个后端的文件行里没有对应；db 是没有 db 后端文件行引用的 file_contents。
// 列举/取后端/取对象信息失败与其他删除错误一律中止；仅"对象已不存在"跳过并计入 Skipped。
func (m *Migrator) PurgeOrphans(ctx context.Context) (*PurgeResult, error) {
	if len(m.deps.PurgeDrivers) == 0 {
		return nil, fmt.Errorf("未指定要清理的后端（MigratorDeps.PurgeDrivers 为空）")
	}
	if m.deps.DB == nil {
		return nil, fmt.Errorf("迁移器缺少数据库句柄")
	}
	if m.deps.Current == nil {
		return nil, fmt.Errorf("迁移器缺少源后端工厂")
	}
	referenced, err := m.referencedKeys(ctx)
	if err != nil {
		return nil, err
	}

	res := &PurgeResult{Drivers: append([]string(nil), m.deps.PurgeDrivers...)}
	for _, driver := range m.deps.PurgeDrivers {
		if driver == "db" {
			orphans, err := dbOrphanContents(ctx, m.deps.DB)
			if err != nil {
				return nil, err
			}
			for _, o := range orphans {
				if err := m.deps.DB.DeleteFileContent(ctx, o.Checksum); err != nil {
					if isNotFound(err) {
						res.Skipped++
						m.log.Warn("清理孤儿内容时内容已不存在", "checksum", o.Checksum, "err", err)
						continue
					}
					return nil, fmt.Errorf("删孤儿内容 %s: %w", o.Checksum, err)
				}
				res.Scanned++
				res.Deleted++
				res.Bytes += o.Size
				res.Keys = append(res.Keys, "db:"+o.Checksum)
			}
			continue
		}
		st, err := m.deps.Current(driver)
		if err != nil {
			return nil, fmt.Errorf("取 %s 后端: %w", driver, err)
		}
		err = st.List(ctx, "", func(key string) error {
			res.Scanned++
			if referenced[driver][key] {
				return nil
			}
			// 字节数从 Stat 拿（local 的 Stat 会读完整个对象算摘要），清理是低频操作。
			info, err := st.Stat(ctx, key)
			if err != nil {
				return fmt.Errorf("取 %s 后端对象 %q 的信息: %w", driver, key, err)
			}
			if err := st.Delete(ctx, key); err != nil {
				if isNotFound(err) {
					res.Skipped++
					m.log.Warn("清理孤儿对象时对象已不存在", "driver", driver, "key", key, "err", err)
					return nil
				}
				return fmt.Errorf("删 %s 后端的对象 %q: %w", driver, key, err)
			}
			res.Deleted++
			res.Bytes += info.Size
			res.Keys = append(res.Keys, key)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("清理 %s 后端的对象: %w", driver, err)
		}
	}
	return res, nil
}

func (m *Migrator) copyFile(ctx context.Context, dst Storage, f domain.File, runID int64,
	updates map[int64]string, copied map[string]bool, result *MigrationResult, actorID *int64) error {
	src, err := m.deps.Current(f.Backend)
	if err != nil {
		return fmt.Errorf("取 %s 后端: %w", f.Backend, err)
	}
	rc, err := src.Get(ctx, f.StorageKey)
	if err != nil {
		return fmt.Errorf("读文件 %d 的源内容: %w", f.ID, err)
	}
	data, readErr := io.ReadAll(rc)
	closeErr := rc.Close()
	if readErr != nil {
		return fmt.Errorf("读文件 %d 的源内容: %w", f.ID, readErr)
	}
	if closeErr != nil {
		return fmt.Errorf("关文件 %d 的源内容: %w", f.ID, closeErr)
	}

	if f.ChecksumSHA256 == "" {
		return fmt.Errorf("文件 %d 的 checksum_sha256 是空的，没法校验源数据", f.ID)
	}
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])
	if !strings.EqualFold(checksum, f.ChecksumSHA256) {
		return fmt.Errorf("文件 %d 的源摘要 %s 与 files.checksum_sha256 %s 不一致（源数据已损坏）",
			f.ID, checksum, f.ChecksumSHA256)
	}

	newKey := BlobKey(checksum)
	if !copied[checksum] {
		blob, err := dst.Put(ctx, bytes.NewReader(data), int64(len(data)), PutMeta{ActorID: actorID})
		if err != nil {
			return fmt.Errorf("写文件 %d 到目标后端: %w", f.ID, err)
		}
		if blob.Key != newKey {
			return fmt.Errorf("文件 %d 写进目标后端的键是 %q, 期望 %q", f.ID, blob.Key, newKey)
		}
		// 读回目标后端重算摘要，写进去不等于写对了。
		back, err := readBack(ctx, dst, newKey)
		if err != nil {
			return fmt.Errorf("读回文件 %d 的目标内容: %w", f.ID, err)
		}
		backSum := sha256.Sum256(back)
		backChecksum := hex.EncodeToString(backSum[:])
		if backChecksum != checksum {
			return fmt.Errorf("文件 %d 读回目标后端的摘要 %s 与源摘要 %s 不一致（目标写入有问题）",
				f.ID, backChecksum, checksum)
		}
		copied[checksum] = true
	}

	if err := m.deps.DB.PutMigrationStaging(ctx, &domain.MigrationStaging{
		FileID:         f.ID,
		RunID:          runID,
		NewStorageKey:  newKey,
		ChecksumSHA256: checksum,
		MigratedAt:     store.Now(),
	}, actorID); err != nil {
		return fmt.Errorf("写文件 %d 的迁移暂存: %w", f.ID, err)
	}
	updates[f.ID] = newKey
	result.Migrated++
	result.Bytes += int64(len(data))
	m.log.Info("已复制文件", "file_id", f.ID, "from", f.Backend, "to", dst.Driver(), "key", newKey)
	return nil
}

func readBack(ctx context.Context, dst Storage, key string) ([]byte, error) {
	rc, err := dst.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(rc)
	closeErr := rc.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return data, nil
}

// 判断对象是否已不存在：local 是 fs.ErrNotExist，db 是 store.ErrNotFound；s3 删除幂等，不会出现。
func isNotFound(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, store.ErrNotFound)
}

// 只改运行记录状态与原因：阶段 1 失败时 files 表与 storage.driver 完全不动。
func (m *Migrator) failRun(ctx context.Context, runID int64, failedFiles int, cause error, actorID *int64) error {
	if err := m.deps.DB.FailStorageMigrationRun(ctx, runID, failedFiles, cause.Error(), actorID); err != nil {
		return errors.Join(cause, fmt.Errorf("标记存储迁移 %d 失败: %w", runID, err))
	}
	return cause
}

func (m *Migrator) currentDriver(ctx context.Context) (string, error) {
	s, err := m.deps.DB.GetSetting(ctx, settingStorageDriver)
	if err != nil {
		return "", fmt.Errorf("读 %s 设置项: %w", settingStorageDriver, err)
	}
	v, ok := s.Value.(string)
	if !ok || v == "" {
		return "", fmt.Errorf("%s 设置项的值不是非空字符串: %#v", settingStorageDriver, s.Value)
	}
	return v, nil
}

// 全量放内存（O(文件数)）是有意的：迁移本就要遍历每个文件。
func (m *Migrator) listAllFiles(ctx context.Context) ([]domain.File, error) {
	out := []domain.File{}
	for page := 1; ; page++ {
		files, total, err := m.deps.DB.ListFiles(ctx, page, dbListPageSize, nil)
		if err != nil {
			return nil, fmt.Errorf("列文件: %w", err)
		}
		out = append(out, files...)
		if len(files) == 0 || len(out) >= total {
			return out, nil
		}
	}
}

// 键只存在于文件系统里，没有 SQL 能反查，只能全读 files 表。
// 各后端的键空间是分开的：local 与 s3 的同名键不是同一个对象，必须按后端分别算引用。
func (m *Migrator) referencedKeys(ctx context.Context) (map[string]map[string]bool, error) {
	files, err := m.listAllFiles(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for _, f := range files {
		if out[f.Backend] == nil {
			out[f.Backend] = map[string]bool{}
		}
		out[f.Backend][f.StorageKey] = true
	}
	return out, nil
}
