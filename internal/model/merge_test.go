package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// TestApplyCustomHeaders_OverridesBuiltin 验证用户头覆盖内置同名头，且空值被跳过。
func TestApplyCustomHeaders_OverridesBuiltin(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://example.com/v1/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "cofellow")
	req.Header.Set("Authorization", "Bearer builtin")

	ApplyCustomHeaders(req, []config.CustomHeader{
		{Name: "User-Agent", Value: "custom-agent"},
		{Name: "X-Tenant", Value: "acme"},
		{Name: "X-Empty", Value: ""},
	})

	if got := req.Header.Get("User-Agent"); got != "custom-agent" {
		t.Errorf("User-Agent = %q, want custom-agent", got)
	}
	if got := req.Header.Get("X-Tenant"); got != "acme" {
		t.Errorf("X-Tenant = %q, want acme", got)
	}
	if got := req.Header.Get("X-Empty"); got != "" {
		t.Errorf("空值头不应写入，得到 %q", got)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer builtin" {
		t.Errorf("未覆盖的头被改动：%q", got)
	}
}

// TestApplyCustomBody_TopLevelReplace 顶层标量整体替换。
func TestApplyCustomBody_TopLevelReplace(t *testing.T) {
	raw := []byte(`{"model":"m","temperature":0.2,"stream":true}`)
	out, err := ApplyCustomBody(raw, []config.CustomBody{
		{Key: "temperature", Value: json.RawMessage("0.9")},
	}, config.ProtocolOpenAI)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["temperature"] != 0.9 {
		t.Errorf("temperature = %v, want 0.9", got["temperature"])
	}
	if got["model"] != "m" {
		t.Errorf("未覆盖字段被改动：model = %v", got["model"])
	}
}

// TestApplyCustomBody_RecursiveObjectMerge 两边都是 object 时递归合并，保留未提及的子键。
func TestApplyCustomBody_RecursiveObjectMerge(t *testing.T) {
	raw := []byte(`{"reasoning":{"effort":"high","summary":"auto"},"metadata":{"a":1}}`)
	out, err := ApplyCustomBody(raw, []config.CustomBody{
		{Key: "reasoning", Value: json.RawMessage(`{"effort":"max"}`)},
	}, config.ProtocolResponses)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Reasoning map[string]any `json:"reasoning"`
		Metadata  map[string]any `json:"metadata"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Reasoning["effort"] != "max" {
		t.Errorf("effort = %v, want max", got.Reasoning["effort"])
	}
	if got.Reasoning["summary"] != "auto" {
		t.Errorf("递归合并丢掉了未提及的子键：%v", got.Reasoning)
	}
	if got.Metadata["a"] != float64(1) {
		t.Errorf("无关字段被改动：%v", got.Metadata)
	}
}

// TestApplyCustomBody_ToolsAppendedNotReplaced 是这套语义最关键的一条：
// 用户写 tools 的意图是「再加一个」，不能把客户端工具整批冲掉。
func TestApplyCustomBody_ToolsAppendedNotReplaced(t *testing.T) {
	raw := []byte(`{"tools":[{"type":"function","name":"read"},{"type":"function","name":"bash"}]}`)
	out, err := ApplyCustomBody(raw, []config.CustomBody{
		{Key: "tools", Value: json.RawMessage(`[{"type":"deepseek_web_search"},{"type":"function","name":"read"}]`)},
	}, config.ProtocolResponses)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Tools) != 3 {
		t.Fatalf("tools 数量 = %d, want 3（追加去重）: %v", len(got.Tools), got.Tools)
	}
	if got.Tools[2]["type"] != "deepseek_web_search" {
		t.Errorf("追加项位置不对：%v", got.Tools[2])
	}
}

// TestApplyCustomBody_ProtectedKeysIgnored 结构性字段不允许被覆盖。
func TestApplyCustomBody_ProtectedKeysIgnored(t *testing.T) {
	raw := []byte(`{"model":"m","stream":true,"messages":[]}`)
	out, err := ApplyCustomBody(raw, []config.CustomBody{
		{Key: "model", Value: json.RawMessage(`"hacked"`)},
		{Key: "stream", Value: json.RawMessage("false")},
		{Key: "messages", Value: json.RawMessage(`[{"role":"user","content":"x"}]`)},
	}, config.ProtocolOpenAI)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Model    string `json:"model"`
		Stream   bool   `json:"stream"`
		Messages []any  `json:"messages"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "m" || !got.Stream || len(got.Messages) != 0 {
		t.Errorf("保护键被覆盖：%+v", got)
	}
}

