package mermaid

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// classDiagram 解析、Sugiyama 排版与专用渲染。

type classClass struct {
	ID         string
	Label      string
	Kind       string // interface / abstract / enumeration / ...
	Attributes []string
	Methods    []string
	Note       string
}

type classMarker int

const (
	classMarkerNone classMarker = iota
	classMarkerTriangle
	classMarkerDiamondFilled
	classMarkerDiamondHollow
	classMarkerArrow
)

type classRelation struct {
	A, B       string
	LeftCard   string
	RightCard  string
	LeftMark   classMarker
	RightMark  classMarker
	Dashed     bool
	Label      string
	LayoutFrom string
	LayoutTo   string
	// StartNodeIsA 表示排版边的起点对应语法左侧实体。
	StartNodeIsA bool
}

type classDiagramAST struct {
	Title     string
	Direction Direction
	Classes   []*classClass
	byID      map[string]*classClass
	Relations []*classRelation
}

type classOp struct {
	token       string
	dashed      bool
	left, right classMarker
	baseOnLeft  bool // 语义上的父类/被指向端是否在左侧
}

var classOps = []classOp{
	{token: "<|--", left: classMarkerTriangle, baseOnLeft: true},
	{token: "--|>", right: classMarkerTriangle, baseOnLeft: false},
	{token: "<|..", dashed: true, left: classMarkerTriangle, baseOnLeft: true},
	{token: "..|>", dashed: true, right: classMarkerTriangle, baseOnLeft: false},
	{token: "<-->", left: classMarkerArrow, right: classMarkerArrow},
	{token: "*--", left: classMarkerDiamondFilled},
	{token: "--*", right: classMarkerDiamondFilled},
	{token: "o--", left: classMarkerDiamondHollow},
	{token: "--o", right: classMarkerDiamondHollow},
	{token: "*..", dashed: true, left: classMarkerDiamondFilled},
	{token: "..*", dashed: true, right: classMarkerDiamondFilled},
	{token: "o..", dashed: true, left: classMarkerDiamondHollow},
	{token: "..o", dashed: true, right: classMarkerDiamondHollow},
	{token: "<--", left: classMarkerArrow},
	{token: "-->", right: classMarkerArrow},
	{token: "<..", dashed: true, left: classMarkerArrow},
	{token: "..>", dashed: true, right: classMarkerArrow},
	{token: "---", dashed: false},
	{token: "--", dashed: false},
	{token: "..", dashed: true},
}

type classParser struct {
	ast            *classDiagramAST
	inClass        *classClass
	inNote         bool
	namespaceDepth int
}

func renderClassDiagram(src, title string, th ThemeOptions, cfg LayoutConfig) (string, error) {
	ast, err := parseClassDiagram(src)
	if err != nil {
		return "", err
	}
	if title == "" {
		title = ast.Title
	}
	cfg.Title = title
	return layoutClassDiagram(ast, th, cfg), nil
}

func parseClassDiagram(src string) (*classDiagramAST, error) {
	p := &classParser{ast: &classDiagramAST{byID: make(map[string]*classClass), Direction: DirectionTD}}
	headerSeen := false

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)

		if !headerSeen {
			headerSeen = true
			if strings.HasPrefix(lower, "classdiagram") {
				continue
			}
		}
		if strings.HasPrefix(lower, "title ") {
			p.ast.Title = strings.TrimSpace(line[len("title "):])
			continue
		}
		if strings.HasPrefix(lower, "direction ") {
			dir := strings.ToUpper(strings.TrimSpace(line[len("direction "):]))
			switch Direction(dir) {
			case DirectionTD, DirectionTB, DirectionLR, DirectionRL, DirectionBT:
				p.ast.Direction = Direction(dir)
			}
			continue
		}
		if strings.HasPrefix(lower, "namespace ") {
			p.namespaceDepth++
			continue
		}
		if line == "}" {
			if p.inClass != nil {
				p.inClass = nil
			} else if p.namespaceDepth > 0 {
				p.namespaceDepth--
			}
			continue
		}
		if p.inClass != nil {
			p.parseClassBodyLine(line)
			continue
		}
		if strings.HasPrefix(lower, "class ") {
			p.parseClassHeader(line)
			continue
		}
		if strings.HasPrefix(lower, "note ") {
			p.parseNote(line)
			continue
		}
		if strings.HasPrefix(lower, "classdef ") || strings.HasPrefix(lower, "cssclass ") || strings.HasPrefix(lower, "style ") {
			continue
		}
		if rel, ok := parseClassRelation(line); ok {
			p.ensure(rel.A)
			p.ensure(rel.B)
			p.ast.Relations = append(p.ast.Relations, rel)
			continue
		}
	}

	if len(p.ast.Classes) == 0 {
		return nil, fmt.Errorf("mermaid: class diagram has no classes")
	}
	return p.ast, nil
}

