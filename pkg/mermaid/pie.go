package mermaid

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type pieSlice struct {
	Label string
	Value float64
}

type pieChart struct {
	Title    string
	ShowData bool
	Slices   []pieSlice
}

// renderPie 渲染 Mermaid pie 图。
func renderPie(src, title string, th ThemeOptions, cfg LayoutConfig) (string, error) {
	chart, err := parsePie(src)
	if err != nil {
		return "", err
	}
	if title == "" {
		title = chart.Title
	}
	return layoutPie(chart, title, th, cfg), nil
}

func parsePie(src string) (*pieChart, error) {
	chart := &pieChart{}
	sum := 0.0
	headerSeen := false

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)

		if !headerSeen {
			headerSeen = true
			rest := strings.TrimSpace(line[3:])
			if strings.HasPrefix(strings.ToLower(rest), "showdata") {
				chart.ShowData = true
				rest = strings.TrimSpace(rest[len("showdata"):])
			}
			if strings.HasPrefix(strings.ToLower(rest), "title ") {
				chart.Title = strings.TrimSpace(rest[len("title "):])
			}
			continue
		}

		if strings.HasPrefix(lower, "title ") {
			chart.Title = strings.TrimSpace(line[len("title "):])
			continue
		}
		if strings.HasPrefix(lower, "showdata") {
			chart.ShowData = true
			continue
		}

		// 数据行： "Label" : 42.96
		colon := strings.LastIndex(line, ":")
		if colon < 0 {
			continue
		}
		label := strings.TrimSpace(line[:colon])
		label = strings.Trim(label, `"'`)
		label = decodeEntityCodes(label)
		value := strings.TrimSpace(line[colon+1:])
		v, err := strconv.ParseFloat(value, 64)
		if err != nil || v < 0 {
			continue
		}
		chart.Slices = append(chart.Slices, pieSlice{Label: label, Value: v})
		sum += v
	}

	if len(chart.Slices) == 0 || sum <= 0 {
		return nil, fmt.Errorf("mermaid: pie chart has no data")
	}
	return chart, nil
}

func layoutPie(chart *pieChart, title string, th ThemeOptions, cfg LayoutConfig) string {
	fontSize := th.FontSize
	if fontSize <= 0 {
		fontSize = cfg.FontSize
	}
	if fontSize <= 0 {
		fontSize = 13
	}

	const (
		pad       = 24.0
		gap       = 34.0
		legendRow = 24.0
	)

	r := 112.0
	legendLabelW := 60.0
	valueW := 40.0
	for _, s := range chart.Slices {
		if w := estimateTextWidth(s.Label, fontSize); w > legendLabelW {
			legendLabelW = w
		}
		if chart.ShowData {
			if w := estimateTextWidth(formatPieValue(s.Value), fontSize*0.92); w > valueW {
				valueW = w
			}
		}
	}
	legendW := 16 + legendLabelW + 12 + valueW + 8
	legendH := float64(len(chart.Slices)) * legendRow

	titleH := 0.0
	if title != "" {
		titleH = fontSize*1.15 + 20
	}
	bodyH := math.Max(2*r, legendH)
	width := pad*2 + 2*r + gap + legendW
	if title != "" {
		width = math.Max(width, estimateTextWidth(title, fontSize*1.1)+pad*2)
	}
	height := pad*2 + titleH + bodyH

	var b bytes.Buffer
	svgRoot(&b, width, height, th)
	if title != "" {
		svgText(&b, width/2, pad+fontSize*0.7, title, th.TextFill, fontSize*1.1, 600, "middle")
	}

	cy := pad + titleH + r
	if legendH > 2*r {
		cy = pad + titleH + legendH/2
	}

	total := 0.0
	for _, s := range chart.Slices {
		total += s.Value
	}

	pal := themePalette(th)
	center := Point{X: pad + r, Y: cy}
	start := -math.Pi / 2
	for i, s := range chart.Slices {
		angle := s.Value / total * 2 * math.Pi
		end := start + angle
		color := pal[i%len(pal)]

		if angle >= 2*math.Pi-0.0001 {
			svgCircle(&b, center.X, center.Y, r, color, th.LineTextBg, 2)
		} else {
			p0 := Point{X: center.X + r*math.Cos(start), Y: center.Y + r*math.Sin(start)}
			p1 := Point{X: center.X + r*math.Cos(end), Y: center.Y + r*math.Sin(end)}
			large := 0
			if angle > math.Pi {
				large = 1
			}
			d := fmt.Sprintf("M %.1f %.1f L %.1f %.1f A %.1f %.1f 0 %d 1 %.1f %.1f Z",
				center.X, center.Y, p0.X, p0.Y, r, r, large, p1.X, p1.Y)
			svgPathData(&b, d, color, th.LineTextBg, 2, "")
		}

		// 扇区内百分比标签（过小的扇区留白，避免文字堆叠）
		if angle > 0.18 {
			mid := start + angle/2
			lx := center.X + r*0.62*math.Cos(mid)
			ly := center.Y + r*0.62*math.Sin(mid)
			label := fmt.Sprintf("%.1f%%", s.Value/total*100)
			fill := "#ffffff"
			if isLightHexColor(color) {
				fill = "#1a1f2c"
			}
			svgText(&b, lx, ly, label, fill, fontSize*0.85, 600, "middle")
		}
		start = end
	}

	// 图例
	legendX := pad + 2*r + gap
	legendY := cy - legendH/2
	for i, s := range chart.Slices {
		y := legendY + float64(i)*legendRow
		color := pal[i%len(pal)]
		svgRect(&b, legendX, y+legendRow/2-5, 10, 10, 2, color, "", 0)
		svgText(&b, legendX+18, y+legendRow/2, s.Label, th.TextFill, fontSize, 500, "start")
		if chart.ShowData {
			txt := fmt.Sprintf("%s (%.1f%%)", formatPieValue(s.Value), s.Value/total*100)
			svgText(&b, width-pad, y+legendRow/2, txt, th.LineTextFill, fontSize*0.92, 400, "end")
		} else {
			svgText(&b, width-pad, y+legendRow/2, fmt.Sprintf("%.1f%%", s.Value/total*100), th.LineTextFill, fontSize*0.92, 400, "end")
		}
	}

	b.WriteString("</svg>\n")
	return b.String()
}

func formatPieValue(v float64) string {
	if v == math.Trunc(v) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
