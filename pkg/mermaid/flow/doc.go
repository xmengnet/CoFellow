// Package flow is a pure-Go port of Mermaid 12.4.1's flowchart family:
// the parser lives in parse.go (ported from flowDb.ts and flow.jison) and the
// renderer in render.go (ported from rendering-util's nodes/edges/shapes with
// the dagre layout engine).
//
// The pipeline is:
//
//	Parse → measure labels (text) → dagre layout (dagre package) →
//	draw clusters, edges and nodes (render.Doc)
//
// It targets the classic Mermaid look with SVG labels (htmlLabels off), so it
// only emits elements MyGo's SVG renderer supports: paths, rects, circles,
// polygons and text, with no filters or foreignObject.
package flow
