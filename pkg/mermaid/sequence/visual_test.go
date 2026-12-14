package sequence

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

func TestVisualSequence(t *testing.T) {
	src := `sequenceDiagram
    autonumber
    actor U as 用户
    participant C as 客户端
    participant S as 服务端
    participant DB as 数据库
    U->>C: 点击提交
    C->>+S: POST /api/orders
    S->>DB: 写入订单
    DB-->>S: OK
    Note over S,DB: 订单落库完成
    S-->>-C: 201 Created
    C-->>U: 显示成功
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
	os.WriteFile("/tmp/cofellow-mermaid/sequence.svg", []byte(svg), 0o644)
}
