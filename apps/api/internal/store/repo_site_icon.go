package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 站点图标行的固定主键：表里只存当前图标，换图标即覆盖这一行。
const SiteIconID int64 = 1

func (d *DB) PutSiteIcon(ctx context.Context, fileID int64, actorID *int64) error {
	now := Now()
	_, err := d.Exec(ctx, siteIconUpsertSQL(d.Dialect()),
		SiteIconID, fileID, now, nullInt64(actorID), now, nullInt64(actorID))
	if err != nil {
		return fmt.Errorf("写站点图标: %w", err)
	}
	return nil
}

// 读站点图标指向的文件 id；无行表示还没上传过（用内置默认图标）。
func (d *DB) GetSiteIcon(ctx context.Context) (fileID int64, err error) {
	row := d.QueryRow(ctx, `SELECT file_id FROM site_icon WHERE id = ?`, SiteIconID)
	if err := row.Scan(&fileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("读站点图标: %w", err)
	}
	return fileID, nil
}

func (d *DB) DeleteSiteIcon(ctx context.Context) error {
	res, err := d.Exec(ctx, `DELETE FROM site_icon WHERE id = ?`, SiteIconID)
	if err != nil {
		return fmt.Errorf("删站点图标: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删站点图标: 取影响行数: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// 写入/覆盖站点图标的 SQL；created_* 只在插入时写。
func siteIconUpsertSQL(d Dialect) string {
	return d.UpsertOverwrite("site_icon", "id",
		[]string{"id", "file_id", "created_at", "created_by", "updated_at", "updated_by"},
		[]string{"file_id", "updated_at", "updated_by"},
		Placeholders(6))
}
