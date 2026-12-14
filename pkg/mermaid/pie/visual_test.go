package pie

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

func TestVisualPie(t *testing.T) {
	src := `pie showData
    title 浏览器份额
    "Chrome" : 62
    "Safari" : 20
    "Edge" : 8
    "Firefox" : 5
    "其他" : 5
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ParseSVG: %v", err)
	}
	os.MkdirAll("/tmp/cofellow-mermaid", 0o755)
	os.WriteFile("/tmp/cofellow-mermaid/pie.svg", []byte(svg), 0o644)
}
