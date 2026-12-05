package session

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 失败轮标记与生成模型必须随消息落盘：请求投影靠它们判断
// 「这条 assistant 能不能进下一轮模型请求」。
func TestSqliteSessionStore_MessageFlagsRoundTrip(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession(t.TempDir(), "flags")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = append(sess.Messages, types.ModelMessage{
		Role:       types.RoleAssistant,
		Content:    types.NewTextContent("半截回答"),
		Reasoning:  "失败的推理",
		Incomplete: true,
		ProviderID: "magpie",
		ModelID:    "deepseek-v4.1-flash",
	})
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 1 {
		t.Fatalf("loaded %d messages, want 1", len(loaded.Messages))
	}
	got := loaded.Messages[0]
	if !got.Incomplete {
		t.Fatal("Incomplete flag lost")
	}
	if got.ProviderID != "magpie" || got.ModelID != "deepseek-v4.1-flash" {
		t.Fatalf("provider/model lost: %q/%q", got.ProviderID, got.ModelID)
	}
}
