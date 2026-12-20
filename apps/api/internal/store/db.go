package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	// 具名 import 同样会执行包的 init()，驱动照样注册。
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	sqlite "modernc.org/sqlite"
)

//go:embed migrations/sqlite/*.sql migrations/postgres/*.sql migrations/mysql/*.sql
var embeddedMigrations embed.FS

type handle struct {
	sqlDB   *sql.DB
	dialect Dialect
	// 连接池打开时的真实目标；判断源/目标是否同一处只能看它，
	// 配置快照可能被设置表/env 覆盖，与进程实际连着的库不是一回事。
	target Target
}

// 统一改写出口：先按前缀替换逻辑表名，再按方言改写占位符。
func renderSQL(d Dialect, prefix, q string) string {
	return d.Rebind(MapTableNames(d, prefix, q))
}

func (h *handle) render(q string) string {
	return renderSQL(h.dialect, h.target.TablePrefix, q)
}

// 支持运行期换库：服务持有 *DB，替换内部句柄后自动改用新连接。
type DB struct {
	cur atomic.Pointer[handle]

	mu      sync.Mutex
	retired []*sql.DB

	// 返回当前生效的查询/事务超时，未接线或非正值 = 不限制；
	// 用提供者注入避免 store 反向依赖 settings，且逐操作现取才能热生效。
	timeoutFn atomic.Pointer[TimeoutProvider]

	// 保护 pool：SetPool 热改参数，SwitchTo 重建池时沿用最新值。
	poolMu sync.Mutex
	pool   PoolOptions
}

