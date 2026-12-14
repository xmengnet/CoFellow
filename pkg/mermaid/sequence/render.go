package sequence

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Label widths above which text is wrapped even without ":wrap:". Mermaid
// only wraps on request; wrapping very long labels keeps a single sentence
// from stretching the whole diagram, and never changes a diagram whose labels
// already fit.
const (
	maxMessageTextWidth = 260.0
	maxNoteTextWidth    = 220.0
	maxActorLabelWidth  = 200.0
)

// config mirrors mermaid's sequence diagram options, with mermaid 12.4.1's
// defaults (schemas/config.schema.yaml, SequenceDiagramConfig).
type config struct {
	activationWidth float64
	diagramMarginX  float64
	diagramMarginY  float64
	actorMargin     float64
	width           float64
	height          float64
	boxMargin       float64
	boxTextMargin   float64
	noteMargin      float64
	bottomMarginAdj float64
	wrapPadding     float64
	labelBoxWidth   float64
	labelBoxHeight  float64
	mirrorActors    bool

	actorFontSize   float64
	noteFontSize    float64
	messageFontSize float64
}

func defaultConfig(th render.Theme) config {
	base := th.FontSize
	if base <= 0 {
		base = 13
	}
	// mermaid's defaults are 14 for actor and note labels and 16 for messages,
	// with a 13px body font.
	return config{
		activationWidth: 10,
		diagramMarginX:  50,
		diagramMarginY:  10,
		actorMargin:     50,
		width:           150,
		height:          65,
		boxMargin:       10,
		boxTextMargin:   5,
		noteMargin:      10,
		bottomMarginAdj: 1,
		wrapPadding:     10,
		labelBoxWidth:   50,
		labelBoxHeight:  20,
		mirrorActors:    true,
		actorFontSize:   base + 1,
		noteFontSize:    base + 1,
		messageFontSize: base + 3,
	}
}

// palette holds every colour the renderer needs, mapped from render.Theme so
// diagrams follow the application's light or dark look.
type palette struct {
	actorFill, actorStroke, actorText string
	lineStroke, lineText              string
	noteFill, noteStroke, noteText    string
	activationFill, activationStroke  string
	groupFill, groupStroke, groupText string
	labelFill, labelStroke, labelText string
	loopStroke                        string
	numberText                        string
	labelBg                           string
}

func paletteFor(th render.Theme) palette {
	p := palette{
		actorFill:        th.NodeFill,
		actorStroke:      th.NodeStroke,
		actorText:        th.NodeText,
		lineStroke:       th.LineStroke,
		lineText:         th.LineText,
		activationFill:   th.ClusterFill,
		activationStroke: th.NodeStroke,
		groupFill:        th.ClusterFill,
		groupStroke:      th.ClusterStroke,
		groupText:        th.ClusterText,
		labelFill:        th.NodeFill,
		labelStroke:      th.ClusterStroke,
		labelText:        th.LineText,
		loopStroke:       th.ClusterStroke,
		numberText:       "#ffffff",
		labelBg:          th.LineLabelBg,
		// mermaid's classic note is a warm yellow in both looks; the dark
		// variant keeps the hue and drops the luminance.
		noteFill:   "#fff5ad",
		noteStroke: "#aaaa33",
		noteText:   "#333333",
	}
	if th.Dark {
		p.noteFill, p.noteStroke, p.noteText = "#3a3320", "#8a7c3a", "#e6edf3"
		p.numberText = "#161b22"
	}
	if p.actorFill == "" {
		p.actorFill = "#ececff"
	}
	if p.lineStroke == "" {
		p.lineStroke = "#333333"
	}
	return p
}

// partGeo is the geometry of one participant.
type partGeo struct {
	p               *Participant
	lines           []string
	x, w, h, margin float64
	topY            float64 // y of the top box
	bottomY         float64 // y of the mirrored footer box
	lifeTop         float64
	lifeBottom      float64
	createdY        float64 // NaN unless the participant is created by a message
	destroyedY      float64 // NaN unless destroyed
}

// blockGeo is the geometry of one control structure.
type blockGeo struct {
	b        *Block
	startx   float64
	starty   float64
	stopx    float64
	stopy    float64
	sections []sectionGeo
	title    []string
	fill     string
}

type sectionGeo struct {
	y     float64
	lines []string
}

// actGeo is an open activation bar.
type actGeo struct {
	actor  string
	startx float64
	starty float64
	stopx  float64
}

// msgGeom is the x geometry and wrapped label of a message, shared by the
// measuring pass and the layout pass so both agree.
type msgGeom struct {
	startx, stopx        float64
	fromBounds, toBounds float64
	lines                []string
	textW, textH         float64
}

// noteGeom is the box geometry and wrapped label of a note.
type noteGeom struct {
	startx, width float64
	lines         []string
	textH         float64
}

// --- draw operations ------------------------------------------------------

type boxOp struct {
	x, y, w, h float64
	lines      []string
	actor      bool
}

type lineOp struct {
	x1, y1, x2, y2 float64
	color          string
	width          float64
}

type actOp struct {
	x, y, w, h float64
}

type noteOp struct {
	x, y, w, h float64
	lines      []string
}

type msgOp struct {
	m     *Message
	g     *msgGeom
	lineY float64
	num   string
}

type rectOp struct {
	x, y, w, h float64
	fill       string
}

type groupOp struct {
	g          *Group
	x, y, w, h float64
	title      []string
}

type ops struct {
	groups    []groupOp
	rects     []rectOp
	lifelines []lineOp
	boxes     []boxOp // top row
	acts      []actOp
	blocks    []*blockGeo
	notes     []noteOp
	messages  []msgOp
	footers   []boxOp
}

// --- layout ---------------------------------------------------------------

type layout struct {
	d   *Diagram
	th  render.Theme
	c   config
	col palette

	parts []partGeo
	idx   map[string]int

	vpos float64
	bx0  float64
	by0  float64
	bx1  float64
	by1  float64

	stack []*blockGeo
	acts  []*actGeo

	msgs       map[*Message]*msgGeom
	notes      map[*Note]*noteGeom
	blockWidth map[*Block]float64

	seqIndex float64
	seqStep  float64
	seqOn    bool

	o ops
}