// TestApplyCustomBody_InvalidValueSkipped 坏条目单独丢弃，不影响其余条目。
func TestApplyCustomBody_InvalidValueSkipped(t *testing.T) {
	raw := []byte(`{"model":"m"}`)
	out, err := ApplyCustomBody(raw, []config.CustomBody{
		{Key: "broken", Value: json.RawMessage(`{not json`)},
		{Key: "ok", Value: json.RawMessage(`1`)},
	}, config.ProtocolOpenAI)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if _, exists := got["broken"]; exists {
		t.Error("非法 JSON 条目不应写入")
	}
	if got["ok"] != float64(1) {
		t.Errorf("合法条目被连带丢弃：%v", got)
	}
}

// TestFilterLocalSearchTools 覆盖「服务端搜索启用后摘本地工具」的范围。
func TestFilterLocalSearchTools(t *testing.T) {
	defs := []tools.ToolMetadata{
		{Name: "WebSearch"}, {Name: "web_fetch"}, {Name: "read"}, {Name: "bash"},
	}
	cases := []struct {
		name     string
		builtin  []string
		wantDrop []string
	}{
		{"未启用服务端工具", nil, nil},
		{"只开搜索", []string{"deepseek_web_search"}, []string{"WebSearch"}},
		{"只开链接读取", []string{"deepseek_read_url"}, []string{"web_fetch"}},
		{"搜索加读取", []string{"deepseek_web_search", "deepseek_read_url"}, []string{"WebSearch", "web_fetch"}},
		{"OpenAI 服务端搜索覆盖两者", []string{"web_search"}, []string{"WebSearch", "web_fetch"}},
		{"只开出图", []string{"image_generation"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, removed := FilterLocalSearchTools(defs, tc.builtin)
			if len(removed) != len(tc.wantDrop) {
				t.Fatalf("removed = %v, want %v", removed, tc.wantDrop)
			}
			for i := range removed {
				if removed[i] != tc.wantDrop[i] {
					t.Fatalf("removed = %v, want %v", removed, tc.wantDrop)
				}
			}
			if len(got)+len(removed) != len(defs) {
				t.Errorf("工具数量不守恒：%d + %d != %d", len(got), len(removed), len(defs))
			}
		})
	}
}

// TestProviderExecutedCallIDs_CollectsAndSkips 历史里已执行调用的 ID 被收集，
// 请求回放时它们的调用与结果一起跳过（否则会出现孤儿 function_call_output）。
func TestProviderExecutedCallIDs_CollectsAndSkips(t *testing.T) {
	flag := true
	msgs := []types.ModelMessage{
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{
			{ID: "srv_1", Name: "web_search", ProviderExecuted: &flag},
			{ID: "fn_1", Name: "read"},
		}},
		{Role: types.RoleTool, ToolCallID: "srv_1"},
		{Role: types.RoleTool, ToolCallID: "fn_1"},
	}
	got := providerExecutedCallIDs(msgs)
	if !got["srv_1"] {
		t.Error("srv_1 应被识别为 Provider 端已执行")
	}
	if got["fn_1"] {
		t.Error("fn_1 是客户端工具，不应被跳过")
	}
}

