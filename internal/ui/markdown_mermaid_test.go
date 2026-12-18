package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestMermaidOptionsCarryCallbacks 验证 Markdown 选项中正确挂载了 Mermaid 代码块钩子
func TestMermaidOptionsCarryCallbacks(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	var wired bool
	tt := ui.NewTesterWith(func(c *ui.Context) {
		opts := app.markdownOptions(c)
		wired = opts.Code != nil && opts.Code["mermaid"] != nil
		ui.Text(c, "probe")
	}, 400, 200, ui.TesterOptions{})
	tt.Frame()

	if !wired {
		t.Fatal("Code['mermaid'] callback not wired in markdownOptions")
	}
}

// TestMermaidFlowchartIsRendered 验证 Mermaid 流程图被渲染为专用图表卡片
func TestMermaidFlowchartIsRendered(t *testing.T) {
	mermaidDoc := "下面是执行流程：\n\n```mermaid\ngraph TD\nA[开始节点] --> B[完成节点]\n```\n\n以上是全部流程。"
	texts := renderAssistantText(t, mermaidDoc)
	joined := strings.Join(texts, "\n")

	// 流程图卡片应显示标题与工具栏按钮
	if !strings.Contains(joined, "Mermaid 流程图") {
		t.Fatalf("expected 'Mermaid 流程图' in rendered card, got: %q", texts)
	}
	if !strings.Contains(joined, "复制") {
		t.Fatalf("expected '复制' button in rendered card, got: %q", texts)
	}
	if !strings.Contains(joined, "下面是执行流程") || !strings.Contains(joined, "以上是全部流程") {
		t.Fatalf("surrounding text missing: %q", texts)
	}
}

// TestMermaidSequenceIsRendered 验证时序图被渲染为专用图表卡片
func TestMermaidSequenceIsRendered(t *testing.T) {
	doc := "时序如下：\n\n```mermaid\nsequenceDiagram\nAlice->>Bob: Hello\n```\n\n结束。"
	texts := renderAssistantText(t, doc)
	joined := strings.Join(texts, "\n")

	if !strings.Contains(joined, "Mermaid 时序图") {
		t.Fatalf("expected 'Mermaid 时序图' in rendered card, got: %q", texts)
	}
	if strings.Contains(joined, "Alice->>Bob: Hello") {
		t.Fatalf("sequence diagram should not fall back to source code, got: %q", texts)
	}
}

// TestMermaidFallbackOnUnsupported 验证尚未支持的图表语法优雅降级为代码块，不引发 panic
// TestMermaidFallbackOnUnsupported 验证引擎没移植的图类型会降级成代码块。
//
// 用 zenuml 而不是 mindmap：后者在 go-mermaid v0.2.0 已经支持了，拿它当
// 「不支持」的例子会让这条用例随依赖升级悄悄失效（v0.2.0 升级时正是如此）。
// 若将来 zenuml 也被移植，这里会红——那时换一个仍未移植的类型即可。
func TestMermaidFallbackOnUnsupported(t *testing.T) {
	unsupportedDoc := "时序替代：\n\n```mermaid\nzenuml\n  A.method()\n```\n\n结束。"
	texts := renderAssistantText(t, unsupportedDoc)
	joined := strings.Join(texts, "\n")

	if !strings.Contains(joined, "时序替代") || !strings.Contains(joined, "结束") {
		t.Fatalf("surrounding text missing: %q", texts)
	}
	// 降级为 DefaultCodeBlock，源码文本正常展示
	if !strings.Contains(joined, "zenuml") {
		t.Fatalf("expected fallback code block with source text, got: %q", texts)
	}
}

// TestMermaidCardHeightConstraintAndToggle 验证超出默认高度的图表展示展开/收起按钮
func TestMermaidCardHeightConstraintAndToggle(t *testing.T) {
	tallDoc := "流程图：\n\n```mermaid\nflowchart TD\n    A --> B\n    B --> C\n    C --> D\n    D --> E\n    E --> F\n    F --> G\n    G --> H\n    H --> I\n    I --> J\n```\n"

	texts := renderAssistantText(t, tallDoc)
	joined := strings.Join(texts, "\n")

	if !strings.Contains(joined, "Mermaid 流程图") {
		t.Fatalf("expected 'Mermaid 流程图', got: %q", texts)
	}
	// 超出 360px 高度的长流程图应显示「展开」切换按钮
	if !strings.Contains(joined, "展开") {
		t.Fatalf("expected '展开' toggle button for tall diagram, got: %q", texts)
	}
}
