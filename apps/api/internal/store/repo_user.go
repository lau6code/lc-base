package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

// 用户部分更新；指针区分「没传」与「传了零值」，email 传空串 = 清空，不传 = 不动。
type UserPatch struct {
	DisplayName *string
	Email       *string
	Disabled    *bool
	TwoFAPolicy *string
}

// users 表读取列，顺序须与 scanUser 一致。
var userColumns = "u.id, u.username, u.display_name, u.email, u.password_hash, u.source, " +
	"u.disabled, u.created_at, u.updated_at, u.avatar_file_id, " +
	"u.mfa_secret, u.mfa_bound_at, u.twofa_policy, " + actorColumns("u")

var userFrom = " FROM users u" + actorFrom("u")

// 建本地用户。email 为空串时存 NULL；source 只能是 local 或 ldap，
// mysql 5.7 只解析 CHECK 不执行，须在这里校验。
func (d *DB) CreateUser(ctx context.Context, username, passwordHash, source, displayName, email string, actorID *int64) (*domain.User, error) {
	if source != "local" && source != "ldap" {
		return nil, fmt.Errorf("%w: 用户来源只能是 local 或 ldap，收到 %q", ErrInvalidValue, source)
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("开启事务: %w", err)
	}
	id, err := d.CreateUserTx(ctx, tx, username, passwordHash, source, displayName, email, actorID)
	if err != nil {
		return nil, rollbackTx(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交事务: %w", err)
	}
	// 读回来而不是自己拼，时间戳要取库里的那一版。
	u, err := d.UserByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("读回新建的用户 %d: %w", id, err)
	}
	return u, nil
}

// 在事务里建用户并返回新行 id，是建用户的唯一 SQL 实现。
func (d *DB) CreateUserTx(ctx context.Context, tx *Tx, username, passwordHash, source, displayName, email string, actorID *int64) (int64, error) {
	if source != "local" && source != "ldap" {
		return 0, fmt.Errorf("%w: 用户来源只能是 local 或 ldap，收到 %q", ErrInvalidValue, source)
	}
	now := Now()
	id, err := insertAndGetIDTx(ctx, tx, `INSERT INTO users
		(username, password_hash, source, display_name, email, disabled, created_at, updated_at, created_by, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		username, passwordHash, source, displayName, nullString(email), false, now, now,
		nullInt64(actorID), nullInt64(actorID))
	if err != nil {
		return 0, fmt.Errorf("创建用户 %q: %w", username, err)
	}
	return id, nil
}

// 按角色键 + 来源列用户 id；必须在事务里查，否则事务外查、事务内删时中间插入的账号会漏删。
func (d *DB) UserIDsByRoleAndSourceTx(ctx context.Context, tx *Tx, roleKey, source string) ([]int64, error) {
	q := `SELECT u.id FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id
		WHERE r.` + tx.Dialect.QuoteIdent("key") + ` = ? AND u.source = ?`
	rows, err := tx.QueryRows(ctx, q, roleKey, source)
	if err != nil {
		return nil, fmt.Errorf("按角色 %q 与来源 %q 列用户: %w", roleKey, source, err)
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("读用户 id: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户 id: %w", err)
	}
	return out, nil
}

func (d *DB) UserByUsername(ctx context.Context, username string) (*domain.User, error) {
	row := d.QueryRow(ctx, `SELECT `+userColumns+userFrom+` WHERE u.username = ?`, username)
	u, err := scanUser(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按用户名查用户 %q: %w", username, err)
	}
	return u, nil
}

func (d *DB) UserByID(ctx context.Context, id int64) (*domain.User, error) {
	row := d.QueryRow(ctx, `SELECT `+userColumns+userFrom+` WHERE u.id = ?`, id)
	u, err := scanUser(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按 id 查用户 %d: %w", id, err)
	}
	return u, nil
}

// 在事务里按 id 查用户，用于「判定 + 变更」须同源的场景。
func (d *DB) UserByIDTx(ctx context.Context, tx *Tx, id int64) (*domain.User, error) {
	row := tx.QueryRow(ctx, `SELECT `+userColumns+userFrom+` WHERE u.id = ?`, id)
	u, err := scanUser(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按 id 查用户 %d: %w", id, err)
	}
	return u, nil
}

// 分页列用户；keyword 对用户名/显示名/邮箱做大小写不敏感子串匹配。
func (d *DB) ListUsers(ctx context.Context, page, pageSize int, keyword string) ([]domain.User, int, error) {
	if err := checkPagination(page, pageSize); err != nil {
		return nil, 0, err
	}
	where, args := userKeywordFilter(keyword)

	var total int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM users u`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("统计用户数: %w", err)
	}

	q := `SELECT ` + userColumns + userFrom + where + ` ORDER BY u.id LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("列用户: %w", err)
	}
	defer rows.Close()

	out := []domain.User{}
	for rows.Next() {
		u, err := scanUser(rows.Scan)
		if err != nil {
			return nil, 0, fmt.Errorf("读用户: %w", err)
		}
		out = append(out, *u)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("遍历用户: %w", err)
	}
	return out, total, nil
}

func (d *DB) UpdateUser(ctx context.Context, id int64, p UserPatch, actorID *int64) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	if err := d.UpdateUserTx(ctx, tx, id, p, actorID); err != nil {
		return rollbackTx(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

func (d *DB) UpdateUserTx(ctx context.Context, tx *Tx, id int64, p UserPatch, actorID *int64) error {
	sets := []string{}
	args := []any{}
	if p.DisplayName != nil {
		sets = append(sets, "display_name = ?")
		args = append(args, *p.DisplayName)
	}
	if p.Email != nil {
		sets = append(sets, "email = ?")
		args = append(args, nullString(*p.Email))
	}
	if p.Disabled != nil {
		sets = append(sets, "disabled = ?")
		args = append(args, *p.Disabled)
	}
	if p.TwoFAPolicy != nil {
		sets = append(sets, "twofa_policy = ?")
		args = append(args, *p.TwoFAPolicy)
	}
	if len(sets) == 0 {
		return fmt.Errorf("%w: 用户 %d 的更新补丁里没有任何字段", ErrInvalidValue, id)
	}
	sets = append(sets, "updated_at = ?", "updated_by = ?")
	args = append(args, Now(), nullInt64(actorID), id)

	res, err := tx.Exec(ctx, `UPDATE users SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return fmt.Errorf("更新用户 %d: %w", id, err)
	}
	return checkUpdated(ctx, tx, res, "users", id)
}

