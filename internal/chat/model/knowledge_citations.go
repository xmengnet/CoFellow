package model

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// kbCitePattern 匹配引用标记 `[cite:kc_...]`：kb_search 工具输出与模型正文里同格式。
var kbCitePattern = regexp.MustCompile(`\[cite:([A-Za-z0-9_\-]+)\]`)

// kbToolCitePattern 在工具输出里额外抓取紧随标记的《标题》（正文里没有）。
var kbToolCitePattern = regexp.MustCompile(`\[cite:([A-Za-z0-9_\-]+)\]\s*(?:《([^》]*)》)?`)

// KnowledgeCitationPrefix 是正文里知识库引用链接的锚点前缀。
//
// 渲染层把 `[cite:kc_x]` 变成内部链接 `[num](#kb-cite-kc_x)`；外壳的链接点击
// 处理据此路由到「打开该片段全文」，而不是当作外链（见 ui.openMarkdownLink）。
const KnowledgeCitationPrefix = "#kb-cite-"

// KnowledgeCitation 是一条知识库引用：片段 ID、展示编号与来源标题。
type KnowledgeCitation struct {
	ChunkID string
	Num     int
	Title   string
}

// CollectKnowledgeCitations 遍历一条消息的片段，收集 kb_search 工具结果里出现的
// 引用，按首次出现顺序编号（同一片段多次出现共用同一编号）。返回 chunkID → 引用。
//
// 只认本消息内的工具结果：跨轮引用（引用上一轮检索到的片段）第一版不解析，
// 这类标记在 ApplyKnowledgeCitations 里会被当作「无来源」去掉，不会露出一串字面。
func CollectKnowledgeCitations(parts []MessagePart) map[string]KnowledgeCitation {
	refs := make(map[string]KnowledgeCitation)
	next := 1
	for _, p := range parts {
		if p.Kind != PartTool || p.Tool == nil || !isKnowledgeSearchToolName(p.Tool.ToolName) {
			continue
		}
		for _, m := range kbToolCitePattern.FindAllStringSubmatch(p.Tool.Output, -1) {
			id := m[1]
			if _, ok := refs[id]; ok {
				continue
			}
			refs[id] = KnowledgeCitation{ChunkID: id, Num: next, Title: strings.TrimSpace(m[2])}
			next++
		}
	}
	return refs
}

// ApplyKnowledgeCitations 把正文里的 `[cite:chunkID]` 换成内部链接
// `[num](#kb-cite-chunkID)`，渲染层据此画出可点击的引用角标。
//
// 未知 id（模型编造，或引用了本条消息无工具结果支撑的片段）直接去掉标记：
// 宁可少一个角标，也不要把 `[cite:...]` 字面暴露给用户。
func ApplyKnowledgeCitations(text string, refs map[string]KnowledgeCitation) string {
	if text == "" || !strings.Contains(text, "[cite:") {
		return text
	}
	return kbCitePattern.ReplaceAllStringFunc(text, func(mark string) string {
		sub := kbCitePattern.FindStringSubmatch(mark)
		if sub == nil {
			return mark
		}
		ref, ok := refs[sub[1]]
		if !ok {
			return ""
		}
		return "[" + superscriptNumber(ref.Num) + "](" + KnowledgeCitationPrefix + ref.ChunkID + ")"
	})
}

// superscriptDigits 把十进制数字映射成 Unicode 上标字形，让角标在正文里呈上标观感。
//
// mygo markdown 不支持把某类链接单独渲染成 <sup>（Theme 只有统一的 Link 颜色、
// 且没有自定义 link 渲染钩子），所以只能靠字符本身表达上标。仍是可点链接，
// 视觉上从「飘着的蓝数字」变成「引用脚标」。编号逐位映射，>9 用组合上标（¹⁰）。
var superscriptDigits = [10]rune{'⁰', '¹', '²', '³', '⁴', '⁵', '⁶', '⁷', '⁸', '⁹'}

// superscriptNumber 把正整数逐位转成上标字符串（12 → ¹²）。
func superscriptNumber(n int) string {
	if n <= 0 {
		return string(superscriptDigits[0])
	}
	s := strconv.Itoa(n)
	var b strings.Builder
	b.Grow(len(s))
	for _, d := range s {
		b.WriteRune(superscriptDigits[d-'0'])
	}
	return b.String()
}

// ReferencedKnowledgeCitations 返回正文（一个或多个正文段）里真正引用到、且有工具
// 结果支撑的引用，按展示编号排序。供回答下方渲染「引用来源」列表。
func ReferencedKnowledgeCitations(texts []string, refs map[string]KnowledgeCitation) []KnowledgeCitation {
	if len(refs) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var out []KnowledgeCitation
	for _, text := range texts {
		for _, m := range kbCitePattern.FindAllStringSubmatch(text, -1) {
			id := m[1]
			ref, ok := refs[id]
			if !ok {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, ref)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Num < out[j].Num })
	return out
}

// isKnowledgeSearchToolName 判断工具名是否为知识库检索（含大小写与别名）。
func isKnowledgeSearchToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "kb_search", "kbsearch":
		return true
	default:
		return false
	}
}
