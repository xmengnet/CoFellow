package mermaid

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// erDiagram：实体表 + 关系基数（鸦爪记号）。

type erAttribute struct {
	Type    string
	Name    string
	Key     string
	Comment string
}

type erEntity struct {
	ID         string
	Label      string
	Attributes []erAttribute
}

type erRelation struct {
	A           string
	B           string
	LeftCard    string
	RightCard   string
	Identifying bool
	Label       string
}

type erDiagramAST struct {
	Title     string
	Direction Direction
	Entities  []*erEntity
	byID      map[string]*erEntity
	Relations []*erRelation
}

func renderERDiagram(src, title string, th ThemeOptions, cfg LayoutConfig) (string, error) {
	ast, err := parseERDiagram(src)
	if err != nil {
		return "", err
	}
	if title == "" {
		title = ast.Title
	}
	cfg.Title = title
	return layoutERDiagram(ast, th, cfg), nil
}

func parseERDiagram(src string) (*erDiagramAST, error) {
	ast := &erDiagramAST{Direction: DirectionTD, byID: make(map[string]*erEntity)}
	headerSeen := false
	var curEntity *erEntity

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)

		if !headerSeen {
			headerSeen = true
			if strings.HasPrefix(lower, "erdiagram") {
				continue
			}
		}
		if strings.HasPrefix(lower, "title ") {
			ast.Title = strings.TrimSpace(line[len("title "):])
			continue
		}
		if strings.HasPrefix(lower, "direction ") {
			dir := strings.ToUpper(strings.TrimSpace(line[len("direction "):]))
			switch Direction(dir) {
			case DirectionTD, DirectionTB, DirectionLR, DirectionRL, DirectionBT:
				ast.Direction = Direction(dir)
			}
			continue
		}
		if curEntity != nil {
			if line == "}" {
				curEntity = nil
				continue
			}
			if attr, ok := parseERAttribute(line); ok {
				curEntity.Attributes = append(curEntity.Attributes, attr)
			}
			continue
		}
		if strings.HasSuffix(line, "{") {
			name := strings.TrimSpace(strings.TrimSuffix(line, "{"))
			name = strings.Trim(name, `"`)
			if name != "" {
				curEntity = ensureEREntity(ast, name)
				continue
			}
		}
		if rel, ok := parseERRelation(line); ok {
			ensureEREntity(ast, rel.A)
			ensureEREntity(ast, rel.B)
			ast.Relations = append(ast.Relations, rel)
			continue
		}
		if strings.HasPrefix(lower, "style ") || strings.HasPrefix(lower, "classdef ") {
			continue
		}
	}

	if len(ast.Entities) == 0 {
		return nil, fmt.Errorf("mermaid: er diagram has no entities")
	}
	return ast, nil
}

func ensureEREntity(ast *erDiagramAST, id string) *erEntity {
	id = strings.TrimSpace(id)
	if e, ok := ast.byID[id]; ok {
		return e
	}
	e := &erEntity{ID: id, Label: id}
	ast.byID[id] = e
	ast.Entities = append(ast.Entities, e)
	return e
}

func parseERAttribute(line string) (erAttribute, bool) {
	// type name [PK|FK|UK] ["comment"]
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return erAttribute{}, false
	}
	attr := erAttribute{Type: fields[0], Name: fields[1]}
	for i := 2; i < len(fields); i++ {
		tok := fields[i]
		if strings.HasPrefix(tok, `"`) {
			attr.Comment = strings.Trim(strings.Join(fields[i:], " "), `"`)
			break
		}
		switch strings.ToUpper(tok) {
		case "PK", "FK", "UK":
			attr.Key = strings.ToUpper(tok)
		}
	}
	return attr, true
}

func parseERRelation(line string) (*erRelation, bool) {
	sep := "--"
	idx := strings.Index(line, sep)
	if dot := strings.Index(line, ".."); dot >= 0 && (idx < 0 || dot < idx) {
		sep = ".."
		idx = dot
	}
	if idx < 0 {
		return nil, false
	}
	leftPart := strings.TrimSpace(line[:idx])
	rightPart := strings.TrimSpace(line[idx+len(sep):])

	rightPart, label := splitTrailingLabel(rightPart)

	leftEntity, leftCard := splitERCard(leftPart, true)
	rightEntity, rightCard := splitERCard(rightPart, false)
	leftEntity = strings.Trim(leftEntity, `"`)
	rightEntity = strings.Trim(rightEntity, `"`)
	if leftEntity == "" || rightEntity == "" {
		return nil, false
	}
	if leftCard == "" {
		leftCard = "||"
	}
	if rightCard == "" {
		rightCard = "||"
	}
	return &erRelation{
		A:           leftEntity,
		B:           rightEntity,
		LeftCard:    leftCard,
		RightCard:   rightCard,
		Identifying: sep == "--",
		Label:       cleanLabel(label),
	}, true
}

