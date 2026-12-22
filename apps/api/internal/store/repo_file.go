package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

// files 表读取列，顺序须与 scanFile 一致。
var fileColumns = "f.id, f.storage_key, f.backend, f.filename, f.content_type, " +
	"f.size_bytes, f.checksum_sha256, f.created_at, f.updated_at, " + actorColumns("f")

// backendDB 是把字节存在数据库里的后端名，它的字节是 file_contents 的一行。
const backendDB = "db"

var fileFrom = " FROM files f" + actorFrom("f")

// 建文件元数据行。
func (d *DB) CreateFile(ctx context.Context, f *domain.File, actorID *int64) error {
	if err := validFileBackend(f.Backend); err != nil {
		return err
	}
	now := Now()
	id, err := d.insertAndGetID(ctx, `INSERT INTO files
		(storage_key, backend, filename, content_type, size_bytes, checksum_sha256, created_at, updated_at, created_by, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.StorageKey, f.Backend, f.Filename, f.ContentType, f.SizeBytes, f.ChecksumSHA256,
		now, now, nullInt64(actorID), nullInt64(actorID))
	if err != nil {
		return fmt.Errorf("建文件 %q: %w", f.StorageKey, err)
	}
	f.ID = id
	f.CreatedAt = now
	f.UpdatedAt = now
	f.CreatedBy = actorID
	f.UpdatedBy = actorID
	return nil
}

func (d *DB) FileByID(ctx context.Context, id int64) (*domain.File, error) {
	row := d.QueryRow(ctx, `SELECT `+fileColumns+fileFrom+` WHERE f.id = ?`, id)
	f, err := scanFile(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按 id 查文件 %d: %w", id, err)
	}
	return f, nil
}

func (d *DB) ListFiles(ctx context.Context, page, pageSize int, createdBy *int64) ([]domain.File, int, error) {
	if err := checkPagination(page, pageSize); err != nil {
		return nil, 0, err
	}
	where := ""
	args := []any{}
	if createdBy != nil {
		where = " WHERE f.created_by = ?"
		args = append(args, *createdBy)
	}

	var total int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM files f`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("统计文件数: %w", err)
	}

	q := `SELECT ` + fileColumns + fileFrom + where + ` ORDER BY f.id LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("列文件: %w", err)
	}
	defer rows.Close()

	out := []domain.File{}
	for rows.Next() {
		f, err := scanFile(rows.Scan)
		if err != nil {
			return nil, 0, fmt.Errorf("读文件: %w", err)
		}
		out = append(out, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("遍历文件: %w", err)
	}
	return out, total, nil
}

// 删文件元数据，并按引用数决定这份字节还要不要留。
// 引用数在同一个事务里数：并发删两个共享同一份字节的文件行时，要么有一边数到归零把字节删掉，
// 要么两边都数到对方——那份字节没有文件行引用了，清理孤儿对象能回收。
// db 后端的字节是 file_contents 那一行，跟文件行同事务删掉；local/s3 的字节事务提交后由调用方删。
func (d *DB) DeleteFile(ctx context.Context, id int64) (releaseBytes bool, err error) {
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("开启事务: %w", err)
	}
	// 后端决定字节归谁、引用数按哪个键数。
	var backend, storageKey, checksum string
	err = tx.QueryRow(ctx, `SELECT backend, storage_key, checksum_sha256 FROM files WHERE id = ?`, id).
		Scan(&backend, &storageKey, &checksum)
	if errors.Is(err, sql.ErrNoRows) {
		return false, rollbackTx(tx, ErrNotFound)
	}
	if err != nil {
		return false, rollbackTx(tx, fmt.Errorf("取文件 %d 的后端与键: %w", id, err))
	}
	for _, c := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM file_migration_staging WHERE file_id = ?`, []any{id}},
		{`UPDATE users SET avatar_file_id = NULL WHERE avatar_file_id = ?`, []any{id}},
		{`DELETE FROM site_icon WHERE file_id = ?`, []any{id}},
	} {
		if _, err := tx.Exec(ctx, c.sql, c.args...); err != nil {
			return false, rollbackTx(tx, fmt.Errorf("删文件 %d 的关联数据: %w", id, err))
		}
	}
	res, err := tx.Exec(ctx, `DELETE FROM files WHERE id = ?`, id)
	if err != nil {
		return false, rollbackTx(tx, fmt.Errorf("删文件 %d: %w", id, err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, rollbackTx(tx, fmt.Errorf("删文件 %d: 取影响行数: %w", id, err))
	}
	if n == 0 {
		return false, rollbackTx(tx, ErrNotFound)
	}
	refs, err := countFileRefs(ctx, tx, backend, storageKey, checksum)
	if err != nil {
		return false, rollbackTx(tx, err)
	}
	if refs == 0 {
		if backend == backendDB {
			if _, err := tx.Exec(ctx, `DELETE FROM file_contents WHERE checksum_sha256 = ?`, checksum); err != nil {
				return false, rollbackTx(tx, fmt.Errorf("删内容 %s: %w", checksum, err))
			}
		} else {
			releaseBytes = true
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("提交事务: %w", err)
	}
	return releaseBytes, nil
}

// 还有几个文件行指着这份字节。db 后端按内容摘要算（字节就是按摘要存的），
// 别的后端按 (后端, 键) 算——同名键在不同后端不是同一个对象。
func countFileRefs(ctx context.Context, tx *Tx, backend, storageKey, checksum string) (int, error) {
	query := `SELECT COUNT(*) FROM files WHERE backend = ? AND storage_key = ?`
	args := []any{backend, storageKey}
	if backend == backendDB {
		query = `SELECT COUNT(*) FROM files WHERE backend = ? AND checksum_sha256 = ?`
		args = []any{backend, checksum}
	}
	var n int
	if err := tx.QueryRow(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("统计文件 %q 的字节引用: %w", storageKey, err)
	}
	return n, nil
}

// 写入数据库后端的字节；同一份内容只存一份。
// 返回 false 表示这份字节此前已经在库里，本次没有重复写。
func (d *DB) PutFileContent(ctx context.Context, checksum string, data []byte, actorID *int64) (bool, error) {
	now := Now()
	_, err := d.Exec(ctx,
		`INSERT INTO file_contents
		(checksum_sha256, data, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?)`,
		checksum, data, now, nullInt64(actorID), now, nullInt64(actorID))
	if err != nil {
		if IsDuplicate(err) {
			return false, nil
		}
		return false, fmt.Errorf("写内容 %s: %w", checksum, err)
	}
	return true, nil
}

func (d *DB) GetFileContent(ctx context.Context, checksum string) ([]byte, error) {
	var data []byte
	err := d.QueryRow(ctx, `SELECT data FROM file_contents WHERE checksum_sha256 = ?`, checksum).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读内容 %s: %w", checksum, err)
	}
	return data, nil
}

func (d *DB) FileContentSize(ctx context.Context, checksum string) (int64, error) {
	var size int64
	err := d.QueryRow(ctx, `SELECT LENGTH(data) FROM file_contents WHERE checksum_sha256 = ?`, checksum).Scan(&size)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("取内容 %s 的大小: %w", checksum, err)
	}
	return size, nil
}

