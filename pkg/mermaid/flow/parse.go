package flow

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
)

// Parse reads Mermaid flowchart source and returns its layout model.
//
// It is a hand-written port of Mermaid 12.4.1's flow.jison grammar and
// flowDb.ts: node declarations with every standard shape, edge chains and
// multi-edge groups, subgraphs, classDef/class/style/linkStyle. Unknown
// syntax produces a *ParseError with a line number instead of being dropped.
func Parse(src string) (*diagram.Diagram, error) {
	src, frontTitle := stripYAMLFrontmatter(src)
	d := &diagram.Diagram{
		Direction: diagram.TD,
		Nodes:     []*diagram.Node{},
		Edges:     []*diagram.Edge{},
		Subgraphs: []*diagram.Subgraph{},
		Classes:   map[string]*diagram.ClassDef{},
	}
	p := &parser{d: d, nodes: map[string]*diagram.Node{}}
	if err := p.run(src); err != nil {
		return nil, err
	}
	p.finish()
	if d.Title == "" {
		d.Title = frontTitle
	}
	return d, nil
}

// stripYAMLFrontmatter removes a leading `---` block and returns its title,
// mirroring what Mermaid's preprocess step does. The public Render already
// strips front matter, but Parse stays usable on its own (and on Mermaid's
// diagram corpus, whose files carry a description block).
func stripYAMLFrontmatter(src string) (body, title string) {
	lines := strings.Split(src, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) || strings.TrimSpace(lines[i]) != "---" {
		return src, ""
	}
	j := i + 1
	for j < len(lines) && strings.TrimSpace(lines[j]) != "---" {
		k, v, ok := strings.Cut(lines[j], ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "title") {
			title = strings.Trim(strings.TrimSpace(v), `"'`)
		}
		j++
	}
	if j >= len(lines) {
		return src, title
	}
	return strings.Join(lines[j+1:], "\n"), title
}

// ParseError is a flowchart syntax error with a 1-based source line.
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("flow: line %d: %s", e.Line, e.Msg)
	}
	return "flow: " + e.Msg
}

type parser struct {
	d *diagram.Diagram

	nodes map[string]*diagram.Node

	subStack []*diagram.Subgraph
	subSeq   int
	edgeSeq  int

	// Deferred work: `class A name` may appear before `classDef name`.
	classAssigns []classAssign
	linkStyles   []linkStyle

	// lastGroup lets a line start with an edge operator, continuing from the
	// previous statement's last node (`a{...}\n --> b`).
	lastGroup []nodeRef
}

type classAssign struct {
	ids  []string
	name string
}

type linkStyle struct {
	index  int
	styles map[string]string
}

func (p *parser) run(src string) error {
	lines := strings.Split(stripComments(src), "\n")
	headerSeen := false
	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		lineNo := i + 1
		// A node label may continue on later lines (markdown strings do):
		// join until quotes and shape brackets are balanced again, with a cap
		// so an unclosed quote cannot swallow the rest of the diagram.
		startLine := i
		for !balancedLine(raw) && i+1 < len(lines) {
			i++
			raw += "\n" + lines[i]
			if i-startLine > 500 || len(raw) > 1<<20 {
				return &ParseError{startLine + 1, "unclosed label or shape bracket"}
			}
		}
		for _, stmt := range splitStatements(raw) {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			if !headerSeen {
				if _, rest, ok := headerKeyword(stmt); ok {
					if dir, ok := parseDirection(rest); ok {
						p.d.Direction = dir
					}
					headerSeen = true
					continue
				}
				// Mermaid also accepts a bare statement list; keep the
				// historical default direction (TD).
				headerSeen = true
			}
			if err := p.statement(stmt, lineNo); err != nil {
				return err
			}
		}
	}
	return nil
}

func headerKeyword(s string) (kw, rest string, ok bool) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", "", false
	}
	first := strings.ToLower(fields[0])
	if first != "flowchart" && first != "graph" {
		return "", "", false
	}
	if len(fields) == 1 {
		return first, "", true
	}
	return first, fields[1], true
}

