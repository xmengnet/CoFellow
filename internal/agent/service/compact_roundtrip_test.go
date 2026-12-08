package service

// compact_roundtrip_test.go：手动压缩 → 落盘 → 重载 → 投影 的完整闭环。
//
// 这条链路覆盖两个曾经断裂的点：
//  1. 摘要必须带 CompactSummary 标记，否则 TurnLoop 的 hasSystem 判定会
//     把摘要当成系统提示词，压缩之后基础提示词永久停止注入。
//  2. 边界锚点必须是真实消息 ID，否则重载时 NormalizeCompaction 判定失效，
//     压缩被静默作废（用户看到「压缩了」但模型上下文没变）。

import (
	"context"
	"strings"
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
	"path/filepath"
)

func newRoundTripService(t *testing.T) (*Service, *sessionstore.SessionStore, string) {
	t.Helper()
	store, err := sessionstore.NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sess, err := store.CreateSession("/workspace/project", "roundtrip")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	// 模拟真实 transcript：用户消息带 ID（提交路径与存储层都会补）。
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a2")},
	}
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	svc := New(Deps{
		Store: store,
		Runners: func(string, string) agentsession.TurnRunner {
			return &stubRunner{}
		},
	})
	return svc, store, sess.ID
}

func TestCompactRoundTripKeepsMarkedSummary(t *testing.T) {
	svc, store, id := newRoundTripService(t)
	if _, err := svc.CompactSession(context.Background(), id, ""); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}
	loaded, err := store.LoadSession(id)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// 重载后压缩不能被静默作废。
	if loaded.CompactBoundary == nil {
		t.Fatalf("compaction silently dropped on reload")
	}
	if len(loaded.ActiveContext) == 0 {
		t.Fatalf("projection empty after reload")
	}
	summary := loaded.ActiveContext[len(loaded.ActiveContext)-1]
	if summary.Role != types.RoleSystem || !summary.CompactSummary {
		t.Fatalf("summary must be a marked system message: %+v", summary)
	}
	if !strings.Contains(summary.Content.Text, "manual summary") {
		t.Fatalf("summary text lost: %q", summary.Content.Text)
	}
}
