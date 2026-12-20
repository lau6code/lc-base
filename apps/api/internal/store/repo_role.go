package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

// roles 表读取列；`key` 在 mysql 是保留字，必须经 QuoteIdent 加引号。
func roleSelectColumns(d Dialect) string {
	return "r.id, r." + d.QuoteIdent("key") + ", r.name, r.description, r.builtin, r.created_at, r.updated_at, " +
		actorColumns("r")
}

func (d *DB) ListRoles(ctx context.Context) ([]domain.Role, error) {
	q := `SELECT ` + roleSelectColumns(d.Dialect()) + `,
		(SELECT COUNT(*) FROM user_roles ur WHERE ur.role_id = r.id)
		FROM roles r` + actorFrom("r") + ` ORDER BY r.` + d.Dialect().QuoteIdent("key")
	rows, err := d.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("列角色: %w", err)
	}
	defer rows.Close()

	out := []domain.Role{}
	for rows.Next() {
		r, err := scanRole(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("读角色: %w", err)
		}
		out = append(out, *r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历角色: %w", err)
	}
	return out, nil
}

func (d *DB) RoleByKey(ctx context.Context, key string) (*domain.Role, error) {
	q := `SELECT ` + roleSelectColumns(d.Dialect()) + `,
		(SELECT COUNT(*) FROM user_roles ur WHERE ur.role_id = r.id)
		FROM roles r` + actorFrom("r") + ` WHERE r.` + d.Dialect().QuoteIdent("key") + ` = ?`
	row := d.QueryRow(ctx, q, key)
	r, err := scanRole(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按 key 查角色 %q: %w", key, err)
	}
	return r, nil
}

func (d *DB) UserRoleKeys(ctx context.Context, userID int64) ([]string, error) {
	q := `SELECT r.` + d.Dialect().QuoteIdent("key") + `
		FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = ? ORDER BY r.` + d.Dialect().QuoteIdent("key")
	rows, err := d.Query(ctx, q, userID)
	if err != nil {
		return nil, fmt.Errorf("列用户 %d 的角色: %w", userID, err)
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("读用户 %d 的角色: %w", userID, err)
		}
		out = append(out, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 %d 的角色: %w", userID, err)
	}
	return out, nil
}

// 一次查出多个用户的角色键（避免 N+1）；无角色的用户不出现在结果里。
func (d *DB) RoleKeysForUsers(ctx context.Context, userIDs []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(userIDs) == 0 {
		return out, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(userIDs)), ",")
	args := make([]any, 0, len(userIDs))
	for _, id := range userIDs {
		args = append(args, id)
	}

	q := `SELECT ur.user_id, r.` + d.Dialect().QuoteIdent("key") + `
		FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id IN (` + placeholders + `)
		ORDER BY ur.user_id, r.` + d.Dialect().QuoteIdent("key")
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("批量列用户角色: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var userID int64
		var key string
		if err := rows.Scan(&userID, &key); err != nil {
			return nil, fmt.Errorf("读用户角色: %w", err)
		}
		out[userID] = append(out[userID], key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户角色: %w", err)
	}
	return out, nil
}

// 覆盖式设置用户角色；先删后插须同事务，中途失败会只掉一半角色。
func (d *DB) SetUserRoles(ctx context.Context, userID int64, roleIDs []int64, actorID *int64) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	if err := d.SetUserRolesTx(ctx, tx, userID, roleIDs, actorID); err != nil {
		return rollbackTx(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

// 扫描 roles 行；builtin 在各方言存法不同（BOOLEAN 或 0/1），按 any 收再转。
func scanRole(scan func(dest ...any) error) (*domain.Role, error) {
	var r domain.Role
	var builtin any
	var actors actorScan
	if err := scan(append([]any{&r.ID, &r.Key, &r.Name, &r.Description, &builtin,
		&r.CreatedAt, &r.UpdatedAt}, append(actors.dest(), &r.UserCount)...)...); err != nil {
		return nil, err
	}
	b, err := toBool(builtin)
	if err != nil {
		return nil, err
	}
	r.Builtin = b
	actors.apply(&r.CreatedBy, &r.CreatedByName, &r.UpdatedBy, &r.UpdatedByName)
	return &r, nil
}
