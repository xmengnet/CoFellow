// Package sequence renders Mermaid sequence diagrams the way mermaid@12.4.1
// draws them with the classic look, no HTML labels and no filters.
//
// It is a pure Go port of packages/mermaid/src/diagrams/sequence: the
// grammar in parser/sequenceDiagram.jison, the database semantics of
// sequenceDb.ts and the geometry of sequenceRenderer.ts/svgDraw.js.
// Everything is laid out from measured text (pkg/mermaid/text) and emitted
// through pkg/mermaid/render, so the SVG only uses elements MyGo paints.
//
// # Supported syntax
//
//	sequenceDiagram
//	participant Alice as "Alice Smith"      participant / actor declarations,
//	actor Bob                                optionally with an alias, in any
//	                                         order; later references to an
//	                                         undeclared id declare it on the spot
//	box rgb(230,240,255) Services            participant groups (a labelled box
//	participant API                          drawn behind a run of participants)
//	end
//	Alice->>Bob: text                        ->>  solid, filled arrow head
//	Alice-->>Bob: text                       -->> dotted, filled arrow head
//	Alice->Bob: text                         ->   solid, no head (mermaid)
//	Alice-->Bob: text                        -->  dotted, no head (mermaid)
//	Alice-xBob: text                         -x   solid, cross head
//	Alice--xBob: text                        --x  dotted, cross head
//	Alice-)Bob: text                         -)   solid, filled point head
//	Alice--)Bob: text                        --)  dotted, filled point head
//	Alice<<->>Bob: text                      <<->> bidirectional, solid
//	Alice<<-->>Bob: text                     <<-->> bidirectional, dotted
//	Alice->>+Bob: text                       '+' activates the receiver after
//	                                         the message, '-' deactivates the
//	                                         sender, matching mermaid
//	activate Bob / deactivate Bob            explicit activation bars
//	Note left of Alice: text                 Note left of / right of / over
//	Note right of Bob: text                  (over takes "A" or "A,B")
//	Note over Alice,Bob: text
//	loop Every minute ... end                loop
//	alt success / else failure ... end       alt with else sections
//	opt optional ... end                     opt
//	par a / and b ... end                    par with and sections
//	par_over a / and b ... end               par_over (drawn like par)
//	critical a / option b ... end            critical with option sections
//	break give up ... end                    break
//	rect rgb(200,220,255) ... end            tinted background rectangle
//	autonumber / autonumber off              numbering on, off
//	autonumber 10 / autonumber 10 5          numbering start / start + step
//	title Some title                         diagram title (rendered above)
//	%% comment, # comment, ; separators      ignored / treated as newlines
//
// Text may be wrapped explicitly with the ":wrap:" prefix mermaid accepts
// (":nowrap:" disables it) and is wrapped automatically once it grows past
// maxMessageTextWidth, maxNoteTextWidth or maxActorLabelWidth, which keeps a
// single long label from stretching the whole diagram. "<br/>" starts a new
// line, exactly like mermaid's lineBreakRegex.
//
// # Deliberate gaps
//
// The following mermaid 12.4.1 features are parsed but not drawn faithfully;
// each degrades to the closest supported construct instead of failing:
//
//   - half arrows (-|\, -|/, -\, -//, and their dotted/reversed forms) are
//     drawn as a solid (or dotted) message with a filled head;
//   - central connections ("A()->>B", "A()<<->>()B") lose the "()" marker and
//     are drawn as ordinary messages;
//   - participant shapes other than participant/actor (boundary, control,
//     entity, database, collections, queue) are drawn as plain boxes;
//   - actor links ("links", "link", "properties", "details") are dropped, so
//     no popup menu is drawn;
//   - "create participant" reserves the participant's column and draws its
//     box at the creating message, but, unlike mermaid, keeps the participant
//     in the top row's ordering; "destroy X" ends X's lifeline at the
//     destroying message;
//   - "critical"/"option" and "break" are drawn like "alt"/"else" and "opt".
//
// Front matter, init directives and theme overrides are not handled here: the
// caller resolves the theme and passes it to Render. The same goes for the
// global sequence configuration (wrap, mirrorActors, rightAngles,
// hideUnusedParticipants, showSequenceNumbers, custom fonts): the package
// always draws mermaid's classic defaults, and labelling wraps once it grows
// past the limits documented above or when the source says ":wrap:".
package sequence

// Direction is the horizontal reading order of a sequence diagram. Mermaid's
// sequence diagrams always run left to right; the field exists so callers can
// round-trip a shared diagram model, and Render rejects anything but
// LeftToRight.
type Direction string

