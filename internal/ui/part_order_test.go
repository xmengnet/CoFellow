package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// partOrder 返回片段顺序的简写：text / <callID>。
func partOrder(m *ChatMessageItem) []string {
	var out []string
	for _, p := range m.Parts {
		switch p.Kind {
		case PartText:
			out = append(out, "text")
		case PartTool:
			out = append(out, p.Tool.ToolCallID)
		}
	}
	return out
}

func assertOrder(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("片段 = %v，want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("片段顺序 = %v，want %v", got, want)
		}
	}
}

// TestInsertToolPartByKind_ProviderBeforeText 服务端调用必须插在正文之前。
// 轮末补卡若一律 append，卡片会落到回答之后；切走会话再回来（历史重建）
// 又是正确顺序，同一个历史出现两种排法。
func TestInsertToolPartByKind_ProviderBeforeText(t *testing.T) {
	flag := true
	m := &ChatMessageItem{Role: types.RoleAssistant}
	appendText(m, "本周 Linux 新闻如下。")

	insertToolPartByKind(m, MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{ToolCallID: "srv_1"}},
		types.ModelToolCall{ID: "srv_1", Name: "web_search", ProviderExecuted: &flag})

	assertOrder(t, partOrder(m), []string{"srv_1", "text"})
}

// TestInsertToolPartByKind_ClientAfterText 客户端工具仍排在正文之后。
func TestInsertToolPartByKind_ClientAfterText(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	appendText(m, "我来读一下。")

	insertToolPartByKind(m, MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{ToolCallID: "fn_1"}},
		types.ModelToolCall{ID: "fn_1", Name: "read"})

	assertOrder(t, partOrder(m), []string{"text", "fn_1"})
}

// TestInsertToolPartByKind_NoTextYet 还没有正文时追加到末尾（后面会有正文接上）。
func TestInsertToolPartByKind_NoTextYet(t *testing.T) {
	flag := true
	m := &ChatMessageItem{Role: types.RoleAssistant}
	insertToolPartByKind(m, MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{ToolCallID: "srv_1"}},
		types.ModelToolCall{ID: "srv_1", ProviderExecuted: &flag})
	assertOrder(t, partOrder(m), []string{"srv_1"})
}

// TestSyncTurnPartsFromHistory_ProviderBeforeText 轮末从历史还原时，
// 顺序必须与 hydrateMessages 一致。
func TestSyncTurnPartsFromHistory_ProviderBeforeText(t *testing.T) {
	flag := true
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "查新闻"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "本周新闻如下。"},
			ToolCalls: []types.ModelToolCall{
				{ID: "srv_1", Name: "web_search", ProviderExecuted: &flag},
				{ID: "fn_1", Name: "read"},
			},
		},
	}

	assist := &ChatMessageItem{Role: types.RoleAssistant}
	syncTurnPartsFromHistory(assist, history, 0)
	assertOrder(t, partOrder(assist), []string{"srv_1", "text", "fn_1"})
}

// TestPartOrderParityAcrossPaths 同一个历史在三条路径下必须排出一致的顺序：
// 历史重建（hydrateMessages）、轮末还原（syncTurnPartsFromHistory）、
// 以及轮末补卡（insertToolPartByKind）。任何一处用了别的口径，用户就会看到
// 「轮次结束时在下面、切个会话又正常」。
func TestPartOrderParityAcrossPaths(t *testing.T) {
	flag := true
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "查"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "答案。"},
			ToolCalls: []types.ModelToolCall{
				{ID: "srv_1", Name: "web_search", ProviderExecuted: &flag},
			},
		},
	}

	// 路径一：历史重建
	hydrated := hydrateMessages(history, hydrateOptions{})
	fromHydrate := partOrder(hydrated[len(hydrated)-1])

	// 路径二：轮末从历史还原
	assist := &ChatMessageItem{Role: types.RoleAssistant}
	syncTurnPartsFromHistory(assist, history, 0)
	fromSync := partOrder(assist)

	assertOrder(t, fromHydrate, []string{"srv_1", "text"})
	assertOrder(t, fromSync, fromHydrate)
}
