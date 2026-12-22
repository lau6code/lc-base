package datacopy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/storage"
)

// 一份要复制到目标后端的对象。
type ObjectCopy struct {
	// 复制过去用同一个键，键空间才对得上。
	Key string
	// 源内容摘要，非空时复制前后都要核对。
	ChecksumSHA256 string
}

type StorageResult struct {
	Driver string `json:"driver"`
	Copied int    `json:"copied"`
	Bytes  int64  `json:"bytes"`
}

// 把源后端对象按同样的键复制到目标后端；每个对象都读回重算摘要核对。
func CopyObjects(ctx context.Context, src, dst storage.Storage, objects []ObjectCopy) (StorageResult, error) {
	result := StorageResult{Driver: dst.Driver()}
	for _, obj := range objects {
		written, err := copyObject(ctx, src, dst, obj)
		if err != nil {
			return result, err
		}
		result.Copied++
		result.Bytes += written
	}
	return result, nil
}

func copyObject(ctx context.Context, src, dst storage.Storage, obj ObjectCopy) (int64, error) {
	rc, err := src.Get(ctx, obj.Key)
	if err != nil {
		return 0, fmt.Errorf("读源对象 %q: %w", obj.Key, err)
	}
	data, readErr := io.ReadAll(rc)
	closeErr := rc.Close()
	if readErr != nil {
		return 0, fmt.Errorf("读源对象 %q: %w", obj.Key, readErr)
	}
	if closeErr != nil {
		return 0, fmt.Errorf("关源对象 %q: %w", obj.Key, closeErr)
	}
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])
	if obj.ChecksumSHA256 != "" && !strings.EqualFold(checksum, obj.ChecksumSHA256) {
		return 0, fmt.Errorf("源对象 %q 的摘要 %s 与登记的 %s 不一致（源数据已损坏）",
			obj.Key, checksum, obj.ChecksumSHA256)
	}

	blob, err := dst.Put(ctx, bytes.NewReader(data), int64(len(data)), storage.PutMeta{})
	if err != nil {
		return 0, fmt.Errorf("写目标对象 %q: %w", obj.Key, err)
	}
	if blob.Key != obj.Key {
		return 0, fmt.Errorf("目标对象写成了键 %q, 期望 %q", blob.Key, obj.Key)
	}

	back, err := readBackObject(ctx, dst, obj.Key)
	if err != nil {
		return 0, fmt.Errorf("读回目标对象 %q: %w", obj.Key, err)
	}
	backSum := sha256.Sum256(back)
	if hex.EncodeToString(backSum[:]) != checksum {
		return 0, fmt.Errorf("目标对象 %q 读回的摘要与源不一致（目标写入有问题）", obj.Key)
	}
	return int64(len(data)), nil
}

func readBackObject(ctx context.Context, dst storage.Storage, key string) ([]byte, error) {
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
