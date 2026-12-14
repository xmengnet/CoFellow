package classdiagram

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

func TestVisualClass(t *testing.T) {
	src := `classDiagram
    class Animal {
        +String name
        +int age
        +makeSound() void
    }
    class Dog {
        +String breed
        +bark() void
    }
    class Owner {
        +String name
    }
    Animal <|-- Dog
    Owner "1" --> "0..*" Dog : owns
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
	os.WriteFile("/tmp/cofellow-mermaid/class.svg", []byte(svg), 0o644)
}
