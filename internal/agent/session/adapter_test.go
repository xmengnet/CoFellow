package session

import (
	"context"
	"errors"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	store "liyp.cc/cofellow/internal/session"
)

// 适配层必须只覆盖 seat 拥有的字段：标题/项目/归档属于 UI 的事实，
// 若被覆盖，用户刚改的标题会被执行协程写回旧值。

func newStore(t *testing.T) (*store.SessionStore, *store.Session) {
	t.Helper()
	s, err := store.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	sess, err := s.CreateSessionWithProject(t.TempDir(), "原标题", "proj-1", "grp-1")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return s, sess
}

func TestStoreRepoPreservesUIOwnedFields(t *testing.T) {
	st, sess := newStore(t)
	repo := StoreRepo{Store: st}

	// 用户在 UI 上改了标题并删除归档标记。
	sess.Title = "新标题"
	sess.Pinned = true
	if err := st.SaveSession(sess); err != nil {
		t.Fatalf("save: %v", err)
	}

	rec := &SessionRecord{
		ID:       sess.ID,
		Messages: []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("hi")}},
	}
	if err := repo.SaveSession(rec); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	back, err := st.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if back.Title != "新标题" {
		t.Fatalf("title was overwritten: %q", back.Title)
	}
	if !back.Pinned {
		t.Fatal("pinned flag was lost")
	}
	if back.ProjectID != "proj-1" || back.GroupID != "grp-1" {
		t.Fatalf("project/group lost: %q %q", back.ProjectID, back.GroupID)
	}
	if len(back.Messages) != 1 {
		t.Fatalf("messages not written: %d", len(back.Messages))
	}
}

// 中断时也必须落盘并带中断标记（CLI 旧实现会丢掉半轮输出）。
func TestStoreRepoPersistsInterruptedTurn(t *testing.T) {
	st, sess := newStore(t)
	seat := NewSeat(sess.ID)
	turnID, _ := seat.Submit(Submission{SessionID: sess.ID})

	rec := RecordFromSession(sess)
	out := TurnOutcome{
		SessionID: sess.ID,
		TurnID:    turnID,
		History:   []types.ModelMessage{{Role: types.RoleAssistant, Content: types.NewTextContent("半轮")}},
		Err:       context.Canceled,
		Detail:    types.TurnUsageRecord{TurnID: turnID, TotalTokens: 5},
	}
	seat.FinishTurnWith(out, rec, StoreRepo{Store: st})

	back, err := st.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(back.Messages) != 2 {
		t.Fatalf("interrupted half turn should be persisted with notice, got %d messages", len(back.Messages))
	}
	if back.Messages[1].Content.Text != InterruptNotice {
		t.Fatalf("missing interrupt notice: %q", back.Messages[1].Content.Text)
	}
	if len(back.TurnUsages) != 1 {
		t.Fatalf("turn usage not recorded: %d", len(back.TurnUsages))
	}
}

// 异常中止时写回已产生的历史，并记录用量（失败前消耗的 token 与已输出的内容都得以保留）。
func TestStoreRepoRecordsUsageOnError(t *testing.T) {
	st, sess := newStore(t)
	seat := NewSeat(sess.ID)
	turnID, _ := seat.Submit(Submission{SessionID: sess.ID})

	rec := RecordFromSession(sess)
	out := TurnOutcome{
		SessionID: sess.ID,
		TurnID:    turnID,
		History:   []types.ModelMessage{{Role: types.RoleAssistant, Content: types.NewTextContent("partial output")}},
		Err:       errors.New("model exploded"),
		Detail:    types.TurnUsageRecord{TurnID: turnID, TotalTokens: 7},
	}
	seat.FinishTurnWith(out, rec, StoreRepo{Store: st})

	back, _ := st.LoadSession(sess.ID)
	if len(back.Messages) != 1 || back.Messages[0].Content.Text != "partial output" {
		t.Fatalf("error must persist partial output, got %v", back.Messages)
	}
	if len(back.TurnUsages) != 1 || back.TurnUsages[0].TotalTokens != 7 {
		t.Fatalf("usage should still be recorded on error: %+v", back.TurnUsages)
	}
}
