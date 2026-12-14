package text

import "testing"

func TestMeasureLatinAndCJK(t *testing.T) {
	st := Style{Size: 13}
	latin := Measure("Login", st)
	two := Measure("登录", st)
	if latin <= 0 || two <= 0 {
		t.Fatalf("widths must be positive: latin=%v cjk=%v", latin, two)
	}
	// Two CJK glyphs are about two em wide; this must not accidentally fall
	// back to the narrow Latin estimate.
	if two < 20 {
		t.Errorf("CJK width %v looks too small", two)
	}
	if latin > two*2 {
		t.Errorf("Latin width %v unexpectedly wider than %v", latin, two)
	}
}

func TestWrap(t *testing.T) {
	st := Style{Size: 13}
	lines := Wrap("a very long label that should wrap onto several lines", st, 60)
	if len(lines) < 3 {
		t.Fatalf("expected several lines, got %d (%v)", len(lines), lines)
	}
	for _, l := range lines {
		if w := Measure(l, st); w > 66 {
			t.Errorf("line %q is %v wide", l, w)
		}
	}
}

func TestWrapCJK(t *testing.T) {
	st := Style{Size: 13}
	lines := Wrap("这是一个需要换行的很长标签", st, 40)
	if len(lines) < 3 {
		t.Fatalf("CJK wrap should break between runes, got %v", lines)
	}
}

func TestMeasureCJKSizesScale(t *testing.T) {
	// The CJK fallback face is cached per rune; it must also be keyed by
	// size, otherwise every later font size reuses the first one measured.
	w10 := Measure("中文字符测试", Style{Size: 10})
	w20 := Measure("中文字符测试", Style{Size: 20})
	w40 := Measure("中文字符测试", Style{Size: 40})
	if w20 < w10*1.7 || w40 < w20*1.7 {
		t.Fatalf("CJK width does not scale with font size: 10=%v 20=%v 40=%v", w10, w20, w40)
	}
}
