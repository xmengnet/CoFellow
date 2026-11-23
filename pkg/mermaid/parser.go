package mermaid

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

var (
	ErrEmptyInput           = errors.New("mermaid: empty input")
	ErrUnsupportedChartType = errors.New("mermaid: unsupported chart type (only flowchart/graph supported)")
)

// Parse 解析 Mermaid 流程图源码为 Graph AST
func Parse(input string) (*Graph, error) {
	lines := strings.Split(input, "\n")
	g := NewGraph()
	headerFound := false
	var curSubgraph *Subgraph

	for lineIdx, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}

		// 去除行尾单行分号
		line = strings.TrimSuffix(line, ";")
		line = strings.TrimSpace(line)

		// 首行：声明 graph 或 flowchart
		if !headerFound {
			dir, ok := parseHeader(line)
			if !ok {
				// 检查是否是非流程图的其它图表（如 sequenceDiagram, classDiagram 等）
				lower := strings.ToLower(line)
				if strings.HasPrefix(lower, "sequencediagram") ||
					strings.HasPrefix(lower, "classdiagram") ||
					strings.HasPrefix(lower, "statediagram") ||
					strings.HasPrefix(lower, "erdiagram") ||
					strings.HasPrefix(lower, "gantt") ||
					strings.HasPrefix(lower, "pie") {
					return nil, fmt.Errorf("%w: %s", ErrUnsupportedChartType, line)
				}
				// 允许省略 graph 声明默认直接写语句的情况
				dir = DirectionTD
			}
			g.Direction = dir
			headerFound = true
			if ok {
				continue
			}
		}

		lower := strings.ToLower(line)

		// 忽略方向修饰（subgraph 内部 direction TB 等）
		if strings.HasPrefix(lower, "direction ") || lower == "direction" {
			continue
		}

		// 处理 subgraph 起始
		if strings.HasPrefix(lower, "subgraph") {
			sg := parseSubgraphHeader(line)
			curSubgraph = sg
			continue
		}

		// 处理 subgraph 结束
		if lower == "end" {
			if curSubgraph != nil {
				g.Subgraphs = append(g.Subgraphs, curSubgraph)
				curSubgraph = nil
			}
			continue
		}

		// 处理 classDef: classDef hot fill:#ffe0b2,stroke:#e65100,stroke-width:1px
		if strings.HasPrefix(lower, "classdef ") {
			cd := parseClassDef(line)
			if cd != nil {
				g.Classes[cd.Name] = cd
			}
			continue
		}

		// 处理 class: class B,F,J hot
		if strings.HasPrefix(lower, "class ") {
			parseClassAssignment(g, line)
			continue
		}

		// 忽略其它暂不影响排版的交互指令
		if strings.HasPrefix(lower, "style ") || strings.HasPrefix(lower, "click ") {
			continue
		}

		// 解析节点与连线语句
		parsedIDs, err := parseStatement(g, line)
		if err != nil {
			_ = lineIdx
		}

		// 若处于 subgraph 内部，将涉及的节点归入该子图
		if curSubgraph != nil && len(parsedIDs) > 0 {
			for _, pid := range parsedIDs {
				found := false
				for _, existID := range curSubgraph.NodeIDs {
					if existID == pid {
						found = true
						break
					}
				}
				if !found {
					curSubgraph.NodeIDs = append(curSubgraph.NodeIDs, pid)
				}
			}
		}
	}

	// 若最后未闭合 end，依然保留已收集的 subgraph
	if curSubgraph != nil {
		g.Subgraphs = append(g.Subgraphs, curSubgraph)
	}

	if !headerFound && len(g.Nodes) == 0 {
		return nil, ErrEmptyInput
	}
	return g, nil
}

