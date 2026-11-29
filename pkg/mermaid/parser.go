package mermaid

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

var (
	ErrEmptyInput           = errors.New("mermaid: empty input")
	ErrUnsupportedChartType = errors.New("mermaid: unsupported chart type")
)

// Parse 解析 Mermaid 流程图源码为 Graph AST。
// 非流程图类型返回 ErrUnsupportedChartType（Render 会在调用前先行分派）。
func Parse(input string) (*Graph, error) {
	input, _ = stripFrontmatter(input)
	if kind := DetectKind(input); kind != KindFlowchart {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedChartType, kind)
	}
	if name, ok := unsupportedChartName(input); ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedChartType, name)
	}

	lines := strings.Split(input, "\n")
	g := NewGraph()
	headerFound := false
	var subStack []*Subgraph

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
		// 忽略独立 title 行（标题只从 Frontmatter 读取）
		if strings.HasPrefix(lower, "title ") {
			continue
		}

		// 处理 subgraph 起始（支持嵌套）
		if strings.HasPrefix(lower, "subgraph") {
			sg := parseSubgraphHeader(line)
			sg.Depth = len(subStack)
			if len(subStack) > 0 {
				sg.ParentID = subStack[len(subStack)-1].ID
			}
			g.Subgraphs = append(g.Subgraphs, sg)
			subStack = append(subStack, sg)
			continue
		}

		// 处理 subgraph 结束
		if lower == "end" {
			if len(subStack) > 0 {
				subStack = subStack[:len(subStack)-1]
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

		// style 节点内联样式：style A fill:#f9f,stroke:#333
		if strings.HasPrefix(lower, "style ") {
			parseStyleAssignment(g, line)
			continue
		}
		// linkStyle 连线样式覆盖：linkStyle 0,1 stroke:#f00,stroke-width:2px
		if strings.HasPrefix(lower, "linkstyle ") {
			applyLinkStyle(g, line)
			continue
		}
		// 忽略其它暂不影响排版的交互指令
		if strings.HasPrefix(lower, "click ") {
			continue
		}

		// 解析节点与连线语句
		parsedIDs, err := parseStatement(g, line)
		if err != nil {
			_ = lineIdx
		}

		// 若处于 subgraph 内部，将涉及的节点归入当前及所有祖先子图
		if len(parsedIDs) > 0 {
			for _, sg := range subStack {
				for _, pid := range parsedIDs {
					addNodeToSubgraph(sg, pid)
				}
			}
		}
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

func addNodeToSubgraph(sg *Subgraph, id string) {
	for _, exist := range sg.NodeIDs {
		if exist == id {
			return
		}
	}
	sg.NodeIDs = append(sg.NodeIDs, id)
}

// parseStyleAssignment 解析 style A fill:#f9f,stroke:#333，转为内联 ClassDef。
func parseStyleAssignment(g *Graph, line string) {
	rest := strings.TrimSpace(line[len("style"):])
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return
	}
	id := fields[0]
	cd := parseStyleProps(strings.Join(fields[1:], " "))
	if cd == nil {
		return
	}
	name := "__style_" + id
	cd.Name = name
	g.Classes[name] = cd
	g.AddOrGetNode(id).Class = name
}

// parseStyleProps 解析 fill:#f9f,stroke:#333,stroke-width:2px 形式的属性串。
func parseStyleProps(raw string) *ClassDef {
	cd := &ClassDef{}
	seen := false
	for _, prop := range strings.Fields(strings.ReplaceAll(raw, ",", " ")) {
		kv := strings.SplitN(prop, ":", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		v := strings.TrimSpace(strings.Trim(kv[1], `"'`))
		switch k {
		case "fill":
			cd.Fill = v
			seen = true
		case "stroke":
			cd.Stroke = v
			seen = true
		case "stroke-width":
			cd.StrokeWidth = v
			seen = true
		case "color":
			cd.Color = v
			seen = true
		}
	}
	if !seen {
		return nil
	}
	return cd
}

// applyLinkStyle 解析 linkStyle 0,1 stroke:#f00,stroke-width:2px。
func applyLinkStyle(g *Graph, line string) {
	rest := strings.TrimSpace(line[len("linkStyle"):])
	idxPart, propPart, ok := strings.Cut(rest, " ")
	if !ok {
		return
	}
	cd := parseStyleProps(propPart)
	if cd == nil {
		return
	}
	all := strings.EqualFold(strings.TrimSpace(idxPart), "default")
	want := make(map[int]bool)
	if !all {
		for _, f := range strings.FieldsFunc(idxPart, func(r rune) bool { return r == ',' || r == ' ' }) {
			var idx int
			if _, err := fmt.Sscanf(f, "%d", &idx); err == nil {
				want[idx] = true
			}
		}
	}
	for i, e := range g.Edges {
		if all || want[i] {
			if cd.Stroke != "" {
				e.Stroke = cd.Stroke
			}
			if cd.StrokeWidth != "" {
				e.StrokeWidth = cd.StrokeWidth
			}
		}
	}
}

type parsedNodeResult struct {
	node        *Node
	hasExplicit bool
}

// parseStatement 解析单行语句，支持链式连线与 & 多节点分组：
//
//	A --> B --> C
//	A & B --> C & D
func parseStatement(g *Graph, line string) ([]string, error) {
	p := &stmtParser{src: line, pos: 0}
	p.skipWhitespace()
	if p.eof() {
		return nil, nil
	}

	var parsedNodeIDs []string

	firstGroup, err := p.parseNodeGroup()
	if err != nil || len(firstGroup) == 0 {
		return nil, err
	}
	prevGroup := make([]string, 0, len(firstGroup))
	for _, res := range firstGroup {
		n := applyParsedNode(g, res)
		prevGroup = append(prevGroup, n.ID)
		parsedNodeIDs = append(parsedNodeIDs, n.ID)
	}

	// 循环读取边和后续节点分组：[Edge] -> [Group] -> [Edge] -> [Group]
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
		nextGroup, err := p.parseNodeGroup()
		if err != nil || len(nextGroup) == 0 {
			return parsedNodeIDs, nil
		}
		currIDs := make([]string, 0, len(nextGroup))
		for _, res := range nextGroup {
			n := applyParsedNode(g, res)
			currIDs = append(currIDs, n.ID)
			parsedNodeIDs = append(parsedNodeIDs, n.ID)
		}

		for _, from := range prevGroup {
			for _, to := range currIDs {
				ec := *edge
				ec.From = from
				ec.To = to
				g.AddEdge(&ec)
			}
		}

		prevGroup = currIDs
	}

	return parsedNodeIDs, nil
}

// applyParsedNode 将解析出的节点声明合并进图。
func applyParsedNode(g *Graph, res *parsedNodeResult) *Node {
	n := g.AddOrGetNode(res.node.ID)
	if res.hasExplicit {
		n.Label = res.node.Label
		n.Shape = res.node.Shape
	} else if n.Label == "" {
		n.Label = n.ID
	}
	if res.node.Class != "" {
		n.Class = res.node.Class
	}
	return n
}

// parseNodeGroup 解析以 & 分隔的节点组。
func (p *stmtParser) parseNodeGroup() ([]*parsedNodeResult, error) {
	var group []*parsedNodeResult
	for {
		p.skipWhitespace()
		res, err := p.parseNode()
		if err != nil {
			return group, err
		}
		group = append(group, res)

		p.skipWhitespace()
		if !p.eof() && p.peek() == '&' {
			p.pos++
			continue
		}
		break
	}
	return group, nil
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
		if b == '[' || b == '(' || b == '{' || b == '-' || b == '=' || b == '.' || b == '|' || b == ':' || b == '&' || b == '>' || unicode.IsSpace(rune(b)) {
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
		{open: "(((", close: ")))", shape: ShapeDoubleCircle},
		{open: "[[", close: "]]", shape: ShapeSubroutine},
		{open: "([", close: "])", shape: ShapeStadium},
		{open: "[(", close: ")]", shape: ShapeCylinder},
		{open: "{{", close: "}}", shape: ShapeHexagon},
		{open: "((", close: "))", shape: ShapeCircle},
		{open: "[/", close: "/]", shape: ShapeParallelogram},
		{open: "[/", close: "\\]", shape: ShapeTrapezoid},
		{open: "[\\", close: "\\]", shape: ShapeParallelogramAlt},
		{open: "[\\", close: "/]", shape: ShapeTrapezoidAlt},
		{open: ">", close: "]", shape: ShapeAsymmetric},
		{open: "[", close: "]", shape: ShapeRect},
		{open: "(", close: ")", shape: ShapeRounded},
		{open: "{", close: "}", shape: ShapeDiamond},
	}

	// 先取最长的开括号，再在同前缀的若干闭合符号中选最早出现的一个。
	// 例如 [/ 既可能是平行四边形 /]，也可能是梯形 \]。
	var candidates []shapeDef
	bestOpen := 0
	for _, def := range defs {
		if !strings.HasPrefix(rest, def.open) {
			continue
		}
		if len(def.open) > bestOpen {
			bestOpen = len(def.open)
			candidates = candidates[:0]
			candidates = append(candidates, def)
		} else if len(def.open) == bestOpen {
			candidates = append(candidates, def)
		}
	}

	bestIdx := -1
	var bestDef shapeDef
	for _, def := range candidates {
		startContent := p.pos + len(def.open)
		closeIdx := strings.Index(p.src[startContent:], def.close)
		if closeIdx == -1 {
			continue
		}
		if bestIdx == -1 || closeIdx < bestIdx {
			bestIdx = closeIdx
			bestDef = def
		}
	}
	if bestIdx != -1 {
		startContent := p.pos + len(bestDef.open)
		label := p.src[startContent : startContent+bestIdx]
		p.pos = startContent + bestIdx + len(bestDef.close)
		return label, bestDef.shape, true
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

	// 常用连线定义（长 token 优先，避免 "<-->" 被 "<--" 截断）
	type edgePattern struct {
		token string
		style EdgeStyle
		start MarkerType
		end   MarkerType
	}
	patterns := []edgePattern{
		{token: "<-.->", style: EdgeDotted, start: MarkerArrow, end: MarkerArrow},
		{token: "o-.-o", style: EdgeDotted, start: MarkerCircle, end: MarkerCircle},
		{token: "x-.-x", style: EdgeDotted, start: MarkerCross, end: MarkerCross},
		{token: "<==>", style: EdgeThick, start: MarkerArrow, end: MarkerArrow},
		{token: "<-->", style: EdgeSolid, start: MarkerArrow, end: MarkerArrow},
		{token: "o--o", style: EdgeSolid, start: MarkerCircle, end: MarkerCircle},
		{token: "x--x", style: EdgeSolid, start: MarkerCross, end: MarkerCross},
		{token: "==>", style: EdgeThick, end: MarkerArrow},
		{token: "===", style: EdgeThick},
		{token: "-.->", style: EdgeDotted, end: MarkerArrow},
		{token: "-.-", style: EdgeDotted},
		{token: "-->", style: EdgeSolid, end: MarkerArrow},
		{token: "--o", style: EdgeSolid, end: MarkerCircle},
		{token: "--x", style: EdgeSolid, end: MarkerCross},
		{token: "---", style: EdgeSolid},
		{token: "<--", style: EdgeSolid, start: MarkerArrow},
		{token: "o--", style: EdgeSolid, start: MarkerCircle},
		{token: "x--", style: EdgeSolid, start: MarkerCross},
		{token: "<-.-", style: EdgeDotted, start: MarkerArrow},
		{token: "o-.-", style: EdgeDotted, start: MarkerCircle},
		{token: "x-.-", style: EdgeDotted, start: MarkerCross},
	}

	matched := false
	for _, pat := range patterns {
		if strings.HasPrefix(rem, pat.token) {
			edge.Style = pat.style
			edge.StartMarker = pat.start
			edge.EndMarker = pat.end
			edge.Arrow = pat.end == MarkerArrow
			p.pos += len(pat.token)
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

// cleanLabel 清理文本标签中的引号、反引号、HTML 换行与实体转义
func cleanLabel(raw string) string {
	s := strings.TrimSpace(raw)
	// 去除首尾双引号 / 反引号（Markdown 字符串）
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '`' && s[len(s)-1] == '`')) {
		s = s[1 : len(s)-1]
	}
	// 替换 HTML 换行
	s = strings.ReplaceAll(s, "<br/>", "\n")
	s = strings.ReplaceAll(s, "<br>", "\n")
	s = strings.ReplaceAll(s, "<br />", "\n")
	return decodeEntityCodes(s)
}

// decodeEntityCodes 解码 Mermaid 的 #quot; / #9829; 等实体写法。
func decodeEntityCodes(s string) string {
	if !strings.Contains(s, "#") || !strings.Contains(s, ";") {
		return s
	}
	named := map[string]string{
		"quot": `"`, "amp": "&", "lt": "<", "gt": ">", "nbsp": " ", "apos": "'",
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '#' {
			if end := strings.IndexByte(s[i:], ';'); end > 1 && end <= 9 {
				token := s[i+1 : i+end]
				if rep, ok := named[token]; ok {
					b.WriteString(rep)
					i += end + 1
					continue
				}
				if strings.HasPrefix(token, "x") || strings.HasPrefix(token, "X") {
					if v, err := strconv.ParseInt(token[1:], 16, 32); err == nil {
						b.WriteRune(rune(v))
						i += end + 1
						continue
					}
				} else if v, err := strconv.Atoi(token); err == nil {
					b.WriteRune(rune(v))
					i += end + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
