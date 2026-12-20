package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func collectKeys(t *testing.T, s Storage, prefix string) []string {
	t.Helper()
	out := []string{}
	if err := s.List(context.Background(), prefix, func(key string) error {
		out = append(out, key)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// 连接参数逐项读取而非拼 DSN；前缀不能用 LC_（配置层保留前缀）。
var liveStorageDialects = []struct {
	name   string
	prefix string
}{
	{name: "postgres", prefix: "LAU6_LIVE_POSTGRES"},
	{name: "mysql", prefix: "LAU6_LIVE_MYSQL"},
}

// 只看 <前缀>_HOST 是否存在：在位但留空不跳过，交给 Validate 报错。
func liveStorageTarget(dialect, prefix string) (store.Target, bool) {
	if _, ok := os.LookupEnv(prefix + "_HOST"); !ok {
		return store.Target{}, false
	}
	return store.Target{Driver: dialect, Params: store.ConnParams{
		Host:     os.Getenv(prefix + "_HOST"),
		Port:     os.Getenv(prefix + "_PORT"),
		Username: os.Getenv(prefix + "_USER"),
		Password: os.Getenv(prefix + "_PASSWORD"),
		Name:     os.Getenv(prefix + "_NAME"),
	}}, true
}

const liveStorageDBName = "lc_storage_test"

// db 后端的方言差异只跑 sqlite 等于没验；未配连接参数跳过，配了失败必须报错。
func TestLiveDBBackend(t *testing.T) {
	for _, d := range liveStorageDialects {
		t.Run(d.name, func(t *testing.T) {
			target, ok := liveStorageTarget(d.name, d.prefix)
			if !ok {
				t.Skipf("未设置 %s_HOST，跳过实库验证", d.prefix)
			}
			liveDBBackendRun(t, d.name, target)
		})
	}
}

// 专用库：store 的实库验证会 DROP 全部表重建，go test 默认并行跑包，共用库会互相干扰。
func liveStorageDB(t *testing.T, dialect string, target store.Target) *store.DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 建库/删库要连到已存在的库上执行。
	admin, err := target.OpenSQL()
	if err != nil {
		t.Fatalf("打开 %s 失败: %v", dialect, err)
	}
	defer admin.Close()
	if _, err := admin.ExecContext(ctx, "DROP DATABASE IF EXISTS "+liveStorageDBName); err != nil {
		t.Fatalf("清库 %s 失败: %v", liveStorageDBName, err)
	}
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+liveStorageDBName); err != nil {
		t.Fatalf("建库 %s 失败: %v", liveStorageDBName, err)
	}
	t.Cleanup(func() {
		drop, err := target.OpenSQL()
		if err != nil {
			t.Errorf("打开 %s 失败: %v", dialect, err)
			return
		}
		defer drop.Close()
		if _, err := drop.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+liveStorageDBName); err != nil {
			t.Errorf("删库 %s 失败: %v", liveStorageDBName, err)
		}
	})

	dbTarget := target
	dbTarget.Params.Name = liveStorageDBName
	db, err := store.Open(dbTarget, store.PoolOptions{MaxOpen: 5, MaxIdle: 2})
	if err != nil {
		t.Fatalf("打开并迁移 %s 失败: %v", dialect, err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func liveDBBackendRun(t *testing.T, dialect string, target store.Target) {
	t.Helper()
	ctx := context.Background()
	db := liveStorageDB(t, dialect, target)

	t.Run("读写往返", func(t *testing.T) {
		content := []byte("hello")
		f := &domain.File{
			StorageKey: "live-storage-key", Backend: "db", Filename: "live.txt",
			ContentType: "text/plain", SizeBytes: int64(len(content)),
			ChecksumSHA256: sha256Hex(content),
		}
		if err := db.CreateFile(ctx, f, nil); err != nil {
			t.Fatalf("建文件失败: %v", err)
		}
		s, err := New(Options{Driver: "db", DB: DBOptions{DB: db}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := s.Close(); err != nil {
				t.Errorf("关后端: %v", err)
			}
		}()

		sum, err := s.Put(ctx, f.StorageKey, bytes.NewReader(content), int64(len(content)),
			PutMeta{FileID: f.ID})
		if err != nil {
			t.Fatalf("写失败: %v", err)
		}
		if sum != sha256Hex(content) {
			t.Fatalf("摘要 = %q, 期望 %q", sum, sha256Hex(content))
		}

		rc, err := s.Get(ctx, f.StorageKey)
		if err != nil {
			t.Fatalf("读失败: %v", err)
		}
		got, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("读内容失败: %v", err)
		}
		if err := rc.Close(); err != nil {
			t.Fatalf("关内容失败: %v", err)
		}
		if !bytes.Equal(got, content) {
			t.Fatalf("读回 = %q, 期望 %q", got, content)
		}

		// 迁移阶段 1 靠 file_id 校验写入的字节。
		rc2, err := s.(*DB).GetByFileID(ctx, f.ID)
		if err != nil {
			t.Fatalf("按 file_id 读失败: %v", err)
		}
		got2, err := io.ReadAll(rc2)
		if err != nil {
			t.Fatalf("按 file_id 读内容失败: %v", err)
		}
		if err := rc2.Close(); err != nil {
			t.Fatalf("关内容失败: %v", err)
		}
		if !bytes.Equal(got2, content) {
			t.Fatalf("按 file_id 读回 = %q, 期望 %q", got2, content)
		}

		info, err := s.Stat(ctx, f.StorageKey)
		if err != nil {
			t.Fatalf("取信息失败: %v", err)
		}
		if info.Size != int64(len(content)) || info.ChecksumSHA256 != sha256Hex(content) {
			t.Fatalf("信息 = %+v, 期望大小 %d、摘要 %q", info, len(content), sha256Hex(content))
		}

		keys := collectKeys(t, s, "live-")
		if len(keys) != 1 || keys[0] != f.StorageKey {
			t.Fatalf("列出 = %v, 期望 [%s]", keys, f.StorageKey)
		}

		if err := s.Delete(ctx, f.StorageKey); err != nil {
			t.Fatalf("删失败: %v", err)
		}
		if _, err := db.GetFileContent(ctx, f.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("删掉后应当没有内容, 实际 %v", err)
		}
		// 清掉 files 行，避免下一子测试迁移"全部文件"时带上。
		if err := db.DeleteFile(ctx, f.ID); err != nil {
			t.Fatalf("删文件行失败: %v", err)
		}
		t.Logf("%s 上 db 后端读写往返通过", dialect)
	})

	t.Run("迁移到db后端", func(t *testing.T) {
		content := []byte("migrate-me")
		source, err := New(Options{Driver: "local", Local: LocalOptions{
			Root: filepath.Join(t.TempDir(), "files"),
		}})
		if err != nil {
			t.Fatal(err)
		}
		key := GenerateKey(time.Now())
		if _, err := source.Put(ctx, key, bytes.NewReader(content), int64(len(content)), PutMeta{}); err != nil {
			t.Fatalf("写源后端失败: %v", err)
		}
		f := &domain.File{
			StorageKey: key, Backend: "local", Filename: "live.txt", ContentType: "text/plain",
			SizeBytes: int64(len(content)), ChecksumSHA256: sha256Hex(content),
		}
		if err := db.CreateFile(ctx, f, nil); err != nil {
			t.Fatalf("建文件失败: %v", err)
		}
		if err := db.UpsertSetting(ctx, "storage.driver", "local", nil); err != nil {
			t.Fatalf("写设置失败: %v", err)
		}

		target, err := New(Options{Driver: "db", DB: DBOptions{DB: db}})
		if err != nil {
			t.Fatal(err)
		}
		m := NewMigrator(MigratorDeps{
			DB: db,
			Current: func(backend string) (Storage, error) {
				if backend == "db" {
					return target, nil
				}
				return source, nil
			},
			Target: func(opts Options) (Storage, error) { return target, nil },
			SwitchDriver: func(ctx context.Context, driver string, updates map[int64]string, actorID *int64) error {
				tx, err := db.Begin(ctx)
				if err != nil {
					return err
				}
				for id, k := range updates {
					if err := tx.MigrateFileBackend(ctx, id, driver, k, actorID); err != nil {
						return errors.Join(err, tx.Rollback())
					}
				}
				if err := tx.UpsertSetting(ctx, "storage.driver", driver, actorID); err != nil {
					return errors.Join(err, tx.Rollback())
				}
				return tx.Commit()
			},
		})

		actor, err := db.CreateUser(ctx, "live-migrate-actor", "h", "local", "操作者", "", nil)
		if err != nil {
			t.Fatalf("建操作者失败: %v", err)
		}
		result, err := m.Migrate(ctx, "db", Options{Driver: "db"}, &actor.ID)
		if err != nil {
			t.Fatalf("迁移失败: %v", err)
		}
		if result.Migrated != 1 || result.Failed != 0 || !result.Switched {
			t.Fatalf("迁移结果 = %+v, 期望迁移 1 个、失败 0 个、已切换", result)
		}
		data, err := db.GetFileContent(ctx, f.ID)
		if err != nil {
			t.Fatalf("读内容失败: %v", err)
		}
		if !bytes.Equal(data, content) {
			t.Fatalf("库里的内容 = %q, 期望 %q", data, content)
		}
		got, err := db.FileByID(ctx, f.ID)
		if err != nil {
			t.Fatalf("读文件失败: %v", err)
		}
		if got.Backend != "db" {
			t.Fatalf("files 行 = backend %q, 期望 db", got.Backend)
		}
		// 操作者要传到 files、file_contents 与 storage.driver 三处。
		if got.UpdatedBy == nil || *got.UpdatedBy != actor.ID {
			t.Fatalf("files.updated_by = %v, 期望 %d", got.UpdatedBy, actor.ID)
		}
		var contentActor sql.NullInt64
		if err := db.QueryRow(ctx,
			`SELECT created_by FROM file_contents WHERE file_id = ?`, f.ID).Scan(&contentActor); err != nil {
			t.Fatalf("读 file_contents 的操作者失败: %v", err)
		}
		if !contentActor.Valid || contentActor.Int64 != actor.ID {
			t.Fatalf("file_contents.created_by = %v, 期望 %d", contentActor, actor.ID)
		}
		setting, err := db.GetSetting(ctx, "storage.driver")
		if err != nil {
			t.Fatalf("读 storage.driver 失败: %v", err)
		}
		if setting.UpdatedBy == nil || *setting.UpdatedBy != actor.ID {
			t.Fatalf("storage.driver 的 updated_by = %v, 期望 %d", setting.UpdatedBy, actor.ID)
		}
		var runCreatedBy, runUpdatedBy sql.NullInt64
		if err := db.QueryRow(ctx,
			`SELECT created_by, updated_by FROM storage_migration_runs ORDER BY id DESC LIMIT 1`).
			Scan(&runCreatedBy, &runUpdatedBy); err != nil {
			t.Fatalf("读运行记录的操作者失败: %v", err)
		}
		if !runCreatedBy.Valid || runCreatedBy.Int64 != actor.ID ||
			!runUpdatedBy.Valid || runUpdatedBy.Int64 != actor.ID {
			t.Fatalf("运行记录的操作者 = created_by %v / updated_by %v, 期望 %d",
				runCreatedBy, runUpdatedBy, actor.ID)
		}
		t.Logf("%s 上迁到 db 后端通过", dialect)
	})
}
