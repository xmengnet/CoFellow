package acp

import (
	"encoding/json"
	"testing"
)

// decode 把值序列化后再解成 map，便于断言「实际发出去的 JSON 长什么样」。
func decode(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("反序列化失败：%v", err)
	}
	return m
}

func TestToolCall_Marshal_MatchesSchema(t *testing.T) {
	m := decode(t, NewToolCall("call_1", "读取 main.go", "read", ToolKindRead, ToolStatusPending))

	want := map[string]any{
		"sessionUpdate": UpdateToolCall,
		"toolCallId":    "call_1",
		"title":         "读取 main.go",
		"name":          "read",
		"kind":          "read",
		"status":        "pending",
	}
	for k, v := range want {
		if m[k] != v {
			t.Fatalf("字段 %s = %v，期望 %v（完整：%v）", k, m[k], v, m)
		}
	}
}

func TestToolCallUpdate_OmitsUnsetFields(t *testing.T) {
	up := NewToolCallUpdate("call_1", ToolStatusCompleted)
	up.Content = []ToolCallContent{TextToolContent("done")}
	m := decode(t, up)

	if m["sessionUpdate"] != UpdateToolCallUpdate {
		t.Fatalf("判别值错误：%v", m["sessionUpdate"])
	}
	for _, absent := range []string{"title", "name", "kind", "locations", "rawInput", "rawOutput"} {
		if _, ok := m[absent]; ok {
			t.Fatalf("增量更新不应带未设置的字段 %q：%v", absent, m)
		}
	}
	if m["status"] != ToolStatusCompleted {
		t.Fatalf("status = %v", m["status"])
	}
}

func TestDiffToolContent_OldTextNilOmitted(t *testing.T) {
	// 新建文件：oldText 省略。
	m := decode(t, DiffToolContent("/p/a.go", nil, "package a\n"))
	if _, ok := m["oldText"]; ok {
		t.Fatalf("新建文件不应带 oldText：%v", m)
	}
	if m["type"] != ToolContentDiff || m["path"] != "/p/a.go" || m["newText"] != "package a\n" {
		t.Fatalf("diff 内容块字段错误：%v", m)
	}

	// 清空文件：oldText 是空串，必须显式出现（与「省略」语义不同）。
	empty := ""
	m2 := decode(t, DiffToolContent("/p/b.go", &empty, ""))
	if v, ok := m2["oldText"]; !ok || v != "" {
		t.Fatalf("空文件应显式带 oldText=\"\"：%v", m2)
	}
}

func TestMessageChunk_ContentIsObject(t *testing.T) {
	m := decode(t, NewMessageChunk(UpdateAgentMessageChunk, "msg_1", TextBlock("hi")))
	content, ok := m["content"].(map[string]any)
	if !ok {
		t.Fatalf("消息块的 content 必须是对象，实际 %T", m["content"])
	}
	if content["type"] != ContentText || content["text"] != "hi" {
		t.Fatalf("content 字段错误：%v", content)
	}
	if m["messageId"] != "msg_1" {
		t.Fatalf("messageId = %v", m["messageId"])
	}
}

func TestSessionUpdateParams_WrapsVariant(t *testing.T) {
	p := SessionUpdateParams{
		SessionID: "sess_1",
		Update:    NewMessageChunk(UpdateAgentThoughtChunk, "msg_t", TextBlock("thinking")),
	}
	m := decode(t, p)
	if m["sessionId"] != "sess_1" {
		t.Fatalf("sessionId = %v", m["sessionId"])
	}
	up, ok := m["update"].(map[string]any)
	if !ok {
		t.Fatalf("update 必须是对象：%T", m["update"])
	}
	if up["sessionUpdate"] != UpdateAgentThoughtChunk {
		t.Fatalf("update.sessionUpdate = %v", up["sessionUpdate"])
	}
}

