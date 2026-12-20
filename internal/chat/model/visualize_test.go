package model

import (
	"strings"
	"testing"
)

func TestProjectVisualizeReferencesJSON(t *testing.T) {
	text := "before\n::visualize{\"path\":\"/tmp/chart.html\",\"title\":\"Chart\",\"mode\":\"wide\"}\nafter"
	parts := ProjectVisualizeReferences(text, true)
	if len(parts) != 3 {
		t.Fatalf("parts = %#v", parts)
	}
	if parts[0].Kind != VisualizeText || !strings.Contains(parts[0].Text, "before") {
		t.Fatalf("first part = %#v", parts[0])
	}
	if parts[1].Kind != VisualizeUI {
		t.Fatalf("second part = %#v", parts[1])
	}
	if parts[1].Ref.Path != "/tmp/chart.html" || parts[1].Ref.Title != "Chart" || parts[1].Ref.Mode != "wide" {
		t.Fatalf("ref = %#v", parts[1].Ref)
	}
	if parts[2].Kind != VisualizeText || !strings.Contains(parts[2].Text, "after") {
		t.Fatalf("third part = %#v", parts[2])
	}
}

func TestProjectVisualizeReferencesKeyValue(t *testing.T) {
	text := `::visualize{path="/tmp/chart.html" title="Chart"}`
	parts := ProjectVisualizeReferences(text, true)
	if len(parts) != 1 || parts[0].Kind != VisualizeUI {
		t.Fatalf("parts = %#v", parts)
	}
	if parts[0].Ref.Path != "/tmp/chart.html" || parts[0].Ref.Title != "Chart" {
		t.Fatalf("ref = %#v", parts[0].Ref)
	}
}

func TestProjectVisualizeReferencesUnicode(t *testing.T) {
	text := "\uE200visualize\uE202{\"path\":\"/tmp/chart.html\"}\uE201"
	parts := ProjectVisualizeReferences(text, true)
	if len(parts) != 1 || parts[0].Kind != VisualizeUI {
		t.Fatalf("parts = %#v", parts)
	}
	if parts[0].Ref.Path != "/tmp/chart.html" {
		t.Fatalf("ref = %#v", parts[0].Ref)
	}
}

func TestProjectVisualizeReferencesSkipsCode(t *testing.T) {
	fenced := "```\n::visualize{\"path\":\"/tmp/chart.html\"}\n```"
	parts := ProjectVisualizeReferences(fenced, true)
	for _, p := range parts {
		if p.Kind == VisualizeUI {
			t.Fatalf("fenced code must not produce UI: %#v", parts)
		}
	}
	inline := "`::visualize{\"path\":\"/tmp/chart.html\"}`"
	parts = ProjectVisualizeReferences(inline, true)
	for _, p := range parts {
		if p.Kind == VisualizeUI {
			t.Fatalf("inline code must not produce UI: %#v", parts)
		}
	}
}

func TestProjectVisualizeReferencesStreaming(t *testing.T) {
	text := "before ::visualize{\"path\":\"/tmp/chart.html\"} after"
	parts := ProjectVisualizeReferences(text, false)
	foundPending := false
	for _, p := range parts {
		if p.Kind == VisualizeUI {
			t.Fatalf("streaming must not mount UI: %#v", parts)
		}
		if p.Kind == VisualizePending {
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatalf("streaming must produce pending: %#v", parts)
	}

	// 未闭合前缀：尾部必须藏起来，不能把 `::visu` 当正文闪出来。
	parts = ProjectVisualizeReferences("hello ::visu", false)
	for _, p := range parts {
		if p.Kind == VisualizeText && strings.Contains(p.Text, "::visu") {
			t.Fatalf("unclosed prefix leaked into text: %#v", parts)
		}
	}
}

func TestProjectVisualizeReferencesProseNotDirective(t *testing.T) {
	// 正文里提到 ::visualize 但没有 { 时，不能当成未完成指令把后文藏起来。
	text := "use ::visualize to render a chart"
	parts := ProjectVisualizeReferences(text, true)
	if len(parts) != 1 || parts[0].Kind != VisualizeText || parts[0].Text != text {
		t.Fatalf("prose must stay text: %#v", parts)
	}
}

func TestProjectVisualizeReferencesInvalid(t *testing.T) {
	cases := []string{
		`::visualize{"path":"relative/chart.html"}`,
		`::visualize{"path":"/tmp/../chart.html"}`,
		`::visualize{"path":"/tmp/Chart.html"}`,
		`::visualize{"path":"/tmp/chart.txt"}`,
		`::visualize{"path":"/tmp/chart.html","mode":"full"}`,
		`::visualize{"path":"/tmp/chart.html","unknown":1}`,
		`::visualize{path="/tmp/chart.html" unknown=1}`,
	}
	for _, text := range cases {
		parts := ProjectVisualizeReferences(text, true)
		if len(parts) != 1 || parts[0].Kind != VisualizeInvalid {
			t.Errorf("%s: parts = %#v", text, parts)
		}
	}
}

func TestCollectVisualizeSourcePaths(t *testing.T) {
	text := `::visualize{"path":"/tmp/a.html"}` + "\n" +
		`::visualize{"path":"/tmp/a.html"}` + "\n" +
		`::visualize{"path":"C:\\work\\b.html"}`
	paths := CollectVisualizeSourcePaths(text)
	if len(paths) != 2 {
		t.Fatalf("paths = %#v", paths)
	}
	if !MatchesVisualizeSourcePath(`C:/work/b.html`, paths) {
		t.Fatalf("windows path must match: %#v", paths)
	}
	if MatchesVisualizeSourcePath("/tmp/c.html", paths) {
		t.Fatalf("unexpected match: %#v", paths)
	}
}
