package mermaid

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// stateDiagram(-v2)：把状态与迁移映射到通用分层布局引擎。

type stateNodeKind int

const (
	stateNormal stateNodeKind = iota
	stateStart
	stateEnd
	stateChoice
	stateFork
	stateJoin
)

type stateNode struct {
	ID    string
	Label string
	Kind  stateNodeKind
	Note  string
}

type stateTransition struct {
	From  string
	To    string
	Label string
}

type stateComposite struct {
	ID       string
	Label    string
	ParentID string
	Depth    int
	Children []string
}

type stateDiagramAST struct {
	Title       string
	Direction   Direction
	States      []*stateNode
	byID        map[string]*stateNode
	Transitions []*stateTransition
	Composites  []*stateComposite
	byComposite map[string]*stateComposite
	// 被迁移直接引用的复合状态：不再绘制容器，而是作为普通状态节点参与连线。
	referenced map[string]bool
}

type stateParser struct {
	ast        *stateDiagramAST
	stack      []*stateComposite
	headerSeen bool
}

func renderStateDiagram(src, title string, th ThemeOptions, cfg LayoutConfig) (string, error) {
	ast, err := parseStateDiagram(src)
	if err != nil {
		return "", err
	}
	if title == "" {
		title = ast.Title
	}
	cfg.Title = title
	return layoutStateDiagram(ast, th, cfg), nil
}

func parseStateDiagram(src string) (*stateDiagramAST, error) {
	p := &stateParser{ast: &stateDiagramAST{
		Direction:   DirectionTD,
		byID:        make(map[string]*stateNode),
		byComposite: make(map[string]*stateComposite),
		referenced:  make(map[string]bool),
	}}
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		if !p.headerSeen {
			p.headerSeen = true
			if strings.HasPrefix(lower, "statediagram") {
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
		if strings.HasPrefix(lower, "state ") {
			p.parseStateLine(line)
			continue
		}
		if strings.HasPrefix(lower, "note ") {
			p.parseNote(line)
			continue
		}
		if line == "}" {
			if n := len(p.stack); n > 0 {
				p.stack = p.stack[:n-1]
			}
			continue
		}
		if line == "--" || strings.HasPrefix(lower, "classdef ") || strings.HasPrefix(lower, "class ") ||
			strings.HasPrefix(lower, "style ") || strings.HasPrefix(lower, "hide ") || strings.HasPrefix(lower, "scale ") {
			continue
		}
		if tr, ok := p.parseTransition(line); ok {
			p.ast.Transitions = append(p.ast.Transitions, tr)
		}
	}

	if len(p.ast.States) == 0 {
		return nil, fmt.Errorf("mermaid: state diagram has no states")
	}
	for _, tr := range p.ast.Transitions {
		if _, ok := p.ast.byComposite[tr.From]; ok {
			p.ast.referenced[tr.From] = true
		}
		if _, ok := p.ast.byComposite[tr.To]; ok {
			p.ast.referenced[tr.To] = true
		}
	}
	return p.ast, nil
}

func (p *stateParser) currentComposite() *stateComposite {
	if n := len(p.stack); n > 0 {
		return p.stack[n-1]
	}
	return nil
}

func (p *stateParser) scopeID() string {
	if c := p.currentComposite(); c != nil {
		return c.ID
	}
	return "root"
}

func (p *stateParser) ensure(id string, kind stateNodeKind) *stateNode {
	id = strings.TrimSpace(id)
	if s, ok := p.ast.byID[id]; ok {
		if kind != stateNormal {
			s.Kind = kind
		}
		return s
	}
	s := &stateNode{ID: id, Label: id, Kind: kind}
	p.ast.byID[id] = s
	p.ast.States = append(p.ast.States, s)
	for _, c := range p.stack {
		c.Children = append(c.Children, id)
	}
	return s
}

func (p *stateParser) pseudo(end bool) string {
	scope := p.scopeID()
	id := "__start__" + scope
	kind := stateStart
	if end {
		id = "__end__" + scope
		kind = stateEnd
	}
	p.ensure(id, kind)
	p.ast.byID[id].Label = ""
	return id
}

func (p *stateParser) parseStateLine(line string) {
	rest := strings.TrimSpace(line[len("state"):])
	if rest == "" {
		return
	}

	// state "Long label" as ID
	id := rest
	label := rest
	explicitLabel := false
	if strings.HasPrefix(rest, `"`) {
		if end := strings.Index(rest[1:], `"`); end >= 0 {
			label = rest[1 : end+1]
			after := strings.TrimSpace(rest[end+2:])
			if idx := indexFold(after, "as "); idx == 0 {
				id = strings.TrimSpace(after[3:])
			}
			explicitLabel = true
		}
	}

	// 状态描述：state s1 : description
	if idx := strings.Index(id, " : "); idx >= 0 {
		desc := strings.TrimSpace(id[idx+3:])
		id = strings.TrimSpace(id[:idx])
		s := p.ensure(id, stateNormal)
		if desc != "" {
			if s.Label == s.ID {
				s.Label = s.Label + "\n" + cleanLabel(desc)
			} else {
				s.Label = s.Label + "\n" + cleanLabel(desc)
			}
		}
		return
	}

	// <<fork>> / <<join>> / <<choice>>
	kind := stateNormal
	for _, k := range []struct {
		token string
		kind  stateNodeKind
	}{
		{"<<fork>>", stateFork}, {"<<join>>", stateJoin}, {"<<choice>>", stateChoice},
		{"<<start>>", stateStart}, {"<<end>>", stateEnd},
	} {
		if idx := strings.Index(strings.ToLower(id), k.token); idx >= 0 {
			kind = k.kind
			id = strings.TrimSpace(id[:idx] + id[idx+len(k.token):])
			break
		}
	}

	isComposite := strings.HasSuffix(strings.TrimSpace(rest), "{") || strings.HasSuffix(strings.TrimSpace(id), "{")
	id = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(id), "{"))
	id = strings.Trim(id, `"`)
	label = strings.Trim(label, `"`)
	if id == "" {
		return
	}

	if !explicitLabel {
		label = id
	}
	if isComposite {
		comp := &stateComposite{ID: id, Label: cleanLabel(label), Depth: len(p.stack)}
		if parent := p.currentComposite(); parent != nil {
			comp.ParentID = parent.ID
		}
		p.ast.Composites = append(p.ast.Composites, comp)
		p.ast.byComposite[id] = comp
		p.stack = append(p.stack, comp)
		return
	}

	s := p.ensure(id, kind)
	if label != "" {
		s.Label = cleanLabel(label)
	}
}

