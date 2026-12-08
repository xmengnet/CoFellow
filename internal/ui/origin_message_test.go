package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 带来源的用户消息不能走「改完重新生成」：替别人重写请求没有意义。
func TestCanEditUserMessage_FalseForOrigin(t *testing.T) {
	// 可编辑的前提是「这条消息真的在落盘历史里可定位」：按 ID 判定，
	// 因此夹具必须给出真实历史，而不是只填一个 SourceIndex。
	app := &ChatApp{CurrentSession: &session.Session{
		ID: "s1",
		Messages: []types.ModelMessage{
			{ID: "m0", Role: types.RoleAssistant, Content: types.NewTextContent("答")},
			{ID: "m1", Role: types.RoleUser, Content: types.NewTextContent("问")},
			{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent("伙伴说的")},
		},
	}}
	plain := &ChatMessageItem{Role: types.RoleUser, SourceIndex: 1, SourceID: "m1"}
	if !app.canEditUserMessage(plain) {
		t.Fatal("普通用户消息应当可编辑")
	}
	app.Messages = []*ChatMessageItem{plain}
	if !app.isLatestUserMessage(plain) {
		t.Fatal("plain 应当是最新用户消息")
	}
	shared := &ChatMessageItem{
		Role:        types.RoleUser,
		SourceIndex: 2,
		SourceID:    "m2",
		Origin:      &types.MessageOrigin{Kind: types.OriginKindBuddyDispatch, SessionID: "s0"},
	}
	if app.canEditUserMessage(shared) {
		t.Fatal("带来源的消息不该可编辑")
	}

	// 尚未落盘的消息（历史里找不到对应 ID）没有可截断的会话历史，不可编辑。
	pending := &ChatMessageItem{Role: types.RoleUser, SourceIndex: -1}
	if app.canEditUserMessage(pending) {
		t.Fatal("未落盘的消息不可编辑")
	}
}

// hydrate 必须把来源从内核消息复制到 UI 行，否则切回会话就退回用户气泡。
func TestHydrate_CarriesOrigin(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.mu.Lock()
	app.hydrateMessagesLocked([]types.ModelMessage{
		{
			Role:    types.RoleUser,
			Content: types.NewTextContent("伙伴说的"),
			Origin: &types.MessageOrigin{
				Kind:         types.OriginKindBuddyDispatch,
				SessionID:    "sess_buddy",
				SessionTitle: "小满",
				BuddyID:      "buddy_1",
				BuddyName:    "小满",
			},
		},
		{Role: types.RoleUser, Content: types.NewTextContent("我自己说的")},
	})
	msgs := app.Messages
	app.mu.Unlock()

	if len(msgs) != 2 {
		t.Fatalf("hydrate 产出 %d 条, want 2", len(msgs))
	}
	if msgs[0].Origin == nil || msgs[0].Origin.Kind != types.OriginKindBuddyDispatch {
		t.Fatalf("来源未随历史回填: %+v", msgs[0].Origin)
	}
	if msgs[1].Origin != nil {
		t.Fatalf("普通消息不该有来源: %+v", msgs[1].Origin)
	}
}

// 来源卡头部文案：伙伴名优先，缺失时退回标题快照，再退回通用文案。
func TestOriginCardLabels(t *testing.T) {
	cases := []struct {
		name  string
		in    *types.MessageOrigin
		label string
	}{
		{"伙伴名优先", &types.MessageOrigin{Kind: types.OriginKindBuddyDispatch, BuddyName: "小满", SessionTitle: "别处"}, "小满"},
		{"退回标题", &types.MessageOrigin{Kind: types.OriginKindBuddyDispatch, SessionTitle: "主会话"}, "主会话"},
		{"通用文案", &types.MessageOrigin{Kind: types.OriginKindBuddyDispatch}, "伙伴派来的任务"},
		{"回报带任务名", &types.MessageOrigin{Kind: types.OriginKindBuddyReport, SessionTitle: "修复登录"}, "任务「修复登录」"},
		{"回报无名", &types.MessageOrigin{Kind: types.OriginKindBuddyReport}, "任务回报"},
		{"未知类别", &types.MessageOrigin{Kind: "future"}, "来自其他会话"},
	}
	for _, tc := range cases {
		if got, _ := originCardLabels(tc.in); got != tc.label {
			t.Fatalf("%s: label = %q, want %q", tc.name, got, tc.label)
		}
	}
	if label, _ := originCardLabels(nil); label != "" {
		t.Fatalf("nil 来源不该有文案: %q", label)
	}
}
