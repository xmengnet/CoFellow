package service

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/session"
)

// plan_gate_test.go 钉住远端提交的计划开关语义：
// 开启时在起跑前进入计划态、关闭时解除；已经在计划态时不能重置方案。

func planBool(v bool) *bool { return &v }

func planGateService(enabled bool, ctrl *plan.Controller) *Service {
	return New(Deps{
		Plans: func(string) *plan.Controller { return ctrl },
		PlanEnabledFor: func(*session.Session) bool {
			return enabled
		},
	})
}

func TestApplyPlanGate_EnabledEntersPlanMode(t *testing.T) {
	ctrl := plan.NewController()
	svc := planGateService(true, ctrl)
	sess := &session.Session{ID: "s1", PlanEnabled: planBool(true)}

	svc.applyPlanGate("s1", sess)

	if !ctrl.IsInPlanMode() {
		t.Fatal("planEnabled=true should put the session into plan mode")
	}
}

func TestApplyPlanGate_DisabledLeavesPlanMode(t *testing.T) {
	ctrl := plan.NewController()
	_ = ctrl.EnterPlanMode()
	svc := planGateService(false, ctrl)
	sess := &session.Session{ID: "s1", PlanEnabled: planBool(false)}

	svc.applyPlanGate("s1", sess)

	if ctrl.IsInPlanMode() {
		t.Fatal("planEnabled=false should leave plan mode before the turn starts")
	}
}

func TestApplyPlanGate_NoResolverDoesNothing(t *testing.T) {
	ctrl := plan.NewController()
	_ = ctrl.EnterPlanMode()
	svc := New(Deps{Plans: func(string) *plan.Controller { return ctrl }})

	svc.applyPlanGate("s1", &session.Session{ID: "s1"})

	if !ctrl.IsInPlanMode() {
		t.Fatal("nil PlanEnabledFor must not touch the controller")
	}
}

func TestApplyPlanGate_NilSessionDoesNothing(t *testing.T) {
	ctrl := plan.NewController()
	svc := planGateService(true, ctrl)

	svc.applyPlanGate("missing", nil)

	if ctrl.IsInPlanMode() {
		t.Fatal("missing session must not enter plan mode")
	}
}

// DeclinePlanApproval 必须投递 Declined=true 的审批结果，而不是普通驳回。
func TestDeclinePlanApprovalDelegates(t *testing.T) {
	ctrl := plan.NewController()
	_ = ctrl.EnterPlanMode()
	_ = ctrl.ExitPlanMode("plan", nil)
	svc := New(Deps{Plans: func(string) *plan.Controller { return ctrl }})

	if err := svc.DeclinePlanApproval("s1", ctrl.CurrentApprovalRequestID()); err != nil {
		t.Fatalf("DeclinePlanApproval: %v", err)
	}
	approval, err := ctrl.AwaitApproval(context.Background())
	if err != nil {
		t.Fatalf("AwaitApproval: %v", err)
	}
	if !approval.Declined || approval.Approved {
		t.Fatalf("approval = %+v, want declined", approval)
	}
}