const (
	// LeftToRight is the only direction a sequence diagram supports.
	LeftToRight Direction = "LR"
	// RightToLeft is rejected by Render.
	RightToLeft Direction = "RL"
)

// ParticipantKind is the shape drawn for a participant.
type ParticipantKind int

const (
	// KindParticipant draws a box (mermaid's default).
	KindParticipant ParticipantKind = iota
	// KindActor draws the stick figure of "actor".
	KindActor
	// KindBoundary, KindControl, KindEntity, KindDatabase, KindCollections
	// and KindQueue are accepted by the parser (they are valid mermaid) but
	// drawn as plain participant boxes.
	KindBoundary
	KindControl
	KindEntity
	KindDatabase
	KindCollections
	KindQueue
)

// Participant is one lifeline of the diagram.
type Participant struct {
	// ID is the name used in messages.
	ID string
	// Label is the text inside the box; it defaults to ID and is replaced by
	// the alias of "participant id as label".
	Label string
	// Kind selects the shape drawn for the participant.
	Kind ParticipantKind
	// Group is the box a "box ... end" statement put the participant in, or
	// nil.
	Group *Group
	// Line is the 1-based source line of the declaration (0 when implicit).
	Line int
	// Created is set by "create participant"; the box is then drawn at the
	// creating message.
	Created bool
	// Destroyed is set by "destroy"; the lifeline stops at that message.
	Destroyed bool

	// createOrder and destroyOrder are the item orders of the "create" and
	// "destroy" statements, so the renderer knows which message moves the box.
	createOrder  int
	destroyOrder int
}

// Group is a participant grouping drawn as a labelled rectangle behind a run
// of consecutive participants ("box ... end").
type Group struct {
	// Label is the optional title drawn at the top of the box.
	Label string
	// Fill is the optional background colour; the theme's cluster fill is used
	// when empty.
	Fill string
	// Order is the position of the "box" statement in the item stream.
	Order int

	// parent is the enclosing group when boxes are nested.
	parent *Group
}

// ArrowKind is the line style and head of a message.
type ArrowKind int

const (
	// ArrowSolid is "->>": solid line, filled arrow head.
	ArrowSolid ArrowKind = iota
	// ArrowDotted is "-->>": dotted line, filled arrow head.
	ArrowDotted
	// ArrowSolidOpen is "->": solid line without a head, as mermaid draws it.
	ArrowSolidOpen
	// ArrowDottedOpen is "-->": dotted line without a head.
	ArrowDottedOpen
	// ArrowSolidCross is "-x": solid line, cross head.
	ArrowSolidCross
	// ArrowDottedCross is "--x": dotted line, cross head.
	ArrowDottedCross
	// ArrowSolidPoint is "-)": solid line, filled point head.
	ArrowSolidPoint
	// ArrowDottedPoint is "--)": dotted line, filled point head.
	ArrowDottedPoint
	// ArrowBidirectional is "<<->>": heads at both ends, solid.
	ArrowBidirectional
	// ArrowBidirectionalDotted is "<<-->>": heads at both ends, dotted.
	ArrowBidirectionalDotted
)

// Dotted reports whether the line is dashed.
func (k ArrowKind) Dotted() bool {
	switch k {
	case ArrowDotted, ArrowDottedOpen, ArrowDottedCross, ArrowDottedPoint,
		ArrowBidirectionalDotted:
		return true
	}
	return false
}

// HasHead reports whether the arrow head end of the line carries a marker.
func (k ArrowKind) HasHead() bool {
	switch k {
	case ArrowSolidOpen, ArrowDottedOpen:
		return false
	}
	return true
}

// Message is a signal between two participants.
type Message struct {
	// From and To are participant ids.
	From string
	To   string
	// Text is the label, with mermaid's line breaks already normalised.
	Text string
	// Kind selects the line style and head.
	Kind ArrowKind
	// Activate is mermaid's '+' suffix: the receiver is activated right after
	// the message.
	Activate bool
	// Deactivate is mermaid's '-' suffix: the sender is deactivated right
	// after the message.
	Deactivate bool
	// Wrap forces the label to wrap at the message width (":wrap:").
	Wrap bool
	// Order is the position in the item stream; Line is the source line.
	Order int
	Line  int
}

func (m *Message) itemOrder() int { return m.Order }

// NotePlacement is where a note sits relative to its participant(s).
type NotePlacement int

