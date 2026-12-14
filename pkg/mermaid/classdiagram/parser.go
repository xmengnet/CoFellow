package classdiagram

import (
	"fmt"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
)

// Parse parses a Mermaid class diagram (classDiagram or classDiagram-v2).
//
// Every error carries the 1-based source line it was found on.
func Parse(src string) (*Diagram, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	p := &parser{d: &Diagram{
		Direction:    diagram.TB,
		StyleClasses: map[string]*StyleClass{},
		index:        map[string]*Class{},
	}}
	for _, tok := range toks {
		if err := p.statement(tok); err != nil {
			return nil, err
		}
	}
	for _, c := range p.d.Classes {
		if c.Label == "" {
			c.Label = c.ID
		}
	}
	return p.d, nil
}

// token is one statement of the diagram. open/close mark `{` and `}`.
type token struct {
	text  string
	line  int
	opens bool
	close bool
}

type container struct {
	kind      string // "class" or "namespace"
	class     *Class
	namespace *Namespace
}

type parser struct {
	d     *Diagram
	stack []container
}

func (p *parser) top() *container {
	if len(p.stack) == 0 {
		return nil
	}
	return &p.stack[len(p.stack)-1]
}

func (p *parser) currentNamespace() string {
	for i := len(p.stack) - 1; i >= 0; i-- {
		if p.stack[i].kind == "namespace" && p.stack[i].namespace != nil {
			return p.stack[i].namespace.ID
		}
	}
	return ""
}

func (p *parser) statement(tok token) error {
	if tok.close {
		if len(p.stack) == 0 {
			return fmt.Errorf("line %d: unexpected '}'", tok.line)
		}
		p.stack = p.stack[:len(p.stack)-1]
		return nil
	}
	if top := p.top(); top != nil && top.kind == "class" {
		if tok.opens {
			return fmt.Errorf("line %d: nested class body is not supported", tok.line)
		}
		p.addMember(top.class, tok.text, tok.line)
		return nil
	}
	pendingOpen := tok.opens
	s := strings.TrimSpace(tok.text)
	if s == "" {
		if pendingOpen {
			return fmt.Errorf("line %d: '{' without a class or namespace name", tok.line)
		}
		return nil
	}
	low := strings.ToLower(s)
	switch {
	case isHeader(s):
		return nil
	case hasKeyword(s, "classDef"):
		return p.classDef(s, tok.line, pendingOpen)
	case hasKeyword(s, "cssClass"):
		return p.cssClass(s, tok.line)
	case hasKeyword(s, "class"):
		return p.classStatement(s, tok.line, pendingOpen)
	case hasKeyword(low, "namespace"):
		return p.namespaceStatement(s, tok.line, pendingOpen)
	case hasKeyword(s, "style"):
		return p.styleStatement(s, tok.line)
	case hasKeyword(low, "direction"):
		return p.direction(s, tok.line)
	case hasKeyword(low, "acctitle"):
		p.d.Title = strings.TrimSpace(s[len("accTitle"):])
		p.d.Title = strings.TrimSpace(strings.TrimPrefix(p.d.Title, ":"))
		return nil
	case hasKeyword(low, "accdescr"):
		p.d.Description = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s[len("accDescr"):]), ":"))
		return nil
	case hasKeyword(s, "note"):
		return p.noteStatement(s, tok.line)
	case hasKeyword(low, "click"), hasKeyword(low, "link"), hasKeyword(low, "callback"):
		return p.clickStatement(s, tok.line)
	case strings.HasPrefix(s, "<<"):
		return p.annotationStatement(s, tok.line)
	case pendingOpen:
		return fmt.Errorf("line %d: %q cannot open a block", tok.line, s)
	}
	if rel, ok := parseRelation(s); ok {
		return p.addRelation(rel, tok.line)
	}
	if id, member, ok := splitMemberStatement(s); ok {
		p.addMember(p.d.classOrCreate(id), member, tok.line)
		return nil
	}
	return fmt.Errorf("line %d: unrecognized statement %q", tok.line, s)
}

