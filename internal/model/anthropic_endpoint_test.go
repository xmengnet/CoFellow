package model

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件回归「Anthropic 原生端点路径」：
// 此前客户端固定拼 {base}/messages，而内置预设的 base 不带版本段，
// 实际请求打到 https://api.anthropic.com/messages（404）。
// httptest 不校验 path 的旧测试发现不了，因此这里的断言必须落在 RequestURI 上。

// TestNormalizeAnthropicBaseURL 覆盖三条收敛规则：已带 /v1、带尾斜杠、裸域名。
func TestNormalizeAnthropicBaseURL(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"bare official domain", "https://api.anthropic.com", "https://api.anthropic.com/v1"},
		{"already versioned", "https://api.anthropic.com/v1", "https://api.anthropic.com/v1"},
		{"trailing slash trimmed", "https://api.anthropic.com/v1/", "https://api.anthropic.com/v1"},
		{"zai proxy root", "https://api.z.ai/api/anthropic", "https://api.z.ai/api/anthropic/v1"},
		{"empty falls back to official", "", "https://api.anthropic.com/v1"},
		{"whitespace only", "   ", "https://api.anthropic.com/v1"},
	}
	for _, tc := range cases {
		if got := NormalizeAnthropicBaseURL(tc.in); got != tc.want {
			t.Errorf("%s: NormalizeAnthropicBaseURL(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

// TestAnthropicChatPostsToV1Messages 断言真实发出的请求路径是 /v1/messages。
func TestAnthropicChatPostsToV1Messages(t *testing.T) {
	var gotPath, gotMethod string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"message_start","message":{"usage":{"input_tokens":1}}}`)
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`)
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"message_stop"}`)
	}))
	defer server.Close()

	// 模拟内置预设：base 只到域名，不带 /v1。
	client := NewAnthropicClient(Config{BaseURL: server.URL, Model: "claude", APIKey: "k"}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("chat failed: %v", err)
	}

	if gotMethod != http.MethodPost {
		t.Fatalf("method = %s, want POST", gotMethod)
	}
	if gotPath != "/v1/messages" {
		t.Fatalf("request path = %q, want /v1/messages (base URL must be versioned)", gotPath)
	}
}

// TestAnthropicModelsURLVersioning 断言「列模型」与「发消息」使用同一套版本段。
func TestAnthropicModelsURLVersioning(t *testing.T) {
	if got := AnthropicModelsURL("https://api.anthropic.com"); got != "https://api.anthropic.com/v1/models" {
		t.Fatalf("models url = %q", got)
	}
	if got := AnthropicMessagesURL("https://api.z.ai/api/anthropic"); got != "https://api.z.ai/api/anthropic/v1/messages" {
		t.Fatalf("messages url = %q", got)
	}
}

// TestAnthropicToolCallsKeepModelOrder 回归：tool_use 必须按内容块 index 顺序产出，
// 不能依赖 map 迭代（旧实现导致多工具调用的顺序随机）。
func TestAnthropicToolCallsKeepModelOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_a","name":"read"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"file_path\":\"a.go\"}"}}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_b","name":"grep"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"pattern\":\"x\"}"}}`,
			`{"type":"message_stop"}`,
		}
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	}))
	defer server.Close()

	client := NewAnthropicClient(Config{BaseURL: server.URL, Model: "claude", APIKey: "k"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil)
	if err != nil {
		t.Fatalf("chat failed: %v", err)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("got %d tool calls, want 2", len(resp.ToolCalls))
	}
	// 顺序必须与 content_block index 一致：0 → read，1 → grep。
	for i, want := range []struct{ id, name string }{{"call_a", "read"}, {"call_b", "grep"}} {
		if resp.ToolCalls[i].ID != want.id || resp.ToolCalls[i].Name != want.name {
			t.Errorf("tool call #%d = %s/%s, want %s/%s",
				i, resp.ToolCalls[i].ID, resp.ToolCalls[i].Name, want.id, want.name)
		}
	}
	if !strings.Contains(string(resp.ToolCalls[0].Input), "a.go") {
		t.Errorf("first call input = %s", resp.ToolCalls[0].Input)
	}
}