func (p *stateParser) parseNote(line string) {
	rest := strings.TrimSpace(line[len("note"):])
	lower := strings.ToLower(rest)
	switch {
	case strings.HasPrefix(lower, "left of "):
		rest = strings.TrimSpace(rest[len("left of "):])
	case strings.HasPrefix(lower, "right of "):
		rest = strings.TrimSpace(rest[len("right of "):])
	default:
		return
	}
	head, text, ok := strings.Cut(rest, ":")
	if !ok {
		return
	}
	id := strings.Trim(strings.TrimSpace(head), `"'`)
	if id == "" {
		return
	}
	s := p.ensure(id, stateNormal)
	if s.Note != "" {
		s.Note += "\n"
	}
	s.Note += cleanLabel(text)
}

// splitStatePseudo 解析 "Choice <<choice>>" 这类行内伪状态声明。
func splitStatePseudo(s string) (string, stateNodeKind) {
	lower := strings.ToLower(s)
	for _, k := range []struct {
		token string
		kind  stateNodeKind
	}{
		{"<<fork>>", stateFork}, {"<<join>>", stateJoin}, {"<<choice>>", stateChoice},
		{"<<start>>", stateStart}, {"<<end>>", stateEnd},
	} {
		if idx := strings.Index(lower, k.token); idx >= 0 {
			return strings.TrimSpace(s[:idx]), k.kind
		}
	}
	return strings.TrimSpace(s), stateNormal
}

