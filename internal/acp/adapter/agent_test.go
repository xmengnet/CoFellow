package adapter

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// newTestAgent 建一个「写出去就丢弃」的适配层，避免测试里出现 nil 连接。
func newTestAgent(cfg Config) *Agent {
	return New(acp.NewConn(strings.NewReader(""), io.Discard), cfg)
}

func TestContentFromPrompt_TextOnly(t *testing.T) {
	content, display, rerr := contentFromPrompt([]acp.ContentBlock{acp.TextBlock("你好")})
	if rerr != nil {
		t.Fatalf("不应报错：%v", rerr)
	}
	if !content.IsText || content.Text != "你好" {
		t.Fatalf("纯文本应走 IsText 快路径：%+v", content)
	}
	if display != "你好" {
		t.Fatalf("展示文本 = %q", display)
	}
}

func TestContentFromPrompt_TextAndImage(t *testing.T) {
	content, display, rerr := contentFromPrompt([]acp.ContentBlock{
		acp.TextBlock("看图"),
		{Type: acp.ContentImage, Data: "AAAA", MIMEType: "image/jpeg"},
	})
	if rerr != nil {
		t.Fatalf("不应报错：%v", rerr)
	}
	if content.IsText {
		t.Fatal("带图片时不能走纯文本路径")
	}
	if len(content.Blocks) != 2 {
		t.Fatalf("内容块数 = %d", len(content.Blocks))
	}
	img := content.Blocks[1]
	if img.Type != types.BlockImage {
		t.Fatalf("第二块类型 = %q", img.Type)
	}
	if img.DataURL != "data:image/jpeg;base64,AAAA" {
		t.Fatalf("DataURL = %q", img.DataURL)
	}
	if display != "看图\n[图片]" {
		t.Fatalf("展示文本 = %q", display)
	}
}

func TestContentFromPrompt_ResourceLink(t *testing.T) {
	content, display, rerr := contentFromPrompt([]acp.ContentBlock{
		{Type: acp.ContentResourceLink, URI: "file:///p/a.go", Name: "a.go"},
	})
	if rerr != nil {
		t.Fatalf("不应报错：%v", rerr)
	}
	// 必须转成文本：模型层不认 resource_link，保留结构化块会让 @ 的文件消失。
	if !content.IsText || content.Text != "@a.go" {
		t.Fatalf("资源链接应转成 @ 文本：%+v", content)
	}
	if display != "@a.go" {
		t.Fatalf("展示文本 = %q", display)
	}
}

func TestContentFromPrompt_EmbeddedResourceText(t *testing.T) {
	content, _, rerr := contentFromPrompt([]acp.ContentBlock{
		{Type: acp.ContentResource, Resource: &acp.EmbeddedResource{URI: "file:///p/a.go", Text: "package a"}},
	})
	if rerr != nil {
		t.Fatalf("不应报错：%v", rerr)
	}
	if !content.IsText || content.Text != "package a" {
		t.Fatalf("内嵌文本资源应转成文本：%+v", content)
	}
}

func TestContentFromPrompt_IgnoresUnsupportedBlocks(t *testing.T) {
	// audio 未声明支持：忽略该块，但不能让整条 prompt 失败。
	content, display, rerr := contentFromPrompt([]acp.ContentBlock{
		acp.TextBlock("hi"),
		{Type: acp.ContentAudio, Data: "AAAA"},
	})
	if rerr != nil {
		t.Fatalf("不应报错：%v", rerr)
	}
	if !content.IsText || content.Text != "hi" {
		t.Fatalf("应保留文本块：%+v", content)
	}
	if display != "hi" {
		t.Fatalf("展示文本 = %q", display)
	}
}

func TestNormalizeCwd(t *testing.T) {
	if _, rerr := normalizeCwd(""); rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("空 cwd 应报参数错误：%+v", rerr)
	}
	if _, rerr := normalizeCwd("relative/path"); rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("相对 cwd 应报参数错误：%+v", rerr)
	}
	got, rerr := normalizeCwd("/tmp/../tmp/proj/")
	if rerr != nil {
		t.Fatalf("绝对路径不应报错：%v", rerr)
	}
	if got != "/tmp/proj" {
		t.Fatalf("cwd 未归一化：%q", got)
	}
}

