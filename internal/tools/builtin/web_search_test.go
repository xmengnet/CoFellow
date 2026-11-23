package builtin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zcode-go/internal/config"
	"zcode-go/internal/tools"
)

// enabledTestWebSearchConfig 返回测试用的开启态配置。
// 产品默认关闭联网检索，因此旧用例需要显式开启后才能验证取数链路。
func enabledTestWebSearchConfig() config.WebSearchConfig {
	cfg := config.DefaultWebSearchConfig()
	cfg.Enabled = true
	return cfg
}

func TestWebSearchTool_Metadata(t *testing.T) {
	tool := NewWebSearchTool(nil)
	meta := tool.Metadata()

	if meta.Name != "WebSearch" {
		t.Errorf("expected name WebSearch, got %s", meta.Name)
	}
	if meta.Category != "网络检索" {
		t.Errorf("expected category 网络检索, got %s", meta.Category)
	}
	if !meta.ReadOnly {
		t.Error("expected WebSearch to be ReadOnly")
	}
	if meta.Icon != "search" {
		t.Errorf("expected icon search, got %s", meta.Icon)
	}
}

func TestWebSearchTool_EmptyQuery(t *testing.T) {
	tool := NewWebSearchTool(nil)
	res, err := tool.Execute(context.Background(), []byte(`{"query": "   "}`))
	if err != nil {
		t.Fatalf("unexpected error on empty query: %v", err)
	}
	if !strings.Contains(res, "query 参数不能为空") {
		t.Errorf("expected prompt for empty query, got: %s", res)
	}
}

func TestWebSearchTool_DomainFilter(t *testing.T) {
	allowed := []string{"github.com", "golang.org"}
	blocked := []string{"spam.com"}

	if !matchesDomainFilter("https://github.com/egoist/mygo", allowed, blocked) {
		t.Error("expected github.com to be allowed")
	}
	if !matchesDomainFilter("https://sub.golang.org/doc", allowed, blocked) {
		t.Error("expected sub.golang.org to be allowed")
	}
	if matchesDomainFilter("https://example.com/foo", allowed, blocked) {
		t.Error("expected example.com to be rejected when allowed list is present")
	}
	if matchesDomainFilter("https://spam.com/bad", nil, blocked) {
		t.Error("expected spam.com to be blocked")
	}
}

func TestWebSearchTool_DeepSeekNativeSearch(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected auth: %s", r.Header.Get("Authorization"))
		}
		var req map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["query"] != "Go 语言教程" {
			t.Errorf("unexpected query: %v", req["query"])
		}

		resp := map[string]interface{}{
			"results": []map[string]interface{}{
				{
					"title":   "Go 语言官方文档",
					"url":     "https://golang.org/doc",
					"snippet": "Go 是开源编程语言...",
				},
				{
					"title":   "被排除的网址",
					"url":     "https://blocked.com/bad",
					"snippet": "不应呈现",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockServer.Close()

	modelCfg := config.ModelConfig{
		BaseURL:   mockServer.URL,
		APIKey:    "test-key",
		ModelName: "deepseek-chat",
	}

	tool := NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		return modelCfg, nil
	})
	tool.WebSearchConfigProvider = func() config.WebSearchConfig { return enabledTestWebSearchConfig() }
	tool.HTTPClient = mockServer.Client()

	inputRaw := []byte(`{
		"query": "Go 语言教程",
		"blocked_domains": ["blocked.com"]
	}`)
	out, err := tool.Execute(context.Background(), inputRaw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Go 语言官方文档") || !strings.Contains(out, "https://golang.org/doc") {
		t.Errorf("expected official doc in search result, got: %s", out)
	}
	if strings.Contains(out, "blocked.com") {
		t.Errorf("blocked.com should have been filtered out: %s", out)
	}
}

type mockMCPTool struct {
	name string
	fn   func(ctx context.Context, input json.RawMessage) (string, error)
}

func (m *mockMCPTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: m.name}
}
func (m *mockMCPTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	return m.fn(ctx, input)
}