func parseDirection(s string) (diagram.Direction, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "TD":
		return diagram.TD, true
	case "TB":
		return diagram.TB, true
	case "LR":
		return diagram.LR, true
	case "RL":
		return diagram.RL, true
	case "BT":
		return diagram.BT, true
	}
	return "", false
}

func (p *parser) statement(stmt string, line int) error {
	lower := strings.ToLower(stmt)
	switch {
	case lower == "end":
		if len(p.subStack) == 0 {
			return &ParseError{line, "end without subgraph"}
		}
		p.subStack = p.subStack[:len(p.subStack)-1]
		return nil
	case strings.HasPrefix(lower, "subgraph"):
		return p.subgraph(strings.TrimSpace(stmt[len("subgraph"):]), line)
	case strings.HasPrefix(lower, "direction"):
		dir, ok := parseDirection(stmt[len("direction"):])
		if !ok {
			return &ParseError{line, "invalid direction"}
		}
		if len(p.subStack) > 0 {
			p.subStack[len(p.subStack)-1].Direction = dir
		} else {
			p.d.Direction = dir
		}
		return nil
	case strings.HasPrefix(lower, "classdef"):
		return p.classDef(strings.TrimSpace(stmt[len("classdef"):]), line)
	case strings.HasPrefix(lower, "class"):
		return p.classAssign(strings.TrimSpace(stmt[len("class"):]), line)
	case strings.HasPrefix(lower, "cssclass"):
		return p.classAssign(strings.TrimSpace(stmt[len("cssclass"):]), line)
	case strings.HasPrefix(lower, "style"):
		return p.style(strings.TrimSpace(stmt[len("style"):]), line)
	case strings.HasPrefix(lower, "linkstyle"):
		return p.linkStyle(strings.TrimSpace(stmt[len("linkstyle"):]), line)
	case strings.HasPrefix(lower, "click"):
		// Links and tooltips are not drawn in an SVG image.
		return nil
	case strings.HasPrefix(lower, "title"):
		p.d.Title = strings.TrimSpace(stmt[len("title"):])
		return nil
	case strings.HasPrefix(lower, "acctitle"), strings.HasPrefix(lower, "accdescr"):
		return nil
	}
	return p.chain(stmt, line)
}

func (p *parser) subgraph(rest string, line int) error {
	id, label := "", ""
	switch {
	case strings.HasSuffix(rest, "]"):
		if i := strings.Index(rest, "["); i > 0 {
			id = strings.TrimSpace(rest[:i])
			label = cleanLabel(rest[i+1 : len(rest)-1])
		}
	}
	if id == "" {
		// `subgraph 标题` uses the title as the ID; `subgraph "标题"` keeps
		// the id empty and generates one.
		if rest == "" {
			return &ParseError{line, "subgraph needs a name"}
		}
		if strings.HasPrefix(rest, `"`) && strings.HasSuffix(rest, `"`) {
			label = cleanLabel(rest)
		} else {
			id = rest
			label = rest
		}
	}
	if id == "" {
		p.subSeq++
		id = fmt.Sprintf("subgraph_%d", p.subSeq)
	}
	if strings.ContainsAny(id, " \t") {
		id = strings.ReplaceAll(id, " ", "_")
	}
	sg := &diagram.Subgraph{ID: id, Label: label}
	if sg.Label == "" {
		sg.Label = id
	}
	if len(p.subStack) > 0 {
		sg.Parent = p.subStack[len(p.subStack)-1].ID
	}
	// A repeated subgraph id extends the existing one.
	for _, old := range p.d.Subgraphs {
		if old.ID == id {
			p.subStack = append(p.subStack, old)
			return nil
		}
	}
	p.d.Subgraphs = append(p.d.Subgraphs, sg)
	p.subStack = append(p.subStack, sg)
	return nil
}