func (p *classParser) ensure(id string) *classClass {
	id = strings.TrimSpace(id)
	if c, ok := p.ast.byID[id]; ok {
		return c
	}
	c := &classClass{ID: id, Label: cleanClassText(id)}
	p.ast.byID[id] = c
	p.ast.Classes = append(p.ast.Classes, c)
	return c
}

func (p *classParser) parseClassHeader(line string) {
	rest := strings.TrimSpace(line[len("class"):])
	if strings.HasSuffix(rest, "{") {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, "{"))
	}
	// class Name:::style 形式，丢弃样式后缀
	if idx := strings.Index(rest, ":::"); idx >= 0 {
		rest = strings.TrimSpace(rest[:idx])
	}
	id := rest
	label := rest
	if idx := indexFold(rest, " as "); idx >= 0 {
		label = strings.TrimSpace(rest[:idx])
		id = strings.TrimSpace(rest[idx+4:])
	}
	id = strings.Trim(id, `"`)
	label = strings.Trim(label, `"`)
	c := p.ensure(id)
	c.Label = cleanClassText(label)
	if strings.HasSuffix(strings.TrimSpace(line), "{") {
		p.inClass = c
	}
}

func (p *classParser) parseClassBodyLine(line string) {
	c := p.inClass
	if c == nil {
		return
	}
	if strings.HasPrefix(line, "<<") && strings.HasSuffix(line, ">>") {
		c.Kind = strings.TrimSpace(strings.Trim(line, "<>"))
		return
	}
	if strings.HasPrefix(strings.ToLower(line), "note ") {
		p.parseNote(line)
		return
	}
	member := cleanClassText(line)
	if member == "" {
		return
	}
	if strings.Contains(member, "(") {
		c.Methods = append(c.Methods, member)
	} else {
		c.Attributes = append(c.Attributes, member)
	}
}

func (p *classParser) parseNote(line string) {
	rest := strings.TrimSpace(line[len("note"):])
	target := ""
	if idx := indexFold(rest, "for "); idx == 0 {
		rest = strings.TrimSpace(rest[4:])
		// note for Class "text"
		if sp := strings.IndexAny(rest, " \t"); sp > 0 {
			target = strings.TrimSpace(rest[:sp])
			rest = strings.TrimSpace(rest[sp:])
		}
	}
	text := strings.Trim(strings.TrimSpace(rest), `"`)
	text = strings.ReplaceAll(text, `\n`, "\n")
	if p.inClass != nil && target == "" {
		p.inClass.Note = text
		return
	}
	if target != "" {
		p.ensure(target).Note = text
	}
}

func parseClassRelation(line string) (*classRelation, bool) {
	bestIdx, bestLen := -1, 0
	var best classOp
	lower := line
	for _, op := range classOps {
		idx := strings.Index(lower, op.token)
		if idx < 0 {
			continue
		}
		if bestIdx == -1 || idx < bestIdx || (idx == bestIdx && len(op.token) > bestLen) {
			bestIdx = idx
			bestLen = len(op.token)
			best = op
		}
	}
	if bestIdx < 0 {
		return nil, false
	}
	leftPart := strings.TrimSpace(line[:bestIdx])
	rightPart := strings.TrimSpace(line[bestIdx+len(best.token):])
	if leftPart == "" || rightPart == "" {
		return nil, false
	}

	// 右侧末尾的关系标签：支持 "B : label" 与 "B: label"，避免切坏 Namespace::Class
	rightPart, label := splitTrailingLabel(rightPart)

	leftCard, leftEntity := splitCardinality(leftPart, true)
	rightCard, rightEntity := splitCardinality(rightPart, false)
	leftEntity = strings.Trim(strings.TrimSpace(leftEntity), `"`)
	rightEntity = strings.Trim(strings.TrimSpace(rightEntity), `"`)
	if leftEntity == "" || rightEntity == "" {
		return nil, false
	}

	rel := &classRelation{
		A:            leftEntity,
		B:            rightEntity,
		LeftCard:     leftCard,
		RightCard:    rightCard,
		LeftMark:     best.left,
		RightMark:    best.right,
		Dashed:       best.dashed,
		Label:        cleanLabel(label),
		LayoutFrom:   leftEntity,
		LayoutTo:     rightEntity,
		StartNodeIsA: true,
	}
	// 继承/实现关系把父类放在排版上游，保证箭头指向父类且布局自上而下
	if best.left == classMarkerTriangle || best.right == classMarkerTriangle {
		if best.baseOnLeft {
			rel.LayoutFrom, rel.LayoutTo = leftEntity, rightEntity
			rel.StartNodeIsA = true
		} else {
			rel.LayoutFrom, rel.LayoutTo = rightEntity, leftEntity
			rel.StartNodeIsA = false
		}
	}
	return rel, true
}

