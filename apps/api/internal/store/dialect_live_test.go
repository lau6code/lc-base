package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// liveTables 是基座的业务表清单（不含 schema_migrations——那是迁移执行器的账本）。
var liveTables = []string{
	"users",
	"roles",
	"user_roles",
	"user_tokens",
	"system_settings",
	"files",
	"file_contents",
	"storage_migration_runs",
	"file_migration_staging",
	"site_icon",
	"operation_audits",
}

// liveDropOrder 按子表在前清表，否则外键依赖会报错。
var liveDropOrder = []string{
	"operation_audits",
	"file_migration_staging",
	"file_contents",
	"site_icon",
	"files",
	"storage_migration_runs",
	"user_tokens",
	"user_roles",
	"roles",
	"system_settings",
	"users",
	"schema_migrations",
}

// liveDropSQL 返回清表 SQL；postgres 必须带 CASCADE（users 与 files 互相引用，没有顺序能拆开），mysql 不认 CASCADE 关键字且无头像外键。
func liveDropSQL(driver, tbl string) string {
	if driver == "postgres" {
		return "DROP TABLE IF EXISTS " + tbl + " CASCADE"
	}
	return "DROP TABLE IF EXISTS " + tbl
}

// liveOldDSNVars 是没人读的旧 DSN 变量名；设了会让实库验证静默跳过，这里显式拦下让它响亮失败。
var liveOldDSNVars = []string{
	"LC_LIVE_POSTGRES_DSN", "LC_LIVE_MYSQL_DSN",
	"LB_LIVE_POSTGRES_DSN", "LB_LIVE_MYSQL_DSN",
	"LAU6_LIVE_POSTGRES_DSN", "LAU6_LIVE_MYSQL_DSN",
}

// liveDialects 是实库验证的方言清单：逐项读 <前缀>_HOST 等，不拼 DSN。
var liveDialects = []struct {
	name   string
	prefix string
}{
	{name: "postgres", prefix: "LAU6_LIVE_POSTGRES"},
	{name: "mysql", prefix: "LAU6_LIVE_MYSQL"},
}

// liveCanonicalPrefix 是规范前缀，与 liveDialects 的 prefix 故意独立：读参数的前缀被改名时，规范前缀在位却跳过 → 响亮失败。
var liveCanonicalPrefix = map[string]string{
	"postgres": "LAU6_LIVE_POSTGRES",
	"mysql":    "LAU6_LIVE_MYSQL",
}

// liveTargetFromEnv 从环境变量读连接参数：第二个返回值只看 <前缀>_HOST 在不在；在位却留空交给 Validate 报错（填错不是没配）。
func liveTargetFromEnv(dialect, prefix string) (Target, bool) {
	if _, ok := os.LookupEnv(prefix + "_HOST"); !ok {
		return Target{}, false
	}
	return Target{Driver: dialect, Params: ConnParams{
		Host:     os.Getenv(prefix + "_HOST"),
		Port:     os.Getenv(prefix + "_PORT"),
		Username: os.Getenv(prefix + "_USER"),
		Password: os.Getenv(prefix + "_PASSWORD"),
		Name:     os.Getenv(prefix + "_NAME"),
	}}, true
}

// TestLiveDialects 是实库验证：给了连接参数就真跑迁移，没配跳过，配了失败不吞错误；
// 变量必须用 LAU6_LIVE_ 前缀，不能用 LC_（配置层保留前缀）。
func TestLiveDialects(t *testing.T) {
	for _, old := range liveOldDSNVars {
		if _, ok := os.LookupEnv(old); ok {
			t.Fatalf("环境变量 %s 已经没人读了：设了它实库验证会静默跳过（配了等于没配），请改用 %s_HOST / %s_HOST",
				old, liveCanonicalPrefix["postgres"], liveCanonicalPrefix["mysql"])
		}
	}
	for _, d := range liveDialects {
		t.Run(d.name, func(t *testing.T) {
			if err := liveRunDialect(t, d.name, d.prefix); err != nil {
				t.Error(err)
			}
		})
	}
}

// liveRunDialect 跑一个方言的实库验证；跳过与否由规范前缀判定。
func liveRunDialect(t *testing.T, dialect, prefix string) error {
	target, ok := liveTargetFromEnv(dialect, prefix)
	if !ok {
		if err := liveSkipGuard(dialect, liveCanonicalPrefix[dialect]); err != nil {
			return err
		}
		t.Skipf("未设置 %s_HOST，跳过实库验证", prefix)
	}
	liveMigrate(t, dialect, target)
	return nil
}

