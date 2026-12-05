package model

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归 OpenAI Responses 协议：路径、请求体形态、SSE 事件解析。
//
// 这些断言都来自真实协议文档与原版 ZCode 的 wire 测试
// （apps/zcode-cli/packages/adapters/tests/connectivity-probe-wire.test.ts）：
// 尤其是「工具定义是扁平结构」「工具结果是独立 input 项」两条，写错不会报错，
// 只会让模型永远看不到工具结果——所以必须有 wire 级测试兜住。

// TestResponsesRequestShape 断言 /responses 的路径与请求体结构。
func TestResponsesRequestShape(t *testing.T) {
	type captured struct {
		Path string
		Body map[string]any
	}
	got := make(chan captured, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		got <- captured{Path: r.URL.Path, Body: body}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
	}))
	defer server.Close()

	client := NewResponsesClient(Config{
		BaseURL:         server.URL,
		APIKey:          "sk-test",
		Model:           "gpt-5.1",
		Protocol:        config.ProtocolResponses,
		MaxTokens:       512,
		ReasoningLevel:  "high",
		ReasoningLevels: []string{"low", "medium", "high"},
	}, nil)

	msgs := []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "sys"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "hi"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "let me read"},
			ToolCalls: []types.ModelToolCall{{ID: "call_1", Name: "read", Input: json.RawMessage(`{"path":"a"}`)}}},
		{Role: types.RoleTool, ToolCallID: "call_1", Content: types.ModelMessageContent{IsText: true, Text: "file body"}},
	}
	toolsDef := []tools.ToolMetadata{{Name: "read", Description: "read a file",
		Parameters: map[string]any{"type": "object"}}}

	if _, err := client.Chat(context.Background(), msgs, toolsDef); err != nil {
		t.Fatalf("chat: %v", err)
	}

	cap := <-got
	if cap.Path != "/responses" {
		t.Fatalf("path = %q, want /responses", cap.Path)
	}
	if cap.Body["model"] != "gpt-5.1" {
		t.Errorf("model = %v", cap.Body["model"])
	}
	if cap.Body["store"] != false {
		t.Errorf("store = %v, want false", cap.Body["store"])
	}
	if _, ok := cap.Body["max_output_tokens"]; !ok {
		t.Error("Responses 必须用 max_output_tokens，不能用 max_tokens")
	}
	if _, ok := cap.Body["max_tokens"]; ok {
		t.Error("不能出现 Chat Completions 的 max_tokens 字段")
	}

	// 工具定义必须是扁平结构。
	rawTools, _ := json.Marshal(cap.Body["tools"])
	var parsedTools []map[string]any
	_ = json.Unmarshal(rawTools, &parsedTools)
	if len(parsedTools) != 1 {
		t.Fatalf("tools = %v", parsedTools)
	}
	if parsedTools[0]["name"] != "read" || parsedTools[0]["type"] != "function" {
		t.Errorf("tool shape = %v，应为扁平的 {type,name,description,parameters}", parsedTools[0])
	}
	if _, nested := parsedTools[0]["function"]; nested {
		t.Error("tool 不应有 Chat Completions 的 function 嵌套层")
	}

	// 工具结果必须是独立的 function_call_output 项。
	rawInput, _ := json.Marshal(cap.Body["input"])
	var parsedInput []map[string]any
	_ = json.Unmarshal(rawInput, &parsedInput)
	foundOutput := false
	foundCall := false
	for _, item := range parsedInput {
		switch item["type"] {
		case "function_call_output":
			foundOutput = true
			if item["call_id"] != "call_1" || item["output"] != "file body" {
				t.Errorf("tool output item = %v", item)
			}
		case "function_call":
			foundCall = true
		}
	}
	if !foundOutput {
		t.Errorf("缺少 function_call_output 项: %v", parsedInput)
	}
	if !foundCall {
		t.Errorf("历史工具调用必须回放成 function_call 项: %v", parsedInput)
	}

	// 思考档位：Responses 走 reasoning.effort。
	reasoning, _ := cap.Body["reasoning"].(map[string]any)
	if reasoning == nil || reasoning["effort"] != "high" {
		t.Errorf("reasoning = %v, want {effort: high}", cap.Body["reasoning"])
	}

	// 鉴权头。
	// （server 端未断言 header，这里只确保请求成功发出去过——已由 got 通道验证。）
}