func isERCardRune(r byte) bool {
	return r == '|' || r == 'o' || r == '{' || r == '}'
}

func splitERCard(s string, left bool) (entity, card string) {
	s = strings.TrimSpace(s)
	if left {
		i := len(s)
		for i > 0 && isERCardRune(s[i-1]) && len(s)-i < 2 {
			i--
		}
		return strings.TrimSpace(s[:i]), s[i:]
	}
	i := 0
	for i < len(s) && isERCardRune(s[i]) && i < 2 {
		i++
	}
	return strings.TrimSpace(s[i:]), s[:i]
}

// ---------------------------------------------------------------------------
// 排版与渲染
// ---------------------------------------------------------------------------

const (
	erHeaderH = 32.0
	erRowH    = 22.0
)

func erEntitySize(e *erEntity, fs float64) (float64, float64) {
	w := estimateTextWidth(e.Label, fs*1.02) + 32
	w = math.Max(w, 150)
	for _, a := range e.Attributes {
		lineW := estimateTextWidth(a.Type, fs*0.86) + 12 + estimateTextWidth(a.Name, fs) + 26
		if a.Key != "" {
			lineW += 28
		}
		w = math.Max(w, lineW)
	}
	h := erHeaderH + float64(len(e.Attributes))*erRowH + 10
	return w, h
}

func layoutERDiagram(ast *erDiagramAST, th ThemeOptions, cfg LayoutConfig) string {
	fs := th.FontSize
	if fs <= 0 {
		fs = cfg.FontSize
	}
	if fs <= 0 {
		fs = 13
	}

	// 实体关系标签和鸦爪记号都需要额外空间
	if cfg.LayerSpacing < 78 {
		cfg.LayerSpacing = 78
	}
	if cfg.NodeSpacing < 40 {
		cfg.NodeSpacing = 40
	}

	g := NewGraph()
	g.Direction = ast.Direction
	if g.Direction == "" {
		g.Direction = DirectionTD
	}
	for _, e := range ast.Entities {
		w, h := erEntitySize(e, fs)
		n := g.AddOrGetNode(e.ID)
		n.Label = e.Label
		n.Width = w
		n.Height = h
		n.Shape = ShapeRect
	}
	for _, rel := range ast.Relations {
		g.AddEdge(&Edge{From: rel.A, To: rel.B, Label: rel.Label, Style: EdgeSolid, Arrow: false})
	}

	res := Layout(g, cfg)
	if len(res.Nodes) == 0 {
		return emptySVG(th)
	}
	entityByID := ast.byID

	var b bytes.Buffer
	svgRootBox(&b, res.MinX, res.MinY, res.Width, res.Height, th)
	if strings.TrimSpace(res.Title) != "" {
		svgText(&b, res.MinX+res.Width/2, res.MinY+10+fs*0.55, res.Title, th.TextFill, fs*1.1, 600, "middle")
	}

	for i, le := range res.Edges {
		if i < len(ast.Relations) {
			renderERRelation(&b, le, ast.Relations[i], th, fs)
		}
	}
	for _, n := range res.Nodes {
		e := entityByID[n.Node.ID]
		if e == nil {
			continue
		}
		renderEREntity(&b, n, e, th, fs)
	}

	b.WriteString("</svg>\n")
	return b.String()
}