// liveSkipGuard 守卫：规范前缀主机变量在位时子测试必须真跑；没人设时跳过正常。
func liveSkipGuard(dialect, canonicalPrefix string) error {
	hostVar := canonicalPrefix + "_HOST"
	if _, ok := os.LookupEnv(hostVar); !ok {
		return nil
	}
	return fmt.Errorf("环境变量 %s 已设置，但 %s 子测试跳过了实库验证：代码读的不是这个前缀",
		hostVar, dialect)
}

// TestLiveSkipGuard 验守卫本身：规范变量在位却跳过必须失败，否则规则被改弱也没人看得出来。
func TestLiveSkipGuard(t *testing.T) {
	const canonical = "LAU6_LIVE_POSTGRES"
	t.Setenv(canonical+"_HOST", "127.0.0.1")

	if err := liveSkipGuard("postgres", canonical); err == nil {
		t.Error("规范变量在位时，跳过实库验证必须报错（配了等于没配）")
	}
	// 没人设规范变量时跳过是正常的（CI 上没有这两个库）。
	if err := liveSkipGuard("postgres", "LAU6_LIVE_NOT_SET_FOR_TEST"); err != nil {
		t.Errorf("没人设规范变量时不该报错: %v", err)
	}
}

// TestLiveCanonicalEnvMatchesDialects 钉住两份清单的方言集合一致并挡住读旧 DSN 变量名；前缀具体值不比对（改名由 liveSkipGuard 发现）。
func TestLiveCanonicalEnvMatchesDialects(t *testing.T) {
	if len(liveDialects) == 0 {
		t.Fatal("liveDialects 是空的")
	}
	for _, d := range liveDialects {
		if _, ok := liveCanonicalPrefix[d.name]; !ok {
			t.Errorf("方言 %s 没有对应的规范前缀（liveCanonicalPrefix 缺条目）", d.name)
		}
	}
	for dialect := range liveCanonicalPrefix {
		found := false
		for _, d := range liveDialects {
			if d.name == dialect {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("规范前缀里有方言 %s，liveDialects 里没有（新增方言必须两边都加）", dialect)
		}
	}

	// 只设旧 DSN 变量必须判成没配置，否则实库验证会静默跳过。
	for _, d := range liveDialects {
		t.Setenv(d.prefix+"_DSN", "user:pass@tcp(127.0.0.1:3306)/lc")
		if _, ok := liveTargetFromEnv(d.name, d.prefix); ok {
			t.Errorf("方言 %s 只设了旧变量 %s_DSN 却被判成已配置：读取路径回到了 DSN",
				d.name, d.prefix)
		}
	}
}

func liveMigrate(t *testing.T, driver string, target Target) {
	t.Helper()
	// 跳过与否由调用方判断（它知道规范前缀）：这里只负责真跑。
	if err := target.Validate(); err != nil {
		t.Fatalf("%s 的实库连接参数不合法：%v", driver, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 先把上一轮留下的表清掉，再让迁移执行器从零建。
	admin, err := target.OpenSQL()
	if err != nil {
		t.Fatalf("打开 %s 失败: %v", driver, err)
	}
	defer admin.Close()
	for _, tbl := range liveDropOrder {
		if _, err := admin.ExecContext(ctx, liveDropSQL(driver, tbl)); err != nil {
			t.Fatalf("清表 %s 失败: %v", tbl, err)
		}
	}

	db, err := Open(target, PoolOptions{MaxOpen: 5, MaxIdle: 2})
	if err != nil {
		t.Fatalf("打开并迁移 %s 失败: %v", driver, err)
	}
	defer db.Close()

	for _, tbl := range liveTables {
		var n int
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM "+tbl).Scan(&n); err != nil {
			if IsTableMissing(err) {
				t.Errorf("表 %s 不存在", tbl)
				continue
			}
			t.Fatalf("查表 %s 失败: %v", tbl, err)
		}
		t.Logf("表 %s 存在（%d 行）", tbl, n)
	}

	var version string
	if err := db.QueryRow(ctx, "SELECT version FROM schema_migrations WHERE version = ?", "0001_init.sql").Scan(&version); err != nil {
		t.Fatalf("schema_migrations 里没有 0001_init.sql: %v", err)
	}
	t.Logf("schema_migrations 记录了 %s", version)

	for _, key := range []string{"admin", "user"} {
		var name string
		q := "SELECT name FROM roles WHERE " + db.Dialect().QuoteIdent("key") + " = ?"
		if err := db.QueryRow(ctx, q, key).Scan(&name); err != nil {
			t.Fatalf("内置角色 %q 查不到: %v", key, err)
		}
		t.Logf("内置角色 %q = %s", key, name)
	}

	liveTxRebind(t, db)
	liveInsertAndGetID(t, db, driver)
	liveCheckStorageKeyConstraint(t, db, driver)
	liveRebindLiterals(t, db, driver)
	liveSplitStatements(t, db, driver)

	liveCheckColumns(t, db, driver)
}

// liveRebindLiterals 核对 Rebind 不改写字面量内容：原样执行与经 Rebind 执行取回的值必须逐字相同。
func liveRebindLiterals(t *testing.T, db *DB, driver string) {
	t.Helper()
	ctx := context.Background()
	raw := db.current().sqlDB

	switch driver {
	case "postgres":
		// 六种写法各一列：普通串、E 串、引号加倍、美元引号、带标签美元引号。
		const q = `SELECT 'a\' AS v1, 'b?c' AS v2, E'it\'s?x' AS v3, ` +
			`'it''s?x' AS v4, $$a?b$$ AS v5, $tag$a?b$tag$ AS v6`
		want := [6]string{"a\\", "b?c", "it's?x", "it's?x", "a?b", "a?b"}

		var rawVals [6]string
		if err := raw.QueryRowContext(ctx, q).Scan(
			&rawVals[0], &rawVals[1], &rawVals[2], &rawVals[3], &rawVals[4], &rawVals[5]); err != nil {
			t.Fatalf("postgres 原样执行失败: %v", err)
		}
		var reboundVals [6]string
		if err := db.QueryRow(ctx, q).Scan(
			&reboundVals[0], &reboundVals[1], &reboundVals[2], &reboundVals[3], &reboundVals[4], &reboundVals[5]); err != nil {
			t.Fatalf("postgres 经 store.Rebind 后执行失败: %v", err)
		}
		t.Logf("postgres 原样执行取值: %q", rawVals)
		t.Logf("postgres 经 Rebind 取值: %q", reboundVals)
		for i := range want {
			if rawVals[i] != want[i] {
				t.Errorf("第 %d 列原样执行 = %q, 期望 %q", i+1, rawVals[i], want[i])
			}
			if reboundVals[i] != want[i] {
				t.Errorf("第 %d 列经 Rebind = %q, 期望 %q（字面量内容被改写了）", i+1, reboundVals[i], want[i])
			}
			if reboundVals[i] != rawVals[i] {
				t.Errorf("第 %d 列经 Rebind = %q, 原样执行 = %q（必须逐字相同）", i+1, reboundVals[i], rawVals[i])
			}
		}

		// 字面量里的 ? 不能占掉编号 1。
		const q2 = `SELECT 'a\' AS v1, 'b?c' AS v2, ?::text AS v3`
		var v1, v2, v3 string
		if err := db.QueryRow(ctx, q2, "绑定值").Scan(&v1, &v2, &v3); err != nil {
			t.Fatalf("带占位符的查询失败: %v", err)
		}
		if v1 != "a\\" || v2 != "b?c" || v3 != "绑定值" {
			t.Fatalf("实参绑到了错误的位置: v1=%q v2=%q v3=%q", v1, v2, v3)
		}
		t.Logf("postgres 带占位符: v1=%q v2=%q v3=%q", v1, v2, v3)

		// 非 ASCII 标签（含非字母字符）也是合法标签；认不出会静默改写串里的 ?。
		const q3 = `SELECT $中文$要?的$中文$ AS v1, $€$值?值$€$ AS v2`
		var rawV1, rawV2 string
		if err := raw.QueryRowContext(ctx, q3).Scan(&rawV1, &rawV2); err != nil {
			t.Fatalf("postgres 原样执行非 ASCII 美元引号失败: %v", err)
		}
		var reboundV1, reboundV2 string
		if err := db.QueryRow(ctx, q3).Scan(&reboundV1, &reboundV2); err != nil {
			t.Fatalf("postgres 经 store.Rebind 执行非 ASCII 美元引号失败: %v", err)
		}
		t.Logf("postgres 非 ASCII 美元引号 原样执行取值: [%q %q]", rawV1, rawV2)
		t.Logf("postgres 非 ASCII 美元引号 经 Rebind 取值: [%q %q]", reboundV1, reboundV2)
		if rawV1 != "要?的" || rawV2 != "值?值" {
			t.Errorf("postgres 非 ASCII 美元引号原样执行 = [%q %q], 期望 [\"要?的\" \"值?值\"]", rawV1, rawV2)
		}
		if reboundV1 != rawV1 || reboundV2 != rawV2 {
			t.Errorf("postgres 非 ASCII 美元引号经 Rebind = [%q %q], 原样执行 = [%q %q]（必须逐字相同）",
				reboundV1, reboundV2, rawV1, rawV2)
		}

		// 标签里的 ? 不占编号：真占位符仍然绑到 $1。
		const q4 = `SELECT $中文$要?的$中文$ AS v1, ?::text AS v2`
		var v4a, v4b string
		if err := db.QueryRow(ctx, q4, "绑定值").Scan(&v4a, &v4b); err != nil {
			t.Fatalf("postgres 非 ASCII 美元引号带占位符的查询失败: %v", err)
		}
		if v4a != "要?的" || v4b != "绑定值" {
			t.Fatalf("postgres 实参绑到了错误的位置: v1=%q v2=%q", v4a, v4b)
		}
		t.Logf("postgres 非 ASCII 美元引号带占位符: v1=%q v2=%q", v4a, v4b)
	case "mysql":
		// mysql 里反斜杠是转义符，内容 a\ 要写成 'a\\'。
		const q = `SELECT 'a\\' AS v1, 'b?c' AS v2`
		want := [2]string{"a\\", "b?c"}

		var rawVals [2]string
		if err := raw.QueryRowContext(ctx, q).Scan(&rawVals[0], &rawVals[1]); err != nil {
			t.Fatalf("mysql 原样执行失败: %v", err)
		}
		var reboundVals [2]string
		if err := db.QueryRow(ctx, q).Scan(&reboundVals[0], &reboundVals[1]); err != nil {
			t.Fatalf("mysql 经 store.Rebind 后执行失败: %v", err)
		}
		t.Logf("mysql 原样执行取值: %q", rawVals)
		t.Logf("mysql 经 Rebind 取值: %q", reboundVals)
		for i := range want {
			if rawVals[i] != want[i] {
				t.Errorf("第 %d 列原样执行 = %q, 期望 %q", i+1, rawVals[i], want[i])
			}
			if reboundVals[i] != want[i] {
				t.Errorf("第 %d 列经 Rebind = %q, 期望 %q（字面量内容被改写了）", i+1, reboundVals[i], want[i])
			}
		}

		const q2 = `SELECT 'a\\' AS v1, ? AS v2`
		var v1, v2 string
		if err := db.QueryRow(ctx, q2, "绑定值").Scan(&v1, &v2); err != nil {
			t.Fatalf("带占位符的查询失败: %v", err)
		}
		if v1 != "a\\" || v2 != "绑定值" {
			t.Fatalf("实参绑到了错误的位置: v1=%q v2=%q", v1, v2)
		}
		t.Logf("mysql 带占位符: v1=%q v2=%q", v1, v2)
	}
}

// liveSplitStatements 把真实迁移脚本按当前方言切开再逐条在实库执行；切错会把两段合成一条发出去而暴露。
func liveSplitStatements(t *testing.T, db *DB, driver string) {
	t.Helper()
	ctx := context.Background()
	b, err := embeddedMigrations.ReadFile("migrations/" + driver + "/0001_init.sql")
	if err != nil {
		t.Fatalf("读取 %s 迁移脚本失败: %v", driver, err)
	}
	stmts := splitStatements(db.Dialect(), string(b))
	if len(stmts) == 0 {
		t.Fatalf("%s 的迁移脚本切出 0 条语句", driver)
	}
	// 脚本是幂等的，重跑一遍不会改坏库。
	for _, stmt := range stmts {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("切出来的语句在 %s 上执行失败: %v\n语句: %s", driver, err, stmt)
		}
	}
	t.Logf("%s 的 0001_init.sql 切成 %d 条，逐条在实库上执行通过", driver, len(stmts))
}

// liveTxRebind 验证 Tx.Exec 自动 Rebind 且实参绑到正确位置（绑错不报错，是静默数据错误）；只有 postgres 能暴露 Rebind 问题。
func liveTxRebind(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("开启事务失败: %v", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			t.Errorf("回滚事务失败: %v", err)
		}
	}()

	const key = "live-tx-rebind"
	// key 与 value 在 mysql 里是保留字，得按方言加引号。
	d := db.Dialect()
	insert := "INSERT INTO system_settings (" + d.QuoteIdent("key") + ", " + d.QuoteIdent("value") +
		", created_at, created_by, updated_at, updated_by) VALUES (?, ?, ?, ?, ?, ?)"
	if _, err := tx.Exec(ctx, insert, key, `"v"`, 3, nil, 7, nil); err != nil {
		t.Fatalf("Tx.Exec 应当自动 Rebind 占位符: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("提交事务失败: %v", err)
	}

	// 值必须落在正确的列上。
	selectQ := "SELECT " + d.QuoteIdent("value") + ", created_at, updated_at, updated_by FROM system_settings WHERE " +
		d.QuoteIdent("key") + " = ?"
	var value string
	var createdAt, updatedAt int64
	var updatedBy sql.NullInt64
	if err := db.QueryRow(ctx, selectQ, key).Scan(&value, &createdAt, &updatedAt, &updatedBy); err != nil {
		t.Fatalf("插入的行查不到: %v", err)
	}
	if value != `"v"` || createdAt != 3 || updatedAt != 7 || updatedBy.Valid {
		t.Fatalf("实参绑到了错误的位置: value=%q created_at=%d updated_at=%d updated_by=%v", value, createdAt, updatedAt, updatedBy)
	}
	t.Logf("Tx.Exec 写入 %s = %q（created_at=%d, updated_at=%d, updated_by=%v）", key, value, createdAt, updatedAt, updatedBy)
}

// liveInsertAndGetID 验证插入取回自增主键（postgres 走 RETURNING，mysql 走 LastInsertId）且行真的落库。
func liveInsertAndGetID(t *testing.T, db *DB, driver string) {
	t.Helper()
	ctx := context.Background()
	username := "live-insert-" + driver
	insert := "INSERT INTO users (username, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?)"
	id, err := db.insertAndGetID(ctx, insert, username, "hash", 1, 1)
	if err != nil {
		t.Fatalf("%s 上插入并取 ID 失败: %v", driver, err)
	}
	if id <= 0 {
		t.Fatalf("%s 上取到的 id = %d, 期望正数", driver, id)
	}
	// 行必须真的在库里，且 id 与返回的一致。
	var gotID int64
	var gotName string
	if err := db.QueryRow(ctx, "SELECT id, username FROM users WHERE username = ?", username).
		Scan(&gotID, &gotName); err != nil {
		t.Fatalf("%s 上读不回刚插的行: %v", driver, err)
	}
	if gotID != id {
		t.Fatalf("%s 上库里的 id = %d，返回的 id = %d，必须一致", driver, gotID, id)
	}
	if gotName != username {
		t.Fatalf("%s 上的 username = %q, 期望 %q", driver, gotName, username)
	}
	t.Logf("%s 上插入 %q 得到 id=%d", driver, username, id)
}

// liveCheckStorageKeyConstraint 核对 files.storage_key 的具名唯一约束 uk_files_storage_key；sqlite 不保留约束名，由单元测试核对约束存在。
func liveCheckStorageKeyConstraint(t *testing.T, db *DB, driver string) {
	t.Helper()
	ctx := context.Background()
	switch driver {
	case "postgres":
		var name string
		if err := db.QueryRow(ctx, `SELECT conname FROM pg_constraint
			WHERE conrelid = 'files'::regclass AND contype = 'u'`).Scan(&name); err != nil {
			t.Fatalf("查 pg_constraint 失败: %v", err)
		}
		if name != "uk_files_storage_key" {
			t.Errorf("files 的唯一约束名 = %q, 期望 uk_files_storage_key", name)
		}
	case "mysql":
		var name string
		if err := db.QueryRow(ctx, `SELECT constraint_name FROM information_schema.table_constraints
			WHERE table_schema = DATABASE() AND table_name = 'files' AND constraint_type = 'UNIQUE'`).
			Scan(&name); err != nil {
			t.Fatalf("查 information_schema 失败: %v", err)
		}
		if name != "uk_files_storage_key" {
			t.Errorf("files 的唯一约束名 = %q, 期望 uk_files_storage_key", name)
		}
	}
}

// liveMySQLMustVarchar 是 mysql 下须为 varchar(191) 的列：TEXT 不能进唯一键/主键也不能带 DEFAULT，191 字符在 InnoDB 索引前缀上限内。
var liveMySQLMustVarchar = []struct {
	table       string
	column      string
	wantDefault *string
}{
	{table: "users", column: "username"},
	{table: "users", column: "source", wantDefault: strPtr("local")},
	{table: "users", column: "display_name", wantDefault: strPtr("")},
	{table: "roles", column: "key"},
	{table: "roles", column: "description", wantDefault: strPtr("")},
	{table: "user_tokens", column: "token_hash"},
	{table: "system_settings", column: "key"},
	{table: "files", column: "storage_key"},
	{table: "files", column: "content_type", wantDefault: strPtr("application/octet-stream")},
	{table: "storage_migration_runs", column: "error", wantDefault: strPtr("")},
}

// livePostgresTypes 是 postgres 下要核对的类型：写错不会报错，只会在读写时才暴露。
var livePostgresTypes = []struct {
	table    string
	column   string
	wantType string
}{
	{table: "users", column: "id", wantType: "bigint"},
	{table: "users", column: "disabled", wantType: "boolean"},
	{table: "users", column: "created_at", wantType: "bigint"},
	{table: "roles", column: "builtin", wantType: "boolean"},
	{table: "file_contents", column: "data", wantType: "bytea"},
}

// liveCheckColumns 按方言核对建出来的列类型与默认值。
func liveCheckColumns(t *testing.T, db *DB, driver string) {
	t.Helper()
	ctx := context.Background()
	switch driver {
	case "mysql":
		liveCheckMySQL(t, db, ctx)
	case "postgres":
		liveCheckPostgres(t, db, ctx)
	}
}

func liveCheckMySQL(t *testing.T, db *DB, ctx context.Context) {
	t.Helper()
	for _, c := range liveMySQLMustVarchar {
		var dataType string
		var maxLen sql.NullInt64
		var def sql.NullString
		err := db.QueryRow(ctx, `SELECT data_type, character_maximum_length, column_default
			FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			c.table, c.column).Scan(&dataType, &maxLen, &def)
		if err != nil {
			t.Errorf("查列 %s.%s 失败: %v", c.table, c.column, err)
			continue
		}
		if dataType != "varchar" {
			t.Errorf("列 %s.%s 的类型 = %q, 期望 varchar", c.table, c.column, dataType)
		}
		if maxLen.Int64 != 191 {
			t.Errorf("列 %s.%s 的长度 = %v, 期望 191", c.table, c.column, maxLen.Int64)
		}
		if c.wantDefault != nil && (!def.Valid || def.String != *c.wantDefault) {
			t.Errorf("列 %s.%s 的默认值 = %v, 期望 %q", c.table, c.column, def, *c.wantDefault)
		}
	}

	// 全局规则：任何一个 TEXT/BLOB 列都不许带 DEFAULT。
	rows, err := db.Query(ctx, `SELECT table_name, column_name, column_default
		FROM information_schema.columns
		WHERE table_schema = DATABASE()
		  AND data_type IN ('text','tinytext','mediumtext','longtext','blob','tinyblob','mediumblob','longblob')`)
	if err != nil {
		t.Fatalf("查 information_schema 失败: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tbl, col string
		var def sql.NullString
		if err := rows.Scan(&tbl, &col, &def); err != nil {
			t.Fatalf("扫 information_schema 失败: %v", err)
		}
		if def.Valid {
			t.Errorf("TEXT/BLOB 列 %s.%s 带了默认值 %q —— mysql 不允许（Error 1101；空串默认值在非严格模式下会被静默丢弃）",
				tbl, col, def.String)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历 information_schema 失败: %v", err)
	}
}

func liveCheckPostgres(t *testing.T, db *DB, ctx context.Context) {
	t.Helper()
	for _, c := range livePostgresTypes {
		var dataType string
		err := db.QueryRow(ctx, `SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			c.table, c.column).Scan(&dataType)
		if err != nil {
			t.Errorf("查列 %s.%s 失败: %v", c.table, c.column, err)
			continue
		}
		if dataType != c.wantType {
			t.Errorf("列 %s.%s 的类型 = %q, 期望 %q", c.table, c.column, dataType, c.wantType)
		}
	}
}

func strPtr(s string) *string { return &s }