// Render lays out the diagram and returns its SVG document.
//
// The drawing uses the classic Mermaid sequence look: participant boxes with
// mirrored footers, dashed lifelines, notes with the classic yellow, control
// structure frames with their keyword in a cut-corner label box, activation
// bars and mermaid's arrow heads. Colours come from th.
func Render(d *Diagram, th render.Theme) (string, error) {
	if d == nil {
		return "", fmt.Errorf("sequence: nil diagram")
	}
	if d.Direction != "" && d.Direction != LeftToRight {
		return "", fmt.Errorf("sequence: unsupported direction %q (only %q)", string(d.Direction), string(LeftToRight))
	}
	l := &layout{
		d:          d,
		th:         th,
		c:          defaultConfig(th),
		col:        paletteFor(th),
		idx:        d.index(),
		msgs:       map[*Message]*msgGeom{},
		notes:      map[*Note]*noteGeom{},
		blockWidth: map[*Block]float64{},
		bx0:        math.Inf(1),
		by0:        math.Inf(1),
		bx1:        math.Inf(-1),
		by1:        math.Inf(-1),
	}
	l.prepare()
	l.prepass()
	l.walk(d.stream())
	l.footer()
	l.buildGroups()
	return l.svg(), nil
}

func (d *Diagram) stream() []Item {
	if len(d.Items) > 0 {
		return d.Items
	}
	// A hand-built diagram may only fill the flat slices; merge them by order.
	all := make([]Item, 0, len(d.Messages)+len(d.Notes)+len(d.Blocks))
	for _, m := range d.Messages {
		all = append(all, m)
	}
	for _, n := range d.Notes {
		all = append(all, n)
	}
	for _, b := range d.Blocks {
		all = append(all, b)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].itemOrder() < all[j].itemOrder() })
	return all
}

func (l *layout) actorStyle() render.TextStyle {
	return render.TextStyle{Family: l.th.FontFamily, Size: l.c.actorFontSize, Color: l.col.actorText}
}

func (l *layout) messageStyle() render.TextStyle {
	return render.TextStyle{Family: l.th.FontFamily, Size: l.c.messageFontSize, Color: l.col.lineText}
}

func (l *layout) noteStyle() render.TextStyle {
	return render.TextStyle{Family: l.th.FontFamily, Size: l.c.noteFontSize, Color: l.col.noteText}
}

func styleOf(st render.TextStyle) text.Style {
	return text.Style{Family: st.Family, Size: st.Size, Bold: st.Bold}
}

// wrapLabel wraps s at maxWidth, keeping explicit newlines.
func (l *layout) wrapLabel(s string, st render.TextStyle, maxWidth float64) []string {
	if s == "" {
		return nil
	}
	ts := styleOf(st)
	if maxWidth <= 0 || text.Measure(s, ts) <= maxWidth {
		return strings.Split(s, "\n")
	}
	return text.Wrap(s, ts, maxWidth)
}

// --- participant preparation (sequenceRenderer.calculateActorMargins) -----

func (l *layout) prepare() {
	if len(l.d.Participants) == 0 {
		return
	}
	l.parts = make([]partGeo, len(l.d.Participants))
	for i, p := range l.d.Participants {
		g := &l.parts[i]
		g.p = p
		g.lines = l.wrapLabel(p.Label, l.actorStyle(), maxActorLabelWidth)
		tw, _ := text.MeasureLines(g.lines, styleOf(l.actorStyle()))
		g.w = math.Max(l.c.width, tw+2*l.c.wrapPadding)
		g.h = l.c.height
		g.margin = l.c.actorMargin
		g.createdY = math.NaN()
		g.destroyedY = math.NaN()
	}

	for id, width := range l.messageWidths() {
		i, ok := l.idx[id]
		if !ok {
			continue
		}
		g := &l.parts[i]
		nextW := 0.0
		if i+1 < len(l.parts) {
			nextW = l.parts[i+1].w
		}
		g.margin = math.Max(width+l.c.actorMargin-g.w/2-nextW/2, l.c.actorMargin)
	}

	prevWidth, prevMargin, maxH := 0.0, 0.0, 0.0
	for i := range l.parts {
		g := &l.parts[i]
		g.x = prevWidth + prevMargin
		prevWidth += g.w + prevMargin
		prevMargin = g.margin
		maxH = math.Max(maxH, g.h)
	}

	// "box ... end" groups need room for their title above the top row.
	top := 0.0
	hasGroup, hasTitle := false, false
	for _, g := range l.d.Groups {
		hasGroup = true
		if g.Label != "" {
			hasTitle = true
		}
	}
	if hasGroup {
		top = l.c.boxMargin
		if hasTitle {
			top += l.groupTitleHeight()
		}
	}

	for i := range l.parts {
		g := &l.parts[i]
		g.topY = top
		g.lifeTop = top + l.lifelineOffset(g)
		l.union(g.x, top, g.x+g.w, top+g.h)
	}
	l.vpos = top + maxH
}

func (l *layout) groupTitleHeight() float64 {
	_, h := text.MeasureLines([]string{"X"}, styleOf(l.actorStyle()))
	return h
}

// lifelineOffset is where the lifeline leaves the top box: the box bottom for
// a participant, the figure's feet for an actor.
func (l *layout) lifelineOffset(g *partGeo) float64 {
	if g.p.Kind == KindActor {
		return 80
	}
	return g.h
}

// messageWidths ports getMaxMessageWidthPerActor: the margin of an actor grows
// with the widest message that needs room next to it.
func (l *layout) messageWidths() map[string]float64 {
	out := map[string]float64{}
	msgStyle := l.messageStyle()
	noteStyle := l.noteStyle()
	add := func(id string, w float64) {
		if id == "" {
			return
		}
		if w > out[id] {
			out[id] = w
		}
	}
	walkItems(l.d.stream(), func(it Item) {
		var from, to string
		var note *Note
		var body string
		var st render.TextStyle
		switch v := it.(type) {
		case *Message:
			from, to, body, st = v.From, v.To, v.Text, msgStyle
		case *Note:
			if len(v.Actors) == 0 {
				return
			}
			note = v
			from = v.Actors[0]
			to = v.Actors[len(v.Actors)-1]
			body, st = v.Text, noteStyle
		default:
			return
		}
		ti, ok := l.idx[to]
		if !ok {
			return
		}
		if _, ok := l.idx[from]; !ok {
			return
		}
		prev, next := l.neighbours(ti)
		if note != nil && note.Placement == NoteLeftOf && prev == "" {
			return
		}
		if note != nil && note.Placement == NoteRightOf && next == "" {
			return
		}
		limit := maxMessageTextWidth
		if note != nil {
			limit = maxNoteTextWidth
		}
		lines := l.wrapLabel(body, st, maxWidthFor(st, body, limit))
		w, _ := text.MeasureLines(lines, styleOf(st))
		width := w + 2*l.c.wrapPadding

		switch {
		case note == nil && from == next:
			add(to, width)
		case note == nil && from == prev:
			add(from, width)
		case note == nil && from == to:
			add(from, width/2)
			add(to, width/2)
		case note != nil && note.Placement == NoteRightOf:
			add(from, width)
		case note != nil && note.Placement == NoteLeftOf:
			add(prev, width)
		case note != nil && note.Placement == NoteOver:
			if prev != "" {
				add(prev, width/2)
			}
			if next != "" {
				add(from, width/2)
			}
		}
	})
	return out
}

