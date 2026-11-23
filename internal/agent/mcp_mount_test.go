package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"zcode-go/internal/config"
	"zcode-go/internal/tools"
	"zcode-go/internal/tools/mcp"
)

// TestMountConfiguredMCPClients_HTTP 验证仅填 URL/Headers 的 HTTP MCP
// 能被运行时挂载，且鉴权头与协议头进入真实请求。
func TestMountConfiguredMCPClients_HTTP(t *testing.T) {
	var authSeen atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer mount-test" {
			authSeen.Store(true)
		}
		var req mcp.JSONRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mcp.JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"protocolVersion":"2024-11-05"}`),
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mcp.JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"tools":[{"name":"remote_echo","description":"远程回声","inputSchema":{"type":"object"}}]}`),
			})
		}
	}))
	defer server.Close()

	reg := tools.NewRegistry()
	clients := mountConfiguredMCPClients(context.Background(), reg, map[string]config.MCPServerConfig{
		"remote-search": {
			Type:      "http",
			URL:       server.URL,
			Headers:   map[string]string{"Authorization": "Bearer mount-test"},
			TimeoutMS: 5000,
		},
	})
	if len(clients) != 1 {
		t.Fatalf("expected one mounted client, got %d", len(clients))
	}
	defer func() {
		for _, client := range clients {
			_ = client.Close()
		}
	}()

	if _, ok := reg.Get("remote_echo"); !ok {
		t.Fatal("expected remote MCP tool to be registered")
	}
	if !authSeen.Load() {
		t.Fatal("expected custom Authorization header on MCP requests")
	}
}

// TestMCPTransportInference 验证历史配置只有 URL 时按 HTTP 处理。
func TestMCPTransportInference(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.MCPServerConfig
		want string
	}{
		{"explicit-http", config.MCPServerConfig{Type: "http", URL: "https://example.com"}, "http"},
		{"streamable-http", config.MCPServerConfig{Type: "streamable-http", URL: "https://example.com"}, "http"},
		{"explicit-sse", config.MCPServerConfig{Type: "sse", URL: "https://example.com"}, "sse"},
		{"url-only", config.MCPServerConfig{URL: "https://example.com"}, "http"},
		{"command", config.MCPServerConfig{Command: "npx"}, "stdio"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mcpTransport(tc.cfg); got != tc.want {
				t.Fatalf("mcpTransport() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestMountConfiguredMCPClients_SkipsDisabled 验证停用项不会建立连接。
func TestMountConfiguredMCPClients_SkipsDisabled(t *testing.T) {
	reg := tools.NewRegistry()
	clients := mountConfiguredMCPClients(context.Background(), reg, map[string]config.MCPServerConfig{
		"disabled": {Type: "http", URL: "http://127.0.0.1:1", Disabled: true, TimeoutMS: 100},
	})
	if len(clients) != 0 {
		t.Fatalf("disabled MCP must not be mounted, got %d", len(clients))
	}
}
