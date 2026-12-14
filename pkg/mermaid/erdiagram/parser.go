package erdiagram

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// Parse reads one Mermaid erDiagram and returns its model.
//
// The grammar is a hand written port of Mermaid 12.4.1's
// `diagrams/er/parser/erDiagram.jison`; see the package comment for what is
// supported and what is not.
func Parse(src string) (*Diagram, error) {
	frontTitle, body := splitFrontMatter(src)
	p := &parser{
		scanner: &scanner{src: body, line: 1},
		d:       &Diagram{Direction: TB},
	}
	if err := p.parseDocument(); err != nil {
		return nil, err
	}
	p.resolveStyles()
	if p.d.Title == "" {
		p.d.Title = frontTitle
	}
	return p.d, nil
}

// splitFrontMatter removes a leading YAML front matter block and returns its
// title. The block's lines are replaced with empty lines instead of being cut,
// so every error keeps pointing at the line the author sees.
func splitFrontMatter(src string) (title, body string) {
	lines := strings.Split(src, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) || strings.TrimSpace(lines[i]) != "---" {
		return "", src
	}
	end := -1
	for j := i + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == "---" {
			end = j
			break
		}
	}
	if end < 0 {
		return "", src
	}
	for k := i + 1; k < end; k++ {
		line := lines[k]
		if line != strings.TrimLeft(line, " \t") {
			// Nested under `config:`; Mermaid's diagram title is top level.
			lines[k] = ""
			continue
		}
		if name, value, ok := strings.Cut(line, ":"); ok &&
			strings.EqualFold(strings.TrimSpace(name), "title") {
			title = strings.Trim(strings.TrimSpace(value), `"'`)
		}
		lines[k] = ""
	}
	lines[i], lines[end] = "", ""
	return title, strings.Join(lines, "\n")
}

type parser struct {
	*scanner
	d *Diagram

	// classDefs holds `classDef name styles` declarations.
	classDefs map[string]map[string]string
	// classOf records `class`/`:::` assignments per entity, applied in a
	// post pass so that a class may be declared after the entity that uses
	// it (upstream only resolves classes declared earlier, which makes
	// forward references silently do nothing).
	classOf map[string][]string
	// styleOf records `style entity styles` directives, also applied last.
	styleOf map[string]map[string]string
}

func (p *parser) parseDocument() error {
	p.skipBlank()
	if p.eof() {
		return p.errorf("expected 'erDiagram' header")
	}
	if !p.matchKeyword("erDiagram") {
		return p.errorf("expected 'erDiagram' header")
	}
	for {
		p.skipBlank()
		if p.eof() {
			return nil
		}
		if err := p.statement(); err != nil {
			return err
		}
		p.skipSpaces()
		for p.skipComment() {
			p.skipSpaces()
		}
		if p.eof() {
			return nil
		}
		switch p.peek() {
		case ';':
			p.advance()
		case '\n':
			p.newline()
		default:
			return p.errorf("unexpected %q after statement", string(p.peek()))
		}
	}
}

// skipBlank consumes spaces, newlines and `%%` comments.
func (p *parser) skipBlank() {
	for {
		p.skipSpaces()
		if p.skipComment() {
			continue
		}
		if p.atNewline() {
			p.newline()
			continue
		}
		return
	}
}

// statement dispatches one line of the document.
func (p *parser) statement() error {
	switch {
	case p.atKeyword("accTitle"):
		p.matchKeyword("accTitle")
		return p.parseAccessibility(true)
	case p.atKeyword("accDescr"):
		p.matchKeyword("accDescr")
		return p.parseAccessibility(false)
	case p.atKeyword("direction"):
		p.matchKeyword("direction")
		return p.parseDirection()
	case p.atKeyword("classDef"):
		p.matchKeyword("classDef")
		return p.parseClassDef()
	case p.atKeyword("class"):
		p.matchKeyword("class")
		return p.parseClass()
	case p.atKeyword("style"):
		p.matchKeyword("style")
		return p.parseStyle()
	case p.atKeyword("subgraph"):
		return p.errorf("subgraph is not supported by the ER renderer")
	case p.atTitleStatement():
		return p.parseTitle()
	}
	return p.parseEntityStatement()
}