func maxWidthFor(st render.TextStyle, s string, limit float64) float64 {
	if text.Measure(s, styleOf(st)) > limit {
		return limit
	}
	return 0
}

func (l *layout) neighbours(i int) (prev, next string) {
	if i > 0 {
		prev = l.parts[i-1].p.ID
	}
	if i+1 < len(l.parts) {
		next = l.parts[i+1].p.ID
	}
	return prev, next
}

func walkItems(items []Item, fn func(Item)) {
	for _, it := range items {
		fn(it)
		if b, ok := it.(*Block); ok {
			walkItems(b.Items, fn)
		}
	}
}

// --- activations ----------------------------------------------------------

// activationBounds ports sequenceRenderer.activationBounds: the widest extent
// of the actor's open activation bars, or the lifeline itself.
func (l *layout) activationBounds(id string) (left, right float64) {
	i, ok := l.idx[id]
	if !ok {
		return 0, 0
	}
	g := &l.parts[i]
	left = g.x + g.w/2 - 1
	right = g.x + g.w/2 + 1
	for _, a := range l.acts {
		if a.actor != id {
			continue
		}
		left = math.Min(left, a.startx)
		right = math.Max(right, a.stopx)
	}
	return left, right
}

func (l *layout) newActivation(actor string) *actGeo {
	i, ok := l.idx[actor]
	if !ok {
		return &actGeo{actor: actor, startx: math.NaN()}
	}
	g := &l.parts[i]
	stacked := 0
	for _, a := range l.acts {
		if a.actor == actor {
			stacked++
		}
	}
	x := g.x + g.w/2 + float64(stacked-1)*l.c.activationWidth/2
	return &actGeo{actor: actor, startx: x, starty: l.vpos + 2, stopx: x + l.c.activationWidth}
}

func (l *layout) endActivation(actor string) *actGeo {
	for i := len(l.acts) - 1; i >= 0; i-- {
		if l.acts[i].actor == actor {
			a := l.acts[i]
			l.acts = append(l.acts[:i], l.acts[i+1:]...)
			return a
		}
	}
	return nil
}

// --- message and note geometry -------------------------------------------

// buildMessageModel ports buildMessageModel: it turns the actor positions and
// the open activations into the x span of a message and its wrapped label.
func (l *layout) buildMessageModel(m *Message) *msgGeom {
	fromLeft, fromRight := l.activationBounds(m.From)
	toLeft, toRight := l.activationBounds(m.To)
	toRightArrow := fromLeft <= toLeft

	startx, stopx := fromRight, toLeft
	if !toRightArrow {
		startx, stopx = fromLeft, toRight
	}
	adjust := func(v float64) float64 {
		if toRightArrow {
			return -v
		}
		return v
	}
	arrowToActivation := math.Abs(toLeft-toRight) > 2

	if m.From == m.To {
		stopx = startx
	} else {
		if m.Activate && !arrowToActivation {
			stopx += adjust(l.c.activationWidth/2 - 1)
		}
		if m.Kind.HasHead() {
			stopx += adjust(3)
		}
		switch m.Kind {
		case ArrowBidirectional, ArrowBidirectionalDotted:
			startx -= adjust(3)
		}
	}

	all := []float64{fromLeft, fromRight, toLeft, toRight}
	fromBounds, toBounds := all[0], all[0]
	for _, v := range all {
		fromBounds = math.Min(fromBounds, v)
		toBounds = math.Max(toBounds, v)
	}

	boundedWidth := math.Abs(startx - stopx)
	st := l.messageStyle()
	maxWidth := 0.0
	if m.Wrap && m.Text != "" {
		maxWidth = math.Max(boundedWidth+2*l.c.wrapPadding, l.c.width)
	} else if text.Measure(m.Text, styleOf(st)) > maxMessageTextWidth {
		maxWidth = maxMessageTextWidth
	}
	lines := l.wrapLabel(m.Text, st, maxWidth)
	tw, th := text.MeasureLines(lines, styleOf(st))

	return &msgGeom{
		startx: startx, stopx: stopx,
		fromBounds: fromBounds, toBounds: toBounds,
		lines: lines, textW: tw, textH: th,
	}
}

// noteModel ports buildNoteModel.
func (l *layout) noteModel(n *Note) *noteGeom {
	from := &l.parts[l.idx[n.Actors[0]]]
	to := from
	if len(n.Actors) > 1 {
		to = &l.parts[l.idx[n.Actors[len(n.Actors)-1]]]
	}
	st := l.noteStyle()
	maxWidth := maxWidthFor(st, n.Text, maxNoteTextWidth)
	lines := l.wrapLabel(n.Text, st, maxWidth)
	tw, _ := text.MeasureLines(lines, styleOf(st))

	g := &noteGeom{startx: from.x, lines: lines}
	switch {
	case n.Placement == NoteRightOf:
		g.width = math.Max(from.w/2+to.w/2, tw+2*l.c.noteMargin)
		g.startx = from.x + (from.w+l.c.actorMargin)/2
	case n.Placement == NoteLeftOf:
		g.width = math.Max(from.w/2+to.w/2, tw+2*l.c.noteMargin)
		g.startx = from.x - g.width + (from.w-l.c.actorMargin)/2
	case from == to:
		lines = l.wrapLabel(n.Text, st, math.Max(maxWidth, from.w-2*l.c.wrapPadding))
		tw, _ = text.MeasureLines(lines, styleOf(st))
		g.lines = lines
		g.width = math.Max(math.Max(from.w, l.c.width), tw+2*l.c.noteMargin)
		g.startx = from.x + (from.w-g.width)/2
	default:
		g.width = math.Abs(from.x+from.w/2-(to.x+to.w/2)) + l.c.actorMargin
		if from.x < to.x {
			g.startx = from.x + from.w/2 - l.c.actorMargin/2
		} else {
			g.startx = to.x + to.w/2 - l.c.actorMargin/2
		}
	}
	if n.Wrap && n.Text != "" {
		wrapped := l.wrapLabel(n.Text, st, g.width-2*l.c.wrapPadding)
		if len(wrapped) > 0 {
			g.lines = wrapped
		}
	}
	_, g.textH = text.MeasureLines(g.lines, styleOf(st))
	return g
}

