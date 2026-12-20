package webapp

import "strings"

// ContentDisposition 用 RFC 5987 的 filename* 保住中文名，同时给 ASCII filename 兜底老浏览器。
func ContentDisposition(filename string) string {
	ascii := asciiFallbackFilename(filename)
	return "attachment; filename=\"" + ascii + "\"; filename*=UTF-8''" + rfc5987Encode(filename)
}

func asciiFallbackFilename(name string) string {
	var b strings.Builder
	for _, c := range name {
		if c < 32 || c > 126 || c == '"' || c == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

func rfc5987Encode(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isAttrChar(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&0x0f])
	}
	return b.String()
}

func isAttrChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '!', '#', '$', '&', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}
