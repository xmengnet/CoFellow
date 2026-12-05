package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestHydrateMessages_ProviderToolBeforeText 历史重建必须按真实顺序摆片段：
// 服务端已执行的调用（服务端联网）在正文之前，客户端工具调用在正文之后。
//
// 这个不对称来自协议：DeepSeek 的流先到 call_started/call_completed，
// 后到 delta.content，模型是先检索再作答。早期实现统一「先正文再工具」，
// 切回会话/伙伴会话时服务端搜索卡就全堆在回答后面（线上现象）。
func TestHydrateMessages_ProviderToolBeforeText(t *testing.T) {
	flag := true
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "查新闻"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "本周 Linux 新闻如下。"},
			ToolCalls: []types.ModelToolCall{
				{ID: "srv_1", Name: "web_search", ProviderExecuted: &flag, ProviderOutput: "搜索"},
				{ID: "srv_2", Name: "web_fetch", ProviderExecuted: &flag, ProviderOutput: "抓取"},
				{ID: "fn_1", Name: "read"},
			},
		},
		{Role: types.RoleTool, ToolCallID: "fn_1", Content: types.ModelMessageContent{IsText: true, Text: "文件内容"}},
	}

	msgs := hydrateMessages(history, hydrateOptions{})
	if len(msgs) < 2 {
		t.Fatalf("消息数 = %d，want ≥2", len(msgs))
	}
	assist := msgs[len(msgs)-1]

	// 期望顺序：srv_1 → srv_2 → text → fn_1
	var kinds []string
	for _, p := range assist.Parts {
		switch p.Kind {
		case PartText:
			kinds = append(kinds, "text")
		case PartTool:
			kinds = append(kinds, p.Tool.ToolCallID)
		}
	}
	want := []string{"srv_1", "srv_2", "text", "fn_1"}
	if len(kinds) != len(want) {
		t.Fatalf("片段 = %v，want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("片段顺序 = %v，want %v（服务端调用应在正文之前）", kinds, want)
		}
	}
}

// TestHydrateMessages_TextOnlyUnchanged 没有服务端调用时行为不变：
// 正文仍在客户端工具调用之前。
func TestHydrateMessages_TextOnlyUnchanged(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "读文件"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "我来读一下。"},
			ToolCalls: []types.ModelToolCall{
				{ID: "fn_1", Name: "read"},
			},
		},
		{Role: types.RoleTool, ToolCallID: "fn_1", Content: types.ModelMessageContent{IsText: true, Text: "内容"}},
	}
	msgs := hydrateMessages(history, hydrateOptions{})
	assist := msgs[len(msgs)-1]
	var kinds []string
	for _, p := range assist.Parts {
		if p.Kind == PartText {
			kinds = append(kinds, "text")
		} else if p.Kind == PartTool {
			kinds = append(kinds, p.Tool.ToolCallID)
		}
	}
	want := []string{"text", "fn_1"}
	for i := range want {
		if i >= len(kinds) || kinds[i] != want[i] {
			t.Fatalf("片段顺序 = %v，want %v", kinds, want)
		}
	}
}
