package store

import (
	"context"
	"fmt"
)

// 一条运行指标采样。
type MetricSample struct {
	// 采样时刻（unix 秒）。
	SampledAt int64
	// 进程占用的 CPU 百分比，单核为 100。
	CPUPercent float64
	// 进程向操作系统申请的内存总量（字节）。
	MemBytes int64
}

func (d *DB) InsertMetricSample(ctx context.Context, s MetricSample) error {
	now := Now()
	_, err := d.Exec(ctx,
		`INSERT INTO ops_metric_samples (sampled_at, cpu_percent, mem_bytes, created_at) VALUES (?, ?, ?, ?)`,
		s.SampledAt, s.CPUPercent, s.MemBytes, now)
	if err != nil {
		return fmt.Errorf("写运行指标采样: %w", err)
	}
	return nil
}

// 按时间从新到旧列采样；from 起（含），to 为 0 表示不限上界。
func (d *DB) ListMetricSamples(ctx context.Context, from, to int64) ([]MetricSample, error) {
	q := `SELECT sampled_at, cpu_percent, mem_bytes FROM ops_metric_samples WHERE sampled_at >= ?`
	args := []any{from}
	if to > 0 {
		q += ` AND sampled_at <= ?`
		args = append(args, to)
	}
	q += ` ORDER BY sampled_at DESC`

	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("列运行指标采样: %w", err)
	}
	defer rows.Close()

	out := []MetricSample{}
	for rows.Next() {
		var s MetricSample
		if err := rows.Scan(&s.SampledAt, &s.CPUPercent, &s.MemBytes); err != nil {
			return nil, fmt.Errorf("读运行指标采样: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历运行指标采样: %w", err)
	}
	return out, nil
}

func (d *DB) DeleteMetricSamplesBefore(ctx context.Context, cutoff int64) (int64, error) {
	res, err := d.Exec(ctx, `DELETE FROM ops_metric_samples WHERE sampled_at < ?`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("删过期运行指标采样: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("删过期运行指标采样: 取影响行数: %w", err)
	}
	return n, nil
}