func TestInitializeResponse_EmptyAuthMethodsIsArray(t *testing.T) {
	// authMethods 必须是 []，不能是 null：客户端会直接遍历它。
	raw, err := json.Marshal(InitializeResponse{
		ProtocolVersion: ProtocolVersion,
		AgentInfo:       &Implementation{Name: "cofellow", Version: "0.0.0"},
		AuthMethods:     []AuthMethod{},
	})
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("反序列化失败：%v", err)
	}
	arr, ok := m["authMethods"].([]any)
	if !ok || len(arr) != 0 {
		t.Fatalf("authMethods 应为空数组，实际 %v", m["authMethods"])
	}
}

func TestAgentCapabilities_OmittedMeansUnsupported(t *testing.T) {
	// 只声明 loadSession 时，其余能力字段必须完全不出现在 JSON 里。
	m := decode(t, AgentCapabilities{LoadSession: true})
	if m["loadSession"] != true {
		t.Fatalf("loadSession = %v", m["loadSession"])
	}
	for _, absent := range []string{"promptCapabilities", "mcpCapabilities", "sessionCapabilities", "auth"} {
		if _, ok := m[absent]; ok {
			t.Fatalf("未声明能力不应出现 %q：%v", absent, m)
		}
	}
}

func TestPermissionOutcome_SelectedAndCancelled(t *testing.T) {
	m := decode(t, RequestPermissionResponse{Outcome: PermissionOutcome{Outcome: OutcomeSelected, OptionID: "allow-once"}})
	out := m["outcome"].(map[string]any)
	if out["outcome"] != OutcomeSelected || out["optionId"] != "allow-once" {
		t.Fatalf("selected 结果错误：%v", out)
	}

	m2 := decode(t, RequestPermissionResponse{Outcome: PermissionOutcome{Outcome: OutcomeCancelled}})
	out2 := m2["outcome"].(map[string]any)
	if out2["outcome"] != OutcomeCancelled {
		t.Fatalf("cancelled 结果错误：%v", out2)
	}
	if _, ok := out2["optionId"]; ok {
		t.Fatalf("cancelled 不应带 optionId：%v", out2)
	}
}

func TestPlanUpdate_EntriesShape(t *testing.T) {
	m := decode(t, NewPlanUpdate([]PlanEntry{
		{Content: "读取配置", Priority: PlanPriorityHigh, Status: PlanStatusCompleted},
		{Content: "改代码", Priority: PlanPriorityMedium, Status: PlanStatusInProgress},
	}))
	entries, ok := m["entries"].([]any)
	if !ok || len(entries) != 2 {
		t.Fatalf("entries 形状错误：%v", m["entries"])
	}
	first := entries[0].(map[string]any)
	if first["content"] != "读取配置" || first["priority"] != "high" || first["status"] != "completed" {
		t.Fatalf("第一条计划错误：%v", first)
	}
}

func TestConfigOption_CurrentValueKeepsType(t *testing.T) {
	// select 的 currentValue 是字符串，boolean 的是布尔——不能被统一成字符串。
	sel := decode(t, ConfigOption{ID: "model", Name: "模型", Type: ConfigTypeSelect, CurrentValue: "openai/gpt-5"})
	if sel["currentValue"] != "openai/gpt-5" {
		t.Fatalf("select currentValue = %v", sel["currentValue"])
	}
	bo := decode(t, ConfigOption{ID: "plan", Name: "计划模式", Type: ConfigTypeBoolean, CurrentValue: true})
	if bo["currentValue"] != true {
		t.Fatalf("boolean currentValue = %v", bo["currentValue"])
	}
}

func TestContentBlock_ResourceLinkRoundTrip(t *testing.T) {
	in := ContentBlock{Type: ContentResourceLink, URI: "file:///p/a.go", Name: "a.go"}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	var out ContentBlock
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("反序列化失败：%v", err)
	}
	if out.Type != ContentResourceLink || out.URI != in.URI || out.Name != in.Name {
		t.Fatalf("往返丢字段：%+v", out)
	}
}

func TestError_SessionNotFoundCarriesSessionID(t *testing.T) {
	e := ErrSessionNotFound("sess_42")
	if e.Code != CodeResourceNotFound {
		t.Fatalf("错误码 = %d", e.Code)
	}
	data, ok := e.Data.(map[string]string)
	if !ok || data["sessionId"] != "sess_42" {
		t.Fatalf("data 未携带 sessionId：%v", e.Data)
	}
}
