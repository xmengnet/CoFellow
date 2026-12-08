package service

// compact_test.go：/clear 与 /compact 的服务层契约。

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

func newCompactTestService(t *testing.T) (*Service, *sessionstore.SessionStore, *sessionstore.Session) {
	t.Helper()
	store, err := sessionstore.NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sess, err := store.CreateSession("/workspace/project", "compact")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a2")},
	}
	sess.ActiveContext = append([]types.ModelMessage(nil), sess.Messages...)
	sess.CompactBoundary = &types.CompactBoundary{ID: "cmp_old", Summary: "old"}
	sess.LastBreakdown = &types.ContextBreakdown{}
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{TurnID: "t1"}); err != nil {
		t.Fatalf("record usage: %v", err)
	}
	svc := New(Deps{
		Store: store,
		Runners: func(string, string) agentsession.TurnRunner {
			return &stubRunner{}
		},
	})
	return svc, store, sess
}

func TestClearSessionKeepsSessionButDropsContext(t *testing.T) {
	svc, store, sess := newCompactTestService(t)
	if err := svc.ClearSession(context.Background(), sess.ID); err != nil {
		t.Fatalf("ClearSession: %v", err)
	}
	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded.Messages) != 0 || len(loaded.TurnUsages) != 0 {
		t.Fatalf("context not cleared: messages=%d usages=%d", len(loaded.Messages), len(loaded.TurnUsages))
	}
	if loaded.ActiveContext != nil || loaded.CompactBoundary != nil || loaded.LastBreakdown != nil {
		t.Fatalf("projection not cleared: %+v", loaded)
	}
	// 会话本身保留：标题 / 工作区 / ID 不变。
	if loaded.ID != sess.ID || loaded.Title != sess.Title || loaded.WorkspacePath != sess.WorkspacePath {
		t.Fatalf("session identity changed: %+v", loaded)
	}
}

func TestCompactSessionWritesProjectionButKeepsTranscript(t *testing.T) {
	svc, store, sess := newCompactTestService(t)
	res, err := svc.CompactSession(context.Background(), sess.ID, "")
	if err != nil {
		t.Fatalf("CompactSession: %v", err)
	}
	if res.PreTokens != 100 || res.PostTokens != 10 || res.Trigger != "manual" {
		t.Fatalf("result = %+v", res)
	}
	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// transcript 不动，只有模型可见投影变短。
	if len(loaded.Messages) != 4 {
		t.Fatalf("transcript changed: %d messages", len(loaded.Messages))
	}
	if len(loaded.ActiveContext) != 1 || loaded.CompactBoundary == nil {
		t.Fatalf("projection not saved: %+v", loaded)
	}
	if loaded.LastBreakdown != nil {
		t.Fatal("stale context breakdown should be cleared after compaction")
	}
}

// TestManualContextCommandsAllowIdleSeatAfterTurn 回归：Seat.TurnID 在轮次结束后
// 仍保留最近一轮 id，不能用「TurnID 非空」判断忙碌，否则第一次对话之后
// /clear 与 /compact 会永远提示「请先停止当前响应」。
func TestManualContextCommandsAllowIdleSeatAfterTurn(t *testing.T) {
	svc, _, sess := newCompactTestService(t)
	seat, err := svc.Seats().Seat(sess.ID)
	if err != nil {
		t.Fatalf("seat: %v", err)
	}
	turnID, err := seat.Submit(agentsession.Submission{
		SessionID: sess.ID,
		Content:   types.NewTextContent("q"),
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if !seat.FinishTurn(turnID) {
		t.Fatal("finish turn")
	}
	if seat.TurnID() == "" {
		t.Fatal("precondition: Seat.TurnID should keep the last turn id")
	}

	if _, err := svc.CompactSession(context.Background(), sess.ID, ""); err != nil {
		t.Fatalf("CompactSession after idle turn: %v", err)
	}
	if err := svc.ClearSession(context.Background(), sess.ID); err != nil {
		t.Fatalf("ClearSession after idle turn: %v", err)
	}
}

// TestManualContextCommandsRejectRunningSession 覆盖远端入口的兜底：
// 桌面 UI 会提前拦流式状态，但手机/Web 直接调服务层时必须由内核拒绝，
// 否则截断或压缩会插进正在执行的轮次中间。
func TestManualContextCommandsRejectRunningSession(t *testing.T) {
	svc, _, sess := newCompactTestService(t)
	seat, err := svc.Seats().Seat(sess.ID)
	if err != nil {
		t.Fatalf("seat: %v", err)
	}
	if _, err := seat.Submit(agentsession.Submission{
		SessionID: sess.ID,
		Content:   types.NewTextContent("hold"),
	}); err != nil {
		t.Fatalf("submit hold: %v", err)
	}

	err = svc.ClearSession(context.Background(), sess.ID)
	if !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("ClearSession err = %v, want ErrSessionBusy", err)
	}
	if err == nil || !strings.Contains(err.Error(), "再清空会话") {
		t.Fatalf("ClearSession err text = %v", err)
	}

	if _, err := svc.CompactSession(context.Background(), sess.ID, ""); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("CompactSession err = %v, want ErrSessionBusy", err)
	}
}