// splitCardinality 拆出实体两侧的 "1" / "*" / "0..1" 等基数。
func splitCardinality(s string, left bool) (card, entity string) {
	s = strings.TrimSpace(s)
	if left {
		if strings.HasSuffix(s, `"`) {
			if i := strings.LastIndex(s[:len(s)-1], `"`); i >= 0 {
				card = strings.TrimSpace(s[i+1 : len(s)-1])
				entity = strings.TrimSpace(s[:i])
				return card, entity
			}
		}
		return "", s
	}
	if strings.HasPrefix(s, `"`) {
		if i := strings.Index(s[1:], `"`); i >= 0 {
			card = strings.TrimSpace(s[1 : i+1])
			entity = strings.TrimSpace(s[i+2:])
			return card, entity
		}
	}
	return "", s
}

func cleanClassText(s string) string {
	s = strings.TrimSpace(s)
	// 泛型 ~T~ => <T>
	if strings.Contains(s, "~") {
		var b strings.Builder
		open := true
		for _, r := range s {
			if r == '~' {
				if open {
					b.WriteByte('<')
				} else {
					b.WriteByte('>')
				}
				open = !open
				continue
			}
			b.WriteRune(r)
		}
		s = b.String()
	}
	return decodeEntityCodes(s)
}

// ---------------------------------------------------------------------------
// 排版与渲染
// ---------------------------------------------------------------------------

const (
	classPadX      = 15.0
	classPadTop    = 10.0
	classPadBottom = 10.0
)

type classMetrics struct {
	headerH    float64
	attrsTop   float64
	methodsTop float64
	classBodyH float64
	noteTop    float64
	w, h       float64
}

func classMetricsOf(c *classClass, fs float64) classMetrics {
	lineH := fs * 1.35
	kindH := 0.0
	if c.Kind != "" {
		kindH = fs*0.92 + 3
	}
	nameH := fs * 1.4
	headerH := classPadTop + kindH + nameH + 8

	attrsH := float64(len(c.Attributes)) * lineH
	methodsH := float64(len(c.Methods)) * lineH
	gap := 0.0
	if len(c.Attributes) > 0 && len(c.Methods) > 0 {
		gap = 8
	}
	bodyH := attrsH + gap + methodsH
	if bodyH > 0 {
		bodyH += 8
	}

	w := estimateTextWidth(c.Label, fs*1.05) + classPadX*2
	for _, a := range c.Attributes {
		w = math.Max(w, estimateTextWidth(a, fs)+classPadX*2)
	}
	for _, m := range c.Methods {
		w = math.Max(w, estimateTextWidth(m, fs)+classPadX*2)
	}
	if c.Note != "" {
		for _, l := range strings.Split(c.Note, "\n") {
			w = math.Max(w, estimateTextWidth(l, fs*0.88)+classPadX*2+8)
		}
	}
	w = math.Max(w, 132)

	classBodyH := headerH + bodyH
	h := classBodyH
	noteTop := 0.0
	if c.Note != "" {
		noteTop = classBodyH + 6
		lines := strings.Split(c.Note, "\n")
		h += 6 + float64(len(lines))*fs*1.3 + 12
	}

	return classMetrics{
		headerH:    headerH,
		attrsTop:   headerH + 4,
		methodsTop: headerH + attrsH + gap + 4,
		classBodyH: classBodyH,
		noteTop:    noteTop,
		w:          w,
		h:          h,
	}
}

