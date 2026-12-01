// Package composer 是输入框触发符的共享规则。
//
// 桌面端（internal/ui）、Web API（internal/webapi）与移动端的 TS 实现
// 必须使用同一套边界语义：
//   - `/`、`$`（含 ¥/￥）只认首个非空白 token；
//   - `@` 允许行首/空白/汉字/中文标点前缀，汉字紧邻的域名形态不触发；
//   - `#` 只允许行首/空白后，可出现在正文任意位置；
//   - token 内遇到其他触发符即失效。
//
// 本包只做纯字符串处理，不依赖 UI、文件系统或网络；路径读取与附件限额
// 由调用方（webapi / ui）负责。
package composer

import (
	"strings"
	"unicode"
)

// Kind 是触发类型。
type Kind string

const (
	KindSlash   Kind = "slash"
	KindSkill   Kind = "skill"
	KindMention Kind = "mention"
	KindSession Kind = "session"
)

// Token 是光标所在的活动触发 token（下标均为 rune 下标）。
type Token struct {
	Kind  Kind
	Query string
	Start int
	Caret int
}

// Span 是一段需要上色的 token 区间（rune 下标）。
type Span struct {
	Kind  Kind
	Start int
	End   int
}

// TokenAt 提取光标前的活动触发 token。
func TokenAt(input string, caret int) (Token, bool) {
	runes := []rune(input)
	if caret < 0 {
		caret = 0
	}
	if caret > len(runes) {
		caret = len(runes)
	}
	if caret == 0 {
		return Token{}, false
	}

	start := caret
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
	}
	idx := -1
	for i := start; i < caret; i++ {
		if isTriggerRune(runes[i]) {
			idx = i
			break
		}
	}
	if idx < 0 || caret <= idx {
		return Token{}, false
	}

	var kind Kind
	switch runes[idx] {
	case '/':
		kind = KindSlash
	case '@':
		kind = KindMention
	case '$', '¥', '￥':
		kind = KindSkill
	case '#':
		kind = KindSession
	default:
		return Token{}, false
	}

	queryRunes := runes[idx+1 : caret]
	for _, r := range queryRunes {
		if !isQueryRune(kind, r) {
			return Token{}, false
		}
	}
	query := string(queryRunes)

	switch kind {
	case KindSlash, KindSkill:
		if idx != firstNonSpace(runes) {
			return Token{}, false
		}
	case KindMention:
		if !mentionBoundary(runes, idx) {
			return Token{}, false
		}
		if idx > 0 && isHanRune(runes[idx-1]) && domainLike(query) {
			return Token{}, false
		}
	case KindSession:
		if idx > 0 && !unicode.IsSpace(runes[idx-1]) {
			return Token{}, false
		}
	}

	return Token{Kind: kind, Query: query, Start: idx, Caret: caret}, true
}

// TailLength 返回补全时应从光标后一起替换的 rune 数。
func TailLength(kind Kind, query, textAfter string, candidates ...string) int {
	if query == "" || textAfter == "" {
		return 0
	}
	after := []rune(textAfter)
	tailEnd := 0
	for tailEnd < len(after) && isQueryRune(kind, after[tailEnd]) {
		tailEnd++
	}
	if tailEnd == 0 {
		return 0
	}

	tail := []rune(strings.ToLower(string(after[:tailEnd])))
	q := []rune(strings.ToLower(query))
	matched := 0
	for _, raw := range candidates {
		candidate := strings.TrimLeft(strings.TrimSpace(raw), "/@$#¥￥")
		if candidate == "" {
			continue
		}
		candidateRunes := []rune(strings.ToLower(candidate))
		if len(candidateRunes) < len(q) || !runesHavePrefix(candidateRunes, q) {
			continue
		}
		expected := candidateRunes[len(q):]
		if len(expected) == 0 {
			continue
		}
		comparable := len(tail)
		if len(expected) < comparable {
			comparable = len(expected)
		}
		if comparable > matched && runesHavePrefix(expected, tail[:comparable]) {
			matched = comparable
		}
	}
	return matched
}

// TextScore 给候选文本打分：前缀 < 连续子串 < 子序列。
// 中文 query 不走子序列，避免「型置」命中「模型设置」这类过宽匹配。
func TextScore(text, query string) (int, bool) {
	normalizedText := strings.TrimSpace(strings.ToLower(text))
	normalizedQuery := strings.TrimSpace(strings.ToLower(query))
	if normalizedQuery == "" {
		return 0, true
	}
	textRunes := []rune(normalizedText)
	queryRunes := []rune(normalizedQuery)
	if len(textRunes) == 0 {
		return 0, false
	}
	if runesHavePrefix(textRunes, queryRunes) {
		return len(textRunes) - len(queryRunes), true
	}
	for i := 0; i+len(queryRunes) <= len(textRunes); i++ {
		if runesHavePrefix(textRunes[i:], queryRunes) {
			return 100 + i, true
		}
	}
	if hasHan(queryRunes) {
		return 0, false
	}

	score := 200
	searchStart := 0
	for _, q := range queryRunes {
		found := -1
		for i := searchStart; i < len(textRunes); i++ {
			if textRunes[i] == q {
				found = i
				break
			}
		}
		if found < 0 {
			return 0, false
		}
		score += found - searchStart
		searchStart = found + 1
	}
	return score + (len(textRunes) - len(queryRunes)), true
}

