package mermaid

import (
	"bytes"
	"fmt"
	"html"
	"strings"
)

// Kind 是 Mermaid 图表类型标识。
type Kind string

const (
	KindFlowchart Kind = "flowchart"
	KindSequence  Kind = "sequenceDiagram"
	KindClass     Kind = "classDiagram"
	KindState     Kind = "stateDiagram"
	KindER        Kind = "erDiagram"
	KindPie       Kind = "pie"
	KindGantt     Kind = "gantt"
)

// DetectKind 读取源码首个有效行判定图表类型。
// 缺省（未写 graph/flowchart 声明）时按流程图处理，保持历史行为。
func DetectKind(src string) Kind {
	body, _ := stripFrontmatter(src)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "sequencediagram"):
			return KindSequence
		case strings.HasPrefix(lower, "classdiagram"):
			return KindClass
		case strings.HasPrefix(lower, "statediagram"):
			return KindState
		case strings.HasPrefix(lower, "erdiagram"):
			return KindER
		case lower == "pie" || strings.HasPrefix(lower, "pie "):
			return KindPie
		case lower == "gantt" || strings.HasPrefix(lower, "gantt "):
			return KindGantt
		}
		return KindFlowchart
	}
	return KindFlowchart
}

// unsupportedChartName 识别尚未实现的图表类型，返回其声明名。
func unsupportedChartName(src string) (string, bool) {
	body, _ := stripFrontmatter(src)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		for _, prefix := range []string{
			"journey", "mindmap", "timeline", "gitgraph",
			"quadrantchart", "xychart", "sankey", "block-beta",
			"packet-beta", "architecture", "requirementdiagram",
			"c4context", "c4container", "c4component", "c4dynamic",
			"c4deployment", "info",
		} {
			if lower == prefix || strings.HasPrefix(lower, prefix+" ") || strings.HasPrefix(lower, prefix+"-") {
				return strings.Fields(line)[0], true
			}
		}
		return "", false
	}
	return "", false
}

// stripFrontmatter 去除 Mermaid YAML Frontmatter 并提取 title。
func stripFrontmatter(src string) (body, title string) {
	lines := strings.Split(src, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i < len(lines) && strings.TrimSpace(lines[i]) == "---" {
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) != "---" {
			j++
		}
		if j < len(lines) {
			for _, l := range lines[i+1 : j] {
				k, v, ok := strings.Cut(l, ":")
				if ok && strings.EqualFold(strings.TrimSpace(k), "title") {
					title = strings.Trim(strings.TrimSpace(v), `"'`)
				}
			}
			i = j + 1
		}
	}
	return strings.Join(lines[i:], "\n"), title
}

// splitTrailingLabel 拆出 "Entity : label" / "Entity: label" 中末尾的关系标签，
// 同时避免切坏 Namespace::Class 这类双冒号标识。
func splitTrailingLabel(s string) (string, string) {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] != ':' {
			continue
		}
		if (i > 0 && s[i-1] == ':') || (i+1 < len(s) && s[i+1] == ':') {
			continue
		}
		rest := s[i+1:]
		if strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t") {
			return strings.TrimSpace(s[:i]), strings.TrimSpace(rest)
		}
	}
	return strings.TrimSpace(s), ""
}

// themePalette 返回饼图 / 甘特图等需要分类配色的默认调色板。
func themePalette(th ThemeOptions) []string {
	if len(th.Palette) > 0 {
		return th.Palette
	}
	if th.Dark {
		return []string{"#4e79a7", "#f28e2b", "#e15759", "#76b7b2", "#59a14f", "#edc948", "#b07aa1", "#ff9da7", "#9c755f", "#bab0ac"}
	}
	return []string{"#4e79a7", "#f28e2b", "#e15759", "#76b7b2", "#59a14f", "#edc948", "#b07aa1", "#ff9da7", "#9c755f", "#bab0ac"}
}

// svgRoot 写入 SVG 根标签（局部坐标从 0,0 开始）。
func svgRoot(b *bytes.Buffer, w, h float64, th ThemeOptions) {
	svgRootBox(b, 0, 0, w, h, th)
}