func layoutClassDiagram(ast *classDiagramAST, th ThemeOptions, cfg LayoutConfig) string {
	fs := th.FontSize
	if fs <= 0 {
		fs = cfg.FontSize
	}
	if fs <= 0 {
		fs = 13
	}

	g := NewGraph()
	g.Direction = ast.Direction
	if g.Direction == "" {
		g.Direction = DirectionTD
	}
	for _, c := range ast.Classes {
		m := classMetricsOf(c, fs)
		n := g.AddOrGetNode(c.ID)
		n.Label = c.Label
		n.Shape = ShapeRect
		n.Width = m.w
		n.Height = m.h
	}
	for _, rel := range ast.Relations {
		g.AddEdge(&Edge{
			From:        rel.LayoutFrom,
			To:          rel.LayoutTo,
			Label:       rel.Label,
			Style:       EdgeSolid,
			Arrow:       false,
			EndMarker:   MarkerNone,
			StartMarker: MarkerNone,
		})
	}

	res := Layout(g, cfg)
	if len(res.Nodes) == 0 {
		return emptySVG(th)
	}

	nodeByID := make(map[string]*LayoutNode, len(res.Nodes))
	for _, n := range res.Nodes {
		nodeByID[n.Node.ID] = n
	}
	classByID := ast.byID

	var b bytes.Buffer
	svgRootBox(&b, res.MinX, res.MinY, res.Width, res.Height, th)
	if strings.TrimSpace(res.Title) != "" {
		svgText(&b, res.MinX+res.Width/2, res.MinY+10+fs*0.55, res.Title, th.TextFill, fs*1.1, 600, "middle")
	}

	// 连线先画，节点覆盖端点
	for i, le := range res.Edges {
		if i >= len(ast.Relations) {
			break
		}
		renderClassRelation(&b, le, ast.Relations[i], th, fs)
	}

	for _, n := range res.Nodes {
		c := classByID[n.Node.ID]
		if c == nil {
			continue
		}
		renderClassNode(&b, n, c, th, fs)
	}

	b.WriteString("</svg>\n")
	return b.String()
}

func emptySVG(th ThemeOptions) string {
	var b bytes.Buffer
	svgRoot(&b, 120, 50, th)
	b.WriteString("</svg>\n")
	return b.String()
}

func renderClassNode(b *bytes.Buffer, n *LayoutNode, c *classClass, th ThemeOptions, fs float64) {
	m := classMetricsOf(c, fs)
	x := n.X - m.w/2
	y := n.Y - m.h/2

	fill := th.NodeFill
	stroke := th.NodeStroke
	text := th.TextFill

	svgRect(b, x, y, m.w, m.classBodyH, 6, fill, stroke, 1.4)

	// «interface» 等注解
	cy := y + classPadTop
	if c.Kind != "" {
		svgText(b, n.X, cy+fs*0.5, "«"+c.Kind+"»", th.LineTextFill, fs*0.82, 400, "middle")
		cy += fs*0.92 + 3
	}
	cy += fs * 0.7
	svgText(b, n.X, cy, c.Label, text, fs*1.02, 600, "middle")

	// 标题分隔线
	svgLine(b, x, y+m.headerH, x+m.w, y+m.headerH, stroke, 1, "")

	lineH := fs * 1.35
	ay := y + m.attrsTop + lineH/2
	for _, a := range c.Attributes {
		svgText(b, x+classPadX, ay, a, text, fs, 400, "start")
		ay += lineH
	}
	if len(c.Attributes) > 0 && len(c.Methods) > 0 {
		sepY := y + m.methodsTop - lineH/2 - 2
		svgLine(b, x, sepY, x+m.w, sepY, stroke, 0.8, "")
	}
	my := y + m.methodsTop + lineH/2
	for _, mm := range c.Methods {
		svgText(b, x+classPadX, my, mm, text, fs, 400, "start")
		my += lineH
	}

	// 便签
	if c.Note != "" {
		noteFill, noteStroke, noteText := "#fff8c5", "#d4a72c", "#3d3520"
		if th.Dark {
			noteFill, noteStroke, noteText = "#3b3520", "#8e7c3c", "#e6edf3"
		}
		ny := y + m.noteTop
		lines := strings.Split(c.Note, "\n")
		nh := float64(len(lines))*fs*1.3 + 12
		noteW := 0.0
		for _, l := range lines {
			noteW = math.Max(noteW, estimateTextWidth(l, fs*0.88)+20)
		}
		noteW = math.Min(math.Max(noteW, 80), m.w)
		nx := n.X - noteW/2
		svgRect(b, nx, ny, noteW, nh, 3, noteFill, noteStroke, 1)
		svgMultilineText(b, n.X, ny+nh/2, lines, noteText, fs*0.88, 400, "middle")
	}
}

