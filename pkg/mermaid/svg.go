package mermaid

import (
	"bytes"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
)

// ThemeOptions SVG 主题配色选项
type ThemeOptions struct {
	Dark         bool
	FontSize     float64
	FontFamily   string
	NodeFill     string
	NodeStroke   string
	TextFill     string
	LineStroke   string
	LineTextFill string
	LineTextBg   string
	Palette      []string // 分类配色（饼图、甘特图、序列图分组等），为空时用内置调色板
}

// DefaultThemeOptions 默认主题参数
func DefaultThemeOptions(dark bool) ThemeOptions {
	if dark {
		return ThemeOptions{
			Dark:         true,
			FontSize:     13,
			FontFamily:   `-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`,
			NodeFill:     "#1f242c",
			NodeStroke:   "#30363d",
			TextFill:     "#e6edf3",
			LineStroke:   "#8b949e",
			LineTextFill: "#cbd5e1",
			LineTextBg:   "#161b22",
		}
	}
	return ThemeOptions{
		Dark:         false,
		FontSize:     13,
		FontFamily:   `-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`,
		NodeFill:     "#ffffff",
		NodeStroke:   "#d0d7de",
		TextFill:     "#1f2328",
		LineStroke:   "#57606a",
		LineTextFill: "#424a53",
		LineTextBg:   "#ffffff",
	}
}

