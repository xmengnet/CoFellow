package tui

import (
	"strings"
	"testing"
)

// TestRenderMarkdown_CodeFence 代码块原样保留，不解析里面的 Markdown。
//
// 代码里的 `**` 与 `#` 必须原样显示：把它们当 Markdown 会篡改用户
// 正在看的内容。
func TestRenderMarkdown_CodeFence(t *testing.T) {
	md := "```go\nfunc main() {\n  **不是加粗**\n}\n```"
	lines := RenderMarkdown(md, 60, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))

	if !strings.Contains(plain, "┌ go") {
		t.Errorf("应标注代码块语言：\n%s", plain)
	}
	if !strings.Contains(plain, "└") {
		t.Errorf("应有收尾：\n%s", plain)
	}
	if !strings.Contains(plain, "**不是加粗**") {
		t.Errorf("代码内容必须原样保留：\n%s", plain)
	}
}

// TestRenderMarkdown_UnclosedFence 围栏没闭合时补收尾。
//
// 流式输出中间态经常是「围栏开了还没关」，不能让最后一帧看起来
// 像正文漏进了代码块。
func TestRenderMarkdown_UnclosedFence(t *testing.T) {
	lines := RenderMarkdown("```\ncode here", 40, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "└") {
		t.Fatalf("未闭合围栏应补收尾：\n%s", plain)
	}
}

// TestRenderMarkdown_Headings 标题去掉 `#` 并加粗。
func TestRenderMarkdown_Headings(t *testing.T) {
	lines := RenderMarkdown("## 二级标题", 40, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))
	if strings.Contains(plain, "##") {
		t.Errorf("标题不应保留 # 前缀：%q", plain)
	}
	if !strings.Contains(plain, "二级标题") {
		t.Errorf("标题正文丢失：%q", plain)
	}
}

// TestRenderMarkdown_NotAHeading `#标签` 不是标题。
func TestRenderMarkdown_NotAHeading(t *testing.T) {
	lines := RenderMarkdown("#不是标题", 40, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "#不是标题") {
		t.Fatalf("没有空格的 # 不应当标题：%q", plain)
	}
}

// TestRenderMarkdown_Lists 列表符号换成圆点并保留缩进。
func TestRenderMarkdown_Lists(t *testing.T) {
	lines := RenderMarkdown("- 第一项\n  - 嵌套项", 40, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "• 第一项") {
		t.Errorf("应换成圆点：%q", plain)
	}
	if !strings.Contains(plain, "  • 嵌套项") {
		t.Errorf("嵌套应保留缩进：%q", plain)
	}
}

// TestRenderMarkdown_InlineCode 行内代码用醒目色且保留原文。
func TestRenderMarkdown_InlineCode(t *testing.T) {
	lines := RenderMarkdown("执行 `go build` 看看", 40, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))
	if strings.Contains(plain, "`") {
		t.Errorf("行内代码不应保留反引号：%q", plain)
	}
	if !strings.Contains(plain, "go build") {
		t.Errorf("代码内容丢失：%q", plain)
	}
}

// TestRenderMarkdown_BoldBeforeItalic `**` 必须先于 `*` 处理。
//
// 顺序反了会把 `**粗**` 拆成两个空斜体加星号。
func TestRenderMarkdown_BoldBeforeItalic(t *testing.T) {
	lines := RenderMarkdown("这是 **粗体** 文字", 40, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))
	if strings.Contains(plain, "*") {
		t.Errorf("星号应被消化：%q", plain)
	}
	if !strings.Contains(plain, "粗体") {
		t.Errorf("加粗内容丢失：%q", plain)
	}
}

// TestRenderMarkdown_Quote 引用块换成竖线。
func TestRenderMarkdown_Quote(t *testing.T) {
	lines := RenderMarkdown("> 引用内容", 40, DefaultMarkdownStyle())
	plain := StripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "│ 引用内容") {
		t.Fatalf("引用应换竖线：%q", plain)
	}
}

// TestRenderMarkdown_WrapsToWidth 所有行不超过给定宽度。
func TestRenderMarkdown_WrapsToWidth(t *testing.T) {
	md := "## 一个很长的标题用来测试换行行为是否正确\n\n" +
		"这是一段很长很长的正文，需要在终端宽度内正确换行而不能溢出屏幕边界。"
	lines := RenderMarkdown(md, 30, DefaultMarkdownStyle())
	for _, line := range lines {
		if w := StringWidth(line); w > 30 {
			t.Errorf("行宽 %d 超过 30：%q", w, StripANSI(line))
		}
	}
}

// TestRenderDiff_Colors 覆盖 diff 的增删着色。
func TestRenderDiff_Colors(t *testing.T) {
	diff := "@@ -1,3 +1,3 @@\n-old line\n+new line\n context"
	lines := RenderDiff(diff, 60)

	var plus, minus, hunk bool
	for _, line := range lines {
		switch {
		case strings.Contains(line, FgGreen) && strings.Contains(line, "new line"):
			plus = true
		case strings.Contains(line, FgRed) && strings.Contains(line, "old line"):
			minus = true
		case strings.Contains(line, FgCyan) && strings.Contains(line, "@@"):
			hunk = true
		}
	}
	if !plus || !minus || !hunk {
		t.Fatalf("diff 着色不完整：green=%v red=%v hunk=%v\n%v", plus, minus, hunk, lines)
	}
}

// TestRenderDiff_FileHeadersAreGray `+++` / `---` 是文件头不是增删行。
func TestRenderDiff_FileHeadersAreGray(t *testing.T) {
	lines := RenderDiff("+++ b/x.go\n--- a/x.go", 60)
	for _, line := range lines {
		if strings.Contains(line, FgGreen) || strings.Contains(line, FgRed) {
			t.Errorf("文件头不应按增删着色：%q", line)
		}
	}
}

// TestLooksLikeDiff 判定要同时看到块头与增删行。
func TestLooksLikeDiff(t *testing.T) {
	if !looksLikeDiff("@@ -1 +1 @@\n-a\n+b") {
		t.Error("标准 diff 应被识别")
	}
	if looksLikeDiff("---\n普通分隔线\n---") {
		t.Error("只有 --- 不应误判成 diff")
	}
	if looksLikeDiff("+只有加号没有块头") {
		t.Error("没有块头不应误判")
	}
}

// TestStreamingText_UsesMarkdown 流式正文走 Markdown 渲染。
func TestStreamingText_UsesMarkdown(t *testing.T) {
	s := NewStreamingText("")
	s.Append("## 标题\n\n正文")
	lines := s.Render(40)
	plain := StripANSI(strings.Join(lines, "\n"))
	if strings.Contains(plain, "##") {
		t.Errorf("流式正文应走 Markdown 渲染：%q", plain)
	}
}
