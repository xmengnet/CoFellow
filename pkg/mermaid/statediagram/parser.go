package statediagram

import (
	"fmt"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
)

// Parse parses a Mermaid state diagram (stateDiagram or stateDiagram-v2).
// Every error carries the 1-based source line it was found on.
func Parse(src string) (*Diagram, error) {
	p := &parser{d: &Diagram{
		Direction:    diagram.TB,
		StyleClasses: map[string]*StyleClass{},
		index:        map[string]*State{},
	}}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	seenHeader := false
	for i := 0; i < len(lines); i++ {
		lineNo := i + 1
		line, ok := stripComment(lines[i])
		if !ok {
			continue
		}
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if !seenHeader {
			if isHeader(s) {
				seenHeader = true
				continue
			}
			return nil, fmt.Errorf("line %d: expected stateDiagram or stateDiagram-v2, found %q", lineNo, s)
		}
		// A multi-line note swallows everything up to "end note".
		if pending := p.pendingNote; pending != nil {
			if strings.EqualFold(strings.TrimSpace(s), "end note") {
				p.finishNote()
				continue
			}
			p.noteBody = append(p.noteBody, strings.TrimSpace(s))
			continue
		}
		consumed, err := p.statement(s, lineNo, lines, &i)
		if err != nil {
			return nil, err
		}
		if !consumed {
			continue
		}
	}
	if p.pendingNote != nil {
		p.finishNote()
	}
	if !seenHeader {
		return nil, fmt.Errorf("line 1: expected stateDiagram or stateDiagram-v2")
	}
	return p.d, nil
}

type parser struct {
	d     *Diagram
	stack []string // composite state ids, innermost last

	// region index per composite (the `--` divider count).
	region map[string]int

	// pendingNote collects a multi-line `note ... end note` block.
	pendingNote *Note
	noteBody    []string
}

func (p *parser) parent() string {
	if len(p.stack) == 0 {
		return ""
	}
	return p.stack[len(p.stack)-1]
}

func (p *parser) statement(s string, line int, lines []string, idx *int) (bool, error) {
	if s == "}" {
		if len(p.stack) == 0 {
			return true, fmt.Errorf("line %d: unexpected '}'", line)
		}
		p.stack = p.stack[:len(p.stack)-1]
		return true, nil
	}
	if s == "--" {
		parent := p.parent()
		if parent == "" {
			return true, fmt.Errorf("line %d: '--' divider outside a composite state", line)
		}
		if p.region == nil {
			p.region = map[string]int{}
		}
		p.region[parent]++
		return true, nil
	}
	low := strings.ToLower(s)
	switch {
	case hasKeyword(low, "direction"):
		return true, p.direction(s, line)
	case strings.EqualFold(s, "hide empty description"):
		p.d.HideEmptyDescription = true
		return true, nil
	case hasKeyword(low, "acctitle"):
		p.d.Title = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s[len("accTitle"):]), ":"))
		return true, nil
	case hasKeyword(low, "accdescr"):
		p.d.Description = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s[len("accDescr"):]), ":"))
		return true, nil
	case hasKeyword(low, "classdef"):
		return true, p.classDef(s, line)
	case hasKeyword(low, "class") && len(s) > len("class") && (s[len("class")] == ' ' || s[len("class")] == '\t'):
		return true, p.applyClass(s, line)
	case hasKeyword(low, "style"):
		return true, p.styleStatement(s, line)
	case hasKeyword(low, "note"):
		return p.noteStatement(s, line, lines, idx)
	case hasKeyword(low, "click"):
		return true, p.clickStatement(s, line)
	case hasKeyword(low, "state"):
		return p.stateStatement(s, line, lines, idx)
	case hasKeyword(low, "scale"):
		return true, nil
	}
	if idx := strings.Index(s, "-->"); idx >= 0 {
		return true, p.transition(s, line)
	}
	if id, descr, ok := splitDescription(s); ok {
		st := p.stateOrCreate(id, line)
		p.addDescription(st, descr)
		return true, nil
	}
	if s == "[*]" {
		p.edgeState(s, line, true)
		return true, nil
	}
	// A bare id: declare the state.
	if isStateID(s) {
		p.stateOrCreate(s, line)
		return true, nil
	}
	return true, fmt.Errorf("line %d: unrecognized statement %q", line, s)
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

