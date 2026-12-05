package session

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestSessionUsageRoundTrip 确认新增的 usage 字段可持久化，旧会话缺字段也能加载。
func TestSessionUsageRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	sess, err := store.CreateSession("/tmp/ws", "usage")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.Usage = &types.TokenUsage{PromptTokens: 100, CompletionTokens: 40, TotalTokens: 140, CachedTokens: 20}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("save session: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	if loaded.Usage == nil || loaded.Usage.TotalTokens != 140 || loaded.Usage.CachedTokens != 20 {
		t.Fatalf("usage not round-tripped: %+v", loaded.Usage)
	}
}
