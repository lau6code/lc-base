package store

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectPostgres Dialect = "postgres"
	DialectMySQL    Dialect = "mysql"
)

func DialectFor(driver string) (Dialect, error) {
	switch driver {
	case "sqlite":
		return DialectSQLite, nil
	case "postgres":
		return DialectPostgres, nil
	case "mysql":
		return DialectMySQL, nil
	}
	return "", fmt.Errorf("不支持的数据库驱动: %q", driver)
}

// MySQL 标识符加反引号（key 是保留字）；sqlite / postgres 原样返回。
func (d Dialect) QuoteIdent(name string) string {
	if d == DialectMySQL {
		return "`" + name + "`"
	}
	return name
}

// 把 ? 占位符改成 $N（仅 PostgreSQL；本仓 SQL 一律用 ?）；
// 按方言词法只改普通文本里的 ?，避免字面量/标识符/注释里的 ? 被静默绑错，已有 $N 编号会避开。
func (d Dialect) Rebind(query string) string {
	if d != DialectPostgres {
		return query
	}
	rules := lexRulesFor(d)
	toks := scanTokens(query, rules)

	used := map[int]bool{}
	for _, tok := range toks {
		if tok.kind == tokenText {
			for _, num := range explicitPlaceholders(query[tok.start:tok.end]) {
				used[num] = true
			}
		}
	}

	var b strings.Builder
	b.Grow(len(query) + 8)
	next := 1
	for _, tok := range toks {
		if tok.kind != tokenText {
			b.WriteString(query[tok.start:tok.end])
			continue
		}
		seg := query[tok.start:tok.end]
		for i := 0; i < len(seg); i++ {
			if seg[i] != '?' {
				b.WriteByte(seg[i])
				continue
			}
			for used[next] {
				next++
			}
			used[next] = true
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(next))
			next++
		}
	}
	return b.String()
}

// 方言词法规则；规则错会静默改写数据或切错语句边界，扫描必须按方言取。
type lexRules struct {
	backslashEscapes    bool // 普通 '...' 里 \ 是否是转义符
	eStringPrefix       bool // 是否支持 E'...' 前缀（E 串里 \ 是转义符）
	dollarQuote         bool // 是否支持 $$...$$ / $tag$...$tag$ 美元引号
	lineCommentNeedsGap bool // -- 之后是否必须是空白或行尾
	nestedBlockComment  bool // /* */ 是否可嵌套
}

func lexRulesFor(d Dialect) lexRules {
	switch d {
	case DialectPostgres:
		return lexRules{
			eStringPrefix:      true,
			dollarQuote:        true,
			nestedBlockComment: true,
		}
	case DialectMySQL:
		return lexRules{backslashEscapes: true, lineCommentNeedsGap: true}
	default:
		return lexRules{}
	}
}

type tokenKind int

const (
	tokenText         tokenKind = iota // 普通文本：占位符 ? 在这里
	tokenString                        // '...' / E'...'
	tokenQuoted                        // "..." / `...`
	tokenLineComment                   // -- ...
	tokenBlockComment                  // /* ... */
	tokenDollar                        // $$...$$ / $tag$...$tag$
)

type token struct {
	kind  tokenKind
	start int
	end   int
}

// 按方言词法切分 query；边界判错会让字面量里的 ? 被静默改写。
func scanTokens(query string, rules lexRules) []token {
	toks := make([]token, 0, 8)
	for i := 0; i < len(query); {
		c := query[i]
		switch {
		case c == '\'':
			end := scanSingleQuoted(query, i, rules)
			toks = append(toks, token{tokenString, i, end})
			i = end
		case c == '"':
			end := scanQuoted(query, i, '"')
			toks = append(toks, token{tokenQuoted, i, end})
			i = end
		case c == '`':
			end := scanQuoted(query, i, '`')
			toks = append(toks, token{tokenQuoted, i, end})
			i = end
		case c == '$' && rules.dollarQuote:
			if end := scanDollarQuoted(query, i); end >= 0 {
				toks = append(toks, token{tokenDollar, i, end})
				i = end
				continue
			}
			// 不是美元引号：$N 是 postgres 的占位符，整段按普通文本处理。
			end := i + 1
			for end < len(query) && query[end] >= '0' && query[end] <= '9' {
				end++
			}
			toks = append(toks, token{tokenText, i, end})
			i = end
		case isLineCommentStart(query, i, rules):
			end := scanLineComment(query, i)
			toks = append(toks, token{tokenLineComment, i, end})
			i = end
		case c == '/' && i+1 < len(query) && query[i+1] == '*':
			end := scanBlockComment(query, i, rules)
			toks = append(toks, token{tokenBlockComment, i, end})
			i = end
		default:
			start := i
			for i < len(query) && !tokenStart(query, i, rules) {
				i++
			}
			toks = append(toks, token{tokenText, start, i})
		}
	}
	return toks
}

