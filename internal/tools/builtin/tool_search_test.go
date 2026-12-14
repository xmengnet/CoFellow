package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// stubDeferrableTool 是最小的按需工具实现，用于构造检索目录。
type stubDeferrableTool struct {
	meta tools.ToolMetadata
}

func (t stubDeferrableTool) Metadata() tools.ToolMetadata { return t.meta }
func (t stubDeferrableTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "", nil
}

func deferrableCatalogFixture() *tools.Registry {
	reg := tools.NewRegistry()
	entries := []tools.ToolMetadata{
		{Name: "pdf__open_document", Description: "Open a PDF in the viewer panel", Deferrable: true},
		{Name: "pdf__read_document", Description: "Read PDF page text", Deferrable: true},
		{Name: "spreadsheets__read_sheet", Description: "Read a spreadsheet cell range", Deferrable: true},
		{Name: "documents__create_doc", Description: "Create a document from markdown", Deferrable: true},
		// 常驻工具：不能出现在检索结果里。
		{Name: "read", Description: "Read a file from disk"},
		{Name: "bash", Description: "Run a shell command"},
	}
	for _, meta := range entries {
		_ = reg.Register(stubDeferrableTool{meta: meta})
	}
	return reg
}

// TestToolSearchSelectReturnsExactSchema select:<name> 精确取回，不做模糊兜底。
func TestToolSearchSelectReturnsExactSchema(t *testing.T) {
	tool := &ToolSearchTool{Registry: deferrableCatalogFixture()}
	out, err := tool.Execute(t.Context(), []byte(`{"query":"select:pdf__read_document"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out, "pdf__read_document") {
		t.Fatalf("select must return the named tool: %s", out)
	}
	// schema 必须一起返回：只回名字对模型没有意义。
	if !strings.Contains(out, `"parameters"`) {
		t.Fatalf("select must include the parameters schema: %s", out)
	}
	// 提升标记是执行循环解析提升信息的唯一来源。
	if names := ParsePromotedToolNames(out); len(names) != 1 || names[0] != "pdf__read_document" {
		t.Fatalf("promoted marker mismatch: %v (%s)", names, out)
	}
}

// TestToolSearchSelectMultiple 逗号分隔的多名选择；不存在的名字被忽略。
func TestToolSearchSelectMultiple(t *testing.T) {
	tool := &ToolSearchTool{Registry: deferrableCatalogFixture()}
	out, err := tool.Execute(t.Context(), []byte(`{"query":"select:pdf__open_document, spreadsheets__read_sheet, nope"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	names := ParsePromotedToolNames(out)
	if len(names) != 2 {
		t.Fatalf("expected 2 promoted tools, got %v", names)
	}
}

// TestToolSearchKeywordRanking 关键词检索按名称分词优先排序，且不返回常驻工具。
func TestToolSearchKeywordRanking(t *testing.T) {
	tool := &ToolSearchTool{Registry: deferrableCatalogFixture()}
	out, err := tool.Execute(t.Context(), []byte(`{"query":"pdf document"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	names := ParsePromotedToolNames(out)
	if len(names) == 0 {
		t.Fatalf("expected keyword hits, got none: %s", out)
	}
	// pdf 前缀的两个工具必须排在 documents__create_doc 之前（名称命中权重更高）。
	if names[0] != "pdf__open_document" && names[0] != "pdf__read_document" {
		t.Fatalf("expected a pdf tool first, got %v", names)
	}
	for _, name := range names {
		if name == "read" || name == "bash" {
			t.Fatalf("resident tool %q must never be returned by ToolSearch", name)
		}
	}
}

// TestToolSearchResidentToolNotSearchable 常驻工具不可检索：
// 它们本来就在请求里，返回只会让模型多走一步。
func TestToolSearchResidentToolNotSearchable(t *testing.T) {
	tool := &ToolSearchTool{Registry: deferrableCatalogFixture()}
	out, err := tool.Execute(t.Context(), []byte(`{"query":"select:read"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if names := ParsePromotedToolNames(out); len(names) != 0 {
		t.Fatalf("resident tool must not be promoted: %v", names)
	}
	if !strings.Contains(out, "没有匹配") {
		t.Fatalf("expected an explicit no-match message: %s", out)
	}
}

// TestToolSearchNoMatch 无命中时给可执行的下一步，不返回空字符串。
func TestToolSearchNoMatch(t *testing.T) {
	tool := &ToolSearchTool{Registry: deferrableCatalogFixture()}
	out, err := tool.Execute(t.Context(), []byte(`{"query":"kubernetes helm"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if ParsePromotedToolNames(out) != nil {
		t.Fatalf("no-match must not emit a promoted marker: %s", out)
	}
	if !strings.Contains(out, "select:") {
		t.Fatalf("no-match message should teach the select syntax: %s", out)
	}
}

// TestToolSearchEmptyQuery 空查询要明确要求 query，而不是静默返回全部。
func TestToolSearchEmptyQuery(t *testing.T) {
	tool := &ToolSearchTool{Registry: deferrableCatalogFixture()}
	out, err := tool.Execute(t.Context(), []byte(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if ParsePromotedToolNames(out) != nil {
		t.Fatalf("empty query must not promote anything: %s", out)
	}
}

// TestToolSearchNilRegistry 没有注册表时不应 panic（无头测试与早期启动路径）。
func TestToolSearchNilRegistry(t *testing.T) {
	var tool ToolSearchTool
	out, err := tool.Execute(t.Context(), []byte(`{"query":"select:read"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if ParsePromotedToolNames(out) != nil {
		t.Fatalf("nil registry must not promote anything: %s", out)
	}
}

// TestToolSearchPrefersContextRegistry 检索目录必须跟随本轮注册表快照。
//
// MCP/插件工具按会话叠加在快照上，并不进基础 Registry；工具实例本身却挂在
// 基础 Registry 里。只读工具字段时，这些已经公告过的工具永远检索不到，
// 按需加载模式下的整条 MCP 调用链直接死锁。
func TestToolSearchPrefersContextRegistry(t *testing.T) {
	base := tools.NewRegistry()
	tool := &ToolSearchTool{Registry: base}
	if err := base.Register(tool); err != nil {
		t.Fatalf("register ToolSearch: %v", err)
	}
	session := base.With(stubDeferrableTool{meta: tools.ToolMetadata{
		Name:        "mcp__mygo-music__play",
		Description: "Play a track",
		Deferrable:  true,
	}})

	// 没有 ctx 快照时保持旧口径：只看工具自带注册表，会话层工具不可见。
	out, err := tool.Execute(t.Context(), []byte(`{"query":"select:mcp__mygo-music__play"}`))
	if err != nil {
		t.Fatalf("execute without ctx registry: %v", err)
	}
	if names := ParsePromotedToolNames(out); len(names) != 0 {
		t.Fatalf("base registry must not see session tools: %v (%s)", names, out)
	}

	// 执行循环的路径：ctx 里带着本轮快照，必须能取回会话层工具。
	ctx := tools.ContextWithRegistry(t.Context(), session)
	out, err = tool.Execute(ctx, []byte(`{"query":"select:mcp__mygo-music__play"}`))
	if err != nil {
		t.Fatalf("execute with ctx registry: %v", err)
	}
	names := ParsePromotedToolNames(out)
	if len(names) != 1 || names[0] != "mcp__mygo-music__play" {
		t.Fatalf("ctx registry must expose session tools: %v (%s)", names, out)
	}
}

// TestToolSearchMetadataIsResident ToolSearch 自己必须是常驻工具：
// 它若被延迟加载，模型永远无法取回任何 schema。
func TestToolSearchMetadataIsResident(t *testing.T) {
	meta := (&ToolSearchTool{}).Metadata()
	if meta.Name != ToolSearchToolName {
		t.Fatalf("tool name = %q, want %q", meta.Name, ToolSearchToolName)
	}
	if meta.Deferrable {
		t.Fatal("ToolSearch must stay resident (Deferrable=false)")
	}
	if !meta.ReadOnly {
		t.Fatal("ToolSearch only reads the registry, it must be read-only")
	}
}

// TestParsePromotedToolNamesMalformed 标记缺失或格式错误时返回 nil（fail-closed）。
func TestParsePromotedToolNamesMalformed(t *testing.T) {
	cases := []string{
		"",
		"no marker here",
		ToolSearchPromotedMarkerPrefix,
		ToolSearchPromotedMarkerPrefix + "a,b",
		ToolSearchPromotedMarkerSuffix + "trailing",
	}
	for _, input := range cases {
		if names := ParsePromotedToolNames(input); names != nil {
			t.Errorf("malformed output %q parsed as %v", input, names)
		}
	}
}

// TestToolSearchMaxResults 截断到 max_results，且默认是 5。
func TestToolSearchMaxResults(t *testing.T) {
	tool := &ToolSearchTool{Registry: deferrableCatalogFixture()}
	out, err := tool.Execute(t.Context(), []byte(`{"query":"document","max_results":1}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if names := ParsePromotedToolNames(out); len(names) != 1 {
		t.Fatalf("max_results=1 must cap the result, got %v", names)
	}
}
