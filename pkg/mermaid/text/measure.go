// Package text measures diagram labels the way a browser lays out Mermaid's
// SVG labels: with a real font when the system has one, and a width estimator
// when it does not.
//
// It is deliberately independent of the UI: pkg/* must not import internal/*
// or the window toolkit, so the same measurements serve the desktop, the CLI
// and the web build.
package text

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// Style is the text style a label is measured with.
type Style struct {
	Family string
	Size   float64
	Bold   bool
}

// DefaultFamily is Mermaid's default CSS font list.
const DefaultFamily = `"trebuchet ms", verdana, arial, sans-serif`

// LineHeightFactor is the vertical advance between wrapped lines, in em.
const LineHeightFactor = 1.35

// Measure returns the advance width of s in pixels.
func Measure(s string, st Style) float64 {
	if s == "" {
		return 0
	}
	if st.Size <= 0 {
		st.Size = 16
	}
	gf := faceFor(st)
	if gf == nil {
		return estimateWidth(s, st)
	}
	w := 0.0
	for _, r := range s {
		if adv, ok := runeAdvance(gf, r, st); ok {
			w += adv
		} else {
			w += estimateRune(r, st)
		}
	}
	return w
}

// MeasureLines returns the width of the widest line and the height of the
// block.
func MeasureLines(lines []string, st Style) (width, height float64) {
	for _, line := range lines {
		if w := Measure(line, st); w > width {
			width = w
		}
	}
	if len(lines) > 0 {
		height = st.Size * LineHeightFactor * float64(len(lines))
	}
	return width, height
}

