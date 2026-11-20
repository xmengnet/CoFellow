package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestWindowShellRadiusFollowsWindowState(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	if got := app.windowShellRadius(); got != windowShellRadius {
		t.Fatalf("normal window radius = %v, want %v", got, windowShellRadius)
	}

	app.WindowMaximized = true
	if got := app.windowShellRadius(); got != 0 {
		t.Fatalf("maximized window radius = %v, want 0", got)
	}

	app.WindowMaximized = false
	app.WindowFullScreen = true
	if got := app.windowShellRadius(); got != 0 {
		t.Fatalf("full-screen window radius = %v, want 0", got)
	}
}

func TestWindowShellClipsCornersUntilMaximized(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	img := tt.Image()
	if a := img.RGBAAt(0, 0).A; a != 0 {
		t.Fatalf("normal window corner alpha = %d, want transparent", a)
	}
	if a := img.RGBAAt(20, 20).A; a == 0 {
		t.Fatal("normal window must still paint inside the rounded shell")
	}
	if top, inside := img.RGBAAt(590, 0), img.RGBAAt(590, 2); top == inside {
		t.Fatal("normal window must draw a visible outer border")
	}

	app.WindowMaximized = true
	tt.Frame()
	img = tt.Image()
	if a := img.RGBAAt(0, 0).A; a == 0 {
		t.Fatal("maximized window corner must be square and painted")
	}
	if top, inside := img.RGBAAt(590, 0), img.RGBAAt(590, 2); top != inside {
		t.Fatal("maximized window must not keep the outer border")
	}
}

func TestWindowShellOutlineStaysVisibleInBothThemes(t *testing.T) {
	for _, dark := range []bool{true, false} {
		app := NewChatApp(nil, nil, nil, nil)
		tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: dark})
		tt.Frame()

		img := tt.Image()
		top, inside := img.RGBAAt(590, 0), img.RGBAAt(590, 2)
		delta := max(
			shellAbsInt(int(top.R)-int(inside.R)),
			shellAbsInt(int(top.G)-int(inside.G)),
			shellAbsInt(int(top.B)-int(inside.B)),
		)
		if delta < 24 {
			t.Fatalf("dark=%v: outer border contrast = %d, want at least 24", dark, delta)
		}
	}
}

func shellAbsInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
