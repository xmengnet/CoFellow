package mermaid

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func renderAndParse(t *testing.T, src string, want ...string) string {
	t.Helper()
	svg, err := Render(src, DefaultThemeOptions(false))
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	for _, w := range want {
		if !strings.Contains(svg, w) {
			t.Errorf("SVG missing %q\ngot: %s", w, svg)
		}
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("MyGo ParseSVG failed: %v", err)
	}
	return svg
}

func TestDetectKind(t *testing.T) {
	cases := []struct {
		src  string
		want Kind
	}{
		{"graph TD\n A-->B", KindFlowchart},
		{"flowchart LR\n A-->B", KindFlowchart},
		{"sequenceDiagram\n A->>B: hi", KindSequence},
		{"classDiagram\n class A", KindClass},
		{"stateDiagram-v2\n [*] --> A", KindState},
		{"stateDiagram\n [*] --> A", KindState},
		{"erDiagram\n A ||--o{ B : has", KindER},
		{"pie\n \"a\" : 1", KindPie},
		{"gantt\n title x", KindGantt},
		{"---\ntitle: 标题\n---\nsequenceDiagram\n A->>B: hi", KindSequence},
		{"A --> B", KindFlowchart}, // 省略声明时保持历史行为
	}
	for _, tc := range cases {
		if got := DetectKind(tc.src); got != tc.want {
			t.Errorf("DetectKind(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}

func TestParseMultiNodeGroups(t *testing.T) {
	g, err := Parse("graph TD\n A & B --> C & D\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 4 {
		t.Fatalf("expected 4 nodes, got %d", len(g.Nodes))
	}
	if len(g.Edges) != 4 {
		t.Fatalf("expected 4 edges (A/B -> C/D), got %d", len(g.Edges))
	}
	seen := map[string]bool{}
	for _, e := range g.Edges {
		seen[e.From+"->"+e.To] = true
	}
	for _, want := range []string{"A->C", "A->D", "B->C", "B->D"} {
		if !seen[want] {
			t.Errorf("missing edge %s", want)
		}
	}
}

func TestParseNestedSubgraphs(t *testing.T) {
	src := `graph TD
    subgraph outer["外层"]
        A --> B
        subgraph inner["内层"]
            C --> D
        end
    end
    E --> A
`
	g, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Subgraphs) != 2 {
		t.Fatalf("expected 2 subgraphs, got %d", len(g.Subgraphs))
	}
	outer, inner := g.Subgraphs[0], g.Subgraphs[1]
	if outer.ID != "outer" || inner.ID != "inner" {
		t.Fatalf("unexpected subgraph order: %s, %s", outer.ID, inner.ID)
	}
	if inner.ParentID != "outer" || inner.Depth != 1 {
		t.Errorf("inner parent/depth = %q/%d, want outer/1", inner.ParentID, inner.Depth)
	}
	for _, id := range []string{"C", "D"} {
		if !contains(outer.NodeIDs, id) {
			t.Errorf("outer subgraph should contain nested node %s", id)
		}
	}
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

func TestParseStyleAndLinkStyle(t *testing.T) {
	src := `graph LR
    A --> B
    B --> C
    style A fill:#f9f,stroke:#333,color:#fff
    linkStyle 0 stroke:#f00,stroke-width:2px
`
	g, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if g.Nodes["A"].Class == "" {
		t.Errorf("style assignment should attach a ClassDef to A")
	}
	if cd := g.Classes[g.Nodes["A"].Class]; cd == nil || cd.Fill != "#f9f" || cd.Stroke != "#333" {
		t.Errorf("unexpected style ClassDef: %+v", cd)
	}
	if len(g.Edges) != 2 || g.Edges[0].Stroke != "#f00" || g.Edges[0].StrokeWidth != "2px" {
		t.Errorf("linkStyle not applied: %+v", g.Edges)
	}
	if g.Edges[1].Stroke != "" {
		t.Errorf("linkStyle should only touch edge 0")
	}
}

func TestRenderSequenceDiagram(t *testing.T) {
	src := `sequenceDiagram
    autonumber
    actor U as 用户
    participant S as 服务端
    U->>+S: 请求
    S-->>-U: 响应
    Note over U,S: 完成
    alt 成功
        S->>U: 200
    else 失败
        S->>U: 500
    end
    loop 心跳
        U->>S: ping
    end
`
	svg := renderAndParse(t, src, "用户", "服务端", "1. 请求", "2. 响应", "alt", "loop", "完成")
	if !strings.Contains(svg, "marker") && !strings.Contains(svg, "polygon") {
		t.Errorf("expected arrow heads in sequence SVG")
	}
}

func TestRenderSequenceImplicitParticipants(t *testing.T) {
	renderAndParse(t, "sequenceDiagram\nAlice->>Bob: Hello\nBob-->>Alice: Hi\n", "Alice", "Bob", "Hello", "Hi")
}

func TestRenderClassDiagram(t *testing.T) {
	src := `classDiagram
    direction LR
    class Shape {
        <<interface>>
        +draw() void
    }
    class Animal {
        +String name
        +eat() void
    }
    Shape <|.. Animal : implements
    Animal *-- Leg : has
    Animal ..> Food
`
	renderAndParse(t, src, "Shape", "Animal", "«interface»", "+draw() void", "implements", "has")
}

func TestRenderStateDiagram(t *testing.T) {
	src := `stateDiagram-v2
    [*] --> Idle
    Idle --> Running : start
    state Running {
        [*] --> Preparing
        Preparing --> Executing
    }
    Running --> Done : finish
    Done --> [*]
`
	svg := renderAndParse(t, src, "Idle", "Running", "Preparing", "Executing", "start", "finish")
	if strings.Contains(svg, "Running {") {
		t.Errorf("composite state label should not keep the brace")
	}
}

func TestRenderERDiagram(t *testing.T) {
	src := `erDiagram
    CUSTOMER ||--o{ ORDER : places
    ORDER ||--|{ LINE-ITEM : contains
    CUSTOMER {
        string name
        string custNumber PK
    }
`
	renderAndParse(t, src, "CUSTOMER", "ORDER", "LINE-ITEM", "places", "contains", "custNumber", "PK")
}

func TestRenderPie(t *testing.T) {
	src := `pie showData
    title 分布
    "A" : 60
    "B" : 40
`
	svg := renderAndParse(t, src, "分布", "A", "B", "60", "40", "60.0%", "40.0%")
	if strings.Count(svg, "<path") == 0 {
		t.Errorf("expected pie slices drawn as paths")
	}
}

func TestRenderGantt(t *testing.T) {
	src := `gantt
    title 计划
    dateFormat YYYY-MM-DD
    axisFormat %m/%d
    excludes weekends
    section 开发
        设计 :done, a1, 2026-11-02, 3d
        编码 :crit, a2, after a1, 4d
        发布 :milestone, m1, 2026-11-20, 0d
`
	renderAndParse(t, src, "计划", "开发", "设计", "编码", "发布", "11/02")
}

func TestRenderFrontmatterTitle(t *testing.T) {
	src := `---
title: 架构图
---
flowchart TD
    A --> B
`
	renderAndParse(t, src, "架构图")
}

func TestRenderFlowchartNewShapesAndMarkers(t *testing.T) {
	src := `flowchart LR
    A[/平行四边形/] --> B[\反平行四边形\]
    C[/梯形\] --> D[\反梯形/]
    E>不对称] --> F(((双圆)))
    F o--o G
    G x--x H
    H <--> I
`
	renderAndParse(t, src, "平行四边形", "反平行四边形", "梯形", "不对称", "双圆")
}

func TestRenderUnsupportedChartType(t *testing.T) {
	for _, src := range []string{
		"mindmap\n  root((x))",
		"journey\n  title x",
		"timeline\n  2020 : x",
		"gitGraph\n  commit",
	} {
		if _, err := Render(src, DefaultThemeOptions(false)); err == nil {
			t.Errorf("Render(%q) expected unsupported error", src)
		}
	}
}

func TestParseUnsupportedChartType(t *testing.T) {
	if _, err := Parse("mindmap\n  root((x))"); err == nil {
		t.Fatal("Parse(mindmap) should return unsupported error")
	}
}