func (p *parser) classDef(rest string, line int) error {
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return &ParseError{line, "classDef needs a name and styles"}
	}
	name := fields[0]
	styles := parseStyleList(strings.TrimSpace(rest[len(name):]))
	cd := &diagram.ClassDef{Name: name, Styles: styles}
	cd.Fill = styles["fill"]
	cd.Stroke = styles["stroke"]
	cd.StrokeWidth = styles["stroke-width"]
	cd.Color = styles["color"]
	cd.FontSize = styles["font-size"]
	cd.FontWeight = styles["font-weight"]
	p.d.Classes[name] = cd
	for _, a := range p.classAssigns {
		if a.name == name {
			p.applyClass(a.ids, name)
		}
	}
	return nil
}

func (p *parser) classAssign(rest string, line int) error {
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return &ParseError{line, "class needs nodes and a class name"}
	}
	className := fields[len(fields)-1]
	var ids []string
	for _, f := range fields[:len(fields)-1] {
		for _, id := range strings.Split(f, ",") {
			id = strings.TrimSpace(id)
			if id != "" {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return &ParseError{line, "class needs at least one node"}
	}
	p.classAssigns = append(p.classAssigns, classAssign{ids: ids, name: className})
	if _, ok := p.d.Classes[className]; ok {
		p.applyClass(ids, className)
	}
	return nil
}

func (p *parser) applyClass(ids []string, name string) {
	cd := p.d.Classes[name]
	for _, id := range ids {
		n := p.nodes[id]
		if n == nil {
			n = p.ensureNode(nodeRef{id: id, label: id, shape: diagram.ShapeRect})
		}
		n.Class = name
		if cd == nil {
			continue
		}
		n.Styles = diagram.Apply(n.Styles, cd.Styles)
		if n.Styles == nil {
			n.Styles = map[string]string{}
		}
		if cd.Fill != "" {
			n.Styles["fill"] = cd.Fill
		}
		if cd.Stroke != "" {
			n.Styles["stroke"] = cd.Stroke
		}
		if cd.StrokeWidth != "" {
			n.Styles["stroke-width"] = cd.StrokeWidth
		}
		if cd.Color != "" {
			n.Styles["color"] = cd.Color
		}
		if cd.FontSize != "" {
			n.Styles["font-size"] = cd.FontSize
		}
	}
}

func (p *parser) style(rest string, line int) error {
	fields := strings.Fields(rest)
	if len(fields) < 1 {
		return &ParseError{line, "style needs a node"}
	}
	ids := strings.Split(fields[0], ",")
	styles := parseStyleList(strings.TrimSpace(rest[len(fields[0]):]))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		n := p.nodes[id]
		if n == nil {
			n = p.ensureNode(nodeRef{id: id, label: id, shape: diagram.ShapeRect})
		}
		n.Styles = diagram.Apply(n.Styles, styles)
	}
	return nil
}

func (p *parser) linkStyle(rest string, line int) error {
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return &ParseError{line, "linkStyle needs edge indices and styles"}
	}
	styles := parseStyleList(strings.TrimSpace(rest[len(fields[0]):]))
	for _, part := range strings.Split(fields[0], ",") {
		part = strings.TrimSpace(part)
		if strings.EqualFold(part, "default") {
			p.linkStyles = append(p.linkStyles, linkStyle{index: -1, styles: styles})
			continue
		}
		var idx int
		if _, err := fmt.Sscanf(part, "%d", &idx); err != nil {
			return &ParseError{line, "linkStyle index must be a number"}
		}
		p.linkStyles = append(p.linkStyles, linkStyle{index: idx, styles: styles})
	}
	return nil
}

func (p *parser) finish() {
	for _, ls := range p.linkStyles {
		if ls.index < 0 {
			for _, e := range p.d.Edges {
				e.Styles = diagram.Apply(e.Styles, ls.styles)
			}
			continue
		}
		if ls.index < len(p.d.Edges) {
			p.d.Edges[ls.index].Styles = diagram.Apply(p.d.Edges[ls.index].Styles, ls.styles)
		}
	}
}

