package ui

import (
	"strings"
	"unicode"
)

// composerTokenInfo 是光标所在的活动触发 token。
//
// Start 是触发符的 rune 下标，Caret 是提取 query 时使用的光标位置
// （补全写回以它为基准计算候选尚未输入的后缀）。Kind 只有 slash / mention。
type composerTokenInfo struct {
	Kind  string
	Query string
	Start int
	Caret int
}

// composerTokenState 是活动 token 的快照。
//
// 文本不变、光标仍在 token 内时复用上一次的 query：方向键只移动光标，
// 不应让候选面板按光标前缀反复重排（原版 ZCode 的 activePromptInputToken 语义）。
// 文本一变就重新提取；光标离开 token 立即作废。
type composerTokenState struct {
	Input string
	Kind  string
	Query string
	Start int
	Caret int
}

// composerTokenAt 提取光标前的活动触发 token。
//
// / 与 $（含 ¥ / ￥ 别名）只在「首个非空白 token」触发：允许前导空格与换行，
// 但不支持句子中间（发送侧也只把第一个 field 当命令，两边必须自洽）。
// @ 额外允许汉字与中文标点紧邻；汉字紧邻且 query 呈域名形态时拒绝，
// 避免把「联系邮箱@example.com」当成文件提及。
// # 是会话引用，只允许行首/空白后，可出现在正文任意位置。
func composerTokenAt(input string, caret int) (composerTokenInfo, bool) {
	runes := []rune(input)
	if caret < 0 {
		caret = 0
	}
	if caret > len(runes) {
		caret = len(runes)
	}
	if caret == 0 {
		return composerTokenInfo{}, false
	}

	// token 从上一个空白之后开始；触发符必须是这段文本里的第一个触发符。
	start := caret
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
	}
	idx := -1
	for i := start; i < caret; i++ {
		if isComposerTriggerRune(runes[i]) {
			idx = i
			break
		}
	}
	if idx < 0 || caret <= idx {
		return composerTokenInfo{}, false
	}

	var kind string
	switch runes[idx] {
	case '/':
		kind = "slash"
	case '@':
		kind = "mention"
	case '$', '¥', '￥':
		kind = "skill"
	case '#':
		kind = "session"
	default:
		return composerTokenInfo{}, false
	}

	queryRunes := runes[idx+1 : caret]
	for _, r := range queryRunes {
		if !isComposerQueryRune(kind, r) {
			return composerTokenInfo{}, false
		}
	}
	query := string(queryRunes)

	switch kind {
	case "slash", "skill":
		// / 与 $ 都是「选中后要执行/展开」的入口，只认首个非空白 token，
		// 与发送侧只处理第一个 field 的语义保持一致。
		if idx != composerFirstNonSpace(runes) {
			return composerTokenInfo{}, false
		}
	case "mention":
		if !composerMentionBoundary(runes, idx) {
			return composerTokenInfo{}, false
		}
		if idx > 0 && isHanRune(runes[idx-1]) && composerDomainLike(query) {
			return composerTokenInfo{}, false
		}
	case "session":
		// # 是引用而非执行，按原版通用边界只允许行首/空白后，不放宽到汉字。
		if idx > 0 && !unicode.IsSpace(runes[idx-1]) {
			return composerTokenInfo{}, false
		}
	}

	return composerTokenInfo{Kind: kind, Query: query, Start: idx, Caret: caret}, true
}

