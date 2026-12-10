package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

func TestMCPClient_MockLifecycleAndToolCall(t *testing.T) {
	// 创建内存双向管道模拟 stdin / stdout
	clientInR, clientInW := io.Pipe() // client writes to clientInW, server reads from clientInR
	serverInR, serverInW := io.Pipe() // server writes to serverInW, client reads from serverInR

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 启动 Mock MCP Server 协程
	go func() {
		scanner := bufio.NewScanner(clientInR)
		for scanner.Scan() {
			line := scanner.Bytes()
			if len(line) == 0 {
				continue
			}

			var req JSONRPCRequest
			if err := json.Unmarshal(line, &req); err != nil {
				continue
			}

			switch req.Method {
			case "initialize":
				resp := JSONRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: json.RawMessage(`{
						"protocolVersion": "2024-11-05",
						"capabilities": {},
						"serverInfo": {"name": "mock-mcp-server", "version": "1.0"}
					}`),
				}
				b, _ := json.Marshal(resp)
				_, _ = serverInW.Write(append(b, '\n'))

			case "tools/list":
				resp := JSONRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: json.RawMessage(`{
						"tools": [
							{
								"name": "external_weather",
								"description": "Fetch current weather for a city",
								"inputSchema": {"type":"object","properties":{"city":{"type":"string"}}}
							}
						]
					}`),
				}
				b, _ := json.Marshal(resp)
				_, _ = serverInW.Write(append(b, '\n'))

			case "tools/call":
				resp := JSONRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: json.RawMessage(`{
						"content": [
							{"type": "text", "text": "Sunny, 22°C in Tokyo"}
						],
						"isError": false
					}`),
				}
				b, _ := json.Marshal(resp)
				_, _ = serverInW.Write(append(b, '\n'))
			}
		}
	}()

	client := NewStdioClient(clientInW, serverInR)
	defer client.Close()

	// 1. 测试 Initialize 握手
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	// 2. 测试探测外部工具 (tools/list)
	discovered, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(discovered) != 1 || discovered[0].Name != "external_weather" {
		t.Fatalf("unexpected discovered tools: %+v", discovered)
	}

	// 3. 将其适配并注册到内部 tools.Registry
	reg := tools.NewRegistry()
	adapter := NewToolAdapter(client, discovered[0])
	if err := reg.Register(adapter); err != nil {
		t.Fatalf("failed to register adapter in registry: %v", err)
	}

	// 4. 调用该工具并验证执行结果
	tool, ok := reg.Get("external_weather")
	if !ok {
		t.Fatalf("tool not found in registry")
	}

	output, err := tool.Execute(ctx, []byte(`{"city":"Tokyo"}`))
	if err != nil {
		t.Fatalf("tool execute failed: %v", err)
	}
	if !strings.Contains(output, "Sunny, 22°C in Tokyo") {
		t.Fatalf("unexpected tool output: %s", output)
	}
}

