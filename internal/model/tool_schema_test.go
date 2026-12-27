package model

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归「工具定义里的 parameters 不能为 null」。
//
// 背景（2026-11-28 用户报 opendesign/deepseek-v4.1-flash-eco 稳定 400、
// 而其它供应商的同款模型正常）：CronList / EnterPlanMode / OffPeakList 三个
// 无参工具的 Metadata 没写 Parameters，序列化后是 `"parameters": null`。
// 上游把 tools[] 里任何一项的非法 schema 当成整个请求的校验失败，
// 于是一句「你好」都发不出去——与用哪个模型无关，只与这批工具定义有关。
//
// 三个协议都要兜住，所以逐协议断言线上 wire 形态，而不是断言 toolParameters 本身：
// 只要有人在构造工具定义时绕过它、又漏了 nil 判断，测试就会红。

// noParamTool 模拟「Metadata 不写 Parameters」的无参工具。
func noParamToolDefs() []tools.ToolMetadata {
	return []tools.ToolMetadata{
		{Name: "CronList", Description: "列出计划任务", ReadOnly: true},
		{Name: "read", Description: "读文件", Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"path": map[string]any{"type": "string"}},
		}},
	}
}

// assertParametersObject 断言某工具定义的 parameters 是非 null 的 object schema。
func assertParametersObject(t *testing.T, toolName string, schema any) {
	t.Helper()
	if schema == nil {
		t.Fatalf("%s: parameters 为 null，上游会拒绝整个请求", toolName)
	}
	m, ok := schema.(map[string]any)
	if !ok {
		t.Fatalf("%s: parameters 不是对象，实际 %T", toolName, schema)
	}
	if m["type"] != "object" {
		t.Fatalf("%s: parameters.type = %v, want object", toolName, m["type"])
	}
	if _, ok := m["properties"]; !ok {
		t.Fatalf("%s: parameters 缺少 properties（空参工具也要显式声明）", toolName)
	}
}

func TestChatCompletionsToolParametersNeverNull(t *testing.T) {
	c := NewClient(Config{BaseURL: "http://example.invalid", Model: "m"}, nil)
	raw, err := c.buildRequestBody(context.Background(), 
		[]types.ModelMessage{{Role: types.RoleUser, Content: types.ModelMessageContent{Text: "hi"}}},
		noParamToolDefs(), true,
	)
	if err != nil {
		t.Fatalf("buildRequestBody: %v", err)
	}

	var body struct {
		Tools []struct {
			Function struct {
				Name       string `json:"name"`
				Parameters any    `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("解码请求体: %v", err)
	}
	if len(body.Tools) != 2 {
		t.Fatalf("tools 数量 = %d, want 2", len(body.Tools))
	}
	for _, tool := range body.Tools {
		assertParametersObject(t, tool.Function.Name, tool.Function.Parameters)
	}
}

func TestResponsesToolParametersNeverNull(t *testing.T) {
	c := NewResponsesClient(Config{
		BaseURL:  "http://example.invalid",
		Model:    "m",
		Protocol: config.ProtocolResponses,
	}, nil)
	raw, err := c.buildRequestBody(context.Background(), 
		[]types.ModelMessage{{Role: types.RoleUser, Content: types.ModelMessageContent{Text: "hi"}}},
		noParamToolDefs(),
	)
	if err != nil {
		t.Fatalf("buildRequestBody: %v", err)
	}

	var body struct {
		Tools []struct {
			Name       string `json:"name"`
			Parameters any    `json:"parameters"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("解码请求体: %v", err)
	}
	if len(body.Tools) != 2 {
		t.Fatalf("tools 数量 = %d, want 2", len(body.Tools))
	}
	for _, tool := range body.Tools {
		assertParametersObject(t, tool.Name, tool.Parameters)
	}
}

func TestAnthropicToolParametersNeverNull(t *testing.T) {
	c := NewAnthropicClient(Config{
		BaseURL:  "http://example.invalid",
		Model:    "claude-x",
		Protocol: config.ProtocolAnthropic,
	}, nil)
	raw, err := c.buildRequestBody(context.Background(), 
		[]types.ModelMessage{{Role: types.RoleUser, Content: types.ModelMessageContent{Text: "hi"}}},
		noParamToolDefs(),
	)
	if err != nil {
		t.Fatalf("buildRequestBody: %v", err)
	}

	var body struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema any    `json:"input_schema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("解码请求体: %v", err)
	}
	if len(body.Tools) != 2 {
		t.Fatalf("tools 数量 = %d, want 2", len(body.Tools))
	}
	for _, tool := range body.Tools {
		assertParametersObject(t, tool.Name, tool.InputSchema)
	}
}
