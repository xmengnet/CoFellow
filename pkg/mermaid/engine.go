package mermaid

import (
	"fmt"

	"liyp.cc/cofellow/pkg/mermaid/classdiagram"
	"liyp.cc/cofellow/pkg/mermaid/erdiagram"
	"liyp.cc/cofellow/pkg/mermaid/flow"
	"liyp.cc/cofellow/pkg/mermaid/gantt"
	"liyp.cc/cofellow/pkg/mermaid/gitgraph"
	"liyp.cc/cofellow/pkg/mermaid/pie"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/sequence"
	"liyp.cc/cofellow/pkg/mermaid/statediagram"
)

// renderNew is the self-ported engine: Mermaid 12.4.1 parsers and renderers,
// dagre-d3-es layout, our own SVG builder.
func renderNew(body, title string, opt ThemeOptions) (string, error) {
	th := themeFromOptions(opt)
	switch DetectKind(body) {
	case KindSequence:
		d, err := sequence.Parse(body)
		if err != nil {
			return "", err
		}
		if title != "" {
			d.Title = title
		}
		return sequence.Render(d, th)
	case KindClass:
		d, err := classdiagram.Parse(body)
		if err != nil {
			return "", err
		}
		if title != "" {
			d.Title = title
		}
		return classdiagram.Render(d, th)
	case KindState:
		d, err := statediagram.Parse(body)
		if err != nil {
			return "", err
		}
		if title != "" {
			d.Title = title
		}
		return statediagram.Render(d, th)
	case KindER:
		d, err := erdiagram.Parse(body)
		if err != nil {
			return "", err
		}
		if title != "" {
			d.Title = title
		}
		return erdiagram.Render(d, th)
	case KindPie:
		d, err := pie.Parse(body)
		if err != nil {
			return "", err
		}
		if title != "" {
			d.Title = title
		}
		return pie.Render(d, th)
	case KindGantt:
		d, err := gantt.Parse(body)
		if err != nil {
			return "", err
		}
		if title != "" {
			d.Title = title
		}
		return gantt.Render(d, th)
	case KindGitGraph:
		d, err := gitgraph.Parse(body)
		if err != nil {
			return "", err
		}
		if title != "" {
			d.Title = title
		}
		return gitgraph.Render(d, th)
	}
	if name, ok := unsupportedChartName(body); ok {
		return "", fmt.Errorf("%w: %s", ErrUnsupportedChartType, name)
	}
	d, err := flow.Parse(body)
	if err != nil {
		return "", err
	}
	d.Title = title
	return flow.Render(d, th)
}

// themeFromOptions maps the public palette onto the renderer's theme.
func themeFromOptions(opt ThemeOptions) render.Theme {
	th := render.DefaultTheme(opt.Dark)
	if opt.FontSize > 0 {
		th.FontSize = opt.FontSize
	}
	if opt.FontFamily != "" {
		th.FontFamily = opt.FontFamily
	}
	if opt.NodeFill != "" {
		th.NodeFill = opt.NodeFill
	}
	if opt.NodeStroke != "" {
		th.NodeStroke = opt.NodeStroke
	}
	if opt.TextFill != "" {
		th.NodeText = opt.TextFill
		th.LineText = opt.TextFill
	}
	if opt.LineStroke != "" {
		th.LineStroke = opt.LineStroke
	}
	if opt.LineTextFill != "" {
		th.LineText = opt.LineTextFill
	}
	if opt.LineTextBg != "" {
		th.LineLabelBg = opt.LineTextBg
	}
	if len(opt.Palette) > 0 {
		th.Palette = opt.Palette
	}
	if opt.Dark {
		th.ClusterFill = "#11161d"
		th.ClusterStroke = "#30363d"
		th.ClusterText = "#8b949e"
	} else {
		th.ClusterFill = "#f6f8fa"
		th.ClusterStroke = "#d0d7de"
		th.ClusterText = "#57606a"
	}
	return th
}