func (p *parser) addMember(c *Class, text string, line int) {
	m, ann, ok := memberFromLine(text)
	if !ok {
		return
	}
	if ann != "" {
		c.Annotations = append(c.Annotations, ann)
		return
	}
	if m.Method {
		c.Methods = append(c.Methods, m)
		return
	}
	c.Members = append(c.Members, m)
}

// classStatement handles `class A`, `class A["label"]`, `class A:::css`,
// `class A <<annotation>>` and their `{ ... }` forms.
func (p *parser) classStatement(s string, line int, opens bool) error {
	rest := strings.TrimSpace(s[len("class"):])
	if rest == "" {
		return fmt.Errorf("line %d: missing class name", line)
	}
	c, err := p.parseClassIdentifier(rest, line)
	if err != nil {
		return err
	}
	if opens {
		p.stack = append(p.stack, container{kind: "class", class: c})
	}
	return nil
}

// parseClassIdentifier parses `Name`, `Name["label"]`, `Name:::css` and
// `Name <<annotation>>`, applying the label / class / annotation.
func (p *parser) parseClassIdentifier(s string, line int) (*Class, error) {
	raw, rest := scanClassName(s)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("line %d: missing class name", line)
	}
	name, typ := splitClassNameAndType(raw)
	c := p.d.classOrCreate(name)
	if ns := p.currentNamespace(); ns != "" {
		c.Namespace = ns
	}
	if typ != "" {
		c.Type = typ
		if c.Label == "" || c.Label == c.ID {
			c.Label = c.ID
		}
	}
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end < 0 {
			return nil, fmt.Errorf("line %d: unterminated class label", line)
		}
		c.Label = unquote(rest[1:end])
		rest = strings.TrimSpace(rest[end+1:])
	}
	if strings.HasPrefix(rest, ":::") {
		rest = strings.TrimSpace(rest[3:])
		css, r2 := scanWord(rest)
		if css != "" {
			c.CssClasses = append(c.CssClasses, css)
		}
		rest = strings.TrimSpace(r2)
	}
	for strings.HasPrefix(rest, "<<") {
		end := strings.Index(rest, ">>")
		if end < 0 {
			return nil, fmt.Errorf("line %d: unterminated annotation", line)
		}
		ann := strings.TrimSpace(rest[2:end])
		if ann != "" {
			c.Annotations = append(c.Annotations, ann)
		}
		rest = strings.TrimSpace(rest[end+2:])
	}
	if rest != "" {
		return nil, fmt.Errorf("line %d: unexpected text %q after class %q", line, rest, name)
	}
	return c, nil
}

// annotationStatement handles `<<interface>> ClassName`.
func (p *parser) annotationStatement(s string, line int) error {
	end := strings.Index(s, ">>")
	if end < 0 {
		return fmt.Errorf("line %d: unterminated annotation", line)
	}
	ann := strings.TrimSpace(s[2:end])
	rest := strings.TrimSpace(s[end+2:])
	if rest == "" {
		return fmt.Errorf("line %d: annotation %q needs a class name", line, ann)
	}
	raw, tail := scanClassName(rest)
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.TrimSpace(tail) != "" {
		return fmt.Errorf("line %d: invalid class name %q after annotation", line, rest)
	}
	name, typ := splitClassNameAndType(raw)
	c := p.d.classOrCreate(name)
	if typ != "" {
		c.Type = typ
	}
	if ns := p.currentNamespace(); ns != "" {
		c.Namespace = ns
	}
	c.Annotations = append(c.Annotations, ann)
	return nil
}

func (p *parser) namespaceStatement(s string, line int, opens bool) error {
	if !opens {
		return fmt.Errorf("line %d: namespace %q needs a '{' block", line, strings.TrimSpace(s))
	}
	rest := strings.TrimSpace(s[strings.Index(strings.ToLower(s), "namespace")+len("namespace"):])
	raw, tail := scanClassName(rest)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("line %d: missing namespace name", line)
	}
	label := ""
	if tail = strings.TrimSpace(tail); strings.HasPrefix(tail, "[") {
		end := strings.Index(tail, "]")
		if end < 0 {
			return fmt.Errorf("line %d: unterminated namespace label", line)
		}
		label = unquote(tail[1:end])
	}
	ns := p.addNamespace(raw, label)
	p.stack = append(p.stack, container{kind: "namespace", namespace: ns})
	return nil
}

