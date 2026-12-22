// Package datacopy 把运行中实例的数据复制到另一个目标：数据库整表复制、存储对象复制。
// 复制只往目标写，源（生效实例）一个字都不改。
package datacopy

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// 一张要复制的表。
type tableSpec struct {
	name string
	// upsert 的冲突目标：目标库里已有的同一行按它认。
	conflictCols []string
	// 定位一行的列（回填推迟的外键列时用）。
	primaryKey []string
	// 指向"后面才复制"的表的可空外键列：插入时先写 NULL，全部表复制完后按 primaryKey 回填。
	deferredFK []string
	// postgres 自增列名（显式插入后要重置序列，否则后续插入撞主键）。
	serialID string
	// 统计「表里有多少数据行」时排除内置行（roles 的 admin/user 由建表脚本自带，
	// 空库也有，算成数据会让每次迁移都要求确认）。
	excludeBuiltin bool
}

// 复制顺序：父表在前、子表在后；只有 users.avatar_file_id 指向后复制的 files，需要推迟回填。
var copyTables = []tableSpec{
	{name: "users", conflictCols: []string{"id"}, primaryKey: []string{"id"}, deferredFK: []string{"avatar_file_id"}, serialID: "id"},
	{name: "roles", conflictCols: []string{"key"}, primaryKey: []string{"id"}, serialID: "id",
		excludeBuiltin: true},
	{name: "user_roles", conflictCols: []string{"user_id", "role_id"}, primaryKey: []string{"user_id", "role_id"}},
	{name: "user_tokens", conflictCols: []string{"id"}, primaryKey: []string{"id"}, serialID: "id"},
	{name: "system_settings", conflictCols: []string{"key"}, primaryKey: []string{"key"}},
	{name: "files", conflictCols: []string{"id"}, primaryKey: []string{"id"}, serialID: "id"},
	{name: "file_contents", conflictCols: []string{"checksum_sha256"}, primaryKey: []string{"checksum_sha256"}},
	{name: "site_icon", conflictCols: []string{"id"}, primaryKey: []string{"id"}},
	{name: "operation_audits", conflictCols: []string{"id"}, primaryKey: []string{"id"}, serialID: "id"},
	{name: "storage_migration_runs", conflictCols: []string{"id"}, primaryKey: []string{"id"}, serialID: "id"},
	{name: "file_migration_staging", conflictCols: []string{"file_id"}, primaryKey: []string{"file_id"}},
	{name: "ops_metric_samples", conflictCols: []string{"id"}, primaryKey: []string{"id"}, serialID: "id"},
}

type TableCopy struct {
	Table string `json:"table"`
	Rows  int    `json:"rows"`
}

type DatabaseResult struct {
	Tables    []TableCopy `json:"tables"`
	TotalRows int         `json:"total_rows"`
}

// 把源库业务表整表复制到目标库：批量插入或更新，已有行按冲突目标覆盖，源库没有的行保持不动。
func CopyDatabase(ctx context.Context, src, dst *store.DB) (*DatabaseResult, error) {
	if src == nil || dst == nil {
		return nil, fmt.Errorf("整库复制缺少数据库句柄")
	}
	readSide, err := sourceOf(src)
	if err != nil {
		return nil, err
	}
	writeSide, err := targetOf(dst)
	if err != nil {
		return nil, err
	}
	result := &DatabaseResult{Tables: []TableCopy{}}
	for _, spec := range copyTables {
		rows, err := copyTable(ctx, src, dst, readSide, writeSide, spec)
		if err != nil {
			return nil, fmt.Errorf("复制表 %s: %w", spec.name, err)
		}
		result.Tables = append(result.Tables, TableCopy{Table: spec.name, Rows: rows})
		result.TotalRows += rows
	}
	// 推迟的外键列等所有表都在了再回填。
	for _, spec := range copyTables {
		if len(spec.deferredFK) == 0 {
			continue
		}
		if err := restoreDeferredColumns(ctx, src, dst, readSide, writeSide, spec); err != nil {
			return nil, fmt.Errorf("回填表 %s 的外键列: %w", spec.name, err)
		}
	}
	if err := writeSide.resetSerialSequences(ctx, dst); err != nil {
		return nil, err
	}
	return result, nil
}

