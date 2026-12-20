package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

const dbListPageSize = 200

type DBOptions struct {
	DB *store.DB
}

// 数据库 BLOB 后端：字节存 file_contents(file_id, data, checksum_sha256)。
type DB struct {
	db *store.DB
	// 测试注入点：从查页数判断列举是否提前停止。
	listFiles func(ctx context.Context, page, pageSize int, createdBy *int64) ([]domain.File, int, error)
}

func NewDB(o DBOptions) (*DB, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("db 后端缺少数据库句柄")
	}
	d := &DB{db: o.DB}
	d.listFiles = d.db.ListFiles
	return d, nil
}

func (d *DB) Driver() string { return "db" }

// 按 file_id 写入；不能按键反查，迁移阶段 1 的新键还没进 files 表。
func (d *DB) Put(ctx context.Context, key string, r io.Reader, size int64, meta PutMeta) (string, error) {
	if meta.FileID <= 0 {
		return "", fmt.Errorf("db 后端写入 %q 需要 file_id（file_contents.file_id 是 files.id 的主键）", key)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("读入 %q 的内容: %w", key, err)
	}
	if err := checkSize(key, size, int64(len(data))); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])
	if meta.SkipMetadata {
		if err := d.db.PutFileContentOnly(ctx, meta.FileID, data, checksum, meta.ActorID); err != nil {
			return "", fmt.Errorf("写文件 %d 的内容: %w", meta.FileID, err)
		}
		return checksum, nil
	}
	if err := d.db.PutFileContent(ctx, meta.FileID, data, checksum, meta.ActorID); err != nil {
		return "", fmt.Errorf("写文件 %d 的内容: %w", meta.FileID, err)
	}
	return checksum, nil
}

func (d *DB) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	f, err := d.fileByKey(ctx, key)
	if err != nil {
		return nil, err
	}
	return d.GetByFileID(ctx, f.ID)
}

// 按主键读回；迁移阶段 1 新键还没进 files 表，不能按键读代替。
func (d *DB) GetByFileID(ctx context.Context, fileID int64) (io.ReadCloser, error) {
	data, err := d.db.GetFileContent(ctx, fileID)
	if err != nil {
		return nil, fmt.Errorf("读文件 %d 的内容: %w", fileID, err)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (d *DB) Delete(ctx context.Context, key string) error {
	f, err := d.fileByKey(ctx, key)
	if err != nil {
		return err
	}
	if err := d.db.DeleteFileContent(ctx, f.ID); err != nil {
		return fmt.Errorf("删文件 %d 的内容: %w", f.ID, err)
	}
	return nil
}

func (d *DB) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	f, err := d.fileByKey(ctx, key)
	if err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{Size: f.SizeBytes, ChecksumSHA256: f.ChecksumSHA256}, nil
}

// 只列 backend='db' 的文件，分页查、逐个回调。
func (d *DB) List(ctx context.Context, prefix string, fn func(key string) error) error {
	for page := 1; ; page++ {
		files, total, err := d.listFilesPage(ctx, page, dbListPageSize)
		if err != nil {
			return fmt.Errorf("列文件: %w", err)
		}
		for _, f := range files {
			if f.Backend != "db" {
				continue
			}
			if !strings.HasPrefix(f.StorageKey, prefix) {
				continue
			}
			if err := fn(f.StorageKey); err != nil {
				return err
			}
		}
		if len(files) == 0 || page*dbListPageSize >= total {
			return nil
		}
	}
}

// 不关数据库句柄，那是调用方的。
func (d *DB) Close() error { return nil }

func (d *DB) listFilesPage(ctx context.Context, page, pageSize int) ([]domain.File, int, error) {
	if d.listFiles == nil {
		return d.db.ListFiles(ctx, page, pageSize, nil)
	}
	return d.listFiles(ctx, page, pageSize, nil)
}

func (d *DB) fileByKey(ctx context.Context, key string) (*domain.File, error) {
	f, err := d.db.FileByStorageKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("按 storage_key %q 查文件: %w", key, err)
	}
	return f, nil
}

type dbOrphanContent struct {
	FileID int64
	Size   int64
}

// dbOrphanContents 列没有对应 db 后端 files 行的 file_contents；仓储层没有对应方法，直接写 SQL。
func dbOrphanContents(ctx context.Context, db *store.DB) ([]dbOrphanContent, error) {
	rows, err := db.Query(ctx, `SELECT fc.file_id, LENGTH(fc.data) FROM file_contents fc
		LEFT JOIN files f ON f.id = fc.file_id
		WHERE f.id IS NULL OR f.backend <> 'db'`)
	if err != nil {
		return nil, fmt.Errorf("列数据库后端的孤儿内容: %w", err)
	}
	defer rows.Close()
	out := []dbOrphanContent{}
	for rows.Next() {
		var o dbOrphanContent
		if err := rows.Scan(&o.FileID, &o.Size); err != nil {
			return nil, fmt.Errorf("读数据库后端的孤儿内容: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历数据库后端的孤儿内容: %w", err)
	}
	return out, nil
}
