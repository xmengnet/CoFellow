package mermaid

import "fmt"

// Render 将 Mermaid 源码转换为美观的 SVG 字符串。
//
// 当前支持的图类型：flowchart/graph、sequenceDiagram、classDiagram、
// stateDiagram(-v2)、erDiagram、pie、gantt。其余图表类型返回
// ErrUnsupportedChartType，交由调用方平滑降级为代码块。
func Render(src string, theme ThemeOptions) (string, error) {
	body, title := stripFrontmatter(src)

	cfg := DefaultLayoutConfig()
	if theme.FontSize > 0 {
		cfg.FontSize = theme.FontSize
	}
	cfg.Title = title

	switch DetectKind(body) {
	case KindSequence:
		return renderSequence(body, title, theme)
	case KindClass:
		return renderClassDiagram(body, title, theme, cfg)
	case KindState:
		return renderStateDiagram(body, title, theme, cfg)
	case KindER:
		return renderERDiagram(body, title, theme, cfg)
	case KindPie:
		return renderPie(body, title, theme, cfg)
	case KindGantt:
		return renderGantt(body, title, theme, cfg)
	}

	if name, ok := unsupportedChartName(body); ok {
		return "", fmt.Errorf("%w: %s", ErrUnsupportedChartType, name)
	}
	return renderFlowchart(body, title, theme, cfg)
}

// renderFlowchart 是 flowchart/graph 的渲染入口。
func renderFlowchart(src, title string, theme ThemeOptions, cfg LayoutConfig) (string, error) {
	g, err := Parse(src)
	if err != nil {
		return "", err
	}
	layout := Layout(g, cfg)
	return RenderSVG(layout, theme), nil
}
