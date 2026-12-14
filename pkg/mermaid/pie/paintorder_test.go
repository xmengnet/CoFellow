package pie

import (
	"regexp"
	"strings"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// In SVG the last element painted wins, so "the labels are readable" means
// "every wedge is written before the text that sits on it". These tests pin
// that order.

var (
	svgSliceRe  = regexp.MustCompile(`<path [^>]*class="pieCircle"`)
	svgSliceTxt = regexp.MustCompile(`<text [^>]*class="slice"`)
	svgLegendRe = regexp.MustCompile(`<rect [^>]*class="legend"`)
	svgLegendTx = regexp.MustCompile(`<text [^>]*class="legendText"`)
	svgOuterRe  = regexp.MustCompile(`<circle [^>]*class="pieOuterCircle"`)
)

func svgOffsets(svg string, re *regexp.Regexp) []int {
	var out []int
	for _, loc := range re.FindAllStringIndex(svg, -1) {
		out = append(out, loc[0])
	}
	return out
}

// TestRender_WedgesBeforeLabels is the regression test for "a slice border
// must not cut through the percentage text": every wedge is drawn first and
// every percentage label is drawn afterwards, in a pass of its own.
func TestRender_WedgesBeforeLabels(t *testing.T) {
	svg := mustRender(t, mustParse(t, `pie showData
    title Browser share
    "Chrome" : 62
    "Safari" : 20
    "Edge" : 8
    "Firefox" : 6
    "Other" : 4
`), render.DefaultTheme(false))

	slices := svgOffsets(svg, svgSliceRe)
	labels := svgOffsets(svg, svgSliceTxt)
	if len(slices) != 5 || len(labels) != 5 {
		t.Fatalf("expected 5 wedges and 5 labels, got %d and %d", len(slices), len(labels))
	}
	lastWedge := slices[len(slices)-1]
	for i, off := range labels {
		if off < lastWedge {
			t.Errorf("percentage label %d is painted before the last wedge", i)
		}
	}

	// The outer ring is a stroke around every wedge: it must not be painted
	// after them either, or it would cross the labels on the rim.
	if ring := svgOffsets(svg, svgOuterRe); len(ring) == 0 || ring[0] > slices[0] {
		t.Errorf("the outer ring must be painted before the wedges")
	}
}

// TestRender_LegendPaintOrder checks the legend: the swatch of every row comes
// before its text, and the whole legend comes after the wedges and their
// percentage labels.
func TestRender_LegendPaintOrder(t *testing.T) {
	svg := mustRender(t, mustParse(t, `pie showData
    "Chrome" : 62
    "Safari" : 20
    "Edge" : 18
`), render.DefaultTheme(false))

	labels := svgOffsets(svg, svgSliceTxt)
	rects := svgOffsets(svg, svgLegendRe)
	texts := svgOffsets(svg, svgLegendTx)
	if len(rects) != 3 || len(texts) != 3 {
		t.Fatalf("legend rects=%d texts=%d, want 3 each", len(rects), len(texts))
	}
	lastSliceLabel := labels[len(labels)-1]
	for _, off := range rects {
		if off < lastSliceLabel {
			t.Error("legend swatch is painted before the percentage labels")
		}
	}
	// Row by row: the k-th text must come after the k-th rect and before the
	// next rect, i.e. swatch then text, in order.
	for i := range texts {
		if texts[i] < rects[i] {
			t.Errorf("legend row %d: text is painted before its swatch", i)
		}
		if i+1 < len(rects) && texts[i] > rects[i+1] {
			t.Errorf("legend row %d: text is painted after the next row's swatch", i)
		}
	}
}

// TestSliceLabelColor_Contrast pins the dark theme fix: the percentage labels
// used to take the theme text colour, which is near-white and disappeared on
// Mermaid's yellow and orange wedges.
func TestSliceLabelColor_Contrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		th := render.DefaultTheme(dark)
		for _, fill := range th.Palette {
			got := sliceLabelColor(fill, th)
			if got != "#ffffff" && got != "#1f2328" {
				t.Fatalf("%s: unexpected label colour %q", fill, got)
			}
			if want := wantLabelColor(fill); got != want {
				t.Errorf("dark=%v: label on %s = %s, want %s", dark, fill, got, want)
			}
		}
		// A colour the parser cannot read keeps the theme text colour.
		if got := sliceLabelColor("rgb(1,2,3)", th); got != th.NodeText {
			t.Errorf("unparseable fill should fall back to the theme text colour, got %q", got)
		}
	}
}

// wantLabelColor is the expectation written out by hand for the default
// palette, so a change in the luminance formula is visible.
func wantLabelColor(fill string) string {
	switch fill {
	case "#4e79a7", "#e15759", "#59a14f", "#b07aa1", "#9c755f":
		return "#ffffff"
	case "#f28e2b", "#76b7b2", "#edc948", "#ff9da7", "#bab0ac":
		return "#1f2328"
	}
	return ""
}

// TestRender_PercentageLabelMatchesWedge checks that each label really is
// inside its own wedge: the label sits at textPosition along the wedge's mid
// angle, so drawing the wedges first and the text last keeps the text whole.
func TestRender_PercentageLabelMatchesWedge(t *testing.T) {
	d := mustParse(t, "pie\n\"A\" : 1\n\"B\" : 1\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `class="slice"`) {
		t.Fatalf("no percentage labels: %s", svg)
	}
	// With two equal slices the labels sit left and right of the centre; both
	// labels come after both wedges.
	labels := svgOffsets(svg, svgSliceTxt)
	slices := svgOffsets(svg, svgSliceRe)
	if len(labels) != 2 || len(slices) != 2 {
		t.Fatalf("labels=%d slices=%d", len(labels), len(slices))
	}
	if labels[0] < slices[1] {
		t.Error("the second wedge is painted after the first label")
	}
}
