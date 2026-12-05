package service

import (
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/plan"
)

// TestActivities_ReportsRunningAndAwaiting 列表活动信号的两个来源：
// seat 的 running 状态与计划控制器的待确认状态。
func TestActivities_ReportsRunningAndAwaiting(t *testing.T) {
	ctrl := plan.NewController()
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("enter plan mode: %v", err)
	}
	if err := ctrl.ExitPlanMode("## plan", nil); err != nil {
		t.Fatalf("exit plan mode: %v", err)
	}
	if ctrl.GetStatus() != plan.StatusPendingReview {
		t.Fatalf("status = %q, want pending review", ctrl.GetStatus())
	}

	svc := New(Deps{
		Plans: func(sessionID string) *plan.Controller {
			if sessionID == "sess_plan" {
				return ctrl
			}
			return nil
		},
	})

	seat, err := svc.Seats().Seat("sess_running")
	if err != nil {
		t.Fatalf("seat: %v", err)
	}
	turnID, err := seat.Submit(agentsession.Submission{SessionID: "sess_running"})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	defer seat.FinishTurn(turnID)

	got := svc.Activities([]string{"sess_running", "sess_plan", "sess_idle"})
	if !got["sess_running"].Running {
		t.Fatal("running seat must be reported")
	}
	if got["sess_running"].AwaitingInteraction {
		t.Fatal("running seat without pending interaction must not be awaiting")
	}
	if !got["sess_plan"].AwaitingInteraction {
		t.Fatal("pending plan review must be reported as awaiting")
	}
	if _, ok := got["sess_idle"]; ok {
		t.Fatal("idle session without signals must be omitted")
	}
}

// TestActivities_EmptyIDs 空列表不去碰审批表，直接返回 nil。
func TestActivities_EmptyIDs(t *testing.T) {
	svc := New(Deps{})
	if got := svc.Activities(nil); got != nil {
		t.Fatalf("Activities(nil) = %+v, want nil", got)
	}
}
