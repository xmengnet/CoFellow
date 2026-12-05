package service

// truncate_test.go：消息截断必须同步截断逐轮用量。
//
// 回归背景（2026-11-30）：编辑上一轮后重新生成，旧的 error 用量记录仍在
// 库里；UI hydrate 把它当成「没有 assistant 可绑的孤儿失败轮」补回一张
// 「本轮失败」卡片，看起来像上一轮没有恢复。

import (
	"path/filepath"
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

func TestTruncateAtDropsTurnUsages(t *testing.T) {
	store, err := sessionstore.NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sess, err := store.CreateSession(".", "truncate")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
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
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
		TurnID: "t1", Status: types.TurnUsageCompleted,
	}); err != nil {
		t.Fatalf("record t1: %v", err)
	}
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
		TurnID: "t2", Status: types.TurnUsageError, ErrorTitle: "模型流返回错误",
	}); err != nil {
		t.Fatalf("record t2: %v", err)
	}

	svc := New(Deps{
		Store: store,
		Runners: func(string, string) agentsession.TurnRunner {
			return &stubRunner{}
		},
	})
	// 从第二问（下标 2）截断：第二轮的用量必须一起消失。
	if err := svc.TruncateAt(sess.ID, 2); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(loaded.Messages))
	}
	if len(loaded.TurnUsages) != 1 || loaded.TurnUsages[0].TurnID != "t1" {
		t.Fatalf("turn usages after truncate = %+v", loaded.TurnUsages)
	}
}
