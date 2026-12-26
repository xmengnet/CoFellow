package ui

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

// SideChatQuote 是辅助对话里的一条选区引用胶囊。
type SideChatQuote struct {
	RoleLabel string
	Text      string
}

func dataQuotes(data *SideChatTabData) []SideChatQuote {
	if data == nil {
		return nil
	}
	return data.Quotes
}

// formatSideChatQuoteBlock 把一条引用编码成 Markdown 引用块（唯一编码来源）。
func formatSideChatQuoteBlock(roleLabel, text string) string {
	roleLabel = strings.TrimSpace(roleLabel)
	if roleLabel == "" {
		roleLabel = locales.SelectionAskRoleConversation()
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(locales.SelectionAskQuoteHeader(roleLabel)))
	b.WriteString("\n")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, line := range lines {
		b.WriteString("> ")
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

// composeSideChatSubmission 组装发给模型的正文与用户气泡展示原文。
//
//   - Content（模型可见）：引用块 + 空行 + 用户问题（纯引用无问题时也保留完整引用块）；
//   - DisplayText（历史落盘与气泡展示）：仅用户问题；纯引用无问题时给一句引用摘要，
//     避免气泡空白且避免展示原文与模型正文完全相同导致引用块被当成气泡正文。
func composeSideChatSubmission(quotes []SideChatQuote, prompt string) (string, string) {
	prompt = strings.TrimSpace(prompt)
	var blocks []string
	for _, q := range quotes {
		if strings.TrimSpace(q.Text) == "" {
			continue
		}
		blocks = append(blocks, formatSideChatQuoteBlock(q.RoleLabel, q.Text))
	}
	if len(blocks) == 0 {
		return prompt, prompt
	}
	quotePart := strings.TrimSpace(strings.Join(blocks, "\n"))
	if prompt == "" {
		// 纯引用无问题：展示引用首行摘要，模型仍拿到完整引用块。
		first := strings.TrimSpace(quotes[0].Text)
		runes := []rune(first)
		if len(runes) > 80 {
			first = string(runes[:80]) + "…"
		}
		return quotePart, first
	}
	return quotePart + "\n\n" + prompt, prompt
}

// extractSideChatQuotesFromHistory 从持久化的模型正文前缀还原引用胶囊。
// 先用 DisplayText（用户问题原文）精确剥离 Content 尾部，只对剩下的引用前缀解析——
// 这样即使用户问题第一行本身长得像引用头也不会被吞进胶囊；非引用前缀（如 /技能展开）返回 nil。
func extractSideChatQuotesFromHistory(m types.ModelMessage, displayText string) []SideChatQuote {
	// 没有单独持久化 DisplayText 说明 Content 就是用户原文（普通提问），不存在引用前缀。
	if strings.TrimSpace(m.DisplayText) == "" {
		return nil
	}
	full := strings.ReplaceAll(m.Content.PlainText(), "\r\n", "\n")
	trimmedFull := strings.TrimSpace(full)
	trimmedDisplay := strings.TrimSpace(displayText)
	if trimmedDisplay == "" || !strings.HasSuffix(trimmedFull, trimmedDisplay) || trimmedFull == trimmedDisplay {
		return nil
	}
	quotePrefix := strings.TrimSpace(trimmedFull[:len(trimmedFull)-len(trimmedDisplay)])
	lines := strings.Split(quotePrefix, "\n")
	if len(lines) == 0 || !isSideChatQuoteHeaderLine(lines[0]) {
		return nil
	}

	var quotes []SideChatQuote
	i := 0
	for i < len(lines) {
		// 块与块之间是空行
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i >= len(lines) {
			break
		}
		role, ok := parseSideChatQuoteHeader(lines[i])
		if !ok {
			return nil
		}
		i++
		var body []string
		for i < len(lines) && strings.HasPrefix(lines[i], "> ") {
			body = append(body, strings.TrimPrefix(lines[i], "> "))
			i++
		}
		if len(body) == 0 {
			return nil
		}
		quotes = append(quotes, SideChatQuote{RoleLabel: role, Text: strings.Join(body, "\n")})
	}
	return quotes
}

type quoteHeaderPattern struct {
	prefix string
	suffix string
}

func quoteHeaderPatterns() []quoteHeaderPattern {
	var out []quoteHeaderPattern
	for _, tmpl := range []string{locales.SelectionAskQuoteHeader("{role}"), "Quoted from the main conversation ({role}):\n"} {
		tmpl = strings.TrimSpace(tmpl)
		if idx := strings.Index(tmpl, "{role}"); idx >= 0 {
			out = append(out, quoteHeaderPattern{prefix: tmpl[:idx], suffix: tmpl[idx+len("{role}"):]})
		}
	}
	return out
}

func isSideChatQuoteHeaderLine(line string) bool {
	line = strings.TrimSpace(line)
	for _, pat := range quoteHeaderPatterns() {
		if pat.prefix != "" && strings.HasPrefix(line, pat.prefix) && strings.HasSuffix(line, pat.suffix) {
			return true
		}
	}
	return false
}

func parseSideChatQuoteHeader(line string) (string, bool) {
	line = strings.TrimSpace(line)
	for _, pat := range quoteHeaderPatterns() {
		if pat.prefix != "" && strings.HasPrefix(line, pat.prefix) && strings.HasSuffix(line, pat.suffix) {
			role := strings.TrimSpace(line[len(pat.prefix) : len(line)-len(pat.suffix)])
			if role != "" {
				return role, true
			}
		}
	}
	return "", false
}

// attachSideChatQuotesToHydrated 给 hydrateMessages 产出的用户消息补上解析出的引用胶囊。
// 直接按 ChatMessageItem.SourceIndex（hydrateMessages 写入的 history 下标）精确配对，
// 不依赖消息切片顺序或模拟跳过规则。
func attachSideChatQuotesToHydrated(history []types.ModelMessage, msgs []*ChatMessageItem) {
	for _, m := range msgs {
		if m == nil || m.Role != types.RoleUser {
			continue
		}
		if m.SourceIndex < 0 || m.SourceIndex >= len(history) {
			continue
		}
		hm := history[m.SourceIndex]
		if hm.Role != types.RoleUser || hm.Synthetic {
			continue
		}
		m.SideChatQuotes = extractSideChatQuotesFromHistory(hm, m.Text)
	}
}
