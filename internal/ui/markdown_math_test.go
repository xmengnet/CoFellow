package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定标定公式接线（docs/ui/math-rendering-spec.md §6 P0 验收）：
// 公式必须被渲染成元素，而不是把 TeX 源码原样吐出来。
//
// 判定手段：渲染一帧后读 ui.Texts()。
// 改造前 `$E=mc^2$` 显示成字符串本身、`\[...\]` 与 $$...$$ 显示成去掉分隔符的 TeX；
// 改造后公式是 RoleImage 元素，文字取样里不再出现 TeX 源码。

// renderAssistantText 渲染一条已完成的 assistant 消息，返回该帧的全部文本。
func renderAssistantText(t *testing.T, text string) []string {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问题", Done: true},
		{ID: 2, Role: types.RoleAssistant, Text: text, Done: true},
	}
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: false})
	tt.Frame()
	return tt.Texts()
}

// containsTeX 判断取样文本里是否还残留着原始 TeX 片段。
func containsTeX(texts []string, needle string) bool {
	for _, s := range texts {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// 行内公式不得以 `$x^2$` 原文出现。
func TestMathInlineIsRendered(t *testing.T) {
	texts := renderAssistantText(t, "能量满足 $E=mc^2$ 这一关系。")
	if containsTeX(texts, "E=mc^2") {
		t.Fatalf("inline TeX leaked as text: %q", texts)
	}
	// 正文其余部分必须完好。
	if !containsTeX(texts, "能量满足") {
		t.Fatalf("surrounding text lost: %q", texts)
	}
}

// 块级公式不得以 `\int_0^1 x^2 dx` 原文出现（改造前是等宽灰字）。
func TestMathDisplayIsRendered(t *testing.T) {
	texts := renderAssistantText(t, "积分如下：\n\n$$\n\\int_0^1 x^2 \\, dx = \\frac{1}{3}\n$$\n\n完毕。")
	if containsTeX(texts, "\\int_0^1") || containsTeX(texts, "\\frac{1}{3}") {
		t.Fatalf("display TeX leaked as text: %q", texts)
	}
	if !containsTeX(texts, "积分如下") || !containsTeX(texts, "完毕") {
		t.Fatalf("surrounding text lost: %q", texts)
	}
}

// 与 §5.1 对齐：装了公式回调后，表格/任务列表不能被顺手关掉。
func TestMathDoesNotBreakGfmExtensions(t *testing.T) {
	texts := renderAssistantText(t, "| 列A | 列B |\n| --- | --- |\n| a | b |\n\n- [x] 已完成\n- [ ] 待办\n\n> [!NOTE]\n> 提醒\n\n行内 $a+b$ 也正常。")
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "列A") || !strings.Contains(joined, "列B") {
		t.Fatalf("table content lost: %q", texts)
	}
	if !strings.Contains(joined, "已完成") || !strings.Contains(joined, "待办") {
		t.Fatalf("task list lost: %q", texts)
	}
	if !strings.Contains(joined, "提醒") {
		t.Fatalf("alert content lost: %q", texts)
	}
	if strings.Contains(joined, "a+b") {
		t.Fatalf("inline TeX leaked inside mixed doc: %q", texts)
	}
}

// 标定「无回调就会吐 TeX」这个前提：确认测试装置真的能看见差异，
// 否则上面三条断言可能因为取样不到而假通过。
//
// 必须在渲染回调内取 options：mygo 的 Context 只在帧内有效，
// 帧结束后 theme.TokensOf 会解引用已释放的运行时。
func TestMathOptionsCarryCallbacks(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	var (
		built      bool
		mathCb     bool
		inlineCb   bool
		extensions bool
	)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		opts := app.markdownOptions(c)
		built = true
		mathCb = opts.Math != nil
		inlineCb = opts.InlineMath != nil
		extensions = opts.Extensions != 0
		ui.Text(c, "probe")
	}, 400, 200, ui.TesterOptions{})
	tt.Frame()
	if !built {
		t.Fatal("tester did not build a frame")
	}
	if !mathCb {
		t.Fatal("block math callback not wired")
	}
	if !inlineCb {
		t.Fatal("inline math callback not wired")
	}
	if !extensions {
		t.Fatal("Extensions must be explicit to keep GFM extensions")
	}
}