// parseHeader 解析首行图表声明
func parseHeader(line string) (Direction, bool) {
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return DirectionTD, false
	}
	first := strings.ToLower(parts[0])
	if first != "graph" && first != "flowchart" {
		return DirectionTD, false
	}
	if len(parts) >= 2 {
		dir := strings.ToUpper(parts[1])
		switch Direction(dir) {
		case DirectionTD, DirectionTB, DirectionLR, DirectionBT, DirectionRL:
			return Direction(dir), true
		}
	}
	return DirectionTD, true
}

// parseSubgraphHeader 解析子图定义头：subgraph ID["Label"] 或 subgraph Label
func parseSubgraphHeader(line string) *Subgraph {
	rest := strings.TrimSpace(line[len("subgraph"):])
	if rest == "" {
		return &Subgraph{ID: "subgraph", Label: ""}
	}

	// 匹配 ID["Label"] 或 ID[Label]
	bracketIdx := strings.IndexAny(rest, "[\"(")
	if bracketIdx != -1 {
		id := strings.TrimSpace(rest[:bracketIdx])
		label := strings.TrimSpace(rest[bracketIdx:])
		label = strings.Trim(label, "[]()\"")
		if id == "" {
			id = label
		}
		return &Subgraph{ID: id, Label: cleanLabel(label)}
	}

	clean := cleanLabel(rest)
	return &Subgraph{ID: clean, Label: clean}
}

// parseClassDef 解析 classDef hot fill:#ffe0b2,stroke:#e65100,stroke-width:1px
func parseClassDef(line string) *ClassDef {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return nil
	}
	name := fields[1]
	cd := &ClassDef{Name: name}

	rest := strings.Join(fields[2:], " ")
	rest = strings.ReplaceAll(rest, ",", " ")
	for _, prop := range strings.Fields(rest) {
		kv := strings.SplitN(prop, ":", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		v := strings.TrimSpace(kv[1])
		switch k {
		case "fill":
			cd.Fill = v
		case "stroke":
			cd.Stroke = v
		case "stroke-width":
			cd.StrokeWidth = v
		case "color":
			cd.Color = v
		}
	}
	return cd
}

// parseClassAssignment 解析 class B,F,J hot
func parseClassAssignment(g *Graph, line string) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return
	}
	className := fields[len(fields)-1]
	targetPart := strings.Join(fields[1:len(fields)-1], " ")
	targetPart = strings.ReplaceAll(targetPart, ",", " ")
	for _, id := range strings.Fields(targetPart) {
		if node, ok := g.Nodes[id]; ok {
			node.Class = className
		}
	}
}

type parsedNodeResult struct {
	node        *Node
	hasExplicit bool
}

// parseStatement 解析单行语句（可能包含链式连接，如 A --> B --> C）
func parseStatement(g *Graph, line string) ([]string, error) {
	p := &stmtParser{src: line, pos: 0}
	p.skipWhitespace()
	if p.eof() {
		return nil, nil
	}

	var parsedNodeIDs []string

	// 读取首个节点
	firstRes, err := p.parseNode()
	if err != nil {
		return nil, err
	}
	prevNode := g.AddOrGetNode(firstRes.node.ID)
	if firstRes.hasExplicit {
		prevNode.Label = firstRes.node.Label
		prevNode.Shape = firstRes.node.Shape
	} else if prevNode.Label == "" {
		prevNode.Label = firstRes.node.ID
	}
	if firstRes.node.Class != "" {
		prevNode.Class = firstRes.node.Class
	}
	parsedNodeIDs = append(parsedNodeIDs, prevNode.ID)

	// 循环读取边和后续节点：[Edge] -> [Node] -> [Edge] -> [Node]
	for {
		p.skipWhitespace()
		if p.eof() {
			break
		}

		edge, ok := p.parseEdge()
		if !ok {
			break
		}

		p.skipWhitespace()
		nextRes, err := p.parseNode()
		if err != nil {
			return parsedNodeIDs, nil
		}
		currNode := g.AddOrGetNode(nextRes.node.ID)
		if nextRes.hasExplicit {
			currNode.Label = nextRes.node.Label
			currNode.Shape = nextRes.node.Shape
		} else if currNode.Label == "" {
			currNode.Label = nextRes.node.ID
		}
		if nextRes.node.Class != "" {
			currNode.Class = nextRes.node.Class
		}
		parsedNodeIDs = append(parsedNodeIDs, currNode.ID)

		edge.From = prevNode.ID
		edge.To = currNode.ID
		g.AddEdge(edge)

		prevNode = currNode
	}

	return parsedNodeIDs, nil
}

