package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

func (d *DB) GetSetting(ctx context.Context, key string) (*domain.Setting, error) {
	q := `SELECT ` + settingSelectColumns(d.Dialect()) + settingFrom + ` WHERE s.` +
		d.Dialect().QuoteIdent("key") + ` = ?`
	row := d.QueryRow(ctx, q, key)
	s, err := scanSetting(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读设置 %q: %w", key, err)
	}
	return s, nil
}

func (d *DB) ListSettings(ctx context.Context) ([]domain.Setting, error) {
	q := `SELECT ` + settingSelectColumns(d.Dialect()) + settingFrom + ` ORDER BY s.` +
		d.Dialect().QuoteIdent("key")
	rows, err := d.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("列设置: %w", err)
	}
	defer rows.Close()

	out := []domain.Setting{}
	for rows.Next() {
		s, err := scanSetting(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("读设置: %w", err)
		}
		out = append(out, *s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历设置: %w", err)
	}
	return out, nil
}

// 覆盖写设置；必须走方言 upsert，普通 INSERT 撞主键会报错。
func (d *DB) UpsertSetting(ctx context.Context, key string, value any, actorID *int64) error {
	raw, err := encodeSettingValue(value)
	if err != nil {
		return err
	}
	now := Now()
	if _, err := d.Exec(ctx, settingUpsertSQL(d.Dialect()), key, raw, now, nullInt64(actorID), now, nullInt64(actorID)); err != nil {
		return fmt.Errorf("写设置 %q: %w", key, err)
	}
	return nil
}

func (d *DB) DeleteSetting(ctx context.Context, key string) error {
	res, err := d.Exec(ctx, `DELETE FROM system_settings WHERE `+d.Dialect().QuoteIdent("key")+` = ?`, key)
	if err != nil {
		return fmt.Errorf("删设置 %q: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删设置 %q: 取影响行数: %w", key, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (t *Tx) UpsertSetting(ctx context.Context, key string, value any, actorID *int64) error {
	raw, err := encodeSettingValue(value)
	if err != nil {
		return err
	}
	now := Now()
	if _, err := t.Exec(ctx, settingUpsertSQL(t.Dialect), key, raw, now, nullInt64(actorID), now, nullInt64(actorID)); err != nil {
		return fmt.Errorf("写设置 %q: %w", key, err)
	}
	return nil
}

func (t *Tx) DeleteSetting(ctx context.Context, key string) error {
	res, err := t.Exec(ctx, `DELETE FROM system_settings WHERE `+t.Dialect.QuoteIdent("key")+` = ?`, key)
	if err != nil {
		return fmt.Errorf("删设置 %q: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("删设置 %q: 取影响行数: %w", key, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// system_settings 读取列；`key` / `value` 在 mysql 是保留字，须加引号。
func settingSelectColumns(d Dialect) string {
	return "s." + d.QuoteIdent("key") + ", s." + d.QuoteIdent("value") +
		", s.created_at, s.updated_at, " + actorColumns("s")
}

var settingFrom = " FROM system_settings s" + actorFrom("s")

// 写入/覆盖一条设置的 SQL。
func settingUpsertSQL(d Dialect) string {
	insertCols := []string{d.QuoteIdent("key"), d.QuoteIdent("value"),
		"created_at", "created_by", "updated_at", "updated_by"}
	setCols := []string{d.QuoteIdent("value"), "updated_at", "updated_by"}
	return d.UpsertOverwrite("system_settings", d.QuoteIdent("key"), insertCols, setCols, Placeholders(len(insertCols)))
}

func encodeSettingValue(value any) (string, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("编码设置值: %w", err)
	}
	return string(b), nil
}

// 把 JSON 文本解回 Go 值；数字解成 json.Number，避免 float64 丢精度。
func decodeSettingValue(raw string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("解码设置值 %q: %w", raw, err)
	}
	return out, nil
}

func scanSetting(scan func(dest ...any) error) (*domain.Setting, error) {
	var s domain.Setting
	var raw string
	var actors actorScan
	if err := scan(append([]any{&s.Key, &raw, &s.CreatedAt, &s.UpdatedAt}, actors.dest()...)...); err != nil {
		return nil, err
	}
	v, err := decodeSettingValue(raw)
	if err != nil {
		return nil, err
	}
	s.Value = v
	actors.apply(&s.CreatedBy, &s.CreatedByName, &s.UpdatedBy, &s.UpdatedByName)
	return &s, nil
}
