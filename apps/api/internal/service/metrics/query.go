package metrics

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// Range 是查询时间范围。
type Range string

const (
	Range1h  Range = "1h"
	Range3h  Range = "3h"
	Range6h  Range = "6h"
	Range12h Range = "12h"
	Range1d  Range = "1d"
	Range3d  Range = "3d"
	Range7d  Range = "7d"
)

// bucketSeconds 是各范围的分桶宽度：点数控制在图表能读的量级上。
var bucketSeconds = map[Range]int64{
	Range1h:  30,
	Range3h:  60,
	Range6h:  120,
	Range12h: 300,
	Range1d:  600,
	Range3d:  1800,
	Range7d:  3600,
}

// ParseRange 解析查询范围；非法值返回错误，不静默退回默认范围。
func ParseRange(raw string) (Range, error) {
	switch Range(raw) {
	case Range1h:
		return Range1h, nil
	case Range3h:
		return Range3h, nil
	case Range6h:
		return Range6h, nil
	case Range12h:
		return Range12h, nil
	case Range1d:
		return Range1d, nil
	case Range3d:
		return Range3d, nil
	case Range7d:
		return Range7d, nil
	}
	return "", fmt.Errorf("时间范围非法: %q（支持 1h|3h|6h|12h|1d|3d|7d）", raw)
}

// duration 是该范围覆盖的时间长度。
func (r Range) duration() time.Duration {
	switch r {
	case Range1h:
		return time.Hour
	case Range3h:
		return 3 * time.Hour
	case Range6h:
		return 6 * time.Hour
	case Range12h:
		return 12 * time.Hour
	case Range1d:
		return 24 * time.Hour
	case Range3d:
		return 3 * 24 * time.Hour
	case Range7d:
		return 7 * 24 * time.Hour
	}
	return time.Hour
}

type Point struct {
	// SampledAt 是桶起始时刻（unix 秒）。
	SampledAt int64 `json:"sampled_at"`
	// CPUPercent 是桶内 CPU 占用的平均值（单核为 100）。
	CPUPercent float64 `json:"cpu_percent"`
	// MemBytes 是桶内内存占用的平均值（字节）。
	MemBytes int64 `json:"mem_bytes"`
}

type Series struct {
	Range  Range   `json:"range"`
	Points []Point `json:"points"`
}

// Query 按范围查询分桶后的时间序列。
//
// 分桶在服务端做：7 天 × 30 秒 = 两万多个点，直接吐给前端既慢又没法画。
func (c *Collector) Query(ctx context.Context, r Range) (Series, error) {
	bucket, ok := bucketSeconds[r]
	if !ok {
		return Series{}, fmt.Errorf("时间范围非法: %q", r)
	}
	now := time.Now()
	from := now.Add(-r.duration()).Unix()
	samples, err := c.db.ListMetricSamples(ctx, from, now.Unix())
	if err != nil {
		return Series{}, err
	}
	// 数据库按时间从新到旧返回，画图要从旧到新。
	sort.Slice(samples, func(i, j int) bool {
		return samples[i].SampledAt < samples[j].SampledAt
	})

	type accumulator struct {
		cpuSum float64
		memSum int64
		count  int
	}
	buckets := map[int64]*accumulator{}
	order := []int64{}
	for _, s := range samples {
		key := s.SampledAt / bucket * bucket
		acc, ok := buckets[key]
		if !ok {
			acc = &accumulator{}
			buckets[key] = acc
			order = append(order, key)
		}
		acc.cpuSum += s.CPUPercent
		acc.memSum += s.MemBytes
		acc.count++
	}
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })

	points := make([]Point, 0, len(order))
	for _, key := range order {
		acc := buckets[key]
		points = append(points, Point{
			SampledAt:  key,
			CPUPercent: acc.cpuSum / float64(acc.count),
			MemBytes:   acc.memSum / int64(acc.count),
		})
	}
	return Series{Range: r, Points: points}, nil
}