// 连接池参数；sqlite 下 MaxOpen/MaxIdle 强制为 1（单写者）。
type PoolOptions struct {
	MaxOpen         int
	MaxIdle         int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

// 挡住非法池参数：database/sql 把 MaxOpen<=0 当不限制。
func validatePool(p PoolOptions) error {
	if p.MaxOpen < 1 {
		return fmt.Errorf("连接池最大打开连接数必须 >=1（实际 %d）", p.MaxOpen)
	}
	if p.MaxIdle < 0 || p.MaxIdle > p.MaxOpen {
		return fmt.Errorf("连接池最大空闲连接数必须在 0..%d 之间（实际 %d）", p.MaxOpen, p.MaxIdle)
	}
	return nil
}

// 把池参数套到 sql.DB；sqlite 强制单连接，lifetime/idle time 照常。
func applyPool(sqlDB *sql.DB, dialect Dialect, pool PoolOptions) {
	maxOpen, maxIdle := pool.MaxOpen, pool.MaxIdle
	// SQLite 只能单写者：多连接会随机 SQLITE_BUSY，且 busy_timeout 对写锁竞争不生效。
	if dialect == DialectSQLite {
		maxOpen = 1
		maxIdle = 1
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetConnMaxLifetime(pool.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(pool.ConnMaxIdleTime)
}

// 热应用连接池参数并记住，换库重建池时沿用；合法性由配置层保证。
func (d *DB) SetPool(pool PoolOptions) {
	d.poolMu.Lock()
	d.pool = pool
	if h := d.current(); h != nil {
		applyPool(h.sqlDB, h.dialect, pool)
	}
	d.poolMu.Unlock()
}

// 返回查询与事务超时；0 表示该项不设限。
type TimeoutProvider func() (query, tx time.Duration)

// 接线超时提供者；传 nil 恢复不限制。
func (d *DB) SetTimeoutProvider(fn TimeoutProvider) {
	d.timeoutFn.Store(&fn)
}

func (d *DB) timeoutsFor() (query, tx time.Duration) {
	if fn := d.timeoutFn.Load(); fn != nil && *fn != nil {
		return (*fn)()
	}
	return 0, 0
}

// 给单条语句叠加查询超时；返回 *sql.Rows 流式消费的查询不能 cancel（会杀死仍在迭代的行），
// 定时器到期自动释放，每查询暂存一个定时器是刻意容忍的取舍。
func (d *DB) withQueryTimeout(ctx context.Context) (context.Context, context.CancelFunc, bool) {
	query, _ := d.timeoutsFor()
	if query <= 0 {
		return ctx, nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, query)
	return cctx, cancel, true
}

// Row 是一次单行查询的结果。语句超时的 cancel 必须等 Scan 结束再调，否则
// database/sql 会以 context.Canceled 关掉这一行导致 Scan 随机失败；定时器由 Row 持有。
type Row struct {
	row    *sql.Row
	cancel context.CancelFunc
}

// 读出一行并释放语句超时的定时器。
func (r *Row) Scan(dest ...any) error {
	if r.cancel != nil {
		defer r.cancel()
	}
	return r.row.Scan(dest...)
}

// 给事务 context 叠加超时，从 BEGIN 起算。
func (d *DB) withTxTimeout(ctx context.Context) (context.Context, context.CancelFunc, bool) {
	_, tx := d.timeoutsFor()
	if tx <= 0 {
		return ctx, nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, tx)
	return cctx, cancel, true
}

// 旧连接池的宽限期：换库瞬间可能仍有在途查询，立刻 Close 会报 "sql: database is closed"。
const retireGrace = 30 * time.Second

// Tx 持有（不内嵌）*sql.Tx：内嵌会提升不 Rebind 的方法，postgres 下裸 ? 会语法报错。
// cancel 释放事务超时；queryTimeout 是 Begin 时取的语句超时（0 = 不限制）。
type Tx struct {
	tx           *sql.Tx
	Dialect      Dialect
	tablePrefix  string
	cancel       context.CancelFunc
	queryTimeout time.Duration
}

var ErrNotFound = errors.New("not found")

func (t *Tx) withQueryTimeout(ctx context.Context) (context.Context, context.CancelFunc, bool) {
	if t.queryTimeout <= 0 {
		return ctx, nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, t.queryTimeout)
	return cctx, cancel, true
}

// 标记仓储层参数校验失败：IsDuplicate 见到它就否掉，避免用户可控文本被误判成重复。
var ErrInvalidValue = errors.New("参数非法")

func (d *DB) current() *handle { return d.cur.Load() }

// 返回实际打开的目标；连接已关闭时 ok 为 false。
func (d *DB) Target() (target Target, ok bool) {
	h := d.current()
	if h == nil {
		return Target{}, false
	}
	return h.target, true
}

func (d *DB) TablePrefix() string {
	h := d.current()
	if h == nil {
		return ""
	}
	return h.target.TablePrefix
}

func (d *DB) Dialect() Dialect {
	h := d.current()
	if h == nil {
		return ""
	}
	return h.dialect
}

func (d *DB) Begin(ctx context.Context) (*Tx, error) {
	h := d.current()
	if h == nil {
		return nil, fmt.Errorf("数据库连接已关闭")
	}
	tctx, cancel, ok := d.withTxTimeout(ctx)
	tx, err := h.sqlDB.BeginTx(tctx, nil)
	if err != nil {
		if ok {
			cancel()
		}
		return nil, err
	}
	query, _ := d.timeoutsFor()
	return &Tx{tx: tx, Dialect: h.dialect, tablePrefix: h.target.TablePrefix, cancel: cancel, queryTimeout: query}, nil
}

func (t *Tx) Exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	qctx, cancel, ok := t.withQueryTimeout(ctx)
	if ok {
		defer cancel()
	}
	return t.tx.ExecContext(qctx, renderSQL(t.Dialect, t.tablePrefix, q), args...)
}

func (t *Tx) QueryRow(ctx context.Context, q string, args ...any) *Row {
	qctx, cancel, ok := t.withQueryTimeout(ctx)
	if !ok {
		cancel = nil
	}
	return &Row{row: t.tx.QueryRowContext(qctx, renderSQL(t.Dialect, t.tablePrefix, q), args...), cancel: cancel}
}

// 不叫 Query：*sql.Tx 的 Query 不 Rebind；返回的 *sql.Rows 须由调用方 Close。
// 流式消费时语句超时的 context 不能 cancel。
func (t *Tx) QueryRows(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	qctx, _, ok := t.withQueryTimeout(ctx)
	if !ok {
		qctx = ctx
	}
	return t.tx.QueryContext(qctx, renderSQL(t.Dialect, t.tablePrefix, q), args...)
}

// 提交事务并释放事务 deadline；事务上下文的取消不影响已提交的结果。
func (t *Tx) Commit() error {
	err := t.tx.Commit()
	if t.cancel != nil {
		t.cancel()
	}
	return err
}

// 回滚事务并释放事务 deadline；与 *sql.Tx.Rollback 一样幂等。
func (t *Tx) Rollback() error {
	err := t.tx.Rollback()
	if t.cancel != nil {
		t.cancel()
	}
	return err
}

func Open(t Target, pool PoolOptions) (*DB, error) {
	if err := validatePool(pool); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	h, err := openAndMigrate(ctx, t, pool)
	if err != nil {
		return nil, err
	}
	db := &DB{pool: pool}
	db.cur.Store(h)
	return db, nil
}

// 迁移失败时先关池再返回（调用方拿到错误后无法关它）；返回的 handle 指向已关闭的池。
func openAndMigrate(ctx context.Context, t Target, pool PoolOptions) (*handle, error) {
	h, err := openHandle(ctx, t, pool)
	if err != nil {
		return nil, err
	}
	if err := migrateHandle(ctx, h); err != nil {
		if cerr := h.sqlDB.Close(); cerr != nil {
			slog.Error("关闭连接池失败", "err", cerr)
		}
		return h, err
	}
	return h, nil
}

// 配置层方言名 postgres 要映射为 pgx 注册名，否则 sql.Open 报 unknown driver。
func sqlDriverName(driver string) string {
	switch driver {
	case "postgres":
		return "pgx"
	default:
		return driver
	}
}

func openHandle(ctx context.Context, t Target, pool PoolOptions) (*handle, error) {
	dialect, err := DialectFor(t.normalized().Driver)
	if err != nil {
		return nil, err
	}
	sqlDB, plan, err := t.openSQL(dialect)
	if err != nil {
		return nil, err
	}
	applyPool(sqlDB, dialect, pool)

	if err := sqlDB.PingContext(ctx); err != nil {
		if cerr := sqlDB.Close(); cerr != nil {
			slog.Error("关闭连接池失败", "err", cerr)
		}
		return nil, fmt.Errorf("连接数据库: %w", err)
	}
	// sqlite 外键强制是每连接设置：这里读实际值校验，外键关着时删用户的级联清理不会发生。
	if dialect == DialectSQLite {
		if err := verifySQLiteForeignKeys(ctx, sqlDB, plan); err != nil {
			if cerr := sqlDB.Close(); cerr != nil {
				slog.Error("关闭连接池失败", "err", cerr)
			}
			return nil, err
		}
	}
	return &handle{sqlDB: sqlDB, dialect: dialect, target: t.normalized()}, nil
}

// 确认 sqlite 连接上的外键强制确实开着；这是唯一执行闸门，DSN 分析只拼 DSN 不拦截。
func verifySQLiteForeignKeys(ctx context.Context, sqlDB *sql.DB, plan dsnPlan) error {
	var n int
	if err := sqlDB.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&n); err != nil {
		return fmt.Errorf("读 sqlite 的 PRAGMA foreign_keys 失败（DSN %q）: %w", plan.dsn, err)
	}
	if n == 1 {
		return nil
	}
	return fmt.Errorf("sqlite 的外键强制实际是关的（DSN %q，PRAGMA foreign_keys = %d）：%s"+
		"删用户时的级联清理（user_roles / user_tokens）不会发生。"+
		"PRAGMA foreign_keys 是**每连接**设置，必须写进 DSN（%s）",
		plan.dsn, n, plan.fkCause(), sqliteForeignKeysPragma)
}

// 写进 sqlite DSN：PRAGMA foreign_keys 是每连接设置，须由驱动对每条连接应用。
const sqliteForeignKeysPragma = "_pragma=foreign_keys(1)"

type dsnPlan struct {
	dsn string
	// 只决定 DSN 怎么拼与错误信息，放行与否由 verifySQLiteForeignKeys 复核。
	fk fkState
	// 判定依据的出处，拼进错误信息。
	fkFrom string
}

// 区分「显式关掉」与「判定模型与驱动不一致」，便于运维定位。
func (p dsnPlan) fkCause() string {
	switch p.fk {
	case fkOff:
		return fmt.Sprintf("DSN 里显式关掉了外键强制（%s）。", p.fkFrom)
	case fkUnknown:
		return fmt.Sprintf("DSN 里的外键强制设置看不懂（%s）。", p.fkFrom)
	case fkOn:
		return fmt.Sprintf("DSN 分析认为外键强制是开着的（%s），连接上却是关的 —— 判定模型与驱动不一致。", p.fkFrom)
	default:
		return fmt.Sprintf("DSN 里没写外键强制，已经追加了 %s，连接上却仍然是关的 —— 判定模型与驱动不一致。",
			sqliteForeignKeysPragma)
	}
}

// 解析 sqlite DSN：没提外键强制就追加；显式关闭或看不懂的原样返回，交给复核报错。
func planSQLiteDSN(dsn string) (dsnPlan, error) {
	pos := strings.IndexRune(dsn, '?')
	switch {
	case pos < 0:
		return dsnPlan{dsn: dsn + "?" + sqliteForeignKeysPragma}, nil
	case pos == 0:
		// 驱动只在 ? 不在首位时才当查询参数，否则整个串会被当成文件名。
		return dsnPlan{}, fmt.Errorf("sqlite DSN %q 以 ? 开头：驱动会把整个串当成文件名，没法保证外键强制", dsn)
	}
	values, err := url.ParseQuery(dsn[pos+1:])
	if err != nil {
		return dsnPlan{}, fmt.Errorf("解析 sqlite DSN %q 的查询参数失败: %w", dsn, err)
	}

	state, where := dsnForeignKeysState(values)
	switch state {
	case fkOn:
		return dsnPlan{dsn: dsn, fk: state, fkFrom: where}, nil
	case fkUnset:
		return dsnPlan{dsn: dsn + "&" + sqliteForeignKeysPragma, fk: state, fkFrom: where}, nil
	default:
		// 显式关 / 看不懂：原样打开，由复核带 DSN 报错，不能静默改写用户设置。
		return dsnPlan{dsn: dsn, fk: state, fkFrom: where}, nil
	}
}

// 按驱动执行顺序算 DSN 中外键强制的生效值：_pragma 排序后最后一条赢，简写键在后压过它，_fk 优先。
func dsnForeignKeysState(values url.Values) (fkState, string) {
	shortKey, shortVal, hasShort := "", "", false
	if _, ok := values["_foreign_keys"]; ok {
		shortKey, shortVal, hasShort = "_foreign_keys", values.Get("_foreign_keys"), true
	}
	if _, ok := values["_fk"]; ok {
		shortKey, shortVal, hasShort = "_fk", values.Get("_fk"), true
	}

	pragmaState, pragmaWhere := pragmaForeignKeysState(values["_pragma"])

	// 简写键在 _pragma 之后执行、值非空时压过；「非空」照抄驱动口径（不 trim）。
	if hasShort && shortVal != "" {
		switch boolForeignKeysState(shortVal) {
		case fkOn:
			return fkOn, shortKey + "=" + shortVal
		case fkOff:
			return fkOff, shortKey + "=" + shortVal
		default:
			return fkUnknown, shortKey + "=" + shortVal
		}
	}
	if pragmaState != fkUnset {
		return pragmaState, pragmaWhere
	}
	if hasShort {
		// 值为空时驱动整条跳过，外键强制停在 sqlite 默认值（关）。
		return fkOff, shortKey + "=（空值，驱动会跳过这条 pragma）"
	}
	return fkUnset, ""
}

type fkState int

const (
	fkUnset fkState = iota
	fkOn
	fkOff
	fkUnknown
)

// 按驱动顺序算 _pragma 里外键强制的生效值：同名 pragma 排序后最后一条赢。
func pragmaForeignKeysState(values []string) (fkState, string) {
	// 只留设置外键强制的值：读当前值的 pragma 不改设置。
	setting := make([]string, 0, len(values))
	for _, v := range values {
		state, mentioned := pragmaValueState(v)
		if !mentioned || state == fkUnset {
			continue
		}
		setting = append(setting, v)
	}
	if len(setting) == 0 {
		return fkUnset, ""
	}
	// 排序口径照抄驱动：TrimSpace(ToLower(v)) 后比字典序；busy_timeout 特例不影响 foreign_keys 之间的顺序。
	sort.SliceStable(setting, func(i, j int) bool {
		return pragmaSortKey(setting[i]) < pragmaSortKey(setting[j])
	})
	last := setting[len(setting)-1]
	state, _ := pragmaValueState(last)
	return state, "_pragma=" + last
}

func pragmaSortKey(v string) string {
	return strings.TrimSpace(strings.ToLower(v))
}

// 判断一条 _pragma 是否设置 foreign_keys 及取值；按名字精确匹配，避免误判 foreign_keys_defer 等前缀。
func pragmaValueState(v string) (fkState, bool) {
	s := strings.ToLower(strings.TrimSpace(v))
	name := pragmaName(s)
	if name != "foreign_keys" {
		return fkUnset, false
	}
	rest := strings.TrimSpace(s[len(name):])
	switch {
	case rest == "":
		// 「pragma foreign_keys」只是读当前值。
		return fkUnset, true
	case strings.HasPrefix(rest, "(") && strings.HasSuffix(rest, ")"):
		return boolForeignKeysState(rest[1 : len(rest)-1]), true
	case strings.HasPrefix(rest, "="):
		return boolForeignKeysState(rest[1:]), true
	}
	return fkUnknown, true
}

func pragmaName(v string) string {
	i := 0
	for i < len(v) && isPragmaNameChar(v[i]) {
		i++
	}
	return v[:i]
}

func isPragmaNameChar(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func boolForeignKeysState(v string) fkState {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "on", "true", "yes":
		return fkOn
	case "0", "off", "false", "no":
		return fkOff
	}
	return fkUnknown
}

// 迁移必须在原子替换之前：失败时旧连接原封不动，不会切到没建好表的库。
func (d *DB) SwitchTo(ctx context.Context, t Target) error {
	d.poolMu.Lock()
	pool := d.pool
	d.poolMu.Unlock()
	h, err := openHandle(ctx, t, pool)
	if err != nil {
		return err
	}
	if err := migrateHandle(ctx, h); err != nil {
		if cerr := h.sqlDB.Close(); cerr != nil {
			slog.Error("关闭连接池失败", "err", cerr)
		}
		return fmt.Errorf("迁移新库: %w", err)
	}
	old := d.cur.Swap(h)
	// 打开新连接池期间设置可能改了池参数：以最新值为准再套一次，避免新池沿用旧参数。
	d.poolMu.Lock()
	if cur := d.current(); cur != nil {
		applyPool(cur.sqlDB, cur.dialect, d.pool)
	}
	d.poolMu.Unlock()
	d.retire(old)
	return nil
}

func (d *DB) retire(old *handle) {
	if old == nil {
		return
	}
	d.mu.Lock()
	d.retired = append(d.retired, old.sqlDB)
	d.mu.Unlock()
	time.AfterFunc(retireGrace, func() {
		if err := old.sqlDB.Close(); err != nil {
			slog.Error("关闭退役连接池失败", "err", err)
		}
	})
}

func (d *DB) Ping(ctx context.Context) error {
	h := d.current()
	if h == nil {
		return fmt.Errorf("数据库连接已关闭")
	}
	return h.sqlDB.PingContext(ctx)
}

func (d *DB) Close() error {
	var errs []error
	if h := d.current(); h != nil {
		errs = append(errs, h.sqlDB.Close())
	}
	d.mu.Lock()
	for _, s := range d.retired {
		errs = append(errs, s.Close())
	}
	d.retired = nil
	d.mu.Unlock()
	return errors.Join(errs...)
}

func (d *DB) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	h := d.current()
	if h == nil {
		return nil, fmt.Errorf("数据库连接已关闭")
	}
	// 行由调用方流式消费，语句超时的 context 不能 cancel。
	qctx, _, ok := d.withQueryTimeout(ctx)
	if !ok {
		qctx = ctx
	}
	return h.sqlDB.QueryContext(qctx, h.render(q), args...)
}