func tokenStart(query string, i int, rules lexRules) bool {
	switch query[i] {
	case '\'', '"', '`':
		return true
	case '$':
		return rules.dollarQuote
	case '-':
		return isLineCommentStart(query, i, rules)
	case '/':
		return i+1 < len(query) && query[i+1] == '*'
	}
	return false
}

// 判断 -- 是否行注释开头：mysql 要求后面是空白或行尾（否则是减号）。
func isLineCommentStart(query string, i int, rules lexRules) bool {
	if query[i] != '-' || i+1 >= len(query) || query[i+1] != '-' {
		return false
	}
	if !rules.lineCommentNeedsGap {
		return true
	}
	if i+2 >= len(query) {
		return true // 行尾
	}
	switch query[i+2] {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}
	return false
}

// 返回单引号字面量结束下标；引号加倍三方言通用，反斜杠是否转义按方言。
func scanSingleQuoted(query string, i int, rules lexRules) int {
	escape := rules.backslashEscapes
	if rules.eStringPrefix && hasEStringPrefix(query, i) {
		escape = true
	}
	i++ // 跳过起始引号
	for i < len(query) {
		switch query[i] {
		case '\\':
			if escape && i+1 < len(query) {
				i += 2
				continue
			}
			i++
		case '\'':
			if i+1 < len(query) && query[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1
		default:
			i++
		}
	}
	return len(query)
}

// 判断是否为 postgres 的 E'...' 前缀（E 不能是标识符的一部分，如 xE'foo'）。
func hasEStringPrefix(query string, i int) bool {
	if i == 0 {
		return false
	}
	c := query[i-1]
	if c != 'E' && c != 'e' {
		return false
	}
	if i == 1 {
		return true
	}
	return !isIdentChar(query[i-2])
}

// 判断是否为 postgres 标识符字符（含非 ASCII 字节）。
func isIdentChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_' || c == '$':
		return true
	case c >= 0x80:
		return true
	}
	return false
}

// 返回 postgres 美元引号（$$...$$ / $tag$...$tag$）结束下标，不是则 -1；
// 标签须字母或下划线开头，$1 是占位符不是美元引号。
func scanDollarQuoted(query string, i int) int {
	j := i + 1
	if j >= len(query) {
		return -1
	}
	tagStart, tagSize := utf8.DecodeRuneInString(query[j:])
	switch {
	case query[j] == '$':
		// $$...$$：标签为空。
	case isDollarTagStart(tagStart):
		j += tagSize
		for j < len(query) {
			r, size := utf8.DecodeRuneInString(query[j:])
			if !isDollarTagPart(r) {
				break
			}
			j += size
		}
		if j >= len(query) || query[j] != '$' {
			return -1
		}
	default:
		return -1
	}
	tag := query[i : j+1]
	k := strings.Index(query[j+1:], tag)
	if k < 0 {
		return -1 // 没闭合
	}
	return j + 1 + k + len(tag)
}

// 判断能否作为美元引号标签首字符：postgres 按字节判定，>=0x80 的字节都算，
// 只认 unicode.IsLetter 会漏认标签并把串里的 ? 静默改写。
func isDollarTagStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || r >= 0x80
}

// 判断能否作为美元引号标签后续字符（与标识符规则一致但不含 $）。
func isDollarTagPart(r rune) bool {
	return isDollarTagStart(r) || unicode.IsDigit(r)
}