func (p *stateParser) parseTransition(line string) (*stateTransition, bool) {
	op := "-->"
	idx := strings.Index(line, op)
	if idx < 0 {
		op = "->"
		idx = strings.Index(line, op)
	}
	if idx < 0 {
		return nil, false
	}
	left := strings.TrimSpace(line[:idx])
	right := strings.TrimSpace(line[idx+len(op):])
	var label string
	right, label = splitTrailingLabel(right)
	if left == "" || right == "" {
		return nil, false
	}

	var from, to string
	if left == "[*]" {
		from = p.pseudo(false)
	} else {
		id, kind := splitStatePseudo(left)
		left = strings.Trim(id, `"`)
		s := p.ensure(left, kind)
		if comp, ok := p.ast.byComposite[left]; ok {
			s.Label = comp.Label
		}
		from = s.ID
	}
	if right == "[*]" {
		to = p.pseudo(true)
	} else {
		id, kind := splitStatePseudo(right)
		right = strings.Trim(id, `"`)
		s := p.ensure(right, kind)
		if comp, ok := p.ast.byComposite[right]; ok {
			s.Label = comp.Label
		}
		to = s.ID
	}
	return &stateTransition{From: from, To: to, Label: cleanLabel(label)}, true
}

func stateSize(s *stateNode, fs float64) (float64, float64) {
	switch s.Kind {
	case stateStart:
		return 18, 18
	case stateEnd:
		return 24, 24
	case stateChoice:
		return 46, 46
	case stateFork, stateJoin:
		return 72, 10
	}
	lines := strings.Split(s.Label, "\n")
	maxW := 0.0
	for _, l := range lines {
		maxW = math.Max(maxW, estimateTextWidth(l, fs))
	}
	w := math.Max(112, maxW+34)
	h := math.Max(44, float64(len(lines))*fs*1.3+22)
	if s.Note != "" {
		for _, l := range strings.Split(s.Note, "\n") {
			w = math.Max(w, estimateTextWidth(l, fs*0.88)+28)
		}
		h += float64(len(strings.Split(s.Note, "\n")))*fs*1.25 + 18
	}
	return w, h
}

func layoutStateDiagram(ast *stateDiagramAST, th ThemeOptions, cfg LayoutConfig) string {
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
	for _, s := range ast.States {
		w, h := stateSize(s, fs)
		n := g.AddOrGetNode(s.ID)
		n.Label = s.Label
		n.Width = w
		n.Height = h
		n.Shape = ShapeRounded
	}
	for _, tr := range ast.Transitions {
		g.AddEdge(&Edge{From: tr.From, To: tr.To, Label: tr.Label, Style: EdgeSolid, Arrow: true, EndMarker: MarkerArrow})
	}
	skipComposite := make(map[string]bool)
	for _, c := range ast.Composites {
		if ast.referenced[c.ID] {
			skipComposite[c.ID] = true
		}
	}
	for _, c := range ast.Composites {
		if len(c.Children) == 0 || skipComposite[c.ID] || (c.ParentID != "" && skipComposite[c.ParentID]) {
			continue
		}
		g.Subgraphs = append(g.Subgraphs, &Subgraph{
			ID:       c.ID,
			Label:    c.Label,
			NodeIDs:  append([]string(nil), c.Children...),
			ParentID: c.ParentID,
			Depth:    c.Depth,
		})
	}

	res := Layout(g, cfg)
	if len(res.Nodes) == 0 {
		return emptySVG(th)
	}
	offsetStateLabels(res)

	nodeByID := make(map[string]*LayoutNode, len(res.Nodes))
	for _, n := range res.Nodes {
		nodeByID[n.Node.ID] = n
	}
	stateByID := ast.byID

	var b bytes.Buffer
	svgRootBox(&b, res.MinX, res.MinY, res.Width, res.Height, th)
	svgArrowDefs(&b, th)
	if strings.TrimSpace(res.Title) != "" {
		svgText(&b, res.MinX+res.Width/2, res.MinY+10+fs*0.55, res.Title, th.TextFill, fs*1.1, 600, "middle")
	}

	// 复合状态容器
	for _, sg := range res.Subgraphs {
		renderStateGroup(&b, sg, th, fs)
	}
	// 迁移
	for _, e := range res.Edges {
		renderEdge(&b, e, th)
	}
	// 状态节点
	for _, n := range res.Nodes {
		s := stateByID[n.Node.ID]
		if s == nil {
			continue
		}
		renderStateNode(&b, n, s, th, fs)
	}

	b.WriteString("</svg>\n")
	return b.String()
}