func (d *DB) QueryRow(ctx context.Context, q string, args ...any) *Row {
	h := d.current()
	if h == nil {
		// QueryRow 签名不能返回 error，用已关闭的连接池让错误从 Scan 里冒出来。
		return &Row{row: closedDB.QueryRowContext(ctx, q)}
	}
	qctx, cancel, ok := d.withQueryTimeout(ctx)
	if !ok {
		cancel = nil
	}
	return &Row{row: h.sqlDB.QueryRowContext(qctx, h.render(q), args...), cancel: cancel}
}

// 已关闭的连接池，用于产出必然失败的 Row。
var closedDB = func() *sql.DB {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		panic(fmt.Sprintf("初始化 closedDB: %v", err))
	}
	if err := db.Close(); err != nil {
		panic(fmt.Sprintf("初始化 closedDB: %v", err))
	}
	return db
}()

func (d *DB) Exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	h := d.current()
	if h == nil {
		return nil, fmt.Errorf("数据库连接已关闭")
	}
	qctx, cancel, ok := d.withQueryTimeout(ctx)
	if ok {
		defer cancel()
	}
	return execOn(qctx, h, q, args...)
}

// 按句柄的方言重绑占位符，避免换库后占位符风格对不上。
func execOn(ctx context.Context, h *handle, q string, args ...any) (sql.Result, error) {
	return h.sqlDB.ExecContext(ctx, h.render(q), args...)
}

