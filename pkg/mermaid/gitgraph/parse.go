package gitgraph

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
)

// ParseError is a gitGraph syntax error with a 1-based line.
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("gitgraph: line %d: %s", e.Line, e.Msg)
	}
	return "gitgraph: " + e.Msg
}

var attrRe = regexp.MustCompile(`(?i)([a-z]+)\s*:\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^,\s]+)`)

// Parse reads Mermaid gitGraph source.
func Parse(src string) (*Diagram, error) {
	src, title := diagram.StripFrontmatter(src)
	d := &Diagram{
		Direction: LR,
		ByName:    map[string]*Branch{},
	}
	d.Title = title
	p := &parser{d: d}
	if err := p.run(src); err != nil {
		return nil, err
	}
	return d, nil
}

type parser struct {
	d        *Diagram
	commitNo int
}

func (p *parser) run(src string) error {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	header := false
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if k := strings.Index(line, "%%"); k >= 0 {
			line = strings.TrimSpace(line[:k])
		}
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if !header {
			if strings.EqualFold(fields[0], "gitGraph") {
				header = true
				if len(fields) > 1 {
					switch strings.ToUpper(fields[1]) {
					case "LR":
						p.d.Direction = LR
					case "TB", "BT":
						p.d.Direction = TB
					}
				}
				p.ensureBranch("main")
				p.d.Current = "main"
				continue
			}
			return &ParseError{i + 1, "expected gitGraph header"}
		}
		if err := p.statement(fields, line, i+1); err != nil {
			return err
		}
	}
	if !header {
		return &ParseError{1, "expected gitGraph header"}
	}
	return nil
}

func (p *parser) statement(fields []string, line string, no int) error {
	switch strings.ToLower(fields[0]) {
	case "commit":
		attrs := parseAttrs(strings.TrimSpace(line[len(fields[0]):]))
		p.addCommit(attrs, no, false)
		return nil
	case "branch":
		if len(fields) < 2 {
			return &ParseError{no, "branch needs a name"}
		}
		name := strings.Trim(fields[1], `"'`)
		if b := p.d.ByName[name]; b != nil {
			p.d.Current = name
			return nil
		}
		attrs := parseAttrs(strings.TrimSpace(line[len(fields[0])+len(fields[1]):]))
		b := p.ensureBranch(name)
		if v, ok := attrs["order"]; ok {
			b.Order, _ = strconv.Atoi(v)
		}
		// The branch starts at the current head; its first commit inherits it
		// as parent, so no synthetic node is needed.
		b.Head = p.head()
		p.d.Current = name
		return nil
	case "checkout", "switch":
		if len(fields) < 2 {
			return &ParseError{no, "checkout needs a branch name"}
		}
		name := strings.Trim(fields[1], `"'`)
		if p.d.ByName[name] == nil {
			return &ParseError{no, fmt.Sprintf("unknown branch %q", name)}
		}
		p.d.Current = name
		return nil
	case "merge":
		if len(fields) < 2 {
			return &ParseError{no, "merge needs a branch name"}
		}
		name := strings.Trim(fields[1], `"'`)
		src := p.d.ByName[name]
		if src == nil || src.Head == "" {
			return &ParseError{no, fmt.Sprintf("cannot merge %q: no commits", name)}
		}
		attrs := parseAttrs(strings.TrimSpace(line[len(fields[0])+len(fields[1]):]))
		c := p.addCommit(attrs, no, true)
		if c != nil && src.Head != "" {
			c.Parents = append(c.Parents, src.Head)
		}
		return nil
	case "cherry-pick", "cherrypick":
		attrs := parseAttrs(strings.TrimSpace(line[len(fields[0]):]))
		src := p.d.CommitByID(attrs["id"])
		if src == nil {
			return &ParseError{no, "cherry-pick needs an existing id"}
		}
		c := p.addCommit(attrs, no, true)
		if c != nil {
			c.Message = src.Message
			c.Tag = src.Tag
		}
		return nil
	case "options", "acctitle", "accdescr":
		return nil
	}
	return &ParseError{no, fmt.Sprintf("unknown statement %q", fields[0])}
}

func (p *parser) addCommit(attrs map[string]string, no int, merge bool) *Commit {
	b := p.d.ByName[p.d.Current]
	if b == nil {
		return nil
	}
	p.commitNo++
	id := attrs["id"]
	if id == "" {
		id = fmt.Sprintf("c%d", p.commitNo)
	}
	if p.d.CommitByID(id) != nil {
		return nil
	}
	c := &Commit{
		ID:      id,
		Message: attrs["msg"],
		Tag:     attrs["tag"],
		Type:    strings.ToUpper(attrs["type"]),
		Branch:  b.Name,
		Order:   len(p.d.Commits),
	}
	if parent := b.Head; parent != "" {
		c.Parents = append(c.Parents, parent)
	}
	p.d.Commits = append(p.d.Commits, c)
	b.Head = id
	return c
}

func (p *parser) ensureBranch(name string) *Branch {
	if b := p.d.ByName[name]; b != nil {
		return b
	}
	b := &Branch{Name: name, Lane: len(p.d.Branches)}
	p.d.Branches = append(p.d.Branches, b)
	p.d.ByName[name] = b
	return b
}

func (p *parser) head() string {
	if b := p.d.ByName[p.d.Current]; b != nil {
		return b.Head
	}
	return ""
}

func parseAttrs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range attrRe.FindAllStringSubmatch(s, -1) {
		v := m[2]
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[strings.ToLower(m[1])] = v
	}
	return out
}