// atKeyword reports whether kw (case insensitive) is at the cursor, with a
// word boundary after it.
func (p *parser) atKeyword(kw string) bool {
	if len(p.src)-p.pos < len(kw) {
		return false
	}
	if !strings.EqualFold(p.src[p.pos:p.pos+len(kw)], kw) {
		return false
	}
	if p.pos+len(kw) < len(p.src) && isWordByte(p.src[p.pos+len(kw)]) {
		return false
	}
	return true
}

// atTitleStatement recognises `title: x`, `title x` and `title {x}`. A bare
// `title` (or `title` followed by a relationship operator) is left to the
// entity parser, because upstream has no title token for erDiagram and an
// entity may legitimately be called "title".
func (p *parser) atTitleStatement() bool {
	if !p.atKeyword("title") {
		return false
	}
	rest := strings.TrimLeft(p.src[p.pos+len("title"):], " \t")
	if rest == "" || rest[0] == '\n' {
		return false
	}
	switch rest[0] {
	case '|', 'o', '}', '{', '.', '-', '[', ':':
		return rest[0] == ':' || rest[0] == '{'
	}
	return true
}

func (p *parser) parseTitle() error {
	p.matchKeyword("title")
	p.skipSpaces()
	if p.matchLiteral(":") {
		p.skipSpaces()
	}
	if p.peek() == '{' {
		text, err := p.readBracedText()
		if err != nil {
			return err
		}
		p.d.Title = text
		return nil
	}
	p.d.Title = p.restOfLine()
	return nil
}

// readBracedText reads `{ ... }` keeping the inner text verbatim (trimmed).
func (p *parser) readBracedText() (string, error) {
	if p.peek() != '{' {
		return "", p.errorf("expected '{'")
	}
	open := p.line
	p.advance()
	start := p.pos
	for !p.eof() {
		if p.peek() == '}' {
			text := p.src[start:p.pos]
			p.advance()
			return strings.TrimSpace(text), nil
		}
		p.advance()
	}
	return "", &syntaxError{line: open, msg: "unterminated '{' block"}
}

func (p *parser) parseAccessibility(title bool) error {
	p.skipSpaces()
	if p.matchLiteral(":") {
		text := p.restOfLine()
		if title {
			p.d.Title = text
		} else {
			p.d.Description = text
		}
		return nil
	}
	if p.peek() == '{' {
		text, err := p.readBracedText()
		if err != nil {
			return err
		}
		p.d.Description = text
		return nil
	}
	if title {
		return p.errorf("expected ':' after accTitle")
	}
	return p.errorf("expected ':' or '{' after accDescr")
}

func (p *parser) parseDirection() error {
	p.skipSpaces()
	word := strings.ToUpper(p.readWord())
	// The jison rule is `.*direction\s+TB[^\n]*`, so anything after the
	// direction on the same line is ignored.
	p.restOfLine()
	switch Direction(word) {
	case TB, BT, LR, RL:
		p.d.Direction = Direction(word)
		return nil
	case "":
		return p.errorf("expected a direction (TB, BT, LR or RL)")
	}
	return p.errorf("unknown direction %q (expected TB, BT, LR or RL)", word)
}

func (p *parser) parseClassDef() error {
	p.skipSpaces()
	ids := p.readStyleIDs()
	if len(ids) == 0 {
		return p.errorf("expected a class name after classDef")
	}
	p.skipSpaces()
	decls := parseStyleDecls(p.restOfLine())
	if p.classDefs == nil {
		p.classDefs = make(map[string]map[string]string)
	}
	for _, id := range ids {
		if p.classDefs[id] == nil {
			p.classDefs[id] = make(map[string]string)
		}
		for k, v := range decls {
			p.classDefs[id][k] = v
		}
	}
	return nil
}