// 取回自增主键：postgres/sqlite 用 RETURNING id，MySQL 用 LastInsertId。
func (d *DB) insertAndGetID(ctx context.Context, insert string, args ...any) (int64, error) {
	h := d.current()
	if h == nil {
		return 0, fmt.Errorf("数据库连接已关闭")
	}
	qctx, cancel, ok := d.withQueryTimeout(ctx)
	if ok {
		defer cancel()
	}
	return d.insertAndGetIDOn(qctx, h, insert, args...)
}

// 方言决策与执行必须同源（句柄作参数），否则换库夹在中间时会走错分支。
func (d *DB) insertAndGetIDOn(ctx context.Context, h *handle, insert string, args ...any) (int64, error) {
	if h.dialect.SupportsReturning() {
		var id int64
		row := queryRowOn(ctx, h, insert+" RETURNING id", args...)
		if err := row.Scan(&id); err != nil {
			return 0, err
		}
		return id, nil
	}
	res, err := execOn(ctx, h, insert, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func queryRowOn(ctx context.Context, h *handle, q string, args ...any) *sql.Row {
	return h.sqlDB.QueryRowContext(ctx, h.render(q), args...)
}

func insertAndGetIDTx(ctx context.Context, tx *Tx, insert string, args ...any) (int64, error) {
	if tx.Dialect.SupportsReturning() {
		var id int64
		if err := tx.QueryRow(ctx, insert+" RETURNING id", args...).Scan(&id); err != nil {
			return 0, err
		}
		return id, nil
	}
	res, err := tx.Exec(ctx, insert, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// 累加式 upsert；insertCols 顺序须与 values 一致，setCols 为累加列，conflictCols 为唯一键列。
func (d *DB) Upsert(ctx context.Context, table, conflictCols string, insertCols, setCols []string, values []any) error {
	h := d.current()
	if h == nil {
		return fmt.Errorf("数据库连接已关闭")
	}
	qctx, cancel, ok := d.withQueryTimeout(ctx)
	if ok {
		defer cancel()
	}
	return d.upsertOn(qctx, h, table, conflictCols, insertCols, setCols, values)
}

// 建 SQL 与执行必须同源（句柄作参数），否则换库时语法与占位符对不上。
func (d *DB) upsertOn(ctx context.Context, h *handle, table, conflictCols string, insertCols, setCols []string, values []any) error {
	ph := Placeholders(len(values))
	q := h.dialect.Upsert(table, conflictCols, insertCols, setCols, ph)
	_, err := execOn(ctx, h, q, values...)
	return err
}

func (d *DB) Migrate(ctx context.Context) error {
	h := d.current()
	if h == nil {
		return fmt.Errorf("数据库连接已关闭")
	}
	return migrateHandle(ctx, h)
}

// 应用尚未应用的迁移文件。迁移是版本化的：一个文件只应用一次并记录校验和；
// 已应用的文件不许再改，校验和变了直接报错要求新增迁移文件——重跑也补不上既有表的新列，
// 校验和却会被更新，结构漂移就被静默吞掉。
func migrateHandle(ctx context.Context, h *handle) error {
	exec := func(q string, args ...any) (sql.Result, error) {
		return h.sqlDB.ExecContext(ctx, h.render(q), args...)
	}
	if err := checkAnchorPrefix(ctx, h); err != nil {
		return err
	}
	if _, err := exec(schemaMigrationsDDL(h.dialect)); err != nil {
		return fmt.Errorf("创建 schema_migrations: %w", err)
	}
	applied, err := appliedVersions(ctx, h)
	if err != nil {
		return err
	}
	dir := "migrations/" + string(h.dialect)
	entries, err := fs.ReadDir(embeddedMigrations, dir)
	if err != nil {
		return fmt.Errorf("读取迁移目录: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		b, err := fs.ReadFile(embeddedMigrations, path.Join(dir, name))
		if err != nil {
			return fmt.Errorf("读取迁移 %s: %w", name, err)
		}
		sum := sha256.Sum256(b)
		checksum := hex.EncodeToString(sum[:])
		if recorded, done := applied[name]; done {
			if recorded != checksum {
				return fmt.Errorf(
					"迁移文件 %s 已经应用过，但内容与当初记录的不一致：改已应用的文件不会补齐既有表，"+
						"请新增一个迁移文件（比如 %s）来做结构变更", name, nextMigrationName(names))
			}
			continue
		}
		// 迁移语句必须幂等（MySQL 无事务性 DDL，失败重跑要安全）。
		for _, stmt := range splitStatements(h.dialect, string(b)) {
			if _, err := exec(stmt); err != nil {
				return fmt.Errorf("执行迁移 %s 失败: %w\n语句: %s", name, err, stmt)
			}
		}
		if _, err := exec(`INSERT INTO schema_migrations (version, applied_at, checksum) VALUES (?, ?, ?)`,
			name, Now(), checksum); err != nil {
			return fmt.Errorf("记录迁移 %s: %w", name, err)
		}
	}
	if err := writeAnchorPrefix(h, exec); err != nil {
		return err
	}
	return nil
}

// 锚点表记录建表时的前缀：已有记录而配置前缀不同则拒绝启动；
// 锚点表缺失或没有记录 = 全新库，放行并在迁移收尾写入本次前缀。
func checkAnchorPrefix(ctx context.Context, h *handle) error {
	var recorded string
	err := h.sqlDB.QueryRowContext(ctx,
		h.render(`SELECT table_prefix FROM lc_meta WHERE id = 1`)).Scan(&recorded)
	if IsTableMissing(err) || errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读锚点表 %s: %w", MetaTable, err)
	}
	if recorded != h.target.TablePrefix {
		return fmt.Errorf("配置的表前缀 %q 与库里记录的不符（%q）：改前缀不会重命名已有表",
			h.target.TablePrefix, recorded)
	}
	return nil
}

func writeAnchorPrefix(h *handle, exec func(string, ...any) (sql.Result, error)) error {
	if _, err := exec(anchorMetaDDL(h.dialect)); err != nil {
		return fmt.Errorf("创建锚点表 %s: %w", MetaTable, err)
	}
	// 三个方言统一走 UpsertOverwrite（MySQL 不支持 ON CONFLICT 写法）。
	q := h.dialect.UpsertOverwrite(
		MetaTable, "id",
		[]string{"id", "table_prefix"}, []string{"table_prefix"}, Placeholders(2))
	if _, err := exec(q, 1, h.target.TablePrefix); err != nil {
		return fmt.Errorf("写锚点表 %s: %w", MetaTable, err)
	}
	return nil
}

func nextMigrationName(names []string) string {
	return fmt.Sprintf("%04d_next.sql", len(names)+1)
}

// 锚点表固定不带前缀，由代码建而非迁移文件，迁移收尾写入记录。
func anchorMetaDDL(dialect Dialect) string {
	if dialect == DialectMySQL {
		return `CREATE TABLE IF NOT EXISTS ` + MetaTable + ` (
			id TINYINT NOT NULL PRIMARY KEY,
			table_prefix VARCHAR(64) NOT NULL
		)`
	}
	return `CREATE TABLE IF NOT EXISTS ` + MetaTable + ` (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		table_prefix TEXT NOT NULL
	)`
}

// MySQL 不许 TEXT/BLOB 列做主键，用 VARCHAR(191)（utf8mb4 下 764 字节，适配 InnoDB 索引前缀上限）。
func schemaMigrationsDDL(dialect Dialect) string {
	if dialect == DialectMySQL {
		return `CREATE TABLE IF NOT EXISTS schema_migrations (
			version VARCHAR(191) NOT NULL PRIMARY KEY,
			applied_at BIGINT NOT NULL,
			checksum VARCHAR(191) NOT NULL DEFAULT ''
		)`
	}
	return `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at BIGINT NOT NULL,
		checksum TEXT NOT NULL DEFAULT ''
	)`
}

func appliedVersions(ctx context.Context, h *handle) (map[string]string, error) {
	rows, err := h.sqlDB.QueryContext(ctx, h.render(
		`SELECT version, checksum FROM schema_migrations`))
	if err != nil {
		return nil, fmt.Errorf("查询 schema_migrations: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var v, checksum string
		if err := rows.Scan(&v, &checksum); err != nil {
			return nil, err
		}
		out[v] = checksum
	}
	return out, rows.Err()
}

// 按分号切 SQL 并剥注释；字面量里的分号不能切开，词法规则按方言。
func splitStatements(d Dialect, s string) []string {
	rules := lexRulesFor(d)
	toks := scanTokens(s, rules)
	var out []string
	var cur strings.Builder
	for _, tok := range toks {
		switch tok.kind {
		case tokenLineComment:
			cur.WriteByte('\n')
		case tokenBlockComment:
			cur.WriteByte(' ')
		case tokenText:
			// 只有普通文本里的 ';' 才是语句边界。
			seg := s[tok.start:tok.end]
			for {
				idx := strings.IndexByte(seg, ';')
				if idx < 0 {
					cur.WriteString(seg)
					break
				}
				cur.WriteString(seg[:idx])
				if stmt := strings.TrimSpace(cur.String()); stmt != "" {
					out = append(out, stmt)
				}
				cur.Reset()
				seg = seg[idx+1:]
			}
		default:
			cur.WriteString(s[tok.start:tok.end])
		}
	}
	if stmt := strings.TrimSpace(cur.String()); stmt != "" {
		out = append(out, stmt)
	}
	return out
}

// 分页条数上限：超出报错不静默截断，否则按 total 翻页会算错。
const maxPageSize = 200

// 分页参数按 1 基硬校验，不合法一律报错、不做默认值或截断。
func checkPagination(page, pageSize int) error {
	if page < 1 || pageSize < 1 {
		return fmt.Errorf("%w: 分页参数 page=%d pageSize=%d 非法（都要 >= 1）", ErrInvalidValue, page, pageSize)
	}
	if pageSize > maxPageSize {
		return fmt.Errorf("%w: 分页参数 pageSize=%d 超过上限 %d", ErrInvalidValue, pageSize, maxPageSize)
	}
	return nil
}

// 判断唯一约束冲突：优先驱动错误码，其次 ErrInvalidValue，最后文本兜底；
// 命中驱动错误但非唯一冲突时直接 false，不退回文本匹配（消息可能夹用户可控内容）。
func IsDuplicate(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number == 1062
	}
	var liteErr *sqlite.Error
	if errors.As(err, &liteErr) {
		return liteErr.Code() == 2067 || liteErr.Code() == 1555
	}
	if errors.Is(err, ErrInvalidValue) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "unique violation") ||
		strings.Contains(msg, "constraint failed: unique")
}

// 判断表/关系不存在：初始化时目标库没建表不算错误；错误码与文本形态都认（重包装会丢错误码）。
func IsTableMissing(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "42P01"
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number == 1146
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "no such table"):
		return true
	case strings.Contains(msg, "does not exist") && strings.Contains(msg, "relation"):
		return true
	case strings.Contains(msg, "42p01"):
		return true
	case strings.Contains(msg, "doesn't exist") && strings.Contains(msg, "table"):
		return true
	}
	return false
}