func copyTable(
	ctx context.Context, src, dst *store.DB,
	readSide sourceDialect, writeSide targetDialect, spec tableSpec,
) (int, error) {
	types, err := writeSide.columnTypes(ctx, dst, spec.name)
	if err != nil {
		return 0, err
	}
	rows, err := src.Query(ctx, readSide.selectAll(spec))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	sourceCols, err := rows.Columns()
	if err != nil {
		return 0, err
	}

	// 只写目标表真有的列：源表比目标旧时多出来的列直接不写。
	insertCols := make([]string, 0, len(sourceCols))
	for _, c := range sourceCols {
		if _, ok := types[c]; ok {
			insertCols = append(insertCols, c)
		}
	}
	if len(insertCols) == 0 {
		return 0, nil
	}
	deferred := map[string]bool{}
	for _, c := range spec.deferredFK {
		deferred[c] = true
	}

	batchLimit := writeSide.batchRows(len(insertCols))
	batch := make([][]any, 0, batchLimit)
	copied := 0

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := execUpsertBatch(ctx, dst, writeSide, spec, insertCols, batch); err != nil {
			return err
		}
		copied += len(batch)
		batch = batch[:0]
		return nil
	}

	for rows.Next() {
		raw := make([]any, len(sourceCols))
		ptrs := make([]any, len(sourceCols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return 0, err
		}
		values := make([]any, len(insertCols))
		for i, c := range insertCols {
			if deferred[c] {
				values[i] = nil
				continue
			}
			v, err := convertValue(raw[indexOf(sourceCols, c)], kindOf(types[c]))
			if err != nil {
				return 0, fmt.Errorf("列 %s: %w", c, err)
			}
			values[i] = v
		}
		batch = append(batch, values)
		if len(batch) >= batchLimit {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if err := flush(); err != nil {
		return 0, err
	}
	return copied, nil
}

func execUpsertBatch(
	ctx context.Context, dst *store.DB, writeSide targetDialect,
	spec tableSpec, insertCols []string, batch [][]any,
) error {
	setCols := make([]string, 0, len(insertCols))
	for _, c := range insertCols {
		if !contains(spec.conflictCols, c) {
			setCols = append(setCols, c)
		}
	}
	if len(setCols) == 0 {
		return fmt.Errorf("表 %s 除了冲突列没有别的列可更新", spec.name)
	}
	stmt := writeSide.upsert(spec, insertCols, setCols, len(batch))
	args := make([]any, 0, len(batch)*len(insertCols))
	for _, values := range batch {
		args = append(args, values...)
	}
	if _, err := dst.Exec(ctx, stmt, args...); err != nil {
		return fmt.Errorf("批量写入 %d 行: %w", len(batch), err)
	}
	return nil
}

// 把插入时写成 NULL 的外键列按源值回填：读源走 readSide，写目标走 writeSide。
func restoreDeferredColumns(
	ctx context.Context, src, dst *store.DB,
	readSide sourceDialect, writeSide targetDialect, spec tableSpec,
) error {
	types, err := writeSide.columnTypes(ctx, dst, spec.name)
	if err != nil {
		return err
	}
	cols := append(append([]string{}, spec.primaryKey...), spec.deferredFK...)
	rows, err := src.Query(ctx, readSide.selectColumns(spec, cols))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		for i, col := range spec.deferredFK {
			value, err := convertValue(raw[len(spec.primaryKey)+i], kindOf(types[col]))
			if err != nil {
				return fmt.Errorf("列 %s: %w", col, err)
			}
			if value == nil {
				continue
			}
			args := []any{value}
			for j := range spec.primaryKey {
				args = append(args, raw[j])
			}
			if _, err := dst.Exec(ctx, writeSide.setColumn(spec, col), args...); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

type valueKind int

const (
	kindOther valueKind = iota
	kindBool
	kindInt
	kindText
	kindBlob
)

func kindOf(dbType string) valueKind {
	switch strings.ToLower(strings.TrimSpace(dbType)) {
	case "boolean", "bool":
		return kindBool
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint",
		"int2", "int4", "int8", "serial", "bigserial", "smallserial":
		return kindInt
	case "text", "varchar", "character varying", "char", "character", "nvarchar", "nchar":
		return kindText
	case "blob", "bytea", "longblob", "mediumblob", "tinyblob", "varbinary", "binary":
		return kindBlob
	default:
		return kindOther
	}
}

func convertValue(v any, kind valueKind) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch kind {
	case kindBool:
		switch x := v.(type) {
		case bool:
			return x, nil
		case int64:
			return x != 0, nil
		case float64:
			return x != 0, nil
		case []byte:
			return parseBool(string(x))
		case string:
			return parseBool(x)
		}
	case kindInt:
		switch x := v.(type) {
		case int64:
			return x, nil
		case bool:
			if x {
				return int64(1), nil
			}
			return int64(0), nil
		case float64:
			return int64(x), nil
		case []byte:
			return strconv.ParseInt(string(x), 10, 64)
		case string:
			return strconv.ParseInt(x, 10, 64)
		}
	case kindText:
		switch x := v.(type) {
		case string:
			return x, nil
		case []byte:
			return string(x), nil
		case bool:
			return strconv.FormatBool(x), nil
		case int64:
			return strconv.FormatInt(x, 10), nil
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64), nil
		}
	case kindBlob:
		switch x := v.(type) {
		case []byte:
			return x, nil
		case string:
			return []byte(x), nil
		}
	}
	return v, nil
}

// 认 postgres 存出来的布尔文本。
func parseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "t", "true", "1", "yes":
		return true, nil
	case "f", "false", "0", "no":
		return false, nil
	}
	return false, fmt.Errorf("认不出布尔值 %q", s)
}