func renderClassRelation(b *bytes.Buffer, le *LayoutEdge, rel *classRelation, th ThemeOptions, fs float64) {
	if len(le.Points) < 2 {
		return
	}
	dash := ""
	if rel.Dashed {
		dash = "5,4"
	}
	path := buildEdgeSVGPath(le.Points, le.IsReversed)
	svgPathData(b, path, "none", th.LineStroke, 1.3, dash)

	startMarker, startCard := rel.RightMark, ""
	endMarker, endCard := rel.LeftMark, ""
	if rel.StartNodeIsA {
		startMarker, startCard = rel.LeftMark, rel.LeftCard
		endMarker, endCard = rel.RightMark, rel.RightCard
	} else {
		startMarker, startCard = rel.RightMark, rel.RightCard
		endMarker, endCard = rel.LeftMark, rel.LeftCard
	}

	// le.Points[0] 对应 LayoutFrom；最后一点对应 LayoutTo
	drawClassMarker(b, le.Points, true, startMarker, th)
	drawClassMarker(b, le.Points, false, endMarker, th)
	drawClassCardinality(b, le.Points, true, startCard, th, fs)
	drawClassCardinality(b, le.Points, false, endCard, th, fs)

	if rel.Label != "" && le.LabelWidth > 0 {
		lx := le.LabelPoint.X - le.LabelWidth/2
		ly := le.LabelPoint.Y - le.LabelHeight/2
		svgRect(b, lx, ly, le.LabelWidth, le.LabelHeight, 3, th.LineTextBg, th.NodeStroke, 0.8)
		svgText(b, le.LabelPoint.X, le.LabelPoint.Y, rel.Label, th.LineTextFill, fs*0.85, 400, "middle")
	}
}

func endpointDirection(points []Point, atStart bool) (tip, dir, perp Point) {
	if len(points) < 2 {
		return Point{}, Point{X: 1}, Point{Y: 1}
	}
	var a, b Point
	if atStart {
		a, b = points[0], points[1]
	} else {
		a, b = points[len(points)-1], points[len(points)-2]
	}
	dx, dy := a.X-b.X, a.Y-b.Y
	n := math.Hypot(dx, dy)
	if n == 0 {
		n = 1
	}
	dir = Point{X: dx / n, Y: dy / n}
	perp = Point{X: -dir.Y, Y: dir.X}
	return a, dir, perp
}

func drawClassMarker(b *bytes.Buffer, points []Point, atStart bool, m classMarker, th ThemeOptions) {
	if m == classMarkerNone {
		return
	}
	tip, dir, perp := endpointDirection(points, atStart)
	c := th.LineStroke
	switch m {
	case classMarkerTriangle:
		back := Point{X: tip.X - dir.X*13, Y: tip.Y - dir.Y*13}
		p1 := Point{X: back.X + perp.X*7, Y: back.Y + perp.Y*7}
		p2 := Point{X: back.X - perp.X*7, Y: back.Y - perp.Y*7}
		svgPolygon(b, []Point{tip, p1, p2}, th.NodeFill, c, 1.2)
	case classMarkerDiamondFilled, classMarkerDiamondHollow:
		mid := Point{X: tip.X - dir.X*7, Y: tip.Y - dir.Y*7}
		back := Point{X: tip.X - dir.X*14, Y: tip.Y - dir.Y*14}
		p1 := Point{X: mid.X + perp.X*5, Y: mid.Y + perp.Y*5}
		p2 := Point{X: mid.X - perp.X*5, Y: mid.Y - perp.Y*5}
		fill := c
		if m == classMarkerDiamondHollow {
			fill = th.NodeFill
		}
		svgPolygon(b, []Point{tip, p1, back, p2}, fill, c, 1.2)
	case classMarkerArrow:
		p1 := Point{X: tip.X - dir.X*10 + perp.X*5, Y: tip.Y - dir.Y*10 + perp.Y*5}
		p2 := Point{X: tip.X - dir.X*10 - perp.X*5, Y: tip.Y - dir.Y*10 - perp.Y*5}
		svgLine(b, tip.X, tip.Y, p1.X, p1.Y, c, 1.3, "")
		svgLine(b, tip.X, tip.Y, p2.X, p2.Y, c, 1.3, "")
	}
}

func drawClassCardinality(b *bytes.Buffer, points []Point, atStart bool, card string, th ThemeOptions, fs float64) {
	if card == "" {
		return
	}
	tip, dir, perp := endpointDirection(points, atStart)
	x := tip.X - dir.X*20 + perp.X*10
	y := tip.Y - dir.Y*20 + perp.Y*10
	svgText(b, x, y, card, th.LineTextFill, fs*0.78, 500, "middle")
}
