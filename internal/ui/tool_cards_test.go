package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/types"
)

// TestTerminalCardShowsBashDescription 有 description 时摘要用「已执行 + 说明」，
// 不再把原始命令当标题；命令仍保留在展开内容里。
func TestTerminalCardShowsBashDescription(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tool := &ToolDisplayItem{
		ToolName: "Bash",
		Input:    `{"command":"git status --short","description":"Show working tree status"}`,
		State:    types.ToolStateCompleted,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderTerminalCard(c, theme.TokensOf(c), tool)
	}, 700, 160, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("已执行") {
		t.Fatalf("action label missing; texts: %v", tt.Texts())
	}
	if !tt.HasText("Show working tree status") {
		t.Fatalf("description missing; texts: %v", tt.Texts())
	}
}

// TestTerminalCardFallsBackWithoutDescription 旧调用/旧模型没有 description，
// 摘要保持原来的「终端 + $ 命令」。
func TestTerminalCardFallsBackWithoutDescription(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tool := &ToolDisplayItem{
		ToolName: "Bash",
		Input:    `{"command":"git status --short"}`,
		State:    types.ToolStateCompleted,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderTerminalCard(c, theme.TokensOf(c), tool)
	}, 700, 160, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("终端") || !tt.HasText("$ git status --short") {
		t.Fatalf("fallback summary missing; texts: %v", tt.Texts())
	}
}

// TestTerminalOutputColorIgnoresContent 回归：输出颜色只由工具终态决定，
// 不再因为文本里出现 error/warn/FAIL 就逐行染色。
//
// 回归背景：grep/read 类命令的输出里本来就常有这些字样，旧实现把
// 源码行染成红色，看起来像命令报错。
func TestTerminalOutputColorIgnoresContent(t *testing.T) {
	var completed, failed ui.Color
	var tk *theme.Tokens
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk = theme.TokensOf(c)
		completed = terminalOutputColor(tk, types.ToolStateCompleted)
		failed = terminalOutputColor(tk, types.ToolStateError)
	}, 100, 100, ui.TesterOptions{Dark: true})
	tt.Frame()

	if completed != tk.TextSecondary {
		t.Errorf("completed output color = %v, want TextSecondary (内容里的 error/warn 不得影响颜色)", completed)
	}
	if failed != tk.ErrorText {
		t.Errorf("failed output color = %v, want ErrorText", failed)
	}
}

