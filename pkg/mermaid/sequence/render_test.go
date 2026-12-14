package sequence

import (
	"html"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// samples exercise every construct the package supports. Rendering each one
// through ui.ParseSVG proves the SVG only uses elements MyGo paints.
var samples = map[string]string{
	"bare": `sequenceDiagram
	participant A
	participant B
	A->>B: Hello
	`,

	"all-arrows": `sequenceDiagram
	A->>B: solid
	B-->>A: dotted
	A->B: solid open
	B-->A: dotted open
	A-xB: cross
	B--xA: dotted cross
	A-)B: point
	B--)A: dotted point
	A<<->>B: both
	B<<-->>A: both dotted
	`,

	"participants": `sequenceDiagram
	participant Alice as "Alice Smith"
	actor Bob as Robert
	participant C
	Alice->>Bob: hi
	Bob-->>C: relay
	`,

	"notes": `sequenceDiagram
	participant A
	participant B
	Note left of A: left
	Note right of B: right
	Note over A,B: spanning
	Note over A: single<br/>two lines
	`,

	"activation": `sequenceDiagram
	A->>+B: start
	B->>+B: nested
	B-->>-B: inner done
	B-->>-A: done
	activate A
	A->>B: while active
	deactivate A
	`,

	"blocks": `sequenceDiagram
	loop Every minute
		A->>B: ping
	end
	alt success
		B->>A: yes
	else failure
		B->>A: no
	end
	opt optional
		A->>B: maybe
	end
	par left
		A->>B: l
	and right
		A->>B: r
	end
	rect rgb(200,220,255)
		A->>B: tinted
	end
	`,

	"nested-blocks": `sequenceDiagram
	loop outer
		A->>B: one
		alt inner
			B->>A: two
		end
	end
	`,

	"autonumber": `sequenceDiagram
	autonumber
	A->>B: one
	B->>A: two
	autonumber 10 5
	A->>B: three
	autonumber off
	B->>A: four
	`,

	"self-messages": `sequenceDiagram
	participant A
	A->>A: think
	A->>A: again
	`,

	"group": `sequenceDiagram
	box rgb(230,240,255) Services
		participant API
		participant DB
	end
	participant Client
	Client->>API: request
	API->>DB: query
	DB-->>API: rows
	API-->>Client: response
	`,

	"title": `sequenceDiagram
	title Checkout flow
	participant Shop
	participant Bank
	Shop->>Bank: charge
	Bank-->>Shop: ok
	`,

	"long-text": `sequenceDiagram
	participant A as A participant with a really rather long label that needs wrapping
	participant B
	A->>B: this message is intentionally long so that the renderer has to wrap it into several lines instead of letting it stretch the whole diagram
	B-->>A: ok
	`,

	"unicode": `sequenceDiagram
	participant 用户
	participant 服务端
	用户->>服务端: 请求数据
	服务端-->>用户: 返回结果
	Note over 用户,服务端: 一次交互
	`,
}

func renderSource(t *testing.T, src string, th render.Theme) string {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	svg, err := Render(d, th)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(svg, "NaN") || strings.Contains(svg, "Inf") {
		t.Fatalf("non-finite coordinate in output:\n%s", svg)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG: %v\n%s", err, svg)
	}
	return svg
}

func TestRender_SamplesParseAsMyGoSVG(t *testing.T) {
	for name, src := range samples {
		t.Run(name, func(t *testing.T) {
			renderSource(t, src, render.DefaultTheme(false))
		})
	}
}

func TestRender_DarkTheme(t *testing.T) {
	for name, src := range samples {
		t.Run(name, func(t *testing.T) {
			renderSource(t, src, render.DefaultTheme(true))
		})
	}
}

func TestRender_ParticipantsAreOrderedAndMirrored(t *testing.T) {
	svg := renderSource(t, `sequenceDiagram
	participant A
	participant B
	participant C
	A->>B: x
	`, render.DefaultTheme(false))

	boxes := rectsByFill(svg, "#eeeeee")
	// Three participant boxes on top, three mirrored footers.
	if len(boxes) != 6 {
		t.Fatalf("participant boxes = %d, want 6\n%s", len(boxes), svg)
	}
	var top, bottom []rect
	for _, r := range boxes {
		if r.y < 1 {
			top = append(top, r)
		} else {
			bottom = append(bottom, r)
		}
	}
	if len(top) != 3 || len(bottom) != 3 {
		t.Fatalf("top = %d bottom = %d, want 3 and 3", len(top), len(bottom))
	}
	for i := 1; i < len(top); i++ {
		if top[i].x <= top[i-1].x+top[i-1].w {
			t.Errorf("participants %d and %d overlap: %.1f vs %.1f", i-1, i, top[i-1].x, top[i].x)
		}
	}
	for i := range top {
		if top[i].x != bottom[i].x {
			t.Errorf("footer %d x = %.1f, want %.1f", i, bottom[i].x, top[i].x)
		}
		if bottom[i].y <= top[i].y {
			t.Errorf("footer %d must be below its box", i)
		}
	}
}

func TestRender_MessageLinesDescendInOrder(t *testing.T) {
	svg := renderSource(t, `sequenceDiagram
	A->>B: one
	B->>A: two
	A->>B: three
	`, render.DefaultTheme(false))
	ys := messageLineYs(svg)
	if len(ys) != 3 {
		t.Fatalf("message lines = %d, want 3\n%s", len(ys), svg)
	}
	for i := 1; i < len(ys); i++ {
		if ys[i] <= ys[i-1] {
			t.Errorf("message %d at %.1f is not below message %d at %.1f", i, ys[i], i-1, ys[i-1])
		}
	}
}

func TestRender_ArrowHeads(t *testing.T) {
	cases := []struct {
		src      string
		polygons int
		paths    int
	}{
		{"A->>B: t", 1, 0},   // filled head
		{"A-->>B: t", 1, 0},  // filled head
		{"A->B: t", 0, 0},    // mermaid draws no head for ->
		{"A<<->>B: t", 2, 0}, // both ends
		{"A-xB: t", 0, 1},    // cross: two strokes in one path
		{"A-)B: t", 1, 0},    // point head
	}
	for _, c := range cases {
		svg := renderSource(t, "sequenceDiagram\n"+c.src+"\n", render.DefaultTheme(false))
		if got := strings.Count(svg, "<polygon"); got != c.polygons {
			t.Errorf("%s: polygons = %d, want %d", c.src, got, c.polygons)
		}
		if got := strings.Count(svg, "<path"); got != c.paths {
			t.Errorf("%s: paths = %d, want %d", c.src, got, c.paths)
		}
	}
}

func TestRender_LabelsAppear(t *testing.T) {
	src := `sequenceDiagram
	participant Alice
	actor Bob
	Alice->>Bob: Hello Bob
	Note right of Bob: thinking
	loop Every minute
		Bob-->>Alice: pong
	end
	`
	svg := renderSource(t, src, render.DefaultTheme(false))
	texts := textContent(svg)
	for _, want := range []string{"Alice", "Bob", "Hello Bob", "thinking", "loop", "Every minute", "pong"} {
		if !containsSubstring(texts, want) {
			t.Errorf("label %q missing from:\n%v", want, texts)
		}
	}
}

func TestRender_LongTextWraps(t *testing.T) {
	short := renderSource(t, "sequenceDiagram\nparticipant A\nparticipant B\nA->>B: ok\n", render.DefaultTheme(false))
	long := renderSource(t, `sequenceDiagram
	participant A
	participant B
	A->>B: `+strings.Repeat("word ", 40)+`
	`, render.DefaultTheme(false))

	longW, _ := viewBoxSize(t, long)
	shortW, _ := viewBoxSize(t, short)
	if longW >= shortW*4 {
		t.Errorf("wrapping did not limit the width: long = %.1f, short = %.1f", longW, shortW)
	}
	// A wrapped label is drawn as several <text> lines.
	if n := countTextContaining(long, "word"); n < 2 {
		t.Errorf("wrapped message produced %d lines, want at least 2", n)
	}
}

func TestRender_AutonumberBubbles(t *testing.T) {
	svg := renderSource(t, `sequenceDiagram
	autonumber
	A->>B: one
	B->>A: two
	`, render.DefaultTheme(false))
	for _, want := range []string{">1<", ">2<"} {
		if !strings.Contains(svg, want) {
			t.Errorf("autonumber %q missing", want)
		}
	}
	// Turning numbering off removes the bubbles again.
	off := renderSource(t, `sequenceDiagram
	A->>B: one
	`, render.DefaultTheme(false))
	if strings.Contains(off, ">1<") {
		t.Error("numbers drawn without autonumber")
	}
}

func TestRender_TitleIsDrawnAndReservesSpace(t *testing.T) {
	withTitle := renderSource(t, "sequenceDiagram\ntitle My Title\nA->>B: x\n", render.DefaultTheme(false))
	without := renderSource(t, "sequenceDiagram\nA->>B: x\n", render.DefaultTheme(false))
	_, h1 := viewBoxSize(t, withTitle)
	_, h2 := viewBoxSize(t, without)
	if h1 <= h2 {
		t.Errorf("title did not add space: %.1f vs %.1f", h1, h2)
	}
	if !containsSubstring(textContent(withTitle), "My Title") {
		t.Error("title text missing")
	}
}

func TestRender_Deterministic(t *testing.T) {
	src := samples["blocks"]
	a := renderSource(t, src, render.DefaultTheme(false))
	b := renderSource(t, src, render.DefaultTheme(false))
	if a != b {
		t.Error("Render is not deterministic")
	}
}

func TestRender_EmptyBlocksAndNotes(t *testing.T) {
	for name, src := range map[string]string{
		"empty loop":      "sequenceDiagram\nA->>B: x\nloop\nend\n",
		"empty alt":       "sequenceDiagram\nalt\nelse\nend\n",
		"empty rect":      "sequenceDiagram\nA->>B: x\nrect rgb(1,2,3)\nend\n",
		"note only":       "sequenceDiagram\nparticipant A\nNote over A: hi\n",
		"activation only": "sequenceDiagram\nactivate A\ndeactivate A\n",
		"empty text":      "sequenceDiagram\nA->>B:\nB-->>A:\n",
	} {
		t.Run(name, func(t *testing.T) { renderSource(t, src, render.DefaultTheme(false)) })
	}
}

func TestRender_DoesNotMutateDiagram(t *testing.T) {
	d, err := Parse(samples["activation"])
	if err != nil {
		t.Fatal(err)
	}
	before := len(d.Items)
	first, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Error("rendering the same diagram twice differs")
	}
	if len(d.Items) != before {
		t.Errorf("item count changed from %d to %d", before, len(d.Items))
	}
	if d.Participants[0].Label == "" {
		t.Error("participant label was cleared")
	}
}

