package service

// settled_replay_test.go：交互结算事件必须留在会话事件环里、可断线重放。
//
// 为什么单列一条用例：跨端「已答复的卡片不消失」的根因之一是手机重进页面
// 时服务端整轮重放（fromSeq=0），旧的 question.asked 被当成新请求塞回
// pending。修复后 asked → settled 成对入环，重放按 seq 顺序抵消——
// 这条用例钉住「settled 确实被写进环里且顺序在 asked 之后」。

import (
	"context"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
)

// TestSnapshotPendingClearedAndSettledReplayable 方案审批从等待 → 批准：
// 快照的 pendingInteractions 清空，且事件环里 asked/settled 两条都在。
func TestSnapshotPendingClearedAndSettledReplayable(t *testing.T) {
	ctrl := plan.NewController()
	ctrl.SetSessionIDProvider(func() string { return "sess_p" })
	svc := New(Deps{
		Plans: func(string) *plan.Controller { return ctrl },
	})

	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if err := ctrl.ExitPlanMode("# 方案", nil); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}
	reqID := ctrl.CurrentApprovalRequestID()

	sink := &types.SeqSink{SessionID: "sess_p", OnEvent: svc.hub.emit}
	ctx := types.WithTurnSink(context.Background(), sink)
	done := make(chan struct{})
	go func() {
		_, _ = ctrl.AwaitApproval(ctx)
		close(done)
	}()

	// 等到 asked 入环。
	waitForKinds(t, svc, "sess_p", 1, types.EventPlanApprovalAsked)

	snap, err := svc.Snapshot("sess_p")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.PendingInteractions) != 1 || snap.PendingInteractions[0].RequestID != reqID {
		t.Fatalf("pending before approval = %+v", snap.PendingInteractions)
	}

	if !ctrl.ApprovePlanByID(reqID) {
		t.Fatal("ApprovePlanByID rejected a live request")
	}
	<-done

	snap, err = svc.Snapshot("sess_p")
	if err != nil {
		t.Fatalf("Snapshot after approval: %v", err)
	}
	if len(snap.PendingInteractions) != 0 {
		t.Fatalf("settled request must leave the snapshot, got %+v", snap.PendingInteractions)
	}

	// 事件环里 ask 与 settled 必须都在（重放时才能抵消），且 settled 在后。
	ringEvents := readRing(svc, "sess_p")
	var kinds []types.EventKind
	var settled types.TurnEvent
	for _, ev := range ringEvents {
		if ev.Kind == types.EventPlanApprovalAsked || ev.Kind == types.EventPlanApprovalSettled {
			kinds = append(kinds, ev.Kind)
			if ev.Kind == types.EventPlanApprovalSettled {
				settled = ev
			}
		}
	}
	if len(kinds) < 2 || kinds[0] != types.EventPlanApprovalAsked || kinds[len(kinds)-1] != types.EventPlanApprovalSettled {
		t.Fatalf("ring kinds = %v, want asked ... settled", kinds)
	}
	var p types.InteractionSettledPayload
	if err := settled.DecodePayload(&p); err != nil {
		t.Fatalf("decode settled: %v", err)
	}
	if p.RequestID != reqID || p.Outcome != types.SettleOutcomeAnswered {
		t.Fatalf("settled payload = %+v", p)
	}
	// 同一 (sessionId, turnId) 内 Seq 单调：settled 必须严格晚于同 ID 的 asked。
	askedSeq := askedSeqOf(t, ringEvents, reqID)
	if settled.Seq <= askedSeq {
		t.Fatalf("settled seq=%d must follow asked seq=%d", settled.Seq, askedSeq)
	}
}

// readRing 取某会话事件环的当前快照（测试辅助，顺序即到达顺序）。
func readRing(svc *Service, sessionID string) []types.TurnEvent {
	svc.hub.mu.Lock()
	ring := svc.hub.sessions[sessionID]
	svc.hub.mu.Unlock()
	if ring == nil {
		return nil
	}
	ring.mu.Lock()
	defer ring.mu.Unlock()
	return append([]types.TurnEvent(nil), ring.events...)
}

// askedSeqOf 返回该 RequestID 对应 asked 事件的 Seq（找不到返回 0）。
func askedSeqOf(t *testing.T, events []types.TurnEvent, requestID string) uint64 {
	t.Helper()
	for _, ev := range events {
		if ev.Kind != types.EventPlanApprovalAsked {
			continue
		}
		var p types.PlanApprovalAskedPayload
		if err := ev.DecodePayload(&p); err != nil {
			continue
		}
		if p.RequestID == requestID {
			return ev.Seq
		}
	}
	return 0
}

// waitForKinds 等到该会话事件环里累计出现 n 条指定 kind。
func waitForKinds(t *testing.T, svc *Service, sessionID string, n int, kind types.EventKind) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		svc.hub.mu.Lock()
		ring := svc.hub.sessions[sessionID]
		svc.hub.mu.Unlock()
		if ring != nil {
			ring.mu.Lock()
			count := 0
			for _, ev := range ring.events {
				if ev.Kind == kind {
					count++
				}
			}
			ring.mu.Unlock()
			if count >= n {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%d %s events never reached the session ring", n, kind)
}