// addNamespace resolves a (possibly dotted) namespace name against the
// enclosing namespace and creates every missing ancestor, like ClassDB.
func (p *parser) addNamespace(name, label string) *Namespace {
	full := name
	if parent := p.currentNamespace(); parent != "" {
		full = parent + "." + name
	}
	parts := strings.Split(full, ".")
	parent := ""
	var leaf *Namespace
	for i, part := range parts {
		id := part
		if parent != "" {
			id = parent + "." + part
		}
		ns := p.namespaceByID(id)
		if ns == nil {
			ns = &Namespace{ID: id, Label: part, Parent: parent}
			p.d.Namespaces = append(p.d.Namespaces, ns)
		}
		if i == len(parts)-1 {
			ns.Explicit = true
			if label != "" {
				ns.Label = label
			}
			leaf = ns
		}
		parent = id
	}
	if leaf == nil {
		leaf = p.namespaceByID(full)
	}
	return leaf
}

func (p *parser) namespaceByID(id string) *Namespace {
	for _, ns := range p.d.Namespaces {
		if ns.ID == id {
			return ns
		}
	}
	return nil
}

func (p *parser) classDef(s string, line int, opens bool) error {
	if opens {
		return fmt.Errorf("line %d: classDef cannot open a block", line)
	}
	rest := strings.TrimSpace(s[len("classDef"):])
	ids, styles := splitStatementHead(rest)
	if ids == "" {
		return fmt.Errorf("line %d: classDef needs a class name", line)
	}
	decl := splitCSV(styles)
	for _, id := range splitCSV(ids) {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		sc := p.d.StyleClasses[id]
		if sc == nil {
			sc = &StyleClass{ID: id}
			p.d.StyleClasses[id] = sc
		}
		sc.Styles = append(sc.Styles, decl...)
	}
	return nil
}

// cssClass handles `cssClass "A,B" someClass`, which classDb.ts applies to
// every comma separated id.
func (p *parser) cssClass(s string, line int) error {
	rest := strings.TrimSpace(s[len("cssClass"):])
	ids, class := splitStatementHead(rest)
	if class == "" {
		return fmt.Errorf("line %d: cssClass needs a style class name", line)
	}
	for _, id := range splitCSV(unquote(ids)) {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		c := p.d.Class(id)
		if c == nil {
			continue
		}
		c.CssClasses = append(c.CssClasses, strings.TrimSpace(class))
	}
	return nil
}

// styleStatement handles `style A fill:#f00`.
func (p *parser) styleStatement(s string, line int) error {
	rest := strings.TrimSpace(s[len("style"):])
	id, styles := splitStatementHead(rest)
	if id == "" || strings.TrimSpace(styles) == "" {
		return fmt.Errorf("line %d: style needs a class name and declarations", line)
	}
	c := p.d.classOrCreate(strings.TrimSpace(id))
	c.Styles = append(c.Styles, splitCSV(styles)...)
	return nil
}

func (p *parser) direction(s string, line int) error {
	value := strings.ToUpper(strings.TrimSpace(s[len("direction"):]))
	switch value {
	case "TB", "TD":
		p.d.Direction = diagram.TB
	case "BT":
		p.d.Direction = diagram.BT
	case "LR":
		p.d.Direction = diagram.LR
	case "RL":
		p.d.Direction = diagram.RL
	default:
		return fmt.Errorf("line %d: unknown direction %q", line, value)
	}
	return nil
}