func (p *parser) parseClass() error {
	p.skipSpaces()
	ids := p.readStyleIDs()
	if len(ids) == 0 {
		return p.errorf("expected an entity name after class")
	}
	p.skipSpaces()
	classes := p.readStyleIDs()
	if len(classes) == 0 {
		return p.errorf("expected a class name after class %s", strings.Join(ids, ","))
	}
	for _, id := range ids {
		p.assignClasses(id, classes)
	}
	return nil
}

func (p *parser) parseStyle() error {
	p.skipSpaces()
	ids := p.readStyleIDs()
	if len(ids) == 0 {
		return p.errorf("expected an entity name after style")
	}
	p.skipSpaces()
	decls := parseStyleDecls(p.restOfLine())
	if len(decls) == 0 {
		return p.errorf("expected style declarations such as fill:#f9f")
	}
	if p.styleOf == nil {
		p.styleOf = make(map[string]map[string]string)
	}
	for _, id := range ids {
		if p.styleOf[id] == nil {
			p.styleOf[id] = make(map[string]string)
		}
		for k, v := range decls {
			p.styleOf[id][k] = v
		}
	}
	return nil
}

// readStyleIDs reads a comma separated id list (`a,b`) and stops at
// whitespace or at the end of the line.
func (p *parser) readStyleIDs() []string {
	var out []string
	for {
		p.skipSpaces()
		start := p.pos
		for !p.eof() {
			c := p.peek()
			if c == ',' || c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ';' ||
				c == ':' || c == '{' || c == '}' {
				break
			}
			p.advance()
		}
		if p.pos > start {
			out = append(out, p.src[start:p.pos])
		}
		if p.peek() != ',' {
			return out
		}
		p.advance()
	}
}

// assignClasses records that entity id belongs to the given style classes.
func (p *parser) assignClasses(id string, classes []string) {
	if len(classes) == 0 {
		return
	}
	if p.classOf == nil {
		p.classOf = make(map[string][]string)
	}
	p.classOf[id] = append(p.classOf[id], classes...)
}

// readEntityName reads an entity name: a bare word (`CAR`, `LINE-ITEM`) or a
// quoted string (`"NAMED-DRIVER"`).
func (p *parser) readEntityName() (string, error) {
	if p.peek() == '"' {
		return p.readQuoted(true)
	}
	start := p.pos
	for !p.eof() {
		r, size := utf8.DecodeRuneInString(p.src[p.pos:])
		if !isNameRune(r) {
			break
		}
		p.advanceRune(size)
	}
	if p.pos == start {
		if p.eof() {
			return "", p.errorf("expected an entity name")
		}
		return "", p.errorf("expected an entity name, found %q", string(p.peek()))
	}
	return p.src[start:p.pos], nil
}

// readAlias reads the `[alias]` form, or the `as alias` extension.
func (p *parser) readAliasBracket() (string, error) {
	if p.peek() != '[' {
		return "", p.errorf("expected '['")
	}
	open := p.line
	p.advance()
	p.skipSpaces()
	var alias string
	if p.peek() == '"' {
		text, err := p.readQuoted(false)
		if err != nil {
			return "", err
		}
		alias = text
	} else {
		text, err := p.readEntityName()
		if err != nil {
			return "", err
		}
		alias = text
	}
	p.skipSpaces()
	if p.peek() != ']' {
		return "", &syntaxError{line: open, msg: "expected ']' to close the entity alias"}
	}
	p.advance()
	if strings.TrimSpace(alias) == "" {
		return "", &syntaxError{line: open, msg: "entity alias must not be empty"}
	}
	return alias, nil
}

