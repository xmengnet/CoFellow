package ui

// user_bubble_collapse_test.go：用户气泡超长正文的折叠行为。
//
// 用户常把整段日志/堆栈粘进输入框发送。若不折叠，一条消息就能占掉整屏，
// 往回翻上下文时无从下手。这里的契约：
//  1. 短消息保持原样，不引入任何折叠 UI；
//  2. 超长消息默认只显示有限行数，并给出展开入口；
//  3. 折叠必须落在**行边界**上，不能露出半行残影；
//  4. 单行超长（压缩后的 JSON 之类）同样要有界，不能靠「只有一行」逃过折叠。

import (
	"strings"
	"testing"
)

// TestEstimateVisualLines_CountsBothKindsOfOverflow 换行符与长行折行都要计入。
func TestEstimateVisualLines_CountsBothKindsOfOverflow(t *testing.T) {
	width := float32(userBubbleTextWidth)
	perLine := visualLineCapacity(width)

	cases := []struct {
		name string
		text string
		want int
	}{
		{"empty", "", 0},
		{"single_line", "short question", 1},
		{"three_lines", "a\nb\nc", 3},
		// 空行也算一行：日志里空行有语义（分隔段落），不能吞掉。
		{"blank_lines_counted", "a\n\nb", 3},
		// 一行恰好两倍容量 → 折成两行。
		{"wrapped_once", strings.Repeat("x", perLine*2), 2},
		{"wrapped_partial", strings.Repeat("x", perLine*2+3), 3},
	}
	for _, tc := range cases {
		if got := estimateVisualLines(tc.text, width); got != tc.want {
			t.Errorf("%s: estimateVisualLines = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestCollapseToVisualLines_StaysOnLineBoundaries 折叠必须不切断行。
func TestCollapseToVisualLines_StaysOnLineBoundaries(t *testing.T) {
	// 每行都是完整短句，折叠后每个保留行必须原样出现在结果里。
	logLine := "INFO something happened"
	text := strings.Join(makeRepeat(logLine, 40), "\n")

	got := collapseToVisualLines(text, userBubbleCollapsedLines, userBubbleTextWidth)
	kept := strings.Split(got, "\n")
	if len(kept) > userBubbleCollapsedLines {
		t.Fatalf("kept %d lines, want at most %d", len(kept), userBubbleCollapsedLines)
	}
	for i, line := range kept {
		if line != logLine {
			t.Fatalf("line %d was mutated to %q (collapse must stay on line boundaries)", i, line)
		}
	}
	// 折叠后的内容不能超过预算的视觉行数。
	if got := estimateVisualLines(got, userBubbleTextWidth); got > userBubbleCollapsedLines {
		t.Fatalf("collapsed text is %d visual lines, want at most %d", got, userBubbleCollapsedLines)
	}
}

// TestCollapseToVisualLines_TruncatesOneHugeLine 单行超长也要有界。
//
// 若只按「逻辑行数」判断，粘贴一行 5000 字的 JSON 会因为「只有一行」而
// 绕过折叠，首屏照样被它占满。这里要求它被截断并补省略号。
func TestCollapseToVisualLines_TruncatesOneHugeLine(t *testing.T) {
	huge := strings.Repeat("A", 5000)
	got := collapseToVisualLines(huge, userBubbleCollapsedLines, userBubbleTextWidth)

	if !strings.HasSuffix(got, "…") {
		t.Fatalf("a single over-long line should be truncated with an ellipsis, got %q", tail(got, 40))
	}
	if lines := estimateVisualLines(got, userBubbleTextWidth); lines > userBubbleCollapsedLines {
		t.Fatalf("truncated line is still %d visual lines, want at most %d", lines, userBubbleCollapsedLines)
	}
	if strings.Contains(got, "AAAA…AAAA") {
		t.Fatal("truncation should cut the tail, not punch a hole in the middle")
	}
}

// TestCollapseToVisualLines_KeepsShortTextWhole 短文本不该被改动。
func TestCollapseToVisualLines_KeepsShortTextWhole(t *testing.T) {
	text := "第一行\n第二行\n第三行"
	if got := collapseToVisualLines(text, userBubbleCollapsedLines, userBubbleTextWidth); got != text {
		t.Fatalf("short text changed: %q -> %q", text, got)
	}
}

// TestUserBubbleCollapseThreshold 阈值本身要合理：普通提问不该触发折叠。
func TestUserBubbleCollapseThreshold(t *testing.T) {
	if userBubbleCollapseLines <= userBubbleCollapsedLines {
		t.Fatalf("collapse threshold (%d) must exceed the collapsed line count (%d)",
			userBubbleCollapseLines, userBubbleCollapsedLines)
	}
	// 常见提问形态：几段说明 + 一段代码，不应触发折叠。
	typical := "我遇到一个问题：\n\n1. 改了推理档位\n2. 换了网关\n3. 重启后仍复现\n\n谁能看看？"
	if lines := estimateVisualLines(typical, userBubbleTextWidth); lines > userBubbleCollapseLines {
		t.Fatalf("a typical multi-paragraph question was estimated at %d lines, above the threshold %d",
			lines, userBubbleCollapseLines)
	}
}

// TestHumanizeRunes 折叠入口上的字数文案。
func TestHumanizeRunes(t *testing.T) {
	cases := map[int]string{0: "0 字", 999: "999 字", 1000: "1.0k 字", 2345: "2.3k 字"}
	for in, want := range cases {
		if got := humanizeRunes(in); got != want {
			t.Errorf("humanizeRunes(%d) = %q, want %q", in, got, want)
		}
	}
}

// makeRepeat 返回 n 份 s。
func makeRepeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

// tail 返回 s 的末尾 n 个符文（错误信息用，避免打印整段文本）。
func tail(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}
