package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/fsatomic"
)

const (
	localDirPerm  os.FileMode = 0o755
	localFilePerm os.FileMode = 0o644
)

type LocalOptions struct {
	Root string
}

type Local struct {
	root string
}

func NewLocal(root string) *Local { return &Local{root: root} }

func (l *Local) Driver() string { return "local" }

// 走原子替换：写到一半崩了不会留下半截文件。
func (l *Local) Put(ctx context.Context, r io.Reader, size int64, meta PutMeta) (Blob, error) {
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
	path, err := l.resolve(key)
	if err != nil {
		return Blob{}, err
	}
	blob := Blob{Key: key, ChecksumSHA256: checksum, Size: int64(len(data))}
	info, statErr := os.Stat(path)
	switch {
	case statErr == nil && info.Size() == blob.Size:
		// 只比大小：重算一遍摘要要把这个文件整个再读一次，正好抵消去重省下的那次写。
		return blob, nil
	case statErr != nil && !errors.Is(statErr, fs.ErrNotExist):
		return Blob{}, fmt.Errorf("取 %s 的信息: %w", key, statErr)
	}
	// 大小对不上说明文件坏了（截断、被外部改过）：按内容重写一遍修好。
	if err := ctx.Err(); err != nil {
		return Blob{}, fmt.Errorf("写 %s: %w", key, err)
	}
	// fsatomic 不建目录，键的目录结构由本后端自己建。
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, localDirPerm); err != nil {
		return Blob{}, fmt.Errorf("建目录 %s: %w", dir, err)
	}
	if err := fsatomic.WriteFileAtomic(path, data, localFilePerm); err != nil {
		return Blob{}, fmt.Errorf("原子写 %s: %w", key, err)
	}
	blob.Created = true
	return blob, nil
}

func (l *Local) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	path, err := l.resolveObject(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开 %s: %w", key, err)
	}
	return f, nil
}

func (l *Local) Delete(ctx context.Context, key string) error {
	path, err := l.resolveObject(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("删除 %s: %w", key, err)
	}
	return nil
}

// 要读完整个对象算摘要；频繁拿大小请用 files 表里记的值。
func (l *Local) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	path, err := l.resolveObject(key)
	if err != nil {
		return ObjectInfo{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("取 %s 的信息: %w", key, err)
	}
	if info.IsDir() {
		return ObjectInfo{}, fmt.Errorf("%s 是目录，不是对象", key)
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("算 %s 的摘要: %w", key, err)
	}
	return ObjectInfo{Size: info.Size(), ChecksumSHA256: sum}, nil
}

// 前缀是普通字符串前缀；符号链接不是本后端的对象，跳过。
func (l *Local) List(ctx context.Context, prefix string, fn func(key string) error) error {
	if prefix != "" {
		if err := validateKey(prefix); err != nil {
			return err
		}
	}
	if _, err := os.Stat(l.root); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("取存储根目录 %s: %w", l.root, err)
	}
	// 根目录本身可以是符号链接，须先用解析后的根。
	root, err := filepath.EvalSymlinks(l.root)
	if err != nil {
		return fmt.Errorf("解析存储根目录 %s: %w", l.root, err)
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) {
			return nil
		}
		return fn(key)
	})
	if err != nil {
		return fmt.Errorf("列 %s 下的对象: %w", l.root, err)
	}
	return nil
}

func (l *Local) Close() error { return nil }

// 挡住目录分量里的符号链接；最后一段由 resolveObject 挡。
func (l *Local) resolve(key string) (string, error) {
	if err := validateKey(key); err != nil {
		return "", err
	}
	if err := l.checkDirComponents(key); err != nil {
		return "", err
	}
	return filepath.Join(l.root, filepath.FromSlash(key)), nil
}

// 挡住对象本身是符号链接，避免顺链接操作根目录之外的文件。
func (l *Local) resolveObject(key string) (string, error) {
	path, err := l.resolve(key)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		return "", fmt.Errorf("取对象 %q 的信息: %w", key, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("对象 %q 是符号链接，不在本后端的管理范围内", key)
	}
	return path, nil
}

// 逐段 Lstat 挡住符号链接；检查与操作间的竞态在当前威胁模型下可接受（根目录只由服务自己写）。
func (l *Local) checkDirComponents(key string) error {
	segs := strings.Split(key, "/")
	if len(segs) <= 1 {
		return nil
	}
	cur := l.root
	for _, seg := range segs[:len(segs)-1] {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("检查路径分量 %s: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("路径分量 %s 是符号链接：键 %q 会落到存储根目录之外", cur, key)
		}
	}
	return nil
}

// 键会进数据库，任何拼接失误都会变成路径穿越。
func validateKey(key string) error {
	if key == "" {
		return fmt.Errorf("对象键不能为空")
	}
	if strings.ContainsRune(key, 0) {
		return fmt.Errorf("对象键 %q 含 NUL 字节", key)
	}
	if strings.ContainsRune(key, '\\') {
		return fmt.Errorf("对象键 %q 含反斜杠", key)
	}
	if filepath.IsAbs(key) {
		return fmt.Errorf("对象键 %q 是绝对路径", key)
	}
	for _, seg := range strings.Split(key, "/") {
		switch seg {
		case "":
			return fmt.Errorf("对象键 %q 有空路径段", key)
		case ".":
			return fmt.Errorf("对象键 %q 有 %q 路径段", key, ".")
		case "..":
			return fmt.Errorf("对象键 %q 有 %q 路径段", key, "..")
		}
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// size < 0 表示未知，不校验。
func checkSize(key string, size, actual int64) error {
	if size < 0 {
		return nil
	}
	if size != actual {
		return fmt.Errorf("对象 %q 的内容长度 = %d, 与声明的 %d 不符", key, actual, size)
	}
	return nil
}