func TestRender_EmptyAndNil(t *testing.T) {
	if _, err := Render(nil, render.DefaultTheme(false)); err == nil {
		t.Error("Render(nil) should fail")
	}
	d := &Diagram{}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatalf("Render(empty): %v", err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG(empty): %v", err)
	}
}

func TestRender_DirectionRejected(t *testing.T) {
	d := &Diagram{Direction: RightToLeft}
	if _, err := Render(d, render.DefaultTheme(false)); err == nil {
		t.Error("Render should reject RightToLeft")
	}
}

func TestRender_ActivationBars(t *testing.T) {
	svg := renderSource(t, `sequenceDiagram
	A->>+B: one
	B-->>-A: two
	`, render.DefaultTheme(false))
	// The activation bar uses the cluster fill from the theme.
	if bars := rectsByFill(svg, render.DefaultTheme(false).ClusterFill); len(bars) != 1 {
		t.Fatalf("activation bars = %d, want 1\n%s", len(bars), svg)
	}
}

func TestRender_SeedText(t *testing.T) {
	// Same source the PNG golden is generated from.
	svg := renderSource(t, seedDiagram, render.DefaultTheme(false))
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG(seed): %v", err)
	}
	if dir := os.Getenv("COFELLOW_SEQUENCE_PNG_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "seed.svg"), []byte(svg), 0o644); err != nil {
			t.Fatal(err)
		}
		parsed, err := ui.ParseSVG([]byte(svg))
		if err != nil {
			t.Fatal(err)
		}
		w, h := ui.ImageSize(parsed)
		img := parsed.Image(int(w), int(h), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		f, err := os.Create(filepath.Join(dir, "seed.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
}

const seedDiagram = `sequenceDiagram
    autonumber
    title Payment authorization
    participant Customer as "Customer"
    actor Gateway as Payment gateway
    participant Ledger
    Customer->>+Gateway: Authorize 42 EUR
    Gateway->>Ledger: Reserve funds
    Note right of Gateway: Retried twice
    alt funds available
        Ledger-->>Gateway: Reservation id
    else decline
        Ledger-->>Gateway: Insufficient funds
    end
    Gateway-->>-Customer: Receipt
    loop Every hour
        Customer->>Gateway: Poll status
    end
    Note over Customer,Ledger: Done
`

// --- helpers --------------------------------------------------------------

type rect struct {
	x, y, w, h float64
}

var (
	rectRe = regexp.MustCompile(`<rect x="([-\d.]+)" y="([-\d.]+)" width="([-\d.]+)" height="([-\d.]+)"[^>]*fill="([^"]+)"`)
	textRe = regexp.MustCompile(`<text[^>]*>([^<]*)</text>`)
	lineRe = regexp.MustCompile(`<polyline points="([-\d.]+),([-\d.]+) ([-\d.]+),([-\d.]+)"`)
)

func rectsByFill(svg, fill string) []rect {
	var out []rect
	for _, m := range rectRe.FindAllStringSubmatch(svg, -1) {
		if m[5] != fill {
			continue
		}
		x, _ := strconv.ParseFloat(m[1], 64)
		y, _ := strconv.ParseFloat(m[2], 64)
		w, _ := strconv.ParseFloat(m[3], 64)
		h, _ := strconv.ParseFloat(m[4], 64)
		out = append(out, rect{x: x, y: y, w: w, h: h})
	}
	return out
}

func messageLineYs(svg string) []float64 {
	var out []float64
	for _, m := range lineRe.FindAllStringSubmatch(svg, -1) {
		y1, _ := strconv.ParseFloat(m[2], 64)
		y2, _ := strconv.ParseFloat(m[4], 64)
		if y1 != y2 {
			continue
		}
		out = append(out, y1)
	}
	return out
}

func textContent(svg string) []string {
	var out []string
	for _, m := range textRe.FindAllStringSubmatch(svg, -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out
}

func containsSubstring(list []string, want string) bool {
	for _, s := range list {
		if strings.Contains(s, want) {
			return true
		}
	}
	return false
}

func countTextContaining(svg, want string) int {
	n := 0
	for _, s := range textContent(svg) {
		if strings.Contains(s, want) {
			n++
		}
	}
	return n
}

func viewBoxSize(t *testing.T, svg string) (float64, float64) {
	t.Helper()
	re := regexp.MustCompile(`viewBox="[-\d.]+ [-\d.]+ ([-\d.]+) ([-\d.]+)"`)
	m := re.FindStringSubmatch(svg)
	if m == nil {
		t.Fatalf("no viewBox in %s", svg)
	}
	w, _ := strconv.ParseFloat(m[1], 64)
	h, _ := strconv.ParseFloat(m[2], 64)
	return w, h
}