// RenderSVG 将排版结果转为标准矢量 SVG 字符串
func RenderSVG(res *LayoutResult, theme ThemeOptions) string {
	if res == nil || len(res.Nodes) == 0 {
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40"></svg>`
	}

	var b bytes.Buffer
	w, h := res.Width, res.Height
	if w < 100 {
		w = 100
	}
	if h < 40 {
		h = 40
	}

	// SVG 根标签：设置精确的 viewBox 和逻辑尺寸，杜绝内容裁切
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="%.1f %.1f %.1f %.1f" width="%.1f" height="%.1f" style="max-width:100%%;font-family:%s;">`+"\n",
		res.MinX, res.MinY, w, h, w, h, html.EscapeString(theme.FontFamily))

	// Defs: 箭头 / 圆点 / 叉号 Marker 与样式
	fmt.Fprintf(&b, `<defs>
  <marker id="mermaid-arrow" viewBox="0 0 10 10" refX="7" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
    <path d="M 1 2 L 7 5 L 1 8 L 2.5 5 z" fill="%s"/>
  </marker>
  <marker id="mermaid-arrow-thick" viewBox="0 0 10 10" refX="7" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
    <path d="M 0.5 1.5 L 8 5 L 0.5 8.5 L 2 5 z" fill="%s"/>
  </marker>
  <marker id="mermaid-circle" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="9" markerHeight="9" orient="auto-start-reverse">
    <circle cx="5" cy="5" r="3.5" fill="none" stroke="%s" stroke-width="1.6"/>
  </marker>
  <marker id="mermaid-cross" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="9" markerHeight="9" orient="auto-start-reverse">
    <path d="M 2 2 L 8 8 M 8 2 L 2 8" fill="none" stroke="%s" stroke-width="1.8"/>
  </marker>
</defs>
`, theme.LineStroke, theme.LineStroke, theme.LineStroke, theme.LineStroke)

	// 标题：排版阶段已在顶部预留空间
	if strings.TrimSpace(res.Title) != "" {
		titleSize := theme.FontSize * 1.1
		if titleSize <= 0 {
			titleSize = 14.3
		}
		svgText(&b, res.MinX+res.Width/2, res.MinY+10+titleSize*0.55, res.Title, theme.TextFill, titleSize, 600, "middle")
	}

	// 1. 渲染子图容器背景 (Subgraphs)
	for _, sg := range res.Subgraphs {
		renderSubgraph(&b, sg, theme)
	}

	// 2. 渲染连线 (Edges)
	for _, e := range res.Edges {
		renderEdge(&b, e, theme)
	}

	// 3. 渲染节点 (Nodes)
	for _, n := range res.Nodes {
		renderNode(&b, n, res.Classes, theme)
	}

	b.WriteString("</svg>\n")
	return b.String()
}

func renderSubgraph(b *bytes.Buffer, sg *SubgraphLayout, th ThemeOptions) {
	bgFill := "#161b22"
	borderStroke := "#30363d"
	labelFill := "#8b949e"
	if !th.Dark {
		bgFill = "#f8fafc"
		borderStroke = "#cbd5e1"
		labelFill = "#64748b"
	}

	fmt.Fprintf(b, `  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="8" fill="%s" fill-opacity="0.65" stroke="%s" stroke-width="1.2" stroke-dasharray="5,4"/>`+"\n",
		sg.X, sg.Y, sg.Width, sg.Height, bgFill, borderStroke)

	if sg.Subgraph.Label != "" {
		fmt.Fprintf(b, `  <text x="%.1f" y="%.1f" fill="%s" font-size="11.5" font-weight="600">%s</text>`+"\n",
			sg.X+12, sg.Y+18, labelFill, html.EscapeString(sg.Subgraph.Label))
	}
}

func renderEdge(b *bytes.Buffer, e *LayoutEdge, th ThemeOptions) {
	if len(e.Points) < 2 {
		return
	}

	strokeWidth := 1.5
	if e.Edge.Style == EdgeThick {
		strokeWidth = 2.8
	}
	if n, err := strconv.ParseFloat(e.Edge.StrokeWidth, 64); err == nil && n > 0 {
		strokeWidth = n
	}

	dashAttr := ""
	if e.Edge.Style == EdgeDotted {
		dashAttr = ` stroke-dasharray="4,4"`
	}

	lineStroke := th.LineStroke
	if e.Edge.Stroke != "" {
		lineStroke = e.Edge.Stroke
	}

	endMarker := e.Edge.EndMarker
	if endMarker == "" && e.Edge.Arrow {
		endMarker = MarkerArrow
	}
	markerAttr := edgeMarkerAttr(e.Edge.StartMarker, e.Edge.Style == EdgeThick, "start") +
		edgeMarkerAttr(endMarker, e.Edge.Style == EdgeThick, "end")

	// 构建连线 Path（支持共线直连合并与平滑贝塞尔过渡）
	pathData := buildEdgeSVGPath(e.Points, e.IsReversed)

	fmt.Fprintf(b, `  <path d="%s" fill="none" stroke="%s" stroke-width="%.1f"%s%s/>`+"\n",
		pathData, lineStroke, strokeWidth, dashAttr, markerAttr)

	// 渲染连线标签
	if e.Edge.Label != "" && e.LabelWidth > 0 {
		lx := e.LabelPoint.X - e.LabelWidth/2
		ly := e.LabelPoint.Y - e.LabelHeight/2
		// 文本背景衬底
		fmt.Fprintf(b, `  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="4" fill="%s" fill-opacity="0.96" stroke="%s" stroke-width="0.8"/>`+"\n",
			lx, ly, e.LabelWidth, e.LabelHeight, th.LineTextBg, th.NodeStroke)
		fmt.Fprintf(b, `  <text x="%.1f" y="%.1f" fill="%s" font-size="%.1f" text-anchor="middle" dominant-baseline="central">%s</text>`+"\n",
			e.LabelPoint.X, e.LabelPoint.Y, th.LineTextFill, th.FontSize*0.85, html.EscapeString(e.Edge.Label))
	}
}

func renderNode(b *bytes.Buffer, n *LayoutNode, classes map[string]*ClassDef, th ThemeOptions) {
	x := n.X - n.Width/2
	y := n.Y - n.Height/2
	w := n.Width
	h := n.Height

	nodeFill := th.NodeFill
	nodeStroke := th.NodeStroke
	textFill := th.TextFill
	strokeWidth := 1.4

	// 若匹配 classDef 自定义样式
	if n.Node.Class != "" && classes != nil {
		if cd, ok := classes[n.Node.Class]; ok {
			if cd.Fill != "" {
				nodeFill = cd.Fill
			}
			if cd.Stroke != "" {
				nodeStroke = cd.Stroke
			}
			if cd.Color != "" {
				textFill = cd.Color
			} else if isLightHexColor(nodeFill) {
				textFill = "#1a1f2c" // 亮色背景下自动使用暗色文本保证对比度
			}
		}
	}

	// 绘制节点背景与轮廓
	switch n.Node.Shape {
	case ShapeRounded:
		fmt.Fprintf(b, `  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			x, y, w, h, nodeFill, nodeStroke, strokeWidth)
	case ShapeStadium:
		fmt.Fprintf(b, `  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			x, y, w, h, h/2, nodeFill, nodeStroke, strokeWidth)
	case ShapeSubroutine:
		fmt.Fprintf(b, `  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="4" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			x, y, w, h, nodeFill, nodeStroke, strokeWidth)
		fmt.Fprintf(b, `  <line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%.1f"/>`+"\n",
			x+8, y, x+8, y+h, nodeStroke, strokeWidth)
		fmt.Fprintf(b, `  <line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%.1f"/>`+"\n",
			x+w-8, y, x+w-8, y+h, nodeStroke, strokeWidth)
	case ShapeDiamond:
		pTop := fmt.Sprintf("%.1f,%.1f", n.X, y)
		pRight := fmt.Sprintf("%.1f,%.1f", x+w, n.Y)
		pBottom := fmt.Sprintf("%.1f,%.1f", n.X, y+h)
		pLeft := fmt.Sprintf("%.1f,%.1f", x, n.Y)
		fmt.Fprintf(b, `  <polygon points="%s %s %s %s" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			pTop, pRight, pBottom, pLeft, nodeFill, nodeStroke, strokeWidth)
	case ShapeCircle:
		r := w / 2
		fmt.Fprintf(b, `  <circle cx="%.1f" cy="%.1f" r="%.1f" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			n.X, n.Y, r, nodeFill, nodeStroke, strokeWidth)
	case ShapeHexagon:
		inset := w * 0.16
		p1 := fmt.Sprintf("%.1f,%.1f", x+inset, y)
		p2 := fmt.Sprintf("%.1f,%.1f", x+w-inset, y)
		p3 := fmt.Sprintf("%.1f,%.1f", x+w, n.Y)
		p4 := fmt.Sprintf("%.1f,%.1f", x+w-inset, y+h)
		p5 := fmt.Sprintf("%.1f,%.1f", x+inset, y+h)
		p6 := fmt.Sprintf("%.1f,%.1f", x, n.Y)
		fmt.Fprintf(b, `  <polygon points="%s %s %s %s %s %s" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			p1, p2, p3, p4, p5, p6, nodeFill, nodeStroke, strokeWidth)
	case ShapeDoubleCircle:
		fmt.Fprintf(b, `  <circle cx="%.1f" cy="%.1f" r="%.1f" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			n.X, n.Y, w/2, nodeFill, nodeStroke, strokeWidth)
		fmt.Fprintf(b, `  <circle cx="%.1f" cy="%.1f" r="%.1f" fill="none" stroke="%s" stroke-width="%.1f"/>`+"\n",
			n.X, n.Y, math.Max(2, w/2-4), nodeStroke, strokeWidth)
	case ShapeParallelogram:
		skew := math.Min(16, w*0.18)
		p1 := fmt.Sprintf("%.1f,%.1f", x+skew, y)
		p2 := fmt.Sprintf("%.1f,%.1f", x+w, y)
		p3 := fmt.Sprintf("%.1f,%.1f", x+w-skew, y+h)
		p4 := fmt.Sprintf("%.1f,%.1f", x, y+h)
		fmt.Fprintf(b, `  <polygon points="%s %s %s %s" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n", p1, p2, p3, p4, nodeFill, nodeStroke, strokeWidth)
	case ShapeParallelogramAlt:
		skew := math.Min(16, w*0.18)
		p1 := fmt.Sprintf("%.1f,%.1f", x, y)
		p2 := fmt.Sprintf("%.1f,%.1f", x+w-skew, y)
		p3 := fmt.Sprintf("%.1f,%.1f", x+w, y+h)
		p4 := fmt.Sprintf("%.1f,%.1f", x+skew, y+h)
		fmt.Fprintf(b, `  <polygon points="%s %s %s %s" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n", p1, p2, p3, p4, nodeFill, nodeStroke, strokeWidth)
	case ShapeTrapezoid:
		skew := math.Min(16, w*0.18)
		p1 := fmt.Sprintf("%.1f,%.1f", x+skew, y)
		p2 := fmt.Sprintf("%.1f,%.1f", x+w-skew, y)
		p3 := fmt.Sprintf("%.1f,%.1f", x+w, y+h)
		p4 := fmt.Sprintf("%.1f,%.1f", x, y+h)
		fmt.Fprintf(b, `  <polygon points="%s %s %s %s" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n", p1, p2, p3, p4, nodeFill, nodeStroke, strokeWidth)
	case ShapeTrapezoidAlt:
		skew := math.Min(16, w*0.18)
		p1 := fmt.Sprintf("%.1f,%.1f", x, y)
		p2 := fmt.Sprintf("%.1f,%.1f", x+w, y)
		p3 := fmt.Sprintf("%.1f,%.1f", x+w-skew, y+h)
		p4 := fmt.Sprintf("%.1f,%.1f", x+skew, y+h)
		fmt.Fprintf(b, `  <polygon points="%s %s %s %s" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n", p1, p2, p3, p4, nodeFill, nodeStroke, strokeWidth)
	case ShapeAsymmetric:
		inset := math.Min(18, w*0.2)
		p1 := fmt.Sprintf("%.1f,%.1f", x+inset, y)
		p2 := fmt.Sprintf("%.1f,%.1f", x+w, y)
		p3 := fmt.Sprintf("%.1f,%.1f", x+w, y+h)
		p4 := fmt.Sprintf("%.1f,%.1f", x+inset, y+h)
		p5 := fmt.Sprintf("%.1f,%.1f", x, n.Y)
		fmt.Fprintf(b, `  <polygon points="%s %s %s %s %s" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n", p1, p2, p3, p4, p5, nodeFill, nodeStroke, strokeWidth)
	case ShapeCylinder:
		ch := 6.0
		fmt.Fprintf(b, `  <path d="M %.1f %.1f a %.1f %.1f 0 0 0 %.1f 0 a %.1f %.1f 0 0 0 -%.1f 0 v %.1f a %.1f %.1f 0 0 0 %.1f 0 v -%.1f" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			x, y+ch, w/2, ch, w, w/2, ch, w, h-ch*2, w/2, ch, w, h-ch*2, nodeFill, nodeStroke, strokeWidth)
	default: // ShapeRect
		fmt.Fprintf(b, `  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="4" fill="%s" stroke="%s" stroke-width="%.1f"/>`+"\n",
			x, y, w, h, nodeFill, nodeStroke, strokeWidth)
	}

	// 绘制节点内多行居中文本（不对称节点让出左侧尖角）
	textX := n.X
	if n.Node.Shape == ShapeAsymmetric {
		textX += math.Min(18, w*0.2) / 2
	}
	lines := strings.Split(n.Node.Label, "\n")
	lineH := th.FontSize * 1.35
	startY := n.Y - (float64(len(lines)-1)*lineH)/2

	fmt.Fprintf(b, `  <text x="%.1f" y="%.1f" fill="%s" font-size="%.1f" font-weight="500" text-anchor="middle" dominant-baseline="central">`+"\n",
		textX, startY, textFill, th.FontSize)

	for i, l := range lines {
		if i == 0 {
			fmt.Fprintf(b, `    <tspan x="%.1f">%s</tspan>`+"\n", textX, html.EscapeString(l))
		} else {
			fmt.Fprintf(b, `    <tspan x="%.1f" dy="%.1f">%s</tspan>`+"\n", textX, lineH, html.EscapeString(l))
		}
	}
	b.WriteString("  </text>\n")
}