// stateStatement handles `state Foo`, `state "desc" as Foo`, and their
// `{ ... }` composite forms.
func (p *parser) stateStatement(s string, line int, lines []string, idx *int) (bool, error) {
	rest := strings.TrimSpace(s[len("state"):])
	if rest == "" {
		return true, fmt.Errorf("line %d: missing state name", line)
	}
	opens := false
	if strings.HasSuffix(rest, "{") {
		opens = true
		rest = strings.TrimSpace(strings.TrimSuffix(rest, "{"))
	}
	descr := ""
	id := ""
	// `state X <<fork>>`
	typ := StateDefault
	if cut, suffix := cutAnnotation(rest); suffix != "" {
		typ = annotationType(suffix)
		rest = strings.TrimSpace(cut)
	}
	if strings.HasPrefix(rest, `"`) {
		text, tail := readQuoted(rest)
		descr = text
		tail = strings.TrimSpace(tail)
		if hasKeyword(tail, "as") {
			id = strings.TrimSpace(tail[len("as"):])
		} else {
			id = text
		}
	} else {
		id = strings.TrimSpace(rest)
	}
	if id == "" {
		return true, fmt.Errorf("line %d: missing state name", line)
	}
	st := p.stateOrCreate(id, line)
	if descr != "" {
		p.addDescription(st, descr)
	}
	if typ != StateDefault {
		st.Type = typ
	}
	if opens {
		if st.Type == StateDefault {
			st.Type = StateGroup
		}
		p.stack = append(p.stack, st.ID)
	}
	return true, nil
}

// cutAnnotation removes a trailing `<<fork>>` / `[[join]]` marker.
func cutAnnotation(s string) (string, string) {
	if i := strings.LastIndex(s, "<<"); i >= 0 && strings.HasSuffix(s, ">>") {
		return s[:i], s[i:]
	}
	if i := strings.LastIndex(s, "[["); i >= 0 && strings.HasSuffix(s, "]]") {
		return s[:i], "<<" + s[i+2:len(s)-2] + ">>"
	}
	return s, ""
}

func annotationType(marker string) StateType {
	switch strings.ToLower(strings.TrimSpace(marker)) {
	case "<<fork>>":
		return StateFork
	case "<<join>>":
		return StateJoin
	case "<<choice>>":
		return StateChoice
	}
	return StateDefault
}

func (p *parser) transition(s string, line int) error {
	idx := strings.Index(s, "-->")
	left := strings.TrimSpace(s[:idx])
	right := strings.TrimSpace(s[idx+3:])
	label := ""
	if cut, rest, ok := cutLabel(right); ok {
		right, label = cut, rest
	}
	from, err := p.endpoint(left, line, true)
	if err != nil {
		return err
	}
	to, err := p.endpoint(right, line, false)
	if err != nil {
		return err
	}
	p.d.Transitions = append(p.d.Transitions, &Transition{From: from, To: to, Label: label})
	return nil
}

// cutLabel splits `B : label` into ("B", "label").
func cutLabel(s string) (string, string, bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			depth ^= 1
		case ':':
			if depth == 0 && (i+1 >= len(s) || s[i+1] != ':') {
				if i > 0 && s[i-1] == ':' {
					continue
				}
				return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:]), true
			}
		}
	}
	return s, "", false
}

// endpoint resolves one side of a transition, mapping `[*]` onto the
// per-document start/end pseudo state like docTranslator does.
func (p *parser) endpoint(s string, line int, first bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("line %d: transition without a state", line)
	}
	if s == "[*]" {
		return p.edgeState(s, line, first), nil
	}
	if _, rest, ok := strings.Cut(s, ":::"); ok {
		css := strings.TrimSpace(rest)
		st := p.stateOrCreate(s[:len(s)-len(rest)-3], line)
		if css != "" {
			st.Classes = append(st.Classes, css)
		}
		return st.ID, nil
	}
	if !isStateID(s) {
		return "", fmt.Errorf("line %d: invalid state name %q", line, s)
	}
	p.stateOrCreate(s, line)
	return s, nil
}