// --- measuring pass (calculateLoopBounds) --------------------------------

type blockAcc struct {
	from, to, width float64
}

func (l *layout) prepass() {
	if len(l.parts) == 0 {
		return
	}
	var stack []*blockAcc
	var blockStack []*Block
	accs := map[*Block]*blockAcc{}

	var walk func(items []Item)
	walk = func(items []Item) {
		for _, it := range items {
			switch v := it.(type) {
			case *Block:
				acc := &blockAcc{from: math.Inf(1), to: math.Inf(-1)}
				stack = append(stack, acc)
				blockStack = append(blockStack, v)
				accs[v] = acc
				walk(v.Items)
				stack = stack[:len(stack)-1]
				blockStack = blockStack[:len(blockStack)-1]
				l.blockWidth[v] = acc.width
				continue
			case *Activation:
				if v.Kind == Activate {
					l.acts = append(l.acts, l.newActivation(v.Actor))
				} else {
					l.endActivation(v.Actor)
				}
				continue
			case *Numbering, *Section:
				continue
			case *Message:
				if _, ok := l.idx[v.From]; !ok {
					continue
				}
				if _, ok := l.idx[v.To]; !ok {
					continue
				}
				g := l.buildMessageModel(v)
				l.msgs[v] = g
				if len(stack) == 0 || (g.startx == 0 && g.stopx == 0) {
					continue
				}
				for _, acc := range stack {
					if math.Abs(g.startx-g.stopx) < 0.001 {
						from, to := l.parts[l.idx[v.From]], l.parts[l.idx[v.To]]
						acc.from = math.Min(acc.from, math.Min(from.x-g.textW/2, from.x-from.w/2))
						acc.to = math.Max(acc.to, math.Max(to.x+g.textW/2, to.x+to.w/2))
					} else {
						acc.from = math.Min(acc.from, g.startx)
						acc.to = math.Max(acc.to, g.stopx)
					}
					acc.width = math.Max(acc.width, math.Abs(acc.to-acc.from)) - l.c.labelBoxWidth
				}
			case *Note:
				ok := true
				for _, id := range v.Actors {
					if _, found := l.idx[id]; !found {
						ok = false
					}
				}
				if !ok {
					continue
				}
				g := l.noteModel(v)
				l.notes[v] = g
				for _, acc := range stack {
					acc.from = math.Min(acc.from, g.startx)
					acc.to = math.Max(acc.to, g.startx+g.width)
					acc.width = math.Max(acc.width, math.Abs(acc.to-acc.from)) - l.c.labelBoxWidth
				}
			}
		}
	}
	walk(l.d.stream())
	l.acts = nil
}

// --- layout pass ----------------------------------------------------------

func (l *layout) walk(items []Item) {
	for _, it := range items {
		switch v := it.(type) {
		case *Message:
			l.message(v)
		case *Note:
			l.note(v)
		case *Activation:
			l.activation(v)
		case *Numbering:
			l.numbering(v)
		case *Section:
			l.section(v)
		case *Block:
			l.block(v)
		}
	}
}

func (l *layout) message(m *Message) {
	if _, ok := l.idx[m.From]; !ok {
		return
	}
	if _, ok := l.idx[m.To]; !ok {
		return
	}
	g := l.msgs[m]
	if g == nil {
		g = l.buildMessageModel(m)
		l.msgs[m] = g
	}
	y0 := l.vpos
	l.bump(10)
	lineH := 0.0
	if n := len(g.lines); n > 0 {
		lineH = g.textH / float64(n)
	}
	l.bump(lineH)
	total := g.textH - 10

	var lineY float64
	if math.Abs(g.startx-g.stopx) < 0.001 {
		lineY = l.vpos + total
		total += l.c.boxMargin
		lineY = l.vpos + total
		total += 30
		dx := math.Max(g.textW/2, l.c.width/2)
		l.insert(g.startx-dx, l.vpos-10+total, g.stopx+dx, l.vpos+30+total)
	} else {
		total += l.c.boxMargin
		lineY = l.vpos + total
		l.insert(g.startx, lineY-10, g.stopx, lineY)
	}
	l.bump(total)
	l.insert(g.fromBounds, y0, g.toBounds, y0+lineH+total)

	// A participant created or destroyed by this message moves its box: the
	// first message at or after the "create"/"destroy" statement.
	for _, id := range [2]string{m.To, m.From} {
		p, ok := l.participant(id)
		if !ok {
			continue
		}
		g := &l.parts[l.idx[id]]
		if p.Created && m.Order >= p.createOrder && math.IsNaN(g.createdY) {
			g.createdY = lineY - g.h/2
		}
		if p.Destroyed && m.Order >= p.destroyOrder && math.IsNaN(g.destroyedY) {
			g.destroyedY = lineY
		}
	}

	op := msgOp{m: m, g: g, lineY: lineY}
	if l.seqOn {
		op.num = formatNumber(l.seqIndex)
		l.seqIndex = math.Round((l.seqIndex+l.seqStep)*100) / 100
	}
	l.o.messages = append(l.o.messages, op)
}

func (l *layout) participant(id string) (*Participant, bool) {
	i, ok := l.idx[id]
	if !ok {
		return nil, false
	}
	return l.parts[i].p, true
}

