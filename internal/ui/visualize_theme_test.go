package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/chat/model"
)

func TestInjectHTMLTheme(t *testing.T) {
	tk := &theme.Tokens{
		Dark:              true,
		BgLayout:          ui.RGB(1, 2, 3),
		Text:              ui.RGB(4, 5, 6),
		BgElevated:        ui.RGB(7, 8, 9),
		BorderSecondary:   ui.RGB(10, 11, 12),
		Primary:           ui.RGB(13, 14, 15),
		PrimaryForeground: ui.RGB(16, 17, 18),
		FillTertiary:      ui.RGB(19, 20, 21),
		TextSecondary:     ui.RGB(22, 23, 24),
	}
	out := injectHTMLTheme("<html><head></head><body></body></html>", tk)
	for _, want := range []string{
		"color-scheme:dark",
		"--background:rgba(1,2,3,1.000)",
		"--foreground:rgba(4,5,6,1.000)",
		"--primary:rgba(13,14,15,1.000)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if got := injectHTMLTheme("<div>x</div>", nil); got != "<div>x</div>" {
		t.Fatalf("nil theme must leave html unchanged: %q", got)
	}
}

func TestSVGHTMLDocumentTheme(t *testing.T) {
	tk := &theme.Tokens{Dark: true, BgLayout: ui.RGB(1, 2, 3), Text: ui.RGB(4, 5, 6)}
	out := svgHTMLDocument(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`, tk)
	if !strings.Contains(out, "color-scheme:dark") || !strings.Contains(out, "--background:rgba(1,2,3,1.000)") {
		t.Fatalf("theme vars missing: %q", out)
	}
	if !strings.Contains(out, "background:var(--background,transparent)") {
		t.Fatalf("background var missing: %q", out)
	}
}

func TestExpandCollapseVisualize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chart.html")
	if err := os.WriteFile(path, []byte("<div>hi</div>"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &ChatApp{}
	m := &ChatMessageItem{ID: 1}
	ref := model.VisualizeRef{Path: path, Offset: 10}

	app.expandVisualize(m, ref, nil)
	if app.expandedVisualize == nil {
		t.Fatal("expanded state missing")
	}
	if app.expandedVisualize.Key != visualizeKey(m, ref) {
		t.Fatalf("key = %q", app.expandedVisualize.Key)
	}
	if app.expandedVisualize.Err == "" {
		t.Fatal("without a window, expand must record an error")
	}

	app.collapseExpandedVisualize()
	if app.expandedVisualize != nil {
		t.Fatal("collapse must clear the state")
	}
}

func TestVisualizeKeyUnique(t *testing.T) {
	m := &ChatMessageItem{ID: 7}
	a := visualizeKey(m, model.VisualizeRef{Path: "/a.html", Offset: 1})
	b := visualizeKey(m, model.VisualizeRef{Path: "/b.html", Offset: 2})
	if a == b {
		t.Fatalf("keys must differ: %q", a)
	}
}
