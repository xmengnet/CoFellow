package gantt

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// TestRenderPNG rasterises the sample diagrams with MyGo's own SVG renderer so
// the result can be eyeballed. It only runs when COFELLOW_MERMAID_PNG_DIR is
// set, like the desktop engine's PNG dump.
func TestRenderPNG(t *testing.T) {
	dir := os.Getenv("COFELLOW_MERMAID_PNG_DIR")
	if dir == "" {
		t.Skip("set COFELLOW_MERMAID_PNG_DIR to write rendered PNGs")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		src  string
		dark bool
	}{
		"gantt": {sample, false},
		"gantt-states": {`gantt
    dateFormat YYYY-MM-DD
    axisFormat %b %d
    excludes weekends
    section Design
    Research      :done, r1, 2014-01-06, 5d
    Spec          :active, s1, after r1, 4d
    section Build
    Implementation:crit, i1, after s1, 10d
    Tests         :t1, after i1, 5d
    section Ship
    Release       :milestone, m1, after t1, 0d
`, false},
		"gantt-dark": {sample, true},
	}
	for name, c := range cases {
		d, err := Parse(c.src)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		th := render.DefaultTheme(c.dark)
		th.Background = "#ffffff"
		if c.dark {
			th.Background = "#161b22"
		}
		svg, err := Render(d, th)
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
		bg := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		if c.dark {
			bg = color.NRGBA{R: 0x16, G: 0x1b, B: 0x22, A: 255}
		}
		img := parsed.Image(int(w), int(h), bg)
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
