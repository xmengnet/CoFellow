package mermaid

// ThemeOptions configures the palette and typography of the self-ported
// renderers. Zero values fall back to the light theme defaults.
type ThemeOptions struct {
	Dark         bool
	FontSize     float64
	FontFamily   string
	NodeFill     string
	NodeStroke   string
	TextFill     string
	LineStroke   string
	LineTextFill string
	LineTextBg   string
	Palette      []string // pie/gantt/sequence category palette
}

// DefaultThemeOptions returns the neutral Mermaid palette in light or dark.
func DefaultThemeOptions(dark bool) ThemeOptions {
	if dark {
		return ThemeOptions{
			Dark:         true,
			FontSize:     13,
			FontFamily:   `-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`,
			NodeFill:     "#1f242c",
			NodeStroke:   "#4b5563",
			TextFill:     "#e6edf3",
			LineStroke:   "#9ba3af",
			LineTextFill: "#cbd5e1",
			LineTextBg:   "#161b22",
			Palette:      []string{"#4e79a7", "#f28e2b", "#e15759", "#76b7b2", "#59a14f", "#edc948", "#b07aa1", "#ff9da7", "#9c755f", "#bab0ac"},
		}
	}
	return ThemeOptions{
		Dark:         false,
		FontSize:     13,
		FontFamily:   `-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`,
		NodeFill:     "#eeeeee",
		NodeStroke:   "#999999",
		TextFill:     "#333333",
		LineStroke:   "#666666",
		LineTextFill: "#333333",
		LineTextBg:   "#ffffff",
		Palette:      []string{"#4e79a7", "#f28e2b", "#e15759", "#76b7b2", "#59a14f", "#edc948", "#b07aa1", "#ff9da7", "#9c755f", "#bab0ac"},
	}
}