// Spans 扫描整段输入，找出所有 @提及、/命令、$技能 与 #会话引用。
func Spans(input string) []Span {
	runes := []rune(input)
	firstNonSpace := firstNonSpace(runes)
	var out []Span
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '@':
			if !mentionBoundary(runes, i) {
				continue
			}
			end := i + 1
			for end < len(runes) && isQueryRune(KindMention, runes[end]) {
				end++
			}
			if end == i+1 || (end < len(runes) && !unicode.IsSpace(runes[end])) {
				continue
			}
			if i > 0 && isHanRune(runes[i-1]) && domainLike(string(runes[i+1:end])) {
				continue
			}
			out = append(out, Span{Kind: KindMention, Start: i, End: end})
			i = end - 1
		case '/':
			if i != firstNonSpace {
				continue
			}
			end := i + 1
			for end < len(runes) && isQueryRune(KindSlash, runes[end]) {
				end++
			}
			if end == i+1 || (end < len(runes) && !unicode.IsSpace(runes[end])) {
				continue
			}
			out = append(out, Span{Kind: KindSlash, Start: i, End: end})
			i = end - 1
		case '$', '¥', '￥':
			if i != firstNonSpace {
				continue
			}
			end := i + 1
			for end < len(runes) && isQueryRune(KindSkill, runes[end]) {
				end++
			}
			if end == i+1 || (end < len(runes) && !unicode.IsSpace(runes[end])) {
				continue
			}
			out = append(out, Span{Kind: KindSkill, Start: i, End: end})
			i = end - 1
		case '#':
			if i > 0 && !unicode.IsSpace(runes[i-1]) {
				continue
			}
			end := i + 1
			for end < len(runes) && isQueryRune(KindSession, runes[end]) {
				end++
			}
			if end == i+1 || (end < len(runes) && !unicode.IsSpace(runes[end])) {
				continue
			}
			if !IsSessionRef(string(runes[i+1 : end])) {
				continue
			}
			out = append(out, Span{Kind: KindSession, Start: i, End: end})
			i = end - 1
		}
	}
	return out
}

// MentionPaths 从提示词里提取 @ 路径，去掉句尾标点。
//
// 与输入框菜单共用同一套边界：行首/空白/汉字/中文标点后才算提及；
// 汉字紧邻且 query 像域名（看看@main.go）不当成文件路径。
func MentionPaths(prompt string) []string {
	runes := []rune(prompt)
	seen := make(map[string]bool)
	var out []string
	for i := 0; i < len(runes); i++ {
		if runes[i] != '@' || !mentionBoundary(runes, i) {
			continue
		}
		end := i + 1
		for end < len(runes) && isQueryRune(KindMention, runes[end]) {
			end++
		}
		if end == i+1 || (end < len(runes) && !unicode.IsSpace(runes[end])) {
			continue
		}
		if i > 0 && isHanRune(runes[i-1]) && domainLike(string(runes[i+1:end])) {
			i = end - 1
			continue
		}
		p := strings.TrimRight(string(runes[i+1:end]), ".,;:!?，。；：、)]}\"'")
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
		i = end - 1
	}
	return out
}

// IsSessionRef 判断 token 是否是 canonical 会话引用。
func IsSessionRef(token string) bool {
	return strings.HasPrefix(token, "sess_") || strings.HasPrefix(token, "session_")
}

func isTriggerRune(r rune) bool {
	switch r {
	case '/', '@', '$', '#', '¥', '￥':
		return true
	}
	return false
}

func isQueryRune(kind Kind, r rune) bool {
	if unicode.IsSpace(r) {
		return false
	}
	if kind == KindMention {
		switch r {
		case '@', '$', '#', '¥', '￥':
			return false
		}
		return true
	}
	return !isTriggerRune(r)
}

func mentionBoundary(runes []rune, idx int) bool {
	if idx == 0 {
		return true
	}
	prev := runes[idx-1]
	return unicode.IsSpace(prev) || isHanRune(prev) || isCJKBoundaryRune(prev)
}

func domainLike(query string) bool {
	runes := []rune(query)
	for i := 1; i < len(runes)-1; i++ {
		if runes[i] == '.' {
			return true
		}
	}
	return false
}

func firstNonSpace(runes []rune) int {
	for i, r := range runes {
		if !unicode.IsSpace(r) {
			return i
		}
	}
	return -1
}

func runesHavePrefix(runes, prefix []rune) bool {
	if len(prefix) > len(runes) {
		return false
	}
	for i := range prefix {
		if runes[i] != prefix[i] {
			return false
		}
	}
	return true
}

func hasHan(runes []rune) bool {
	for _, r := range runes {
		if isHanRune(r) {
			return true
		}
	}
	return false
}

func isHanRune(r rune) bool {
	return unicode.Is(unicode.Han, r)
}

func isCJKBoundaryRune(r rune) bool {
	return (r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xffef)
}
