// Package log 负责日志初始化与文件轮转，双写 stdout 与文件。
// 保留期按文件名日期判断而不用 mtime（容器重建/备份会改它）；级别用 slog.LevelVar 原子热改。
package log

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Options struct {
	// 空则按 info。
	Level string
	// console|file|both，空则按 both。
	Output string
	File   FileOptions
}

type FileOptions struct {
	// output 含 file 时必须为 true。
	Enabled bool
	Dir     string
	// 实际落盘带日期后缀；本包不设默认值，由调用方传入。
	Filename  string
	MaxSizeMB int
	// daily（按天，默认）| size（只按大小）。
	Rotate     string
	RetainDays int
}

type Logger struct {
	Logger *slog.Logger
	// 进程退出前必须调用。
	Closer io.Closer
	// levelVar 是原子可变级别句柄：设置页改 logging.level 立即生效，
	// 不重建 handler 或文件写入器。
	levelVar *slog.LevelVar
	// hub 是实时日志的广播中心：运维页从这里取行。
	hub *Hub
}

// Hub 返回实时日志的广播中心。
func (l *Logger) Hub() *Hub { return l.hub }

// SetLevel 非法级别返回错误且不改动当前级别：不因一次误操作把日志全关了。
func (l *Logger) SetLevel(raw string) error {
	level, err := parseLevel(raw)
	if err != nil {
		return err
	}
	l.levelVar.Set(level)
	return nil
}

func (l *Logger) Level() slog.Level {
	return l.levelVar.Level()
}

// 文件日志打不开是致命错误：静默降级成只打控制台会让人以为日志存下来了。
func New(opts Options) (*Logger, error) {
	level, err := parseLevel(opts.Level)
	if err != nil {
		return nil, err
	}

	output := strings.ToLower(strings.TrimSpace(opts.Output))
	if output == "" {
		output = "both"
	}
	switch output {
	case "console", "file", "both":
	default:
		return nil, fmt.Errorf("logging.output 非法（%q）：支持 console|file|both", opts.Output)
	}

	var writers []io.Writer
	var closer io.Closer = noopCloser{}

	hub := NewHub()
	// 广播中心接在输出链最前：不论输出目标是控制台还是文件，实时日志都有。
	writers = append(writers, hub)

	if output == "console" || output == "both" {
		writers = append(writers, os.Stdout)
	}
	if output == "file" || output == "both" {
		if !opts.File.Enabled {
			return nil, fmt.Errorf("logging.output=%q 要求 logging.file.enabled=true", output)
		}
		w, c, err := newRotatingWriter(opts.File)
		if err != nil {
			return nil, err
		}
		writers = append(writers, w)
		closer = c
	}

	levelVar := new(slog.LevelVar)
	levelVar.Set(level)
	handler := slog.NewJSONHandler(&fanoutWriter{writers: writers}, &slog.HandlerOptions{
		Level: levelVar,
	})
	return &Logger{Logger: slog.New(handler), Closer: closer, levelVar: levelVar, hub: hub}, nil
}

// 各目标独立写：一个失败（如 stdout 管道断）不影响其余目标，io.MultiWriter 做不到。
type fanoutWriter struct {
	writers []io.Writer
}

func (w *fanoutWriter) Write(p []byte) (int, error) {
	var firstErr error
	for _, ww := range w.writers {
		if _, err := ww.Write(p); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil && !w.writesToStderr() {
		// slog 会丢弃 handler 返回的 error，文件写失败（磁盘满/目录被删/权限）
		// 对调用方不可见；落到 stderr 至少还能看到最后一条，但不是错误上报的替代品。
		if _, err := os.Stderr.Write(p); err != nil {
			firstErr = errors.Join(firstErr, fmt.Errorf("写 stderr 兜底失败: %w", err))
		}
	}
	return len(p), firstErr
}

// writesToStderr 已有 os.Stderr 时不能再兜底写一遍，否则同一条日志出现两次。
func (w *fanoutWriter) writesToStderr() bool {
	for _, ww := range w.writers {
		if ww == os.Stderr {
			return true
		}
	}
	return false
}

// 未知级别即配置错误：静默降级成 info 会让人以为开了 debug。
func parseLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("logging.level 非法（%q）：支持 debug|info|warn|warning|error", raw)
	}
}

