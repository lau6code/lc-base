package store

import (
	"fmt"
	"regexp"
	"strings"
)

// 锚点表固定不带前缀，记录本实例实际使用的表前缀。
const MetaTable = "lc_meta"

var tablePrefixRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)

// 校验表前缀：空串合法；非空须字母开头、仅字母/数字/下划线、最多 32 字符，
// 字符集受限使其不可能注入 SQL。
func ValidateTablePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if !tablePrefixRe.MatchString(prefix) {
		return fmt.Errorf("database.table_prefix 非法: %q（字母开头，只许字母/数字/下划线，最多 32 字符）", prefix)
	}
	return nil
}

// 迁移脚本与 repo SQL 里的逻辑表名（三方言一致）；lc_meta 固定名不带前缀，不在其中。
var logicalTables = map[string]bool{
	"users": true, "roles": true, "user_roles": true, "user_tokens": true,
	"system_settings": true, "files": true, "file_contents": true,
	"storage_migration_runs": true, "file_migration_staging": true,
	"site_icon": true, "operation_audits": true, "ops_metric_samples": true,
	"schema_migrations": true,
}

// 把 SQL 里独立成词的逻辑表名改写成 prefix+表名；只改普通文本标识符，
// 字面量、引号标识符、注释不动（与 Rebind 同一套词法边界）。
func MapTableNames(d Dialect, prefix, query string) string {
	if prefix == "" {
		return query
	}
	toks := scanTokens(query, lexRulesFor(d))
	var b strings.Builder
	b.Grow(len(query) + 32)
	for _, tok := range toks {
		seg := query[tok.start:tok.end]
		if tok.kind != tokenText {
			b.WriteString(seg)
			continue
		}
		for i := 0; i < len(seg); {
			if !isTableNameChar(seg[i]) {
				b.WriteByte(seg[i])
				i++
				continue
			}
			start := i
			for i < len(seg) && isTableNameChar(seg[i]) {
				i++
			}
			word := seg[start:i]
			if logicalTables[word] {
				b.WriteString(prefix)
			}
			b.WriteString(word)
		}
	}
	return b.String()
}

func isTableNameChar(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
