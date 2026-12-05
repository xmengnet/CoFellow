package ui

import (
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// mustTurnPayload 把事件 payload 序列化成 TurnEvent.Payload。
func mustTurnPayload(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return raw
}

// TestApplyTurnEvent_ProviderToolStartPlacesCardBeforeText 覆盖内置搜索卡的排序 bug。
//
// 现场：开了服务端联网（DeepSeek 的 server_tool_calls）时，搜索卡会落在回答正文
// 之后，用户看到「先回答、后检索」；切走会话再回来（走历史重建）又变正常。
//
// 成因：模型客户端在流式过程中发出 provider.tool.start（DeepSeek 的
// call_started 实测早于 delta.content），但 UI 的事件分派从来没有处理这个事件。
// 卡片只能等 tool.end 时由 UpsertToolEnd 补建，而补建一律追加到末尾——那时
// 正文早已写进 parts。历史重建会把服务端调用放在正文之前，于是同一个历史
// 在实时路径与历史路径上呈现出两种顺序，这正是「切个会话就正常」的来源。
func TestApplyTurnEvent_ProviderToolStartPlacesCardBeforeText(t *testing.T) {
	app, sessionID, m := newTurnEventTestApp(t)

	// 流式顺序与 DeepSeek 实测一致：call_started 先到，正文后到。
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessionID,
		Kind:      types.EventProviderToolStart,
		Payload: mustTurnPayload(t, types.ProviderToolPayload{
			ID: "srv_1", Name: "web_search", Input: `{"queries":["linux"]}`, Done: false,
		}),
	})
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessionID,
		Kind:      types.EventText,
		Payload:   mustTurnPayload(t, types.DeltaPayload{Text: "本周 Linux 新闻如下。"}),
	})

	got := partOrder(m)
	if len(got) != 2 || got[0] != "srv_1" || got[1] != "text" {
		t.Fatalf("片段顺序 = %v，want [srv_1 text]（搜索卡应排在正文之前）", got)
	}
}

// TestApplyTurnEvent_ProviderToolStartThenEndSameCard 开始与结算必须落在同一张卡上。
//
// start 已经建过卡之后，tool.end 只能原地结算，不能再补一张：
// 同一次调用出现两张卡是本轮里最容易复发的重复渲染。
func TestApplyTurnEvent_ProviderToolStartThenEndSameCard(t *testing.T) {
	app, sessionID, m := newTurnEventTestApp(t)

	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessionID,
		Kind:      types.EventProviderToolStart,
		Payload: mustTurnPayload(t, types.ProviderToolPayload{
			ID: "srv_1", Name: "web_search", Done: false,
		}),
	})
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessionID,
		Kind:      types.EventText,
		Payload:   mustTurnPayload(t, types.DeltaPayload{Text: "答案。"}),
	})
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessionID,
		Kind:      types.EventToolEnd,
		Payload: mustTurnPayload(t, types.ToolEndPayload{
			CallID: "srv_1", Name: "web_search", Output: "搜索结果若干",
		}),
	})

	got := partOrder(m)
	if len(got) != 2 {
		t.Fatalf("片段 = %v，want 两个（一张搜索卡 + 一段正文）", got)
	}
	tool := findToolPart(m, "srv_1")
	if tool == nil || tool.Tool == nil {
		t.Fatal("search card missing")
	}
	if tool.Tool.State != types.ToolStateCompleted {
		t.Fatalf("工具卡状态 = %v，want completed", tool.Tool.State)
	}
	if tool.Tool.Output != "搜索结果若干" {
		t.Fatalf("工具卡输出 = %q，want 搜索结果若干", tool.Tool.Output)
	}
}

// newTurnEventTestApp 构造一个最小可用的 ChatApp：一条活跃的 assistant 消息，
// 事件按 sessionID 路由到它。dispatcher 同步执行，断言可直接读消息。
func newTurnEventTestApp(t *testing.T) (*ChatApp, string, *ChatMessageItem) {
	t.Helper()
	const sessionID = "sess_provider_order"
	app := &ChatApp{}
	app.Dispatcher = func(fn func()) { fn() }
	msg := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	app.CurrentSession = &session.Session{ID: sessionID}
	app.Messages = []*ChatMessageItem{msg}
	app.activeAssist = map[string]*ChatMessageItem{sessionID: msg}
	app.activeAssistMsg = msg
	return app, sessionID, msg
}

// TestProviderToolOrder_ParityAcrossPaths 实时路径与历史重建必须给出同一顺序。
//
// 这是本次 bug 的守门测试：同一个服务端搜索，实时渲染走 provider.tool.start，
// 切回会话走 hydrateMessages。两条路径任何一条把卡片放错位置，用户就会看到
// 「切个会话顺序就变了」。
func TestProviderToolOrder_ParityAcrossPaths(t *testing.T) {
	app, sessionID, live := newTurnEventTestApp(t)

	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessionID,
		Kind:      types.EventProviderToolStart,
		Payload: mustTurnPayload(t, types.ProviderToolPayload{
			ID: "srv_1", Name: "web_search", Done: true, Output: "结果",
		}),
	})
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessionID,
		Kind:      types.EventText,
		Payload:   mustTurnPayload(t, types.DeltaPayload{Text: "本周 Linux 新闻如下。"}),
	})
	liveOrder := partOrder(live)

	// 同一段历史（服务端调用 + 正文）走历史重建。
	flag := true
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("查一下 Linux 新闻")},
		{
			Role: types.RoleAssistant,
			ToolCalls: []types.ModelToolCall{{
				ID: "srv_1", Name: "web_search", ProviderExecuted: &flag,
			}},
			Content: types.NewTextContent("本周 Linux 新闻如下。"),
		},
	}
	hydrated := hydrateMessages(history, hydrateOptions{})
	if len(hydrated) == 0 {
		t.Fatal("hydrateMessages returned nothing")
	}
	hydratedOrder := partOrder(hydrated[len(hydrated)-1])

	if len(liveOrder) != len(hydratedOrder) {
		t.Fatalf("实时顺序 = %v，历史顺序 = %v", liveOrder, hydratedOrder)
	}
	for i := range liveOrder {
		if liveOrder[i] != hydratedOrder[i] {
			t.Fatalf("两条路径顺序不一致：实时 %v，历史 %v", liveOrder, hydratedOrder)
		}
	}
}
