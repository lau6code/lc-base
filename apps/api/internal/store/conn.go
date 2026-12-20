package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
)

// Conn 是从连接池借出的独占连接。会话级设置（MySQL FOREIGN_KEY_CHECKS、SQLite PRAGMA foreign_keys）
// 只对当前连接生效，走连接池会把设置落到别的连接上，甚至让外键永久失效，所以必须独占跑完整段。
type Conn struct {
	conn        *sql.Conn
	db          *DB
	dialect     Dialect
	tablePrefix string
}

// WithConn 借一条独占连接执行回调，返回后归还连接池。
// 回调里必须完成「设置会话参数 → 执行 → 恢复」，否则带脏设置的连接会被下一个使用者拿到。
func (d *DB) WithConn(ctx context.Context, fn func(*Conn) error) error {
	h := d.current()
	if h == nil {
		return fmt.Errorf("数据库连接已关闭")
	}
	conn, err := h.sqlDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("借出独占连接: %w", err)
	}
	defer conn.Close()
	return fn(&Conn{conn: conn, db: d, dialect: h.dialect, tablePrefix: h.target.TablePrefix})
}

func (c *Conn) Exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	qctx, cancel, ok := c.db.withQueryTimeout(ctx)
	if ok {
		defer cancel()
	}
	return c.conn.ExecContext(qctx, renderSQL(c.dialect, c.tablePrefix, q), args...)
}

func (c *Conn) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	qctx, _, ok := c.db.withQueryTimeout(ctx)
	if !ok {
		qctx = ctx
	}
	return c.conn.QueryContext(qctx, renderSQL(c.dialect, c.tablePrefix, q), args...)
}

func (c *Conn) QueryRow(ctx context.Context, q string, args ...any) *Row {
	qctx, cancel, ok := c.db.withQueryTimeout(ctx)
	if !ok {
		cancel = nil
	}
	return &Row{row: c.conn.QueryRowContext(qctx, renderSQL(c.dialect, c.tablePrefix, q), args...), cancel: cancel}
}

// Discard 丢弃这条连接，不让它回池。会话级设置没恢复干净时必须走这里，
// 否则后续删表都不会级联，错误被彻底藏起来。
func (c *Conn) Discard() error {
	return c.conn.Raw(func(driverConn any) error {
		return driver.ErrBadConn
	})
}