// --- chain and node parsing ---------------------------------------------

func (p *parser) chain(stmt string, line int) error {
	var refs []nodeRef
	var rest string
	if group, after, ok := p.parseGroup(stmt); ok {
		refs, rest = group, after
	} else if len(p.lastGroup) > 0 {
		refs, rest = p.lastGroup, stmt
	} else {
		return &ParseError{line, "cannot parse statement"}
	}
	for _, r := range refs {
		p.ensureNode(r)
	}
	p.lastGroup = refs
	for {
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return nil
		}
		edgeID, rest2 := takeEdgeID(rest)
		spec, consumed, ok := parseEdge(rest2)
		if !ok {
			return &ParseError{line, fmt.Sprintf("cannot parse edge near %q", truncate(rest, 30))}
		}
		rest = rest2[consumed:]
		next, rest3, ok := p.parseGroup(rest)
		if !ok || len(next) == 0 {
			return &ParseError{line, "edge has no target node"}
		}
		rest = rest3
		for _, from := range refs {
			for _, to := range next {
				p.addEdge(from, to, spec, edgeID)
			}
		}
		refs = next
		p.lastGroup = refs
		for _, r := range refs {
			p.ensureNode(r)
		}
	}
}

type nodeRef struct {
	id    string
	label string
	shape diagram.Shape
	class string
}

// parseGroup parses one or more nodes separated by '&'.
func (p *parser) parseGroup(s string) ([]nodeRef, string, bool) {
	var refs []nodeRef
	s = strings.TrimLeft(s, " \t")
	for {
		r, rest, ok := parseNodeRef(s)
		if !ok {
			return nil, s, false
		}
		refs = append(refs, r)
		s = strings.TrimLeft(rest, " \t")
		if strings.HasPrefix(s, "&") {
			s = strings.TrimLeft(s[1:], " \t")
			continue
		}
		break
	}
	return refs, s, len(refs) > 0
}

func (p *parser) ensureNode(r nodeRef) *diagram.Node {
	if n, ok := p.nodes[r.id]; ok {
		if r.label != "" && r.label != r.id {
			n.Label = r.label
		}
		if r.shape != "" {
			n.Shape = r.shape
		}
		if r.class != "" {
			n.Class = r.class
			if cd, ok := p.d.Classes[r.class]; ok {
				if n.Styles == nil {
					n.Styles = map[string]string{}
				}
				if cd.Fill != "" {
					n.Styles["fill"] = cd.Fill
				}
				if cd.Stroke != "" {
					n.Styles["stroke"] = cd.Stroke
				}
				if cd.Color != "" {
					n.Styles["color"] = cd.Color
				}
			}
		}
		if n.Parent == "" && len(p.subStack) > 0 {
			n.Parent = p.subStack[len(p.subStack)-1].ID
		}
		return n
	}
	label := r.label
	if label == "" {
		label = r.id
	}
	shape := r.shape
	if shape == "" {
		shape = diagram.ShapeRect
	}
	n := &diagram.Node{ID: r.id, Label: label, Shape: shape, Class: r.class}
	if n.Styles == nil && r.class != "" {
		n.Styles = map[string]string{}
	}
	if len(p.subStack) > 0 {
		n.Parent = p.subStack[len(p.subStack)-1].ID
	}
	if r.class != "" {
		if cd, ok := p.d.Classes[r.class]; ok {
			n.Styles = diagram.Apply(n.Styles, cd.Styles)
			if cd.Fill != "" {
				n.Styles["fill"] = cd.Fill
			}
			if cd.Stroke != "" {
				n.Styles["stroke"] = cd.Stroke
			}
			if cd.Color != "" {
				n.Styles["color"] = cd.Color
			}
		}
	}
	p.nodes[r.id] = n
	p.d.Nodes = append(p.d.Nodes, n)
	return n
}

