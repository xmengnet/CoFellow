package session

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 来源说明只在模型可见投影上前置，落盘正文必须保持干净
// （docs/kernel/cross-session-message-origin-spec.md §4.2）。
func TestWithOriginWireNotes_PrefixesOnlySourcedUserMessages(t *testing.T) {
	dispatch := &types.MessageOrigin{
		Kind:         types.OriginKindBuddyDispatch,
		SessionID:    "sess_buddy",
		SessionTitle: "小满",
		BuddyID:      "buddy_1",
		BuddyName:    "小满",
	}
	report := &types.MessageOrigin{Kind: types.OriginKindBuddyReport, SessionID: "sess_task"}

	in := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("我自己说的")},
		{Role: types.RoleUser, Content: types.NewTextContent("把登录接口修一下"), Origin: dispatch},
		{Role: types.RoleAssistant, Content: types.NewTextContent("好的")},
		{Role: types.RoleUser, Content: types.NewTextContent("修好了"), Origin: report},
	}
	out := WithOriginWireNotes(in)

	if len(out) != len(in) {
		t.Fatalf("长度变了: %d -> %d", len(in), len(out))
	}

	// 用户亲手输入的消息一字不改。
	if got := out[0].Content.Text; got != "我自己说的" {
		t.Fatalf("无来源消息被改写: %q", got)
	}
	// 带来源的 user 消息前置说明，且保留原文。
	if !strings.HasPrefix(out[1].Content.Text, OriginWireNotePrefix) {
		t.Fatalf("派活消息缺少来源前缀: %q", out[1].Content.Text)
	}
	if !strings.Contains(out[1].Content.Text, "buddy_id: buddy_1") {
		t.Fatalf("派活来源缺少伙伴 id: %q", out[1].Content.Text)
	}
	if !strings.Contains(out[1].Content.Text, "session_id: sess_buddy") {
		t.Fatalf("派活来源缺少来源会话: %q", out[1].Content.Text)
	}
	if !strings.HasSuffix(out[1].Content.Text, "把登录接口修一下") {
		t.Fatalf("原文被吞: %q", out[1].Content.Text)
	}
	// assistant 消息不受影响。
	if got := out[2].Content.Text; got != "好的" {
		t.Fatalf("assistant 消息被改写: %q", got)
	}
	if !strings.HasPrefix(out[3].Content.Text, OriginWireNotePrefix) {
		t.Fatalf("回报消息缺少来源前缀: %q", out[3].Content.Text)
	}

	// 原切片必须未被污染：transcript 与落盘读的是它。
	if strings.Contains(in[1].Content.Text, OriginWireNotePrefix) {
		t.Fatalf("原切片被写穿: %q", in[1].Content.Text)
	}
	if in[1].Content.Text != "把登录接口修一下" {
		t.Fatalf("原切片正文被改: %q", in[1].Content.Text)
	}

	// DisplayText 不参与前缀（UI 显示原文）。
	if out[1].DisplayText != "" {
		t.Fatalf("DisplayText 不该被写入: %q", out[1].DisplayText)
	}
}

// 未知 Kind 不加前缀：宁可少一句，也不猜。
func TestWithOriginWireNotes_UnknownKindIsSilent(t *testing.T) {
	in := []types.ModelMessage{{
		Role:    types.RoleUser,
		Content: types.NewTextContent("正文"),
		Origin:  &types.MessageOrigin{Kind: "something_new"},
	}}
	out := WithOriginWireNotes(in)
	if out[0].Content.Text != "正文" {
		t.Fatalf("未知来源不该加前缀: %q", out[0].Content.Text)
	}
}

// 空历史返回原切片，不额外分配。
func TestWithOriginWireNotes_Empty(t *testing.T) {
	if got := WithOriginWireNotes(nil); got != nil {
		t.Fatalf("nil 应原样返回, got %v", got)
	}
}
