package datacopy

// 写目标库这一侧的语句：一律按目标库方言拼，拿不到源库的方言。

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// 单条批量语句的行数上限。
const maxBatchRows = 100000

// 各驱动单条语句允许的占位符个数；超出会报「参数过多」。
var placeholderLimit = map[store.Dialect]int{
	store.DialectSQLite:   32766,
	store.DialectPostgres: 65535,
	store.DialectMySQL:    65535,
}

func (t targetDialect) batchRows(columns int) int {
	if columns <= 0 {
		return 1
	}
	limit := placeholderLimit[t.dialect]
	if limit <= 0 {
		limit = 65535
	}
	rows := limit / columns
	if rows > maxBatchRows {
		rows = maxBatchRows
	}
	if rows < 1 {
		rows = 1
	}
	return rows
}

// 读目标表各列类型名；跨方言复制时同一列表示不同（布尔 vs 0/1），值要按目标类型转。
func (t targetDialect) columnTypes(ctx context.Context, db *store.DB, table string) (map[string]string, error) {
	out := map[string]string{}
	switch t.dialect {
	case store.DialectSQLite:
		rows, err := db.Query(ctx, "PRAGMA table_info("+quote(store.DialectSQLite, t.prefix+table)+")")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var cid int
			var name, colType string
			var notNull int
			var dflt sql.NullString
			var pk int
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				return nil, err
			}
			out[name] = colType
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	case store.DialectMySQL:
		rows, err := db.Query(ctx,
			"SELECT column_name, data_type FROM information_schema.columns "+
				"WHERE table_schema = DATABASE() AND table_name = ?", t.prefix+table)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var name, colType string
			if err := rows.Scan(&name, &colType); err != nil {
				return nil, err
			}
			out[name] = colType
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	case store.DialectPostgres:
		rows, err := db.Query(ctx,
			"SELECT column_name, data_type FROM information_schema.columns "+
				"WHERE table_schema = current_schema() AND table_name = ?", t.prefix+table)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var name, colType string
			if err := rows.Scan(&name, &colType); err != nil {
				return nil, err
			}
			out[name] = colType
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("目标库里没有表 %s", table)
	}
	return out, nil
}

// 生成批量插入或更新语句：MySQL 用 ON DUPLICATE KEY UPDATE，其余用 ON CONFLICT。
func (t targetDialect) upsert(spec tableSpec, insertCols, setCols []string, rows int) string {
	rowPlaceholder := "(" + store.Placeholders(len(insertCols)) + ")"
	values := strings.TrimSuffix(strings.Repeat(rowPlaceholder+",", rows), ",")
	stmt := "INSERT INTO " + quote(t.dialect, t.prefix+spec.name) +
		" (" + joinQuoted(t.dialect, insertCols) + ") VALUES " + values
	assigns := make([]string, 0, len(setCols))
	if t.dialect == store.DialectMySQL {
		for _, c := range setCols {
			assigns = append(assigns, quote(t.dialect, c)+" = VALUES("+quote(t.dialect, c)+")")
		}
		return stmt + " ON DUPLICATE KEY UPDATE " + strings.Join(assigns, ", ")
	}
	for _, c := range setCols {
		assigns = append(assigns, quote(t.dialect, c)+" = EXCLUDED."+quote(t.dialect, c))
	}
	return stmt + " ON CONFLICT (" + joinQuoted(t.dialect, spec.conflictCols) + ") DO UPDATE SET " +
		strings.Join(assigns, ", ")
}

// 按主键把一列写回目标表（回填推迟的外键列用）。
func (t targetDialect) setColumn(spec tableSpec, column string) string {
	where := make([]string, 0, len(spec.primaryKey))
	for _, pk := range spec.primaryKey {
		where = append(where, quote(t.dialect, pk)+" = ?")
	}
	return "UPDATE " + quote(t.dialect, t.prefix+spec.name) +
		" SET " + quote(t.dialect, column) + " = ? WHERE " + strings.Join(where, " AND ")
}

// 统计数据行时排除内置角色（admin/user 由建表脚本自带，空库也有）；
// 布尔字面量按方言分：postgres 的 builtin 是真 BOOLEAN，不能拿 0 比较。
func (t targetDialect) builtinRolesFilter() string {
	if t.dialect == store.DialectPostgres {
		return " WHERE builtin = FALSE"
	}
	return " WHERE builtin = 0"
}

// 把 postgres 自增序列推到当前最大主键之后：显式插入 id 不推进序列，后续插入会撞主键。
func (t targetDialect) resetSerialSequences(ctx context.Context, dst *store.DB) error {
	if t.dialect != store.DialectPostgres {
		return nil
	}
	for _, spec := range copyTables {
		if spec.serialID == "" {
			continue
		}
		stmt := "SELECT setval(pg_get_serial_sequence('" + t.prefix + spec.name + "','" + spec.serialID + "')," +
			" COALESCE((SELECT MAX(" + spec.serialID + ") FROM " + quote(store.DialectPostgres, t.prefix+spec.name) + "), 0) + 1, false)"
		if _, err := dst.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("重置表 %s 的自增序列: %w", spec.name, err)
		}
	}
	return nil
}
