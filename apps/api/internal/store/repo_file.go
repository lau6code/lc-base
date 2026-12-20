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

// 回填上传后的真实大小与摘要；不填的话迁移工具会拿空摘要比对而误判源数据损坏。
func (d *DB) UpdateFileMeta(ctx context.Context, id int64, sizeBytes int64, checksumSHA256 string, actorID *int64) error {
	res, err := d.Exec(ctx,
		`UPDATE files SET size_bytes = ?, checksum_sha256 = ?, updated_at = ?, updated_by = ? WHERE id = ?`,
		sizeBytes, checksumSHA256, Now(), nullInt64(actorID), id)
	if err != nil {
		return fmt.Errorf("更新文件 %d 的元数据: %w", id, err)
	}
	return checkUpdated(ctx, d, res, "files", id)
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

// 按对象键查文件（db 后端用它把 storage_key 换算成 file_id）。
func (d *DB) FileByStorageKey(ctx context.Context, key string) (*domain.File, error) {
	row := d.QueryRow(ctx, `SELECT `+fileColumns+fileFrom+` WHERE f.storage_key = ?`, key)
	f, err := scanFile(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按 storage_key 查文件 %q: %w", key, err)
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

// 删文件元数据并清理内容与迁移暂存。显式清单是不依赖外键配置的兜底，
// 须覆盖所有引用 files(id) 的表；暂存不清会让 ListStagedFiles 返回已删文件。
func (d *DB) DeleteFile(ctx context.Context, id int64) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	for _, c := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM file_contents WHERE file_id = ?`, []any{id}},
		{`DELETE FROM file_migration_staging WHERE file_id = ?`, []any{id}},
		{`UPDATE users SET avatar_file_id = NULL WHERE avatar_file_id = ?`, []any{id}},
		{`DELETE FROM site_icon WHERE file_id = ?`, []any{id}},
	} {
		if _, err := tx.Exec(ctx, c.sql, c.args...); err != nil {
			return rollbackTx(tx, fmt.Errorf("删文件 %d 的关联数据: %w", id, err))
		}
	}
	res, err := tx.Exec(ctx, `DELETE FROM files WHERE id = ?`, id)
	if err != nil {
		return rollbackTx(tx, fmt.Errorf("删文件 %d: %w", id, err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return rollbackTx(tx, fmt.Errorf("删文件 %d: 取影响行数: %w", id, err))
	}
	if n == 0 {
		return rollbackTx(tx, ErrNotFound)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

// file_contents 写入/覆盖 SQL；两个 Put 共用，避免列清单漂移。
func fileContentUpsertSQL(d Dialect) string {
	return d.UpsertOverwrite("file_contents", "file_id",
		[]string{"file_id", "data", "checksum_sha256", "created_at", "created_by", "updated_at", "updated_by"},
		[]string{"data", "checksum_sha256", "updated_at", "updated_by"},
		Placeholders(7))
}

// 写入数据库后端字节；内容与元数据须同事务，否则 size_bytes 会不一致。
func (d *DB) PutFileContent(ctx context.Context, fileID int64, data []byte, checksum string, actorID *int64) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	now := Now()
	if _, err := tx.Exec(ctx, fileContentUpsertSQL(tx.Dialect), fileID, data, checksum, now, nullInt64(actorID), now, nullInt64(actorID)); err != nil {
		return rollbackTx(tx, fmt.Errorf("写文件 %d 的内容: %w", fileID, err))
	}
	if _, err := tx.Exec(ctx,
		`UPDATE files SET size_bytes = ?, checksum_sha256 = ?, updated_at = ?, updated_by = ? WHERE id = ?`,
		int64(len(data)), checksum, now, nullInt64(actorID), fileID); err != nil {
		return rollbackTx(tx, fmt.Errorf("更新文件 %d 的元数据: %w", fileID, err))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}
	return nil
}

// 只写字节不动 files 行（迁移阶段 1 要求失败时 files 表不变）；单条 upsert 原子，无需事务。
func (d *DB) PutFileContentOnly(ctx context.Context, fileID int64, data []byte, checksum string, actorID *int64) error {
	now := Now()
	if _, err := d.Exec(ctx, fileContentUpsertSQL(d.Dialect()), fileID, data, checksum, now, nullInt64(actorID), now, nullInt64(actorID)); err != nil {
		return fmt.Errorf("写文件 %d 的内容: %w", fileID, err)
	}
	return nil
}

func (d *DB) GetFileContent(ctx context.Context, fileID int64) ([]byte, error) {
	var data []byte
	err := d.QueryRow(ctx, `SELECT data FROM file_contents WHERE file_id = ?`, fileID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读文件 %d 的内容: %w", fileID, err)
	}
	return data, nil
}

func (d *DB) DeleteFileContent(ctx context.Context, fileID int64) error {
	res, err := d.Exec(ctx, `DELETE FROM file_contents WHERE file_id = ?`, fileID)
	if err != nil {
		return fmt.Errorf("删文件 %d 的内容: %w", fileID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删文件 %d 的内容: 取影响行数: %w", fileID, err)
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
	case "local", "db", "s3":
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
