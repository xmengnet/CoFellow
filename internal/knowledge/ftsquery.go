package knowledge

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// BuildMatchQuery 把用户查询编译成 FTS5 trigram 的 MATCH 表达式。
//
// 返回：
//   - match：MATCH 表达式，空字符串表示没有可索引词；
//   - short：1~2 字符的短词，trigram 无法索引，调用方需追加 LIKE 过滤；
//   - fallback：没有任何可索引词时为 true，调用方应走纯 LIKE 扫描。
func BuildMatchQuery(query string) (match string, short []string, fallback bool) {
	tokens := tokenize(query)
	seen := make(map[string]struct{})
	var terms []string

	for _, token := range tokens {
		length := utf8.RuneCountInString(token)
		switch {
		case isCJKString(token) && length > 3:
			runes := []rune(token)
			for i := 0; i+3 <= len(runes); i++ {
				term := string(runes[i : i+3])
				if _, ok := seen[term]; ok {
					continue
				}
				seen[term] = struct{}{}
				terms = append(terms, term)
			}
		case length >= 3:
			if _, ok := seen[token]; ok {
				continue
			}
			seen[token] = struct{}{}
			terms = append(terms, token)
		default:
			if !containsString(short, token) {
				short = append(short, token)
			}
		}
	}

	if len(terms) == 0 {
		return "", short, true
	}

	quoted := make([]string, len(terms))
	for i, term := range terms {
		quoted[i] = `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
	}
	return strings.Join(quoted, " OR "), short, false
}

// LikePattern 生成转义后的 LIKE 模式，需配合 ESCAPE '\' 使用。
func LikePattern(s string) string {
	var b strings.Builder
	b.Grow(len(s)*2 + 2)
	b.WriteByte('%')
	for _, r := range s {
		switch r {
		case '\\', '%', '_':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('%')
	return b.String()
}

// tokenize 按「字母/数字/下划线」切词；CJK 字符属于字母，因此连续中文会形成一个 token。
func tokenize(s string) []string {
	var tokens []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			tokens = append(tokens, b.String())
			b.Reset()
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return tokens
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