func (p *parser) addEdge(from, to nodeRef, spec edgeSpec, edgeID string) {
	p.ensureNode(from)
	p.ensureNode(to)
	p.edgeSeq++
	id := edgeID
	if id == "" {
		id = fmt.Sprintf("e%d", p.edgeSeq)
	}
	e := &diagram.Edge{
		ID:          id,
		From:        from.id,
		To:          to.id,
		Label:       spec.label,
		StartMarker: spec.start,
		EndMarker:   spec.end,
		Style:       spec.style,
		MinLen:      spec.minLen,
	}
	p.d.Edges = append(p.d.Edges, e)
}

func parseNodeRef(s string) (nodeRef, string, bool) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return nodeRef{}, s, false
	}
	i := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			break
		}
		if strings.ContainsRune("[({>#&;", r) {
			break
		}
		// An edge operator starts at '-', '<' or '='. A dash or dot may still
		// be part of an id (subcontainer-child, a.b) unless it opens an edge.
		if r == '-' {
			next := s[i+size:]
			if strings.HasPrefix(next, "-") || strings.HasPrefix(next, ">") || strings.HasPrefix(next, ".") {
				break
			}
		}
		if r == '.' && strings.HasPrefix(s[i+size:], "-") {
			break
		}
		if r == '<' || r == '=' {
			break
		}
		i += size
	}
	if i == 0 {
		return nodeRef{}, s, false
	}
	id := s[:i]
	rest := s[i:]
	ref := nodeRef{id: id, label: id}

	// Inline class syntax: A:::className.
	if j := strings.Index(id, ":::"); j > 0 {
		ref.id = id[:j]
		ref.class = id[j+3:]
		ref.label = ref.id
	}

	rest = strings.TrimLeft(rest, " \t")
	// New object syntax: A@{ shape: rect, label: "Text" }
	if strings.HasPrefix(rest, "@{") {
		end := strings.Index(rest, "}")
		if end > 0 {
			body := rest[2:end]
			rest = rest[end+1:]
			ref.shape = objectShape(body)
			if lbl := objectLabel(body); lbl != "" {
				ref.label = lbl
			}
		}
		return ref, rest, true
	}

	if label, shape, consumed, ok := parseShapeRest(rest); ok {
		ref.label = label
		ref.shape = shape
		rest = rest[consumed:]
	}
	// A class may follow the shape: B["label"]:::className.
	if strings.HasPrefix(rest, ":::") {
		j := 3
		for j < len(rest) && !strings.ContainsRune(" \t[({>&;", rune(rest[j])) {
			j++
		}
		if j > 3 {
			ref.class = rest[3:j]
			rest = rest[j:]
		}
	}
	return ref, rest, true
}

// parseShapeRest recognizes the bracket pair after a node id.
func parseShapeRest(s string) (label string, shape diagram.Shape, consumed int, ok bool) {
	if s == "" {
		return "", "", 0, true
	}
	type pair struct {
		open, close string
		shape       diagram.Shape
	}
	pairs := []pair{
		{"[[", "]]", diagram.ShapeSubroutine},
		{"[(", ")]", diagram.ShapeCylinder},
		{"([", "])", diagram.ShapeStadium},
		{"(((", ")))", diagram.ShapeDoubleCircle},
		{"((", "))", diagram.ShapeCircle},
		{"{{", "}}", diagram.ShapeHexagon},
		{"[/", "/]", diagram.ShapeParallelogram},
		{"[\\", "\\]", diagram.ShapeParallelogramAlt},
		{"[/", "\\]", diagram.ShapeTrapezoid},
		{"[\\", "/]", diagram.ShapeTrapezoidAlt},
		{"[", "]", diagram.ShapeRect},
		{"(", ")", diagram.ShapeRounded},
		{"{", "}", diagram.ShapeDiamond},
		{">", "]", diagram.ShapeAsymmetric},
	}
	for _, pr := range pairs {
		if !strings.HasPrefix(s, pr.open) {
			continue
		}
		end := findShapeEnd(s[len(pr.open):], pr.close)
		if end < 0 {
			continue
		}
		body := s[len(pr.open) : len(pr.open)+end]
		consumed = len(pr.open) + end + len(pr.close)
		if pr.shape == diagram.ShapeParallelogramAlt && strings.HasPrefix(s, "[\\") && strings.Index(s[len(pr.open):], "\\]") < 0 {
			continue
		}
		return cleanLabel(body), pr.shape, consumed, true
	}
	return "", "", 0, true
}