func TestRequireInit_RejectsBeforeInitialize(t *testing.T) {
	a := newTestAgent(Config{})
	h := a.requireInit(a.handleSessionNew)

	_, rerr := h(context.Background(), json.RawMessage(`{"cwd":"/tmp"}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidRequest {
		t.Fatalf("initialize 之前应回 -32600，实际 %+v", rerr)
	}

	a.mu.Lock()
	a.initialized = true
	a.mu.Unlock()
	_, rerr = h(context.Background(), json.RawMessage(`{"cwd":"/tmp"}`))
	if rerr == nil || rerr.Code == acp.CodeInvalidRequest {
		t.Fatalf("initialize 之后不应再被拦：%+v", rerr)
	}
}

func TestHandlePrompt_UnknownSession(t *testing.T) {
	a := newTestAgent(Config{})
	_, rerr := a.handlePrompt(context.Background(), json.RawMessage(`{"sessionId":"sess_nope","prompt":[{"type":"text","text":"hi"}]}`))
	if rerr == nil || rerr.Code != acp.CodeResourceNotFound {
		t.Fatalf("未知会话应回 -32002，实际 %+v", rerr)
	}
	data, ok := rerr.Data.(map[string]string)
	if !ok || data["sessionId"] != "sess_nope" {
		t.Fatalf("错误 data 未携带 sessionId：%v", rerr.Data)
	}
}

func TestHandlePrompt_EmptyPromptRejected(t *testing.T) {
	a := newTestAgent(Config{})
	a.putSession(newSessionState("sess_1", "/tmp"))
	_, rerr := a.handlePrompt(context.Background(), json.RawMessage(`{"sessionId":"sess_1","prompt":[]}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("空 prompt 应回 -32602，实际 %+v", rerr)
	}
}

func TestHandleInitialize_NegotiatesVersion(t *testing.T) {
	a := newTestAgent(Config{Version: "9.9.9"})
	out, rerr := a.handleInitialize(context.Background(), json.RawMessage(`{"protocolVersion":1,"clientCapabilities":{}}`))
	if rerr != nil {
		t.Fatalf("initialize 失败：%v", rerr)
	}
	resp, ok := out.(acp.InitializeResponse)
	if !ok {
		t.Fatalf("响应类型 = %T", out)
	}
	if resp.ProtocolVersion != acp.ProtocolVersion {
		t.Fatalf("协议版本 = %d", resp.ProtocolVersion)
	}
	if resp.AgentInfo == nil || resp.AgentInfo.Version != "9.9.9" {
		t.Fatalf("agentInfo = %+v", resp.AgentInfo)
	}
	if !resp.AgentCapabilities.LoadSession {
		t.Fatal("应声明 loadSession")
	}
	if resp.AuthMethods == nil {
		t.Fatal("authMethods 必须是空数组而不是 nil")
	}
}

func TestHandleInitialize_RejectsBadVersion(t *testing.T) {
	a := newTestAgent(Config{})
	_, rerr := a.handleInitialize(context.Background(), json.RawMessage(`{"protocolVersion":0}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("非法协议版本应回 -32602，实际 %+v", rerr)
	}
}

func TestHandleSetConfigOption_UnknownConfig(t *testing.T) {
	a := newTestAgent(Config{})
	a.putSession(newSessionState("sess_1", "/tmp"))
	_, rerr := a.handleSetConfigOption(context.Background(), json.RawMessage(`{"sessionId":"sess_1","configId":"nope","value":"x"}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("未知配置项应回 -32602，实际 %+v", rerr)
	}
}

func TestHandleSetConfigOption_ModeUpdatesState(t *testing.T) {
	var gotMode string
	a := newTestAgent(Config{SetMode: func(_, mode string) { gotMode = mode }})
	a.putSession(newSessionState("sess_1", "/tmp"))

	out, rerr := a.handleSetConfigOption(context.Background(), json.RawMessage(`{"sessionId":"sess_1","configId":"mode","value":"yolo"}`))
	if rerr != nil {
		t.Fatalf("切换模式失败：%v", rerr)
	}
	if gotMode != "yolo" {
		t.Fatalf("SetMode 收到 %q", gotMode)
	}
	resp, ok := out.(acp.SetConfigOptionResponse)
	if !ok || len(resp.ConfigOptions) == 0 {
		t.Fatalf("应返回完整配置项：%+v", out)
	}
}

func TestHandleSetConfigOption_InvalidModeRejected(t *testing.T) {
	a := newTestAgent(Config{})
	a.putSession(newSessionState("sess_1", "/tmp"))
	_, rerr := a.handleSetConfigOption(context.Background(), json.RawMessage(`{"sessionId":"sess_1","configId":"mode","value":"nope"}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("未知模式应回 -32602，实际 %+v", rerr)
	}
}

func TestHandleSetConfigOption_ModelRequiresProviderSlashModel(t *testing.T) {
	a := newTestAgent(Config{})
	a.putSession(newSessionState("sess_1", "/tmp"))
	_, rerr := a.handleSetConfigOption(context.Background(), json.RawMessage(`{"sessionId":"sess_1","configId":"model","value":"gpt-5"}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("模型值缺 provider 前缀应回 -32602，实际 %+v", rerr)
	}
}

func TestConfigOptions_PlanOnlyWhenClientSupportsBoolean(t *testing.T) {
	a := newTestAgent(Config{SessionPlanEnabled: func(string) bool { return false }})

	// 客户端未声明 boolean 能力：不下发 plan 项。
	opts := a.configOptions(&sessionState{id: "sess_1"})
	for _, o := range opts {
		if o.ID == configIDPlan {
			t.Fatal("客户端未声明 boolean 能力时不应下发 plan 配置项")
		}
	}

	// 声明 boolean + elicitation 之后才下发（计划模式的批准走表单）。
	a.mu.Lock()
	a.clientCaps = acp.ClientCapabilities{
		Elicitation: &acp.ElicitationCapabilities{Form: &struct{}{}},
		Session: &acp.ClientSessionCapabilities{
			ConfigOptions: &acp.ClientConfigOptionsCapabilities{Boolean: &struct{}{}},
		},
	}
	a.mu.Unlock()
	opts = a.configOptions(&sessionState{id: "sess_1"})
	found := false
	for _, o := range opts {
		if o.ID == configIDPlan {
			found = true
			if o.Type != acp.ConfigTypeBoolean {
				t.Fatalf("plan 配置项类型 = %q", o.Type)
			}
		}
	}
	if !found {
		t.Fatal("声明 boolean 能力后应下发 plan 配置项")
	}
}

func TestConfigOptions_ThoughtLevel(t *testing.T) {
	var gotReasoning string
	a := newTestAgent(Config{
		ReasoningLevels: func(string) []string { return []string{"low", "medium", "high"} },
		SessionModel:    func(string) (string, string, string) { return "p1", "m1", "medium" },
		SetModel: func(_, provider, model, reasoning string) {
			if provider != "p1" || model != "m1" {
				t.Errorf("SetModel 收到 %s/%s", provider, model)
			}
			gotReasoning = reasoning
		},
	})
	st := newSessionState("sess_1", "/tmp")
	a.putSession(st)

	opts := a.configOptions(st)
	var thought *acp.ConfigOption
	for i := range opts {
		if opts[i].ID == configIDThoughtLevel {
			thought = &opts[i]
		}
	}
	if thought == nil {
		t.Fatalf("缺少 thought_level 配置项：%+v", opts)
	}
	if thought.Category != acp.CategoryThoughtLevel || thought.Type != acp.ConfigTypeSelect {
		t.Fatalf("配置项形态错误：%+v", thought)
	}
	if thought.CurrentValue != "medium" {
		t.Fatalf("当前档位 = %v，期望 medium", thought.CurrentValue)
	}
	// 首项是「默认」：会话没选档位时不能谎报成最低档。
	if len(thought.Options) != 4 || thought.Options[0].Value != "" {
		t.Fatalf("档位列表应以「默认」开头：%+v", thought.Options)
	}
	if thought.Options[3].Name != "高" {
		t.Fatalf("档位名错误：%+v", thought.Options)
	}

	// 切换档位
	if _, rerr := a.handleSetConfigOption(context.Background(), json.RawMessage(
		`{"sessionId":"sess_1","configId":"thought_level","value":"high"}`)); rerr != nil {
		t.Fatalf("切换档位失败：%+v", rerr)
	}
	if gotReasoning != "high" {
		t.Fatalf("SetModel 收到 reasoning=%q，期望 high", gotReasoning)
	}
}

func TestConfigOptions_NoThoughtLevelWhenModelCannotReason(t *testing.T) {
	// 模型不可调档时不暴露该项：选了没反应比没有更糟。
	a := newTestAgent(Config{
		ReasoningLevels: func(string) []string { return nil },
	})
	opts := a.configOptions(&sessionState{id: "sess_1"})
	for _, o := range opts {
		if o.ID == configIDThoughtLevel {
			t.Fatal("不可调档的模型不应暴露 thought_level")
		}
	}
}

func TestSetConfigOption_RejectsUnknownThoughtLevel(t *testing.T) {
	a := newTestAgent(Config{
		ReasoningLevels: func(string) []string { return []string{"low", "high"} },
		SessionModel:    func(string) (string, string, string) { return "p1", "m1", "low" },
		SetModel:        func(string, string, string, string) {},
	})
	a.putSession(newSessionState("sess_1", "/tmp"))

	_, rerr := a.handleSetConfigOption(context.Background(), json.RawMessage(
		`{"sessionId":"sess_1","configId":"thought_level","value":"max"}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("不支持的档位应回 -32602，实际 %+v", rerr)
	}
}

func TestSetConfigOption_ModeReflectedInResponse(t *testing.T) {
	// 回归：SetMode 只改内存态，configOptions 却读会话记录 → 客户端刚切完
	// 又收到旧值，表现为「改了没反应」。
	mode := "guarded"
	a := newTestAgent(Config{
		SessionMode: func(string) string { return mode },
		SetMode:     func(_, m string) { mode = m },
	})
	a.putSession(newSessionState("sess_1", "/tmp"))

	out, rerr := a.handleSetConfigOption(context.Background(), json.RawMessage(
		`{"sessionId":"sess_1","configId":"mode","value":"yolo"}`))
	if rerr != nil {
		t.Fatalf("切换模式失败：%+v", rerr)
	}
	resp := out.(acp.SetConfigOptionResponse)
	for _, o := range resp.ConfigOptions {
		if o.ID == configIDMode {
			if o.CurrentValue != "yolo" {
				t.Fatalf("响应里的当前模式 = %v，期望 yolo", o.CurrentValue)
			}
			return
		}
	}
	t.Fatal("响应里没有 mode 配置项")
}

func TestConfigOptions_PlanRequiresElicitation(t *testing.T) {
	// 计划模式的批准走 elicitation 表单：客户端不支持表单时不能暴露该项，
	// 否则用户开了计划模式，模型提交方案后整轮挂死等一个来不了的批准。
	a := newTestAgent(Config{SessionPlanEnabled: func(string) bool { return false }})

	hasPlan := func() bool {
		for _, o := range a.configOptions(&sessionState{id: "sess_1"}) {
			if o.ID == configIDPlan {
				return true
			}
		}
		return false
	}

	// 声明了 boolean 但没声明 elicitation：不暴露。
	a.mu.Lock()
	a.clientCaps = acp.ClientCapabilities{
		Session: &acp.ClientSessionCapabilities{
			ConfigOptions: &acp.ClientConfigOptionsCapabilities{Boolean: &struct{}{}},
		},
	}
	a.mu.Unlock()
	if hasPlan() {
		t.Fatal("客户端不支持 elicitation 时不应暴露计划模式")
	}

	// 两者都声明：暴露。
	a.mu.Lock()
	a.clientCaps.Elicitation = &acp.ElicitationCapabilities{Form: &struct{}{}}
	a.mu.Unlock()
	if !hasPlan() {
		t.Fatal("声明 elicitation 后应暴露计划模式")
	}
}
