package model

import (
	"sort"
	"strconv"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// ApplyCitations 把引用角标插进正文，返回用于渲染的 Markdown。
//
// 为什么在渲染期做而不是改写正文：正文是模型输出的事实，会被回放给模型、
// 参与 prompt cache 前缀、也用于搜索与分支。把 `[1](url)` 写进正文会同时
// 污染这三处。渲染期拼接只影响这一帧看到的东西。
//
// 角标形态用 Markdown 链接 `[n](url)`：桌面（mygo markdown）与手机
// （marked）都原生支持，点击即打开来源，不需要给两端各写一套行内组件。
//
// 三条保护：
//   - 区间是码点下标，中文按字节切会错位；
//   - 落在代码块/行内代码里的角标跳过：链接语法在代码里只会被原样显示；
//   - 同一 (url,start,end) 去重：实测 DeepSeek 会把同一条重复返回两次。
func ApplyCitations(text string, citations []types.Citation) string {
	if text == "" || len(citations) == 0 {
		return text
	}
	runes := []rune(text)
	protected := codeRanges(runes)

	type marker struct {
		pos int
		num int
		url string
	}
	var markers []marker
	numbers := make(map[string]int)
	seen := make(map[string]bool)
	next := 1

	for _, c := range citations {
		url := strings.TrimSpace(c.URL)
		if url == "" || c.Start < 0 || c.End > len(runes) || c.End <= c.Start {
			continue
		}
		key := url + "\x00" + strconv.Itoa(c.Start) + "\x00" + strconv.Itoa(c.End)
		if seen[key] {
			continue
		}
		seen[key] = true
		if isProtected(protected, c.End) {
			continue
		}
		num, ok := numbers[url]
		if !ok {
			num = next
			next++
			numbers[url] = num
		}
		markers = append(markers, marker{pos: c.End, num: num, url: url})
	}
	if len(markers) == 0 {
		return text
	}
	// 按位置排序：模型返回的 annotations 顺序不保证与正文一致，
	// 排序后再单次游标扫描，避免同一位置插入时打乱顺序。
	sort.SliceStable(markers, func(i, j int) bool { return markers[i].pos < markers[j].pos })

	var sb strings.Builder
	sb.Grow(len(text) + len(markers)*24)
	cursor := 0
	for _, m := range markers {
		sb.WriteString(string(runes[cursor:m.pos]))
		cursor = m.pos
		sb.WriteString("[")
		sb.WriteString(strconv.Itoa(m.num))
		sb.WriteString("](")
		sb.WriteString(m.url)
		sb.WriteString(")")
	}
	sb.WriteString(string(runes[cursor:]))
	return sb.String()
}

// codeRanges 返回「属于代码」的码点区间集合，用于跳过代码里的角标。
//
// 只需要覆盖最常见的两种：围栏代码块（``` / ~~~）与行内代码（`...`）。
// 这是启发式而非完整 Markdown 解析——目标是「不要把链接塞进代码里」，
// 误判成代码最多让一个角标不显示，比在代码里露出 [1](url) 好得多。
func codeRanges(runes []rune) [][2]int {
	var out [][2]int
	inFence := false
	fenceStart := 0
	lineStart := 0
	for i := 0; i <= len(runes); i++ {
		if i < len(runes) && runes[i] != '\n' {
			continue
		}
		line := string(runes[lineStart:i])
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if inFence {
				out = append(out, [2]int{fenceStart, i})
				inFence = false
			} else {
				inFence = true
				fenceStart = lineStart
			}
		} else if !inFence {
			out = append(out, inlineCodeRanges(runes, lineStart, i)...)
		}
		lineStart = i + 1
	}
	if inFence {
		// 未闭合的围栏按「到文末都是代码」处理：流式渲染时经常停在这里。
		out = append(out, [2]int{fenceStart, len(runes)})
	}
	return out
}

// inlineCodeRanges 找一行里的 `...` 区间。
func inlineCodeRanges(runes []rune, from, to int) [][2]int {
	var out [][2]int
	open := -1
	for i := from; i < to; i++ {
		if runes[i] != '`' {
			continue
		}
		// 连续反引号（``code``）按整体处理：只认单个反引号时，
		// 双反引号会把后面的正文误判成代码。
		j := i
		for j < to && runes[j] == '`' {
			j++
		}
		if open < 0 {
			open = i
		} else {
			out = append(out, [2]int{open, j})
			open = -1
		}
		i = j - 1
	}
	if open >= 0 {
		out = append(out, [2]int{open, to})
	}
	return out
}

// isProtected 判断位置是否落在任一代码区间内。
func isProtected(ranges [][2]int, pos int) bool {
	for _, r := range ranges {
		if pos >= r[0] && pos < r[1] {
			return true
		}
	}
	return false
}