// composerTokenTailLength 返回补全时应从光标后一起替换的 rune 数。
//
// 原版规则：query 为空时，光标后的正文不属于当前 token，不能吞；
// query 非空时，只删除候选值尚未输入、且与光标后文本前缀能对上的那一小段。
// 例如 /go|al 选 /goal 吃掉 al，而 /go|od bye 选 /goal 保留 od bye。
func composerTokenTailLength(kind, query, textAfter string, candidates ...string) int {
	if query == "" || textAfter == "" {
		return 0
	}

	after := []rune(textAfter)
	tailEnd := 0
	for tailEnd < len(after) && isComposerQueryRune(kind, after[tailEnd]) {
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
		if len(candidateRunes) < len(q) || !composerRunesHavePrefix(candidateRunes, q) {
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
		if comparable > matched && composerRunesHavePrefix(expected, tail[:comparable]) {
			matched = comparable
		}
	}
	return matched
}

// composerTextScore 给候选文本打分：前缀 < 连续子串 < 子序列。
// 中文 query 不走子序列，避免「型置」命中「模型设置」这类过宽匹配。
func composerTextScore(text, query string) (int, bool) {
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
	if composerRunesHavePrefix(textRunes, queryRunes) {
		return len(textRunes) - len(queryRunes), true
	}
	for i := 0; i+len(queryRunes) <= len(textRunes); i++ {
		if composerRunesHavePrefix(textRunes[i:], queryRunes) {
			return 100 + i, true
		}
	}
	if composerHasHan(queryRunes) {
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

// scoreSlashCandidate 按名称优先、描述次之给 / 面板候选打分。
// 描述命中的惩罚值与原版 ZCode 的 +250 对齐，避免说明文字盖过命令名。
func scoreSlashCandidate(c slashCandidate, query string) (int, bool) {
	if strings.TrimSpace(query) == "" {
		return 0, true
	}
	best := 0
	found := false
	if score, ok := composerTextScore(c.Name, query); ok {
		best = score
		found = true
	}
	if score, ok := composerTextScore(c.Description, query); ok {
		score += 250
		if !found || score < best {
			best = score
			found = true
		}
	}
	return best, found
}

// bestSlashIndex 返回查询下得分最高的候选下标；空 query 仍选第一条。
//
// 视觉顺序保持「内置 → 插件命令 → 技能」不重排，只改变键盘默认选中项。
func bestSlashIndex(candidates []slashCandidate, query string) int {
	if len(candidates) == 0 {
		return 0
	}
	if strings.TrimSpace(query) == "" {
		return 0
	}
	best := 0
	bestScore := 0
	found := false
	for i, c := range candidates {
		score, ok := scoreSlashCandidate(c, query)
		if !ok {
			continue
		}
		if !found || score < bestScore {
			best = i
			bestScore = score
			found = true
		}
	}
	return best
}

// isComposerTriggerRune 是原版的触发符集合。CoFellow 当前只落地 / 与 @，
// 但 $ # ¥ ￥ 仍参与 query 截断，避免把它们当成路径/命令名的一部分。
func isComposerTriggerRune(r rune) bool {
	switch r {
	case '/', '@', '$', '#', '¥', '￥':
		return true
	}
	return false
}

// isComposerQueryRune 判断 rune 能否留在当前 token 的 query 里。
// mention 允许路径斜杠；slash / skill / session 遇到任何触发符都结束。
func isComposerQueryRune(kind string, r rune) bool {
	if unicode.IsSpace(r) {
		return false
	}
	if kind == "mention" {
		switch r {
		case '@', '$', '#', '¥', '￥':
			return false
		}
		return true
	}
	return !isComposerTriggerRune(r)
}

// composerMentionBoundary 是 @ 的前置边界：行首、空白、汉字或中文标点。
func composerMentionBoundary(runes []rune, idx int) bool {
	if idx == 0 {
		return true
	}
	prev := runes[idx-1]
	return unicode.IsSpace(prev) || isHanRune(prev) || isCJKBoundaryRune(prev)
}

// composerDomainLike 等价于原版的 /\S\.\S/：query 中间出现点号。
// query 本身不含空白，所以只需要排除首尾点号。
func composerDomainLike(query string) bool {
	runes := []rune(query)
	for i := 1; i < len(runes)-1; i++ {
		if runes[i] == '.' {
			return true
		}
	}
	return false
}

func composerFirstNonSpace(runes []rune) int {
	for i, r := range runes {
		if !unicode.IsSpace(r) {
			return i
		}
	}
	return -1
}

func composerRunesHavePrefix(runes, prefix []rune) bool {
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

func composerHasHan(runes []rune) bool {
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

// isComposerSessionRef 判断 token 是否是 canonical 会话引用。
// 只给 #sess_… / #session_… 上色，避免把 Markdown 标题（# 标题）误染成会话。
func isComposerSessionRef(token string) bool {
	return strings.HasPrefix(token, "sess_") || strings.HasPrefix(token, "session_")
}

// isCJKBoundaryRune 覆盖中文标点与全角符号区段（原版
// \u3000-\u303f、\uff00-\uffef），让「看看，@文件」能不打断地触发。
func isCJKBoundaryRune(r rune) bool {
	return (r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xffef)
}