// Wrap splits s into lines no wider than maxWidth. Explicit newlines are kept.
// It breaks on spaces where possible and between runes for CJK text.
func Wrap(s string, st Style, maxWidth float64) []string {
	if maxWidth <= 0 {
		return strings.Split(s, "\n")
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if para == "" {
			out = append(out, "")
			continue
		}
		var line []rune
		width := 0.0
		flush := func() {
			out = append(out, strings.TrimRight(string(line), " "))
			line = line[:0]
			width = 0
		}
		for _, r := range para {
			adv := Measure(string(r), st)
			if len(line) > 0 && width+adv > maxWidth {
				if r == ' ' {
					flush()
					continue
				}
				flush()
			}
			line = append(line, r)
			width += adv
		}
		if len(line) > 0 {
			out = append(out, strings.TrimRight(string(line), " "))
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// LineHeight returns the pixel advance of one line.
func LineHeight(st Style) float64 {
	if st.Size <= 0 {
		return 16 * LineHeightFactor
	}
	return st.Size * LineHeightFactor
}

func estimateWidth(s string, st Style) float64 {
	w := 0.0
	for _, r := range s {
		w += estimateRune(r, st)
	}
	return w
}

func estimateRune(r rune, st Style) float64 {
	size := st.Size
	if size <= 0 {
		size = 16
	}
	switch {
	case r == ' ':
		return size * 0.28
	case r == '\t':
		return size * 1.12
	case isWide(r):
		return size
	case unicode.IsUpper(r) || unicode.IsDigit(r):
		return size * 0.62
	case unicode.IsPunct(r):
		return size * 0.34
	default:
		return size * 0.55
	}
}

func isWide(r rune) bool {
	return r >= 0x1100 && (r <= 0x115f || r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6))
}

// --- fonts ---------------------------------------------------------------

type faceKey struct {
	family string
	size   int // half-points, so 13.5 still caches
	bold   bool
}

type glyphFont struct {
	font *opentype.Font
	face font.Face
}

var (
	fontOnce sync.Once
	fonts    []*opentype.Font // in priority order; the first that has a glyph wins
	facesMu  sync.Mutex
	faces    = map[faceKey]*glyphFont{}
)

func faceFor(st Style) *glyphFont {
	loadFonts()
	key := faceKey{
		family: normalizeFamily(st.Family),
		size:   int(math.Round(st.Size * 2)),
		bold:   st.Bold,
	}
	facesMu.Lock()
	defer facesMu.Unlock()
	if f, ok := faces[key]; ok {
		return f
	}
	var chosen *opentype.Font
	for _, family := range familyOrder(st.Family) {
		for _, f := range fonts {
			if nameMatches(f, family) {
				chosen = f
				break
			}
		}
		if chosen != nil {
			break
		}
	}
	if chosen == nil && len(fonts) > 0 {
		chosen = fonts[0]
	}
	if chosen == nil {
		return nil
	}
	face, err := opentype.NewFace(chosen, &opentype.FaceOptions{
		Size:    st.Size,
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		return nil
	}
	gf := &glyphFont{font: chosen, face: face}
	faces[key] = gf
	return gf
}

type fallbackKey struct {
	r    rune
	size int // half-points, matching faceKey
}

var fallbackFaces = map[fallbackKey]font.Face{}

func runeAdvance(gf *glyphFont, r rune, st Style) (float64, bool) {
	if gf == nil || gf.face == nil {
		return 0, false
	}
	adv, ok := gf.face.GlyphAdvance(r)
	if !ok {
		// The primary font has no glyph (CJK in a Latin font, for example):
		// find one that does before falling back to an estimate.
		key := fallbackKey{r: r, size: int(math.Round(st.Size * 2))}
		facesMu.Lock()
		fallback, cached := fallbackFaces[key]
		facesMu.Unlock()
		if cached {
			if fallback == nil {
				return 0, false
			}
			adv, ok = fallback.GlyphAdvance(r)
			return float64(adv) / 64, ok
		}
		var found font.Face
		for _, f := range fonts {
			if f == gf.font {
				continue
			}
			face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: st.Size, DPI: 72, Hinting: font.HintingNone})
			if err != nil {
				continue
			}
			if _, has := face.GlyphAdvance(r); has {
				found = face
				break
			}
			_ = face.Close()
		}
		facesMu.Lock()
		fallbackFaces[key] = found
		facesMu.Unlock()
		if found == nil {
			return 0, false
		}
		adv, ok = found.GlyphAdvance(r)
		return float64(adv) / 64, ok
	}
	return float64(adv) / 64, true
}

func normalizeFamily(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func familyOrder(list string) []string {
	var out []string
	for _, part := range strings.Split(list, ",") {
		part = strings.Trim(strings.TrimSpace(part), `"'`)
		if part != "" && part != "sans-serif" && part != "serif" && part != "monospace" {
			out = append(out, normalizeFamily(part))
		}
	}
	out = append(out, "trebuchet ms", "verdana", "arial", "dejavu sans", "noto sans cjk sc", "pingfang sc", "microsoft yahei")
	return out
}

func nameMatches(f *opentype.Font, family string) bool {
	if f == nil || family == "" {
		return false
	}
	name, err := f.Name(nil, sfnt.NameIDFamily)
	if err != nil {
		return false
	}
	name = normalizeFamily(name)
	family = normalizeFamily(family)
	if name == family {
		return true
	}
	// sfnt often reports a style suffix ("Noto Sans CJK SC Regular").
	base := strings.TrimSuffix(name, " regular")
	return base == family || strings.HasPrefix(name, family+" ")
}

type fontCandidate struct {
	family string
	paths  []string
}

var candidateFonts = []fontCandidate{
	{"trebuchet ms", []string{
		"/usr/share/fonts/truetype/msttcorefonts/trebuc.ttf",
		"/usr/local/share/fonts/trebuc.ttf",
		"C:/Windows/Fonts/trebuc.ttf",
	}},
	{"verdana", []string{
		"/usr/share/fonts/truetype/msttcorefonts/verdana.ttf",
		"/usr/local/share/fonts/verdana.ttf",
		"C:/Windows/Fonts/verdana.ttf",
	}},
	{"arial", []string{
		"/usr/share/fonts/truetype/msttcorefonts/arial.ttf",
		"/usr/local/share/fonts/arial.ttf",
		"/System/Library/Fonts/Supplemental/Arial.ttf",
		"C:/Windows/Fonts/arial.ttf",
	}},
	{"helvetica", []string{"/System/Library/Fonts/Helvetica.ttc"}},
	{"pingfang sc", []string{"/System/Library/Fonts/PingFang.ttc"}},
	{"noto sans cjk sc", []string{
		"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
	}},
	{"microsoft yahei", []string{
		"C:/Windows/Fonts/msyh.ttc",
		"C:/Windows/Fonts/msyh.ttf",
	}},
	{"dejavu sans", []string{
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
		"/usr/share/fonts/dejavu/DejaVuSans.ttf",
	}},
}

func loadFonts() {
	fontOnce.Do(func() {
		// 布局类测试要可复现的宽度：CI runner 与开发机的字体集不同，
		// 同一张图会量出不同宽度（「连线不压标签」这类断言因此时红时绿）。
		// 设 COFELLOW_TEXT_METRICS=estimator 可强制只用内置估算器，
		// 让测试不再取决于宿主机装了哪些字体。
		if os.Getenv("COFELLOW_TEXT_METRICS") == "estimator" {
			return
		}
		seen := map[string]bool{}
		add := func(data []byte) {
			col, err := opentype.ParseCollection(data)
			if err != nil {
				return
			}
			n := col.NumFonts()
			for i := 0; i < n; i++ {
				f, err := col.Font(i)
				if err != nil {
					continue
				}
				key := fontKey(f)
				if seen[key] {
					continue
				}
				seen[key] = true
				fonts = append(fonts, f)
			}
		}
		for _, c := range candidateFonts {
			for _, p := range c.paths {
				if data, err := os.ReadFile(p); err == nil {
					add(data)
				}
			}
		}
		for _, dir := range fontDirs() {
			_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				if len(fonts) >= 12 {
					return filepath.SkipAll
				}
				ext := strings.ToLower(filepath.Ext(path))
				if ext != ".ttf" && ext != ".ttc" && ext != ".otf" && ext != ".otc" {
					return nil
				}
				base := strings.ToLower(filepath.Base(path))
				if !wantedFont(base) {
					return nil
				}
				if data, err := os.ReadFile(path); err == nil {
					add(data)
				}
				return nil
			})
		}
		// Last resort: Go's built-in font, so Latin labels still measure
		// without any system fonts on a bare container.
		if len(fonts) == 0 {
			add(goregular.TTF)
		}
	})
}

func fontKey(f *opentype.Font) string {
	name, _ := f.Name(nil, sfnt.NameIDFull)
	return name
}

func wantedFont(base string) bool {
	for _, want := range []string{
		"trebuc", "verdana", "arial", "helvetica", "dejavusans",
		"notosanscjk", "notosans", "msyh", "simhei", "pingfang", "segoeui",
	} {
		if strings.Contains(base, want) {
			return true
		}
	}
	return false
}

func fontDirs() []string {
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, ".local", "share", "fonts"),
			filepath.Join(home, ".fonts"),
			filepath.Join(home, "Library", "Fonts"),
		)
	}
	switch runtime.GOOS {
	case "windows":
		dirs = append(dirs, `C:\Windows\Fonts`)
	case "darwin":
		dirs = append(dirs, "/System/Library/Fonts", "/Library/Fonts")
	default:
		dirs = append(dirs,
			"/usr/share/fonts",
			"/usr/local/share/fonts",
			"/usr/share/fonts/truetype",
			"/usr/share/fonts/opentype",
		)
	}
	var out []string
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			out = append(out, d)
		}
	}
	return out
}
