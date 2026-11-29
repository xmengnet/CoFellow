package mermaid

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// sequenceDiagram 的 AST 与排版实现。
//
// 支持：participant/actor、别名、消息七种箭头、Note、激活条、
// autonumber、loop/alt/opt/par/critical/break/rect 分组（含 else/and/option 分支）。

type seqParticipant struct {
	ID    string
	Label string
	Actor bool
	BoxID string
}

type seqBox struct {
	ID           string
	Label        string
	Color        string
	Participants []string
}

type seqEventKind int

const (
	seqEvMessage seqEventKind = iota
	seqEvNote
	seqEvBlock
	seqEvActivate
	seqEvDeactivate
)

type seqEvent struct {
	Kind       seqEventKind
	From       string
	To         string
	Text       string
	Dashed     bool
	Head       string // arrow / open / cross / none
	Number     int
	NotePos    string // left / right / over
	NoteOver   []string
	Block      *seqBlock
	Activate   bool
	Deactivate bool
}

type seqBlock struct {
	Kind     string
	Label    string
	Sections []*seqSection
}

type seqSection struct {
	Label  string
	Events []*seqEvent
}

type seqDiagram struct {
	Title        string
	Participants []*seqParticipant
	byID         map[string]*seqParticipant
	Boxes        []*seqBox
	byBox        map[string]*seqBox
	Events       []*seqEvent
	Autonumber   bool
	AutoStart    int
	AutoStep     int
}

type seqContainer struct {
	block *seqBlock
	box   *seqBox
}

type seqParser struct {
	d          *seqDiagram
	containers []seqContainer
	numbered   int
	headerSeen bool
}

func renderSequence(src, title string, th ThemeOptions) (string, error) {
	d, err := parseSequence(src)
	if err != nil {
		return "", err
	}
	if title == "" {
		title = d.Title
	}
	cfg := DefaultLayoutConfig()
	if th.FontSize > 0 {
		cfg.FontSize = th.FontSize
	}
	return layoutSequence(d, title, th, cfg), nil
}

func parseSequence(src string) (*seqDiagram, error) {
	p := &seqParser{
		d: &seqDiagram{
			byID:       make(map[string]*seqParticipant),
			byBox:      make(map[string]*seqBox),
			AutoStart:  1,
			AutoStep:   1,
			Autonumber: false,
		},
	}
	p.numbered = p.d.AutoStart

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)

		if !p.headerSeen {
			p.headerSeen = true
			if strings.HasPrefix(lower, "sequencediagram") {
				continue
			}
		}

		if strings.HasPrefix(lower, "title ") {
			p.d.Title = strings.TrimSpace(line[len("title "):])
			continue
		}
		if strings.HasPrefix(lower, "autonumber") {
			p.d.Autonumber = true
			fields := strings.Fields(line[len("autonumber"):])
			if len(fields) >= 1 {
				if v, err := strconv.Atoi(fields[0]); err == nil {
					p.d.AutoStart = v
				}
			}
			if len(fields) >= 2 {
				if v, err := strconv.Atoi(fields[1]); err == nil && v > 0 {
					p.d.AutoStep = v
				}
			}
			p.numbered = p.d.AutoStart
			continue
		}
		if strings.HasPrefix(lower, "participant ") || strings.HasPrefix(lower, "actor ") ||
			strings.HasPrefix(lower, "create participant ") || strings.HasPrefix(lower, "create actor ") ||
			strings.HasPrefix(lower, "destroy participant ") || strings.HasPrefix(lower, "destroy actor ") {
			p.parseParticipant(line)
			continue
		}
		if strings.HasPrefix(lower, "box") {
			p.parseBox(line)
			continue
		}
		if strings.HasPrefix(lower, "note ") {
			p.parseNote(line)
			continue
		}
		if strings.HasPrefix(lower, "activate ") {
			id := strings.TrimSpace(line[len("activate "):])
			p.ensure(id)
			p.add(&seqEvent{Kind: seqEvActivate, From: id, To: id, Activate: true})
			continue
		}
		if strings.HasPrefix(lower, "deactivate ") {
			id := strings.TrimSpace(line[len("deactivate "):])
			p.ensure(id)
			p.add(&seqEvent{Kind: seqEvDeactivate, From: id, To: id, Deactivate: true})
			continue
		}
		if kind, label, ok := matchSeqBlockStart(line); ok {
			blk := &seqBlock{Kind: kind, Label: label, Sections: []*seqSection{{}}}
			p.add(&seqEvent{Kind: seqEvBlock, Block: blk})
			p.containers = append(p.containers, seqContainer{block: blk})
			continue
		}
		if strings.HasPrefix(lower, "else") || strings.HasPrefix(lower, "and ") || strings.HasPrefix(lower, "option ") {
			p.addSection(line, lower)
			continue
		}
		if lower == "end" {
			if n := len(p.containers); n > 0 {
				p.containers = p.containers[:n-1]
			}
			continue
		}
		if strings.HasPrefix(lower, "link ") || strings.HasPrefix(lower, "links ") || strings.HasPrefix(lower, "properties ") {
			continue
		}

		if ev, ok := parseSeqMessage(line); ok {
			p.ensure(ev.From)
			p.ensure(ev.To)
			p.add(ev)
		}
	}

	// 未闭合分组兜底：保留已解析内容
	if len(p.d.Participants) == 0 {
		return nil, fmt.Errorf("mermaid: sequence diagram has no participants")
	}
	return p.d, nil
}

