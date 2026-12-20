// Package storage 是文件存储后端抽象与迁移工具；元数据在 files 表里，后端只管字节。
package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"time"
)

type Storage interface {
	Driver() string
	// db 后端需要 PutMeta.FileID 把字节挂到 files 行上。
	Put(ctx context.Context, key string, r io.Reader, size int64, meta PutMeta) (string, error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	// 回调式：对象可能上百万，不攒成切片。
	List(ctx context.Context, prefix string, fn func(key string) error) error
	Close() error
}

// fileIDReader 只有 db 后端实现；迁移按能力分派。
type fileIDReader interface {
	GetByFileID(ctx context.Context, fileID int64) (io.ReadCloser, error)
}

type PutMeta struct {
	FileID int64
	// 迁移阶段 1 只写字节，files 表必须完全不动。
	SkipMetadata bool
	ActorID      *int64
}

type ObjectInfo struct {
	Size           int64
	ChecksumSHA256 string
}

type Options struct {
	Driver string
	Local  LocalOptions
	DB     DBOptions
	S3     S3Options
}

func New(o Options) (Storage, error) {
	switch o.Driver {
	case "local", "":
		if o.Local.Root == "" {
			return nil, fmt.Errorf("storage.local.root 不能为空")
		}
		return NewLocal(o.Local.Root), nil
	case "db":
		return NewDB(o.DB)
	case "s3":
		if o.S3.Bucket == "" {
			return nil, fmt.Errorf("storage.s3.bucket 不能为空")
		}
		return NewS3(o.S3)
	}
	return nil, fmt.Errorf("未知的 storage.driver: %q", o.Driver)
}

// 生成 <yyyy>/<mm>/<dd>/<hex>；文件名不拼进路径，避免路径穿越。
func GenerateKey(now time.Time) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// 可预测的键会让一个文件能覆盖另一个文件的内容。
		panic(fmt.Sprintf("生成对象键: %v", err))
	}
	return fmt.Sprintf("%s/%s/%s/%s", now.Format("2006"), now.Format("01"), now.Format("02"), hex.EncodeToString(b))
}