func renderEREntity(b *bytes.Buffer, n *LayoutNode, e *erEntity, th ThemeOptions, fs float64) {
	x := n.X - n.Width/2
	y := n.Y - n.Height/2
	svgRect(b, x, y, n.Width, n.Height, 4, th.NodeFill, th.NodeStroke, 1.3)

	headerFill := "#eef2f7"
	if th.Dark {
		headerFill = "#26303c"
	}
	// 表头底色：用圆角矩形叠一层，再压直线补齐下边
	svgRect(b, x, y, n.Width, erHeaderH, 4, headerFill, "", 0)
	svgLine(b, x, y+erHeaderH, x+n.Width, y+erHeaderH, th.NodeStroke, 1, "")
	svgText(b, n.X, y+erHeaderH/2, e.Label, th.TextFill, fs*1.02, 600, "middle")

	rowY := y + erHeaderH + erRowH/2
	for _, a := range e.Attributes {
		typeW := estimateTextWidth(a.Type, fs*0.86)
		svgText(b, x+12, rowY, a.Type, th.LineTextFill, fs*0.86, 400, "start")
		svgText(b, x+12+typeW+12, rowY, a.Name, th.TextFill, fs, 400, "start")
		if a.Key != "" {
			badgeW := estimateTextWidth(a.Key, fs*0.72) + 10
			bx := x + n.Width - 10 - badgeW
			svgRect(b, bx, rowY-7.5, badgeW, 15, 3, th.LineTextBg, th.NodeStroke, 0.8)
			svgText(b, bx+badgeW/2, rowY, a.Key, th.LineTextFill, fs*0.72, 600, "middle")
		}
		rowY += erRowH
	}
}

func renderERRelation(b *bytes.Buffer, le *LayoutEdge, rel *erRelation, th ThemeOptions, fs float64) {
	if len(le.Points) < 2 {
		return
	}
	dash := ""
	if !rel.Identifying {
		dash = "5,4"
	}
	svgPathData(b, buildEdgeSVGPath(le.Points, le.IsReversed), "none", th.LineStroke, 1.3, dash)

	start, dirS, perpS := endpointDirection(le.Points, true)
	drawERCard(b, start, dirS, perpS, rel.LeftCard, th)
	end, dirE, perpE := endpointDirection(le.Points, false)
	drawERCard(b, end, dirE, perpE, rel.RightCard, th)

	if rel.Label != "" && le.LabelWidth > 0 {
		lx := le.LabelPoint.X - le.LabelWidth/2
		ly := le.LabelPoint.Y - le.LabelHeight/2
		svgRect(b, lx, ly, le.LabelWidth, le.LabelHeight, 3, th.LineTextBg, th.NodeStroke, 0.8)
		svgText(b, le.LabelPoint.X, le.LabelPoint.Y, rel.Label, th.LineTextFill, fs*0.85, 400, "middle")
	}
}

// drawERCard 绘制鸦爪基数记号：实体端为“脚趾”，向外依次是叉/圈/竖线。
func drawERCard(b *bytes.Buffer, tip, dir, perp Point, card string, th ThemeOptions) {
	lower := strings.ToLower(card)
	many := strings.ContainsAny(lower, "{}")
	zero := strings.Contains(lower, "o")
	c := th.LineStroke

	if many {
		conv := Point{X: tip.X - dir.X*12, Y: tip.Y - dir.Y*12}
		for _, off := range []float64{-6, 0, 6} {
			start := Point{X: tip.X + perp.X*off, Y: tip.Y + perp.Y*off}
			svgLine(b, start.X, start.Y, conv.X, conv.Y, c, 1.3, "")
		}
		if zero {
			cc := Point{X: conv.X - dir.X*7, Y: conv.Y - dir.Y*7}
			svgCircle(b, cc.X, cc.Y, 3.5, th.LineTextBg, c, 1.2)
		} else {
			bar := Point{X: conv.X - dir.X*4, Y: conv.Y - dir.Y*4}
			svgLine(b, bar.X-perp.X*6, bar.Y-perp.Y*6, bar.X+perp.X*6, bar.Y+perp.Y*6, c, 1.4, "")
		}
		return
	}
	// exactly one / zero or one
	bar := Point{X: tip.X - dir.X*5, Y: tip.Y - dir.Y*5}
	svgLine(b, bar.X-perp.X*6, bar.Y-perp.Y*6, bar.X+perp.X*6, bar.Y+perp.Y*6, c, 1.4, "")
	if zero {
		cc := Point{X: tip.X - dir.X*12, Y: tip.Y - dir.Y*12}
		svgCircle(b, cc.X, cc.Y, 3.5, th.LineTextBg, c, 1.2)
	} else {
		bar2 := Point{X: tip.X - dir.X*10, Y: tip.Y - dir.Y*10}
		svgLine(b, bar2.X-perp.X*6, bar2.Y-perp.Y*6, bar2.X+perp.X*6, bar2.Y+perp.Y*6, c, 1.4, "")
	}
}
