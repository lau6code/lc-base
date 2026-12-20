// Package fsatomic 提供原子的文件替换写入，依赖 POSIX rename 语义。
package fsatomic

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// 写临时文件 → fsync → chmod → rename → fsync 父目录；目标目录必须已存在，权限由调用方负责。
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeFileAtomic(path, data, perm, syncDir)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode, syncParent func(string) error) (err error) {
	dir := filepath.Dir(path)
	info, statErr := os.Stat(dir)
	if statErr != nil {
		return fmt.Errorf("写 %s: 目标目录 %s 不可用: %w", path, dir, statErr)
	}
	if !info.IsDir() {
		return fmt.Errorf("写 %s: 目标目录 %s 不是目录", path, dir)
	}

	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("创建临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("清理临时文件 %s: %w", tmpName, rmErr))
		}
	}()

	if _, wErr := tmp.Write(data); wErr != nil {
		return errors.Join(fmt.Errorf("写临时文件: %w", wErr), tmp.Close())
	}
	if sErr := tmp.Sync(); sErr != nil {
		return errors.Join(fmt.Errorf("同步临时文件: %w", sErr), tmp.Close())
	}
	if cErr := tmp.Close(); cErr != nil {
		return fmt.Errorf("关闭临时文件: %w", cErr)
	}
	// 在 rename 之前设权限，避免以临时文件权限暴露。
	if cErr := os.Chmod(tmpName, perm); cErr != nil {
		return fmt.Errorf("设置权限 %s: %w", perm, cErr)
	}
	if rErr := os.Rename(tmpName, path); rErr != nil {
		return fmt.Errorf("原子替换 %s: %w", path, rErr)
	}
	if sErr := syncParent(dir); sErr != nil {
		return fmt.Errorf("同步目录 %s: %w", dir, sErr)
	}
	return nil
}

// 让 rename 产生的目录项落盘。
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