// parseEntityStatement parses every form that starts with an entity name:
// a standalone declaration, an attribute block, or a relationship.
func (p *parser) parseEntityStatement() error {
	name, err := p.readEntityName()
	if err != nil {
		return err
	}
	alias := ""
	var classes []string
	for {
		p.skipSpaces()
		switch {
		case p.peek() == '[':
			a, err := p.readAliasBracket()
			if err != nil {
				return err
			}
			if alias == "" {
				alias = a
			}
		case p.matchLiteral(":::"):
			classes = append(classes, p.readStyleIDs()...)
		case p.atKeyword("as"):
			p.matchKeyword("as")
			p.skipSpaces()
			a, err := p.readEntityName()
			if err != nil {
				return err
			}
			if alias == "" {
				alias = a
			}
		default:
			goto done
		}
	}
done:
	p.skipSpaces()
	if p.peek() == '{' {
		p.d.entity(name)
		p.d.setAlias(name, alias)
		p.assignClasses(name, classes)
		attrs, err := p.readAttributes()
		if err != nil {
			return err
		}
		e := p.d.entity(name)
		e.Attributes = append(e.Attributes, attrs...)
		return nil
	}
	p.d.entity(name)
	p.d.setAlias(name, alias)
	p.assignClasses(name, classes)
	spec, ok, err := p.tryRelSpec()
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return p.parseRelationship(name, spec)
}

// parseRelationship finishes `A <spec> B : role`.
func (p *parser) parseRelationship(a string, spec RelSpec) error {
	p.skipSpaces()
	b, err := p.readEntityName()
	if err != nil {
		return err
	}
	// Optional alias and classes on the target, mirroring the jison rules
	// that allow `A ||--o{ B:::foo : label`.
	for {
		p.skipSpaces()
		if p.peek() == '[' {
			alias, err := p.readAliasBracket()
			if err != nil {
				return err
			}
			p.d.entity(b)
			p.d.setAlias(b, alias)
			continue
		}
		if p.matchLiteral(":::") {
			classes := p.readStyleIDs()
			p.d.entity(b)
			p.assignClasses(b, classes)
			continue
		}
		break
	}
	p.skipSpaces()
	if p.peek() != ':' {
		if p.eof() || p.atNewline() {
			return p.errorf("expected ':' and a relationship label")
		}
		return p.errorf("expected ':' and a relationship label, found %q", string(p.peek()))
	}
	p.advance()
	role := parseRole(p.restOfLine())
	p.d.entity(b)
	p.d.Relations = append(p.d.Relations, &Relationship{
		EntityA: a,
		RoleA:   role,
		EntityB: b,
		Spec:    spec,
	})
	return nil
}

// parseRole strips the quotes of `: "insured for"` and drops a trailing
// `%%` comment, matching the jison role rule.
func parseRole(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.Index(raw, "%%"); i >= 0 && !strings.HasPrefix(raw, `"`) {
		raw = strings.TrimSpace(raw[:i])
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		return raw[1 : len(raw)-1]
	}
	return raw
}

// readAttributes reads `{ ... }` attribute rows.
func (p *parser) readAttributes() ([]Attribute, error) {
	if p.peek() != '{' {
		return nil, p.errorf("expected '{'")
	}
	open := p.line
	p.advance()
	var attrs []Attribute
	for {
		p.skipBlockSpace()
		if p.eof() {
			return nil, &syntaxError{line: open, msg: "unterminated attribute block"}
		}
		if p.peek() == '}' {
			p.advance()
			return attrs, nil
		}
		attr, err := p.readAttribute()
		if err != nil {
			return nil, err
		}
		attrs = append(attrs, attr)
	}
}

// skipBlockSpace skips whitespace and `%%` comments inside an attribute
// block. The jison lexer skips `<block>\s+` and `<block>[\n]+`, so attribute
// rows are delimited by token structure rather than by lines.
func (p *parser) skipBlockSpace() {
	for {
		p.skipSpaces()
		if p.peek() == '\n' {
			p.advance()
			continue
		}
		if p.skipComment() {
			continue
		}
		return
	}
}

