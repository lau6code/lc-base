package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

// user_tokens 表读取列，顺序须与 scanUserToken 一致。
var userTokenColumns = "t.id, t.user_id, t.name, t.token_hash, t.token_prefix, t.scope, " +
	"t.created_at, t.expires_at, t.last_used_at, t.updated_at, " + actorColumns("t")
var userTokenFrom = " FROM user_tokens t" + actorFrom("t")

// 建令牌：expires_at 为 nil 存 NULL（永久有效），不能存 0；
// scope 在此校验，因为 mysql 5.7 只解析 CHECK 约束不执行。
func (d *DB) CreateUserToken(ctx context.Context, t *domain.UserToken, actorID *int64) error {
	if err := validTokenScope(t.Scope); err != nil {
		return err
	}
	now := Now()
	id, err := d.insertAndGetID(ctx, `INSERT INTO user_tokens
		(user_id, name, token_hash, token_prefix, scope, created_at, expires_at, last_used_at, updated_at, created_by, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.UserID, t.Name, t.TokenHash, t.TokenPrefix, t.Scope, now, nullInt64(t.ExpiresAt),
		nullInt64(t.LastUsedAt), now, nullInt64(actorID), nullInt64(actorID))
	if err != nil {
		return fmt.Errorf("创建用户 %d 的令牌 %q: %w", t.UserID, t.Name, err)
	}
	t.ID = id
	t.CreatedAt = now
	t.UpdatedAt = now
	return nil
}

func validTokenScope(scope string) error {
	switch scope {
	case domain.TokenScopeReadOnly, domain.TokenScopeReadWrite:
		return nil
	}
	return fmt.Errorf("%w: 令牌权限范围只能是 readonly 或 readwrite，收到 %q", ErrInvalidValue, scope)
}

func (d *DB) UserTokenByHash(ctx context.Context, hash string) (*domain.UserToken, error) {
	row := d.QueryRow(ctx, `SELECT `+userTokenColumns+userTokenFrom+` WHERE t.token_hash = ?`, hash)
	t, err := scanUserToken(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按散列查令牌: %w", err)
	}
	return t, nil
}

func (d *DB) ListUserTokens(ctx context.Context, userID int64) ([]domain.UserToken, error) {
	rows, err := d.Query(ctx, `SELECT `+userTokenColumns+userTokenFrom+` WHERE t.user_id = ? ORDER BY t.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("列用户 %d 的令牌: %w", userID, err)
	}
	defer rows.Close()

	out := []domain.UserToken{}
	for rows.Next() {
		t, err := scanUserToken(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("读用户 %d 的令牌: %w", userID, err)
		}
		out = append(out, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 %d 的令牌: %w", userID, err)
	}
	return out, nil
}

// 改失效时间（限本人）；expiresAt 为 nil 表示永久有效。
func (d *DB) SetUserTokenExpiry(ctx context.Context, id, userID int64, expiresAt *int64, actorID *int64) error {
	res, err := d.Exec(ctx,
		`UPDATE user_tokens SET expires_at = ?, updated_at = ?, updated_by = ? WHERE id = ? AND user_id = ?`,
		nullInt64(expiresAt), Now(), nullInt64(actorID), id, userID)
	if err != nil {
		return fmt.Errorf("改令牌 %d 的失效时间: %w", id, err)
	}
	return checkTokenUpdated(ctx, d, res, id, userID)
}

func (d *DB) TouchUserToken(ctx context.Context, id int64, at int64, actorID *int64) error {
	res, err := d.Exec(ctx, `UPDATE user_tokens SET last_used_at = ?, updated_at = ?, updated_by = ? WHERE id = ?`,
		at, Now(), nullInt64(actorID), id)
	if err != nil {
		return fmt.Errorf("更新令牌 %d 的最近使用时间: %w", id, err)
	}
	return checkUpdated(ctx, d, res, "user_tokens", id)
}

func (d *DB) DeleteUserToken(ctx context.Context, id, userID int64) error {
	res, err := d.Exec(ctx, `DELETE FROM user_tokens WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("删除令牌 %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删除令牌 %d: 取影响行数: %w", id, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteUserTokensOfUser(ctx context.Context, userID int64) (int64, error) {
	tx, err := d.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("开启事务: %w", err)
	}
	n, err := d.DeleteUserTokensOfUserTx(ctx, tx, userID)
	if err != nil {
		return 0, rollbackTx(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交事务: %w", err)
	}
	return n, nil
}

// 在事务里删某人的全部令牌。
func (d *DB) DeleteUserTokensOfUserTx(ctx context.Context, tx *Tx, userID int64) (int64, error) {
	res, err := tx.Exec(ctx, `DELETE FROM user_tokens WHERE user_id = ?`, userID)
	if err != nil {
		return 0, fmt.Errorf("删除用户 %d 的全部令牌: %w", userID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("删除用户 %d 的全部令牌: 取影响行数: %w", userID, err)
	}
	return n, nil
}

// 判断「限本人」的 UPDATE 是否命中，未命中报 ErrNotFound；mysql 的 RowsAffected
// 是实际改变行数（值没变时为 0），所以 0 时要再查一次确认存在。
func checkTokenUpdated(ctx context.Context, d *DB, res sql.Result, id, userID int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("取影响行数: %w", err)
	}
	if n > 0 {
		return nil
	}
	var exists int
	if err := d.QueryRow(ctx,
		`SELECT COUNT(*) FROM user_tokens WHERE id = ? AND user_id = ?`, id, userID).Scan(&exists); err != nil {
		return fmt.Errorf("确认令牌 %d 是否属于用户 %d: %w", id, userID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}

// 扫描 user_tokens 行；NULL 与 0 语义不同，可空时间列须用 NullInt64。
func scanUserToken(scan func(dest ...any) error) (*domain.UserToken, error) {
	var t domain.UserToken
	var expires, lastUsed sql.NullInt64
	var actors actorScan
	if err := scan(append([]any{&t.ID, &t.UserID, &t.Name, &t.TokenHash, &t.TokenPrefix, &t.Scope,
		&t.CreatedAt, &expires, &lastUsed, &t.UpdatedAt}, actors.dest()...)...); err != nil {
		return nil, err
	}
	if expires.Valid {
		v := expires.Int64
		t.ExpiresAt = &v
	}
	if lastUsed.Valid {
		v := lastUsed.Int64
		t.LastUsedAt = &v
	}
	actors.apply(&t.CreatedBy, &t.CreatedByName, &t.UpdatedBy, &t.UpdatedByName)
	return &t, nil
}
