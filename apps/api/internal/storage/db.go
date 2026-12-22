package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/store"
)

const dbListPageSize = 200

type DBOptions struct {
	DB *store.DB
}

// 数据库 BLOB 后端：字节存 file_contents(checksum_sha256, data)，按内容摘要共享。
type DB struct {
	db *store.DB
}

func NewDB(o DBOptions) (*DB, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("db 后端缺少数据库句柄")
	}
	return &DB{db: o.DB}, nil
}

func (d *DB) Driver() string { return "db" }

func (d *DB) Put(ctx context.Context, r io.Reader, size int64, meta PutMeta) (Blob, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Blob{}, fmt.Errorf("读入文件内容: %w", err)
	}
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])
	key := BlobKey(checksum)
	if err := checkSize(key, size, int64(len(data))); err != nil {
		return Blob{}, err
	}
	created, err := d.db.PutFileContent(ctx, checksum, data, meta.ActorID)
	if err != nil {
		return Blob{}, fmt.Errorf("写内容 %s: %w", checksum, err)
	}
	return Blob{Key: key, ChecksumSHA256: checksum, Size: int64(len(data)), Created: created}, nil
}

func (d *DB) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	checksum, err := BlobChecksumFromKey(key)
	if err != nil {
		return nil, err
	}
	data, err := d.db.GetFileContent(ctx, checksum)
	if err != nil {
		return nil, fmt.Errorf("读内容 %s: %w", checksum, err)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (d *DB) Delete(ctx context.Context, key string) error {
	checksum, err := BlobChecksumFromKey(key)
	if err != nil {
		return err
	}
	if err := d.db.DeleteFileContent(ctx, checksum); err != nil {
		return fmt.Errorf("删内容 %s: %w", checksum, err)
	}
	return nil
}

func (d *DB) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	checksum, err := BlobChecksumFromKey(key)
	if err != nil {
		return ObjectInfo{}, err
	}
	size, err := d.db.FileContentSize(ctx, checksum)
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("取内容 %s 的大小: %w", checksum, err)
	}
	return ObjectInfo{Size: size, ChecksumSHA256: checksum}, nil
}

func (d *DB) List(ctx context.Context, prefix string, fn func(key string) error) error {
	checksums, err := d.db.ListFileContents(ctx)
	if err != nil {
		return fmt.Errorf("列内容: %w", err)
	}
	for _, checksum := range checksums {
		if !IsChecksum(checksum) {
			return fmt.Errorf("内容摘要 %q 不是 sha256 的小写十六进制串", checksum)
		}
		key := BlobKey(checksum)
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if err := fn(key); err != nil {
			return err
		}
	}
	return nil
}

// 不关数据库句柄，那是调用方的。
func (d *DB) Close() error { return nil }

// dbOrphanContent 是没有文件行引用的字节：文件行删了，字节还留着。
type dbOrphanContent struct {
	Checksum string
	Size     int64
}

// dbOrphanContents 列没有 db 后端文件行引用的 file_contents。仓储层没有对应方法，直接写 SQL。
func dbOrphanContents(ctx context.Context, db *store.DB) ([]dbOrphanContent, error) {
	rows, err := db.Query(ctx, `SELECT fc.checksum_sha256, LENGTH(fc.data) FROM file_contents fc
		LEFT JOIN files f ON f.backend = 'db' AND f.checksum_sha256 = fc.checksum_sha256
		WHERE f.id IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("列数据库后端的孤儿内容: %w", err)
	}
	defer rows.Close()
	out := []dbOrphanContent{}
	for rows.Next() {
		var o dbOrphanContent
		if err := rows.Scan(&o.Checksum, &o.Size); err != nil {
			return nil, fmt.Errorf("读数据库后端的孤儿内容: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历数据库后端的孤儿内容: %w", err)
	}
	return out, nil
}
