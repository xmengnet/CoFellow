// Package mermaid renders Mermaid diagrams to SVG in pure Go.
//
// The engine is a self-contained port of Mermaid 12.4.1 and dagre-d3-es
// 7.0.14, not a wrapper around a third-party renderer:
//
//   - graph/ and dagre/ port graphlib and dagre's layered layout,
//   - flow/ ports the flowchart parser and renderer (all standard shapes,
//     subgraphs, classDef/linkStyle, multi-edges and chains),
//   - sequence/, classdiagram/, statediagram/, erdiagram/, pie/ and gantt/
//     port the other diagram families,
//   - diagram/ is the shared layout model, render/ the SVG builder and text/
//     the label measurement (system fonts with an estimator fallback).
//
// Output targets the classic Mermaid look with SVG labels (htmlLabels off),
// so it stays inside what MyGo's SVG renderer can paint: paths, rects,
// circles, polygons, text and groups. Unsupported diagram types return
// ErrUnsupportedChartType so callers can fall back to a code block.
package mermaid
