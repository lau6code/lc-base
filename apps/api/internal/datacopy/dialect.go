package datacopy

// 一次整库复制有两个库：读源库、写目标库。SQL 写法只取决于它跑在哪个库上，
// 因此方言按两条轴分开：sourceDialect 只生成读源语句，targetDialect 只生成写目标语句，
// 各拿不到另一侧方言，跨方言混用是类型错误而不是运行时语法错。

import (
	"fmt"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/store"
)

type sourceDialect struct {
	dialect store.Dialect
	prefix  string
}

type targetDialect struct {
	dialect store.Dialect
	prefix  string
}

func sourceOf(db *store.DB) (sourceDialect, error) {
	dialect := db.Dialect()
	if !dialectSupported(dialect) {
		return sourceDialect{}, fmt.Errorf("不支持的源库方言: %q", dialect)
	}
	return sourceDialect{dialect: dialect, prefix: db.TablePrefix()}, nil
}

func targetOf(db *store.DB) (targetDialect, error) {
	dialect := db.Dialect()
	if !dialectSupported(dialect) {
		return targetDialect{}, fmt.Errorf("不支持的目标库方言: %q", dialect)
	}
	return targetDialect{dialect: dialect, prefix: db.TablePrefix()}, nil
}

// 加方言时构造函数与两侧方法要一起加。
func dialectSupported(dialect store.Dialect) bool {
	switch dialect {
	case store.DialectSQLite, store.DialectMySQL, store.DialectPostgres:
		return true
	}
	return false
}

func quote(dialect store.Dialect, name string) string {
	return dialect.QuoteIdent(name)
}

func quoteAll(dialect store.Dialect, names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, quote(dialect, name))
	}
	return out
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func indexOf(list []string, want string) int {
	for i, v := range list {
		if v == want {
			return i
		}
	}
	return -1
}

func joinQuoted(dialect store.Dialect, names []string) string {
	return strings.Join(quoteAll(dialect, names), ", ")
}
