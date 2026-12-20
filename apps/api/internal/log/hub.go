package log

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 日志文件工具：列出与定位日志目录里的文件，按 rotatingWriter 的命名规则反查，
// 避免运维页列出的文件与实际落盘对不上。

type LogFile struct {
	Name       string `json:"name"`
	SizeBytes  int64  `json:"size_bytes"`
	ModifiedAt int64  `json:"modified_at"`
}

// 列出日志目录里属于 baseName 的日志文件，按修改时间从新到旧；
// 目录不存在或没有匹配文件返回空列表，不是故障。
func ListFiles(dir, baseName string) ([]LogFile, error) {
	if dir == "" || baseName == "" {
		return nil, fmt.Errorf("日志目录或文件名不能为空")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []LogFile{}, nil
		}
		return nil, fmt.Errorf("读日志目录 %s: %w", dir, err)
	}
	base := strings.TrimSuffix(baseName, filepath.Ext(baseName))
	files := []LogFile{}
	for _, e := range entries {
		if e.IsDir() || !isLogFileName(e.Name(), base) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, fmt.Errorf("读日志文件信息 %s: %w", e.Name(), err)
		}
		files = append(files, LogFile{
			Name:       e.Name(),
			SizeBytes:  info.Size(),
			ModifiedAt: info.ModTime().Unix(),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].ModifiedAt != files[j].ModifiedAt {
			return files[i].ModifiedAt > files[j].ModifiedAt
		}
		return files[i].Name > files[j].Name
	})
	return files, nil
}

// 判断文件名是否为 base 对应的日志文件：base.log、base.日期.log、base.日期.NNN.log、base.NNN.log。
func isLogFileName(name, base string) bool {
	if !strings.HasSuffix(name, ".log") {
		return false
	}
	stem := strings.TrimSuffix(name, ".log")
	if stem == base {
		return true
	}
	rest := strings.TrimPrefix(stem, base+".")
	if rest == "" || rest == stem {
		return false
	}
	// 剩下的部分要么是纯序号，要么是日期（可带序号后缀）。
	if isAllDigits(rest) {
		return true
	}
	parts := strings.Split(rest, ".")
	if len(parts) > 2 {
		return false
	}
	if _, err := time.Parse("2006-01-02", parts[0]); err != nil {
		return false
	}
	return len(parts) == 1 || isAllDigits(parts[1])
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// 定位日志文件并返回绝对路径；只认 ListFiles 会列出的文件名，路径分隔符与上级目录一律拒绝。
func ResolveFile(dir, baseName, name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("缺少日志文件名")
	}
	if name != filepath.Base(name) || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("日志文件名不合法: %q", name)
	}
	base := strings.TrimSuffix(baseName, filepath.Ext(baseName))
	if !isLogFileName(name, base) {
		return "", fmt.Errorf("日志文件名不属于当前日志文件: %q", name)
	}
	path := filepath.Join(dir, name)
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("读日志文件 %s: %w", name, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("日志文件 %s 是目录", name)
	}
	return path, nil
}