// edgeMarkerAttr 返回 marker-start / marker-end 属性。
func edgeMarkerAttr(m MarkerType, thick bool, pos string) string {
	if m == "" || m == MarkerNone {
		return ""
	}
	switch m {
	case MarkerCircle:
		return ` marker-` + pos + `="url(#mermaid-circle)"`
	case MarkerCross:
		return ` marker-` + pos + `="url(#mermaid-cross)"`
	}
	if thick {
		return ` marker-` + pos + `="url(#mermaid-arrow-thick)"`
	}
	return ` marker-` + pos + `="url(#mermaid-arrow)"`
}

// isLightHexColor 检查颜色是否为高亮度颜色
func isLightHexColor(c string) bool {
	c = strings.TrimPrefix(c, "#")
	if len(c) == 3 {
		c = string([]byte{c[0], c[0], c[1], c[1], c[2], c[2]})
	}
	if len(c) != 6 {
		return false
	}
	var r, g, b int
	_, err := fmt.Sscanf(c, "%02x%02x%02x", &r, &g, &b)
	if err != nil {
		return false
	}
	lum := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
	return lum > 140
}

// buildEdgeSVGPath 生成平滑自然的 SVG 连线路径
func buildEdgeSVGPath(pts []Point, isReversed bool) string {
	if len(pts) < 2 {
		return ""
	}
	if isReversed && len(pts) == 4 {
		p0, p1, p2, p3 := pts[0], pts[1], pts[2], pts[3]
		return fmt.Sprintf("M %.1f %.1f C %.1f %.1f, %.1f %.1f, %.1f %.1f",
			p0.X, p0.Y, p1.X, p1.Y, p2.X, p2.Y, p3.X, p3.Y)
	}

	// 1. 压缩连续共线的直线路段（避免产生一串连续无意义的 L 片段）
	cpts := compressCollinearPoints(pts)
	if len(cpts) == 2 {
		p0, p1 := cpts[0], cpts[1]
		if math.Abs(p0.X-p1.X) < 1.0 || math.Abs(p0.Y-p1.Y) < 1.0 {
			return fmt.Sprintf("M %.1f %.1f L %.1f %.1f", p0.X, p0.Y, p1.X, p1.Y)
		}
		midY := (p0.Y + p1.Y) / 2
		return fmt.Sprintf("M %.1f %.1f C %.1f %.1f, %.1f %.1f, %.1f %.1f",
			p0.X, p0.Y, p0.X, midY, p1.X, midY, p1.X, p1.Y)
	}

	if len(cpts) == 4 {
		p0, p1, p2, p3 := cpts[0], cpts[1], cpts[2], cpts[3]
		if math.Abs(p0.X-p3.X) < 1.0 {
			return fmt.Sprintf("M %.1f %.1f L %.1f %.1f", p0.X, p0.Y, p3.X, p3.Y)
		}
		return fmt.Sprintf("M %.1f %.1f C %.1f %.1f, %.1f %.1f, %.1f %.1f",
			p0.X, p0.Y, p1.X, p1.Y, p2.X, p2.Y, p3.X, p3.Y)
	}

	// 2. 多段平滑拼接：纯垂直/纯水平走直线，拐弯和跨列走平滑贝塞尔
	var segs []string
	segs = append(segs, fmt.Sprintf("M %.1f %.1f", cpts[0].X, cpts[0].Y))
	for i := 0; i < len(cpts)-1; i++ {
		pCurr := cpts[i]
		pNext := cpts[i+1]
		if math.Abs(pCurr.X-pNext.X) < 1.0 || math.Abs(pCurr.Y-pNext.Y) < 1.0 {
			segs = append(segs, fmt.Sprintf("L %.1f %.1f", pNext.X, pNext.Y))
		} else {
			midY := (pCurr.Y + pNext.Y) / 2
			segs = append(segs, fmt.Sprintf("C %.1f %.1f, %.1f %.1f, %.1f %.1f",
				pCurr.X, midY, pNext.X, midY, pNext.X, pNext.Y))
		}
	}
	return strings.Join(segs, " ")
}

func compressCollinearPoints(pts []Point) []Point {
	if len(pts) <= 2 {
		return pts
	}
	res := []Point{pts[0]}
	for i := 1; i < len(pts)-1; i++ {
		prev := res[len(res)-1]
		curr := pts[i]
		next := pts[i+1]
		vert := math.Abs(prev.X-curr.X) < 1.0 && math.Abs(curr.X-next.X) < 1.0
		horiz := math.Abs(prev.Y-curr.Y) < 1.0 && math.Abs(curr.Y-next.Y) < 1.0
		if vert || horiz {
			continue
		}
		res = append(res, curr)
	}
	res = append(res, pts[len(pts)-1])
	return res
}