// TestHTTPClientStreamableTransport 覆盖 Streamable HTTP：JSON 响应、SSE 响应、
// Mcp-Session-Id 回传与工具调用。
func TestHTTPClientStreamableTransport(t *testing.T) {
	var sessionSeen atomic.Bool
	var listSessionSeen atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req JSONRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-abc")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"protocolVersion":"2024-11-05"}`),
			})

		case "notifications/initialized":
			sessionSeen.Store(r.Header.Get("Mcp-Session-Id") == "session-abc")
			w.WriteHeader(http.StatusAccepted)

		case "tools/list":
			listSessionSeen.Store(r.Header.Get("Mcp-Session-Id") == "session-abc")
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"tools\":[{\"name\":\"echo\",\"description\":\"Echo\",\"inputSchema\":{\"type\":\"object\"}}]}}\n\n", req.ID)
			if flusher != nil {
				flusher.Flush()
			}

		case "tools/call":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"content":[{"type":"text","text":"pong"}],"isError":false}`),
			})
		}
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	discovered, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(discovered) != 1 || discovered[0].Name != "echo" {
		t.Fatalf("unexpected discovered tools: %+v", discovered)
	}

	out, err := NewToolAdapter(client, discovered[0]).Execute(ctx, []byte(`{}`))
	if err != nil {
		t.Fatalf("tool execute failed: %v", err)
	}
	if out != "pong" {
		t.Errorf("unexpected tool output: %q", out)
	}
	if !sessionSeen.Load() {
		t.Errorf("initialized notification must carry Mcp-Session-Id")
	}
	if !listSessionSeen.Load() {
		t.Errorf("tools/list must carry Mcp-Session-Id")
	}
}

// TestHTTPClientCustomHeaders 验证用户在设置页填写的鉴权头会出现在每一次
// Streamable HTTP 请求里（initialize / notification / tools/list）。
func TestHTTPClientCustomHeaders(t *testing.T) {
	var authSeen atomic.Int32
	var protocolSeen atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer test-token" && r.Header.Get("X-API-Key") == "custom-key" {
			authSeen.Add(1)
		}
		if r.Header.Get("MCP-Protocol-Version") == "2026-07-28" {
			protocolSeen.Add(1)
		}

		var req JSONRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"protocolVersion":"2026-07-28"}`),
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"tools":[{"name":"secure_echo","inputSchema":{"type":"object"}}]}`),
			})
		}
	}))
	defer server.Close()

	client := NewHTTPClientWithOptions(server.URL, RemoteOptions{
		Headers: map[string]string{
			"Authorization": "Bearer test-token",
			"X-API-Key":     "custom-key",
		},
		Timeout:         5 * time.Second,
		ProtocolVersion: "2026-07-28",
	})
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if _, err := client.ListTools(ctx); err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if authSeen.Load() < 3 {
		t.Errorf("expected custom auth headers on every request, got %d", authSeen.Load())
	}
	if protocolSeen.Load() < 3 {
		t.Errorf("expected protocol header on every request, got %d", protocolSeen.Load())
	}
}

// TestSSEClientLegacyTransport 覆盖 legacy SSE：endpoint 事件、消息 POST 与
// 事件流响应按 JSON-RPC id 关联。
func TestSSEClientLegacyTransport(t *testing.T) {
	responses := make(chan []byte, 8)

	mux := http.NewServeMux()
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Errorf("test server does not support flushing")
			return
		}
		fmt.Fprint(w, "event: endpoint\ndata: /messages\n\n")
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case resp := <-responses:
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", resp)
				flusher.Flush()
			}
		}
	})
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req JSONRPCRequest
		_ = json.Unmarshal(body, &req)

		w.WriteHeader(http.StatusAccepted)
		if req.ID == 0 {
			return
		}

		var result json.RawMessage
		switch req.Method {
		case "initialize":
			result = json.RawMessage(`{"protocolVersion":"2024-11-05"}`)
		case "tools/list":
			result = json.RawMessage(`{"tools":[{"name":"sse_echo","description":"Echo over SSE","inputSchema":{"type":"object"}}]}`)
		case "tools/call":
			result = json.RawMessage(`{"content":[{"type":"text","text":"sse-pong"}],"isError":false}`)
		}

		payload, _ := json.Marshal(JSONRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
		responses <- payload
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := NewSSEClient(server.URL + "/sse")
	if err != nil {
		t.Fatalf("NewSSEClient failed: %v", err)
	}
	defer client.Close()

	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	discovered, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(discovered) != 1 || discovered[0].Name != "sse_echo" {
		t.Fatalf("unexpected discovered tools: %+v", discovered)
	}

	out, err := NewToolAdapter(client, discovered[0]).Execute(ctx, []byte(`{}`))
	if err != nil {
		t.Fatalf("tool execute failed: %v", err)
	}
	if out != "sse-pong" {
		t.Errorf("unexpected tool output: %q", out)
	}
}

// TestSSEClientCustomHeaders 验证 legacy SSE 的 GET 长连接与 POST 消息
// 都会携带用户配置的鉴权头。
func TestSSEClientCustomHeaders(t *testing.T) {
	responses := make(chan []byte, 8)
	var getAuthSeen atomic.Bool
	var postAuthSeen atomic.Bool

	mux := http.NewServeMux()
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		getAuthSeen.Store(r.Header.Get("Authorization") == "Bearer sse-token")
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			return
		}
		fmt.Fprint(w, "event: endpoint\ndata: /messages\n\n")
		flusher.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case resp := <-responses:
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", resp)
				flusher.Flush()
			}
		}
	})
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer sse-token" {
			postAuthSeen.Store(true)
		}
		body, _ := io.ReadAll(r.Body)
		var req JSONRPCRequest
		_ = json.Unmarshal(body, &req)
		w.WriteHeader(http.StatusAccepted)
		if req.ID == 0 {
			return
		}
		var result json.RawMessage
		switch req.Method {
		case "initialize":
			result = json.RawMessage(`{"protocolVersion":"2024-11-05"}`)
		case "tools/list":
			result = json.RawMessage(`{"tools":[{"name":"sse_secure","inputSchema":{"type":"object"}}]}`)
		}
		payload, _ := json.Marshal(JSONRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
		responses <- payload
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client, err := NewSSEClientWithOptions(server.URL+"/sse", RemoteOptions{
		Headers: map[string]string{"Authorization": "Bearer sse-token"},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSSEClientWithOptions failed: %v", err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if _, err := client.ListTools(ctx); err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if !getAuthSeen.Load() {
		t.Error("SSE GET stream must carry Authorization header")
	}
	if !postAuthSeen.Load() {
		t.Error("SSE POST messages must carry Authorization header")
	}
}

// TestHTTPClientAuthFailureIsRecognizable 验证远程 MCP 返回 401/403 时
// 错误能被识别成鉴权失败（AuthError），而不是被当成普通连接失败。
// 这是设置页「需要授权」提示与「填写 Token」引导的唯一判据。
func TestHTTPClientAuthFailureIsRecognizable(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{"unauthorized", http.StatusUnauthorized},
		{"forbidden", http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte("missing token"))
			}))
			defer server.Close()

			client := NewHTTPClient(server.URL)
			defer client.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			err := client.Initialize(ctx)
			if err == nil {
				t.Fatal("expected Initialize to fail on auth error")
			}
			authErr, ok := IsAuthError(err)
			if !ok {
				t.Fatalf("expected AuthError, got %v", err)
			}
			if authErr.StatusCode != tc.status {
				t.Fatalf("expected status %d, got %d", tc.status, authErr.StatusCode)
			}
			if !strings.Contains(authErr.Error(), "鉴权失败") {
				t.Fatalf("expected friendly auth message, got %q", authErr.Error())
			}
		})
	}
}

// TestHTTPClientNonAuthFailureStaysGeneric 确认 500 这类错误不会被误判成鉴权失败，
// 否则用户会被引导去「填 Token」，而真正该修的是服务端。
func TestHTTPClientNonAuthFailureStaysGeneric(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := client.Initialize(ctx)
	if err == nil {
		t.Fatal("expected Initialize to fail on 500")
	}
	if _, ok := IsAuthError(err); ok {
		t.Fatalf("500 must not be reported as auth error: %v", err)
	}
	if !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected raw status preserved for diagnostics, got %q", err.Error())
	}
}