// noteStatement handles `note "text"` and `note for A "text"`.
func (p *parser) noteStatement(s string, line int) error {
	rest := strings.TrimSpace(s[len("note"):])
	class := ""
	if hasKeyword(rest, "for") {
		rest = strings.TrimSpace(rest[len("for"):])
		name, tail := scanClassName(rest)
		class = strings.TrimSpace(name)
		rest = strings.TrimSpace(tail)
	}
	text := unquote(strings.TrimSpace(rest))
	if text == "" && class == "" {
		return fmt.Errorf("line %d: note needs a text or a target class", line)
	}
	p.d.Notes = append(p.d.Notes, &Note{
		ID:    fmt.Sprintf("note%d", len(p.d.Notes)),
		Class: class,
		Text:  text,
	})
	return nil
}

// clickStatement keeps link/tooltip metadata; the SVG output stays static.
func (p *parser) clickStatement(s string, line int) error {
	fields := strings.Fields(s)
	if len(fields) < 2 {
		return fmt.Errorf("line %d: incomplete %s statement", line, fields[0])
	}
	c := p.d.Class(cleanName(fields[1]))
	if c == nil {
		return nil
	}
	for i := 2; i < len(fields); i++ {
		switch strings.ToLower(fields[i]) {
		case "href", "call", "callback", "link":
			if i+1 < len(fields) {
				c.Link = unquote(fields[i+1])
				i++
			}
		case "_blank", "_self", "_parent", "_top":
			c.LinkTarget = fields[i]
		default:
			if c.Tooltip == "" {
				c.Tooltip = unquote(fields[i])
			}
		}
	}
	return nil
}

// splitStyleSeparator splits `A:::css` into ("A", "css").
func splitStyleSeparator(s string) (string, string) {
	if name, class, ok := strings.Cut(s, ":::"); ok {
		return cleanName(name), strings.TrimSpace(class)
	}
	return cleanName(s), ""
}

func (p *parser) addRelation(rel *Relation, line int) error {
	if rel.ID1 == "" || rel.ID2 == "" {
		return fmt.Errorf("line %d: relation without two classes", line)
	}
	if rel.Type1 == RelLollipop {
		// A lollipop relation's first operand is an interface owned by the
		// second class: classDb.ts folds it into an unnamed class.
		iface := p.d.classOrCreate("interface" + rel.ID1)
		iface.Annotations = appendUnique(iface.Annotations, "interface")
		rel.ID1 = iface.ID
	}
	if c := p.d.classOrCreate(rel.ID1); rel.Class1 != "" {
		c.CssClasses = append(c.CssClasses, rel.Class1)
	}
	if c := p.d.classOrCreate(rel.ID2); rel.Class2 != "" {
		c.CssClasses = append(c.CssClasses, rel.Class2)
	}
	if rel.Type2 == RelLollipop {
		iface := p.d.classOrCreate("interface" + rel.ID2)
		iface.Annotations = appendUnique(iface.Annotations, "interface")
		rel.ID2 = iface.ID
	}
	p.d.Relations = append(p.d.Relations, rel)
	return nil
}

func appendUnique(list []string, v string) []string {
	for _, s := range list {
		if s == v {
			return list
		}
	}
	return append(list, v)
}

// splitClassNameAndType splits `Stack~T~` into ("Stack", "T"), mirroring
// ClassDB.splitClassNameAndType.
func splitClassNameAndType(id string) (string, string) {
	if idx := strings.Index(id, "~"); idx > 0 {
		parts := strings.Split(id, "~")
		name := strings.TrimSpace(parts[0])
		typ := ""
		if len(parts) > 1 {
			typ = strings.TrimSpace(parts[1])
		}
		return name, typ
	}
	return strings.TrimSpace(id), ""
}

func cleanName(s string) string {
	name, _ := splitClassNameAndType(unquote(strings.TrimSpace(s)))
	return name
}

// splitMemberStatement splits `A : +int x` into its class id and member text.
func splitMemberStatement(s string) (string, string, bool) {
	idx := strings.Index(s, ":")
	if idx <= 0 {
		return "", "", false
	}
	if idx+1 < len(s) && s[idx+1] == ':' {
		return "", "", false
	}
	id := strings.TrimSpace(s[:idx])
	if id == "" || strings.ContainsAny(id, "<>|*") {
		return "", "", false
	}
	member := strings.TrimSpace(s[idx+1:])
	if member == "" {
		return "", "", false
	}
	return cleanName(id), member, true
}

