package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/config"
)

// TestSettingsMCPRendersServerList 验证 MCP 设置面板正常渲染已配置的服务器列表与状态
func TestSettingsMCPRendersServerList(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft = SettingsDraft{
		MCPServers: map[string]config.MCPServerConfig{
			"sqlite": {
				Command:  "uvx",
				Args:     []string{"mcp-server-sqlite", "--db-path", "/tmp/test.db"},
				Disabled: false,
			},
			"github": {
				Command:  "npx",
				Args:     []string{"-y", "@modelcontextprotocol/server-github"},
				Disabled: true,
				Env: map[string]string{
					"GITHUB_TOKEN": "ghp_mock",
				},
			},
		},
	}
	// 运行态来自宿主快照：只有 connected 才显示「已连接 · N 个工具」。
	app.MCPStatusProvider = func() []MCPStatusItem {
		return []MCPStatusItem{{
			Name:      "sqlite",
			State:     "connected",
			ToolCount: 2,
			Tools:     []string{"mcp__sqlite__query", "mcp__sqlite__list"},
		}}
	}

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 验证标题与关键服务器渲染
	if _, ok := tt.Find("MCP 服务器"); !ok {
		t.Errorf("expected MCP page title to render")
	}
	if _, ok := tt.Find("sqlite"); !ok {
		t.Errorf("expected sqlite server to render")
	}
	if _, ok := tt.Find("github"); !ok {
		t.Errorf("expected github server to render")
	}
	if _, ok := tt.Find("已连接 · 2 个工具"); !ok {
		t.Errorf("expected real connected status tag to render")
	}
	if _, ok := tt.Find("已停用"); !ok {
		t.Errorf("expected disabled tag to render")
	}
	if _, ok := tt.Find("查看 MCP 工具: sqlite"); !ok {
		t.Errorf("expected tool list action for connected server")
	}

	// 工具清单弹窗展示注册给模型的 mcp__<server>__<tool> 全名。
	app.SettingsDraft.MCPManager.ToolsModalServer = "sqlite"
	tt.Frame()
	if !tt.HasText("mcp__sqlite__query") {
		t.Errorf("expected tool list modal to render namespaced tool names")
	}
}

// TestSettingsMCPShowsNeedsAuthGuidance 验证远程 MCP 因 401/403 被拒时，
// 列表展示「需要授权」标签与可执行的填写请求头引导，而不是笼统的「连接失败」。
// 这条与 internal/tools/mcp 的 AuthError 串联，是本轮认证识别改动的验收点。
func TestSettingsMCPShowsNeedsAuthGuidance(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft = SettingsDraft{
		MCPServers: map[string]config.MCPServerConfig{
			"remote": {
				Type: "http",
				URL:  "https://mcp.example.com/mcp",
			},
		},
	}
	app.MCPStatusProvider = func() []MCPStatusItem {
		return []MCPStatusItem{{
			Name:  "remote",
			State: "needs_auth",
			Error: "mcp 鉴权失败 (401 Unauthorized): missing token",
		}}
	}

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("需要授权") {
		t.Errorf("expected needs_auth status tag to render")
	}
	if !tt.HasText("请求头") {
		t.Errorf("expected actionable guidance pointing at request headers")
	}
	// 原始 HTTP 串不应再以「连接失败」的红色错误行出现，避免误导用户去改命令。
	if tt.HasText("mcp 鉴权失败 (401 Unauthorized): missing token") {
		t.Errorf("raw auth error should be replaced by guidance, not shown verbatim")
	}
}

// TestParseMCPHeadersDraft 验证测试连接与保存共用同一套请求头解析。
func TestParseMCPHeadersDraft(t *testing.T) {
	headers, err := parseMCPHeadersDraft("Authorization: Bearer abc\nX-Api-Key: k1")
	if err != nil {
		t.Fatalf("parse lines: %v", err)
	}
	if headers["Authorization"] != "Bearer abc" || headers["X-Api-Key"] != "k1" {
		t.Fatalf("unexpected headers: %+v", headers)
	}

	headers, err = parseMCPHeadersDraft(`{"Authorization":"Bearer json"}`)
	if err != nil {
		t.Fatalf("parse json: %v", err)
	}
	if headers["Authorization"] != "Bearer json" {
		t.Fatalf("unexpected json headers: %+v", headers)
	}

	if _, err := parseMCPHeadersDraft("broken-header"); err == nil {
		t.Fatal("expected invalid header line to fail")
	}
}

// TestParseMCPTimeoutMS 验证保存与测试连接共用同一份超时解析。
func TestParseMCPTimeoutMS(t *testing.T) {
	if got := parseMCPTimeoutMS("45000"); got != 45000 {
		t.Fatalf("parseMCPTimeoutMS(45000) = %d, want 45000", got)
	}
	for _, raw := range []string{"", "0", "-1", "abc"} {
		if got := parseMCPTimeoutMS(raw); got != defaultMCPTimeoutMS {
			t.Fatalf("parseMCPTimeoutMS(%q) = %d, want default %d", raw, got, defaultMCPTimeoutMS)
		}
	}
}

