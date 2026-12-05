package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归提示缓存的实际请求形态。
//
// 三件事各自对应一个曾经的缺口：
//   - Anthropic 从不打 cache_control → 直连命中率为零（全靠中转帮忙）；
//   - Responses 不发 prompt_cache_key → 服务端无法把同前缀请求归到同一缓存线；
//   - 命中率口径不可解释 → 用户无法判断百分比能不能信。
//
// 断言一律落在「真实发出的 JSON」上，而不是内部结构：
// 字段名、层级、数量错一个字，服务端就会静默不缓存。

// TestAnthropicCacheBreakpointsInRequestBody 断言断点真的进了请求体。
//
// Anthropic 只在 content block / system 块上认 cache_control；
// 数量上限 4，超过会被 API 拒绝。
func TestAnthropicCacheBreakpointsInRequestBody(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"message_start","message":{"usage":{"input_tokens":1}}}`)
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`)
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"message_stop"}`)
	}))
	defer server.Close()

	client := NewAnthropicClient(Config{
		BaseURL: server.URL, Model: "claude", APIKey: "k", MaxTokens: 1024,
	}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("你是一个助手")},
		{Role: types.RoleUser, Content: types.NewTextContent("你好")},
	}, []tools.ToolMetadata{{Name: "read", Description: "读文件"}}); err != nil {
		t.Fatalf("chat failed: %v", err)
	}

	breakpoints := countCacheBreakpoints(body)
	if breakpoints == 0 {
		t.Fatalf("请求体里没有任何 cache_control，Anthropic 不会缓存: %s", mustJSON(body))
	}
	if breakpoints > anthropicCacheBreakpoints {
		t.Fatalf("断点数 %d 超过 Anthropic 上限 %d", breakpoints, anthropicCacheBreakpoints)
	}

	// system 必须是块数组（字符串形态无法承载 cache_control）。
	system, ok := body["system"].([]any)
	if !ok {
		t.Fatalf("system 应为块数组，got %T: %v", body["system"], body["system"])
	}
	if len(system) != 1 {
		t.Fatalf("system 应合并成单块以节省断点名额，got %d 块", len(system))
	}
}

// TestAnthropicCacheBreakpointsAttachToStablePrefix 断言断点落在稳定前缀与最新消息上。
//
// tools / system 是会话内不变的前缀；消息断点每次前移到最新一条，
// 下一步请求就能命中上一步写下的缓存，只付新增部分（原版 ZCode 同策略）。
func TestAnthropicCacheBreakpointsAttachToStablePrefix(t *testing.T) {
	req := anthropicMessagesRequest{
		Tools: []anthropicToolDef{{Name: "read"}, {Name: "write"}},
		System: []anthropicSystemBlock{
			{Type: "text", Text: "sys1"},
			{Type: "text", Text: "sys2"},
		},
		Messages: []anthropicMessage{
			{Role: "user", Content: []anthropicContentBlock{{Type: "text", Text: "第一轮"}}},
			{Role: "assistant", Content: []anthropicContentBlock{{Type: "text", Text: "回复"}}},
			{Role: "user", Content: []anthropicContentBlock{{Type: "tool_result", ToolUseID: "t1", Content: "工具输出"}}},
			{Role: "user", Content: []anthropicContentBlock{{Type: "text", Text: "第二次输入"}}},
		},
	}
	used := applyAnthropicCacheBreakpoints(&req)
	if used == 0 {
		t.Fatal("应至少打上一个断点")
	}

	// 1. 最后一个工具带断点（其他工具不带）。
	if req.Tools[len(req.Tools)-1].CacheControl == nil {
		t.Errorf("最后一个工具应有 cache_control")
	}
	if req.Tools[0].CacheControl != nil {
		t.Errorf("只有最后一个工具该带断点，第一个不应带")
	}

	// 2. 最后一个 system 块带断点。
	if req.System[len(req.System)-1].CacheControl == nil {
		t.Errorf("最后一个 system 块应有 cache_control")
	}

	// 3. 消息断点落在最新一条消息（「第二次输入」）上。
	lastUser := req.Messages[3]
	if lastUser.Content[0].CacheControl == nil {
		t.Errorf("最新一条消息应带 cache_control")
	}
	if req.Messages[2].Content[0].CacheControl != nil {
		t.Errorf("旧消息不应带断点（每次只保留一个消息断点）")
	}
	// 助手回复不承载断点（它不是最新消息）。
	if req.Messages[1].Content[0].CacheControl != nil {
		t.Errorf("助手回复不应带断点")
	}
}

// TestAnthropicCacheBreakpointFollowsLatestMessage 断言工具往返中途断点跟随最新消息。
//
// 多步工具调用时最后几条都是 tool_result；断点必须打在最新那条工具结果上，
// 下一步请求才能命中上一步的缓存。固定在用户输入上会让整轮工具结果每步全价重发。
func TestAnthropicCacheBreakpointFollowsLatestMessage(t *testing.T) {
	messages := []anthropicMessage{
		{Role: "user", Content: []anthropicContentBlock{{Type: "text", Text: "用户输入"}}},
		{Role: "assistant", Content: []anthropicContentBlock{{Type: "tool_use", ID: "t1", Name: "read"}}},
		{Role: "user", Content: []anthropicContentBlock{{Type: "tool_result", ToolUseID: "t1", Content: "输出"}}},
		{Role: "assistant", Content: []anthropicContentBlock{{Type: "tool_use", ID: "t2", Name: "write"}}},
		{Role: "user", Content: []anthropicContentBlock{{Type: "tool_result", ToolUseID: "t2", Content: "输出2"}}},
	}
	// 不设 tools/system，只测消息断点路径。
	req := anthropicMessagesRequest{Messages: messages}
	if n := applyAnthropicCacheBreakpoints(&req); n != 1 {
		t.Fatalf("应打 1 个消息断点，got %d", n)
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Content[len(last.Content)-1].CacheControl == nil {
		t.Errorf("断点应打在最新一条 tool_result 上，got %s", mustJSON(req.Messages))
	}
	if req.Messages[0].Content[0].CacheControl != nil {
		t.Errorf("早期用户输入不应再承载断点（每次只保留最新一个）")
	}
	for i := 1; i < len(req.Messages)-1; i++ {
		if req.Messages[i].Content[len(req.Messages[i].Content)-1].CacheControl != nil {
			t.Errorf("旧消息 #%d 不应带断点", i)
		}
	}
}

// TestAnthropicCacheBreakpointBlockSelection 断言块级选择规则。
func TestAnthropicCacheBreakpointBlockSelection(t *testing.T) {
	// 同一条消息里有多个块：只给最后一个可缓存块打标记。
	req := anthropicMessagesRequest{Messages: []anthropicMessage{
		{Role: "user", Content: []anthropicContentBlock{
			{Type: "text", Text: "说明"},
			{Type: "tool_result", ToolUseID: "t1", Content: "输出"},
		}},
	}}
	if n := applyAnthropicCacheBreakpoints(&req); n != 1 {
		t.Fatalf("应打 1 个断点，got %d", n)
	}
	if req.Messages[0].Content[0].CacheControl != nil || req.Messages[0].Content[1].CacheControl == nil {
		t.Fatalf("断点应只落在最后一个块: %s", mustJSON(req.Messages))
	}

	// 空文本块不能承载断点（部分端点会拒绝空 block）。
	empty := anthropicMessagesRequest{Messages: []anthropicMessage{
		{Role: "user", Content: []anthropicContentBlock{{Type: "text", Text: "   "}}},
	}}
	if n := applyAnthropicCacheBreakpoints(&empty); n != 0 {
		t.Fatalf("空文本不应打断点，got %d", n)
	}

	// 最后一条消息为空时回退到上一条有内容的消息。
	fallback := anthropicMessagesRequest{Messages: []anthropicMessage{
		{Role: "user", Content: []anthropicContentBlock{{Type: "text", Text: "有效"}}},
		{Role: "assistant"},
	}}
	if n := applyAnthropicCacheBreakpoints(&fallback); n != 1 {
		t.Fatalf("应回退到上一条消息，got %d 个断点", n)
	}
	if fallback.Messages[0].Content[0].CacheControl == nil {
		t.Fatalf("断点应回退到上一条非空消息: %s", mustJSON(fallback.Messages))
	}
}

// TestAnthropicNoCacheBreakpointsOnEmptyRequest 断言空请求不打断点。
//
// 没有任何可缓存前缀时打空断点会浪费名额，且部分实现会以
// 「block 必须非空」拒绝请求。
func TestAnthropicNoCacheBreakpointsOnEmptyRequest(t *testing.T) {
	req := anthropicMessagesRequest{}
	if n := applyAnthropicCacheBreakpoints(&req); n != 0 {
		t.Fatalf("空请求不应打断点，got %d", n)
	}
}

// TestAnthropicSystemMergedInOrder 断言多条 system 按顺序合并成一段。
//
// Anthropic 只有一个 system 字段，顺序即语义；丢掉顺序会让
// 「全局指令在前、项目规则在后」的层次反转。
func TestAnthropicSystemMergedInOrder(t *testing.T) {
	messages := []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("A")},
		{Role: types.RoleUser, Content: types.NewTextContent("u")},
		{Role: types.RoleSystem, Content: types.NewTextContent("B")},
	}
	got := anthropicSystemText(messages)
	if !strings.Contains(got, "A") || !strings.Contains(got, "B") {
		t.Fatalf("system 文本丢失内容: %q", got)
	}
	if strings.Index(got, "A") > strings.Index(got, "B") {
		t.Fatalf("system 顺序颠倒: %q", got)
	}
	// 空 system 消息不留下多余分隔符。
	if empty := anthropicSystemText([]types.ModelMessage{{Role: types.RoleSystem}}); empty != "" {
		t.Fatalf("空 system 应为空串，got %q", empty)
	}
}

// TestResponsesPromptCacheKeyStable 钉住 prompt_cache_key 的稳定性。
//
// 同一段 system + 同一组工具 → 同一个 key，服务端才能把请求归到同一缓存线；
// 前缀变了 → key 必须变，否则会污染旧缓存线并降低命中率。
func TestResponsesPromptCacheKeyStable(t *testing.T) {
	system := "你是一个编程助手"
	toolNames := []string{"read", "write"}

	k1 := responsesPromptCacheKey(system, toolNames)
	k2 := responsesPromptCacheKey(system, toolNames)
	if k1 == "" {
		t.Fatal("有 system 时应派生 key")
	}
	if k1 != k2 {
		t.Fatalf("同前缀必须得到同 key: %q vs %q", k1, k2)
	}
	if !strings.HasPrefix(k1, promptCacheKeyPrefix) {
		t.Errorf("key 应带固定前缀便于辨认: %q", k1)
	}

	// 换 system → key 必须变。
	if k := responsesPromptCacheKey(system+"2", toolNames); k == k1 {
		t.Fatalf("system 变化后 key 不应相同")
	}
	// 换工具集 → key 必须变。
	if k := responsesPromptCacheKey(system, []string{"read"}); k == k1 {
		t.Fatalf("工具集变化后 key 不应相同")
	}
}

// TestResponsesPromptCacheKeyDistinguishesSplits 钉住分隔符的作用。
//
// 直接拼接时 ["ab","c"] 与 ["a","bc"] 会得到相同输入与相同哈希，
// 但它们的工具集不同。缓存键必须能区分，否则会把两种不同前缀混成一条缓存线。
func TestResponsesPromptCacheKeyDistinguishesSplits(t *testing.T) {
	if a, b := responsesPromptCacheKey("", []string{"ab", "c"}), responsesPromptCacheKey("", []string{"a", "bc"}); a == b {
		t.Fatalf("不同切分的工具名不应产生相同 key: %q", a)
	}
	// system 与工具之间的边界同样要区分。
	if a, b := responsesPromptCacheKey("sysX", nil), responsesPromptCacheKey("sys", []string{"X"}); a == b {
		t.Fatalf("system/tool 边界不应混同: %q", a)
	}
}

// TestResponsesPromptCacheKeyEmptyWhenNoPrefix 断言无前缀时不发该字段。
func TestResponsesPromptCacheKeyEmptyWhenNoPrefix(t *testing.T) {
	if k := responsesPromptCacheKey("   ", nil); k != "" {
		t.Fatalf("没有 system 也没有工具时应返回空串，got %q", k)
	}
}

// TestResponsesRequestBodyCarriesCacheKey 断言 key 真的进了请求体。
func TestResponsesRequestBodyCarriesCacheKey(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`)
	}))
	defer server.Close()

	client := NewResponsesClient(Config{BaseURL: server.URL, Model: "gpt", APIKey: "k"}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, []tools.ToolMetadata{{Name: "read"}}); err != nil {
		t.Fatalf("chat failed: %v", err)
	}

	key, _ := body["prompt_cache_key"].(string)
	if key == "" {
		t.Fatalf("请求体缺少 prompt_cache_key: %s", mustJSON(body))
	}
	if !strings.HasPrefix(key, promptCacheKeyPrefix) {
		t.Errorf("key 前缀异常: %q", key)
	}
	// store:false 必须保留：缓存不应该以把对话留在服务端为代价。
	if store, ok := body["store"].(bool); !ok || store {
		t.Errorf("store 必须是 false，got %v (present=%v)", body["store"], ok)
	}
}

// countCacheBreakpoints 递归数出 body 里 cache_control 的出现次数。
//
// 用递归而不是定点读取：断点可能出现在 system 块、工具定义、
// 消息 content 三处，任何一处的结构变化都不该让断言失效。
func countCacheBreakpoints(v any) int {
	switch value := v.(type) {
	case map[string]any:
		n := 0
		if _, ok := value["cache_control"]; ok {
			n++
		}
		for _, child := range value {
			n += countCacheBreakpoints(child)
		}
		return n
	case []any:
		n := 0
		for _, child := range value {
			n += countCacheBreakpoints(child)
		}
		return n
	}
	return 0
}

func mustJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
