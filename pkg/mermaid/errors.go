package mermaid

import "errors"

// ErrUnsupportedChartType marks a diagram type the engine does not draw yet.
// Callers may fall back to showing the source as a code block on this error.
var ErrUnsupportedChartType = errors.New("mermaid: unsupported chart type")