const (
	// NoteOver centres the note over one or two participants.
	NoteOver NotePlacement = iota
	// NoteLeftOf puts the note left of a participant.
	NoteLeftOf
	// NoteRightOf puts the note right of a participant.
	NoteRightOf
)

// Note is a "Note left of / right of / over" annotation.
type Note struct {
	Placement NotePlacement
	// Actors holds one id, or two for "over A,B".
	Actors []string
	Text   string
	// Wrap forces wrapping at the note width (":wrap:").
	Wrap  bool
	Order int
	Line  int
}

func (n *Note) itemOrder() int { return n.Order }

// ActivationKind is whether "activate"/"deactivate" starts or ends a bar.
type ActivationKind int

const (
	// Activate starts an activation bar.
	Activate ActivationKind = iota
	// Deactivate ends the innermost activation bar of that participant.
	Deactivate
)

// Activation is an explicit "activate X" / "deactivate X" statement.
type Activation struct {
	Kind  ActivationKind
	Actor string
	Order int
	Line  int
}

func (a *Activation) itemOrder() int { return a.Order }

// Section is an "else", "and" or "option" divider inside a Block.
type Section struct {
	Label string
	Order int
	Line  int
}

func (s *Section) itemOrder() int { return s.Order }

// Numbering is an "autonumber" statement, which may appear more than once and
// may turn numbering off again.
type Numbering struct {
	// On is whether numbering is enabled after this statement.
	On bool
	// Start and Step are the first number and the increment; Start is 0 when
	// the statement does not override it.
	Start float64
	Step  float64
	Order int
	Line  int
}

func (n *Numbering) itemOrder() int { return n.Order }

// BlockKind is the control structure a Block draws.
type BlockKind int

const (
	// BlockLoop is "loop ... end".
	BlockLoop BlockKind = iota
	// BlockAlt is "alt ... else ... end".
	BlockAlt
	// BlockOpt is "opt ... end".
	BlockOpt
	// BlockPar is "par ... and ... end".
	BlockPar
	// BlockParOver is "par_over ... and ... end": its sections share a y.
	BlockParOver
	// BlockRect is "rect <color> ... end", a tinted background.
	BlockRect
	// BlockCritical is "critical ... option ... end", drawn like alt.
	BlockCritical
	// BlockBreak is "break ... end", drawn like opt.
	BlockBreak
)

// Title is the keyword mermaid prints in a block's label box.
func (k BlockKind) Title() string {
	switch k {
	case BlockLoop:
		return "loop"
	case BlockAlt, BlockCritical:
		return "alt"
	case BlockOpt:
		return "opt"
	case BlockPar, BlockParOver:
		return "par"
	case BlockBreak:
		return "break"
	}
	return ""
}

// Block is a control structure: it owns the items between its opening
// statement and its "end".
type Block struct {
	Kind BlockKind
	// Label is the text after the keyword (the colour for BlockRect).
	Label string
	// Fill is the background colour of a BlockRect.
	Fill string
	// Items are the statements inside the block, in source order. Sections
	// included.
	Items []Item
	// Sections lists the "else"/"and"/"option" dividers.
	Sections []*Section
	Order    int
	Line     int
}

func (b *Block) itemOrder() int { return b.Order }

// Item is one entry of a diagram's statement stream: *Message, *Note,
// *Activation, *Numbering, *Section or *Block. Rendering walks the stream in
// order, so blocks nest naturally.
type Item interface {
	itemOrder() int
}

// Diagram is a parsed sequence diagram. Participants, Messages, Notes and
// Blocks are flat views (nested messages included) for inspection; Items is
// the ordered top-level stream Render walks.
type Diagram struct {
	Direction    Direction
	Title        string
	Participants []*Participant
	Messages     []*Message
	Notes        []*Note
	Blocks       []*Block
	Groups       []*Group
	// Autonumber reports whether numbering is enabled anywhere in the source;
	// the individual "autonumber" statements live in the item stream.
	Autonumber bool
	// AutonumberStart and AutonumberStep are the last start/step seen (default
	// 1 and 1).
	AutonumberStart float64
	AutonumberStep  float64
	// Items is the top-level statement stream in source order.
	Items []Item
}

// Participant returns the participant with the given id, or nil.
func (d *Diagram) Participant(id string) *Participant {
	if d == nil {
		return nil
	}
	for _, p := range d.Participants {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// index maps participant ids to their position in Participants.
func (d *Diagram) index() map[string]int {
	out := make(map[string]int, len(d.Participants))
	for i, p := range d.Participants {
		out[p.ID] = i
	}
	return out
}
