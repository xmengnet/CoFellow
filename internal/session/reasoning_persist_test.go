package session

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 思考内容必须随消息落盘：否则切会话/重启后历史卡片里的「思考」整段消失，
// 用户只能看到最终回答（原版 ZCode 的 session-persistence 也保留 reasoning）。
func TestSqliteSessionStore_ReasoningRoundTrip(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession(t.TempDir(), "reasoning")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = append(sess.Messages,
		types.ModelMessage{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent("最终回答"),
			Reasoning: "先读文件，再核对测试。",
		},
		types.ModelMessage{
			Role:    types.RoleAssistant,
			Content: types.NewTextContent("没有思考的一段"),
		},
	)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 2 {
		t.Fatalf("loaded %d messages, want 2", len(loaded.Messages))
	}
	if got := loaded.Messages[0].Reasoning; got != "先读文件，再核对测试。" {
		t.Fatalf("reasoning = %q, want preserved text", got)
	}
	if got := loaded.Messages[0].Content.PlainText(); got != "最终回答" {
		t.Fatalf("text = %q, want 最终回答", got)
	}
	if got := loaded.Messages[1].Reasoning; got != "" {
		t.Fatalf("second message reasoning = %q, want empty", got)
	}
}