type stmtParser struct {
	src string
	pos int
}

func (p *stmtParser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *stmtParser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.src[p.pos]
}

func (p *stmtParser) skipWhitespace() {
	for !p.eof() && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t' || p.src[p.pos] == ';') {
		p.pos++
	}
}

// parseNode 解析节点 token，例如：A 或 A[开始步骤] 或 A(["长胶囊"]) 或 A:::className
func (p *stmtParser) parseNode() (*parsedNodeResult, error) {
	p.skipWhitespace()
	start := p.pos

	// 读取节点 ID
	for !p.eof() {
		b := p.src[p.pos]
		if b == '[' || b == '(' || b == '{' || b == '-' || b == '=' || b == '.' || b == '|' || b == ':' || unicode.IsSpace(rune(b)) {
			break
		}
		p.pos++
	}

	id := strings.TrimSpace(p.src[start:p.pos])
	if id == "" {
		return nil, fmt.Errorf("missing node id at pos %d", start)
	}

	node := &Node{
		ID:    id,
		Label: id,
		Shape: ShapeRect,
	}

	// 检查是否有紧随的形状括号定义
	p.skipWhitespace()
	if p.eof() {
		return &parsedNodeResult{node: node, hasExplicit: false}, nil
	}

	label, shape, ok := p.parseShapeBrackets()
	if ok {
		node.Label = cleanLabel(label)
		node.Shape = shape
		p.parseClassSuffix(node)
		return &parsedNodeResult{node: node, hasExplicit: true}, nil
	}

	p.parseClassSuffix(node)
	return &parsedNodeResult{node: node, hasExplicit: false}, nil
}

// parseClassSuffix 解析可选的 :::className 后缀
func (p *stmtParser) parseClassSuffix(node *Node) {
	p.skipWhitespace()
	if p.pos+3 <= len(p.src) && p.src[p.pos:p.pos+3] == ":::" {
		p.pos += 3
		start := p.pos
		for !p.eof() && !unicode.IsSpace(rune(p.src[p.pos])) && p.src[p.pos] != '-' && p.src[p.pos] != '=' && p.src[p.pos] != '.' {
			p.pos++
		}
		node.Class = strings.TrimSpace(p.src[start:p.pos])
	}
}

// parseShapeBrackets 解析各类括号包围的文本和形状
func (p *stmtParser) parseShapeBrackets() (string, NodeShape, bool) {
	rest := p.src[p.pos:]

	type shapeDef struct {
		open  string
		close string
		shape NodeShape
	}

	// 优先匹配多字符括号（注意 [[ 必须在 [ 之前）
	defs := []shapeDef{
		{open: "[[", close: "]]", shape: ShapeSubroutine},
		{open: "([", close: "])", shape: ShapeStadium},
		{open: "[(", close: ")]", shape: ShapeCylinder},
		{open: "{{", close: "}}", shape: ShapeHexagon},
		{open: "((", close: "))", shape: ShapeCircle},
		{open: "[", close: "]", shape: ShapeRect},
		{open: "(", close: ")", shape: ShapeRounded},
		{open: "{", close: "}", shape: ShapeDiamond},
	}

	for _, def := range defs {
		if strings.HasPrefix(rest, def.open) {
			startContent := p.pos + len(def.open)
			closeIdx := strings.Index(p.src[startContent:], def.close)
			if closeIdx != -1 {
				label := p.src[startContent : startContent+closeIdx]
				p.pos = startContent + closeIdx + len(def.close)
				return label, def.shape, true
			}
		}
	}

	return "", ShapeRect, false
}

