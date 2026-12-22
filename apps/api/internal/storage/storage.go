// Package storage 是文件存储后端抽象与迁移工具；元数据在 files 表里，后端只管字节。
package storage

import (
	"context"
	"fmt"
	"io"
	"log/slog"
)

type Storage interface {
	Driver() string
	// Put 写入内容并返回内容寻址的键；后端里已有同样内容时不重复写，返回的 Blob.Created 为假。
	Put(ctx context.Context, r io.Reader, size int64, meta PutMeta) (Blob, error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	// 回调式：对象可能上百万，不攒成切片。
	List(ctx context.Context, prefix string, fn func(key string) error) error
	Close() error
}

type PutMeta struct {
	// ActorID 是操作者，写进字节所在行的审计列；nil = 无操作者。
	ActorID *int64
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
	// Logger 给后端记内部降级用；nil 时后端用 slog.Default()。
	Logger *slog.Logger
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
		if o.S3.Logger == nil {
			o.S3.Logger = o.Logger
		}
		return NewS3(o.S3)
	}
	return nil, fmt.Errorf("未知的 storage.driver: %q", o.Driver)
}