func objectShape(body string) diagram.Shape {
	v := objectValue(body, "shape")
	switch strings.ToLower(strings.Trim(v, `"'`)) {
	case "rect", "square", "rectangle":
		return diagram.ShapeRect
	case "round", "rounded":
		return diagram.ShapeRounded
	case "stadium", "pill":
		return diagram.ShapeStadium
	case "subroutine", "subprocess":
		return diagram.ShapeSubroutine
	case "cylinder", "database", "db":
		return diagram.ShapeCylinder
	case "circle":
		return diagram.ShapeCircle
	case "double-circle", "doublecircle":
		return diagram.ShapeDoubleCircle
	case "diamond", "question", "decision":
		return diagram.ShapeDiamond
	case "hexagon", "prepare":
		return diagram.ShapeHexagon
	case "lean-r", "parallelogram":
		return diagram.ShapeParallelogram
	case "lean-l":
		return diagram.ShapeParallelogramAlt
	case "trapezoid":
		return diagram.ShapeTrapezoid
	case "trapezoid-alt":
		return diagram.ShapeTrapezoidAlt
	case "asymmetric":
		return diagram.ShapeAsymmetric
	}
	return ""
}

func objectLabel(body string) string {
	if v := objectValue(body, "label"); v != "" {
		return cleanLabel(v)
	}
	return ""
}

var objectValueRes = map[string]*regexp.Regexp{
	"shape": regexp.MustCompile(`(?i)(^|,)\s*shape\s*:\s*("(?:[^"\\]|\\.)*"|[^,]+)`),
	"label": regexp.MustCompile(`(?i)(^|,)\s*label\s*:\s*("(?:[^"\\]|\\.)*"|[^,]+)`),
}

func objectValue(body, key string) string {
	re := objectValueRes[key]
	if re == nil {
		return ""
	}
	m := re.FindStringSubmatch(body)
	if len(m) < 3 {
		return ""
	}
	return strings.TrimSpace(m[2])
}

// --- edge parsing --------------------------------------------------------

type edgeSpec struct {
	start, end string // "", "arrow", "circle", "cross"
	style      string // solid, dotted, thick
	label      string
	minLen     int
}

var inlineEdgePatterns = []struct {
	re    *regexp.Regexp
	style string
	open  bool
	start string
}{
	// A labeled edge may carry a marker on both ends: <-- text -->.
	{regexp.MustCompile(`^<--(.+?)--+>`), "solid", false, "arrow"},
	{regexp.MustCompile(`^<==(.+?)==+>`), "thick", false, "arrow"},
	// Open links with an inline label (no arrow head): -- text ---.
	{regexp.MustCompile(`^--(.+?)---`), "solid", true, ""},
	{regexp.MustCompile(`^-\.(.+?)\.-`), "dotted", true, ""},
	{regexp.MustCompile(`^==(.+?)===`), "thick", true, ""},
	// Mermaid allows the label to touch the dashes: --2i-->.
	{regexp.MustCompile(`^--(.+?)--+([>ox])?`), "solid", false, ""},
	{regexp.MustCompile(`^-\.(.+?)\.-([>ox])?`), "dotted", false, ""},
	{regexp.MustCompile(`^==(.+?)==+([>ox])?`), "thick", false, ""},
}

