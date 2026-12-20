package datacopy

// 读源库一侧的语句：一律按源库方言拼，拿不到目标库的方言。

func (s sourceDialect) selectAll(spec tableSpec) string {
	return "SELECT * FROM " + quote(s.dialect, s.prefix+spec.name) +
		" ORDER BY " + joinQuoted(s.dialect, spec.primaryKey) + " ASC"
}

// 按主键读指定列（回填推迟的外键列用）。
func (s sourceDialect) selectColumns(spec tableSpec, columns []string) string {
	return "SELECT " + joinQuoted(s.dialect, columns) + " FROM " + quote(s.dialect, s.prefix+spec.name)
}