func formatNumber(f float64) string {
	if f == math.Trunc(f) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func (l *layout) note(n *Note) {
	for _, id := range n.Actors {
		if _, ok := l.idx[id]; !ok {
			return
		}
	}
	g := l.notes[n]
	if g == nil {
		g = l.noteModel(n)
		l.notes[n] = g
	}
	l.bump(l.c.boxMargin)
	y := l.vpos
	h := g.textH + 2*l.c.noteMargin
	l.bump(h)
	l.insert(g.startx, y, g.startx+g.width, y+h)
	l.o.notes = append(l.o.notes, noteOp{x: g.startx, y: y, w: g.width, h: h, lines: g.lines})
}

func (l *layout) activation(a *Activation) {
	if a.Kind == Activate {
		act := l.newActivation(a.Actor)
		if math.IsNaN(act.startx) {
			return
		}
		l.acts = append(l.acts, act)
		return
	}
	act := l.endActivation(a.Actor)
	if act == nil || math.IsNaN(act.startx) {
		return
	}
	if act.starty+18 > l.vpos {
		act.starty = l.vpos - 6
		l.vpos += 12
	}
	bottom := l.vpos
	l.insert(act.startx, bottom-10, act.stopx, bottom)
	l.o.acts = append(l.o.acts, actOp{x: act.startx, y: act.starty, w: act.stopx - act.startx, h: bottom - act.starty})
}

func (l *layout) numbering(n *Numbering) {
	if n.On {
		l.seqOn = true
		if n.Start != 0 {
			l.seqIndex = n.Start
		} else if l.seqIndex == 0 {
			l.seqIndex = 1
		}
		l.seqStep = n.Step
		if l.seqStep == 0 {
			l.seqStep = 1
		}
		return
	}
	l.seqOn = false
}

// blockTitle computes the wrapped title of a block or section. Mermaid puts
// the text in brackets once it knows how wide the frame is.
func (l *layout) blockTitle(label string, width float64) []string {
	if label == "" {
		return nil
	}
	st := l.messageStyle()
	if width <= 0 {
		return strings.Split(label, "\n")
	}
	if hasBreak(label) {
		lines := strings.Split(label, "\n")
		out := make([]string, len(lines))
		for i, line := range lines {
			out[i] = "[" + line + "]"
		}
		return out
	}
	return l.wrapLabel("["+label+"]", st, width-2*l.c.wrapPadding)
}

func hasBreak(s string) bool { return strings.Contains(s, "\n") }

func (l *layout) block(b *Block) {
	bg := &blockGeo{b: b, startx: math.Inf(1), stopx: math.Inf(-1), starty: l.vpos, stopy: math.Inf(-1)}
	if b.Kind == BlockRect {
		bg.fill = b.Fill
	}

	pre := l.c.boxMargin
	post := l.c.boxMargin
	if b.Kind != BlockRect {
		post += l.c.boxTextMargin
	}
	l.bump(pre)
	bg.starty = l.vpos
	if b.Kind != BlockRect {
		bg.title = l.blockTitle(b.Label, l.blockWidth[b])
		if len(bg.title) > 0 {
			_, h := text.MeasureLines(bg.title, styleOf(l.messageStyle()))
			post += math.Max(h, l.c.labelBoxHeight)
		}
	}
	l.bump(post)

	l.stack = append(l.stack, bg)
	l.walk(b.Items)
	l.stack = l.stack[:len(l.stack)-1]

	l.closeBlock(bg)
	if b.Kind == BlockRect {
		l.o.rects = append(l.o.rects, rectOp{
			x: bg.startx, y: bg.starty,
			w: bg.stopx - bg.startx, h: bg.stopy - bg.starty,
			fill: bg.fill,
		})
	}
	l.o.blocks = append(l.o.blocks, bg)
	l.bump(bg.stopy - l.vpos)
}

func (l *layout) closeBlock(bg *blockGeo) {
	if math.IsInf(bg.stopx, -1) || math.IsInf(bg.stopy, -1) {
		// An empty frame still gets a visible, if minimal, box across the
		// lifelines it sits between.
		if len(l.parts) > 0 {
			bg.startx = math.Min(bg.startx, l.parts[0].x)
			bg.stopx = math.Max(bg.stopx, l.parts[0].x+l.parts[0].w)
		}
		if math.IsInf(bg.stopx, -1) {
			bg.startx, bg.stopx = 0, l.c.width
		}
		bg.stopy = l.vpos
	}
	if bg.stopy < bg.starty {
		bg.stopy = bg.starty
	}
}

func (l *layout) section(s *Section) {
	if len(l.stack) == 0 {
		return
	}
	bg := l.stack[len(l.stack)-1]
	l.bump(l.c.boxMargin + l.c.boxTextMargin)
	title := l.blockTitle(s.Label, l.blockWidth[bg.b])
	post := l.c.boxMargin
	if len(title) > 0 {
		_, h := text.MeasureLines(title, styleOf(l.messageStyle()))
		post += math.Max(h, l.c.labelBoxHeight)
	}
	bg.sections = append(bg.sections, sectionGeo{y: l.vpos, lines: title})
	l.bump(post)
}

// --- bounds ---------------------------------------------------------------

func (l *layout) union(x0, y0, x1, y1 float64) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	l.bx0 = math.Min(l.bx0, x0)
	l.by0 = math.Min(l.by0, y0)
	l.bx1 = math.Max(l.bx1, x1)
	l.by1 = math.Max(l.by1, y1)
}

// insert records a rectangle the diagram must cover and grows every open
// frame by one boxMargin per nesting level, exactly like bounds.insert.
func (l *layout) insert(x0, y0, x1, y1 float64) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	l.union(x0, y0, x1, y1)
	for i := len(l.stack) - 1; i >= 0; i-- {
		n := float64(len(l.stack) - i)
		bg := l.stack[i]
		bg.starty = math.Min(bg.starty, y0-n*l.c.boxMargin)
		bg.stopy = math.Max(bg.stopy, y1+n*l.c.boxMargin)
		bg.startx = math.Min(bg.startx, x0-n*l.c.boxMargin)
		bg.stopx = math.Max(bg.stopx, x1+n*l.c.boxMargin)
		l.union(x0-n*l.c.boxMargin, y0-n*l.c.boxMargin, x1+n*l.c.boxMargin, y1+n*l.c.boxMargin)
	}
}

func (l *layout) bump(dy float64) {
	l.vpos += dy
	l.by1 = math.Max(l.by1, l.vpos)
}

