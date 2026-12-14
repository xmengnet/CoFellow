package erdiagram

import (
	"fmt"
	"math"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/render"
)

// Crow's foot markers, ported from
// packages/mermaid/src/rendering-util/rendering-elements/markers.js
// (`only_one`, `zero_or_one`, `one_or_more`, `zero_or_more`).
//
// The numbers below are that file's marker coordinates with the marker's
// refX/refY subtracted, so they can be drawn in the marker's own frame: the
// frame's origin is the path vertex, the positive x axis runs along the path
// (the direction of travel), and 1 unit is 1 pixel because the ER relationship
// line has stroke-width 1 (markerUnits defaults to strokeWidth).
//
// Drawing the markers as plain geometry instead of <marker> elements keeps the
// result identical in every renderer. The frame convention was checked against
// the browser: with maker-end refX=39, the zeroOrMore circle (cx=9) lands 30px
// *back* along the path, and with marker-start refX=0 the onlyOne ticks land 9
// and 15px *forward*, which is exactly what Chromium paints for Mermaid's own
// <marker> definitions, so the crow's foot here sits where Mermaid puts it:
// centred on the vertex, with the half inside the entity box covered because
// nodes paint above edges.
const (
	markerTick       = 9.0  // distance of the single tick from the vertex
	markerDoubleTick = 15.0 // the second tick of "one and only one"
	markerCircleR    = 6.0
	markerCircleGap  = 21.0 // circle centre, one tick away
	markerFanTip     = 18.0 // crow's foot half span
	markerFanTick    = 24.0 // tick beyond the fan
	markerFanCircle  = 30.0 // circle beyond the fan (zero or more)
)

// drawCardinality draws the marker for card at vertex at, whose path direction
// of travel is dir (a vector, not necessarily normalized). atStart selects the
// start/end flavour, which is the mirror image of the other end.
func drawCardinality(doc *render.Doc, at, dir dagre.Point, card Cardinality, atStart bool, stroke, bg string) {
	if card == "" || card == MDParent {
		// erDb.ts emits "md_parent" for the u token, which edgeMarker.ts does
		// not know, so Mermaid draws nothing there either.
		return
	}
	len := math.Hypot(dir.X, dir.Y)
	if len == 0 {
		dir = dagre.Point{X: 1}
		len = 1
	}
	angle := math.Atan2(dir.Y/len, dir.X/len) * 180 / math.Pi
	sign := 1.0
	if !atStart {
		sign = -1
	}

	doc.Transform(fmt.Sprintf("translate(%.2f %.2f) rotate(%.2f)", at.X, at.Y, angle), func() {
		line := func(x1, y1, x2, y2 float64) {
			doc.Path("M"+render.Number(x1)+","+render.Number(y1)+
				"L"+render.Number(x2)+","+render.Number(y2),
				"none", stroke, 1, "")
		}
		fan := func() {
			// "M0,18 Q 18,0 36,18 Q 18,36 0,18" in marker space.
			doc.Path(fmt.Sprintf("M%.2f,0 Q0,%.2f %.2f,0 Q0,%.2f %.2f,0",
				-markerFanTip, -markerFanTip, markerFanTip, markerFanTip, -markerFanTip),
				"none", stroke, 1, "")
		}
		circle := func(cx float64) {
			doc.Circle(cx, 0, markerCircleR, bg, stroke, 1, "")
		}

		switch card {
		case OnlyOne:
			line(sign*markerTick, -markerTick, sign*markerTick, markerTick)
			line(sign*markerDoubleTick, -markerTick, sign*markerDoubleTick, markerTick)
		case ZeroOrOne:
			line(sign*markerTick, -markerTick, sign*markerTick, markerTick)
			circle(sign * markerCircleGap)
		case OneOrMore:
			fan()
			line(sign*markerFanTick, -markerTick, sign*markerFanTick, markerTick)
		case ZeroOrMore:
			fan()
			circle(sign * markerFanCircle)
		}
	})
}
