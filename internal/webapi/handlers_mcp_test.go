package webapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools/mcp"
)

// fakeMCPHTTPServer 是最小的 Streamable HTTP MCP，供测试连接接口使用。
func fakeMCPHTTPServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				Result:  json.RawMessage(`{"tools":[{"name":"echo","description":"echo","inputSchema":{"type":"object"}}]}`),
			})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestWebServer_MCPCRUDAndTest 覆盖 Web 端 MCP 管理：新增/列表/测试/删除，
// 并确认环境变量只返回键名、不泄露值。
func TestWebServer_MCPCRUDAndTest(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	fake := fakeMCPHTTPServer(t)

	// 1. 新增一个 HTTP MCP（带一个密钥环境变量）。
	secretValue := fmt.Sprintf("secret-%d", time.Now().UnixNano())
	upsertBody, _ := json.Marshal(map[string]any{
		"name": "remote",
		"server": map[string]any{
			"type":      "http",
			"url":       fake.URL,
			"timeoutMs": 3000,
			"env":       map[string]string{"SECRET_TOKEN": secretValue},
			"scope":     "user",
		},
	})
	resp, err := client.Do(mustRequest(t, http.MethodPut, ts.URL+"/api/mcp/servers", upsertBody))
	if err != nil {
		t.Fatalf("PUT /api/mcp/servers: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200", resp.StatusCode)
	}

	// 2. 列表：只出现键名，绝不出现值。
	resp, err = client.Get(ts.URL + "/api/mcp/servers")
	if err != nil {
		t.Fatalf("GET /api/mcp/servers: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", resp.StatusCode)
	}
	if strings.Contains(string(raw), secretValue) {
		t.Fatal("MCP list leaked an env value")
	}
	var listResp struct {
		Servers []struct {
			Name    string   `json:"name"`
			Command string   `json:"command"`
			EnvKeys []string `json:"envKeys"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Servers) != 1 || listResp.Servers[0].Name != "remote" {
		t.Fatalf("servers = %+v", listResp.Servers)
	}
	if len(listResp.Servers[0].EnvKeys) != 1 || listResp.Servers[0].EnvKeys[0] != "SECRET_TOKEN" {
		t.Fatalf("envKeys = %+v, want SECRET_TOKEN", listResp.Servers[0].EnvKeys)
	}

	// 3. 测试连接：真实握手 + tools/list。
	testBody, _ := json.Marshal(map[string]any{
		"server": map[string]any{"type": "http", "url": fake.URL, "timeoutMs": 3000},
	})
	resp, err = client.Do(mustRequest(t, http.MethodPost, ts.URL+"/api/mcp/servers/test", testBody))
	if err != nil {
		t.Fatalf("POST /api/mcp/servers/test: %v", err)
	}
	var testResp struct {
		OK    bool     `json:"ok"`
		Tools []string `json:"tools"`
		Error string   `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&testResp)
	resp.Body.Close()
	if !testResp.OK || len(testResp.Tools) != 1 || testResp.Tools[0] != "echo" {
		t.Fatalf("test response = %+v", testResp)
	}

	// 4. 重连请求异步接受。
	reconnectBody, _ := json.Marshal(map[string]string{"name": "remote"})
	resp, err = client.Do(mustRequest(t, http.MethodPost, ts.URL+"/api/mcp/servers/reconnect", reconnectBody))
	if err != nil {
		t.Fatalf("POST reconnect: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("reconnect status = %d, want 202", resp.StatusCode)
	}

	// 5. 删除。
	resp, err = client.Do(mustRequest(t, http.MethodDelete, ts.URL+"/api/mcp/servers?name=remote", nil))
	if err != nil {
		t.Fatalf("DELETE /api/mcp/servers: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE status = %d, want 200", resp.StatusCode)
	}
	resp, err = client.Get(ts.URL + "/api/mcp/servers")
	if err != nil {
		t.Fatalf("GET after delete: %v", err)
	}
	var after struct {
		Count int `json:"count"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&after)
	resp.Body.Close()
	if after.Count != 0 {
		t.Fatalf("servers after delete = %d, want 0", after.Count)
	}
}

// 小工具：避免为每个请求重复写 NewRequest 样板。
func mustRequest(t *testing.T, method, url string, body []byte) *http.Request {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}
