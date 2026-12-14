// Package statediagram parses and renders Mermaid state diagrams
// (stateDiagram / stateDiagram-v2) as a pure Go port of
// packages/mermaid/src/diagrams/state of mermaid 12.4.1.
//
// The parser follows parser/stateDiagram.jison and stateDb.ts: `[*]` start and
// end pseudo states, `state "description" as id`, `state id { ... }` composite
// states (nested), `--` concurrent regions, `A --> B : label` transitions,
// `<<fork>>` / `<<join>>` / `<<choice>>` (and their `[[fork]]` spelling),
// notes left of / right of / floating, classDef + class + style, direction and
// `hide empty description`.
//
// The renderer reproduces shapes.js and stateRenderer.js: rounded state boxes
// (with the description under a divider for described states), a filled disc
// for the start pseudo state, a ring for the end pseudo state, a small bar for
// fork/join, a diamond for choice, a note with a folded corner, composite
// frames around their children and transitions as smooth curves with a filled
// arrow head and a background box behind the label. Layout is dagre, like
// upstream.
//
// Not supported (documented instead of failing silently): `click` links are
// parsed into the model but the SVG stays static.
//
// Rendering never panics: a transition that starts or ends at a composite
// state is attached to a representative inside it (dagre cannot route to a
// cluster) and clipped to the cluster frame afterwards. If the layout engine
// still fails, the renderer falls back to a simple layered grid so the
// diagram is drawn anyway (see fallback.go).
package statediagram

import "liyp.cc/cofellow/pkg/mermaid/diagram"

// StateType is the kind of a state node (StateStmt.type upstream).
type StateType int

// The state kinds of stateDb.ts.
const (
	StateDefault StateType = iota
	StateStart
	StateEnd
	StateFork
	StateJoin
	StateChoice
	StateDivider
	StateGroup // composite state with a `{ ... }` body
)

func (t StateType) String() string {
	switch t {
	case StateStart:
		return "start"
	case StateEnd:
		return "end"
	case StateFork:
		return "fork"
	case StateJoin:
		return "join"
	case StateChoice:
		return "choice"
	case StateDivider:
		return "divider"
	case StateGroup:
		return "group"
	}
	return "default"
}

// State is one state node.
type State struct {
	ID string
	// Descriptions are the textual descriptions, the first one being the
	// label under the title.
	Descriptions []string
	Type         StateType
	// Parent is the enclosing composite state id ("" at the root).
	Parent string
	// Region is the index of the concurrent region inside Parent.
	Region int
	// Classes are the classDef names applied through `class` statements.
	Classes []string
	// Styles are the raw `style` declarations.
	Styles []string
	// Link and Tooltip come from click statements.
	Link    string
	Tooltip string
}

// Label returns the state's display text: its id, unless a description was
// given, in which case the description is shown instead (mermaid behaviour).
func (s *State) Label() string {
	if len(s.Descriptions) > 0 && s.Descriptions[0] != "" {
		return s.Descriptions[0]
	}
	return s.ID
}

// Transition is one `A --> B : label` edge.
type Transition struct {
	From  string
	To    string
	Label string
}

// NotePosition is where a note is attached relative to its state.
type NotePosition string

// Note positions understood by the parser.
const (
	NoteLeft     NotePosition = "left of"
	NoteRight    NotePosition = "right of"
	NoteFloating NotePosition = ""
)

// Note is one note box.
type Note struct {
	ID       string
	Target   string
	Position NotePosition
	Text     string
}

// StyleClass is one `classDef name fill:#f00` declaration.
type StyleClass struct {
	ID     string
	Styles []string
}

// Region is one concurrent region of a composite state: everything between
// two `--` dividers.
type Region struct {
	Parent string
	Index  int
	States []string
}

// Diagram is one parsed state diagram.
type Diagram struct {
	// Title is the accessibility title (accTitle).
	Title string
	// Description is the accessibility description (accDescr).
	Description string

	Direction diagram.Direction

	States       []*State
	Transitions  []*Transition
	Notes        []*Note
	Regions      []*Region
	StyleClasses map[string]*StyleClass

	// HideEmptyDescription mirrors `hide empty description`.
	HideEmptyDescription bool

	index map[string]*State
}

// State returns the state with the given id, or nil.
func (d *Diagram) State(id string) *State {
	if d == nil {
		return nil
	}
	if s, ok := d.index[id]; ok {
		return s
	}
	return nil
}

// Children returns the states directly contained in the given composite
// state, in declaration order.
func (d *Diagram) Children(parent string) []*State {
	var out []*State
	for _, s := range d.States {
		if s.Parent == parent {
			out = append(out, s)
		}
	}
	return out
}

// StyleOf resolves the inline styles that apply to a state.
func (d *Diagram) StyleOf(s *State) map[string]string {
	if d == nil || s == nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range s.Classes {
		sc := d.StyleClasses[name]
		if sc == nil {
			continue
		}
		applyStyles(out, sc.Styles)
	}
	applyStyles(out, s.Styles)
	if len(out) == 0 {
		return nil
	}
	return out
}

func (d *Diagram) stateOrCreate(id string) *State {
	if s, ok := d.index[id]; ok {
		return s
	}
	s := &State{ID: id}
	d.index[id] = s
	d.States = append(d.States, s)
	return s
}

func (d *Diagram) regionOf(parent string, index int) *Region {
	for _, r := range d.Regions {
		if r.Parent == parent && r.Index == index {
			return r
		}
	}
	r := &Region{Parent: parent, Index: index}
	d.Regions = append(d.Regions, r)
	return r
}
