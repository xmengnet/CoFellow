package flow

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// TestRenderLoginSample is the visual acceptance case: it must lay out like
// Mermaid's dagre engine, with no route crossing a node.
func TestRenderLoginSample(t *testing.T) {
	d, err := Parse(loginSample)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	th := render.DefaultTheme(false)
	th.FontSize = 13
	svg, err := Render(d, th)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ParseSVG: %v\n%s", err, svg)
	}
	writeArtifact(t, "flow-login.svg", svg)
}

func TestRenderGallery(t *testing.T) {
	cases := map[string]string{
		"shapes": `flowchart LR
    A[矩形] --> B(圆角)
    B --> C([胶囊])
    C --> D[[子程序]]
    D --> E{菱形}
    E --> F{{六角形}}
    F --> G[(数据库)]
    G --> H((圆))
    H --> I(((双圆)))
    I --> J[/平行四边形/]
    J --> K[\反平行四边形\]
    K --> L[/梯形\]
    L --> M[\反梯形/]
    M --> N>不对称]
`,
		"subgraph": `flowchart TD
    A[入口] --> B[准备]
    subgraph outer["外层容器"]
        B --> C[处理一]
        subgraph inner["内层容器"]
            C --> D[处理二]
            D --> E[处理三]
        end
        E --> F[汇总]
    end
    F --> G[出口]
`,
		"styles": `flowchart TD
    A[开始] --> B{判断}
    B -->|是| C[成功]
    B -->|否| D[失败]
    classDef ok fill:#d4edda,stroke:#2e7d32,color:#1b5e20
    class C ok
    style D fill:#ffe0b2,stroke:#e65100
    linkStyle 1 stroke:#c00,stroke-width:2px
`,
		"lr": `flowchart LR
    A[请求] --> B[校验]
    B --> C{通过?}
    C -->|是| D[处理]
    C -->|否| E[拒绝]
`,
	}
	for name, src := range cases {
		d, err := Parse(src)
		if err != nil {
			t.Errorf("%s: Parse: %v", name, err)
			continue
		}
		svg, err := Render(d, render.DefaultTheme(false))
		if err != nil {
			t.Errorf("%s: Render: %v", name, err)
			continue
		}
		if _, err := ui.ParseSVG([]byte(svg)); err != nil {
			t.Errorf("%s: ParseSVG: %v", name, err)
			continue
		}
		writeArtifact(t, "flow-"+name+".svg", svg)
	}
}

func writeArtifact(t *testing.T, name, data string) {
	t.Helper()
	dir := os.Getenv("MERMAID_ARTIFACT_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "cofellow-mermaid")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}
