package statediagram

import (
	"fmt"
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/diagram"
	"liyp.cc/cofellow/pkg/mermaid/graph"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Mermaid's state diagram configuration: state.padding 8, state.radius 5,
// state.sizeUnit 5, state.miniPadding 2, state.forkWidth 70, forkHeight 7,
// dividerMargin 10.
const (
	statePadding     = 8.0
	stateRadius      = 5.0
	stateSizeUnit    = 7.0
	stateMiniPadding = 2.0
	stateForkWidth   = 70.0
	stateForkHeight  = 7.0
	stateDividerMarg = 10.0
	stateMinWidth    = 60.0
	stateDiagramPad  = 20.0
	stateChoiceSize  = 30.0
	stateStartRadius = 7.0
)

// Options tunes the layout spacing.
type Options struct {
	// NodeSpacing and RankSpacing default to dagre's 50.
	NodeSpacing float64
	RankSpacing float64
	// Padding is the margin around the drawing; 0 uses Mermaid's 20.
	Padding float64
}

// Render lays out a parsed state diagram with dagre and paints it as SVG.
func Render(d *Diagram, th render.Theme) (string, error) {
	return RenderWithOptions(d, th, Options{})
}

// RenderWithOptions is Render with explicit layout spacing.
func RenderWithOptions(d *Diagram, th render.Theme, opts Options) (string, error) {
	if d == nil {
		return "", fmt.Errorf("statediagram: nil diagram")
	}
	if len(d.States) == 0 {
		return render.EmptySVG(), nil
	}
	fontSize := th.FontSize
	if fontSize <= 0 {
		fontSize = 13
	}
	boxes := measureStates(d, th, fontSize)
	notes := measureNotes(d, th, fontSize)

	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	labels := map[string]*dagre.NodeLabel{}
	for _, b := range boxes {
		lbl := &dagre.NodeLabel{Width: b.w, Height: b.h}
		labels[b.state.ID] = lbl
		g.SetNode(b.state.ID, lbl)
	}
	// Composite states become nested clusters; concurrent regions become a
	// cluster level below their composite.
	compositeIDs := map[string]bool{}
	for _, s := range d.States {
		if s.Type == StateGroup {
			compositeIDs[s.ID] = true
		}
	}
	for _, s := range d.States {
		if !compositeIDs[s.ID] {
			continue
		}
		if _, ok := labels[s.ID]; !ok {
			lbl := &dagre.NodeLabel{}
			labels[s.ID] = lbl
			g.SetNode(s.ID, lbl)
		}
	}
	for _, b := range boxes {
		if b.state.Type == StateGroup {
			continue
		}
		parent := b.state.Parent
		if parent == "" || !compositeIDs[parent] {
			continue
		}
		g.SetParent(b.state.ID, parent)
	}
	for _, nb := range notes {
		lbl := &dagre.NodeLabel{Width: nb.w, Height: nb.h}
		labels[nb.id] = lbl
		g.SetNode(nb.id, lbl)
		if nb.note.Target != "" && nb.note.Position == NoteFloating {
			// A floating note only joins the layout, it has no connector.
			continue
		}
	}

	// A transition that starts or ends at a composite state is attached to a
	// representative inside it: dagre then ranks the cluster like a node and
	// the drawn route is clipped to the cluster frame afterwards.
	edges := make([]edgeInfo, 0, len(d.Transitions))
	for i, tr := range d.Transitions {
		if !g.HasNode(tr.From) || !g.HasNode(tr.To) {
			edges = append(edges, edgeInfo{name: fmt.Sprintf("tr-%d", i)})
			continue
		}
		name := fmt.Sprintf("tr-%d", i)
		info := edgeInfo{name: name, from: tr.From, to: tr.To}

		from := tr.From
		if compositeIDs[tr.From] {
			inner := representativeState(d, tr.From, tr.To)
			if inner == "" {
				edges = append(edges, edgeInfo{name: name})
				continue
			}
			info.fromGroup = tr.From
			from = inner
		}
		to := tr.To
		if compositeIDs[tr.To] {
			inner := representativeState(d, tr.To, tr.From)
			if inner == "" {
				edges = append(edges, edgeInfo{name: name})
				continue
			}
			info.toGroup = tr.To
			to = inner
		}
		if from == to && (info.fromGroup != "" || info.toGroup != "") {
			// The representative is the other end: keep the edge but let the
			// fallback loop handle it when dagre drops the self edge.
		}
		lbl := &dagre.EdgeLabel{}
		if tr.Label != "" {
			st := text.Style{Family: th.FontFamily, Size: fontSize}
			w, h := text.MeasureLines([]string{tr.Label}, st)
			lbl.Width, lbl.Height = w+8, h+4
		}
		info.layoutFrom, info.layoutTo = from, to
		g.SetEdge(from, to, lbl, name)
		edges = append(edges, info)
	}

	nodeSpacing, rankSpacing := opts.NodeSpacing, opts.RankSpacing
	if nodeSpacing <= 0 {
		nodeSpacing = 50
	}
	if rankSpacing <= 0 {
		rankSpacing = 50
	}
	pad := opts.Padding
	if pad <= 0 {
		pad = stateDiagramPad
	}
	if err := layoutRun(g, dagre.Options{
		Rankdir: rankdir(d.Direction),
		Nodesep: nodeSpacing,
		Ranksep: rankSpacing,
		Edgesep: 10,
	}); err != nil {
		// dagre cannot lay this graph out; degrade to a layered grid so the
		// diagram is still drawn (see fallback.go).
		fallbackLayout(g, isHorizontal(d.Direction), nodeSpacing, rankSpacing)
	}

	for _, b := range boxes {
		if lbl := labels[b.state.ID]; lbl != nil {
			b.x, b.y = lbl.X, lbl.Y
			if lbl.Width > 0 {
				b.w = lbl.Width
			}
			if lbl.Height > 0 {
				b.h = lbl.Height
			}
		}
	}
	for _, nb := range notes {
		if lbl := labels[nb.id]; lbl != nil {
			nb.x, nb.y = lbl.X, lbl.Y
		}
	}
	var frames []frame
	for _, s := range d.States {
		if s.Type != StateGroup {
			continue
		}
		lbl := labels[s.ID]
		if lbl == nil || lbl.Width <= 0 || lbl.Height <= 0 {
			continue
		}
		frames = append(frames, frame{state: s, x: lbl.X, y: lbl.Y, w: lbl.Width, h: lbl.Height})
	}

	dividers := regionDividers(d, boxes, frames)

	// Routes.
	routes := make([][]point, len(d.Transitions))
	trLabels := make([]*edgeLabel, len(d.Transitions))
	for i, tr := range d.Transitions {
		info := edges[i]
		if info.layoutFrom == "" {
			continue
		}
		lbl, _ := g.Edge(info.layoutFrom, info.layoutTo, info.name).(*dagre.EdgeLabel)
		if lbl == nil {
			continue
		}
		pts := make([]point, 0, len(lbl.Points))
		for _, p := range lbl.Points {
			pts = append(pts, point{p.X, p.Y})
		}
		if len(pts) < 2 {
			a, b := labels[tr.From], labels[tr.To]
			switch {
			case tr.From == tr.To && a != nil:
				pts = selfLoopPoints(a)
			case a != nil && b != nil:
				pts = []point{{a.X, a.Y}, {b.X, b.Y}}
			}
		}
		if len(pts) >= 2 {
			// Keep the transition outside the node boxes (or cluster frames)
			// so the arrow head lands on the border instead of under a shape.
			last := len(pts) - 1
			fromLabel, fromState := labels[tr.From], d.State(tr.From)
			if info.fromGroup != "" {
				if g := frameByID(frames, info.fromGroup); g != nil {
					fromLabel = &dagre.NodeLabel{X: g.x, Y: g.y, Width: g.w, Height: g.h}
					fromState = nil
				}
			}
			if fromLabel != nil {
				pts[0] = clipPoint(pts[0], pts[1], fromLabel, fromState)
				pts = trimInside(pts, fromLabel, true)
			}
			if len(pts) >= 2 {
				last = len(pts) - 1
				toLabel, toState := labels[tr.To], d.State(tr.To)
				if info.toGroup != "" {
					if g := frameByID(frames, info.toGroup); g != nil {
						toLabel = &dagre.NodeLabel{X: g.x, Y: g.y, Width: g.w, Height: g.h}
						toState = nil
					}
				}
				if toLabel != nil {
					pts[last] = clipPoint(pts[last], pts[last-1], toLabel, toState)
					pts = trimInside(pts, toLabel, false)
				}
			}
			if len(pts) < 2 || pathLength(pts) < 1 {
				continue
			}
		}
		routes[i] = pts
		if tr.Label != "" {
			// Mermaid anchors the label at the middle of the routed edge
			// (utils.calcLabelPosition), not at dagre's label anchor.
			x, y := midpoint(pts)
			w := text.Measure(tr.Label, text.Style{Family: th.FontFamily, Size: fontSize})
			trLabels[i] = &edgeLabel{text: tr.Label, x: x, y: y, w: w + 8, h: fontSize * 1.35}
		}
	}

	// Multiple transitions out of a choice/fork can anchor their labels at the
	// same midpoint; nudge them apart before painting.
	resolveTransitionLabelOverlaps(trLabels, boxes, frames)

	// Notes with a position are placed next to their state after layout, so
	// they never push the rest of the diagram around.
	for _, nb := range notes {
		if nb.note.Target == "" || nb.note.Position == NoteFloating {
			continue
		}
		target := boxByID(boxes, nb.note.Target)
		if target == nil {
			continue
		}
		gap := 30.0
		switch nb.note.Position {
		case NoteLeft:
			nb.x = target.x - target.w/2 - gap - nb.w/2
		default:
			nb.x = target.x + target.w/2 + gap + nb.w/2
		}
		nb.y = target.y
		nb.attached = true
	}

	// "note right of X" lands exactly where the next state may sit. Slide such
	// a note further right until it clears every state box, so a state border
	// can never be painted over the note's text.
	for _, nb := range notes {
		if !nb.attached {
			continue
		}
		for pass := 0; pass < 16; pass++ {
			moved := false
			for _, b := range boxes {
				if noteOverlapsBox(nb, b, 4) {
					nb.x = b.x + b.w/2 + 30 + nb.w/2
					moved = true
				}
			}
			if !moved {
				break
			}
		}
	}

	minX, minY, maxX, maxY := bounds(boxes, notes, frames, routes, trLabels)
	dx, dy := -minX+pad, -minY+pad

	doc := render.NewDoc()
	doc.SetSize(maxX-minX+pad*2, maxY-minY+pad*2)

	for _, b := range boxes {
		b.x += dx
		b.y += dy
	}
	for _, nb := range notes {
		nb.x += dx
		nb.y += dy
	}
	for i := range frames {
		frames[i].x += dx
		frames[i].y += dy
	}
	for i := range routes {
		for j := range routes[i] {
			routes[i][j].x += dx
			routes[i][j].y += dy
		}
	}
	for _, l := range trLabels {
		if l != nil {
			l.x += dx
			l.y += dy
		}
	}

	// Four layers: frames, then every connector (region dividers, transitions,
	// note links), then the opaque shapes, then every label. A transition can
	// therefore never be painted across a state name or a transition label.
	for _, f := range frames {
		drawFrameShape(doc, f, th, d)
	}
	for _, dl := range dividers {
		doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f", dl.x1+dx, dl.y1+dy, dl.x2+dx, dl.y2+dy),
			"none", th.LineStroke, 1, "stroke-dasharray=\"4 4\"")
	}
	for i := range d.Transitions {
		if len(routes[i]) < 2 {
			continue
		}
		drawTransition(doc, routes[i], th)
	}
	for _, nb := range notes {
		if nb.attached {
			drawNoteLink(doc, nb, boxes, th)
		}
	}
	for _, b := range boxes {
		drawStateShape(doc, b, th, fontSize, d)
	}
	for _, nb := range notes {
		drawNoteShape(doc, nb, th)
	}
	for _, f := range frames {
		drawFrameLabel(doc, f, th, fontSize, d)
	}
	for _, b := range boxes {
		drawStateText(doc, b, th, fontSize, d)
	}
	for _, nb := range notes {
		drawNoteText(doc, nb, th, fontSize)
	}
	for _, l := range trLabels {
		if l != nil {
			drawEdgeLabel(doc, l, th, fontSize)
		}
	}
	return doc.String(), nil
}