// TestResponsesWebSearchCall_SynthesizesCardText 验证服务端搜索落成的调用
// 带 ProviderExecuted、卡片可识别的工具名，以及符合本地契约的输出文本。
func TestResponsesWebSearchCall_SynthesizesCardText(t *testing.T) {
	item := responsesOutputItem{
		Type: "web_search_call",
		ID:   "srvtoolu_1",
		Kind: "deep_search",
		Action: &responsesWebAction{
			Type:    "search",
			Queries: []string{"DeepSeek V4.1 发布时间"},
		},
		Sources: []responsesWebSource{
			{URL: "https://example.com/a", Title: "示例 A", Snippet: "摘要 A"},
		},
	}
	call := responsesWebSearchCall(item)
	if call.ProviderExecuted == nil || !*call.ProviderExecuted {
		t.Fatal("服务端调用必须标记 ProviderExecuted")
	}
	if call.Name != "web_search" {
		t.Errorf("Name = %q, want web_search（搜索卡片识别名）", call.Name)
	}
	if !strings.Contains(call.ProviderOutput, "Links:") || !strings.Contains(call.ProviderOutput, "https://example.com/a") {
		t.Errorf("输出文本不符合搜索卡片契约：%q", call.ProviderOutput)
	}
}

// TestResponsesWebSearchCall_ReadLinkUsesFetchCard read_link 归到 web_fetch 卡片。
func TestResponsesWebSearchCall_ReadLinkUsesFetchCard(t *testing.T) {
	item := responsesOutputItem{
		Type:   "web_search_call",
		ID:     "srvtoolu_2",
		Kind:   "read_link",
		Action: &responsesWebAction{Type: "read_link", URL: "https://example.com/b"},
		Page:   &responsesWebPage{URL: "https://example.com/b", Title: "示例 B"},
	}
	call := responsesWebSearchCall(item)
	if call.Name != "web_fetch" {
		t.Errorf("Name = %q, want web_fetch", call.Name)
	}
	if !strings.Contains(call.ProviderOutput, "示例 B") {
		t.Errorf("输出文本缺少页面标题：%q", call.ProviderOutput)
	}
}

// TestChatServerToolCallToModel Chat Completions 扩展字段转统一调用。
func TestChatServerToolCallToModel(t *testing.T) {
	call := chatServerToolCallToModel(chatServerToolCall{
		ID:   "srvtoolu_3",
		Kind: "deep_search",
		Action: &responsesWebAction{
			Type:    "search",
			Queries: []string{"q"},
		},
		Sources: []responsesWebSource{{URL: "https://example.com/c", Title: "C"}},
	})
	if call.Name != "web_search" || call.ProviderExecuted == nil || !*call.ProviderExecuted {
		t.Fatalf("转换结果不符：%+v", call)
	}
	if !strings.Contains(call.ProviderOutput, "https://example.com/c") {
		t.Errorf("输出文本缺少来源：%q", call.ProviderOutput)
	}
}

// TestMergeChatServerToolCall_FillsFromLaterEvent 复现真实流式分布：
// call_started 带 action，call_completed 带 sources 与 status，两者必须合并。
func TestMergeChatServerToolCall_FillsFromLaterEvent(t *testing.T) {
	dst := chatServerToolCall{
		ID:   "srvtoolu_1",
		Kind: "deep_search",
		Action: &responsesWebAction{
			Type:    "search",
			Queries: []string{"杭州天气"},
		},
	}
	src := chatServerToolCall{
		ID:     "srvtoolu_1",
		Status: "completed",
		Sources: []responsesWebSource{
			{URL: "https://example.com/w", Title: "天气"},
		},
	}
	mergeChatServerToolCall(&dst, src)
	if dst.Action == nil || len(dst.Action.Queries) != 1 {
		t.Fatalf("action 被后到事件覆盖：%+v", dst.Action)
	}
	if len(dst.Sources) != 1 || dst.Status != "completed" {
		t.Fatalf("sources/status 未合并：%+v", dst)
	}

	call := chatServerToolCallToModel(dst)
	if call.Name != "web_search" {
		t.Errorf("Name = %q, want web_search", call.Name)
	}
	if !strings.Contains(call.ProviderOutput, "杭州天气") {
		t.Errorf("查询丢失（会显示空查询）：%q", call.ProviderOutput)
	}
}

