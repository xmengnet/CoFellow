package mermaid

import "fmt"

// Render 将 Mermaid 源码转换为 SVG 字符串。
//
// 支持的图类型：flowchart/graph、sequenceDiagram、classDiagram、
// stateDiagram(-v2)、erDiagram、pie、gantt。其余图表类型返回
// ErrUnsupportedChartType，交由调用方平滑降级为代码块。
//
// 渲染管线是 mermaid@12.4.1 + dagre-d3-es 7.0.14 的纯 Go 自研移植。
// 解析或排版失败（包括极端输入触发的 panic）都返回 error，绝不把
// 半成品 SVG 交给调用方。
func Render(src string, theme ThemeOptions) (svg string, err error) {
	defer func() {
		if r := recover(); r != nil {
			svg = ""
			err = fmt.Errorf("mermaid: render panic: %v", r)
		}
	}()
	body, title := stripFrontmatter(src)
	return renderNew(body, title, theme)
}