// TestNormalizeMCPTransportType 验证 JSON 导入里的传输别名会收敛到表单三选一。
func TestNormalizeMCPTransportType(t *testing.T) {
	cases := map[string]string{
		"":                "stdio",
		"stdio":           "stdio",
		"http":            "http",
		"streamable-http": "http",
		"streamablehttp":  "http",
		"SSE":             "sse",
	}
	for raw, want := range cases {
		if got := normalizeMCPTransportType(raw); got != want {
			t.Fatalf("normalizeMCPTransportType(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestSettingsMCPAddAndImport 验证 MCP 新建与导入 JSON
func TestSettingsMCPAddAndImport(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsDraft{
		MCPServers: make(map[string]config.MCPServerConfig),
	}
	app.OpenSettings(SettingsSectionMCP)

	// 1. 新增服务器
	app.SettingsDraft.MCPServers["fetch"] = config.MCPServerConfig{
		Command: "uvx",
		Args:    []string{"mcp-server-fetch"},
	}
	if len(app.SettingsDraft.MCPServers) != 1 {
		t.Fatalf("expected 1 server, got %d", len(app.SettingsDraft.MCPServers))
	}

	// 2. 模拟 JSON 导入
	jsonStr := `{
		"mcpServers": {
			"memory": {
				"command": "npx",
				"args": ["-y", "@modelcontextprotocol/server-memory"]
			}
		}
	}`
	app.SettingsDraft.MCPManager.ImportJSON = jsonStr
	app.SettingsDraft.MCPManager.ImportModalOpen = true

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("导入 MCP JSON 配置"); !ok {
		t.Errorf("expected import modal to render")
	}
}

// TestSettingsMCPFormJSONConversion 测试表单与 JSON 双向格式转换与回填
func TestSettingsMCPFormJSONConversion(t *testing.T) {
	m := &MCPManagerState{
		DraftName:            "test-server",
		DraftType:            "stdio",
		DraftCommand:         "npx",
		DraftArgs:            "-y @modelcontextprotocol/server-memory",
		DraftEnv:             "KEY1=VAL1\nKEY2=VAL2",
		DraftTimeoutMS:       45000,
		DraftTimeoutStr:      "45000",
		DraftProtocolVersion: "2026-07-28",
		DraftScope:           "workspace",
		DraftDisabled:        true,
	}

	// 1. 表单 -> JSON
	jsonStr := formToJSON(m)
	if jsonStr == "" || jsonStr == "{}" {
		t.Fatalf("expected valid JSON string, got %s", jsonStr)
	}

	// 2. JSON -> 回填表单
	target := &MCPManagerState{}
	if err := jsonToForm(jsonStr, target); err != nil {
		t.Fatalf("jsonToForm failed: %v", err)
	}

	if target.DraftName != "test-server" {
		t.Errorf("expected DraftName 'test-server', got %q", target.DraftName)
	}
	if target.DraftType != "stdio" {
		t.Errorf("expected DraftType 'stdio', got %q", target.DraftType)
	}
	if target.DraftCommand != "npx" {
		t.Errorf("expected DraftCommand 'npx', got %q", target.DraftCommand)
	}
	if target.DraftTimeoutMS != 45000 {
		t.Errorf("expected DraftTimeoutMS 45000, got %d", target.DraftTimeoutMS)
	}
	if target.DraftProtocolVersion != "2026-07-28" {
		t.Errorf("expected DraftProtocolVersion '2026-07-28', got %q", target.DraftProtocolVersion)
	}
	if !target.DraftDisabled {
		t.Errorf("expected DraftDisabled true")
	}
}

// TestSettingsMCPEditModalRender 验证新建 MCP 服务器弹窗正确渲染表单与模式切换
func TestSettingsMCPEditModalRender(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft.MCPManager.EditModalOpen = true
	app.SettingsDraft.MCPManager.IsNew = true

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("新建 MCP 服务器"); !ok {
		t.Errorf("expected modal title '新建 MCP 服务器'")
	}
	if _, ok := tt.Find("填写新的 MCP 配置，保存后返回列表。"); !ok {
		t.Errorf("expected subtitle description")
	}
	if _, ok := tt.Find("表单"); !ok {
		t.Errorf("expected '表单' tab")
	}
	if _, ok := tt.Find("JSON"); !ok {
		t.Errorf("expected 'JSON' tab")
	}
	if _, ok := tt.Find("作用域"); !ok {
		t.Errorf("expected scope selector label")
	}
	for _, want := range []string{"传输类型", "本地 stdio", "Streamable HTTP", "Legacy SSE", "超时时间 (毫秒)"} {
		if !tt.HasText(want) {
			t.Errorf("expected transport/timeout field %q", want)
		}
	}

	// HTTP 模式应展开 URL、请求头与协议版本选择。
	app.SettingsDraft.MCPManager.DraftType = "http"
	app.SettingsDraft.MCPManager.DraftURL = "https://mcp.example.com/mcp"
	app.SettingsDraft.MCPManager.DraftHeaders = "Authorization: Bearer token"
	tt.Frame()
	for _, want := range []string{"URL 端点", "请求头", "MCP 协议版本", "自动协商", "2024-11-05"} {
		if !tt.HasText(want) {
			t.Errorf("expected remote MCP field %q", want)
		}
	}
}