// relationOperator matches one `marker? line marker?` operator at the start
// of s.
func relationOperator(s string) (type1 RelationType, line LineType, type2 RelationType, n int, ok bool) {
	i := 0
	t1, m := matchMarker(s)
	if m > 0 {
		type1 = t1
		i += m
	}
	switch {
	case strings.HasPrefix(s[i:], "--"):
		line = LineSolid
		i += 2
	case strings.HasPrefix(s[i:], ".."):
		line = LineDotted
		i += 2
	default:
		return 0, 0, 0, 0, false
	}
	if t2, m := matchMarker(s[i:]); m > 0 {
		type2 = t2
		i += m
	}
	return type1, line, type2, i, true
}

func matchMarker(s string) (RelationType, int) {
	switch {
	case strings.HasPrefix(s, "<|"), strings.HasPrefix(s, "|>"):
		return RelExtension, 2
	case strings.HasPrefix(s, "<"), strings.HasPrefix(s, ">"):
		return RelDependency, 1
	case strings.HasPrefix(s, "*"):
		return RelComposition, 1
	case strings.HasPrefix(s, "o"):
		return RelAggregation, 1
	case strings.HasPrefix(s, "()"):
		return RelLollipop, 2
	}
	return RelNone, 0
}

// parseRelation parses one relation statement:
//
//	A <|-- B : label
//	A "1" --> "0..*" B
//	A ..> B
func parseRelation(s string) (*Relation, bool) {
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			inQuote = !inQuote
			continue
		case '`':
			if j := strings.IndexByte(s[i+1:], '`'); j >= 0 {
				i += j + 1
				continue
			}
		}
		if inQuote {
			continue
		}
		t1, line, t2, n, ok := relationOperator(s[i:])
		if !ok {
			continue
		}
		if i == 0 || strings.TrimSpace(s[:i]) == "" {
			continue
		}
		if strings.HasPrefix(s[i:], "o") && i > 0 && isNameByte(s[i-1]) {
			// `Foo--Bar`: the `o` belongs to the class name.
			continue
		}
		lhs := s[:i]
		rhs := s[i+n:]
		id1, card1 := splitTrailingQuote(lhs)
		id2, card2, title := splitRelationTarget(rhs)
		if id1 == "" || id2 == "" {
			return nil, false
		}
		id1, css1 := splitStyleSeparator(id1)
		id2, css2 := splitStyleSeparator(id2)
		return &Relation{
			ID1:          id1,
			ID2:          id2,
			Class1:       css1,
			Class2:       css2,
			Cardinality1: card1,
			Cardinality2: card2,
			Type1:        t1,
			Type2:        t2,
			Line:         line,
			Title:        title,
		}, true
	}
	return nil, false
}

// splitTrailingQuote splits `A "1"` into ("A", "1").
func splitTrailingQuote(s string) (string, string) {
	s = strings.TrimSpace(s)
	if !strings.HasSuffix(s, `"`) {
		return s, ""
	}
	body := s[:len(s)-1]
	for i := len(body) - 1; i >= 0; i-- {
		if body[i] == '"' {
			return strings.TrimSpace(body[:i]), body[i+1:]
		}
	}
	return s, ""
}

// splitRelationTarget splits `"0..*" B : label` into ("B", "0..*", "label").
func splitRelationTarget(s string) (string, string, string) {
	s = strings.TrimSpace(s)
	card := ""
	if strings.HasPrefix(s, `"`) {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			card = s[1 : 1+end]
			s = strings.TrimSpace(s[end+2:])
		}
	}
	title := ""
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		title = cleanupLabel(s[idx:])
		s = strings.TrimSpace(s[:idx])
	}
	return strings.TrimSpace(s), card, title
}

// cleanupLabel mirrors ClassDB.cleanupLabel.
func cleanupLabel(label string) string {
	label = strings.TrimSpace(label)
	label = strings.TrimPrefix(label, ":")
	return strings.TrimSpace(label)
}

