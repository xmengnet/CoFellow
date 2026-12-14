package pie

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// TestRenderPNG rasterises the sample charts with MyGo's own SVG renderer so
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
		cfg  Config
	}{
		"pie":          {src: "pie title Pets adopted by volunteers\n\"Dogs\" : 386\n\"Cats\" : 85\n\"Rats\" : 15\n"},
		"pie-showdata": {src: "pie showData title Traffic sources\n\"Direct\" : 45\n\"Search\" : 30\n\"Social\" : 20\n\"Other\" : 5\n"},
		"pie-donut": {
			src: "pie title Budget\n\"Rent\" : 40\n\"Food\" : 25\n\"Fun\" : 35\n",
			cfg: Config{DonutHole: 0.5, LegendPosition: "right"},
		},
		"pie-dark": {
			src:  "pie showData title Traffic sources\n\"Direct\" : 45\n\"Search\" : 30\n\"Social\" : 20\n\"Other\" : 5\n",
			dark: true,
		},
	}
	for name, c := range cases {
		d, err := Parse(c.src)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		d.Config = c.cfg
		th := render.DefaultTheme(c.dark)
		th.Background = "#ffffff"
		bg := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		if c.dark {
			th.Background = "#161b22"
			bg = color.NRGBA{R: 0x16, G: 0x1b, B: 0x22, A: 255}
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