// TestServerSearchInstruction 只在启用联网类工具时给出说明。
func TestServerSearchInstruction(t *testing.T) {
	if got := ServerSearchInstruction(nil); got != "" {
		t.Errorf("未启用时不应有说明：%q", got)
	}
	if got := ServerSearchInstruction([]string{"image_generation"}); got != "" {
		t.Errorf("只开出图不应提联网：%q", got)
	}
	got := ServerSearchInstruction([]string{"deepseek_web_search", "deepseek_read_url"})
	for _, want := range []string{"服务端联网", "WebSearch", "不要用 read"} {
		if !strings.Contains(got, want) {
			t.Errorf("说明缺少 %q：%s", want, got)
		}
	}
}

// TestResponsesAnnotation_ParsesBothShapes 两种协议形态都能归一化。
func TestResponsesAnnotation_ParsesBothShapes(t *testing.T) {
	flat := responsesAnnotation{Type: "url_citation", URL: "https://a.example/1", Title: "A", StartIndex: 0, EndIndex: 5}
	got, ok := flat.toCitation()
	if !ok || got.URL != "https://a.example/1" || got.End != 5 {
		t.Fatalf("Responses 形态解析失败：%+v ok=%v", got, ok)
	}

	nested := responsesAnnotation{
		Type: "url_citation",
		URLCitation: &struct {
			URL        string `json:"url"`
			Title      string `json:"title"`
			StartIndex int    `json:"start_index"`
			EndIndex   int    `json:"end_index"`
		}{URL: "https://b.example/2", Title: "B", StartIndex: 3, EndIndex: 9},
	}
	got, ok = nested.toCitation()
	if !ok || got.URL != "https://b.example/2" || got.Start != 3 || got.End != 9 {
		t.Fatalf("Chat 嵌套形态解析失败：%+v ok=%v", got, ok)
	}

	if _, ok := (responsesAnnotation{Type: "file_citation", URL: "x"}).toCitation(); ok {
		t.Error("非 url_citation 不应被当作正文引用")
	}
}