// scanClassName reads a class name, honouring `~generic~` groups and
// `backtick` names, and returns the raw text with the rest of the line.
func scanClassName(s string) (string, string) {
	var b strings.Builder
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '~':
			j := strings.IndexByte(s[i+1:], '~')
			if j < 0 {
				b.WriteString(s[i:])
				i = len(s)
				continue
			}
			b.WriteString(s[i : i+j+2])
			i += j + 2
			continue
		case c == '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				i = len(s)
				continue
			}
			b.WriteString(s[i+1 : i+1+j])
			i += j + 2
			continue
		case c == ' ' || c == '\t' || c == '\r':
			return b.String(), s[i:]
		case c == '.' && i+1 < len(s) && s[i+1] == '.':
			return b.String(), s[i:]
		case c == ':' || c == '"' || c == '[' || c == '{' || c == '}' ||
			c == '-' || c == '<' || c == '>' || c == '*' || c == '(' || c == ')' || c == '|':
			return b.String(), s[i:]
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), s[i:]
}

// scanWord reads one identifier-ish word.
func scanWord(s string) (string, string) {
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == ',' || c == ';' {
			break
		}
		i++
	}
	return s[:i], s[i:]
}

// splitStatementHead splits `ids rest-of-line` on the first whitespace run.
func splitStatementHead(s string) (string, string) {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'' || s[0] == '`') {
		q := s[0]
		if s[len(s)-1] == q {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func isNameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// hasKeyword reports whether s starts with kw followed by a word boundary.
func hasKeyword(s, kw string) bool {
	if len(s) < len(kw) || !strings.EqualFold(s[:len(kw)], kw) {
		return false
	}
	if len(s) == len(kw) {
		return true
	}
	c := s[len(kw)]
	return c == ' ' || c == '\t' || c == '"' || c == '[' || c == ':'
}

// isHeader reports whether s is the `classDiagram` / `classDiagram-v2`
// declaration line.
func isHeader(s string) bool {
	if !strings.HasPrefix(strings.ToLower(s), "classdiagram") {
		return false
	}
	rest := strings.TrimSpace(s[len("classDiagram"):])
	return rest == "" || rest == "-v2" || rest == "-V2" || rest == "v2"
}

// tokenize splits the source into statements. Braces become block markers,
// `%%` comments and `%%{...}%%` directives are dropped, and quoted or
// back-quoted text is never split.
func tokenize(src string) ([]token, error) {
	var out []token
	var buf strings.Builder
	line := 1
	startLine := 1
	flush := func() {
		if s := strings.TrimSpace(buf.String()); s != "" {
			out = append(out, token{text: s, line: startLine})
		}
		buf.Reset()
	}
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\n':
			flush()
			i++
			line++
			startLine = line
			continue
		case c == '\r':
			i++
			continue
		case c == '%' && i+1 < len(src) && src[i+1] == '%':
			if i+2 < len(src) && src[i+2] == '{' {
				if j := strings.Index(src[i:], "}%%"); j >= 0 {
					line += strings.Count(src[i:i+j], "\n")
					i += j + 3
					continue
				}
			}
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		case c == '"' || c == '`':
			quote := c
			j := i + 1
			for j < len(src) && src[j] != quote && src[j] != '\n' {
				j++
			}
			end := j + 1
			if j >= len(src) || src[j] == '\n' {
				end = j
			}
			buf.WriteString(src[i:end])
			i = end
			continue
		case c == '{':
			if s := strings.TrimSpace(buf.String()); s != "" {
				out = append(out, token{text: s, line: startLine, opens: true})
				buf.Reset()
				i++
				startLine = line
				continue
			}
			out = append(out, token{line: line, opens: true})
			i++
			startLine = line
			continue
		case c == '}':
			flush()
			out = append(out, token{line: line, close: true})
			i++
			startLine = line
			continue
		}
		if buf.Len() == 0 {
			startLine = line
		}
		buf.WriteByte(c)
		i++
	}
	flush()
	return out, nil
}
