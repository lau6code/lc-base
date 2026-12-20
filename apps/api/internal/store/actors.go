package store

import "database/sql"

// 读取创建人/更新人四列；依赖固定别名 cu / uu，调用方表别名不能与之重名。
func actorColumns(alias string) string {
	return alias + ".created_by, cu.username, " + alias + ".updated_by, uu.username"
}

// 带出操作者用户名的两个 LEFT JOIN；操作者可为 NULL，用 INNER JOIN 会漏行。
func actorFrom(alias string) string {
	return " LEFT JOIN users cu ON cu.id = " + alias + ".created_by" +
		" LEFT JOIN users uu ON uu.id = " + alias + ".updated_by"
}

type actorScan struct {
	createdBy     sql.NullInt64
	createdByName sql.NullString
	updatedBy     sql.NullInt64
	updatedByName sql.NullString
}

func (a *actorScan) dest() []any {
	return []any{&a.createdBy, &a.createdByName, &a.updatedBy, &a.updatedByName}
}

func (a *actorScan) apply(createdBy **int64, createdByName *string, updatedBy **int64, updatedByName *string) {
	if a.createdBy.Valid {
		v := a.createdBy.Int64
		*createdBy = &v
	}
	*createdByName = a.createdByName.String
	if a.updatedBy.Valid {
		v := a.updatedBy.Int64
		*updatedBy = &v
	}
	*updatedByName = a.updatedByName.String
}