type point struct{ x, y float64 }

type frame struct {
	state *State
	x, y  float64
	w, h  float64
}

type edgeLabel struct {
	text string
	x, y float64
	w, h float64
}

// stateBox is one measured state box.
type stateBox struct {
	state *State
	lines []string // title
	descr []string // secondary descriptions under the divider
	w, h  float64
	x, y  float64
	style map[string]string
}

type noteBox struct {
	id       string
	note     *Note
	text     []string
	w, h     float64
	x, y     float64
	attached bool
}

func measureStates(d *Diagram, th render.Theme, fontSize float64) []*stateBox {
	st := text.Style{Family: th.FontFamily, Size: fontSize}
	out := make([]*stateBox, 0, len(d.States))
	for _, s := range d.States {
		b := &stateBox{state: s, style: d.StyleOf(s)}
		switch s.Type {
		case StateStart:
			b.w, b.h = stateStartRadius*2, stateStartRadius*2
		case StateEnd:
			b.w, b.h = (stateSizeUnit+stateMiniPadding)*2, (stateSizeUnit+stateMiniPadding)*2
		case StateFork, StateJoin:
			if isHorizontal(d.Direction) {
				b.w, b.h = stateForkHeight, stateForkWidth
			} else {
				b.w, b.h = stateForkWidth, stateForkHeight
			}
		case StateChoice:
			b.w, b.h = stateChoiceSize, stateChoiceSize
		case StateDivider:
			b.w, b.h = stateForkWidth, textHeightFor(fontSize)
		case StateGroup:
			// A composite's box is computed by dagre from its children.
			b.lines = []string{s.Label()}
		default:
			b.lines = []string{s.Label()}
			if len(s.Descriptions) > 1 {
				b.descr = s.Descriptions[1:]
			}
			w := 0.0
			for _, line := range append(append([]string{}, b.lines...), b.descr...) {
				if lw := text.Measure(line, st); lw > w {
					w = lw
				}
			}
			b.w = math.Max(w+2*statePadding+8, stateMinWidth)
			h := float64(len(b.lines))*text.LineHeight(st) + 2*statePadding
			if len(b.descr) > 0 {
				h += stateDividerMarg + float64(len(b.descr))*text.LineHeight(st)
			}
			if d.HideEmptyDescription && len(b.descr) == 0 {
				h = math.Max(h, 2*statePadding+text.LineHeight(st))
			}
			b.h = math.Max(h, 2*statePadding+text.LineHeight(st))
		}
		out = append(out, b)
	}
	return out
}