func (p *parser) readAttribute() (Attribute, error) {
	typ, err := p.readAttrWord("attribute type")
	if err != nil {
		return Attribute{}, err
	}
	if p.peek() == '?' {
		p.advance()
		typ += "?"
	}
	p.skipBlockSpace()
	name, err := p.readAttrWord("attribute name")
	if err != nil {
		return Attribute{}, err
	}
	attr := Attribute{Type: parseGenericType(typ), Name: name}
	for {
		p.skipBlockSpace()
		if key, ok := p.matchAttrKey(); ok {
			attr.Keys = append(attr.Keys, key)
			continue
		}
		if len(attr.Keys) > 0 && p.peek() == ',' {
			p.advance()
			continue
		}
		break
	}
	p.skipBlockSpace()
	if p.peek() == '"' {
		comment, err := p.readQuoted(false)
		if err != nil {
			return Attribute{}, err
		}
		attr.Comment = comment
	}
	return attr, nil
}

// matchAttrKey consumes PK, FK or UK when it stands alone, using the same
// JavaScript `\b...\b` boundary the jison lexer uses.
func (p *parser) matchAttrKey() (string, bool) {
	for _, key := range []string{"PK", "FK", "UK"} {
		if !strings.HasPrefix(p.src[p.pos:], key) {
			continue
		}
		end := p.pos + len(key)
		if end < len(p.src) && isASCIINameByte(p.src[end]) {
			continue
		}
		p.pos = end
		return key, true
	}
	return "", false
}

// readAttrWord reads one attribute word: a backtick escaped run
// (`geo.accuracy`), a tilde generic (`type~T~`), or a bare run of the
// attribute character class.
func (p *parser) readAttrWord(what string) (string, error) {
	if p.peek() == '`' {
		open := p.line
		p.advance()
		start := p.pos
		for !p.eof() && p.peek() != '`' {
			p.advance()
		}
		if p.eof() {
			return "", &syntaxError{line: open, msg: "unterminated backtick escaped " + what}
		}
		text := p.src[start:p.pos]
		p.advance()
		if text == "" {
			return "", &syntaxError{line: open, msg: "empty backtick escaped " + what}
		}
		return text, nil
	}
	start := p.pos
	// The tilde form allows anything but whitespace between two tildes.
	if run := p.peekNonSpaceRun(); strings.Count(run, "~") >= 2 {
		p.pos += len(run)
		return run, nil
	}
	if p.eof() || !isAttrStartByte(p.peek()) {
		if p.eof() {
			return "", p.errorf("expected an %s", what)
		}
		return "", p.errorf("unexpected %q where an %s was expected", string(p.peek()), what)
	}
	for !p.eof() && isAttrByte(p.peek()) {
		p.pos++
	}
	return p.src[start:p.pos], nil
}

// isAttrStartByte is the jison attribute word first character class
// `[\*A-Za-z_\u00C0-\uFFFF]`, widened with '<' so `List<string>` parses and
// with '`' handled separately.
func isAttrStartByte(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= 0x80:
		return true
	}
	return b == '_' || b == '*' || b == '<'
}

