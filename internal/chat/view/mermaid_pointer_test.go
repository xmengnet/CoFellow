package view

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/xmengnet/go-mermaid"
)

func TestMermaidImagePointerSelection(t *testing.T) {
	src := "flowchart TD\n A[开始] --> B[结束]\n"
	svg, err := mermaid.Render(src, mermaid.DefaultThemeOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ui.ParseSVG([]byte(svg))
	if err != nil {
		t.Fatal(err)
	}
	w, h := ui.ImageSize(parsed)
	e := &mermaidCacheEntry{
		svgImg: parsed, width: w, height: h,
		plainText: mermaid.PlainText(svg),
		layout:    mermaid.TextSpans(svg),
	}
	tt := ui.NewTester(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		ui.Column(c).Children(func() {
			ui.ScrollHorizontal(c).MaxWidthPercent(100).Children(func() { mermaidImage(c, e, tk) })
		})
	}, int(w)+20, int(h)+20)
	tt.Frame()
	if len(e.layout.Spans) == 0 {
		t.Fatal("no text spans")
	}
	// Drag across the whole picture.
	tt.Press(1, 1)
	tt.Frame()
	tt.Move(w-1, h-1)
	tt.Frame()
	tt.Release(w-1, h-1)
	tt.Frame()
	if e.sel.text == "" {
		t.Fatalf("pointer drag selected nothing (layout %vx%v)", w, h)
	}
	if !contains(e.sel.text, "开始") || !contains(e.sel.text, "结束") {
		t.Fatalf("selection = %q", e.sel.text)
	}

	// Cmd/Ctrl+C while over the picture copies the selected text.
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); !contains(got, "开始") || !contains(got, "结束") {
		t.Fatalf("clipboard = %q", got)
	}

	// Right-click offers the same copy action.
	tt.SetClipboard("")
	tt.RightClickAt(w/2, h/2)
	tt.Frame()
	if err := tt.ChooseMenuItem("复制选中文字"); err != nil {
		t.Fatalf("menu: %v (%v)", err, tt.Menu())
	}
	tt.Frame()
	if got := tt.Clipboard(); !contains(got, "开始") {
		t.Fatalf("menu clipboard = %q", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