// footer draws the mirrored participant row at the bottom, as mermaid does.
func (l *layout) footer() {
	if len(l.parts) == 0 {
		return
	}
	l.bump(l.c.boxMargin * 2)
	maxH := 0.0
	for i := range l.parts {
		g := &l.parts[i]
		g.bottomY = l.vpos
		if !math.IsNaN(g.destroyedY) {
			// A destroyed participant's footer box straddles the message that
			// destroys it, exactly like mermaid.
			g.bottomY = g.destroyedY - g.h/2
		}
		maxH = math.Max(maxH, g.h)
	}
	for i := range l.parts {
		g := &l.parts[i]
		l.o.lifelines = append(l.o.lifelines, lineOp{
			x1: g.x + g.w/2, y1: g.lifeTop,
			x2: g.x + g.w/2, y2: g.bottomY,
			color: l.col.lineStroke, width: 1,
		})
		top := g.topY
		start := g.lifeTop
		if !math.IsNaN(g.createdY) {
			top = g.createdY
			start = g.createdY + g.h
			l.o.lifelines[len(l.o.lifelines)-1].y1 = start
		}
		l.o.boxes = append(l.o.boxes, boxOp{x: g.x, y: top, w: g.w, h: g.h, lines: g.lines, actor: g.p.Kind == KindActor})
		l.o.footers = append(l.o.footers, boxOp{x: g.x, y: g.bottomY, w: g.w, h: g.h, lines: g.lines, actor: g.p.Kind == KindActor})
		// An actor's label hangs below its figure, so reserve its full height.
		bottom := g.bottomY + g.h
		if g.p.Kind == KindActor {
			bottom = g.bottomY + 82
		}
		l.union(g.x, g.bottomY, g.x+g.w, bottom)
	}
	l.bump(maxH + l.c.boxMargin)
}

// --- output ---------------------------------------------------------------

func (l *layout) svg() string {
	doc := render.NewDoc()
	if len(l.parts) == 0 {
		doc.SetSize(2*l.c.diagramMarginX, 2*l.c.diagramMarginY)
		doc.MinX, doc.MinY = 0, 0
		if l.d != nil && l.d.Title != "" {
			doc.SetSize(2*l.c.diagramMarginX, 2*l.c.diagramMarginY+40)
			doc.MinY = -l.c.diagramMarginY - 40
			doc.Text(l.c.diagramMarginX, -l.c.diagramMarginY-20, l.d.Title, render.TextStyle{
				Family: l.th.FontFamily, Size: 16, Bold: true, Color: l.col.actorText,
			}, "")
		}
		return doc.String()
	}

	w := l.bx1 - l.bx0 + 2*l.c.diagramMarginX
	h := l.by1 - l.by0 + 2*l.c.diagramMarginY
	if l.c.mirrorActors {
		h = h - l.c.boxMargin + l.c.bottomMarginAdj
	}
	titleExtra := 0.0
	if l.d.Title != "" {
		titleExtra = 40
	}
	doc.SetSize(w, h+titleExtra)
	doc.MinX = l.bx0 - l.c.diagramMarginX
	doc.MinY = l.by0 - l.c.diagramMarginY - titleExtra

	if l.d.Title != "" {
		doc.Text((l.bx0+l.bx1)/2, -l.c.diagramMarginY-20, l.d.Title, render.TextStyle{
			Family: l.th.FontFamily, Size: 16, Bold: true, Color: l.col.actorText,
		}, "")
	}

	// Four layers, in this order: backdrops, lines, opaque shapes, labels.
	// Labels are always last and sit on their own opaque plate, so a lifeline
	// or a message line can never show through a glyph. Splitting the passes
	// is what keeps a self-message label readable when it is centred on its
	// own lifeline.
	l.paintBackdrops(doc)
	l.paintLines(doc)
	l.paintShapes(doc)
	l.paintLabels(doc)
	return doc.String()
}

// buildGroups places the "box ... end" rectangles behind their participants.
func (l *layout) buildGroups() {
	if len(l.parts) == 0 {
		return
	}
	bottom := 0.0
	for i := range l.parts {
		bottom = math.Max(bottom, l.parts[i].bottomY+l.parts[i].h)
	}
	for _, g := range l.d.Groups {
		minX, maxX := math.Inf(1), math.Inf(-1)
		for i := range l.parts {
			if l.parts[i].p.Group != g {
				continue
			}
			minX = math.Min(minX, l.parts[i].x)
			maxX = math.Max(maxX, l.parts[i].x+l.parts[i].w)
		}
		if math.IsInf(minX, 1) {
			continue
		}
		x0, x1 := minX-2*l.c.boxMargin, maxX+2*l.c.boxMargin
		y0, y1 := 0.0, bottom+l.c.boxMargin
		var title []string
		if g.Label != "" {
			title = l.wrapLabel(g.Label, l.actorStyle(), x1-x0-2*l.c.boxTextMargin)
		}
		l.union(x0, y0, x1, y1)
		l.o.groups = append(l.o.groups, groupOp{g: g, x: x0, y: y0, w: x1 - x0, h: y1 - y0, title: title})
	}
}

// paintBackdrops paints everything that sits behind the whole diagram: the
// "box ... end" group frames and the "rect" background bands.
func (l *layout) paintBackdrops(doc *render.Doc) {
	for _, g := range l.o.groups {
		fill := safeColor(g.g.Fill)
		if fill == "" {
			fill = l.col.groupFill
		}
		doc.Rect(g.x, g.y, g.w, g.h, 0, fill, l.col.groupStroke, 1, "")
	}
	for _, r := range l.o.rects {
		doc.Rect(r.x, r.y, r.w, r.h, 0, safeColor(r.fill), "", 0, "")
	}
}

// paintLines paints every stroked connector: lifelines, control structure
// frames and message lines with their arrow heads.
func (l *layout) paintLines(doc *render.Doc) {
	for _, ln := range l.o.lifelines {
		doc.Polyline([]render.Point{{X: ln.x1, Y: ln.y1}, {X: ln.x2, Y: ln.y2}}, ln.color, ln.width, "")
	}
	for _, bg := range l.o.blocks {
		l.paintBlockFrame(doc, bg)
	}
	for _, m := range l.o.messages {
		l.paintMessageLine(doc, m)
	}
}

// paintShapes paints the opaque shapes that cover the lines: participant
// boxes, actor figures, activation bars, notes and the sequence-number
// bubbles.
func (l *layout) paintShapes(doc *render.Doc) {
	for _, b := range l.o.boxes {
		l.paintBoxShape(doc, b)
	}
	for _, a := range l.o.acts {
		doc.Rect(a.x, a.y, a.w, a.h, 0, l.col.activationFill, l.col.activationStroke, 1, "")
	}
	for _, n := range l.o.notes {
		doc.Rect(n.x, n.y, n.w, n.h, 0, l.col.noteFill, l.col.noteStroke, 1, "")
	}
	for _, b := range l.o.footers {
		l.paintBoxShape(doc, b)
	}
	for _, m := range l.o.messages {
		if m.num == "" {
			continue
		}
		x, y := l.numberAnchor(m)
		doc.Circle(x, y, numberRadius, l.col.lineStroke, "", 0, "")
	}
}