// TestResponsesStreamParsesCitations 流式 annotation 事件与 completed 回填
// 都能落到结果里，且重复项被去重。
func TestResponsesStreamParsesCitations(t *testing.T) {
	events := []string{
		`{"type":"response.output_text.delta","delta":"杭州今天有雨。"}`,
		`{"type":"response.output_text.annotation.added","annotation":{"type":"url_citation","url":"https://a.example/1","title":"A","start_index":0,"end_index":7}}`,
		`{"type":"response.output_text.annotation.added","annotation":{"type":"url_citation","url":"https://a.example/1","title":"A","start_index":0,"end_index":7}}`,
		`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"杭州今天有雨。","annotations":[{"type":"url_citation","url":"https://a.example/1","title":"A","start_index":0,"end_index":7}]}]}]}}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	}))
	defer server.Close()

	client := NewResponsesClient(Config{BaseURL: server.URL, Model: "deepseek-flash"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "杭州天气"}},
	}, nil)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if len(resp.Citations) != 1 {
		t.Fatalf("citations = %d, want 1（去重后）: %+v", len(resp.Citations), resp.Citations)
	}
	if resp.Citations[0].URL != "https://a.example/1" || resp.Citations[0].End != 7 {
		t.Fatalf("引用字段不对：%+v", resp.Citations[0])
	}
}

// turnSinkFunc 把函数适配成 TurnSink（生产代码里由 SeqSink 实现）。
type turnSinkFunc func(types.TurnEvent)

func (f turnSinkFunc) Emit(ev types.TurnEvent) { f(ev) }

// TestChatStreamEmitsProviderToolBeforeText 服务端工具的进度事件必须早于正文
// 上报：UI 按事件顺序追加片段，晚发就会让工具卡堆在回答之后（线上现象）。
//
// 实测 DeepSeek 的流顺序是 reasoning → call_started → call_completed →
// delta.content → 末尾的 server_tool_calls，这里按同样的顺序构造。
func TestChatStreamEmitsProviderToolBeforeText(t *testing.T) {
	events := []string{
		`{"choices":[{"delta":{"role":"assistant"}}]}`,
		`{"choices":[{"server_tool_event":{"type":"call_started","step":0,"call":{"index":0,"id":"srv_1","type":"deepseek_web_search","kind":"deep_search","action":{"type":"search","queries":["Linux 新闻"]}}}}]}`,
		`{"choices":[{"server_tool_event":{"type":"call_completed","step":0,"call":{"index":0,"id":"srv_1","status":"completed","sources":[{"url":"https://example.com/a","title":"A"}]}}}]}`,
		`{"choices":[{"delta":{"content":"本周 Linux 新闻如下。"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	// 记录事件到达顺序：provider.tool.start 必须全部早于 text.delta。
	var order []string
	sink := turnSinkFunc(func(ev types.TurnEvent) {
		if ev.Kind == types.EventProviderToolStart {
			var p types.ProviderToolPayload
			_ = ev.DecodePayload(&p)
			tag := "provider.start"
			if p.Done {
				tag = "provider.done"
			}
			order = append(order, tag)
			return
		}
		if ev.Kind == types.EventText {
			order = append(order, "text")
		}
	})
	ctx := types.WithTurnSink(context.Background(), sink)

	client := NewClient(Config{
		BaseURL: server.URL, Model: "deepseek-flash", Protocol: config.ProtocolOpenAI,
		BuiltinTools: []string{"deepseek_web_search"},
	}, &StreamHandler{})
	resp, err := client.Chat(ctx, []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "查新闻"}},
	}, nil)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}

	if len(order) == 0 || order[0] == "text" {
		t.Fatalf("服务端工具事件应先于正文，实际顺序 %v", order)
	}
	textAt := -1
	for i, tag := range order {
		if tag == "text" {
			textAt = i
			break
		}
	}
	if textAt < 0 {
		t.Fatalf("没有收到正文事件：%v", order)
	}
	for _, tag := range order[textAt:] {
		if tag != "text" {
			t.Fatalf("正文之后不应再有工具事件：%v", order)
		}
	}

	// 调用本身仍然要落在结果里（loop 据此写 tool 结果）。
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "srv_1" {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
	if !strings.Contains(resp.ToolCalls[0].ProviderOutput, "https://example.com/a") {
		t.Errorf("ProviderOutput 缺少来源：%q", resp.ToolCalls[0].ProviderOutput)
	}
}

// TestBuiltinToolSpecs_DialectRewritesWireName 请求体里的 type 名随方言变化，
// 而规范类型保持不变（能力判定与卡片识别依赖后者）。
func TestBuiltinToolSpecs_DialectRewritesWireName(t *testing.T) {
	tools := []string{"deepseek_web_search", "deepseek_read_url"}

	cases := []struct {
		name     string
		dialect  string
		baseURL  string
		wantType []string
	}{
		{
			name:     "中转自动改成短别名",
			dialect:  config.BuiltinDialectAuto,
			baseURL:  "http://127.0.0.1:3425/v1",
			wantType: []string{"web_search", "read_url"},
		},
		{
			name:     "官方端点保留规范名",
			dialect:  config.BuiltinDialectAuto,
			baseURL:  "https://api.deepseek.com/v1",
			wantType: []string{"deepseek_web_search", "deepseek_read_url"},
		},
		{
			name:     "显式 relay",
			dialect:  config.BuiltinDialectRelay,
			baseURL:  "https://api.deepseek.com/v1",
			wantType: []string{"web_search", "read_url"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := builtinToolSpecs(tools, tc.dialect, tc.baseURL)
			if len(got) != len(tc.wantType) {
				t.Fatalf("specs = %v, want %v", got, tc.wantType)
			}
			for i := range got {
				if got[i].Type != tc.wantType[i] {
					t.Fatalf("specs[%d].Type = %q, want %q", i, got[i].Type, tc.wantType[i])
				}
			}
		})
	}
}

// TestBuiltinToolSpecs_UnknownPassthrough 未收录的 type 原样透传。
func TestBuiltinToolSpecs_UnknownPassthrough(t *testing.T) {
	got := builtinToolSpecs([]string{"some_future_tool"}, config.BuiltinDialectRelay, "http://127.0.0.1:1")
	if len(got) != 1 || got[0].Type != "some_future_tool" {
		t.Fatalf("got %v", got)
	}
}

// TestBuildRequestBody_RelaySendsAlias 端到端确认请求体里发的是别名。
func TestBuildRequestBody_RelaySendsAlias(t *testing.T) {
	client := NewClient(Config{
		BaseURL: "http://127.0.0.1:3425/v1", Model: "deepseek-flash",
		Protocol: config.ProtocolOpenAI,
		// 方言留空：由 BaseURL 判定为中转。
		BuiltinTools: []string{"deepseek_web_search", "deepseek_read_url"},
	}, &StreamHandler{})
	raw, err := client.buildRequestBody(context.Background(), nil, nil, false)
	if err != nil {
		t.Fatalf("buildRequestBody: %v", err)
	}
	var body struct {
		Tools []struct {
			Type string `json:"type"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var types []string
	for _, tool := range body.Tools {
		types = append(types, tool.Type)
	}
	if len(types) != 2 || types[0] != "web_search" || types[1] != "read_url" {
		t.Fatalf("请求体 tools = %v, want [web_search read_url]", types)
	}
}

// TestLocalSearchToolNames_CoveragePerBuiltin 本地工具摘除范围随服务端能力变化。
//
// 关键约束：只开 deepseek 搜索（read_url 在部分中转上不真正开页）时，
// 绝不能连 web_fetch 一起摘——否则模型彻底失去读网页的能力。
func TestLocalSearchToolNames_CoveragePerBuiltin(t *testing.T) {
	cases := []struct {
		name     string
		builtin  []string
		wantDrop []string
	}{
		{"未启用", nil, nil},
		{"只开 DeepSeek 搜索", []string{"deepseek_web_search"}, []string{"websearch", "web_search"}},
		{"只开 DeepSeek 读取", []string{"deepseek_read_url"}, []string{"web_fetch", "webfetch", "fetch"}},
		{
			"搜索加读取",
			[]string{"deepseek_web_search", "deepseek_read_url"},
			[]string{"websearch", "web_search", "web_fetch", "webfetch", "fetch"},
		},
		{"OpenAI 搜索自带开页", []string{"web_search"}, []string{"websearch", "web_search", "web_fetch", "webfetch", "fetch"}},
		{"别名 read_url", []string{"read_url"}, []string{"web_fetch", "webfetch", "fetch"}},
		{"只开出图", []string{"image_generation"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LocalSearchToolNames(tc.builtin)
			if len(got) != len(tc.wantDrop) {
				t.Fatalf("got %v, want %v", got, tc.wantDrop)
			}
			for i := range got {
				if got[i] != tc.wantDrop[i] {
					t.Fatalf("got %v, want %v", got, tc.wantDrop)
				}
			}
		})
	}
}

// TestFilterLocalSearchTools_UsesCoverage 过滤结果与 LocalSearchToolNames 同口径。
func TestFilterLocalSearchTools_UsesCoverage(t *testing.T) {
	defs := []tools.ToolMetadata{
		{Name: "WebSearch"}, {Name: "web_fetch"}, {Name: "read"}, {Name: "bash"},
	}
	got, removed := FilterLocalSearchTools(defs, []string{"deepseek_web_search"})
	if len(removed) != 1 || removed[0] != "WebSearch" {
		t.Fatalf("removed = %v", removed)
	}
	if len(got) != 3 {
		t.Fatalf("剩余 = %d 项", len(got))
	}
	found := false
	for _, d := range got {
		if d.Name == "web_fetch" {
			found = true
		}
	}
	// 只开 DeepSeek 搜索时必须保留 web_fetch：read_url 在部分中转上
	// 接受参数却不真正开页，摘掉它会让模型彻底失去读网页的能力。
	if !found {
		t.Fatal("只开搜索时应保留 web_fetch")
	}
}