func (d *DB) ListFileContents(ctx context.Context) ([]string, error) {
	rows, err := d.Query(ctx, `SELECT checksum_sha256 FROM file_contents ORDER BY checksum_sha256`)
	if err != nil {
		return nil, fmt.Errorf("列内容摘要: %w", err)
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var checksum string
		if err := rows.Scan(&checksum); err != nil {
			return nil, fmt.Errorf("读内容摘要: %w", err)
		}
		out = append(out, checksum)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历内容摘要: %w", err)
	}
	return out, nil
}

func (d *DB) DeleteFileContent(ctx context.Context, checksum string) error {
	res, err := d.Exec(ctx, `DELETE FROM file_contents WHERE checksum_sha256 = ?`, checksum)
	if err != nil {
		return fmt.Errorf("删内容 %s: %w", checksum, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删内容 %s: 取影响行数: %w", checksum, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) CountFiles(ctx context.Context) (int, error) {
	var n int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM files`).Scan(&n); err != nil {
		return 0, fmt.Errorf("统计文件数: %w", err)
	}
	return n, nil
}

func (t *Tx) MigrateFileBackend(ctx context.Context, fileID int64, backend, storageKey string, actorID *int64) error {
	if err := validFileBackend(backend); err != nil {
		return err
	}
	res, err := t.Exec(ctx,
		`UPDATE files SET backend = ?, storage_key = ?, updated_at = ?, updated_by = ? WHERE id = ?`,
		backend, storageKey, Now(), nullInt64(actorID), fileID)
	if err != nil {
		return fmt.Errorf("迁移文件 %d 的后端: %w", fileID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("迁移文件 %d 的后端: 取影响行数: %w", fileID, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) CreateStorageMigrationRun(ctx context.Context, fromDriver, toDriver string, totalFiles int, actorID *int64) (*domain.StorageMigrationRun, error) {
	if fromDriver == "" || toDriver == "" {
		return nil, fmt.Errorf("%w: 迁移的源后端与目标后端都不能为空", ErrInvalidValue)
	}
	now := Now()
	id, err := d.insertAndGetID(ctx, `INSERT INTO storage_migration_runs
		(from_driver, to_driver, status, total_files, migrated_files, failed_files, error, created_at, updated_at, finished_at, created_by, updated_by)
		VALUES (?, ?, ?, ?, 0, 0, ?, ?, ?, NULL, ?, ?)`,
		fromDriver, toDriver, "running", totalFiles, "", now, now, nullInt64(actorID), nullInt64(actorID))
	if err != nil {
		return nil, fmt.Errorf("建存储迁移记录: %w", err)
	}
	return &domain.StorageMigrationRun{
		ID: id, FromDriver: fromDriver, ToDriver: toDriver, Status: "running",
		TotalFiles: totalFiles, CreatedAt: now, UpdatedAt: now,
		CreatedBy: actorID, UpdatedBy: actorID,
	}, nil
}

func (d *DB) FinishStorageMigrationRun(ctx context.Context, id int64, migratedFiles, failedFiles int, actorID *int64) error {
	now := Now()
	res, err := d.Exec(ctx, `UPDATE storage_migration_runs
		SET status = ?, migrated_files = ?, failed_files = ?, updated_at = ?, finished_at = ?, updated_by = ?
		WHERE id = ?`,
		"done", migratedFiles, failedFiles, now, now, nullInt64(actorID), id)
	if err != nil {
		return fmt.Errorf("结束存储迁移 %d: %w", id, err)
	}
	return checkUpdated(ctx, d, res, "storage_migration_runs", id)
}

func (d *DB) FailStorageMigrationRun(ctx context.Context, id int64, failedFiles int, reason string, actorID *int64) error {
	now := Now()
	res, err := d.Exec(ctx, `UPDATE storage_migration_runs
		SET status = ?, failed_files = ?, error = ?, updated_at = ?, finished_at = ?, updated_by = ?
		WHERE id = ?`,
		"failed", failedFiles, reason, now, now, nullInt64(actorID), id)
	if err != nil {
		return fmt.Errorf("标记存储迁移 %d 失败: %w", id, err)
	}
	return checkUpdated(ctx, d, res, "storage_migration_runs", id)
}

func (d *DB) ListStagedFiles(ctx context.Context, runID int64) ([]domain.MigrationStaging, error) {
	rows, err := d.Query(ctx, `SELECT s.file_id, s.run_id, s.new_storage_key, s.checksum_sha256, s.migrated_at,
		s.created_at, s.updated_at, `+actorColumns("s")+`
		FROM file_migration_staging s`+actorFrom("s")+` WHERE s.run_id = ? ORDER BY s.file_id`, runID)
	if err != nil {
		return nil, fmt.Errorf("列存储迁移 %d 的暂存: %w", runID, err)
	}
	defer rows.Close()

	out := []domain.MigrationStaging{}
	for rows.Next() {
		var st domain.MigrationStaging
		var actors actorScan
		if err := rows.Scan(append([]any{&st.FileID, &st.RunID, &st.NewStorageKey, &st.ChecksumSHA256,
			&st.MigratedAt, &st.CreatedAt, &st.UpdatedAt}, actors.dest()...)...); err != nil {
			return nil, fmt.Errorf("读存储迁移 %d 的暂存: %w", runID, err)
		}
		actors.apply(&st.CreatedBy, &st.CreatedByName, &st.UpdatedBy, &st.UpdatedByName)
		out = append(out, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历存储迁移 %d 的暂存: %w", runID, err)
	}
	return out, nil
}

func (d *DB) PutMigrationStaging(ctx context.Context, s *domain.MigrationStaging, actorID *int64) error {
	upsert := d.Dialect().UpsertOverwrite("file_migration_staging", "file_id",
		[]string{"file_id", "run_id", "new_storage_key", "checksum_sha256", "migrated_at",
			"created_at", "created_by", "updated_at", "updated_by"},
		[]string{"run_id", "new_storage_key", "checksum_sha256", "migrated_at", "updated_at", "updated_by"},
		Placeholders(9))
	now := Now()
	if _, err := d.Exec(ctx, upsert, s.FileID, s.RunID, s.NewStorageKey, s.ChecksumSHA256, s.MigratedAt,
		now, nullInt64(actorID), now, nullInt64(actorID)); err != nil {
		return fmt.Errorf("写文件 %d 的迁移暂存: %w", s.FileID, err)
	}
	return nil
}

func (d *DB) ClearMigrationStaging(ctx context.Context, runID int64) error {
	if _, err := d.Exec(ctx, `DELETE FROM file_migration_staging WHERE run_id = ?`, runID); err != nil {
		return fmt.Errorf("清存储迁移 %d 的暂存: %w", runID, err)
	}
	return nil
}

// 校验文件后端取值；mysql 5.7 只解析 CHECK 约束不执行，须在此拦住。
func validFileBackend(backend string) error {
	switch backend {
	case "local", backendDB, "s3":
		return nil
	}
	return fmt.Errorf("%w: 文件后端只能是 local / db / s3，收到 %q", ErrInvalidValue, backend)
}

func scanFile(scan func(dest ...any) error) (*domain.File, error) {
	var f domain.File
	var actors actorScan
	if err := scan(append([]any{&f.ID, &f.StorageKey, &f.Backend, &f.Filename, &f.ContentType,
		&f.SizeBytes, &f.ChecksumSHA256, &f.CreatedAt, &f.UpdatedAt}, actors.dest()...)...); err != nil {
		return nil, err
	}
	actors.apply(&f.CreatedBy, &f.CreatedByName, &f.UpdatedBy, &f.UpdatedByName)
	return &f, nil
}
