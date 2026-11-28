package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// TestMarkdownThemeFollowsLobeChat 钉住会话正文的 Lobe Chat 排版：
// 行高 1.6、块距 0.5em、标题只比正文略大、引用条 4px、表格/告警/勾选框
// 用 Lobe 语义令牌着色。这些值对齐 lobe-mygo/pkg/markdown 的 Variant=Chat，
// 要改请连同该组件的比例一起改，别让两端观感漂移。
func TestMarkdownThemeFollowsLobeChat(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	var th *mmd.Theme
	var opts *mmd.Options
	var tk *theme.Tokens
	view := func(c *ui.Context) {
		tk = theme.TokensOf(c)
		opts = app.markdownOptions(c)
		th = opts.Theme
	}
	tt := ui.NewTesterWith(view, 200, 100, ui.TesterOptions{Dark: true})
	tt.Frame()

	if th == nil || tk == nil || opts == nil {
		t.Fatal("markdown theme not sampled")
	}
	if opts.CodeBlock == nil {
		t.Fatal("code blocks must go through the Lobe-style hook")
	}

	if th.FontSize != 14 {
		t.Errorf("body font size = %v, want default 14", th.FontSize)
	}
	if th.LineHeight != 1.6 {
		t.Errorf("line height = %v, want Lobe chat 1.6", th.LineHeight)
	}
	if th.CodeLineHeight != 1.8 {
		t.Errorf("code line height = %v, want Lobe Highlighter 1.8", th.CodeLineHeight)
	}
	if th.CodeBlockPadding != 16/float32(14) {
		t.Errorf("code block padding = %v em, want 16 DIP at 14px body", th.CodeBlockPadding)
	}
	if th.BlockSpacing != 0.5 || th.ItemSpacing != 0.33 {
		t.Errorf("block/item spacing = %v/%v, want Lobe chat 0.5/0.33",
			th.BlockSpacing, th.ItemSpacing)
	}

	wantSizes := [6]float32{1.375, 1.25, 1.125, 1.0625, 1, 1}
	for i, h := range th.Headings {
		if h.Size != wantSizes[i] {
			t.Errorf("heading %d size = %v, want %v (chat headers stay near body size)",
				i+1, h.Size, wantSizes[i])
		}
		if h.Weight != 700 || h.Top != 1 || h.Bottom != 1 {
			t.Errorf("heading %d style = weight %d, room %v/%v, want 700, 1/1",
				i+1, h.Weight, h.Top, h.Bottom)
		}
	}

	if th.QuoteBarWidth != 4 || th.QuoteBar != tk.Border || th.QuoteText != tk.TextSecondary {
		t.Errorf("quote = bar %v wide %v, text %v; want 4, border, text-secondary",
			th.QuoteBarWidth, th.QuoteBar, th.QuoteText)
	}
	if th.Rule != tk.Border {
		t.Errorf("rule color = %v, want border %v", th.Rule, tk.Border)
	}
	if th.TableBorder != tk.BorderSecondary || th.TableHeader != tk.FillQuaternary {
		t.Errorf("table colors = border %v header %v, want %v/%v",
			th.TableBorder, th.TableHeader, tk.BorderSecondary, tk.FillQuaternary)
	}
	if th.TableCellPadding != [2]float32{1, 0.75} {
		t.Errorf("table cell padding = %v, want Lobe chat [1, 0.75]", th.TableCellPadding)
	}

	wantAlerts := [5]ui.Color{tk.Info, tk.Success, tk.Purple, tk.Warning, tk.Error}
	if th.Alerts != wantAlerts {
		t.Errorf("alert colors = %v, want tokens %v", th.Alerts, wantAlerts)
	}
	if th.Checkbox != tk.Primary {
		t.Errorf("checkbox color = %v, want primary %v", th.Checkbox, tk.Primary)
	}
}
