// Package classdiagram parses and renders Mermaid class diagrams
// (classDiagram / classDiagram-v2) as a pure Go port of
// packages/mermaid/src/diagrams/class of mermaid 12.4.1.
//
// The parser follows parser/classDiagram.jison: a class is declared with
// `class A`, members are attached through a `{ ... }` body or through
// `A : member` statements, relations use the Aggregation / Extension /
// Composition / Dependency / Lollipop markers with a solid or dotted line,
// and annotations, namespaces, notes, classDef/style/cssClass and direction
// statements are all understood.
//
// The renderer reproduces svgDraw.js: a class box has a centred title
// section (annotations first, then `Name<Type>`), one horizontal divider per
// member section (attributes, then methods) and left aligned member rows.
// Relations are drawn with Mermaid's marker shapes (hollow triangle, filled
// and hollow diamond, open arrow, lollipop), an edge label with a background
// box and cardinalities next to each end. Layout is dagre, like upstream.
//
// Not supported (rejected with a clear error, never silently ignored):
// nested class bodies inside a `{ }` body (the jison OPEN_IN_STRUCT token),
// and `%%{...}%%` directives other than being skipped. `click`/`href` links
// are parsed and kept in the model but the SVG stays a plain image.
//
// Rendering never panics: if the layout engine fails on a graph (or returns a
// degenerate layout with overlapping boxes), the renderer falls back to a
// simple layered grid so the diagram is still drawn (see fallback.go).
package classdiagram

import "liyp.cc/cofellow/pkg/mermaid/diagram"

// Visibility is a member's UML visibility marker.
type Visibility string

// The visibility values of classTypes.ts (visibilityValues).
const (
	VisibilityNone      Visibility = ""
	VisibilityPublic    Visibility = "+"
	VisibilityPrivate   Visibility = "-"
	VisibilityProtected Visibility = "#"
	VisibilityPackage   Visibility = "~"
)

// Member is one attribute or method of a class, the Go form of ClassMember.
type Member struct {
	Visibility Visibility
	// Name is the member id with generic types still in `~T~` form.
	Name string
	// Parameters are the raw method parameters (methods only).
	Parameters string
	// ReturnType is the method return type (methods only).
	ReturnType string
	// Classifier is "*" (abstract / italic) or "$" (static / underlined).
	Classifier string
	// Method reports whether the member is a method (has a `()`).
	Method bool
}

// Display returns the text drawn inside the class box, matching
// ClassMember.getDisplayDetails: visibility, name, parameters and return type
// with `~T~` turned into `<T>`.
func (m Member) Display() string {
	s := string(m.Visibility) + ParseGenericTypes(m.Name)
	if m.Method {
		s += "(" + ParseGenericTypes(trimSpace(m.Parameters)) + ")"
		if rt := trimSpace(m.ReturnType); rt != "" {
			s += " : " + ParseGenericTypes(rt)
		}
	}
	return trimSpace(s)
}

// Class is one parsed class box (ClassNode in classTypes.ts).
type Class struct {
	// ID is the (sanitised) class name without its generic type.
	ID string
	// Label is the display label, which `class A["Label"]` overrides.
	Label string
	// Type is the generic type of `class Stack~T~`, without the tildes.
	Type string
	// Annotations are the `<<interface>>` style markers, without brackets.
	Annotations []string
	// Members are the attribute rows, Methods the method rows.
	Members []Member
	Methods []Member
	// CssClasses are the classDef / cssClass names applied to this class.
	CssClasses []string
	// Styles are the raw `style A fill:...` declarations.
	Styles []string
	// Namespace is the qualified id of the namespace this class lives in.
	Namespace string

	// Link, LinkTarget and Tooltip come from click/href statements.
	Link       string
	LinkTarget string
	Tooltip    string
}

// Title is the text drawn as the class title: the label plus its generic
// type, exactly like svgDraw.getClassTitleString.
func (c *Class) Title() string {
	if c.Type == "" {
		return c.Label
	}
	return c.Label + "<" + ParseGenericTypes(c.Type) + ">"
}

// TitleLines returns the annotation lines followed by the title line.
func (c *Class) TitleLines() []string {
	lines := make([]string, 0, len(c.Annotations)+1)
	for _, a := range c.Annotations {
		lines = append(lines, "«"+a+"»")
	}
	return append(lines, c.Title())
}

// RelationType is the marker drawn at one end of a relation
// (ClassDB.relationType).
type RelationType int

// The relation markers of classDb.ts. RelNone is the zero value so an end
// that was never filled in never draws a marker.
const (
	RelNone RelationType = iota
	RelAggregation
	RelExtension
	RelComposition
	RelDependency
	RelLollipop
)

// LineType is the stroke style of a relation (ClassDB.lineType).
type LineType int

// The line styles of classDb.ts.
const (
	LineSolid LineType = iota
	LineDotted
)

// Relation is one parsed relation between two classes.
type Relation struct {
	ID1 string
	ID2 string
	// Cardinality1 is the multiplicity written next to ID1 ("1", "0..*").
	Cardinality1 string
	// Cardinality2 is the multiplicity written next to ID2.
	Cardinality2 string
	// Type1 is the marker at the ID1 end, Type2 the marker at the ID2 end.
	Type1 RelationType
	Type2 RelationType
	Line  LineType
	// Title is the `: label` text.
	Title string
	// Class1/Class2 are the `:::css` style classes of each end.
	Class1 string
	Class2 string
}

// Note is a `note "..."` / `note for A "..."` annotation.
type Note struct {
	ID    string
	Class string
	Text  string
}

// Namespace is a `namespace A.B { ... }` block.
type Namespace struct {
	ID     string
	Label  string
	Parent string
	// Explicit is false for the ancestors auto-created by a dotted name.
	Explicit bool
}

// StyleClass is a `classDef name fill:#f00,stroke:#333` definition.
type StyleClass struct {
	ID     string
	Styles []string
}

// Diagram is one parsed class diagram.
type Diagram struct {
	// Title is the accessibility title (accTitle).
	Title string
	// Description is the accessibility description (accDescr).
	Description string

	Direction diagram.Direction

	Classes    []*Class
	Relations  []*Relation
	Notes      []*Note
	Namespaces []*Namespace

	// StyleClasses maps a classDef id to its declaration.
	StyleClasses map[string]*StyleClass

	index map[string]*Class
}

// Class returns the class with the given id, or nil.
func (d *Diagram) Class(id string) *Class {
	if d == nil {
		return nil
	}
	if c, ok := d.index[id]; ok {
		return c
	}
	return nil
}

// StyleOf resolves the inline style declarations that apply to a class:
// its `classDef` classes first (in declaration order), then `style`
// statements. Later declarations win, like an inline style attribute in
// Mermaid.
func (d *Diagram) StyleOf(c *Class) map[string]string {
	if d == nil || c == nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range c.CssClasses {
		sc := d.StyleClasses[name]
		if sc == nil {
			continue
		}
		applyStyles(out, sc.Styles)
	}
	applyStyles(out, c.Styles)
	if len(out) == 0 {
		return nil
	}
	return out
}

func (d *Diagram) classOrCreate(id string) *Class {
	if c, ok := d.index[id]; ok {
		return c
	}
	c := &Class{ID: id, Label: id}
	d.index[id] = c
	d.Classes = append(d.Classes, c)
	return c
}