// svgRootBox 写入带 viewBox 原点的 SVG 根标签（用于复用 Layout 的绝对坐标）。
func svgRootBox(b *bytes.Buffer, minX, minY, w, h float64, th ThemeOptions) {
	if w < 80 {
		w = 80
	}
	if h < 40 {
		h = 40
	}
	fmt.Fprintf(b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="%.1f %.1f %.1f %.1f" width="%.1f" height="%.1f" style="max-width:100%%;font-family:%s;">`+"\n",
		minX, minY, w, h, w, h, html.EscapeString(th.FontFamily))
}

// svgArrowDefs 写入通用箭头 marker 定义。
func svgArrowDefs(b *bytes.Buffer, th ThemeOptions) {
	fmt.Fprintf(b, `<defs>
  <marker id="mermaid-arrow" viewBox="0 0 10 10" refX="7" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
    <path d="M 1 2 L 7 5 L 1 8 L 2.5 5 z" fill="%s"/>
  </marker>
  <marker id="mermaid-arrow-thick" viewBox="0 0 10 10" refX="7" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
    <path d="M 0.5 1.5 L 8 5 L 0.5 8.5 L 2 5 z" fill="%s"/>
  </marker>
</defs>
`, th.LineStroke, th.LineStroke)
}

// svgText 写入单行文本（以 y 为视觉中心）。
func svgText(b *bytes.Buffer, x, y float64, content, fill string, size float64, weight int, anchor string) {
	if content == "" {
		return
	}
	fmt.Fprintf(b, `  <text x="%.1f" y="%.1f" fill="%s" font-size="%.1f" font-weight="%d" text-anchor="%s" dominant-baseline="central">%s</text>`+"\n",
		x, y, fill, size, weight, anchor, html.EscapeString(content))
}

// svgMultilineText 写入以 (x,y) 为整体中心的多行文本。
func svgMultilineText(b *bytes.Buffer, x, y float64, lines []string, fill string, size float64, weight int, anchor string) {
	if len(lines) == 0 {
		return
	}
	lineH := size * 1.35
	startY := y - float64(len(lines)-1)*lineH/2
	writeLines := func() {
		for i, l := range lines {
			yy := startY + float64(i)*lineH
			fmt.Fprintf(b, `  <text x="%.1f" y="%.1f" fill="%s" font-size="%.1f" font-weight="%d" text-anchor="%s" dominant-baseline="central">%s</text>`+"\n",
				x, yy, fill, size, weight, anchor, html.EscapeString(l))
		}
	}
	writeLines()
}

// svgRect 写入矩形。
func svgRect(b *bytes.Buffer, x, y, w, h, rx float64, fill, stroke string, strokeWidth float64) {
	strokeAttr := ""
	if stroke != "" {
		strokeAttr = fmt.Sprintf(` stroke="%s" stroke-width="%.1f"`, stroke, strokeWidth)
	}
	fmt.Fprintf(b, `  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f" fill="%s"%s/>`+"\n",
		x, y, w, h, rx, fill, strokeAttr)
}

func svgLine(b *bytes.Buffer, x1, y1, x2, y2 float64, stroke string, strokeWidth float64, dash string) {
	dashAttr := ""
	if dash != "" {
		dashAttr = fmt.Sprintf(` stroke-dasharray="%s"`, dash)
	}
	fmt.Fprintf(b, `  <line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%.1f"%s/>`+"\n",
		x1, y1, x2, y2, stroke, strokeWidth, dashAttr)
}

func svgCircle(b *bytes.Buffer, cx, cy, r float64, fill, stroke string, strokeWidth float64) {
	strokeAttr := ""
	if stroke != "" {
		strokeAttr = fmt.Sprintf(` stroke="%s" stroke-width="%.1f"`, stroke, strokeWidth)
	}
	fmt.Fprintf(b, `  <circle cx="%.1f" cy="%.1f" r="%.1f" fill="%s"%s/>`+"\n", cx, cy, r, fill, strokeAttr)
}

func svgPolygon(b *bytes.Buffer, points []Point, fill, stroke string, strokeWidth float64) {
	if len(points) == 0 {
		return
	}
	pts := make([]string, len(points))
	for i, p := range points {
		pts[i] = fmt.Sprintf("%.1f,%.1f", p.X, p.Y)
	}
	strokeAttr := ""
	if stroke != "" {
		strokeAttr = fmt.Sprintf(` stroke="%s" stroke-width="%.1f"`, stroke, strokeWidth)
	}
	fmt.Fprintf(b, `  <polygon points="%s" fill="%s"%s/>`+"\n", strings.Join(pts, " "), fill, strokeAttr)
}

func svgPathData(b *bytes.Buffer, d, fill, stroke string, strokeWidth float64, dash string) {
	dashAttr := ""
	if dash != "" {
		dashAttr = fmt.Sprintf(` stroke-dasharray="%s"`, dash)
	}
	strokeAttr := ""
	if stroke != "" {
		strokeAttr = fmt.Sprintf(` stroke="%s" stroke-width="%.1f"`, stroke, strokeWidth)
	}
	fmt.Fprintf(b, `  <path d="%s" fill="%s"%s%s/>`+"\n", d, fill, strokeAttr, dashAttr)
}
