package adapter

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/acp"
)

// TestToolSpecs_CoverBuiltinTools 守住「新增内置工具必须登记呈现规格」。
//
// 未登记的工具会退化成 other + 工具名：图标、分类、标题全都不对，
// 但功能仍可用——所以这类遗漏只能靠测试发现。
func TestToolSpecs_CoverBuiltinTools(t *testing.T) {
	// 与 internal/agent/runtime.go 的工具注册点保持同步。
	names := []string{
		"read", "write", "edit", "diff", "bash", "glob", "grep",
		"TodoWrite", "TodoRead", "ReadSession",
		"web_fetch", "WebSearch", "browser", "browser_act", "ToolSearch",
		"kb_search", "kb_read", "kb_list", "kb_manage",
		"EnterPlanMode", "ExitPlanMode", "AskUserQuestion",
		"Agent", "SendMessage", "TaskOutput", "TaskStop", "Skill",
	}
	for _, name := range names {
		if _, ok := toolSpecs[name]; !ok {
			t.Errorf("工具 %q 没有登记 ACP 呈现规格（kind/title）", name)
		}
	}
}

func TestSpecFor_Titles(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"read", `{"file_path":"/home/u/proj/main.go"}`, "读取 proj/main.go"},
		{"write", `{"file_path":"/home/u/proj/a.go"}`, "写入 proj/a.go"},
		{"edit", `{"file_path":"/home/u/proj/a.go"}`, "编辑 proj/a.go"},
		{"bash", `{"command":"go test ./...\nsecond line"}`, "执行 go test ./..."},
		{"bash", `{}`, "执行命令"},
		{"glob", `{"pattern":"**/*.go"}`, "查找文件 **/*.go"},
		{"grep", `{"pattern":"TODO"}`, "搜索 TODO"},
		{"web_fetch", `{"url":"https://example.com/a"}`, "抓取 https://example.com/a"},
		{"WebSearch", `{"query":"acp protocol"}`, "搜索网页 acp protocol"},
		{"Agent", `{"description":"调研 ACP"}`, "子代理 调研 ACP"},
		{"Skill", `{"name":"pdf"}`, "调用技能 pdf"},
		{"TodoWrite", `{}`, "更新待办"},
	}
	for _, c := range cases {
		got := specFor(c.name).title(parseInput(c.input))
		if got != c.want {
			t.Errorf("%s(%s) 标题 = %q，期望 %q", c.name, c.input, got, c.want)
		}
	}
}

func TestSpecFor_LongCommandTruncated(t *testing.T) {
	long := strings.Repeat("x", 200)
	got := specFor("bash").title(map[string]any{"command": long})
	if len([]rune(got)) > 70 {
		t.Fatalf("标题未截断：%d 字符", len([]rune(got)))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("截断后应带省略号：%q", got)
	}
}

func TestSpecFor_MCPFallback(t *testing.T) {
	spec := specFor("mcp__filesystem__read_file")
	if spec.kind != acp.ToolKindOther {
		t.Fatalf("MCP 工具 kind = %q，期望 other", spec.kind)
	}
	if got := spec.title(nil); got != "filesystem: read_file" {
		t.Fatalf("MCP 标题 = %q", got)
	}
}

func TestSpecFor_UnknownToolFallsBackToName(t *testing.T) {
	spec := specFor("some_new_tool")
	if spec.kind != acp.ToolKindOther {
		t.Fatalf("未知工具 kind = %q", spec.kind)
	}
	if got := spec.title(nil); got != "some_new_tool" {
		t.Fatalf("未知工具标题 = %q", got)
	}
}

func TestSpecFor_Locations(t *testing.T) {
	locs := specFor("read").locs(map[string]any{"file_path": "/p/a.go"})
	if len(locs) != 1 || locs[0].Path != "/p/a.go" {
		t.Fatalf("read 的 locations = %+v", locs)
	}
	if spec := specFor("bash"); spec.locs != nil {
		if locs := spec.locs(map[string]any{"command": "ls"}); locs != nil {
			t.Fatalf("bash 不应有 locations：%+v", locs)
		}
	}
	if locs := specFor("grep").locs(map[string]any{"path": "/p/src"}); len(locs) != 1 || locs[0].Path != "/p/src" {
		t.Fatalf("grep 的 locations = %+v", locs)
	}
}

func TestRawOrNil(t *testing.T) {
	if got := rawOrNil(""); got != nil {
		t.Fatalf("空入参应为 nil，实际 %s", got)
	}
	if got := rawOrNil(`{"a":1}`); string(got) != `{"a":1}` {
		t.Fatalf("合法 JSON 应原样保留：%s", got)
	}
	got := rawOrNil("not json")
	var m map[string]string
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatalf("非法 JSON 应被包成合法对象：%v（%s）", err, got)
	}
	if m["_raw"] != "not json" {
		t.Fatalf("兜底对象内容错误：%v", m)
	}
}

func TestTruncateBytes_KeepsUTF8(t *testing.T) {
	// 每个汉字 3 字节：截断点落在字符中间时必须回退，不能产出非法 UTF-8。
	s := strings.Repeat("汉", 10)
	got := truncateBytes(s, 10)
	if !utf8.ValidString(got) {
		t.Fatalf("截断后不是合法 UTF-8：%q", got)
	}
	if !strings.Contains(got, "已截断") {
		t.Fatalf("截断后应带提示：%q", got)
	}
}

func TestShortPath(t *testing.T) {
	cases := map[string]string{
		"/home/u/proj/main.go": "proj/main.go",
		"main.go":              "main.go",
		"":                     "",
	}
	for in, want := range cases {
		if got := shortPath(in); got != want {
			t.Errorf("shortPath(%q) = %q，期望 %q", in, got, want)
		}
	}
}
