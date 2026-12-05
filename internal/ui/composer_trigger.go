package ui

import (
	"strings"

	"liyp.cc/cofellow/internal/composer"
)

// composerTokenInfo 是光标所在的活动触发 token。
//
// Start 是触发符的 rune 下标，Caret 是提取 query 时使用的光标位置
// （补全写回以它为基准计算候选尚未输入的后缀）。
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

// 边界规则全部在 internal/composer：桌面、webapi 与移动端必须共用同一套
// token/mention 语义。这里只保留 UI 需要的类型转换与评分包装。
func composerTokenAt(input string, caret int) (composerTokenInfo, bool) {
	tok, ok := composer.TokenAt(input, caret)
	if !ok {
		return composerTokenInfo{}, false
	}
	return composerTokenInfo{
		Kind:  string(tok.Kind),
		Query: tok.Query,
		Start: tok.Start,
		Caret: tok.Caret,
	}, true
}

// composerTokenTailLength 见 composer.TailLength。
func composerTokenTailLength(kind, query, textAfter string, candidates ...string) int {
	return composer.TailLength(composer.Kind(kind), query, textAfter, candidates...)
}

// composerTextScore 见 composer.TextScore。
func composerTextScore(text, query string) (int, bool) {
	return composer.TextScore(text, query)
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
