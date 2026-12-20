// Package audit 是操作审计的记录、查询与保留期清理；只记写操作，敏感字段不落盘。

package audit

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

const auditRetentionInterval = 24 * time.Hour

// auditCleanupTimeout 限制单次清理耗时，避免慢查询长期占住后台协程。
const auditCleanupTimeout = time.Minute

const auditSecondsPerDay = 24 * 60 * 60

type AuditService struct {
	db         *store.DB
	logger     *slog.Logger
	retainDays func() int

	startOnce sync.Once
	stopOnce  sync.Once
	started   atomic.Bool
	stop      chan struct{}
	done      chan struct{}
}

type AuditServiceOptions struct {
	DB     *store.DB
	Logger *slog.Logger
	// RetainDays 每次清理时读取当前设置快照，audit.retain_days 热生效。
	RetainDays func() int
}

func NewAuditService(o AuditServiceOptions) (*AuditService, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("审计服务必须有数据库句柄")
	}
	if o.RetainDays == nil {
		return nil, fmt.Errorf("审计服务必须有保留天数读取函数")
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &AuditService{
		db:         o.DB,
		logger:     logger,
		retainDays: o.RetainDays,
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}, nil
}

// Record 写入一条审计事件；失败必须返回调用方。
func (s *AuditService) Record(ctx context.Context, event *domain.OperationAudit, actorID *int64) error {
	return s.db.InsertOperationAudit(ctx, event, actorID)
}

func (s *AuditService) List(ctx context.Context, filter store.AuditFilter) ([]domain.OperationAudit, int, error) {
	return s.db.ListOperationAudits(ctx, filter)
}

func (s *AuditService) CleanupExpired(ctx context.Context) (int64, error) {
	days := s.retainDays()
	if days <= 0 {
		return 0, fmt.Errorf("审计保留天数非法: %d", days)
	}
	cutoff := time.Now().Unix() - int64(days)*auditSecondsPerDay
	return s.db.DeleteOperationAuditsBefore(ctx, cutoff)
}

// StartRetention 启动后台清理：启动时先清一次，之后每 24 小时一次。
func (s *AuditService) StartRetention() {
	s.startOnce.Do(func() {
		s.started.Store(true)
		go s.runRetention()
	})
}

func (s *AuditService) runRetention() {
	defer close(s.done)
	ticker := time.NewTicker(auditRetentionInterval)
	defer ticker.Stop()
	s.cleanupOnce()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.cleanupOnce()
		}
	}
}

// cleanupOnce 无调用方可接收错误，失败记 Error 日志并在下周期重试。
func (s *AuditService) cleanupOnce() {
	ctx, cancel := context.WithTimeout(context.Background(), auditCleanupTimeout)
	defer cancel()
	if _, err := s.CleanupExpired(ctx); err != nil {
		s.logger.Error("清理过期操作审计事件失败，将在下个周期重试", "err", err)
	}
}

func (s *AuditService) Stop() {
	if !s.started.Load() {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stop)
	})
	<-s.done
}
