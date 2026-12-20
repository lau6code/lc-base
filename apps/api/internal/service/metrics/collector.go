// Package metrics 采集并查询本进程的 CPU 与内存占用：只读 Go 运行时数据，采样写进数据库并按保留期清理。
package metrics

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

const cleanupInterval = 6 * time.Hour

// cleanupTimeout 限制单次清理耗时，避免慢查询长期占住后台协程。
const cleanupTimeout = time.Minute

const secondsPerDay = 24 * 60 * 60

type Collector struct {
	db     *store.DB
	logger *slog.Logger
	// snapshot 每次采样前读取当前设置，采集间隔与保留期因此是热生效的。
	snapshot func() *config.Config
	// startedAt 是采集器建立时刻，用于算运行时长。
	startedAt time.Time

	mu sync.Mutex
	// current 是最近一次采样；采到第一帧之前是 nil。
	current *Sample

	startOnce sync.Once
	stopOnce  sync.Once
	stop      chan struct{}
	done      chan struct{}
}

type Options struct {
	DB     *store.DB
	Logger *slog.Logger
	// Snapshot 返回当前生效的配置快照，不可为 nil。
	Snapshot func() *config.Config
}

// Sample 是一份进程资源占用。
type Sample struct {
	// CPUPercent 是进程占用的 CPU 百分比，单核为 100。
	// 第一次采样没有前值可比，此时为 nil——不用 0 冒充"没占 CPU"。
	CPUPercent *float64 `json:"cpu_percent"`
	// MemBytes 是进程向操作系统申请的内存总量（字节）。
	MemBytes int64 `json:"mem_bytes"`
	// SampledAt 是采样时刻（unix 秒）。
	SampledAt int64 `json:"sampled_at"`
}

func NewCollector(o Options) (*Collector, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("指标采集器必须有数据库句柄")
	}
	if o.Snapshot == nil {
		return nil, fmt.Errorf("指标采集器必须有配置快照读取函数")
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Collector{
		db:        o.DB,
		logger:    logger,
		snapshot:  o.Snapshot,
		startedAt: time.Now(),
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
	}, nil
}

func (c *Collector) Start() {
	c.startOnce.Do(func() {
		go c.run()
	})
}

func (c *Collector) Stop() {
	c.stopOnce.Do(func() {
		close(c.stop)
	})
	<-c.done
}

// run 是采集循环：每轮重新读设置，改了间隔下一轮就生效。
func (c *Collector) run() {
	defer close(c.done)

	c.cleanupOnce()
	cleanupTicker := time.NewTicker(cleanupInterval)
	defer cleanupTicker.Stop()

	var prev *cpuCounter
	for {
		// 先采一次再等间隔：刚启动时界面就有当前值，
		// 不必等满一个周期才看到内存占用。
		sample, counter, err := c.sample(prev)
		if err != nil {
			// 采样失败没有调用方能接收错误：记 Error 级别保留可观测性，下轮重试。
			c.logger.Error("采集进程运行指标失败，下个周期重试", "err", err)
		} else if prev == nil {
			// 第一次采样没有前值，算不出 CPU 占用：它只作基准，
			// 内存照常显示（那一帧的 CPU 是 nil，不是 0）。
			prev = counter
			c.setCurrent(sample)
		} else {
			prev = counter
			c.setCurrent(sample)
			if err := c.db.InsertMetricSample(context.Background(), store.MetricSample{
				SampledAt:  sample.SampledAt,
				CPUPercent: *sample.CPUPercent,
				MemBytes:   sample.MemBytes,
			}); err != nil {
				c.logger.Error("写运行指标采样失败，下个周期重试", "err", err)
			}
		}

		select {
		case <-c.stop:
			return
		case <-cleanupTicker.C:
			c.cleanupOnce()
		case <-time.After(c.interval()):
		}
	}
}

// interval 是当前配置的采样间隔；非法值退回范围下限（配置层已挡住非法值）。
func (c *Collector) interval() time.Duration {
	seconds := c.snapshot().Ops.MetricsIntervalSeconds
	if seconds < config.MinMetricsIntervalSeconds {
		seconds = config.MinMetricsIntervalSeconds
	}
	return time.Duration(seconds) * time.Second
}

func (c *Collector) Current() *Sample {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current == nil {
		return nil
	}
	sample := *c.current
	return &sample
}

func (c *Collector) setCurrent(s Sample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = &s
}

// UptimeSeconds 是服务已运行的秒数（向上取整，刚起来时至少 1 秒）。
func (c *Collector) UptimeSeconds() int64 {
	return int64(math.Ceil(time.Since(c.startedAt).Seconds()))
}

// cleanupOnce 删除超过保留期的采样。
func (c *Collector) cleanupOnce() {
	days := c.snapshot().Ops.MetricsRetentionDays
	if days < config.MinMetricsRetentionDays {
		days = config.MinMetricsRetentionDays
	}
	cutoff := time.Now().Unix() - int64(days)*secondsPerDay
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if _, err := c.db.DeleteMetricSamplesBefore(ctx, cutoff); err != nil {
		c.logger.Error("清理过期运行指标失败，将在下个周期重试", "err", err)
	}
}

type cpuCounter struct {
	seconds float64
	at      time.Time
}

// sample 采一份进程指标。prev 是上一次的 CPU 累计值：第一次采样没有前值，
// 那一次的 CPU 占用无从计算，只作为基准（返回 0）。
func (c *Collector) sample(prev *cpuCounter) (Sample, *cpuCounter, error) {
	now := time.Now()
	cpuSeconds, err := readProcessCPUSeconds()
	if err != nil {
		return Sample{}, nil, err
	}
	memBytes, err := readMemBytes()
	if err != nil {
		return Sample{}, nil, err
	}
	counter := &cpuCounter{seconds: cpuSeconds, at: now}
	sample := Sample{
		MemBytes:  memBytes,
		SampledAt: now.Unix(),
	}
	if prev != nil {
		percent := cpuPercentBetween(prev, counter)
		sample.CPUPercent = &percent
	}
	return sample, counter, nil
}

func cpuPercentBetween(prev, cur *cpuCounter) float64 {
	if prev == nil || cur == nil {
		return 0
	}
	wall := cur.at.Sub(prev.at).Seconds()
	if wall <= 0 {
		return 0
	}
	return (cur.seconds - prev.seconds) / wall * 100
}

func readMemBytes() (int64, error) {
	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}}
	metrics.Read(samples)
	if samples[0].Value.Kind() != metrics.KindUint64 {
		return 0, fmt.Errorf("指标 /memory/classes/total:bytes 的类型不是 uint64")
	}
	return int64(samples[0].Value.Uint64()), nil
}
