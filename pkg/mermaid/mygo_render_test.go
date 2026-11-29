package mermaid

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestRenderMyGoPNG 用 MyGo 自己的 SVG 光栅器输出 PNG，验证与桌面端一致的渲染路径。
func TestRenderMyGoPNG(t *testing.T) {
	dir := os.Getenv("MERMAID_MYGO_DIR")
	if dir == "" {
		t.Skip("set MERMAID_MYGO_DIR to write MyGo-rasterized PNGs")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range gallerySamples {
		svg, err := Render(src, DefaultThemeOptions(false))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		parsed, err := ui.ParseSVG([]byte(svg))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		w, h := ui.ImageSize(parsed)
		img := parsed.Image(int(w), int(h), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		f.Close()
	}
}
