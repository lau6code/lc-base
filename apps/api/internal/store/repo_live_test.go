package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

func ptr[T any](v T) *T { return &v }

// TestLiveRepo 在真 postgres 与真 mysql 上跑一遍仓储层；参数没配就跳过，配了失败不吞错误。
func TestLiveRepo(t *testing.T) {
	for _, d := range liveDialects {
		t.Run(d.name, func(t *testing.T) {
			target, ok := liveTargetFromEnv(d.name, d.prefix)
			if !ok {
				t.Skipf("未设置 %s_HOST，跳过实库验证", d.prefix)
			}
			liveRepoRun(t, d.name, target)
		})
	}
}

// liveRepoDB 清库并迁移，清表用 liveDropOrder（子表在前）才不会撞外键。
func liveRepoDB(t *testing.T, driver string, target Target) *DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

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
	t.Cleanup(func() { db.Close() })
	return db
}

// liveRepoRun 跑一遍仓储层的实库验证。
func liveRepoRun(t *testing.T, driver string, target Target) {
	t.Helper()
	db := liveRepoDB(t, driver, target)
	ctx := context.Background()

	t.Run("用户CRUD", func(t *testing.T) {
		u, err := db.CreateUser(ctx, "live-user", "hash", "local", "Live User", "live@example.com", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		if u.ID <= 0 {
			t.Fatalf("取到的自增主键 = %d, 期望正数", u.ID)
		}
		t.Logf("%s 上创建用户 id=%d", driver, u.ID)

		got, err := db.UserByUsername(ctx, "live-user")
		if err != nil {
			t.Fatalf("按用户名查用户失败: %v", err)
		}
		if got.ID != u.ID || got.PasswordHash != "hash" || got.Email != "live@example.com" {
			t.Fatalf("读回来的用户不对: %+v", got)
		}
		if got.Disabled {
			t.Fatalf("新用户不该是禁用状态: %+v", got)
		}

		if _, err := db.UserByUsername(ctx, "live-nobody"); err != ErrNotFound {
			t.Fatalf("查不存在的用户应当返回 ErrNotFound，实际 %v", err)
		}
		if _, err := db.UserByID(ctx, u.ID+100000); err != ErrNotFound {
			t.Fatalf("查不存在的用户应当返回 ErrNotFound，实际 %v", err)
		}

		if _, err := db.CreateUser(ctx, "live-user", "h", "local", "dup", "", nil); !IsDuplicate(err) {
			t.Fatalf("重名应当返回可识别的重复错误，实际 %v", err)
		}
	})

	t.Run("分页与关键字", func(t *testing.T) {
		for _, name := range []string{"live-b", "live-c", "live-d"} {
			if _, err := db.CreateUser(ctx, name, "h", "local", name, name+"@example.com", nil); err != nil {
				t.Fatalf("创建用户 %s 失败: %v", name, err)
			}
		}
		_, total, err := db.ListUsers(ctx, 1, 10, "")
		if err != nil {
			t.Fatalf("列用户失败: %v", err)
		}
		if total < 4 {
			t.Fatalf("用户总数 = %d, 期望 >= 4", total)
		}
		page, total, err := db.ListUsers(ctx, 2, 2, "")
		if err != nil {
			t.Fatalf("分页列用户失败: %v", err)
		}
		if total < 4 {
			t.Fatalf("分页时的总数 = %d, 期望 >= 4", total)
		}
		if len(page) != 2 {
			t.Fatalf("第 2 页有 %d 条, 期望 2 条（分页参数没生效）", len(page))
		}
		hit, _, err := db.ListUsers(ctx, 1, 10, "live-c")
		if err != nil {
			t.Fatalf("按关键字列用户失败: %v", err)
		}
		if len(hit) != 1 || hit[0].Username != "live-c" {
			t.Fatalf("关键字命中 %d 条（%+v），期望只命中 live-c", len(hit), hit)
		}
		// 分页上限：超限报错，不静默截断。
		if _, _, err := db.ListUsers(ctx, 1, maxPageSize+1, ""); err == nil {
			t.Fatalf("pageSize=%d 应当报错（超过上限 %d）", maxPageSize+1, maxPageSize)
		}
		if _, _, err := db.ListUsers(ctx, 1, 1000000, ""); err == nil {
			t.Fatalf("pageSize=1000000 应当报错（超过上限 %d）", maxPageSize)
		}
	})

	t.Run("部分更新与布尔列", func(t *testing.T) {
		u, err := db.CreateUser(ctx, "live-patch", "h", "local", "Patch", "patch@example.com", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		// 传空串 = 清空邮箱，没传的字段不动。
		if err := db.UpdateUser(ctx, u.ID, UserPatch{Email: ptr("")}, nil); err != nil {
			t.Fatalf("更新用户失败: %v", err)
		}
		got, err := db.UserByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Email != "" {
			t.Fatalf("邮箱传空串应当被清空，实际 %q", got.Email)
		}
		if got.DisplayName != "Patch" {
			t.Fatalf("没传的字段被改了: display_name = %q", got.DisplayName)
		}
		// 布尔列：postgres BOOLEAN / mysql TINYINT，两边都要能往返。
		if err := db.UpdateUser(ctx, u.ID, UserPatch{Disabled: ptr(true)}, nil); err != nil {
			t.Fatalf("置 disabled 失败: %v", err)
		}
		got, _ = db.UserByID(ctx, u.ID)
		if !got.Disabled {
			t.Fatalf("disabled 没有被置上: %+v", got)
		}
		if err := db.UpdateUser(ctx, u.ID, UserPatch{Disabled: ptr(false)}, nil); err != nil {
			t.Fatalf("清 disabled 失败: %v", err)
		}
		got, _ = db.UserByID(ctx, u.ID)
		if got.Disabled {
			t.Fatalf("disabled 没有被清掉: %+v", got)
		}
	})

	t.Run("角色在事务里换", func(t *testing.T) {
		admin, err := db.RoleByKey(ctx, "admin")
		if err != nil {
			t.Fatalf("查内置角色失败: %v", err)
		}
		plain, err := db.RoleByKey(ctx, "user")
		if err != nil {
			t.Fatalf("查内置角色失败: %v", err)
		}
		u, err := db.CreateUser(ctx, "live-roles", "h", "local", "Roles", "", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		if err := db.SetUserRoles(ctx, u.ID, []int64{admin.ID}, nil); err != nil {
			t.Fatalf("赋角色失败: %v", err)
		}
		keys, err := db.UserRoleKeys(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 1 || keys[0] != "admin" {
			t.Fatalf("角色 = %v, 期望 [admin]", keys)
		}

		// 不存在的角色 id 撞外键 → 报错且原角色保住（事务回滚）。
		if err := db.SetUserRoles(ctx, u.ID, []int64{plain.ID, 999999}, nil); err == nil {
			t.Fatal("给不存在的角色赋值应当报错")
		}
		keys, err = db.UserRoleKeys(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 1 || keys[0] != "admin" {
			t.Fatalf("失败的换角色之后角色 = %v, 期望 [admin]（事务回滚了）", keys)
		}
	})

	t.Run("令牌的NULL失效时间", func(t *testing.T) {
		u, err := db.CreateUser(ctx, "live-token", "h", "local", "Token", "", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		tok := &domain.UserToken{UserID: u.ID, Name: "live", TokenHash: "live-hash", TokenPrefix: "lc_l", Scope: domain.TokenScopeReadWrite}
		if err := db.CreateUserToken(ctx, tok, nil); err != nil {
			t.Fatalf("创建令牌失败: %v", err)
		}
		got, err := db.UserTokenByHash(ctx, "live-hash")
		if err != nil {
			t.Fatal(err)
		}
		if got.ExpiresAt != nil {
			t.Fatalf("永久令牌的失效时间 = %v, 期望 nil", *got.ExpiresAt)
		}
		dup := &domain.UserToken{UserID: u.ID, Name: "dup", TokenHash: "live-hash", TokenPrefix: "lc_d", Scope: domain.TokenScopeReadWrite}
		if err := db.CreateUserToken(ctx, dup, nil); !IsDuplicate(err) {
			t.Fatalf("散列重复应当返回可识别的重复错误，实际 %v", err)
		}
	})

	t.Run("设置的方言upsert", func(t *testing.T) {
		// `key` 是 mysql 保留字，这一段是它的实库检查。
		first, err := db.CreateUser(ctx, "live-set-admin", "h", "local", "Admin", "", nil)
		if err != nil {
			t.Fatalf("建操作者失败: %v", err)
		}
		bob, err := db.CreateUser(ctx, "live-set-bob", "h", "local", "Bob", "", nil)
		if err != nil {
			t.Fatalf("建操作者失败: %v", err)
		}
		if err := db.UpsertSetting(ctx, "live.setting", "first", &first.ID); err != nil {
			t.Fatalf("写设置失败: %v", err)
		}
		if err := db.UpsertSetting(ctx, "live.setting", "second", &bob.ID); err != nil {
			t.Fatalf("覆盖写设置失败: %v", err)
		}
		v, err := db.GetSetting(ctx, "live.setting")
		if err != nil {
			t.Fatal(err)
		}
		if v.Value != "second" {
			t.Fatalf("设置值 = %v, 期望 second", v.Value)
		}
		if v.UpdatedBy == nil || *v.UpdatedBy != bob.ID {
			t.Fatalf("更新人 id = %v, 期望 %d", v.UpdatedBy, bob.ID)
		}
		if v.UpdatedByName != "live-set-bob" {
			t.Fatalf("更新人用户名 = %q, 期望 live-set-bob", v.UpdatedByName)
		}
		// 值的类型要能往返：布尔 / 数字 / 数组。
		if err := db.UpsertSetting(ctx, "live.bool", true, nil); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertSetting(ctx, "live.num", 3600, nil); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertSetting(ctx, "live.list", []string{"a", "b"}, nil); err != nil {
			t.Fatal(err)
		}
		b, err := db.GetSetting(ctx, "live.bool")
		if err != nil {
			t.Fatal(err)
		}
		if b.Value != true {
			t.Fatalf("布尔设置 = %#v, 期望 true", b.Value)
		}
		n, err := db.GetSetting(ctx, "live.num")
		if err != nil {
			t.Fatal(err)
		}
		if num, ok := n.Value.(interface{ String() string }); !ok || num.String() != "3600" {
			t.Fatalf("数字设置 = %#v, 期望 json.Number(\"3600\")", n.Value)
		}
		l, err := db.GetSetting(ctx, "live.list")
		if err != nil {
			t.Fatal(err)
		}
		list, ok := l.Value.([]any)
		if !ok || len(list) != 2 {
			t.Fatalf("数组设置 = %#v, 期望 2 个元素", l.Value)
		}
	})

	t.Run("文件与内容", func(t *testing.T) {
		u, err := db.CreateUser(ctx, "live-file", "h", "local", "File", "", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		f := &domain.File{
			StorageKey: "live-key-1", Backend: "db", Filename: "live.txt",
			ContentType: "text/plain", SizeBytes: 5, ChecksumSHA256: "sum-1",
		}
		if err := db.CreateFile(ctx, f, &u.ID); err != nil {
			t.Fatalf("建文件失败: %v", err)
		}
		if f.ID <= 0 {
			t.Fatalf("文件的自增主键 = %d, 期望正数", f.ID)
		}
		// 键是内容寻址的：同一个键可以有多行文件，它们共享同一份字节。
		dup := &domain.File{
			StorageKey: "live-key-1", Backend: "db", Filename: "dup.txt",
			ContentType: "text/plain", ChecksumSHA256: "sum-1",
		}
		if err := db.CreateFile(ctx, dup, nil); err != nil {
			t.Fatalf("同键文件建失败: %v", err)
		}

		created, err := db.PutFileContent(ctx, "sum-1", []byte("hello"), nil)
		if err != nil {
			t.Fatalf("写内容失败: %v", err)
		}
		if !created {
			t.Fatalf("第一次写内容应当是新写入")
		}
		created, err = db.PutFileContent(ctx, "sum-1", []byte("hello"), nil)
		if err != nil {
			t.Fatalf("重复写内容失败: %v", err)
		}
		if created {
			t.Fatalf("同一份内容重复写不应当再存一份")
		}
		data, err := db.GetFileContent(ctx, "sum-1")
		if err != nil {
			t.Fatalf("读内容失败: %v", err)
		}
		if string(data) != "hello" {
			t.Fatalf("内容 = %q, 期望 hello", data)
		}
		got, err := db.FileByID(ctx, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.SizeBytes != 5 || got.ChecksumSHA256 != "sum-1" {
			t.Fatalf("元数据与登记不符: %+v", got)
		}
		if got.CreatedByName != "live-file" {
			t.Fatalf("创建人用户名 = %q, 期望 live-file", got.CreatedByName)
		}
		if got.CreatedBy == nil || *got.CreatedBy != u.ID {
			t.Fatalf("创建人 id = %v, 期望 %d", got.CreatedBy, u.ID)
		}
	})

	t.Run("唯一冲突与外键冲突", func(t *testing.T) {
		u, err := db.CreateUser(ctx, "live-dup", "h", "local", "Dup", "", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		if _, err := db.CreateUser(ctx, "live-dup", "h", "local", "Dup", "", nil); !IsDuplicate(err) {
			t.Fatalf("重名应当返回可识别的重复错误，实际 %v", err)
		}

		// 外键冲突不是重复：令牌名带 "duplicate entry"，纯文本匹配会误判。
		tok := &domain.UserToken{UserID: u.ID + 100000, Name: "duplicate entry", TokenHash: "live-fk-hash", TokenPrefix: "lc_k", Scope: domain.TokenScopeReadWrite}
		err = db.CreateUserToken(ctx, tok, nil)
		if err == nil {
			t.Fatal("给不存在的用户建令牌应当报外键错误")
		}
		if !strings.Contains(err.Error(), "duplicate entry") {
			t.Fatalf("这条用例要带上用户可控的文本，实际错误 = %v", err)
		}
		if IsDuplicate(err) {
			t.Fatalf("外键冲突不该被认成重复错误，实际错误 = %v", err)
		}
		t.Logf("%s 上外键冲突的错误原文 = %v", driver, err)
	})

	t.Run("存储迁移读写", func(t *testing.T) {
		u, err := db.CreateUser(ctx, "live-mig", "h", "local", "Mig", "", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		f := &domain.File{
			StorageKey: "live-mig-key", Backend: "db", Filename: "mig.txt",
			ContentType: "text/plain", ChecksumSHA256: "sum-m",
		}
		if err := db.CreateFile(ctx, f, &u.ID); err != nil {
			t.Fatalf("建文件失败: %v", err)
		}

		run, err := db.CreateStorageMigrationRun(ctx, "local", "db", 1, nil)
		if err != nil {
			t.Fatalf("建存储迁移记录失败: %v", err)
		}
		if run.ID <= 0 || run.Status != "running" {
			t.Fatalf("存储迁移记录 = %+v, 期望 running 且有 id", run)
		}

		staging := &domain.MigrationStaging{
			FileID: f.ID, RunID: run.ID, NewStorageKey: "live-mig-key-new", ChecksumSHA256: "sum-m", MigratedAt: 100,
		}
		if err := db.PutMigrationStaging(ctx, staging, nil); err != nil {
			t.Fatalf("写迁移暂存失败: %v", err)
		}
		// 同一个 file_id 再写一次 = 覆盖（upsert）。
		staging.NewStorageKey = "live-mig-key-new-2"
		if err := db.PutMigrationStaging(ctx, staging, nil); err != nil {
			t.Fatalf("覆盖写迁移暂存失败: %v", err)
		}
		staged, err := db.ListStagedFiles(ctx, run.ID)
		if err != nil {
			t.Fatalf("列迁移暂存失败: %v", err)
		}
		if len(staged) != 1 || staged[0].NewStorageKey != "live-mig-key-new-2" {
			t.Fatalf("暂存 = %+v, 期望 1 行且是新键", staged)
		}
		if staged[0].FileID != f.ID || staged[0].RunID != run.ID || staged[0].MigratedAt != 100 {
			t.Fatalf("暂存行的字段不对: %+v", staged[0])
		}

		if err := db.FinishStorageMigrationRun(ctx, run.ID+100000, 1, 0, nil); err != ErrNotFound {
			t.Fatalf("结束不存在的迁移应当返回 ErrNotFound，实际 %v", err)
		}
		if err := db.FailStorageMigrationRun(ctx, run.ID+100000, 1, "原因", nil); err != ErrNotFound {
			t.Fatalf("标记不存在的迁移失败应当返回 ErrNotFound，实际 %v", err)
		}

		if err := db.FinishStorageMigrationRun(ctx, run.ID, 1, 0, nil); err != nil {
			t.Fatalf("结束存储迁移失败: %v", err)
		}
		var status string
		var migrated, failed int
		var finished sql.NullInt64
		if err := db.QueryRow(ctx, `SELECT status, migrated_files, failed_files, finished_at
			FROM storage_migration_runs WHERE id = ?`, run.ID).
			Scan(&status, &migrated, &failed, &finished); err != nil {
			t.Fatalf("读存储迁移记录失败: %v", err)
		}
		if status != "done" || migrated != 1 || failed != 0 || !finished.Valid {
			t.Fatalf("存储迁移记录 = status %q migrated %d failed %d finished %v", status, migrated, failed, finished)
		}

		run2, err := db.CreateStorageMigrationRun(ctx, "local", "s3", 2, nil)
		if err != nil {
			t.Fatalf("建存储迁移记录失败: %v", err)
		}
		if err := db.FailStorageMigrationRun(ctx, run2.ID, 2, "目标后端不可写", nil); err != nil {
			t.Fatalf("标记存储迁移失败: %v", err)
		}
		var reason string
		if err := db.QueryRow(ctx, `SELECT status, error, finished_at FROM storage_migration_runs WHERE id = ?`, run2.ID).
			Scan(&status, &reason, &finished); err != nil {
			t.Fatalf("读存储迁移记录失败: %v", err)
		}
		if status != "failed" || reason != "目标后端不可写" || !finished.Valid {
			t.Fatalf("存储迁移记录 = status %q error %q finished %v", status, reason, finished)
		}

		if err := db.ClearMigrationStaging(ctx, run.ID); err != nil {
			t.Fatalf("清迁移暂存失败: %v", err)
		}
		staged, err = db.ListStagedFiles(ctx, run.ID)
		if err != nil {
			t.Fatalf("列迁移暂存失败: %v", err)
		}
		if len(staged) != 0 {
			t.Fatalf("清完后的暂存 = %+v, 期望空", staged)
		}

		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatalf("开启事务失败: %v", err)
		}
		if err := tx.MigrateFileBackend(ctx, f.ID, "db", "live-mig-key-final", nil); err != nil {
			t.Fatalf("迁移文件后端失败: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("提交事务失败: %v", err)
		}
		got, err := db.FileByID(ctx, f.ID)
		if err != nil {
			t.Fatalf("读文件失败: %v", err)
		}
		if got.Backend != "db" || got.StorageKey != "live-mig-key-final" {
			t.Fatalf("迁移后的文件 = backend %q storage_key %q", got.Backend, got.StorageKey)
		}
	})

	t.Run("删用户级联", func(t *testing.T) {
		u, err := db.CreateUser(ctx, "live-del", "h", "local", "Del", "", nil)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		admin, err := db.RoleByKey(ctx, "admin")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.SetUserRoles(ctx, u.ID, []int64{admin.ID}, nil); err != nil {
			t.Fatal(err)
		}
		tok := &domain.UserToken{UserID: u.ID, Name: "live", TokenHash: "live-del-hash", TokenPrefix: "lc_x", Scope: domain.TokenScopeReadWrite}
		if err := db.CreateUserToken(ctx, tok, nil); err != nil {
			t.Fatal(err)
		}
		f := &domain.File{
			StorageKey: "live-del-key", Backend: "db", Filename: "del.txt",
			ContentType: "text/plain", ChecksumSHA256: "sum-d",
		}
		if err := db.CreateFile(ctx, f, &u.ID); err != nil {
			t.Fatal(err)
		}

		if err := db.DeleteUser(ctx, u.ID); err != nil {
			t.Fatalf("删用户失败: %v", err)
		}
		if _, err := db.UserByID(ctx, u.ID); err != ErrNotFound {
			t.Fatalf("删掉的用户应当查不到，实际 %v", err)
		}
		keys, err := db.UserRoleKeys(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 0 {
			t.Fatalf("删用户后角色关联还在: %v", keys)
		}
		toks, err := db.ListUserTokens(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(toks) != 0 {
			t.Fatalf("删用户后令牌还在: %d 个", len(toks))
		}
		// 创建人被删后文件保留，但 created_by 置 NULL。
		got, err := db.FileByID(ctx, f.ID)
		if err != nil {
			t.Fatalf("文件应当保留: %v", err)
		}
		if got.CreatedBy != nil || got.CreatedByName != "" {
			t.Fatalf("删用户后文件的创建人 = %v / %q, 期望 nil / 空串", got.CreatedBy, got.CreatedByName)
		}
	})
}
