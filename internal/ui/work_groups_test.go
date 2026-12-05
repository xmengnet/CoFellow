package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 过程分组的回归测试：分组边界、统计口径与单条标题是最容易写错的三处。

func workTestTool(name, input string, state types.ToolState) MessagePart {
	return MessagePart{
		Kind: PartTool,
		Tool: &ToolDisplayItem{ToolName: name, Input: input, State: state},
	}
}

func workTestReasoning(text string) MessagePart {
	return MessagePart{Kind: PartReasoning, Text: text}
}

func workTestText(text string) MessagePart {
	return MessagePart{Kind: PartText, Text: text}
}

func TestToolWorkCategory(t *testing.T) {
	cases := []struct {
		name string
		want WorkCategory
	}{
		{"Read", WorkCategoryExplore},
		{"read_file", WorkCategoryExplore},
		{"WebSearch", WorkCategoryExplore},
		{"web_fetch", WorkCategoryExplore},
		{"Bash", WorkCategoryRun},
		{"node-repl", WorkCategoryRun},
		{"Edit", WorkCategoryChange},
		{"apply_patch", WorkCategoryChange},
		{"TodoWrite", WorkCategorySession},
		{"Agent", ""},
		{"Task", ""},
		{"EnterPlanMode", ""},
		{"ExitPlanMode", ""},
		{"AskUserQuestion", ""},
		{"mcp__custom__thing", ""},
	}
	for _, tc := range cases {
		if got := toolWorkCategory(tc.name); got != tc.want {
			t.Errorf("toolWorkCategory(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestGroupWorkParts_MergesConsecutiveWork(t *testing.T) {
	parts := []MessagePart{
		workTestReasoning("想"),
		workTestTool("Read", `{"file_path":"/a/b.ts"}`, types.ToolStateCompleted),
		workTestTool("Bash", `{"command":"ls"}`, types.ToolStateCompleted),
	}
	items := groupWorkParts(parts)
	if len(items) != 1 || !items[0].Group {
		t.Fatalf("expected one group, got %+v", items)
	}
	if len(items[0].Entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(items[0].Entries))
	}
}

func TestGroupWorkParts_TextIsBoundary(t *testing.T) {
	parts := []MessagePart{
		workTestTool("Read", `{"file_path":"/a"}`, types.ToolStateCompleted),
		workTestTool("Grep", `{"pattern":"x"}`, types.ToolStateCompleted),
		workTestText("中间旁白"),
		workTestTool("Bash", `{"command":"ls"}`, types.ToolStateCompleted),
		workTestTool("Bash", `{"command":"pwd"}`, types.ToolStateCompleted),
	}
	items := groupWorkParts(parts)
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}
	if !items[0].Group || items[1].Group || !items[2].Group {
		t.Fatalf("expected group/single/group, got %+v", items)
	}
}

func TestGroupWorkParts_SubagentIsBoundary(t *testing.T) {
	parts := []MessagePart{
		workTestTool("Read", `{"file_path":"/a"}`, types.ToolStateCompleted),
		workTestTool("Agent", `{"description":"排查"}`, types.ToolStateRunning),
		workTestTool("Bash", `{"command":"ls"}`, types.ToolStateCompleted),
	}
	items := groupWorkParts(parts)
	if len(items) != 3 {
		t.Fatalf("expected 3 singles, got %d", len(items))
	}
	for _, item := range items {
		if item.Group {
			t.Fatalf("subagent must not be merged into a group: %+v", item)
		}
	}
}

func TestGroupWorkParts_SingleMergeableDegrades(t *testing.T) {
	parts := []MessagePart{
		workTestText("旁白"),
		workTestTool("Read", `{"file_path":"/a"}`, types.ToolStateCompleted),
		workTestText("答案"),
	}
	items := groupWorkParts(parts)
	if len(items) != 3 {
		t.Fatalf("expected 3 singles, got %d", len(items))
	}
	for _, item := range items {
		if item.Group {
			t.Fatalf("single mergeable item must degrade to single: %+v", item)
		}
	}
}

func TestGroupWorkParts_KeyUsesIndex(t *testing.T) {
	before := groupWorkParts([]MessagePart{
		workTestReasoning("想"),
		workTestTool("Read", `{"file_path":"/a"}`, types.ToolStateCompleted),
	})
	after := groupWorkParts([]MessagePart{
		workTestReasoning("想得更久了"),
		workTestTool("Read", `{"file_path":"/a"}`, types.ToolStateCompleted),
	})
	if before[0].Key != after[0].Key {
		t.Fatalf("group key must be stable across streaming text: %d != %d", before[0].Key, after[0].Key)
	}
}

func TestFormatWorkGroupStatistics(t *testing.T) {
	entries := groupWorkParts([]MessagePart{
		workTestTool("Read", `{"file_path":"/a"}`, types.ToolStateCompleted),
		workTestTool("Bash", `{"command":"ls"}`, types.ToolStateCompleted),
		workTestTool("Edit", `{"file_path":"/b"}`, types.ToolStateCompleted),
		workTestTool("Edit", `{"file_path":"/b"}`, types.ToolStateCompleted),
	})[0].Entries
	if got := formatWorkGroupStatistics(entries); got != "已探索 1 项，已执行 1 命令，已修改 1 个文件" {
		t.Fatalf("unexpected statistics: %q", got)
	}
}

func TestFormatWorkGroupStatistics_ReasoningOnly(t *testing.T) {
	entries := groupWorkParts([]MessagePart{
		workTestReasoning("想"),
		workTestReasoning("再想"),
	})[0].Entries
	if got := formatWorkGroupStatistics(entries); got != "思考" {
		t.Fatalf("unexpected statistics: %q", got)
	}
}

func TestFormatWorkGroupStatistics_SessionCountsAsRun(t *testing.T) {
	entries := groupWorkParts([]MessagePart{
		workTestTool("TodoWrite", `{}`, types.ToolStateCompleted),
		workTestTool("Bash", `{"command":"ls"}`, types.ToolStateCompleted),
	})[0].Entries
	if got := formatWorkGroupStatistics(entries); got != "已执行 2 命令" {
		t.Fatalf("unexpected statistics: %q", got)
	}
}

func TestWorkGroupIconCategory(t *testing.T) {
	entries := groupWorkParts([]MessagePart{
		workTestTool("Read", `{"file_path":"/a"}`, types.ToolStateCompleted),
		workTestTool("Bash", `{"command":"ls"}`, types.ToolStateCompleted),
		workTestTool("Edit", `{"file_path":"/b"}`, types.ToolStateCompleted),
	})[0].Entries
	if got := workGroupIconCategory(entries); got != WorkCategoryChange {
		t.Fatalf("expected change icon, got %q", got)
	}
}

func TestToolSummaryTitle(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"Bash", `{"command":"ls -la","description":"列出目录"}`, "列出目录"},
		{"Bash", `{"command":"ls -la\npwd"}`, "ls -la"},
		{"Read", `{"file_path":"/home/a/b.ts"}`, "b.ts"},
		{"Grep", `{"pattern":"TODO"}`, "TODO"},
		{"mcp__custom__thing", `{}`, "mcp__custom__thing"},
	}
	for _, tc := range cases {
		tool := &ToolDisplayItem{ToolName: tc.name, Input: tc.input}
		if got := toolSummaryTitle(tool); got != tc.want {
			t.Errorf("toolSummaryTitle(%q, %q) = %q, want %q", tc.name, tc.input, got, tc.want)
		}
	}
}

func TestToolActionLabel(t *testing.T) {
	cases := []struct {
		name  string
		state types.ToolState
		want  string
	}{
		{"Bash", types.ToolStateRunning, "执行中"},
		{"Bash", types.ToolStateError, "执行失败"},
		{"Read", types.ToolStateCompleted, "已探索"},
		{"Edit", types.ToolStateCompleted, "已修改"},
		{"Bash", types.ToolStateCompleted, "已执行"},
	}
	for _, tc := range cases {
		tool := &ToolDisplayItem{ToolName: tc.name, State: tc.state}
		if got := toolActionLabel(tool); got != tc.want {
			t.Errorf("toolActionLabel(%q, %q) = %q, want %q", tc.name, tc.state, got, tc.want)
		}
	}
}
