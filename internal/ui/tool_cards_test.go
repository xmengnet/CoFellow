package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/types"
)

// TestParseWebSearchOutput_ZCodeContract 钉住内置搜索输出解析：
// 头部给出 query/source，列表行拆成 title/url/snippet。
func TestParseWebSearchOutput_ZCodeContract(t *testing.T) {
	output := `Web search results for query: "Go 1.24 release notes" (via Tavily)

Links:
- [Go 1.24 is released!](https://go.dev/blog/go1.24) - The go command now supports tool directives.
- [Release Notes](https://go.dev/doc/go1.24) - Complete release notes.

REMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.`

	parsed := parseWebSearchOutput("", output)
	if parsed.Query != "Go 1.24 release notes" {
		t.Fatalf("query = %q", parsed.Query)
	}
	if parsed.Source != "Tavily" {
		t.Fatalf("source = %q", parsed.Source)
	}
	if len(parsed.Candidates) != 2 {
		t.Fatalf("candidates = %d, want 2", len(parsed.Candidates))
	}
	if parsed.Candidates[0].URL != "https://go.dev/blog/go1.24" ||
		parsed.Candidates[0].Title != "Go 1.24 is released!" {
		t.Fatalf("first candidate = %+v", parsed.Candidates[0])
	}
}

// TestParseWebSearchOutput_NoProviderNotice 空结果提示要能单独显示，
// 不把整段 fail-open 文本倒进卡片。
func TestParseWebSearchOutput_NoProviderNotice(t *testing.T) {
	output := `Web search results for query: "test"

Status: No active search provider configured.
Notice: 当前环境未配置可用的搜索服务。
Suggestion: 去设置里配置。`

	parsed := parseWebSearchOutput("", output)
	if len(parsed.Candidates) != 0 {
		t.Fatalf("candidates = %d, want 0", len(parsed.Candidates))
	}
	if parsed.Status != "No active search provider configured." ||
		!strings.Contains(parsed.Notice, "未配置") {
		t.Fatalf("parsed = %+v", parsed)
	}
}

// TestRenderWebSearchResultsCard 验证专属卡在真实 mygo 渲染树中出现
// 查询、来源标签与候选标题，而不是落到通用工具名。
func TestRenderWebSearchResultsCard(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "查一下", Done: true},
		{
			ID:   2,
			Role: types.RoleAssistant,
			Done: true,
			Tools: []*ToolDisplayItem{
				{
					ToolCallID: "search-1",
					ToolName:   "WebSearch",
					Input:      `{"query":"Go 1.24"}`,
					Output:     "Web search results for query: \"Go 1.24\" (via Tavily)\n\nLinks:\n- [Go 1.24](https://go.dev/blog/go1.24) - release notes\n- [Spec](https://go.dev/ref/spec) - language spec\n",
					State:      types.ToolStateCompleted,
				},
			},
		},
	}
	tt := ui.NewTesterWith(app.View, 1000, 700, ui.TesterOptions{})
	tt.Frame()

	for _, want := range []string{"联网搜索", "Tavily", "2 条", "Go 1.24", "Spec"} {
		if !tt.HasText(want) {
			t.Errorf("web search card missing %q", want)
		}
	}
}

// TestRenderWebFetchCardUsesWebCard 钉住 web_fetch 不再复用「查阅」文件卡。
func TestRenderWebFetchCardUsesWebCard(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "读一下", Done: true},
		{
			ID:   2,
			Role: types.RoleAssistant,
			Done: true,
			Tools: []*ToolDisplayItem{
				{
					ToolCallID: "fetch-1",
					ToolName:   "web_fetch",
					Input:      `{"url":"https://go.dev/blog/go1.24"}`,
					Output:     "URL: https://go.dev/blog/go1.24\nStatus: 200\nContent-Type: text/html\n\n# Go 1.24\nbody",
					State:      types.ToolStateCompleted,
				},
			},
		},
	}
	tt := ui.NewTesterWith(app.View, 1000, 700, ui.TesterOptions{})
	tt.Frame()

	if !tt.HasText("读取网页") {
		t.Error("web fetch card missing title")
	}
	if !tt.HasText("go.dev/blog/go1.24") {
		t.Error("web fetch card missing target host/path")
	}
	if tt.HasText("查阅") {
		t.Error("web_fetch must not reuse read card")
	}
}

// TestExportWebToolCardsSnapshot 导出搜索卡与网页卡的视觉快照。
func TestExportWebToolCardsSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.SidebarOpen = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "查一下 Go 1.24 的新特性，并读一下官方博客", Done: true},
		{
			ID:   2,
			Role: types.RoleAssistant,
			Done: true,
			Tools: []*ToolDisplayItem{
				{
					ToolCallID: "search-1",
					ToolName:   "WebSearch",
					Input:      `{"query":"Go 1.24 release notes","max_results":3}`,
					Output:     "Web search results for query: \"Go 1.24 release notes\" (via Tavily)\n\nLinks:\n- [Go 1.24 is released! - The Go Programming Language](https://go.dev/blog/go1.24) - The go command now supports tool directives and testing.B.Loop.\n- [Go 1.24 Release Notes](https://go.dev/doc/go1.24) - Complete release notes covering os.Root and crypto/sha3.\n- [Golang 1.24 What is new?](https://www.youtube.com/watch?v=qjiIA0220ms) - Video overview of the release.\n",
					State:      types.ToolStateCompleted,
				},
				{
					ToolCallID: "fetch-1",
					ToolName:   "web_fetch",
					Input:      `{"url":"https://go.dev/blog/go1.24"}`,
					Output:     "URL: https://go.dev/blog/go1.24\nStatus: 200\nContent-Type: text/html; charset=utf-8\n\n# Go 1.24 is released!\n\nToday the Go team is releasing Go 1.24.\n\n## Tool dependencies\n\nThe go command now supports tracking tool dependencies with the tool directive.",
					State:      types.ToolStateCompleted,
				},
				{
					ToolCallID: "fetch-2",
					ToolName:   "web_fetch",
					Input:      `{"url":"https://example.invalid/missing"}`,
					Output:     "HTTP 404 Not Found for URL \"https://example.invalid/missing\"",
					State:      types.ToolStateError,
				},
			},
		},
	}
	tt := ui.NewTesterWith(app.View, 1000, 700, ui.TesterOptions{Dark: true})
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil image")
	}
	out := "/tmp/cofellow_web_tool_cards.png"
	savePNG(t, out, img)
	t.Logf("web tool cards snapshot: %s", out)
}
