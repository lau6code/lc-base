package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

// 操作审计列表筛选条件；From/To 是 unix 秒闭区间，nil 表示不限。
type AuditFilter struct {
	Username    string
	DisplayName string
	Path        string
	From        *int64
	To          *int64
	Page        int
	PageSize    int
}

// 追加审计事件；CreatedAt 为 0 时取当前时间（测试可显式给值造历史记录）。
func (d *DB) InsertOperationAudit(ctx context.Context, e *domain.OperationAudit, actorID *int64) error {
	now := e.CreatedAt
	if now == 0 {
		now = Now()
	}
	id, err := d.insertAndGetID(ctx, `INSERT INTO operation_audits
		(actor_username, actor_display_name, method, path, status_code, client_ip, request_id, created_at, updated_at, created_by, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ActorUsername, e.ActorDisplayName, e.Method, e.Path, e.StatusCode, e.ClientIP, e.RequestID,
		now, now, nullInt64(actorID), nullInt64(actorID))
	if err != nil {
		return fmt.Errorf("写操作审计事件 %s %s: %w", e.Method, e.Path, err)
	}
	e.ID = id
	e.CreatedAt = now
	e.CreatedBy = actorID
	return nil
}

func (d *DB) ListOperationAudits(ctx context.Context, f AuditFilter) ([]domain.OperationAudit, int, error) {
	if err := checkPagination(f.Page, f.PageSize); err != nil {
		return nil, 0, err
	}
	where, args := auditFilterSQL(f)

	var total int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM operation_audits`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("统计操作审计事件: %w", err)
	}

	q := `SELECT id, actor_username, actor_display_name, method, path, status_code, client_ip, request_id, created_at, created_by
		FROM operation_audits` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("列操作审计事件: %w", err)
	}
	defer rows.Close()

	out := []domain.OperationAudit{}
	for rows.Next() {
		var e domain.OperationAudit
		var createdBy sql.NullInt64
		if err := rows.Scan(&e.ID, &e.ActorUsername, &e.ActorDisplayName, &e.Method, &e.Path, &e.StatusCode,
			&e.ClientIP, &e.RequestID, &e.CreatedAt, &createdBy); err != nil {
			return nil, 0, fmt.Errorf("读操作审计事件: %w", err)
		}
		if createdBy.Valid {
			v := createdBy.Int64
			e.CreatedBy = &v
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("遍历操作审计事件: %w", err)
	}
	return out, total, nil
}

func auditFilterSQL(f AuditFilter) (string, []any) {
	conds := []string{}
	args := []any{}
	if name := strings.TrimSpace(f.Username); name != "" {
		conds = append(conds, `LOWER(actor_username) LIKE ? ESCAPE '!'`)
		args = append(args, "%"+escapeLike(strings.ToLower(name))+"%")
	}
	if displayName := strings.TrimSpace(f.DisplayName); displayName != "" {
		conds = append(conds, `LOWER(actor_display_name) LIKE ? ESCAPE '!'`)
		args = append(args, "%"+escapeLike(strings.ToLower(displayName))+"%")
	}
	if path := strings.TrimSpace(f.Path); path != "" {
		conds = append(conds, `LOWER(path) LIKE ? ESCAPE '!'`)
		args = append(args, "%"+escapeLike(strings.ToLower(path))+"%")
	}
	if f.From != nil {
		conds = append(conds, `created_at >= ?`)
		args = append(args, *f.From)
	}
	if f.To != nil {
		conds = append(conds, `created_at <= ?`)
		args = append(args, *f.To)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (d *DB) DeleteOperationAuditsBefore(ctx context.Context, cutoff int64) (int64, error) {
	res, err := d.Exec(ctx, `DELETE FROM operation_audits WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("清理操作审计事件: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("取操作审计清理条数: %w", err)
	}
	return n, nil
}
