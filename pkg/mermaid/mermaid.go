package mermaid

// Render 将 Mermaid 流程图源码直接转换为美观的 SVG 字符串
func Render(src string, theme ThemeOptions) (string, error) {
	g, err := Parse(src)
	if err != nil {
		return "", err
	}

	cfg := DefaultLayoutConfig()
	if theme.FontSize > 0 {
		cfg.FontSize = theme.FontSize
	}

	layout := Layout(g, cfg)
	svg := RenderSVG(layout, theme)
	return svg, nil
}