// edgeState returns the id of the start/end pseudo state of the current
// document, creating it on demand.
func (p *parser) edgeState(s string, line int, start bool) string {
	parent := p.parent()
	base := parent
	if base == "" {
		base = "root"
	}
	typ := StateEnd
	id := base + "_end"
	if start {
		typ = StateStart
		id = base + "_start"
	}
	st := p.stateOrCreate(id, line)
	st.Type = typ
	st.Parent = parent
	return id
}

func (p *parser) stateOrCreate(id string, line int) *State {
	st := p.d.stateOrCreate(id)
	parent := p.parent()
	if parent == "" {
		return st
	}
	if st.Parent == "" {
		st.Parent = parent
	}
	if st.Parent != parent {
		return st
	}
	{
		idx := 0
		if p.region != nil {
			idx = p.region[parent]
		}
		st.Region = idx
		r := p.d.regionOf(parent, idx)
		found := false
		for _, existing := range r.States {
			if existing == st.ID {
				found = true
				break
			}
		}
		if !found && st.ID != parent {
			r.States = append(r.States, st.ID)
		}
	}
	return st
}

func (p *parser) addDescription(st *State, descr string) {
	descr = strings.TrimSpace(descr)
	descr = strings.TrimPrefix(descr, ":")
	descr = strings.TrimSpace(descr)
	if descr == "" {
		return
	}
	st.Descriptions = append(st.Descriptions, descr)
}

// splitDescription splits `A : description` into its id and text.
func splitDescription(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] != ':' {
			continue
		}
		if i+1 < len(s) && (s[i+1] == ':' || s[i+1] == '=') {
			return "", "", false
		}
		id := strings.TrimSpace(s[:i])
		if id == "" || !isStateID(id) {
			return "", "", false
		}
		return id, strings.TrimSpace(s[i+1:]), true
	}
	return "", "", false
}

func (p *parser) noteStatement(s string, line int, lines []string, idx *int) (bool, error) {
	rest := strings.TrimSpace(s[len("note"):])
	pos := NoteFloating
	switch {
	case hasKeyword(rest, "left"):
		pos = NoteLeft
		rest = strings.TrimSpace(rest[len("left"):])
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "of"))
	case hasKeyword(rest, "right"):
		pos = NoteRight
		rest = strings.TrimSpace(rest[len("right"):])
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "of"))
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return true, fmt.Errorf("line %d: note needs a text or a target", line)
	}
	note := &Note{Position: pos}
	if strings.HasPrefix(rest, `"`) {
		text, tail := readQuoted(rest)
		note.Text = text
		tail = strings.TrimSpace(tail)
		if hasKeyword(tail, "as") {
			note.ID = strings.TrimSpace(tail[len("as"):])
		}
	} else {
		target, text, ok := cutLabel(rest)
		if !ok {
			// Text on the following lines, terminated by `end note`.
			note.Target = strings.TrimSpace(rest)
			note.ID = noteID(note.Target, len(p.d.Notes))
			p.pendingNote = note
			p.noteBody = nil
			return true, nil
		}
		note.Target = strings.TrimSpace(target)
		note.Text = strings.TrimSpace(text)
		if note.Text == "" {
			note.ID = noteID(note.Target, len(p.d.Notes))
			p.pendingNote = note
			p.noteBody = nil
			return true, nil
		}
	}
	if note.ID == "" {
		note.ID = noteID(note.Target, len(p.d.Notes))
	}
	p.d.Notes = append(p.d.Notes, note)
	return true, nil
}

func (p *parser) finishNote() {
	if p.pendingNote == nil {
		return
	}
	p.pendingNote.Text = strings.Join(p.noteBody, "\n")
	if p.pendingNote.ID == "" {
		p.pendingNote.ID = noteID(p.pendingNote.Target, len(p.d.Notes))
	}
	p.d.Notes = append(p.d.Notes, p.pendingNote)
	p.pendingNote = nil
	p.noteBody = nil
}

func noteID(target string, n int) string {
	if target == "" {
		return fmt.Sprintf("note%d", n)
	}
	return fmt.Sprintf("note-%s-%d", target, n)
}