// parseGenericType turns Mermaid's `type~T~` escape into `type<T>`.
func parseGenericType(t string) string {
	if !strings.Contains(t, "~") {
		return t
	}
	var b strings.Builder
	open := true
	for _, r := range t {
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
	return b.String()
}

// --- relationship operators ---------------------------------------------

// tryRelSpec parses `card line card` if one starts at the cursor.
func (p *parser) tryRelSpec() (RelSpec, bool, error) {
	save, saveLine := p.pos, p.line
	left, ok := p.parseCardinality()
	if !ok {
		p.pos, p.line = save, saveLine
		return RelSpec{}, false, nil
	}
	rel, ok := p.parseRelType()
	if !ok {
		p.pos, p.line = save, saveLine
		return RelSpec{}, false, p.errorf("expected a relationship line type ('--', '..', '-.' or '.-')")
	}
	right, ok := p.parseCardinality()
	if !ok {
		p.pos, p.line = save, saveLine
		return RelSpec{}, false, p.errorf("expected a cardinality after the relationship line type")
	}
	return RelSpec{CardA: right, CardB: left, RelType: rel}, true, nil
}

var cardSymbols = []struct {
	text string
	card Cardinality
}{
	{"||", OnlyOne},
	{"|o", ZeroOrOne},
	{"o|", ZeroOrOne},
	{"}o", ZeroOrMore},
	{"o{", ZeroOrMore},
	{"}|", OneOrMore},
	{"|{", OneOrMore},
}

// cardTexts lists the word spellings of the cardinalities, longest first so
// that "one or more" wins over "one".
var cardTexts = []struct {
	text string
	card Cardinality
}{
	{"zero or more", ZeroOrMore},
	{"zero or many", ZeroOrMore},
	{"one or zero", ZeroOrOne},
	{"zero or one", ZeroOrOne},
	{"one or more", OneOrMore},
	{"one or many", OneOrMore},
	{"only one", OnlyOne},
	{"many(1)", OneOrMore},
	{"many(0)", ZeroOrMore},
	{"many", ZeroOrMore},
	{"one", OnlyOne},
	{"1+", OneOrMore},
	{"0+", ZeroOrMore},
	{"1", OnlyOne},
}

// relSymbols are the punctuation spellings of the relationship line type.
var relSymbols = []struct {
	text string
	rel  Identification
}{
	{"--", Identifying},
	{"..", NonIdentifying},
	{"-.", NonIdentifying},
	{".-", NonIdentifying},
}

// relWords are the word spellings, longest first.
var relWords = []struct {
	text string
	rel  Identification
}{
	{"optionally to", NonIdentifying},
	{"to", Identifying},
}

func init() {
	sort.SliceStable(cardTexts, func(i, j int) bool {
		return len(cardTexts[i].text) > len(cardTexts[j].text)
	})
}

func (p *parser) parseCardinality() (Cardinality, bool) {
	// The jison lexer skips whitespace between every token, so `|| -- o{`
	// and `one or zero to zero or many` tokenise the same way as the
	// compact spellings.
	p.skipSpaces()
	// MD_PARENT is `u` with a relationship line right after it.
	if c := p.peek(); c == 'u' || c == 'U' {
		switch p.peekAt(1) {
		case '.', '-', '|':
			p.advance()
			return MDParent, true
		}
	}
	for _, sym := range cardSymbols {
		if p.matchLiteral(sym.text) {
			return sym.card, true
		}
	}
	lower := strings.ToLower(p.src[p.pos:])
	for _, w := range cardTexts {
		if !strings.HasPrefix(lower, w.text) {
			continue
		}
		end := p.pos + len(w.text)
		if end < len(p.src) {
			r, _ := utf8.DecodeRuneInString(p.src[end:])
			if isNameRune(r) {
				continue
			}
		}
		p.pos = end
		return w.card, true
	}
	return "", false
}

func (p *parser) parseRelType() (Identification, bool) {
	p.skipSpaces()
	for _, t := range relSymbols {
		if p.matchLiteral(t.text) {
			return t.rel, true
		}
	}
	for _, t := range relWords {
		if p.matchFold(t.text, true) {
			return t.rel, true
		}
	}
	return "", false
}

// resolveStyles folds classDef and style declarations into each entity, in the
// order Mermaid applies them: class styles first, then inline `style`.
func (p *parser) resolveStyles() {
	for _, e := range p.d.Entities {
		if classes, ok := p.classOf[e.ID]; ok {
			e.Classes = append([]string(nil), classes...)
			for _, class := range classes {
				e.addStyles(p.classDefs[class])
			}
		}
		if decls, ok := p.styleOf[e.ID]; ok {
			e.addStyles(decls)
		}
	}
}