type noopCloser struct{}

func (noopCloser) Close() error { return nil }

type rotatingWriter struct {
	cfg      FileOptions
	baseName string
	mode     string
	now      func() time.Time
	mu       sync.Mutex
	file     *os.File
	curPath  string
	curSize  int64
	seq      int

	// done 在 Close 时关闭，清理协程据此退出：日志器都关了不该再动日志目录。
	done      chan struct{}
	closeOnce sync.Once
	// loopExited 在清理协程退出时关闭，供调用方确定性得知协程已停。
	loopExited        chan struct{}
	retentionInterval time.Duration
}

const defaultRetentionInterval = 24 * time.Hour

// 只认 size，其余按天切；非法值只可能来自手改配置，回退 daily 不会丢日志。
func parseRotateMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "size":
		return "size"
	default:
		return "daily"
	}
}

// 参数缺失即配置错误：没有安全默认值，猜一个比报错更糟。
func newRotatingWriter(cfg FileOptions) (io.Writer, io.Closer, error) {
	w, err := newRotatingWriterWithClock(cfg, time.Now)
	if err != nil {
		return nil, nil, err
	}
	go w.retentionLoop()
	return w, w, nil
}

// 同 newRotatingWriter 但可注入时钟且不启动清理协程（测试要确定性断言 cleanup）。
func newRotatingWriterWithClock(cfg FileOptions, clock func() time.Time) (*rotatingWriter, error) {
	if cfg.Dir == "" {
		return nil, fmt.Errorf("logging.file.dir 不能为空")
	}
	if cfg.Filename == "" {
		return nil, fmt.Errorf("logging.file.filename 不能为空")
	}
	if cfg.MaxSizeMB <= 0 {
		return nil, fmt.Errorf("logging.file.max_size_mb 缺失或非法（需 >0）")
	}
	if cfg.RetainDays <= 0 {
		return nil, fmt.Errorf("logging.file.retain_days 缺失或非法（需 >0）")
	}

	base := strings.TrimSuffix(cfg.Filename, filepath.Ext(cfg.Filename))
	w := &rotatingWriter{
		cfg:               cfg,
		baseName:          base,
		mode:              parseRotateMode(cfg.Rotate),
		now:               clock,
		done:              make(chan struct{}),
		loopExited:        make(chan struct{}),
		retentionInterval: defaultRetentionInterval,
	}
	if err := w.rotateIfNeeded(clock()); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := w.now()
	if err := w.rotateIfNeeded(now); err != nil {
		return 0, err
	}

	maxBytes := int64(w.cfg.MaxSizeMB) * 1024 * 1024
	if w.curSize+int64(len(p)) > maxBytes {
		w.seq++
		if err := w.openFile(now); err != nil {
			return 0, err
		}
	}

	n, err := w.file.Write(p)
	w.curSize += int64(n)
	return n, err
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// 先停清理协程：日志器关了不该再动日志目录。
	w.closeOnce.Do(func() { close(w.done) })
	if w.file != nil {
		return w.file.Close()
	}
	return nil
}

func (w *rotatingWriter) rotateIfNeeded(now time.Time) error {
	expected := w.filePath(now, w.seq)
	if w.file != nil && w.curPath == expected {
		return nil
	}
	w.seq = 0
	return w.openFile(now)
}

func (w *rotatingWriter) openFile(now time.Time) error {
	if err := os.MkdirAll(w.cfg.Dir, 0o755); err != nil {
		return fmt.Errorf("创建日志目录失败: %w", err)
	}
	if w.file != nil {
		// 关旧文件失败不拦轮转（新文件才是接下来要写的地方），但必须留痕，否则句柄泄漏无从查起。
		if err := w.file.Close(); err != nil {
			slog.Warn("日志轮转：关闭旧文件失败", "path", w.curPath, "err", err)
		}
	}
	path := w.filePath(now, w.seq)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("打开日志文件失败: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		if cerr := f.Close(); cerr != nil {
			slog.Warn("日志轮转：关闭刚打开的文件失败", "path", path, "err", cerr)
		}
		return fmt.Errorf("读取日志文件信息失败: %w", err)
	}
	w.file = f
	w.curPath = path
	w.curSize = info.Size()
	return nil
}