// parseEdge 解析连线 token
func (p *stmtParser) parseEdge() (*Edge, bool) {
	p.skipWhitespace()
	if p.eof() {
		return nil, false
	}

	edge := &Edge{
		Style: EdgeSolid,
		Arrow: true,
	}

	rem := p.src[p.pos:]

	// 处理 -- text --> / -. text .-> / == text ==> 格式
	type wrappedEdge struct {
		openPrefix string
		closeArrow string
		closeLine  string
		style      EdgeStyle
	}
	wrappers := []wrappedEdge{
		{openPrefix: "--", closeArrow: "-->", closeLine: "---", style: EdgeSolid},
		{openPrefix: "-.", closeArrow: ".->", closeLine: "-.-", style: EdgeDotted},
		{openPrefix: "==", closeArrow: "==>", closeLine: "===", style: EdgeThick},
	}
	for _, w := range wrappers {
		if strings.HasPrefix(rem, w.openPrefix) && !strings.HasPrefix(rem, w.closeArrow) && !strings.HasPrefix(rem, w.closeLine) {
			arrowIdx := strings.Index(rem[len(w.openPrefix):], w.closeArrow)
			lineIdx := strings.Index(rem[len(w.openPrefix):], w.closeLine)
			if arrowIdx != -1 && (lineIdx == -1 || arrowIdx < lineIdx) {
				edge.Label = strings.TrimSpace(rem[len(w.openPrefix) : len(w.openPrefix)+arrowIdx])
				edge.Arrow = true
				edge.Style = w.style
				p.pos += len(w.openPrefix) + arrowIdx + len(w.closeArrow)
				return edge, true
			} else if lineIdx != -1 {
				edge.Label = strings.TrimSpace(rem[len(w.openPrefix) : len(w.openPrefix)+lineIdx])
				edge.Arrow = false
				edge.Style = w.style
				p.pos += len(w.openPrefix) + lineIdx + len(w.closeLine)
				return edge, true
			}
		}
	}

	// 常用连线前缀定义
	type edgePrefix struct {
		prefix string
		style  EdgeStyle
		arrow  bool
	}
	prefixes := []edgePrefix{
		{prefix: "==>", style: EdgeThick, arrow: true},
		{prefix: "===", style: EdgeThick, arrow: false},
		{prefix: "-.->", style: EdgeDotted, arrow: true},
		{prefix: "-.-", style: EdgeDotted, arrow: false},
		{prefix: "-->", style: EdgeSolid, arrow: true},
		{prefix: "---", style: EdgeSolid, arrow: false},
	}

	matched := false
	for _, pref := range prefixes {
		if strings.HasPrefix(rem, pref.prefix) {
			edge.Style = pref.style
			edge.Arrow = pref.arrow
			p.pos += len(pref.prefix)
			matched = true
			break
		}
	}

	if !matched {
		return nil, false
	}

	// 检查紧接的 |label| 标签说明
	p.skipWhitespace()
	if !p.eof() && p.peek() == '|' {
		p.pos++
		labelStart := p.pos
		closeBar := strings.IndexByte(p.src[p.pos:], '|')
		if closeBar != -1 {
			edge.Label = strings.TrimSpace(p.src[labelStart : labelStart+closeBar])
			p.pos = labelStart + closeBar + 1
		}
	}

	return edge, true
}

// cleanLabel 清理文本标签中的引号与换行
func cleanLabel(raw string) string {
	s := strings.TrimSpace(raw)
	// 去除首尾双引号
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	// 替换 HTML 换行
	s = strings.ReplaceAll(s, "<br/>", "\n")
	s = strings.ReplaceAll(s, "<br>", "\n")
	s = strings.ReplaceAll(s, "<br />", "\n")
	return s
}
