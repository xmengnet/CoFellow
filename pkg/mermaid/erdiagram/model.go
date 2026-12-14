package erdiagram

import "strings"

// Cardinality is the symbol drawn at one end of a relationship line. The
// names and spellings match Mermaid's erDiagram.jison cardinality tokens.
type Cardinality string

// The five cardinalities Mermaid knows. MDParent ("u") is accepted by the
// grammar but, exactly like upstream, has no marker: erDb.ts emits the string
// "md_parent" as an arrow type, which edgeMarker.ts does not know, so nothing
// is drawn there.
const (
	ZeroOrOne  Cardinality = "ZERO_OR_ONE"
	ZeroOrMore Cardinality = "ZERO_OR_MORE"
	OneOrMore  Cardinality = "ONE_OR_MORE"
	OnlyOne    Cardinality = "ONLY_ONE"
	MDParent   Cardinality = "MD_PARENT"
)

// Identification is the line type of a relationship.
type Identification string

// Identification values.
const (
	// Identifying is a solid line (Mermaid's "--", "to").
	Identifying Identification = "IDENTIFYING"
	// NonIdentifying is a dashed line (Mermaid's "..", "-.", ".-",
	// "optionally to").
	NonIdentifying Identification = "NON_IDENTIFYING"
)

// Attribute is one row of an entity block: `string name PK, FK "comment"`.
type Attribute struct {
	Type    string
	Name    string
	Comment string
	Keys    []string // PK, FK, UK in authored order
}

// Entity is one entity box.
type Entity struct {
	// ID is the authored entity name; relationships refer to it.
	ID string
	// Alias is the text inside brackets (`p[Person]` -> "Person"). It is
	// drawn as the entity name when set, like erBox.ts does.
	Alias string
	// Attributes are the rows of the entity block, in authored order.
	Attributes []Attribute
	// Classes are the class names attached with ":::name".
	Classes []string
	// Styles are the CSS declarations that apply to this entity, assembled
	// from `style`, `classDef` and `class` statements.
	Styles map[string]string
}

// Label is the text drawn in the entity's header.
func (e *Entity) Label() string {
	if e.Alias != "" {
		return e.Alias
	}
	return e.ID
}

// RelSpec is the cardinality triple between two entities.
//
// The field names follow erDb.ts, whose relSpec rule is
// `cardinality relType cardinality` with `{ cardA: $3, cardB: $1 }`: CardA is
// the cardinality token written next to the *second* (target) entity, CardB
// the one written next to the first (source) entity. getData() then sets
// `arrowTypeStart = cardB` and `arrowTypeEnd = cardA`, so the diagram draws
// the same end symbols Mermaid does.
type RelSpec struct {
	CardA   Cardinality
	CardB   Cardinality
	RelType Identification
}

// Relationship is one line between two entities.
type Relationship struct {
	EntityA string
	// RoleA is the label on the line ("places", "contains", ...). Mermaid
	// calls it roleA because the grammar allows a role on either side; only
	// one label per line is drawn.
	RoleA   string
	EntityB string
	Spec    RelSpec
}

// Dashed reports whether the line is non-identifying (drawn dashed).
func (r *Relationship) Dashed() bool { return r.Spec.RelType == NonIdentifying }

// Direction is the layout direction of the diagram.
type Direction string

// Directions Mermaid accepts for erDiagram.
const (
	TB Direction = "TB"
	BT Direction = "BT"
	LR Direction = "LR"
	RL Direction = "RL"
)

// Diagram is one parsed erDiagram.
type Diagram struct {
	Title       string
	Description string
	Direction   Direction
	Entities    []*Entity
	Relations   []*Relationship
}

// EntityByID returns the entity with the authored name id, or nil.
func (d *Diagram) EntityByID(id string) *Entity {
	for _, e := range d.Entities {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// entity returns the entity with the given name, creating it when missing.
// It mirrors ErDB.addEntity, including the "an alias only fills in an empty
// alias" rule, so that `p[Person]` after `p ||--o{ q : has` still names the
// box Person while `p[Other]` after that does not rename it.
func (d *Diagram) entity(name string) *Entity {
	for _, e := range d.Entities {
		if e.ID == name {
			return e
		}
	}
	e := &Entity{ID: name, Attributes: nil, Styles: nil}
	d.Entities = append(d.Entities, e)
	return e
}

// setAlias records alias on the entity, keeping the first alias that was
// given, like ErDB.addEntity.
func (d *Diagram) setAlias(name, alias string) {
	if alias == "" {
		return
	}
	e := d.entity(name)
	if e.Alias == "" {
		e.Alias = alias
	}
}

// addStyles merges CSS declarations onto an entity.
func (e *Entity) addStyles(decls map[string]string) {
	if len(decls) == 0 {
		return
	}
	if e.Styles == nil {
		e.Styles = make(map[string]string, len(decls))
	}
	for k, v := range decls {
		e.Styles[k] = v
	}
}

// splitIDList splits a comma separated `:::a,b` class list.
func splitIDList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parseStyleDecls parses Mermaid's `fill:#f9f,stroke:#333,color:red` list.
// Unknown fragments are kept verbatim so a later renderer can still see them.
func parseStyleDecls(raw string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		out[k] = strings.TrimSpace(v)
	}
	return out
}
