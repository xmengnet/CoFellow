package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// TestRecordTurnUsageAccumulatesAndPersists 确认逐轮明细追加落盘，
// 同时把该轮 token 累加进会话级 Usage（既有两个读取方仍依赖这个字段）。
func TestRecordTurnUsageAccumulatesAndPersists(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	sess, err := store.CreateSession(".", "统计")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	rec := types.TurnUsageRecord{
		TurnID:       "turn_1",
		StartedAt:    time.Now().Add(-time.Minute),
		CompletedAt:  time.Now(),
		Status:       types.TurnUsageCompleted,
		InputTokens:  100,
		OutputTokens: 40,
		TotalTokens:  140,
		CachedTokens: 20,
		ToolCalls:    2,
		ToolErrors:   1,
	}
	if err := store.RecordTurnUsage(sess.ID, rec); err != nil {
		t.Fatalf("record turn usage: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	if len(loaded.TurnUsages) != 1 {
		t.Fatalf("turnUsages len = %d, want 1", len(loaded.TurnUsages))
	}
	if got := loaded.TurnUsages[0]; got.TurnID != "turn_1" || got.TotalTokens != 140 {
		t.Fatalf("turnUsages[0] = %+v", got)
	}
	if loaded.Usage == nil || loaded.Usage.TotalTokens != 140 || loaded.Usage.CachedTokens != 20 {
		t.Fatalf("session.Usage = %+v, want total 140 / cached 20", loaded.Usage)
	}

	// 第二轮继续累加，不清空前一记录。
	second := types.TurnUsageRecord{TurnID: "turn_2", TotalTokens: 60, InputTokens: 60}
	if err := store.RecordTurnUsage(sess.ID, second); err != nil {
		t.Fatalf("record second turn: %v", err)
	}
	loaded, _ = store.LoadSession(sess.ID)
	if len(loaded.TurnUsages) != 2 {
		t.Fatalf("turnUsages len = %d, want 2", len(loaded.TurnUsages))
	}
	if loaded.Usage.TotalTokens != 200 {
		t.Fatalf("accumulated total = %d, want 200", loaded.Usage.TotalTokens)
	}
}

// TestRecordTurnUsageUnknownSession 未知会话返回错误，不静默创建。
func TestRecordTurnUsageUnknownSession(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	if err := store.RecordTurnUsage("sess_missing", types.TurnUsageRecord{TotalTokens: 10}); err == nil {
		t.Fatal("expected error for unknown session")
	}
	if err := store.RecordTurnUsage("", types.TurnUsageRecord{}); err == nil {
		t.Fatal("expected error for empty session id")
	}
}

// TestForkTurnUsagesPrefix 分支只继承前缀覆盖到的轮次。
//
// 分支点落在第 2 条用户消息之后时，前缀里有 2 轮用户输入，
// 因此只复制前 2 条记录；后续轮次的 token 是分支没经历过的，不能计入。
func TestForkTurnUsagesPrefix(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	src, err := store.CreateSession(".", "源")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	src.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a2")},
		{Role: types.RoleUser, Content: types.NewTextContent("q3")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a3")},
	}
	src.TurnUsages = []types.TurnUsageRecord{
		{TurnID: "t1", TotalTokens: 10},
		{TurnID: "t2", TotalTokens: 20},
		{TurnID: "t3", TotalTokens: 30},
	}
	if err := store.SaveSession(src); err != nil {
		t.Fatalf("save session: %v", err)
	}

	branch, err := store.ForkSession(src.ID, 3, "") // 前缀止于 q2 之后的 a2
	if err != nil {
		t.Fatalf("fork: %v", err)
	}
	if len(branch.Messages) != 4 {
		t.Fatalf("branch messages = %d, want 4", len(branch.Messages))
	}
	if len(branch.TurnUsages) != 2 {
		t.Fatalf("branch turnUsages = %d, want 2 (prefix covers two user turns)", len(branch.TurnUsages))
	}
	if branch.TurnUsages[0].TurnID != "t1" || branch.TurnUsages[1].TurnID != "t2" {
		t.Fatalf("branch turnUsages = %+v, want t1,t2", branch.TurnUsages)
	}
	// 会话级累计必须与复制过来的明细一致，不能沿用源的 60。
	if branch.Usage != nil {
		t.Fatalf("fork should not inherit source Usage total, got %+v", branch.Usage)
	}
}

// TestForkTurnUsagesMissingDetail 源会话没有明细（改造前旧会话）时不猜，
// 分支明细留空，消息照常复制。
func TestForkTurnUsagesMissingDetail(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	src, err := store.CreateSession(".", "旧会话")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	src.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
	}
	if err := store.SaveSession(src); err != nil {
		t.Fatalf("save session: %v", err)
	}
	branch, err := store.ForkSession(src.ID, 1, "")
	if err != nil {
		t.Fatalf("fork: %v", err)
	}
	if len(branch.TurnUsages) != 0 {
		t.Fatalf("branch turnUsages = %d, want 0 when source has no detail", len(branch.TurnUsages))
	}
	if len(branch.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(branch.Messages))
	}
}

// TestTurnUsageRecordBackwardCompat 旧会话 JSON 没有 turnUsages 字段时正常读取。
func TestTurnUsageRecordBackwardCompat(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	legacy := `{"id":"sess_legacy","title":"旧","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z","messages":[]}`
	if err := os.WriteFile(filepath.Join(dir, "sess_legacy.json"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	sess, err := store.LoadSession("sess_legacy")
	if err != nil {
		t.Fatalf("load legacy: %v", err)
	}
	if len(sess.TurnUsages) != 0 {
		t.Fatalf("legacy turnUsages = %d, want 0", len(sess.TurnUsages))
	}
}