func TestWebSearchTool_MCPFallback(t *testing.T) {
	reg := tools.NewRegistry()
	mcpCalled := false
	_ = reg.Register(&mockMCPTool{
		name: "mcp__open_websearch",
		fn: func(ctx context.Context, input json.RawMessage) (string, error) {
			mcpCalled = true
			return "1. [Brave Search Result](https://search.brave.com) - Content from MCP", nil
		},
	})

	// 没有配置 DeepSeek，直接 fallback 到 MCP
	tool := NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		return config.ModelConfig{}, reg
	})
	tool.WebSearchConfigProvider = func() config.WebSearchConfig { return enabledTestWebSearchConfig() }

	out, err := tool.Execute(context.Background(), []byte(`{"query": "Hello MCP"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !mcpCalled {
		t.Error("expected MCP search tool to be invoked")
	}
	if !strings.Contains(out, "Brave Search Result") || !strings.Contains(out, "MCP Fallback") {
		t.Errorf("expected MCP output in search results, got: %s", out)
	}
}

func TestWebSearchTool_FailOpen(t *testing.T) {
	// 既无 DeepSeek 模型配置，也无 MCP 工具
	tool := NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		return config.ModelConfig{}, tools.NewRegistry()
	})
	tool.WebSearchConfigProvider = func() config.WebSearchConfig { return enabledTestWebSearchConfig() }

	out, err := tool.Execute(context.Background(), []byte(`{"query": "Anything"}`))
	if err != nil {
		t.Fatalf("expected fail-open without error, got error: %v", err)
	}
	if !strings.Contains(out, "No active search provider configured") {
		t.Errorf("expected graceful degradation message, got: %s", out)
	}
	if !strings.Contains(out, "web_fetch") {
		t.Errorf("expected suggestion to use web_fetch, got: %s", out)
	}
}

func TestWebSearchTool_ConfigProviderModes(t *testing.T) {
	// 1. 测试 Disabled
	disabledCfg := config.WebSearchConfig{Enabled: false}
	toolDisabled := NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		return config.ModelConfig{}, tools.NewRegistry()
	})
	toolDisabled.WebSearchConfigProvider = func() config.WebSearchConfig {
		return disabledCfg
	}
	outDisabled, _ := toolDisabled.Execute(context.Background(), []byte(`{"query": "test"}`))
	if !strings.Contains(outDisabled, "停用") {
		t.Errorf("expected disabled notice, got: %s", outDisabled)
	}

	// 2. 测试 Source == "mcp" 时直接匹配指定 MCP 工具
	reg := tools.NewRegistry()
	reg.Register(&mockMCPTool{
		name: "my_custom_mcp_search",
		fn: func(ctx context.Context, input json.RawMessage) (string, error) {
			return "custom mcp result", nil
		},
	})
	toolMCP := NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		return config.ModelConfig{}, reg
	})
	toolMCP.WebSearchConfigProvider = func() config.WebSearchConfig {
		return config.WebSearchConfig{
			Enabled:     true,
			Source:      "mcp",
			MCPToolName: "my_custom_mcp_search",
		}
	}
	outMCP, _ := toolMCP.Execute(context.Background(), []byte(`{"query": "golang"}`))
	if !strings.Contains(outMCP, "custom mcp result") || !strings.Contains(outMCP, "my_custom_mcp_search") {
		t.Errorf("expected custom mcp execution, got: %s", outMCP)
	}

	// 3. 测试 Source == "builtin" 时且未配 Key，不越界调 MCP
	toolBuiltin := NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		return config.ModelConfig{}, reg
	})
	toolBuiltin.WebSearchConfigProvider = func() config.WebSearchConfig {
		return config.WebSearchConfig{
			Enabled: true,
			Source:  "builtin",
		}
	}
	outBuiltin, _ := toolBuiltin.Execute(context.Background(), []byte(`{"query": "golang"}`))
	if strings.Contains(outBuiltin, "custom mcp result") {
		t.Error("builtin source should not fallback to MCP")
	}
	if !strings.Contains(outBuiltin, "Builtin search unavailable") {
		t.Errorf("expected builtin unavailable notice, got: %s", outBuiltin)
	}
}
