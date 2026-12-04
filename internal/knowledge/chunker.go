package knowledge

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// 断点回看窗口占目标块大小的比例（Cherry Studio 默认 22%）。
	lookbackPercent = 22
	// 结构断点（标题/代码围栏/分隔线）阈值：达到该分数时不做重叠，避免下一块从半句开始。
	structuralBreakScore = 50
)

// SplitText 按 Markdown 结构把文本切成带精确字节偏移的块。
// 单块上限由 ChunkSize（token）换算为 rune 预算；相邻块按 ChunkOverlap 重叠，
// 但遇到标题、代码围栏、分隔线等结构断点时不做重叠。
//
// 不变式：对每个返回块，text[c.Start:c.End] == c.Text。
func SplitText(text string, opts SplitOptions) []TextChunk {
	if text == "" {
		return nil
	}

	size := opts.ChunkSize
	overlap := opts.ChunkOverlap
	if size <= 0 {
		size = DefaultChunkSize
		if overlap <= 0 {
			overlap = DefaultChunkOverlap
		}
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= size {
		overlap = size / 5
	}

	runes := []rune(text)
	total := EstimateTokens(text)
	if total <= 0 {
		total = len(runes)
	}
	charsPerToken := float64(len(runes)) / float64(total)
	if charsPerToken < 1 {
		charsPerToken = 1
	}

	maxRunes := int(float64(size) * charsPerToken)
	if maxRunes < 16 {
		maxRunes = 16
	}
	overlapRunes := int(float64(overlap) * charsPerToken)
	if overlapRunes >= maxRunes {
		overlapRunes = maxRunes / 5
	}

	scores, barrier := scanBreakpoints(text)
	applySeparator(scores, barrier, text, opts)

	byteOffsets := make([]int, len(runes)+1)
	for i, r := range runes {
		byteOffsets[i+1] = byteOffsets[i] + utf8.RuneLen(r)
	}

	var chunks []TextChunk
	start := 0
	for start < len(runes) {
		end := start + maxRunes
		structural := false
		if end >= len(runes) {
			end = len(runes)
		} else {
			windowStart := end - maxRunes*lookbackPercent/100
			if windowStart <= start {
				windowStart = start + 1
			}
			best, bestScore := -1, 0
			for p := windowStart; p <= end; p++ {
				if barrier[p] {
					continue
				}
				if scores[p] > bestScore {
					best, bestScore = p, scores[p]
				}
			}
			if best > 0 {
				end = best
				structural = bestScore >= structuralBreakScore
			}
			// 没有合格断点时硬切；若落点仍在代码围栏内，则延伸到围栏结束。
			for end < len(runes) && barrier[end] {
				end++
			}
		}

		s, e := trimSpaceRunes(runes, start, end)
		if e > s {
			chunks = append(chunks, TextChunk{
				Text:  string(runes[s:e]),
				Start: byteOffsets[s],
				End:   byteOffsets[e],
			})
		}

		if end >= len(runes) {
			break
		}
		next := end
		if !structural && overlapRunes > 0 {
			next = end - overlapRunes
			// 重叠窗不能回退进代码围栏，否则下一块会从代码中间开始并只带闭合围栏。
			for p := next; p < end; p++ {
				if barrier[p] {
					next = end
					break
				}
			}
		}
		if next <= start {
			next = end
		}
		start = next
	}
	return chunks
}

// scanBreakpoints 返回每个 rune 边界（位置 p 表示第 p 个 rune 之前）的断点分数，
// 以及代码围栏内部的屏障标记（屏障位置不允许切分）。
func scanBreakpoints(text string) ([]int, []bool) {
	n := utf8.RuneCountInString(text)
	scores := make([]int, n+1)
	barrier := make([]bool, n+1)

	runePos := 0
	inFence := false
	fenceStart := 0
	for i := 0; i < len(text); {
		lineEnd := len(text)
		if j := strings.IndexByte(text[i:], '\n'); j >= 0 {
			lineEnd = i + j + 1
		}
		line := text[i:lineEnd]
		start := runePos
		end := runePos + utf8.RuneCountInString(line)
		trimmed := strings.TrimRight(line, "\r\n")
		content := strings.TrimSpace(trimmed)

		switch {
		case isFenceLine(content) && !inFence:
			inFence = true
			fenceStart = start + 1
			for p := start + 1; p <= end; p++ {
				barrier[p] = true
			}
			scores[start] = maxInt(scores[start], 80)
		case isFenceLine(content) && inFence:
			for p := start; p < end; p++ {
				barrier[p] = true
			}
			inFence = false
			scores[end] = maxInt(scores[end], 80)
		case inFence:
			for p := start; p <= end; p++ {
				barrier[p] = true
			}
		default:
			if level := headingLevel(trimmed); level > 0 {
				scores[start] = maxInt(scores[start], 110-level*10)
			}
			switch {
			case content == "":
				scores[end] = maxInt(scores[end], 20)
			case isHorizontalRule(content):
				scores[start] = maxInt(scores[start], 60)
			case isListLine(content):
				scores[start] = maxInt(scores[start], 5)
			default:
				scores[end] = maxInt(scores[end], 1)
			}
		}

		runePos = end
		i = lineEnd
	}
	if inFence {
		for p := fenceStart; p <= n; p++ {
			barrier[p] = true
		}
	}
	return scores, barrier
}

// applySeparator 把用户自定义分隔符作为断点，优先级高于段落、低于标题。
// structured 策略给 30 分，delimiter 策略给 100 分（强制按分隔符切）。
func applySeparator(scores []int, barrier []bool, text string, opts SplitOptions) {
	if opts.Separator == "" {
		return
	}
	priority := 30
	if opts.Strategy == "delimiter" {
		priority = 100
	}

	// 建立字节偏移到 rune 位置的映射，供分隔符定位使用。
	n := utf8.RuneCountInString(text)
	byteOffsets := make([]int, n+1)
	pos := 0
	for i, r := range []rune(text) {
		byteOffsets[i+1] = pos + utf8.RuneLen(r)
		pos = byteOffsets[i+1]
	}

	for from := 0; from < len(text); {
		j := strings.Index(text[from:], opts.Separator)
		if j < 0 {
			break
		}
		b := from + j + len(opts.Separator)
		r := sort.SearchInts(byteOffsets, b)
		if r < len(scores) && !barrier[r] {
			scores[r] = maxInt(scores[r], priority)
		}
		from = b
	}
}

func trimSpaceRunes(runes []rune, start, end int) (int, int) {
	for start < end && unicode.IsSpace(runes[start]) {
		start++
	}
	for end > start && unicode.IsSpace(runes[end-1]) {
		end--
	}
	return start, end
}

func headingLevel(line string) int {
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0
	}
	if level == len(line) {
		return level
	}
	if line[level] != ' ' && line[level] != '\t' {
		return 0
	}
	return level
}

func isFenceLine(content string) bool {
	return strings.HasPrefix(content, "```") || strings.HasPrefix(content, "~~~")
}

func isHorizontalRule(content string) bool {
	stripped := strings.NewReplacer(" ", "", "\t", "").Replace(content)
	if len(stripped) < 3 {
		return false
	}
	marker := stripped[0]
	if marker != '-' && marker != '*' && marker != '_' {
		return false
	}
	for i := 1; i < len(stripped); i++ {
		if stripped[i] != marker {
			return false
		}
	}
	return true
}

func isListLine(content string) bool {
	if strings.HasPrefix(content, "- ") || strings.HasPrefix(content, "* ") || strings.HasPrefix(content, "+ ") {
		return true
	}
	i := 0
	for i < len(content) && content[i] >= '0' && content[i] <= '9' {
		i++
	}
	return i > 0 && strings.HasPrefix(content[i:], ". ")
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