// paintLabels paints every string last, each one on an opaque plate so the
// lines underneath never cut through the glyphs.
func (l *layout) paintLabels(doc *render.Doc) {
	for _, g := range l.o.groups {
		if len(g.title) == 0 {
			continue
		}
		doc.TextLines(g.x+g.w/2, g.y+l.c.boxMargin+l.groupTitleHeight()/2, g.title, render.TextStyle{
			Family: l.th.FontFamily, Size: l.c.actorFontSize, Color: l.col.groupText,
		}, "")
	}
	for _, b := range l.o.boxes {
		l.paintBoxLabel(doc, b)
	}
	for _, bg := range l.o.blocks {
		l.paintBlockLabels(doc, bg)
	}
	for _, n := range l.o.notes {
		doc.TextLines(n.x+n.w/2, n.y+n.h/2, n.lines, l.noteStyle(), "")
	}
	for _, m := range l.o.messages {
		l.paintMessageLabel(doc, m)
	}
	for _, b := range l.o.footers {
		l.paintBoxLabel(doc, b)
	}
}

// numberRadius is the sequence-number bubble. It is a touch wider than
// mermaid's mark so a two-digit number still fits inside the disc.
const numberRadius = 7.0

// numberAnchor is where the sequence number bubble sits on the message line.
func (l *layout) numberAnchor(op msgOp) (float64, float64) {
	g := op.g
	x := g.fromBounds + 1
	switch {
	case math.Abs(g.startx-g.stopx) < 0.001:
		x = g.fromBounds + 1
	case g.startx <= g.stopx:
		x = g.fromBounds + 1
	default:
		x = g.toBounds - 1
	}
	return x, op.lineY
}

func (l *layout) numberSize(num string) float64 {
	switch {
	case len(num) > 5:
		return 7
	case len(num) > 3:
		return 9
	}
	return 12
}

// paintBoxShape paints the opaque body of a participant: the rounded box, or
// the stick figure of an actor. The label is painted later, in paintBoxLabel.
func (l *layout) paintBoxShape(doc *render.Doc, b boxOp) {
	if b.actor {
		cx := b.x + b.w/2
		doc.Circle(cx, b.y+10, 15, l.col.actorFill, l.col.actorStroke, 2, "")
		doc.Polyline([]render.Point{{X: cx, Y: b.y + 25}, {X: cx, Y: b.y + 45}}, l.col.actorStroke, 2, "")
		doc.Polyline([]render.Point{{X: cx - 18, Y: b.y + 33}, {X: cx + 18, Y: b.y + 33}}, l.col.actorStroke, 2, "")
		doc.Polyline([]render.Point{{X: cx - 18, Y: b.y + 60}, {X: cx, Y: b.y + 45}}, l.col.actorStroke, 2, "")
		doc.Polyline([]render.Point{{X: cx, Y: b.y + 45}, {X: cx + 16, Y: b.y + 60}}, l.col.actorStroke, 2, "")
		return
	}
	doc.Rect(b.x, b.y, b.w, b.h, 3, l.col.actorFill, l.col.actorStroke, 1, "")
}

// paintBoxLabel paints the participant name. It is called in the label pass,
// after every line, so the mirrored footer and the top row always read. No
// plate: the name sits on the participant box (or under the actor figure),
// which is already opaque, and a second background would grey the box out.
func (l *layout) paintBoxLabel(doc *render.Doc, b boxOp) {
	if len(b.lines) == 0 {
		return
	}
	style := l.actorStyle()
	if b.actor {
		doc.TextLines(b.x+b.w/2, b.y+67.5, b.lines, style, "")
		return
	}
	doc.TextLines(b.x+b.w/2, b.y+b.h/2, b.lines, style, "")
}

// label plate padding: enough to keep a 1.5px line clear of the glyphs.
const (
	labelPadX = 5.0
	labelPadY = 2.5
)

// paintPlate paints the opaque plate a label sits on, so the lifeline, the
// message line or a control-structure divider never shows through a glyph.
func (l *layout) paintPlate(doc *render.Doc, x, y, w, h float64) {
	doc.Rect(x, y, w, h, 2, l.col.labelBg, "", 0, "")
}

// paintBlockFrame draws a control structure frame: four dashed sides, the
// dashed dividers between its sections, and the cut-corner keyword box.
func (l *layout) paintBlockFrame(doc *render.Doc, bg *blockGeo) {
	if bg.b.Kind == BlockRect {
		return
	}
	dash := `stroke-dasharray="2,2"`
	doc.Polyline([]render.Point{{X: bg.startx, Y: bg.starty}, {X: bg.stopx, Y: bg.starty}}, l.col.loopStroke, 2, dash)
	doc.Polyline([]render.Point{{X: bg.stopx, Y: bg.starty}, {X: bg.stopx, Y: bg.stopy}}, l.col.loopStroke, 2, dash)
	doc.Polyline([]render.Point{{X: bg.startx, Y: bg.stopy}, {X: bg.stopx, Y: bg.stopy}}, l.col.loopStroke, 2, dash)
	doc.Polyline([]render.Point{{X: bg.startx, Y: bg.starty}, {X: bg.startx, Y: bg.stopy}}, l.col.loopStroke, 2, dash)
	sectionDash := `stroke-dasharray="3,3"`
	for _, s := range bg.sections {
		doc.Polyline([]render.Point{{X: bg.startx, Y: s.y}, {X: bg.stopx, Y: s.y}}, l.col.loopStroke, 2, sectionDash)
	}

	lw, lh := l.c.labelBoxWidth, l.c.labelBoxHeight
	if lw <= 0 {
		lw = 50
	}
	if lh <= 0 {
		lh = 20
	}
	cut := 7.0
	pts := []render.Point{
		{X: bg.startx, Y: bg.starty},
		{X: bg.startx + lw, Y: bg.starty},
		{X: bg.startx + lw, Y: bg.starty + lh - cut},
		{X: bg.startx + lw - cut*1.2, Y: bg.starty + lh},
		{X: bg.startx, Y: bg.starty + lh},
	}
	doc.Polygon(pts, l.col.labelFill, l.col.labelStroke, 1, "")
}