// 设置或清空头像文件引用；调用方须保证 fileID 存在（sqlite/postgres 外键会拒，mysql 没有外键）。
func (d *DB) UpdateUserAvatar(ctx context.Context, id int64, fileID *int64, actorID *int64) error {
	res, err := d.Exec(ctx, `UPDATE users SET avatar_file_id = ?, updated_at = ?, updated_by = ? WHERE id = ?`,
		nullInt64(fileID), Now(), nullInt64(actorID), id)
	if err != nil {
		return fmt.Errorf("更新用户 %d 的头像: %w", id, err)
	}
	return checkUpdated(ctx, d, res, "users", id)
}

// 统计没有邮箱的用户；邮件二次认证的验证码要发到 email。
func (d *DB) CountUsersWithoutEmail(ctx context.Context) (int, error) {
	var n int
	err := d.QueryRow(ctx,
		`SELECT COUNT(*) FROM users WHERE email IS NULL OR email = ''`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("统计没有邮箱的用户: %w", err)
	}
	return n, nil
}

// 写入 TOTP 密钥（密文）与绑定时间；secret 为空串表示解绑。
func (d *DB) SetUserMFASecret(ctx context.Context, id int64, secret string, actorID *int64) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	if err := d.SetUserMFASecretTx(ctx, tx, id, secret, actorID); err != nil {
		return rollbackTx(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

// 在事务里写入或清空认证器密钥；管理员重置 MFA 须把「判定是否绑定」与「清绑定」放同一事务。
func (d *DB) SetUserMFASecretTx(ctx context.Context, tx *Tx, id int64, secret string, actorID *int64) error {
	if secret == "" {
		res, err := tx.Exec(ctx,
			`UPDATE users SET mfa_secret = NULL, mfa_bound_at = NULL, updated_at = ?, updated_by = ? WHERE id = ?`,
			Now(), nullInt64(actorID), id)
		if err != nil {
			return fmt.Errorf("解绑用户 %d 的认证器: %w", id, err)
		}
		return checkUpdated(ctx, tx, res, "users", id)
	}
	res, err := tx.Exec(ctx,
		`UPDATE users SET mfa_secret = ?, mfa_bound_at = ?, updated_at = ?, updated_by = ? WHERE id = ?`,
		secret, Now(), Now(), nullInt64(actorID), id)
	if err != nil {
		return fmt.Errorf("写入用户 %d 的认证器密钥: %w", id, err)
	}
	return checkUpdated(ctx, tx, res, "users", id)
}

func (d *DB) UpdatePassword(ctx context.Context, id int64, hash string, actorID *int64) error {
	res, err := d.Exec(ctx, `UPDATE users SET password_hash = ?, updated_at = ?, updated_by = ? WHERE id = ?`,
		hash, Now(), nullInt64(actorID), id)
	if err != nil {
		return fmt.Errorf("更新用户 %d 的口令: %w", id, err)
	}
	return checkUpdated(ctx, d, res, "users", id)
}

// 删用户并清理角色关联与令牌。子表在事务里显式清理，不依赖外键配置（如 sqlite 未开外键），
// 并让三方言行为一致；清单须覆盖所有引用 users(id) 的表，DB 的 ON DELETE CASCADE 仍是权威。
func (d *DB) DeleteUser(ctx context.Context, id int64) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	if err := d.DeleteUserTx(ctx, tx, id); err != nil {
		return rollbackTx(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

// 在事务里删用户并清理关联数据。
func (d *DB) DeleteUserTx(ctx context.Context, tx *Tx, id int64) error {
	cleanups := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM user_roles WHERE user_id = ?`, []any{id}},
		{`DELETE FROM user_tokens WHERE user_id = ?`, []any{id}},
		{`UPDATE users SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE users SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE roles SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE roles SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE user_roles SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE user_roles SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE user_tokens SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE user_tokens SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE system_settings SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE system_settings SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE files SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE files SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE file_contents SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE file_contents SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE storage_migration_runs SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE storage_migration_runs SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE file_migration_staging SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE file_migration_staging SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE site_icon SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE site_icon SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
		{`UPDATE operation_audits SET created_by = NULL WHERE created_by = ?`, []any{id}},
		{`UPDATE operation_audits SET updated_by = NULL WHERE updated_by = ?`, []any{id}},
	}
	for _, c := range cleanups {
		if _, err := tx.Exec(ctx, c.sql, c.args...); err != nil {
			return fmt.Errorf("清理用户 %d 的关联数据: %w", id, err)
		}
	}
	res, err := tx.Exec(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("删除用户 %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删除用户 %d: 取影响行数: %w", id, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) CountEnabledAdmins(ctx context.Context) (int, error) {
	tx, err := d.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("开启事务: %w", err)
	}
	n, err := d.CountEnabledAdminsTx(ctx, tx)
	if err != nil {
		return 0, rollbackTx(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交事务: %w", err)
	}
	return n, nil
}

// 在事务里数启用中的系统管理员。
func (d *DB) CountEnabledAdminsTx(ctx context.Context, tx *Tx) (int, error) {
	q := `SELECT COUNT(*) FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id
		WHERE r.` + tx.Dialect.QuoteIdent("key") + ` = ? AND u.disabled = ?`
	var n int
	if err := tx.QueryRow(ctx, q, "admin", false).Scan(&n); err != nil {
		return 0, fmt.Errorf("统计启用中的管理员: %w", err)
	}
	return n, nil
}

// 事务内判断用户是否为启用中的系统管理员，保证判定与变更同源。
func (d *DB) IsEnabledAdminTx(ctx context.Context, tx *Tx, id int64) (bool, error) {
	q := `SELECT COUNT(*) FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id
		WHERE r.` + tx.Dialect.QuoteIdent("key") + ` = ? AND u.id = ? AND u.disabled = ?`
	var n int
	if err := tx.QueryRow(ctx, q, "admin", id, false).Scan(&n); err != nil {
		return false, fmt.Errorf("判断用户 %d 是不是启用中的管理员: %w", id, err)
	}
	return n > 0, nil
}

// 事务内判断用户行是否存在。
func (d *DB) UserExistsTx(ctx context.Context, tx *Tx, id int64) (bool, error) {
	var n int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE id = ?`, id).Scan(&n); err != nil {
		return false, fmt.Errorf("确认用户 %d 是否存在: %w", id, err)
	}
	return n > 0, nil
}

// 在事务里覆盖式设置用户角色；先删后插须同事务，中途失败（如角色 id 不存在触发外键）会掉一半角色。
func (d *DB) SetUserRolesTx(ctx context.Context, tx *Tx, userID int64, roleIDs []int64, actorID *int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("清空用户 %d 的角色: %w", userID, err)
	}
	now := Now()
	seen := map[int64]bool{}
	for _, roleID := range roleIDs {
		// 重复的角色 id 会撞主键 (user_id, role_id)。
		if seen[roleID] {
			continue
		}
		seen[roleID] = true
		if _, err := tx.Exec(ctx,
			`INSERT INTO user_roles (user_id, role_id, created_at, updated_at, created_by, updated_by)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			userID, roleID, now, now, nullInt64(actorID), nullInt64(actorID)); err != nil {
			return fmt.Errorf("给用户 %d 赋角色 %d: %w", userID, roleID, err)
		}
	}
	return nil
}

// 拼 keyword 过滤条件：LOWER 统一三种方言的大小写行为；
// 通配符用 `!` 转义（ESCAPE '!'），因为反斜杠会被 mysql 的字面量规则吃掉。
func userKeywordFilter(keyword string) (string, []any) {
	if keyword == "" {
		return "", nil
	}
	like := "%" + escapeLike(strings.ToLower(keyword)) + "%"
	where := ` WHERE LOWER(u.username) LIKE ? ESCAPE '!'
		OR LOWER(u.display_name) LIKE ? ESCAPE '!'
		OR LOWER(u.email) LIKE ? ESCAPE '!'`
	return where, []any{like, like, like}
}

func escapeLike(s string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return r.Replace(s)
}

// 能查一行的句柄，*DB 与 *Tx 共用同一份判定逻辑。
type rowQuerier interface {
	QueryRow(ctx context.Context, q string, args ...any) *Row
}

// 判断 UPDATE 是否命中目标行，没有就报 ErrNotFound；mysql 的 RowsAffected 是实际改变行数
// （值没变也是 0），须再查一次确认存在。table 是代码内常量表名，不是外部输入。
func checkUpdated(ctx context.Context, h rowQuerier, res sql.Result, table string, id any) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("取影响行数: %w", err)
	}
	if n > 0 {
		return nil
	}
	var exists int
	if err := h.QueryRow(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id = ?`, id).Scan(&exists); err != nil {
		return fmt.Errorf("确认 %s %v 是否存在: %w", table, id, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}

// 扫描一行 users；布尔列方言类型不同（postgres bool、sqlite/mysql 整数），
// email 等可空列不能直接扫进 string/bool。
func scanUser(scan func(dest ...any) error) (*domain.User, error) {
	var u domain.User
	var email sql.NullString
	var avatar sql.NullInt64
	var disabled any
	var mfaSecret sql.NullString
	var mfaBoundAt sql.NullInt64
	var actors actorScan
	if err := scan(append([]any{&u.ID, &u.Username, &u.DisplayName, &email, &u.PasswordHash, &u.Source,
		&disabled, &u.CreatedAt, &u.UpdatedAt, &avatar,
		&mfaSecret, &mfaBoundAt, &u.TwoFAPolicy}, actors.dest()...)...); err != nil {
		return nil, err
	}
	b, err := toBool(disabled)
	if err != nil {
		return nil, err
	}
	u.Email = email.String
	u.Disabled = b
	if avatar.Valid {
		v := avatar.Int64
		u.AvatarFileID = &v
	}
	u.MFASecret = mfaSecret.String
	if mfaBoundAt.Valid {
		v := mfaBoundAt.Int64
		u.MFABoundAt = &v
	}
	actors.apply(&u.CreatedBy, &u.CreatedByName, &u.UpdatedBy, &u.UpdatedByName)
	return &u, nil
}

func toBool(v any) (bool, error) {
	switch t := v.(type) {
	case bool:
		return t, nil
	case int64:
		return t != 0, nil
	case float64:
		return t != 0, nil
	case []byte:
		return parseBoolText(string(t))
	case string:
		return parseBoolText(t)
	case nil:
		return false, nil
	}
	return false, fmt.Errorf("无法把 %T 当作布尔值", v)
}

func parseBoolText(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "t", "true", "yes":
		return true, nil
	case "0", "f", "false", "no", "":
		return false, nil
	}
	return false, fmt.Errorf("无法把 %q 当作布尔值", s)
}

// 把空串变成 SQL 的 NULL：可空列用空串占位会与「没有值」混为一谈。
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// 回滚事务并把回滚错误并进主错误：回滚失败说明连接状态异常，必须让调用方知道。
func rollbackTx(tx *Tx, cause error) error {
	if rbErr := tx.Rollback(); rbErr != nil {
		return errors.Join(cause, fmt.Errorf("回滚事务: %w", rbErr))
	}
	return cause
}
