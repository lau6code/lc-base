package datacopy

import (
	"context"
	"errors"
	"fmt"

	"github.com/lau6code/lc-base/apps/api/internal/store"
)

type TableCount struct {
	Table string `json:"table"`
	Rows  int    `json:"rows"`
}

// 列出目标库各业务表行数；目标库非空时迁移会覆盖它，须先让管理员确认。
func ExistingRows(ctx context.Context, db *store.DB) ([]TableCount, error) {
	writeSide, err := targetOf(db)
	if err != nil {
		return nil, err
	}
	tables, err := writeSide.tables(ctx, db)
	if err != nil {
		return nil, err
	}
	out := []TableCount{}
	for _, spec := range copyTables {
		physical := writeSide.prefix + spec.name
		if !contains(tables, physical) {
			continue
		}
		query := "SELECT COUNT(*) FROM " + quote(writeSide.dialect, physical)
		if spec.excludeBuiltin {
			query += writeSide.builtinRolesFilter()
		}
		var rows int
		if err := db.QueryRow(ctx, query).Scan(&rows); err != nil {
			return nil, fmt.Errorf("统计表 %s 的行数: %w", spec.name, err)
		}
		out = append(out, TableCount{Table: spec.name, Rows: rows})
	}
	return out, nil
}

// 删掉目标库所有表（连 schema_migrations），随后由迁移机制重建；子表须先删，否则外键挡住删除。
func DropAllTables(ctx context.Context, db *store.DB) error {
	writeSide, err := targetOf(db)
	if err != nil {
		return err
	}
	return writeSide.dropAll(ctx, db)
}

func (t targetDialect) dropAll(ctx context.Context, db *store.DB) error {
	tables, err := t.tables(ctx, db)
	if err != nil {
		return err
	}
	if err := db.WithConn(ctx, func(c *store.Conn) error {
		return t.dropOnConn(ctx, c, tables)
	}); err != nil {
		return err
	}
	if err := db.Migrate(ctx); err != nil {
		return fmt.Errorf("重建目标库的表: %w", err)
	}
	return nil
}

// 在一条独占连接上关外键检查、删表、恢复。外键检查是会话级设置，
// 走连接池时「关掉」和「恢复」可能落在不同连接上，导致删不掉表或外键永久关闭。
func (t targetDialect) dropOnConn(ctx context.Context, c *store.Conn, tables []string) error {
	// 删表期间必须关外键，删完必须恢复，否则外键关着的库会静默不级联。
	restore := func() error { return nil }
	switch t.dialect {
	case store.DialectSQLite:
		// 外键强制是每连接设置：关掉才能删掉还有子行的父表。
		if _, err := c.Exec(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
			return fmt.Errorf("关 sqlite 外键强制: %w", err)
		}
		restore = func() error {
			_, err := c.Exec(ctx, "PRAGMA foreign_keys = ON")
			return err
		}
	case store.DialectMySQL:
		if _, err := c.Exec(ctx, "SET FOREIGN_KEY_CHECKS = 0"); err != nil {
			return fmt.Errorf("关 mysql 外键检查: %w", err)
		}
		restore = func() error {
			_, err := c.Exec(ctx, "SET FOREIGN_KEY_CHECKS = 1")
			return err
		}
	}
	for _, name := range orderForDrop(tables, t.prefix) {
		stmt := "DROP TABLE " + quote(t.dialect, name)
		if t.dialect == store.DialectPostgres {
			stmt += " CASCADE"
		}
		if _, err := c.Exec(ctx, stmt); err != nil {
			return errors.Join(fmt.Errorf("删表 %s: %w", name, err), t.restoreFK(ctx, c, restore))
		}
	}
	if err := t.restoreFK(ctx, c, restore); err != nil {
		return fmt.Errorf("恢复外键强制: %w", err)
	}
	return nil
}

// 恢复会话级外键设置；失败就丢弃这条连接，不让带脏设置的连接回池。
func (t targetDialect) restoreFK(ctx context.Context, c *store.Conn, restore func() error) error {
	err := restore()
	if err == nil {
		return nil
	}
	if derr := c.Discard(); derr != nil {
		return errors.Join(err, fmt.Errorf("丢弃连接: %w", derr))
	}
	return err
}

func (t targetDialect) tables(ctx context.Context, db *store.DB) ([]string, error) {
	var query string
	switch t.dialect {
	case store.DialectSQLite:
		query = "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'"
	case store.DialectMySQL:
		query = "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()"
	case store.DialectPostgres:
		query = "SELECT tablename FROM pg_tables WHERE schemaname = current_schema()"
	}
	rows, err := db.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// 把表按「子表在前」排：业务表按依赖倒序，其余表按名字排在最后；
// copyTables 是逻辑名，与物理表名比较时补前缀。
func orderForDrop(tables []string, prefix string) []string {
	ordered := []string{}
	for i := len(copyTables) - 1; i >= 0; i-- {
		name := prefix + copyTables[i].name
		if contains(tables, name) {
			ordered = append(ordered, name)
		}
	}
	for _, name := range tables {
		if !contains(ordered, name) {
			ordered = append(ordered, name)
		}
	}
	return ordered
}