// 取出文本段里 postgres 原生的 $N 占位符编号。
func explicitPlaceholders(seg string) []int {
	var out []int
	for i := 0; i < len(seg); i++ {
		if seg[i] != '$' {
			continue
		}
		j := i + 1
		for j < len(seg) && seg[j] >= '0' && seg[j] <= '9' {
			j++
		}
		digits := j - i - 1
		if digits == 0 || digits > 9 {
			continue // 不是占位符
		}
		n := 0
		for k := i + 1; k < j; k++ {
			n = n*10 + int(seg[k]-'0')
		}
		out = append(out, n)
		i = j - 1
	}
	return out
}

// 返回以 quote 为界的字面量/标识符结束下标（连写两个引号表示转义）。
func scanQuoted(query string, i int, quote byte) int {
	i++
	for i < len(query) {
		if query[i] == quote {
			if i+1 < len(query) && query[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(query)
}

// 返回行注释结束下标；结尾换行算进注释，避免去掉注释后两行粘连。
func scanLineComment(query string, i int) int {
	for i < len(query) && query[i] != '\n' {
		i++
	}
	if i < len(query) {
		i++
	}
	return i
}

// 返回块注释结束下标；postgres 可嵌套，mysql / sqlite 不可嵌套。
func scanBlockComment(query string, i int, rules lexRules) int {
	depth := 0
	for i < len(query) {
		switch {
		case query[i] == '/' && i+1 < len(query) && query[i+1] == '*':
			depth++
			i += 2
		case query[i] == '*' && i+1 < len(query) && query[i+1] == '/':
			depth--
			i += 2
			if depth == 0 || !rules.nestedBlockComment {
				return i
			}
		default:
			i++
		}
	}
	// 没闭合：到结尾为止，剩下的原样保留。
	return len(query)
}

// 生成"插入或累加"的语句（统计表同小时多次刷盘，覆盖会丢数据）。
// insertCols 顺序须与 values 一致，setCols 为冲突时累加列，conflictCols 为唯一键列。
func (d Dialect) Upsert(table, conflictCols string, insertCols, setCols []string, placeholder string) string {
	if d == DialectMySQL {
		assigns := make([]string, 0, len(setCols))
		for _, c := range setCols {
			assigns = append(assigns, fmt.Sprintf("%s = %s + VALUES(%s)", c, c, c))
		}
		return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON DUPLICATE KEY UPDATE %s",
			table, strings.Join(insertCols, ", "), placeholder, strings.Join(assigns, ", "))
	}
	assigns := make([]string, 0, len(setCols))
	for _, c := range setCols {
		assigns = append(assigns, fmt.Sprintf("%s = %s.%s + EXCLUDED.%s", c, table, c, c))
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT (%s) DO UPDATE SET %s",
		table, strings.Join(insertCols, ", "), placeholder, conflictCols, strings.Join(assigns, ", "))
}

// 生成"插入或覆盖"的语句：冲突时覆盖而非累加；
// 只在插入时写的列（如 created_at）只进 insertCols。
func (d Dialect) UpsertOverwrite(table, conflictCols string, insertCols, setCols []string, placeholder string) string {
	if d == DialectMySQL {
		assigns := make([]string, 0, len(setCols))
		for _, c := range setCols {
			assigns = append(assigns, fmt.Sprintf("%s = VALUES(%s)", c, c))
		}
		return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON DUPLICATE KEY UPDATE %s",
			table, strings.Join(insertCols, ", "), placeholder, strings.Join(assigns, ", "))
	}
	assigns := make([]string, 0, len(setCols))
	for _, c := range setCols {
		assigns = append(assigns, fmt.Sprintf("%s = EXCLUDED.%s", c, c))
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT (%s) DO UPDATE SET %s",
		table, strings.Join(insertCols, ", "), placeholder, conflictCols, strings.Join(assigns, ", "))
}

// 报告方言是否支持 INSERT ... RETURNING id；pgx 不实现 LastInsertId，仅 MySQL 用 LastInsertId。
func (d Dialect) SupportsReturning() bool {
	return d != DialectMySQL
}

func Placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "?"
	}
	return strings.Join(parts, ", ")
}

func Now() int64 { return time.Now().Unix() }