func textHeightFor(fontSize float64) float64 { return text.LineHeight(text.Style{Size: fontSize}) }

func measureNotes(d *Diagram, th render.Theme, fontSize float64) []*noteBox {
	st := text.Style{Family: th.FontFamily, Size: fontSize}
	out := make([]*noteBox, 0, len(d.Notes))
	for _, n := range d.Notes {
		lines := strings.Split(n.Text, "\n")
		w := 0.0
		for _, line := range lines {
			if lw := text.Measure(line, st); lw > w {
				w = lw
			}
		}
		out = append(out, &noteBox{
			id:   n.ID,
			note: n,
			text: lines,
			w:    math.Max(w+2*statePadding+10, stateMinWidth),
			h:    float64(len(lines))*text.LineHeight(st) + 2*statePadding,
		})
	}
	return out
}

func bounds(boxes []*stateBox, notes []*noteBox, frames []frame, routes [][]point, labels []*edgeLabel) (minX, minY, maxX, maxY float64) {
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	expand := func(x0, y0, x1, y1 float64) {
		minX = math.Min(minX, x0)
		minY = math.Min(minY, y0)
		maxX = math.Max(maxX, x1)
		maxY = math.Max(maxY, y1)
	}
	for _, b := range boxes {
		expand(b.x-b.w/2, b.y-b.h/2, b.x+b.w/2, b.y+b.h/2)
	}
	for _, n := range notes {
		expand(n.x-n.w/2, n.y-n.h/2, n.x+n.w/2, n.y+n.h/2)
	}
	for _, f := range frames {
		expand(f.x-f.w/2, f.y-f.h/2, f.x+f.w/2, f.y+f.h/2)
	}
	for _, pts := range routes {
		for _, p := range pts {
			expand(p.x, p.y, p.x, p.y)
		}
	}
	for _, l := range labels {
		if l == nil {
			continue
		}
		expand(l.x-l.w/2, l.y-l.h/2, l.x+l.w/2, l.y+l.h/2)
	}
	if math.IsInf(minX, 1) {
		return 0, 0, 0, 0
	}
	return
}