// filePath：daily 为 <base>.<YYYY-MM-DD>.log（大小触发加 .NNN），
// size 为 <base>.log 起步递增 .NNN（不嵌日期）。
func (w *rotatingWriter) filePath(now time.Time, seq int) string {
	var name string
	switch w.mode {
	case "size":
		if seq == 0 {
			name = w.baseName
		} else {
			name = fmt.Sprintf("%s.%03d", w.baseName, seq)
		}
	default: // daily
		name = fmt.Sprintf("%s.%s", w.baseName, now.Format("2006-01-02"))
		if seq > 0 {
			name = fmt.Sprintf("%s.%03d", name, seq)
		}
	}
	return filepath.Join(w.cfg.Dir, name+".log")
}

// 收到 done 就退出：日志器关了之后不该再删用户日志文件。
func (w *rotatingWriter) retentionLoop() {
	defer close(w.loopExited)
	ticker := time.NewTicker(w.retentionInterval)
	defer ticker.Stop()
	w.cleanup()
	for {
		select {
		case <-ticker.C:
			w.cleanup()
		case <-w.done:
			return
		}
	}
}

// 判据用文件名日期（daily），不用 mtime（容器重建/备份会改它）；size 模式无日期才退回 mtime。
// 读目录失败记 error，单文件失败记 warn。
func (w *rotatingWriter) cleanup() {
	// 持锁让 cleanup 与轮转/Close 串行：curPath 要读，且 Close 返回后不可能还有清理在跑。
	w.mu.Lock()
	defer w.mu.Unlock()

	select {
	case <-w.done:
		return
	default:
	}

	entries, err := os.ReadDir(w.cfg.Dir)
	if err != nil {
		slog.Error("日志保留期清理失败：读取日志目录失败", "dir", w.cfg.Dir, "err", err)
		return
	}
	cutoff := w.now().AddDate(0, 0, -w.cfg.RetainDays)
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), w.baseName+".") {
			continue
		}
		path := filepath.Join(w.cfg.Dir, e.Name())
		// 当前正在写的文件绝不能删：size 模式下它无日期靠 mtime 判过期，
		// 低流量时 mtime 可能早已过期，删了会继续写进已 unlink 的 inode 且无任何信号。
		if path == w.curPath {
			continue
		}
		expired := false
		if w.mode == "daily" {
			expired = expiredByName(e.Name(), w.baseName, cutoff)
		} else {
			info, err := e.Info()
			if err != nil {
				slog.Warn("日志保留期清理：读取文件信息失败", "name", e.Name(), "err", err)
				continue
			}
			expired = info.ModTime().Before(cutoff)
		}
		if !expired {
			continue
		}
		if err := os.Remove(path); err != nil {
			slog.Warn("日志保留期清理：删除过期日志失败", "path", path, "err", err)
		}
	}
}

// 从文件名解析日期判断是否早于 cutoff；解析不出或前缀不符一律视为未过期，宁可多留也别误删。
func expiredByName(name, baseName string, cutoff time.Time) bool {
	if !strings.HasPrefix(name, baseName+".") {
		return false
	}
	rest := strings.TrimPrefix(name, baseName+".")
	rest = strings.TrimSuffix(rest, ".log")
	if i := strings.LastIndex(rest, "."); i >= 0 {
		rest = rest[:i]
	}
	d, err := time.ParseInLocation("2006-01-02", rest, cutoff.Location())
	if err != nil {
		return false
	}
	// 文件名只有日期，保留到当天结束。
	return d.AddDate(0, 0, 1).Before(cutoff)
}
