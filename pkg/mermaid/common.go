package mermaid

import (
	"strings"
)

// Kind 是 Mermaid 图表类型标识。
type Kind string

const (
	KindFlowchart Kind = "flowchart"
	KindSequence  Kind = "sequenceDiagram"
	KindClass     Kind = "classDiagram"
	KindState     Kind = "stateDiagram"
	KindER        Kind = "erDiagram"
	KindPie       Kind = "pie"
	KindGantt     Kind = "gantt"
)

// DetectKind 读取源码首个有效行判定图表类型。
// 缺省（未写 graph/flowchart 声明）时按流程图处理，保持历史行为。
func DetectKind(src string) Kind {
	for _, line := range effectiveLines(src) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "sequencediagram"):
			return KindSequence
		case strings.HasPrefix(lower, "classdiagram"):
			return KindClass
		case strings.HasPrefix(lower, "statediagram"):
			return KindState
		case strings.HasPrefix(lower, "erdiagram"):
			return KindER
		case lower == "pie" || strings.HasPrefix(lower, "pie "):
			return KindPie
		case lower == "gantt" || strings.HasPrefix(lower, "gantt "):
			return KindGantt
		}
		return KindFlowchart
	}
	return KindFlowchart
}

// unsupportedChartName 识别尚未实现的图表类型，返回其声明名。
func unsupportedChartName(src string) (string, bool) {
	for _, line := range effectiveLines(src) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		for _, prefix := range []string{
			"journey", "mindmap", "timeline", "gitgraph",
			"quadrantchart", "xychart", "sankey", "block-beta",
			"packet-beta", "architecture", "architecture-beta",
			"requirementdiagram", "kanban", "treemap", "zenuml",
			"radar", "radar-beta", "usecase", "venn", "wardley",
			"ishikawa", "c4context", "c4container", "c4component",
			"c4dynamic", "c4deployment", "info",
		} {
			if lower == prefix || strings.HasPrefix(lower, prefix+" ") || strings.HasPrefix(lower, prefix+"-") {
				return strings.Fields(line)[0], true
			}
		}
		return "", false
	}
	return "", false
}

// stripFrontmatter 去除 Mermaid YAML Frontmatter 并提取 title。
func stripFrontmatter(src string) (body, title string) {
	lines := strings.Split(src, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i < len(lines) && strings.TrimSpace(lines[i]) == "---" {
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) != "---" {
			j++
		}
		if j < len(lines) {
			for _, l := range lines[i+1 : j] {
				k, v, ok := strings.Cut(l, ":")
				if ok && strings.EqualFold(strings.TrimSpace(k), "title") {
					title = strings.Trim(strings.TrimSpace(v), `"'`)
				}
			}
			i = j + 1
		}
	}
	return strings.Join(lines[i:], "\n"), title
}

// effectiveLines returns the diagram body without front matter, comments and
// %%{...}%% directives, including directives that span several lines. The
// kind detectors only look at the first line, and a multi-line init block
// must not hide the diagram header.
func effectiveLines(src string) []string {
	body, _ := stripFrontmatter(src)
	var out []string
	inDirective := false
	for _, line := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(line)
		if inDirective {
			if strings.Contains(trim, "}%%") {
				inDirective = false
			}
			continue
		}
		if strings.HasPrefix(trim, "%%{") {
			if !strings.Contains(trim, "}%%") {
				inDirective = true
			}
			continue
		}
		if strings.HasPrefix(trim, "%%") {
			continue
		}
		out = append(out, line)
	}
	return out
}