func (p *parser) classDef(s string, line int) error {
	rest := strings.TrimSpace(s[len("classDef"):])
	id, styles := splitHead(rest)
	if id == "" {
		return fmt.Errorf("line %d: classDef needs a class name", line)
	}
	sc := p.d.StyleClasses[id]
	if sc == nil {
		sc = &StyleClass{ID: id}
		p.d.StyleClasses[id] = sc
	}
	sc.Styles = append(sc.Styles, splitCSV(styles)...)
	return nil
}

// applyClass handles `class A,B styleClass`.
func (p *parser) applyClass(s string, line int) error {
	rest := strings.TrimSpace(s[len("class"):])
	ids, class := splitHead(rest)
	if ids == "" {
		return fmt.Errorf("line %d: expected 'class <ids> [style]'", line)
	}
	for _, id := range splitCSV(ids) {
		st := p.d.stateOrCreate(id)
		if class != "" {
			st.Classes = append(st.Classes, class)
		}
	}
	return nil
}

// styleStatement handles `style A fill:#f00`.
func (p *parser) styleStatement(s string, line int) error {
	rest := strings.TrimSpace(s[len("style"):])
	ids, styles := splitHead(rest)
	if ids == "" || styles == "" {
		return fmt.Errorf("line %d: expected 'style <ids> <declarations>'", line)
	}
	for _, id := range splitCSV(ids) {
		st := p.d.stateOrCreate(id)
		st.Styles = append(st.Styles, splitCSV(styles)...)
	}
	return nil
}

func (p *parser) clickStatement(s string, line int) error {
	fields := strings.Fields(s)
	if len(fields) < 2 {
		return fmt.Errorf("line %d: incomplete click statement", line)
	}
	st := p.d.State(fields[1])
	if st == nil {
		return nil
	}
	rest := fields[2:]
	if len(rest) > 0 && strings.EqualFold(rest[0], "href") {
		rest = rest[1:]
	}
	if len(rest) > 0 {
		st.Link = unquote(rest[0])
	}
	if len(rest) > 1 {
		st.Tooltip = unquote(rest[1])
	}
	return nil
}

// readQuoted reads a leading "quoted string" and returns it without quotes
// together with the rest of the input.
func readQuoted(s string) (string, string) {
	if !strings.HasPrefix(s, `"`) {
		return "", s
	}
	if end := strings.IndexByte(s[1:], '"'); end >= 0 {
		return s[1 : 1+end], s[end+2:]
	}
	return s[1:], ""
}

// isStateID reports whether s can be a state id.
func isStateID(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch r {
		case ' ', '\t', '{', '}', ':', ';', '"', '\n':
			return false
		}
	}
	return true
}

// hasKeyword reports whether s starts with kw as a whole word (matching is
// case-insensitive, like the state grammar's %options case-insensitive).
func hasKeyword(s, kw string) bool {
	if len(s) < len(kw) || !strings.EqualFold(s[:len(kw)], kw) {
		return false
	}
	if len(s) == len(kw) {
		return true
	}
	c := s[len(kw)]
	return c == ' ' || c == '\t' || c == '"' || c == ':'
}

// isHeader reports whether s is the `stateDiagram` / `stateDiagram-v2`
// declaration.
func isHeader(s string) bool {
	low := strings.ToLower(s)
	return low == "statediagram" || low == "statediagram-v2" ||
		strings.HasPrefix(low, "statediagram-v2 ") || strings.HasPrefix(low, "statediagram ")
}

// stripComment drops `%%` comments and `%%{...}%%` directives. It reports
// false when the whole line was a comment.
func stripComment(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "%%{") {
		// A directive; drop up to the closing `}%%` (may span lines, in
		// which case the remainder of this line is dropped too).
		if i := strings.Index(line, "}%%"); i >= 0 {
			return line[i+3:], true
		}
		return "", false
	}
	if strings.HasPrefix(trimmed, "%%") {
		return "", false
	}
	if i := strings.Index(line, "%%"); i >= 0 {
		return line[:i], true
	}
	return line, true
}

func splitHead(s string) (string, string) {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}
