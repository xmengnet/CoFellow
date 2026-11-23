package mermaid

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRenderFullPipeline(t *testing.T) {
	src := `graph TD
    A[客户端] -->|请求| B(网关)
    B --> C{鉴权通过?}
    C -->|是| D[(数据库)]
    C -->|否| E([拒绝访问])
`
	svg, err := Render(src, DefaultThemeOptions(false))
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	if !strings.HasPrefix(svg, "<svg") {
		t.Errorf("expected SVG prefix, got: %s", svg[:50])
	}
	if !strings.Contains(svg, "客户端") || !strings.Contains(svg, "网关") || !strings.Contains(svg, "数据库") {
		t.Errorf("SVG missing node labels")
	}
	if !strings.Contains(svg, "请求") || !strings.Contains(svg, "鉴权通过?") {
		t.Errorf("SVG missing edge labels")
	}
	if !strings.Contains(svg, "mermaid-arrow") {
		t.Errorf("SVG missing marker definition")
	}

	// 验证 MyGo 原生引擎能成功解析该 SVG
	parsedSVG, err := ui.ParseSVG([]byte(svg))
	if err != nil {
		t.Fatalf("MyGo ParseSVG failed: %v", err)
	}
	_ = parsedSVG

	// 验证深色模式下的 SVG 正常生成与解析
	darkSVG, err := Render(src, DefaultThemeOptions(true))
	if err != nil {
		t.Fatalf("Render dark mode failed: %v", err)
	}
	if !strings.Contains(darkSVG, "#1f242c") {
		t.Errorf("Dark SVG missing dark node fill")
	}
	if _, err := ui.ParseSVG([]byte(darkSVG)); err != nil {
		t.Fatalf("MyGo ParseSVG for dark SVG failed: %v", err)
	}
}

func TestRenderWithBreaksAndSpecialChars(t *testing.T) {
	src := `graph LR
    A["多行文本<br/>第二行说明"] -->|特殊符号 & 流程| B{是否通过?}
`
	svg, err := Render(src, DefaultThemeOptions(false))
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if !strings.Contains(svg, "第二行说明") || !strings.Contains(svg, "&amp;") {
		t.Errorf("expected escaped text in SVG, got: %s", svg)
	}
}

func TestRenderComplexFlowchartWithSubgraphsAndClasses(t *testing.T) {
	src := `flowchart TD
    A([用户发起任务]) --> B{任务复杂度判断}
    B -->|简单单步| C[主 Agent 直接执行]
    B -->|复杂多步| D[[创建子 Agent]]

    subgraph 子Agent执行上下文["子 Agent 隔离上下文"]
        direction TB
        D --> E[只读探索 / 代码检索]
        E --> F{信息是否充分}
        F -->|否| E
        F -->|是| G[产出精简结论]
    end

    G --> H[结果回传主 Agent]
    C --> I[(汇总上下文)]
    H --> I
    I --> J{是否需要落盘}
    J -->|是| K[写入文件 / 执行命令]
    J -->|否| L[直接回复用户]
    K --> L
    L --> M((任务结束))

    classDef hot fill:#ffe0b2,stroke:#e65100,stroke-width:1px
    class B,F,J hot
`

	svg, err := Render(src, DefaultThemeOptions(true))
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	// 校验子图标签与容器
	if !strings.Contains(svg, "子 Agent 隔离上下文") {
		t.Errorf("expected subgraph label, got: %s", svg)
	}

	// 校验 subroutine 形状
	if !strings.Contains(svg, "创建子 Agent") {
		t.Errorf("expected subroutine label, got: %s", svg)
	}

	// 校验 classDef 样式应用（#ffe0b2）
	if !strings.Contains(svg, "#ffe0b2") {
		t.Errorf("expected classDef fill #ffe0b2, got: %s", svg)
	}

	// 确保没有出现由于未忽略 direction TB 而产生的额外 direction 节点
	if strings.Contains(svg, "<tspan>direction</tspan>") {
		t.Errorf("direction TB should not be parsed as a node")
	}

	// 验证 MyGo 原生引擎解析成功
	parsed, err := ui.ParseSVG([]byte(svg))
	if err != nil {
		t.Fatalf("MyGo ParseSVG failed: %v", err)
	}
	w, h := ui.ImageSize(parsed)
	if w <= 100 || h <= 100 {
		t.Errorf("invalid SVG dimensions: %.1f x %.1f", w, h)
	}
}