// TestEditDiffCardHidesFileHeaders 回归：编辑卡摘要已经显示文件名，
// 展开后的 diff 不应再画 `--- chat.go` / `+++ chat.go` 两行文件头。
func TestEditDiffCardHidesFileHeaders(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "改一下", Done: true},
		{
			ID:   2,
			Role: types.RoleAssistant,
			Done: true,
			Tools: []*ToolDisplayItem{{
				ToolCallID: "edit-1",
				ToolName:   "Edit",
				Input:      `{"file_path":"internal/ui/chat.go"}`,
				Output:     "--- internal/ui/chat.go\n+++ internal/ui/chat.go\n@@ -1,2 +1,2 @@\n-old line\n+new line\n context line\n",
				State:      types.ToolStateCompleted,
				Expanded:   true,
			}},
		},
	}
	tt := ui.NewTesterWith(app.View, 1000, 700, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "--- ") || strings.HasPrefix(s, "+++ ") {
			t.Fatalf("edit card must hide file header rows, found %q; texts=%v", s, tt.Texts())
		}
	}
	for _, want := range []string{"new line", "old line", "context line"} {
		if !tt.HasText(want) {
			t.Errorf("diff body missing %q", want)
		}
	}
}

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
// 查询、来源标签与候选标题，而不是落到通用工具名；候选列表默认收起，
// 点摘要行展开、再点收起。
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

	for _, want := range []string{"联网搜索", "Tavily", "2 条"} {
		if !tt.HasText(want) {
			t.Errorf("web search card missing %q", want)
		}
	}
	if tt.HasText("Spec") {
		t.Error("candidates must stay collapsed until the summary row is clicked")
	}

	if err := tt.Click("展开搜索结果"); err != nil {
		t.Fatalf("click expand: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Go 1.24", "Spec"} {
		if !tt.HasText(want) {
			t.Errorf("expanded web search card missing %q", want)
		}
	}

	if err := tt.Click("收起搜索结果"); err != nil {
		t.Fatalf("click collapse: %v", err)
	}
	tt.Frame()
	if tt.HasText("Spec") {
		t.Error("candidates must be hidden again after collapsing")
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

// TestToolOutputScrollsLongPlainText 回归「MCP 工具输出看不到后续内容」。
//
// 2026-12-08 Windows 用户反馈：第三方 MCP（如 ssh-mcp 的 execute-command）
// 展开后只能看到前若干行，滚轮完全无效；而少数输出能滚。原因是 toolOutput
// 的分支：命中 looksLikeCode 才用 ScrollBoth（可滚），其余走裸 Column +
// MaxHeight（只裁切、不可滚）。MCP 输出多为纯文本，因此正落在不可滚的那支。
//
// 断言：非代码输出滚动后，同一段文本的 Y 必须上移（内容还能继续看）。
func TestToolOutputScrollsLongPlainText(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	var sb strings.Builder
	for i := 0; i < 200; i++ {
		sb.WriteString("mcp output line ")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString("\n")
	}
	output := strings.TrimRight(sb.String(), "\n")
	tool := &ToolDisplayItem{
		ToolName: "mcp__ssh-mcp-server__execute-command",
		Output:   output,
		State:    types.ToolStateCompleted,
	}

	const w, h = 700, 420
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.toolOutput(c, tool)
	}, w, h, ui.TesterOptions{Dark: true})
	tt.Frame()

	before, ok := tt.Find(output)
	if !ok {
		t.Fatalf("output text not rendered; texts: %d", len(tt.Texts()))
	}

	cx, cy := float32(w)/2, float32(h)/2
	for i := 0; i < 10; i++ {
		tt.Move(cx, cy)
		tt.Scroll(cx, cy, 0, 200)
		tt.Frame()
	}

	after, ok := tt.Find(output)
	if !ok {
		t.Fatal("output text disappeared after scrolling")
	}
	if after.Y >= before.Y {
		t.Fatalf("long plain-text output does not scroll: y %.1f -> %.1f", before.Y, after.Y)
	}
}

// TestToolOutputScrollsLongDiff diff 分支同样必须可滚：
// 长 diff 过去也只能看到前 320px，滚轮无效（与 MCP 纯文本同一类缺陷）。
func TestToolOutputScrollsLongDiff(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	var sb strings.Builder
	sb.WriteString("--- a/x.go\n+++ b/x.go\n@@ -1,200 +1,200 @@\n")
	for i := 0; i < 200; i++ {
		sb.WriteString("-old line ")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString("\n+new line ")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString("\n")
	}
	output := sb.String()
	tool := &ToolDisplayItem{ToolName: "diff", Output: output, State: types.ToolStateCompleted}

	const w, h = 700, 420
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.toolOutput(c, tool)
	}, w, h, ui.TesterOptions{Dark: true})
	tt.Frame()

	marker := "@@ -1,200 +1,200 @@"
	before, ok := tt.Find(marker)
	if !ok {
		t.Fatalf("diff first line not rendered; texts: %v", tt.Texts()[:min(5, len(tt.Texts()))])
	}

	cx, cy := float32(w)/2, float32(h)/2
	for i := 0; i < 10; i++ {
		tt.Move(cx, cy)
		tt.Scroll(cx, cy, 0, 200)
		tt.Frame()
	}

	after, ok := tt.Find(marker)
	if !ok {
		t.Fatal("diff line disappeared after scrolling")
	}
	if after.Y >= before.Y {
		t.Fatalf("long diff does not scroll: y %.1f -> %.1f", before.Y, after.Y)
	}
}
