package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

const testSVGDocument = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="120" viewBox="0 0 200 120"><rect width="200" height="120" fill="#22c55e"/><circle cx="100" cy="60" r="30" fill="#ef4444"/></svg>`

func writeTestSVG(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestSidePaneSVGPreviewAndSource(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false
	app.OpenSidePane()

	dir := t.TempDir()
	path := filepath.Join(dir, "logo.svg")
	writeTestSVG(t, path, testSVGDocument)
	app.OpenFileTab(path, "")

	data := app.SidePaneTabs[0].Data.(*FileTabData)
	if data.SVG == nil {
		t.Fatalf("expected valid SVG to parse, got error %q", data.SVGError)
	}
	if data.SVGSource {
		t.Fatalf("valid SVG must open in preview mode by default")
	}
	if w, h := data.SVG.Size(); w <= 0 || h <= 0 {
		t.Fatalf("parsed SVG has invalid size %vx%v", w, h)
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	if !tt.HasText("SVG 预览 logo.svg") && !tt.HasText("SVG 预览 logo.svg") {
		t.Fatalf("expected SVG preview image label")
	}
	if !tt.HasText("预览") || !tt.HasText("源码") {
		t.Fatalf("expected svg view switch labels")
	}
	if !tt.HasText("SVG") {
		t.Fatalf("expected SVG badge in header")
	}

	preview := tt.Image()
	greenFound := false
	redFound := false
	for y := 0; y < preview.Bounds().Dy(); y++ {
		for x := 0; x < preview.Bounds().Dx(); x++ {
			r, g, b, a := preview.At(x, y).RGBA()
			switch {
			case g > 0x7c00 && r < 0x6000 && b < 0x6000 && a > 0xc000:
				greenFound = true
			case r > 0xa000 && g < 0x6000 && b < 0x6000 && a > 0xc000:
				redFound = true
			}
		}
	}
	if !greenFound || !redFound {
		t.Fatalf("expected preview pixels for SVG rect and circle, green=%v red=%v", greenFound, redFound)
	}

	beforeSource := preview
	if err := tt.Click("SVG 源码"); err != nil {
		t.Fatalf("failed to click svg source: %v", err)
	}
	tt.Frame()
	if !tt.HasText(`<svg`) || !tt.HasText(`fill="#22c55e"`) {
		t.Fatalf("expected source text after switching to source mode")
	}
	if !data.SVGSource {
		t.Fatalf("expected source mode to be persisted on FileTabData")
	}
	afterSource := tt.Image()
	if sameSVGTestImage(beforeSource, afterSource) {
		t.Fatalf("switching to source did not change the rendered frame")
	}
}

func TestSidePaneSVGFallbackToSourceForInvalidDocument(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false
	app.OpenSidePane()

	dir := t.TempDir()
	path := filepath.Join(dir, "broken.svg")
	writeTestSVG(t, path, "this file is not an SVG document")
	app.OpenFileTab(path, "")

	data := app.SidePaneTabs[0].Data.(*FileTabData)
	if data.SVG != nil {
		t.Fatalf("invalid SVG must not produce a preview image")
	}
	if !data.SVGSource || data.SVGError == "" {
		t.Fatalf("invalid SVG must fall back to source with an error, source=%v error=%q", data.SVGSource, data.SVGError)
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	if !tt.HasText("SVG 解析失败，已回退为源码") {
		t.Fatalf("expected localized SVG parse failure notice")
	}
	if !tt.HasText("this file is not an SVG document") {
		t.Fatalf("expected broken SVG source to remain visible")
	}
	if _, ok := tt.Find("SVG 预览 broken.svg"); ok {
		t.Fatalf("invalid SVG must not expose a preview image label")
	}
}

func TestSidePaneSVGUsesDiskSourceOverNumberedToolOutput(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false
	app.OpenSidePane()

	dir := t.TempDir()
	path := filepath.Join(dir, "icon.svg")
	writeTestSVG(t, path, testSVGDocument)
	numbered := "     1\t" + testSVGDocument + "\n"
	app.OpenFileTab(path, numbered)

	data := app.SidePaneTabs[0].Data.(*FileTabData)
	if data.SVG == nil {
		t.Fatalf("disk source should parse despite numbered tool output: %q", data.SVGError)
	}
	if strings.HasPrefix(strings.TrimSpace(data.Content), "1\t") {
		t.Fatalf("numbered tool output leaked into the SVG source")
	}
	if data.Content != testSVGDocument {
		t.Fatalf("expected disk SVG source to win over tool output")
	}
}

func TestSidePaneSVGReusesTabAndRefreshesContent(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false
	app.OpenSidePane()

	dir := t.TempDir()
	path := filepath.Join(dir, "refresh.svg")
	writeTestSVG(t, path, testSVGDocument)
	app.OpenFileTab(path, "")
	if len(app.SidePaneTabs) != 1 {
		t.Fatalf("expected one SVG tab, got %d", len(app.SidePaneTabs))
	}

	updated := `<svg xmlns="http://www.w3.org/2000/svg" width="80" height="80"><rect width="80" height="80" fill="#3b82f6"/></svg>`
	writeTestSVG(t, path, updated)
	app.OpenFileTab(path, "")
	if len(app.SidePaneTabs) != 1 {
		t.Fatalf("reopening the same path must reuse its tab, got %d", len(app.SidePaneTabs))
	}
	data := app.SidePaneTabs[0].Data.(*FileTabData)
	if data.Content != updated {
		t.Fatalf("reopened tab kept stale SVG content")
	}
	if w, _ := data.SVG.Size(); w != 80 {
		t.Fatalf("reopened tab kept stale SVG parse result: width %v", w)
	}
}

func TestMarkdownSVGCodeBlockRendersPreview(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "画一个图", Done: true},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			Text: "下面是矢量图：\n\n```svg\n" + testSVGDocument + "\n```\n\n结束。",
		},
	}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "SVG 矢量图") {
		t.Fatalf("expected SVG code block card title, got: %q", tt.Texts())
	}
	if strings.Contains(joined, testSVGDocument) {
		t.Fatalf("valid SVG code block should not leak raw XML into text: %q", tt.Texts())
	}

	img := tt.Image()
	greenFound := false
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			_, g, _, a := img.At(x, y).RGBA()
			if g > 0x7c00 && a > 0xc000 {
				greenFound = true
				break
			}
		}
	}
	if !greenFound {
		t.Fatalf("expected markdown SVG preview to paint pixels")
	}
}

func TestMarkdownSVGCodeBlockFallsBackOnInvalidXML(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "坏图", Done: true},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			Text: "如下：\n\n```svg\nnot an svg document\n```\n\n完毕。",
		},
	}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "not an svg document") {
		t.Fatalf("invalid SVG code block should fall back to source text, got: %q", tt.Texts())
	}
	if strings.Contains(joined, "SVG 矢量图") {
		t.Fatalf("invalid SVG must not show the preview card")
	}
}

func TestSidePaneSVGThemeSwitchKeepsPreview(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false
	app.OpenSidePane()

	dir := t.TempDir()
	path := filepath.Join(dir, "themed.svg")
	writeTestSVG(t, path, `<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><style>
		:root { --fill: white; }
		@media (prefers-color-scheme: dark) { :root { --fill: #111827; } }
		rect { fill: var(--fill); }
	</style><rect width="120" height="80"/></svg>`)
	app.OpenFileTab(path, "")

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	light := tt.Image()
	lightPixel := light.RGBAAt(500, 400)

	tt.SetDark(true)
	tt.Frame()
	dark := tt.Image()
	darkPixel := dark.RGBAAt(500, 400)
	if lightPixel == darkPixel {
		t.Fatalf("expected SVG media query to follow theme, both pixels %v", lightPixel)
	}
	if darkPixel.R > darkPixel.G && darkPixel.G < 80 {
		t.Fatalf("expected dark SVG fill, got %v", darkPixel)
	}
}

func TestSidePaneSVGPreviewOnVeryWideWindow(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false
	app.OpenSidePane()
	app.SidePaneWidth = 200

	dir := t.TempDir()
	path := filepath.Join(dir, "wide.svg")
	writeTestSVG(t, path, `<svg xmlns="http://www.w3.org/2000/svg" width="6000" height="300"><rect width="6000" height="300" fill="#f97316"/></svg>`)
	app.OpenFileTab(path, "")

	tt := ui.NewTester(app.View, 6000, 900)
	tt.Frame()
	img := tt.Image()
	found := false
	for y := 0; y < img.Bounds().Dy() && !found; y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if r > 0xc000 && g > 0x6000 && g < 0xa000 && b < 0x5000 && a > 0xc000 {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("expected oversized SVG to stay visible under the 4096px raster limit")
	}
}

func sameSVGTestImage(a, b *image.RGBA) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	for y := 0; y < a.Bounds().Dy(); y++ {
		for x := 0; x < a.Bounds().Dx(); x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				return false
			}
		}
	}
	return true
}