func (p *seqParser) currentBox() *seqBox {
	for i := len(p.containers) - 1; i >= 0; i-- {
		if p.containers[i].box != nil {
			return p.containers[i].box
		}
	}
	return nil
}

func (p *seqParser) add(ev *seqEvent) {
	if n := len(p.containers); n > 0 && p.containers[n-1].block != nil {
		blk := p.containers[n-1].block
		sec := blk.Sections[len(blk.Sections)-1]
		sec.Events = append(sec.Events, ev)
		return
	}
	p.d.Events = append(p.d.Events, ev)
}

func (p *seqParser) ensure(id string) *seqParticipant {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "?"
	}
	if pt, ok := p.d.byID[id]; ok {
		return pt
	}
	pt := &seqParticipant{ID: id, Label: id}
	p.d.byID[id] = pt
	p.d.Participants = append(p.d.Participants, pt)
	if box := p.currentBox(); box != nil {
		pt.BoxID = box.ID
		box.Participants = append(box.Participants, id)
	}
	return pt
}

func (p *seqParser) parseParticipant(line string) {
	lower := strings.ToLower(line)
	actor := strings.HasPrefix(lower, "actor ") || strings.HasPrefix(lower, "create actor ") || strings.HasPrefix(lower, "destroy actor ")
	rest := line
	for _, prefix := range []string{"create participant ", "create actor ", "destroy participant ", "destroy actor ", "participant ", "actor "} {
		if strings.HasPrefix(lower, prefix) {
			rest = strings.TrimSpace(line[len(prefix):])
			break
		}
	}

	id := rest
	label := rest
	if idx := indexFold(rest, " as "); idx >= 0 {
		id = strings.TrimSpace(rest[:idx])
		label = strings.TrimSpace(rest[idx+4:])
	}
	id = strings.Trim(id, `"'`)
	label = strings.Trim(label, `"'`)
	pt := p.ensure(id)
	pt.Label = cleanLabel(label)
	pt.Actor = pt.Actor || actor
}