// paintBlockLabels paints the keyword, the title and the section labels of a
// control structure. The keyword is centred on its cut-corner box by glyph
// metrics rather than by the font box, so a descender ("loop") stays inside.
func (l *layout) paintBlockLabels(doc *render.Doc, bg *blockGeo) {
	if bg.b.Kind == BlockRect {
		return
	}
	lw, lh := l.c.labelBoxWidth, l.c.labelBoxHeight
	if lw <= 0 {
		lw = 50
	}
	if lh <= 0 {
		lh = 20
	}
	labelStyle := render.TextStyle{Family: l.th.FontFamily, Size: l.c.messageFontSize, Color: l.col.labelText}
	size := l.c.messageFontSize
	doc.Text(bg.startx+lw/2, bg.starty+lh/2+size*0.36, bg.b.Kind.Title(), labelStyle, "")

	titleStyle := render.TextStyle{Family: l.th.FontFamily, Size: l.c.messageFontSize, Color: l.col.lineText}
	if len(bg.title) > 0 {
		x := bg.startx + lw/2 + (bg.stopx-bg.startx)/2
		doc.TextLines(x, bg.starty+l.c.boxMargin+l.c.boxTextMargin, bg.title, titleStyle, "")
	}
	for _, s := range bg.sections {
		if len(s.lines) == 0 {
			continue
		}
		x := bg.startx + (bg.stopx-bg.startx)/2
		doc.TextLines(x, s.y+l.c.boxMargin+l.c.boxTextMargin, s.lines, titleStyle, "")
	}
}

// paintMessageLine draws a message: the line (or the self-message loop) and
// its arrow heads. The label is painted separately, in the label pass.
func (l *layout) paintMessageLine(doc *render.Doc, op msgOp) {
	g, m := op.g, op.m
	y := op.lineY
	dir := 1.0
	if g.stopx < g.startx {
		dir = -1
	}

	x1, x2 := g.startx, g.stopx
	// The sequence number bubble sits on the line, so the line starts after it.
	if op.num != "" {
		if m.Kind == ArrowBidirectional || m.Kind == ArrowBidirectionalDotted {
			if g.startx < g.stopx {
				x1 = g.startx + 12
			} else {
				x1 = g.startx - 6
			}
		} else {
			x1 = g.startx + 6*dir
		}
	}

	extra := ""
	if m.Kind.Dotted() {
		extra = `stroke-dasharray="3,3"`
	}
	if math.Abs(x2-x1) > 0.01 {
		doc.Polyline([]render.Point{{X: x1, Y: y}, {X: x2, Y: y}}, l.col.lineStroke, 1.5, extra)
	} else {
		// Self message: mermaid's loop to the right of the lifeline.
		doc.Path(fmt.Sprintf(
			"M %.2f %.2f C %.2f %.2f %.2f %.2f %.2f %.2f",
			x1, y, x1+60, y-10, g.startx+60, y+30, g.startx, y+20),
			"none", l.col.lineStroke, 1.5, extra)
	}

	self := math.Abs(g.startx-g.stopx) < 0.001
	switch {
	case self && m.Kind.HasHead():
		// The loop comes back to the lifeline from the right.
		l.paintHead(doc, m.Kind, g.startx, y+20, -1)
	case !self && m.Kind.HasHead():
		l.paintHead(doc, m.Kind, g.stopx, y, dir)
		if m.Kind == ArrowBidirectional || m.Kind == ArrowBidirectionalDotted {
			l.paintHead(doc, ArrowSolid, g.startx, y, -dir)
		}
	}
}

// paintMessageLabel paints a message label and the sequence number. The label
// gets an opaque plate: a self message is centred on its own lifeline, so
// without the plate the dashed lifeline runs straight through the text.
func (l *layout) paintMessageLabel(doc *render.Doc, op msgOp) {
	g := op.g
	y := op.lineY
	textY := y - 10 - g.textH/2
	cx := (g.startx + g.stopx) / 2
	if len(g.lines) > 0 {
		st := styleOf(l.messageStyle())
		size := l.c.messageFontSize
		lh := text.LineHeight(st)
		n := float64(len(g.lines))
		x0 := cx - g.textW/2
		y0 := textY - (n-1)*lh/2 - size*0.44
		h := (n-1)*lh + size*1.02
		l.paintPlate(doc, x0-labelPadX, y0-labelPadY, g.textW+2*labelPadX, h+2*labelPadY)
		doc.TextLines(cx, textY, g.lines, l.messageStyle(), "")
	}
	if op.num == "" {
		return
	}
	x, ny := l.numberAnchor(op)
	size := l.numberSize(op.num)
	doc.Text(x, ny+size*0.36, op.num, render.TextStyle{
		Family: "sans-serif", Size: size, Color: l.col.numberText, Anchor: "middle",
	}, "")
}

// safeColor keeps only the characters a CSS colour needs, so a colour taken
// from the source can never break out of the fill attribute.
func safeColor(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '#', r == '(', r == ')', r == ',', r == '.', r == '%', r == '-', r == ' ':
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// paintHead draws one arrow head, in mermaid's marker coordinates.
func (l *layout) paintHead(doc *render.Doc, kind ArrowKind, x, y, dir float64) {
	switch kind {
	case ArrowSolidCross, ArrowDottedCross:
		doc.Path(fmt.Sprintf(
			"M %.2f %.2f L %.2f %.2f M %.2f %.2f L %.2f %.2f",
			x-4.5*dir, y-3.75, x+3*dir, y+3.75,
			x+3*dir, y-3.75, x-4.5*dir, y+3.75),
			"none", l.col.lineStroke, 1.5, "")
	case ArrowSolidPoint, ArrowDottedPoint:
		doc.Polygon([]render.Point{
			{X: x + 2.5*dir, Y: y},
			{X: x - 6.5*dir, Y: y + 6},
			{X: x - 1.5*dir, Y: y},
			{X: x - 6.5*dir, Y: y - 6},
		}, l.col.lineStroke, "", 0, "")
	case ArrowSolidOpen, ArrowDottedOpen:
		// Mermaid draws "->" and "-->" without a head.
	default:
		doc.Polygon([]render.Point{
			{X: x + 2.1*dir, Y: y},
			{X: x - 7.9*dir, Y: y - 5},
			{X: x - 7.9*dir, Y: y + 5},
		}, l.col.lineStroke, "", 0, "")
	}
}