var compactEdgePatterns = []struct {
	re    *regexp.Regexp
	style string
	start string
	end   string
}{
	{regexp.MustCompile(`^<-+\.{2,}-*>`), "dotted", "arrow", "arrow"},
	{regexp.MustCompile(`^<\.->`), "dotted", "arrow", "arrow"},
	{regexp.MustCompile(`^<-{2,}>`), "solid", "arrow", "arrow"},
	{regexp.MustCompile(`^<-->`), "solid", "arrow", "arrow"},
	{regexp.MustCompile(`^-{3,}>`), "solid", "", "arrow"},
	{regexp.MustCompile(`^-{3,}`), "solid", "", ""},
	{regexp.MustCompile(`^={3,}>`), "thick", "", "arrow"},
	{regexp.MustCompile(`^={3,}`), "thick", "", ""},
	{regexp.MustCompile(`^\.->`), "dotted", "", "arrow"},
	{regexp.MustCompile(`^~~~`), "invisible", "", ""},
	{regexp.MustCompile(`^<==>`), "thick", "arrow", "arrow"},
	{regexp.MustCompile(`^o--o`), "solid", "circle", "circle"},
	{regexp.MustCompile(`^x--x`), "solid", "cross", "cross"},
	{regexp.MustCompile(`^o--x`), "solid", "circle", "cross"},
	{regexp.MustCompile(`^x--o`), "solid", "cross", "circle"},
	{regexp.MustCompile(`^-->`), "solid", "", "arrow"},
	{regexp.MustCompile(`^--x`), "solid", "", "cross"},
	{regexp.MustCompile(`^--o`), "solid", "", "circle"},
	{regexp.MustCompile(`^---`), "solid", "", ""},
	{regexp.MustCompile(`^-.->`), "dotted", "", "arrow"},
	{regexp.MustCompile(`^-\.x`), "dotted", "", "cross"},
	{regexp.MustCompile(`^-\.o`), "dotted", "", "circle"},
	{regexp.MustCompile(`^-\.-`), "dotted", "", ""},
	{regexp.MustCompile(`^==>`), "thick", "", "arrow"},
	{regexp.MustCompile(`^==x`), "thick", "", "cross"},
	{regexp.MustCompile(`^==o`), "thick", "", "circle"},
	{regexp.MustCompile(`^===`), "thick", "", ""},
}

func parseEdge(s string) (edgeSpec, int, bool) {
	for _, cp := range compactEdgePatterns {
		if loc := cp.re.FindStringIndex(s); loc != nil {
			spec := edgeSpec{style: cp.style, start: cp.start, end: cp.end}
			consumed := loc[1]
			// Mermaid's edge length grows with the number of dashes: ---> has
			// minlen 2, ----> minlen 3.
			if n := leadingDashes(s); n > 2 {
				spec.minLen = n - 1
			}
			// A pipe label follows compact operators: -->|text|
			if rest := s[consumed:]; strings.HasPrefix(rest, "|") {
				if end := strings.Index(rest[1:], "|"); end >= 0 {
					spec.label = cleanLabel(rest[1 : 1+end])
					consumed += end + 2
				}
			}
			return spec, consumed, true
		}
	}
	for _, ip := range inlineEdgePatterns {
		if m := ip.re.FindStringSubmatchIndex(s); m != nil {
			spec := edgeSpec{style: ip.style, end: "arrow", start: ip.start, label: cleanLabel(s[m[2]:m[3]])}
			if ip.open {
				consumed := m[1]
				if consumed < len(s) && s[consumed] == '>' {
					spec.end = "arrow"
					consumed++
				} else {
					spec.end = ""
				}
				return spec, consumed, true
			}
			if len(m) > 5 && m[4] >= 0 {
				switch s[m[4]:m[5]] {
				case "o":
					spec.end = "circle"
				case "x":
					spec.end = "cross"
				}
			} else if ip.start == "" {
				spec.end = ""
			}
			return spec, m[1], true
		}
	}
	return edgeSpec{}, 0, false
}