func rankdir(dir diagram.Direction) string {
	switch dir {
	case diagram.LR:
		return "LR"
	case diagram.RL:
		return "RL"
	case diagram.BT:
		return "BT"
	}
	return "TB"
}

func isHorizontal(dir diagram.Direction) bool {
	return dir == diagram.LR || dir == diagram.RL
}

func regionCount(d *Diagram, parent string) int {
	n := 0
	for _, r := range d.Regions {
		if r.Parent == parent && len(r.States) > 0 {
			n++
		}
	}
	if n == 0 {
		return 1
	}
	return n
}

func boxByID(boxes []*stateBox, id string) *stateBox {
	for _, b := range boxes {
		if b.state.ID == id {
			return b
		}
	}
	return nil
}

// noteOverlapsBox reports whether a note sits on a state box, with a margin.
func noteOverlapsBox(n *noteBox, b *stateBox, margin float64) bool {
	return math.Abs(n.x-b.x) < n.w/2+b.w/2+margin && math.Abs(n.y-b.y) < n.h/2+b.h/2+margin
}

// resolveTransitionLabelOverlaps moves later transition labels off an earlier
// label or a state box. It keeps the offset local (a few label heights) so the
// label still belongs to its edge.
func resolveTransitionLabelOverlaps(labels []*edgeLabel, boxes []*stateBox, frames []frame) {
	var placed []*edgeLabel
	for _, l := range labels {
		if l == nil || l.text == "" {
			continue
		}
		ox, oy := l.x, l.y
		if !labelCollides(l, placed, boxes, frames) {
			placed = append(placed, l)
			continue
		}
		stepX, stepY := l.w/2+6, l.h+4
		candidates := [][2]float64{
			{0, -stepY}, {0, stepY}, {-stepX, 0}, {stepX, 0},
			{-stepX, -stepY}, {stepX, -stepY}, {-stepX, stepY}, {stepX, stepY},
			{0, -2 * stepY}, {0, 2 * stepY},
		}
		for _, off := range candidates {
			l.x, l.y = ox+off[0], oy+off[1]
			if !labelCollides(l, placed, boxes, frames) {
				break
			}
		}
		placed = append(placed, l)
	}
}

func labelCollides(l *edgeLabel, placed []*edgeLabel, boxes []*stateBox, frames []frame) bool {
	for _, p := range placed {
		if rectsOverlap(l.x, l.y, l.w, l.h, p.x, p.y, p.w, p.h, 4) {
			return true
		}
	}
	for _, b := range boxes {
		if rectsOverlap(l.x, l.y, l.w, l.h, b.x, b.y, b.w, b.h, 4) {
			return true
		}
	}
	for _, f := range frames {
		if rectsOverlap(l.x, l.y, l.w, l.h, f.x, f.y, f.w, f.h, 4) {
			return true
		}
	}
	return false
}

func rectsOverlap(ax, ay, aw, ah, bx, by, bw, bh, margin float64) bool {
	return math.Abs(ax-bx) < (aw+bw)/2+margin && math.Abs(ay-by) < (ah+bh)/2+margin
}
