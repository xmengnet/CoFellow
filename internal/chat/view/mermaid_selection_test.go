package view

import (
	"strings"
	"testing"

	"github.com/xmengnet/go-mermaid"
)

func TestMermaidSelectionDragAndClick(t *testing.T) {
	e := &mermaidCacheEntry{layout: mermaid.TextLayout{
		Width: 100, Height: 100,
		Spans: []mermaid.TextSpan{
			{X: 10, Y: 10, W: 20, H: 12, Text: "开始"},
			{X: 10, Y: 30, W: 20, H: 12, Text: "结束"},
			{X: 60, Y: 10, W: 20, H: 12, Text: "旁支"},
		},
	}}
	e.sel.selecting = true
	e.sel.ax, e.sel.ay = 0, 0
	e.sel.cx, e.sel.cy = 40, 45
	e.updateSelection(1, 1)
	if got := e.sel.text; got != "开始\n结束" {
		t.Fatalf("drag selected %q", got)
	}
	if len(e.sel.rects) != 2 {
		t.Fatalf("rects = %d", len(e.sel.rects))
	}

	// A click without a drag selects the run under the pointer.
	e.sel.ax, e.sel.ay = 65, 15
	e.sel.cx, e.sel.cy = 65, 15
	e.updateSelection(1, 1)
	if got := e.sel.text; got != "旁支" {
		t.Fatalf("click selected %q", got)
	}

	// The layer scales with the displayed image size.
	e.sel.ax, e.sel.ay = 0, 0
	e.sel.cx, e.sel.cy = 80, 90
	e.updateSelection(2, 2)
	if got := e.sel.text; got != "开始\n结束" {
		t.Fatalf("scaled drag selected %q", got)
	}
	if !strings.Contains(e.sel.text, "开始") {
		t.Fatalf("unexpected selection %q", e.sel.text)
	}
}
