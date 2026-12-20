// Package ops 是系统运维页的 HTTP 端点：运行指标、日志实时查看与下载、重启实例。
package ops

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-base/apps/api/internal/log"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/metrics"
)

type Handlers struct {
	*webapp.App
	// Metrics 是运行指标采集器；缺失时指标端点回 503。
	Metrics *metrics.Collector
	// LogHub 是实时日志的广播中心；缺失时日志流端点回 503。
	LogHub *log.Hub
}

func New(app *webapp.App, collector *metrics.Collector, hub *log.Hub) *Handlers {
	return &Handlers{App: app, Metrics: collector, LogHub: hub}
}

func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/ops/metrics", h.handleMetrics)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/ops/logs", h.handleLogFiles)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/ops/logs/stream", h.handleLogStream)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/ops/logs/download", h.handleLogDownload)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/ops/restart", h.handleRestart)
}

type MetricsResponse struct {
	// 最近一次采样；采集器还没采到第一帧时为 null。
	Current         *metrics.Sample `json:"current"`
	UptimeSeconds   int64           `json:"uptime_seconds"`
	IntervalSeconds int             `json:"interval_seconds"`
	RetentionDays   int             `json:"retention_days"`
	Series          metrics.Series  `json:"series"`
}

func (h *Handlers) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if h.Metrics == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable,
			"运行指标采集未启用")
		return
	}
	raw := r.URL.Query().Get("range")
	if raw == "" {
		raw = string(metrics.Range1h)
	}
	rangeKey, err := metrics.ParseRange(raw)
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	series, err := h.Metrics.Query(r.Context(), rangeKey)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	snap := h.Settings.Snapshot()
	webapp.WriteJSON(w, http.StatusOK, MetricsResponse{
		Current:         h.Metrics.Current(),
		UptimeSeconds:   h.Metrics.UptimeSeconds(),
		IntervalSeconds: snap.Ops.MetricsIntervalSeconds,
		RetentionDays:   snap.Ops.MetricsRetentionDays,
		Series:          series,
	})
}

type LogFilesResponse struct {
	Files []log.LogFile `json:"files"`
	// Enabled 说明文件日志有没有开：关掉时列表为空是正常的，不是故障。
	Enabled bool `json:"enabled"`
}

func (h *Handlers) handleLogFiles(w http.ResponseWriter, r *http.Request) {
	snap := h.Settings.Snapshot()
	if !snap.Logging.File.Enabled || !logOutputWritesFile(snap.Logging.Output) {
		webapp.WriteJSON(w, http.StatusOK, LogFilesResponse{Files: []log.LogFile{}, Enabled: false})
		return
	}
	files, err := log.ListFiles(snap.Logging.File.Dir, snap.Logging.File.Filename)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, LogFilesResponse{Files: files, Enabled: true})
}

func logOutputWritesFile(output string) bool {
	switch strings.ToLower(strings.TrimSpace(output)) {
	case "file", "both":
		return true
	}
	return false
}

func (h *Handlers) handleLogDownload(w http.ResponseWriter, r *http.Request) {
	snap := h.Settings.Snapshot()
	name := r.URL.Query().Get("name")
	path, err := log.ResolveFile(snap.Logging.File.Dir, snap.Logging.File.Filename, name)
	if err != nil {
		// 文件名不在允许的集合里：这是客户端给错了参数，回 400。
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	f, err := os.Open(path)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			h.Logger.Error("关日志文件失败", "path", path, "err", cerr)
		}
	}()
	info, err := f.Stat()
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", webapp.ContentDisposition(name))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, f); err != nil {
		// 响应头已发出改不了状态码，记 error 日志让截断可见。
		h.Logger.Error("写日志文件失败", "path", path, "err", err)
	}
}

// SSE 心跳间隔，空闲时保活避免代理掐断连接；也是断连探测节奏，客户端断开后下一次心跳写失败才回收连接。
const logStreamHeartbeat = 5 * time.Second

// 以 SSE 推送实时日志；cursor 带上已收到的最后序号，新订阅从这里往后接，
// 序号落不进环形缓冲时先发一条 missed 事件。
func (h *Handlers) handleLogStream(w http.ResponseWriter, r *http.Request) {
	if h.LogHub == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable,
			"实时日志不可用")
		return
	}
	cursor, err := parseCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	sub := h.LogHub.Subscribe(cursor)
	defer sub.Close()

	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	// 头必须先推出去：客户端要等响应头才拿得到流。
	h.flushSSE(w, controller)

	if sub.Missed() {
		if !h.writeSSEEvent(w, "missed", map[string]any{"missed": true}) {
			return
		}
		h.flushSSE(w, controller)
	}

	heartbeat := time.NewTicker(logStreamHeartbeat)
	defer heartbeat.Stop()
	// 监听的是去掉请求超时的那层 context：客户端断开立刻结束，
	// 而 server.request_timeout_seconds 到点不会掐断这条长连接。
	clientGone := webapp.ParentContext(r.Context()).Done()
	for {
		select {
		case <-clientGone:
			return
		case <-heartbeat.C:
			// 注释行：SSE 里以 : 开头的行是注释，不会触发客户端事件。
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			h.flushSSE(w, controller)
		case line, ok := <-sub.Lines():
			if !ok {
				return
			}
			if !h.writeSSEEvent(w, "line", line) {
				return
			}
			h.flushSSE(w, controller)
		}
	}
}

// writeSSEEvent 写一条 SSE 事件；写不出去（客户端已断开）返回 false，调用方据此结束连接。
func (h *Handlers) writeSSEEvent(w http.ResponseWriter, event string, data any) bool {
	payload, err := json.Marshal(data)
	if err != nil {
		// 事件数据是本进程生成的日志行与序号，序列化不了说明代码有 bug；
		// 记日志保留可观测性，连接本身保持不变。
		h.Logger.Error("序列化 SSE 事件失败", "event", event, "err", err)
		return true
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		h.Logger.Error("写 SSE 事件失败", "event", event, "err", err)
		return false
	}
	return true
}

// SSE 不推就等于没发。
func (h *Handlers) flushSSE(w http.ResponseWriter, controller *http.ResponseController) {
	if err := controller.Flush(); err != nil {
		h.Logger.Error("推送 SSE 数据失败", "err", err)
	}
}

func parseCursor(raw string) (uint64, error) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("日志游标非法: %q", raw)
	}
	return v, nil
}

// restartDelay 是响应与退出信号之间的间隔：
// 退出信号一发出，在途连接的响应可能还没来得及送给客户端，前端就会把成功的重启看成失败。
const restartDelay = 500 * time.Millisecond

// 让进程退出由容器编排重新拉起；数据库连接、缓存、存储、邮件等启动期依赖只有重启才会重建，
// 没有接线重启能力时不能报成功。
func (h *Handlers) handleRestart(w http.ResponseWriter, r *http.Request) {
	if h.Restart == nil {
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal,
			"服务未接线重启能力，重启请求不会生效")
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"restarting": true})
	// 先把响应推给客户端再发退出信号：反过来的话客户端只会看到连接被断开。
	if err := http.NewResponseController(w).Flush(); err != nil {
		h.Logger.Error("重启响应未能立即写出，实例仍会重启", "err", err)
	}
	h.Logger.Info("收到重启请求，实例将退出并由容器编排重新拉起")
	time.AfterFunc(restartDelay, h.Restart)
}