// TestResponsesStreamAssembly 断言 SSE 事件能拼出正文、思考与工具调用。
func TestResponsesStreamAssembly(t *testing.T) {
	events := []string{
		`{"type":"response.created","response":{"id":"resp_1"}}`,
		`{"type":"response.reasoning_summary_text.delta","delta":"好的，"}`,
		`{"type":"response.reasoning_summary_text.delta","delta":"我看下文件。"}`,
		`{"type":"response.output_text.delta","delta":"我来读取"}`,
		`{"type":"response.output_text.delta","delta":"文件。"}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"call_a","name":"read"}}`,
		`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"path\":"}`,
		`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"\"a.txt\"}"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"call_a","name":"read","arguments":"{\"path\":\"a.txt\"}"}}`,
		`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":20,"total_tokens":30,"input_tokens_details":{"cached_tokens":4}}}}`,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	}))
	defer server.Close()

	client := NewResponsesClient(Config{BaseURL: server.URL, Model: "gpt-5.1"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "读 a.txt"}},
	}, nil)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}

	if resp.Text != "我来读取文件。" {
		t.Errorf("text = %q", resp.Text)
	}
	if resp.Reasoning != "好的，我看下文件。" {
		t.Errorf("reasoning = %q", resp.Reasoning)
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("tool calls = %v", resp.ToolCalls)
	}
	call := resp.ToolCalls[0]
	if call.ID != "call_a" || call.Name != "read" {
		t.Errorf("tool call = %+v", call)
	}
	if string(call.Input) != `{"path":"a.txt"}` {
		t.Errorf("tool input = %s", call.Input)
	}
	if resp.Usage == nil {
		t.Fatal("usage 缺失")
	}
	if resp.Usage.PromptTokens != 10 || resp.Usage.CompletionTokens != 20 || resp.Usage.TotalTokens != 30 {
		t.Errorf("usage = %+v", *resp.Usage)
	}
	if resp.Usage.CachedTokens != 4 {
		t.Errorf("cached tokens = %d, want 4", resp.Usage.CachedTokens)
	}
}

// TestResponsesFailedEventIsError 断言 response.failed 不会被当成空成功。
func TestResponsesFailedEventIsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"model overloaded\",\"type\":\"server_error\"}}}\n\n")
	}))
	defer server.Close()

	client := NewResponsesClient(Config{BaseURL: server.URL, Model: "gpt-5.1"}, nil)
	_, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "hi"}},
	}, nil)
	if err == nil {
		t.Fatal("response.failed 必须返回错误，不能当作空成功")
	}
	if !strings.Contains(err.Error(), "model overloaded") {
		t.Errorf("错误信息丢失原因: %v", err)
	}
}

// TestResponsesToolsFromCompletedOnly 断言只发 completed（不发 output_item.done）
// 的中转也能拿到工具调用。
func TestResponsesToolsFromCompletedOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","id":"fc_1","call_id":"call_b","name":"write","arguments":"{\"path\":\"b\"}"}]}}`+"\n\n")
	}))
	defer server.Close()

	client := NewResponsesClient(Config{BaseURL: server.URL, Model: "gpt-5.1"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "写 b"}},
	}, nil)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "call_b" || resp.ToolCalls[0].Name != "write" {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
}

// TestResponsesImageGenerationCall 验证 Responses 出图工具的输出解析。
//
// 图片结果在 output_item.done 与 response.completed.output 里可能各出现一次，
// 必须按 data URL 去重；同时请求体要自动带上 image_generation 宿主工具。
func TestResponsesImageGenerationCall(t *testing.T) {
	gotBody := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		gotBody <- body

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		events := []string{
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"image_generation_call","id":"ig_1","status":"completed","result":"QUJD","output_format":"png"}}`,
			`{"type":"response.completed","response":{"status":"completed","output":[{"type":"image_generation_call","id":"ig_1","result":"QUJD","output_format":"png"}]}}`,
		}
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
			flusher.Flush()
		}
	}))
	defer server.Close()

	client := NewResponsesClient(Config{
		BaseURL:             server.URL,
		APIKey:              "sk-test",
		Model:               "gpt-5.5",
		Protocol:            config.ProtocolResponses,
		SupportsImageOutput: true,
	}, nil)

	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("画只猫")},
	}, nil)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}

	body := <-gotBody
	rawTools, _ := json.Marshal(body["tools"])
	var parsedTools []map[string]any
	_ = json.Unmarshal(rawTools, &parsedTools)
	foundImageTool := false
	for _, tool := range parsedTools {
		if tool["type"] == "image_generation" {
			foundImageTool = true
		}
	}
	if !foundImageTool {
		t.Fatalf("tools = %v，缺少 image_generation 宿主工具", parsedTools)
	}

	if len(resp.Images) != 1 {
		t.Fatalf("images = %d, want 1（两个事件里的同一张图应去重）", len(resp.Images))
	}
	img := resp.Images[0]
	if img.Type != types.BlockImage || img.MediaType != "image/png" {
		t.Errorf("image block = %+v", img)
	}
	if img.DataURL != "data:image/png;base64,QUJD" {
		t.Errorf("data url = %q", img.DataURL)
	}
}