func (p *seqParser) parseBox(line string) {
	rest := strings.TrimSpace(line[len("box"):])
	id := fmt.Sprintf("box-%d", len(p.d.Boxes)+1)
	box := &seqBox{ID: id}
	if open := strings.IndexByte(rest, '('); open == 0 {
		if close := strings.IndexByte(rest, ')'); close > open {
			box.Color = strings.TrimSpace(rest[:close+1])
			rest = strings.TrimSpace(rest[close+1:])
		}
	}
	rest = strings.Trim(rest, `"'`)
	box.Label = cleanLabel(rest)
	p.d.Boxes = append(p.d.Boxes, box)
	p.d.byBox[id] = box
	p.containers = append(p.containers, seqContainer{box: box})
}

func (p *seqParser) parseNote(line string) {
	rest := strings.TrimSpace(line[len("note"):])
	lower := strings.ToLower(rest)
	pos := ""
	switch {
	case strings.HasPrefix(lower, "left of "):
		pos = "left"
		rest = strings.TrimSpace(rest[len("left of "):])
	case strings.HasPrefix(lower, "right of "):
		pos = "right"
		rest = strings.TrimSpace(rest[len("right of "):])
	case strings.HasPrefix(lower, "over "):
		pos = "over"
		rest = strings.TrimSpace(rest[len("over "):])
	default:
		return
	}
	head, text, ok := strings.Cut(rest, ":")
	if !ok {
		return
	}
	var ids []string
	for _, id := range strings.Split(head, ",") {
		id = strings.Trim(strings.TrimSpace(id), `"'`)
		if id != "" {
			p.ensure(id)
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	p.add(&seqEvent{Kind: seqEvNote, NotePos: pos, NoteOver: ids, Text: cleanLabel(text)})
}

func (p *seqParser) addSection(line, lower string) {
	n := len(p.containers)
	if n == 0 || p.containers[n-1].block == nil {
		return
	}
	blk := p.containers[n-1].block
	label := ""
	switch {
	case strings.HasPrefix(lower, "else"):
		label = strings.TrimSpace(line[len("else"):])
	case strings.HasPrefix(lower, "and "):
		label = strings.TrimSpace(line[len("and "):])
	case strings.HasPrefix(lower, "option "):
		label = strings.TrimSpace(line[len("option "):])
	}
	blk.Sections = append(blk.Sections, &seqSection{Label: cleanLabel(label)})
}

func matchSeqBlockStart(line string) (kind, label string, ok bool) {
	for _, k := range []string{"critical", "break", "loop", "alt", "opt", "par", "rect"} {
		lower := strings.ToLower(line)
		if lower == k || strings.HasPrefix(lower, k+" ") {
			return k, cleanLabel(strings.TrimSpace(line[len(k):])), true
		}
	}
	return "", "", false
}

func parseSeqMessage(line string) (*seqEvent, bool) {
	head, text, _ := strings.Cut(line, ":")
	head = strings.TrimSpace(head)
	if head == "" {
		return nil, false
	}

	type arrowDef struct {
		token  string
		dashed bool
		head   string
	}
	defs := []arrowDef{
		{token: "-->>", dashed: true, head: "arrow"},
		{token: "->>", head: "arrow"},
		{token: "--x", dashed: true, head: "cross"},
		{token: "-x", head: "cross"},
		{token: "--)", dashed: true, head: "open"},
		{token: "-)", head: "open"},
		{token: "-->", dashed: true, head: "none"},
		{token: "->", head: "none"},
	}

	bestIdx, bestLen := -1, 0
	var best arrowDef
	for _, def := range defs {
		idx := strings.Index(head, def.token)
		if idx < 0 {
			continue
		}
		if bestIdx == -1 || idx < bestIdx || (idx == bestIdx && len(def.token) > bestLen) {
			bestIdx = idx
			bestLen = len(def.token)
			best = def
		}
	}
	if bestIdx < 0 {
		return nil, false
	}

	left := strings.TrimSpace(head[:bestIdx])
	right := strings.TrimSpace(head[bestIdx+len(best.token):])
	if left == "" || right == "" {
		return nil, false
	}

	ev := &seqEvent{
		Kind:   seqEvMessage,
		Dashed: best.dashed,
		Head:   best.head,
		Text:   cleanLabel(text),
	}

	// Mermaid 激活语法：A->>+B 激活 B；B-->>-A 在发送后停用 B（即发送方）
	if strings.HasPrefix(right, "+") {
		ev.Activate = true
		right = strings.TrimPrefix(right, "+")
	} else if strings.HasPrefix(right, "-") {
		ev.Deactivate = true
		right = strings.TrimPrefix(right, "-")
	}

	ev.From = strings.Trim(strings.TrimSpace(left), `"'`)
	ev.To = strings.Trim(strings.TrimSpace(right), `"'`)
	return ev, ev.From != "" && ev.To != ""
}

func indexFold(s, sub string) int {
	return strings.Index(strings.ToLower(s), strings.ToLower(sub))
}

// ---------------------------------------------------------------------------
// 排版
// ---------------------------------------------------------------------------

type seqMessageGeom struct {
	From, To string
	X1, X2   float64
	Y        float64
	Text     string
	Head     string
	Dashed   bool
	Number   int
	Self     bool
	LoopW    float64
	LabelX   float64
	LabelW   float64
}

type seqNoteGeom struct {
	X, Y, W, H float64
	Lines      []string
}

type seqSeparatorGeom struct {
	Y     float64
	X1    float64
	X2    float64
	Label string
}

type seqFrameGeom struct {
	X1, Y1, X2, Y2 float64
	Kind           string
	Label          string
	Depth          int
	Separators     []seqSeparatorGeom
}

type seqActivationGeom struct {
	X        float64
	Y1, Y2   float64
	Negative bool
}

type seqBoxGeom struct {
	X, Y, W, H float64
	Label      string
	Color      string
}

type seqLayout struct {
	d        *seqDiagram
	cfg      LayoutConfig
	th       ThemeOptions
	fontSize float64
	cx       map[string]float64
	colW     map[string]float64
	headerH  map[string]float64
	topY     float64
	y        float64
	minX     float64
	maxX     float64
	maxY     float64
	number   int
	active   map[string][]*seqActivationGeom
	acts     []*seqActivationGeom
	messages []seqMessageGeom
	notes    []seqNoteGeom
	frames   []seqFrameGeom
	boxes    []seqBoxGeom
}

func layoutSequence(d *seqDiagram, title string, th ThemeOptions, cfg LayoutConfig) string {
	fs := th.FontSize
	if fs <= 0 {
		fs = cfg.FontSize
	}
	if fs <= 0 {
		fs = 13
	}

	l := &seqLayout{
		d:        d,
		cfg:      cfg,
		th:       th,
		fontSize: fs,
		cx:       make(map[string]float64),
		colW:     make(map[string]float64),
		headerH:  make(map[string]float64),
		active:   make(map[string][]*seqActivationGeom),
		number:   d.AutoStart,
		minX:     math.MaxFloat64,
		maxX:     -math.MaxFloat64,
		maxY:     0,
	}

	// 标题占位
	titleH := 0.0
	if strings.TrimSpace(title) != "" {
		titleH = fs*1.15 + 18
	}

	// 1. 计算每列宽度与中心坐标
	l.layoutParticipants(titleH)

	// 2. 逐事件排版
	l.y = l.topY
	l.layoutEvents(d.Events, 0)

	// 3. 收尾：未 deactivate 的激活条延伸到图底
	for _, stack := range l.active {
		for _, a := range stack {
			a.Y2 = l.y
		}
	}
	l.y += 16
	if l.y > l.maxY {
		l.maxY = l.y
	}

	// 4. 计算包围盒
	pad := 22.0
	minX, maxX := l.minX, l.maxX
	if minX == math.MaxFloat64 {
		minX, maxX = 0, 100
	}
	// 参与者列必须包含
	for _, pt := range d.Participants {
		w := l.colW[pt.ID]
		left := l.cx[pt.ID] - w/2
		right := l.cx[pt.ID] + w/2
		if left < minX {
			minX = left
		}
		if right > maxX {
			maxX = right
		}
	}
	width := maxX - minX + pad*2
	if strings.TrimSpace(title) != "" {
		width = math.Max(width, estimateTextWidth(title, fs*1.1)+pad*2)
	}
	height := l.maxY + pad*2 + titleH
	dx := -minX + pad
	dy := pad + titleH

	var b bytes.Buffer
	svgRoot(&b, width, height, th)
	if strings.TrimSpace(title) != "" {
		svgText(&b, width/2, pad+fs*0.8, title, th.TextFill, fs*1.1, 600, "middle")
	}

	l.render(&b, dx, dy, width, height)
	b.WriteString("</svg>\n")
	return b.String()
}

func (l *seqLayout) layoutParticipants(titleH float64) {
	fs := l.fontSize
	widths := make([]float64, 0, len(l.d.Participants))
	maxHeader := 36.0
	for _, pt := range l.d.Participants {
		w := estimateTextWidth(pt.Label, fs) + 28
		w = math.Max(w, 70)
		if pt.Actor {
			w = math.Max(w, 64)
		}
		l.colW[pt.ID] = w
		widths = append(widths, w)
		h := 36.0
		if pt.Actor {
			h = 58
		}
		l.headerH[pt.ID] = h
		if h > maxHeader {
			maxHeader = h
		}
	}

	x := 0.0
	for i, pt := range l.d.Participants {
		if i == 0 {
			x = widths[0] / 2
		} else {
			prev := l.d.Participants[i-1]
			x = l.cx[prev.ID] + l.colW[prev.ID]/2 + 44 + widths[i]/2
		}
		l.cx[pt.ID] = x
	}
	l.topY = maxHeader + 26
	l.maxY = l.topY
	l.layoutParticipantBoxes(maxHeader)
}

// layoutParticipantBoxes 计算 box ... end 分组背景。
func (l *seqLayout) layoutParticipantBoxes(maxHeader float64) {
	for _, box := range l.d.Boxes {
		if len(box.Participants) == 0 {
			continue
		}
		left := math.MaxFloat64
		right := -math.MaxFloat64
		h := 0.0
		for _, id := range box.Participants {
			if _, ok := l.cx[id]; !ok {
				continue
			}
			w := l.colW[id]
			if l.cx[id]-w/2 < left {
				left = l.cx[id] - w/2
			}
			if l.cx[id]+w/2 > right {
				right = l.cx[id] + w/2
			}
			if l.headerH[id] > h {
				h = l.headerH[id]
			}
		}
		if left == math.MaxFloat64 {
			continue
		}
		y := 0.0
		if box.Label != "" {
			y = -16
			h += 16
		}
		l.boxes = append(l.boxes, seqBoxGeom{
			X:     left - 8,
			Y:     y,
			W:     right - left + 16,
			H:     h,
			Label: box.Label,
			Color: box.Color,
		})
	}
}

func (l *seqLayout) addBounds(x1, x2, y1, y2 float64) {
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	if x1 < l.minX {
		l.minX = x1
	}
	if x2 > l.maxX {
		l.maxX = x2
	}
	if y2 > l.maxY {
		l.maxY = y2
	}
}

func (l *seqLayout) layoutEvents(events []*seqEvent, depth int) {
	for _, ev := range events {
		switch ev.Kind {
		case seqEvMessage:
			l.layoutMessage(ev)
		case seqEvNote:
			l.layoutNote(ev)
		case seqEvActivate:
			a := &seqActivationGeom{X: l.cx[ev.From], Y1: l.y - 4}
			l.active[ev.From] = append(l.active[ev.From], a)
			l.acts = append(l.acts, a)
		case seqEvDeactivate:
			stack := l.active[ev.From]
			if n := len(stack); n > 0 {
				a := stack[n-1]
				a.Y2 = l.y
				l.active[ev.From] = stack[:n-1]
			}
		case seqEvBlock:
			if ev.Block == nil {
				continue
			}
			l.layoutBlock(ev.Block, depth)
		}
	}
}

func (l *seqLayout) layoutMessage(ev *seqEvent) {
	fs := l.fontSize
	x1 := l.cx[ev.From]
	x2 := l.cx[ev.To]
	if len(l.active[ev.From]) > 0 {
		if x2 >= x1 {
			x1 += 5
		} else {
			x1 -= 5
		}
	}
	if len(l.active[ev.To]) > 0 {
		if x2 >= x1 {
			x2 -= 5
		} else {
			x2 += 5
		}
	}

	msg := seqMessageGeom{
		From: ev.From,
		To:   ev.To,
		X1:   x1,
		X2:   x2,
		Y:    l.y,
		Text: ev.Text,
		Head: ev.Head,
	}
	if l.d.Autonumber {
		msg.Number = l.number
		l.number += l.d.AutoStep
		if msg.Text != "" {
			msg.Text = strconv.Itoa(msg.Number) + ". " + msg.Text
		} else {
			msg.Text = strconv.Itoa(msg.Number) + "."
		}
	}
	display := msg.Text
	if ev.From == ev.To {
		msg.Self = true
		labelW := estimateTextWidth(display, fs)
		msg.LoopW = math.Max(42, labelW+18)
		msg.LabelX = x1 + msg.LoopW + 8
		msg.LabelW = labelW
		l.addBounds(x1-10, msg.LabelX+labelW+6, msg.Y-14, msg.Y+30)
		l.y += 38
	} else {
		labelW := estimateTextWidth(display, fs)
		msg.LabelX = (x1 + x2) / 2
		msg.LabelW = labelW
		l.addBounds(math.Min(x1, x2)-12, math.Max(x1, x2)+12, msg.Y-16, msg.Y+8)
		if labelW > 0 {
			l.addBounds(msg.LabelX-labelW/2, msg.LabelX+labelW/2, msg.Y-fs-10, msg.Y-4)
		}
		l.y += 34
	}
	l.messages = append(l.messages, msg)

	if ev.Activate {
		a := &seqActivationGeom{X: l.cx[ev.To], Y1: msg.Y - 2}
		l.active[ev.To] = append(l.active[ev.To], a)
		l.acts = append(l.acts, a)
	}
	if ev.Deactivate {
		stack := l.active[ev.From]
		if n := len(stack); n > 0 {
			a := stack[n-1]
			a.Y2 = msg.Y + 6
			l.active[ev.From] = stack[:n-1]
		}
	}
}

func (l *seqLayout) layoutNote(ev *seqEvent) {
	fs := l.fontSize
	lines := strings.Split(ev.Text, "\n")
	if len(lines) == 0 {
		lines = []string{""}
	}
	maxW := 0.0
	for _, line := range lines {
		if w := estimateTextWidth(line, fs); w > maxW {
			maxW = w
		}
	}
	w := maxW + 20
	h := float64(len(lines))*fs*1.3 + 12

	var x float64
	switch ev.NotePos {
	case "left":
		x = l.cx[ev.NoteOver[0]] - 14 - w
	case "right":
		x = l.cx[ev.NoteOver[0]] + 14
	case "over":
		if len(ev.NoteOver) > 1 {
			cx := (l.cx[ev.NoteOver[0]] + l.cx[ev.NoteOver[len(ev.NoteOver)-1]]) / 2
			w = math.Max(w, math.Abs(l.cx[ev.NoteOver[len(ev.NoteOver)-1]]-l.cx[ev.NoteOver[0]])+30)
			x = cx - w/2
		} else {
			x = l.cx[ev.NoteOver[0]] - w/2
		}
	default:
		x = l.cx[ev.NoteOver[0]] - w/2
	}

	y := l.y
	l.notes = append(l.notes, seqNoteGeom{X: x, Y: y, W: w, H: h, Lines: lines})
	l.addBounds(x, x+w, y, y+h)
	l.y += h + 14
}

func (l *seqLayout) layoutBlock(blk *seqBlock, depth int) {
	fs := l.fontSize
	left := math.MaxFloat64
	right := -math.MaxFloat64
	for _, pt := range l.d.Participants {
		if l.cx[pt.ID]-l.colW[pt.ID]/2 < left {
			left = l.cx[pt.ID] - l.colW[pt.ID]/2
		}
		if l.cx[pt.ID]+l.colW[pt.ID]/2 > right {
			right = l.cx[pt.ID] + l.colW[pt.ID]/2
		}
	}
	inset := 6.0 + float64(depth)*10
	x1 := left - 16 + inset
	x2 := right + 16 - inset
	top := l.y + 4
	l.y += 24

	frame := seqFrameGeom{X1: x1, Y1: top, Kind: blk.Kind, Label: blk.Label, Depth: depth}
	for i, sec := range blk.Sections {
		if i > 0 {
			frame.Separators = append(frame.Separators, seqSeparatorGeom{
				Y:     l.y - 6,
				X1:    x1 + 8,
				X2:    x2 - 8,
				Label: sec.Label,
			})
			l.y += 12
		}
		l.layoutEvents(sec.Events, depth+1)
	}
	bottom := l.y + 6
	frame.Y2 = bottom
	l.frames = append(l.frames, frame)
	l.addBounds(x1, x2, top, bottom)
	l.y = bottom + 12

	_ = fs
}

func (l *seqLayout) render(b *bytes.Buffer, dx, dy, width, height float64) {
	th := l.th
	fs := l.fontSize

	// 1. 参与者分组背景
	for _, bg := range l.boxes {
		fill := "#f1f5f9"
		if th.Dark {
			fill = "#21262d"
		}
		if bg.Color != "" {
			fill = bg.Color
		}
		svgRect(b, bg.X+dx, bg.Y+dy, bg.W, bg.H, 10, fill, th.NodeStroke, 1)
		if bg.Label != "" {
			svgText(b, bg.X+dx+bg.W/2, bg.Y+dy+14, bg.Label, th.TextFill, fs*0.88, 600, "middle")
		}
	}

	// 2. 分组框（先画在最底层，但不遮挡文字）
	for _, fr := range l.frames {
		x1, x2 := fr.X1+dx, fr.X2+dx
		y1, y2 := fr.Y1+dy, fr.Y2+dy
		svgRect(b, x1, y1, x2-x1, y2-y1, 6, "none", th.NodeStroke, 1.2)
		// 左上角类型标签
		tag := fr.Kind
		tagW := estimateTextWidth(tag, fs*0.8) + 14
		svgRect(b, x1, y1, tagW, 20, 3, th.LineTextBg, th.NodeStroke, 1)
		svgText(b, x1+tagW/2, y1+10, tag, th.LineTextFill, fs*0.8, 600, "middle")
		if fr.Label != "" {
			svgText(b, x1+tagW+8, y1+10, fr.Label, th.LineTextFill, fs*0.85, 400, "start")
		}
		for _, sep := range fr.Separators {
			svgLine(b, sep.X1+dx, sep.Y+dy, sep.X2+dx, sep.Y+dy, th.NodeStroke, 1, "4,4")
			if sep.Label != "" {
				svgText(b, sep.X1+dx+6, sep.Y+dy-8, sep.Label, th.LineTextFill, fs*0.82, 600, "start")
			}
		}
	}

	// 3. 生命线 + 参与者头部
	margin := 22.0
	for _, pt := range l.d.Participants {
		x := l.cx[pt.ID] + dx
		w := l.colW[pt.ID]
		hh := l.headerH[pt.ID]
		top := dy
		svgRect(b, x-w/2, top, w, hh, 6, th.NodeFill, th.NodeStroke, 1.3)
		if pt.Actor {
			l.drawActor(b, x, top+10, th)
			svgText(b, x, top+hh-12, pt.Label, th.TextFill, fs, 500, "middle")
		} else {
			svgText(b, x, top+hh/2, pt.Label, th.TextFill, fs, 500, "middle")
		}
		lifelineTop := top + hh
		svgLine(b, x, lifelineTop, x, height-margin, th.NodeStroke, 1, "4,5")
	}

	// 4. 激活条
	for _, a := range l.acts {
		x := a.X + dx
		y1, y2 := a.Y1+dy, a.Y2+dy
		if y2-y1 < 6 {
			y2 = y1 + 6
		}
		fill := "#eaeef2"
		if th.Dark {
			fill = "#30363d"
		}
		svgRect(b, x-5, y1, 10, y2-y1, 2, fill, th.NodeStroke, 1)
	}

	// 5. 消息
	for _, m := range l.messages {
		x1, x2, y := m.X1+dx, m.X2+dx, m.Y+dy
		dash := ""
		if m.Dashed {
			dash = "4,4"
		}
		if m.Self {
			loopW := m.LoopW
			svgPathData(b, fmt.Sprintf("M %.1f %.1f h %.1f v 16 h -%.1f", x1, y, loopW, loopW), "none", th.LineStroke, 1.4, dash)
			l.drawMessageHead(b, x1, y+16, -1, m.Head, th.LineStroke)
			if m.Text != "" {
				svgText(b, m.LabelX+dx, y+8, m.Text, th.LineTextFill, fs*0.92, 400, "start")
			}
			continue
		}

		svgLine(b, x1, y, x2, y, th.LineStroke, 1.4, dash)
		dir := 1.0
		if x2 < x1 {
			dir = -1
		}
		l.drawMessageHead(b, x2, y, dir, m.Head, th.LineStroke)
		if m.Text != "" {
			svgText(b, m.LabelX, y-10, m.Text, th.LineTextFill, fs*0.92, 400, "middle")
		}
	}

	// 6. Note
	for _, n := range l.notes {
		fill := "#fff8c5"
		stroke := "#d4a72c"
		textFill := "#3d3520"
		if th.Dark {
			fill = "#3b3520"
			stroke = "#8e7c3c"
			textFill = "#e6edf3"
		}
		svgRect(b, n.X+dx, n.Y+dy, n.W, n.H, 4, fill, stroke, 1)
		svgMultilineText(b, n.X+dx+n.W/2, n.Y+dy+n.H/2, n.Lines, textFill, fs*0.9, 400, "middle")
	}
}

func (l *seqLayout) drawMessageHead(b *bytes.Buffer, x, y, dir float64, head, stroke string) {
	switch head {
	case "arrow":
		svgPolygon(b, []Point{
			{X: x, Y: y},
			{X: x - dir*11, Y: y - 5.5},
			{X: x - dir*11, Y: y + 5.5},
		}, stroke, "", 0)
	case "open":
		svgLine(b, x, y, x-dir*11, y-5, stroke, 1.4, "")
		svgLine(b, x, y, x-dir*11, y+5, stroke, 1.4, "")
	case "cross":
		svgLine(b, x-4, y-4, x+4, y+4, stroke, 1.6, "")
		svgLine(b, x+4, y-4, x-4, y+4, stroke, 1.6, "")
	}
}

func (l *seqLayout) drawActor(b *bytes.Buffer, x, y float64, th ThemeOptions) {
	c := th.TextFill
	svgCircle(b, x, y+4, 5, "none", c, 1.4)
	svgLine(b, x, y+9, x, y+22, c, 1.4, "")
	svgLine(b, x-8, y+14, x+8, y+14, c, 1.4, "")
	svgLine(b, x, y+22, x-7, y+31, c, 1.4, "")
	svgLine(b, x, y+22, x+7, y+31, c, 1.4, "")
}