// offsetStateLabels 把迁移标签沿法线略微错开，并消除标签矩形重叠。
func offsetStateLabels(res *LayoutResult) {
	type labelBox struct {
		le         *LayoutEdge
		x, y, w, h float64
	}
	var boxes []labelBox
	for _, le := range res.Edges {
		if le.Edge.Label == "" || len(le.Points) < 2 {
			continue
		}
		a := le.Points[0]
		b := le.Points[len(le.Points)-1]
		dx, dy := b.X-a.X, b.Y-a.Y
		if n := math.Hypot(dx, dy); n > 0 {
			le.LabelPoint.X += -dy / n * 7
			le.LabelPoint.Y += dx / n * 7
		}
		if le.LabelWidth <= 0 || le.LabelHeight <= 0 {
			continue
		}
		boxes = append(boxes, labelBox{
			le: le,
			x:  le.LabelPoint.X - le.LabelWidth/2,
			y:  le.LabelPoint.Y - le.LabelHeight/2,
			w:  le.LabelWidth,
			h:  le.LabelHeight,
		})
	}

	// 简单碰撞消解：后一个标签向下让位，最多迭代数轮。
	for iter := 0; iter < 6; iter++ {
		moved := false
		for i := 0; i < len(boxes); i++ {
			for j := i + 1; j < len(boxes); j++ {
				a, b := boxes[i], boxes[j]
				if a.x+a.w < b.x || b.x+b.w < a.x || a.y+a.h < b.y || b.y+b.h < a.y {
					continue
				}
				shift := a.y + a.h - b.y + 3
				boxes[j].y += shift
				boxes[j].le.LabelPoint.Y += shift
				moved = true
			}
		}
		if !moved {
			break
		}
	}

	bottom := res.MinY + res.Height
	for _, b := range boxes {
		if b.y+b.h > bottom {
			bottom = b.y + b.h
		}
	}
	if bottom > res.MinY+res.Height {
		res.Height = bottom - res.MinY
	}
}

func renderStateGroup(b *bytes.Buffer, sg *SubgraphLayout, th ThemeOptions, fs float64) {
	fill := "#f8fafc"
	stroke := "#cbd5e1"
	if th.Dark {
		fill = "#161b22"
		stroke = "#30363d"
	}
	svgRect(b, sg.X, sg.Y, sg.Width, sg.Height, 10, fill, stroke, 1.2)
	if sg.Subgraph.Label != "" {
		svgText(b, sg.X+12, sg.Y+14, sg.Subgraph.Label, th.LineTextFill, fs*0.85, 600, "start")
	}
}

func renderStateNode(b *bytes.Buffer, n *LayoutNode, s *stateNode, th ThemeOptions, fs float64) {
	x := n.X - n.Width/2
	y := n.Y - n.Height/2

	switch s.Kind {
	case stateStart:
		svgCircle(b, n.X, n.Y, n.Width/2, th.TextFill, "", 0)
		return
	case stateEnd:
		svgCircle(b, n.X, n.Y, n.Width/2, th.LineTextBg, th.TextFill, 1.6)
		svgCircle(b, n.X, n.Y, n.Width/2-5, th.TextFill, "", 0)
		return
	case stateChoice:
		svgPolygon(b, []Point{
			{X: n.X, Y: y},
			{X: x + n.Width, Y: n.Y},
			{X: n.X, Y: y + n.Height},
			{X: x, Y: n.Y},
		}, th.NodeFill, th.NodeStroke, 1.4)
		return
	case stateFork, stateJoin:
		svgRect(b, x, y, n.Width, n.Height, 2, th.TextFill, th.NodeStroke, 1)
		return
	}

	noteH := 0.0
	if s.Note != "" {
		noteH = float64(len(strings.Split(s.Note, "\n")))*fs*1.25 + 18
	}
	boxH := n.Height - noteH
	svgRect(b, x, y, n.Width, boxH, 10, th.NodeFill, th.NodeStroke, 1.4)
	lines := strings.Split(s.Label, "\n")
	svgMultilineText(b, n.X, y+boxH/2, lines, th.TextFill, fs, 500, "middle")

	if s.Note != "" {
		fill, stroke, textFill := "#fff8c5", "#d4a72c", "#3d3520"
		if th.Dark {
			fill, stroke, textFill = "#3b3520", "#8e7c3c", "#e6edf3"
		}
		ny := y + boxH + 6
		nh := noteH - 12
		svgRect(b, x, ny, n.Width, nh, 3, fill, stroke, 1)
		svgMultilineText(b, n.X, ny+nh/2, strings.Split(s.Note, "\n"), textFill, fs*0.88, 400, "middle")
	}
}