// takeEdgeID recognizes Mermaid's `e1@-->` named-edge prefix.
func takeEdgeID(s string) (string, string) {
	at := strings.Index(s, "@")
	if at <= 0 {
		return "", s
	}
	id := s[:at]
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c == '_' || c == '-' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return "", s
		}
	}
	rest := s[at+1:]
	for _, prefix := range []string{"--", "-.", "==", "<--"} {
		if strings.HasPrefix(rest, prefix) {
			return id, rest
		}
	}
	return "", s
}

// --- text helpers --------------------------------------------------------

func cleanLabel(s string) string {
	s = strings.TrimSpace(s)
	// Strip one layer of matching quotes, honouring backslash escapes.
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '`' && s[len(s)-1] == '`') {
		inner := s[1 : len(s)-1]
		inner = strings.ReplaceAll(inner, `\"`, `"`)
		inner = strings.ReplaceAll(inner, `\'`, `'`)
		s = inner
	}
	s = html.UnescapeString(s)
	s = reBR.ReplaceAllString(s, "\n")
	s = strings.ReplaceAll(s, `\n`, "\n")
	return strings.TrimSpace(s)
}

func parseStyleList(s string) map[string]string {
	out := map[string]string{}
	for _, part := range splitTop(s, ',') {
		k, v, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		out[k] = v
	}
	return out
}

// splitTop splits on sep outside quotes and parentheses.
func splitTop(s string, sep rune) []string {
	var out []string
	depth := 0
	quote := rune(0)
	var cur []rune
	for _, r := range s {
		switch {
		case quote != 0:
			cur = append(cur, r)
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
			cur = append(cur, r)
		case r == '(' || r == '[':
			depth++
			cur = append(cur, r)
		case r == ')' || r == ']':
			depth--
			cur = append(cur, r)
		case r == sep && depth == 0:
			out = append(out, string(cur))
			cur = nil
		default:
			cur = append(cur, r)
		}
	}
	if len(cur) > 0 {
		out = append(out, string(cur))
	}
	return out
}

// splitStatements splits on semicolons outside quotes and shape brackets.
func splitStatements(s string) []string {
	return splitTop(s, ';')
}

func stripComments(src string) string {
	var b strings.Builder
	inDirective := false
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if inDirective {
			if strings.Contains(trim, "}%%") {
				inDirective = false
			}
			b.WriteByte('\n')
			continue
		}
		if strings.HasPrefix(trim, "%%{") {
			if !strings.Contains(trim, "}%%") {
				inDirective = true
			}
			b.WriteByte('\n')
			continue
		}
		if i := strings.Index(line, "%%"); i >= 0 {
			// A comment cannot start inside a quoted label.
			if strings.Count(line[:i], `"`)%2 == 0 {
				line = line[:i]
			}
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// balancedLine reports whether a statement's quotes and shape brackets are
// closed, so a label may continue on the next line when they are not.
func balancedLine(s string) bool {
	var stack []rune
	quote := rune(0)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '`':
			quote = r
		case r == '[' || r == '(' || r == '{':
			stack = append(stack, r)
		case r == ']' || r == ')' || r == '}':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return quote == 0 && len(stack) == 0
}

// findShapeEnd finds close outside quotes and backticks, so a label may
// contain the closing character: a["(x)"] or a("`f(1)`").
func findShapeEnd(s, close string) int {
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '`' {
			quote = c
			continue
		}
		if strings.HasPrefix(s[i:], close) {
			return i
		}
	}
	return -1
}

// leadingDashes counts the - or = run that starts an edge operator.
func leadingDashes(s string) int {
	if s == "" {
		return 0
	}
	c := s[0]
	if c != '-' && c != '=' {
		return 0
	}
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

var reBR = regexp.MustCompile(`(?i)<br\s*/?>`)
