package plan

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/tools"
)

// writeRequest 构造一个非只读工具请求，用来验证 Plan 闸门是否放行。
func writeRequest() permission.Request {
	raw, _ := json.Marshal(map[string]string{"file_path": "a.go"})
	return permission.Request{
		ToolName: "write",
		Input:    raw,
		Meta:     tools.ToolMetadata{Name: "write", ReadOnly: false},
	}
}

// TestApproveOpensGate 端到端回归：进入计划 → 提交方案 → 批准 → 写工具不再被闸门拒绝。
//
// 这是 plan 与权限档位拆分后必须成立的承诺（docs/config/settings-spec.md §7.2 规则 5）。
// 拆分前的实现里 ApprovePlan 只改 status，而权限服务的 mode 仍是 plan，
// 闸门继续拒绝所有非只读工具，批准后用户依然写不了文件。
func TestApproveOpensGate(t *testing.T) {
	ctrl := NewController()
	svc := permission.NewService(permission.Options{Mode: permission.ModeBuild}, nil)
	svc.SetPlanModeProvider(ctrl.IsInPlanMode)
	ctrl.SetGrantHandler(func(grants []AllowedPrompt) {
		names := make([]string, 0, len(grants))
		for _, g := range grants {
			names = append(names, g.Tool)
		}
		svc.GrantTools(names)
	})

	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if !ctrl.IsInPlanMode() {
		t.Fatal("controller should be in plan mode")
	}

	// 计划态：写操作被闸门拒绝。
	if d, _ := svc.Check(context.Background(), writeRequest()); d.Kind != permission.Deny {
		t.Fatalf("write in plan mode = %s, want deny", d.Kind)
	}

	if err := ctrl.ExitPlanMode("do it", nil); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}
	if err := ctrl.ApprovePlan(); err != nil {
		t.Fatalf("ApprovePlan: %v", err)
	}

	// 批准后：闸门随 plan.Controller 状态一起失效，工具回到基础档位判定。
	if ctrl.IsInPlanMode() {
		t.Fatal("controller should leave plan mode after approval")
	}
	if d, _ := svc.Check(context.Background(), writeRequest()); d.Kind != permission.Ask {
		t.Fatalf("write after approval = %s (%s), want ask under build mode", d.Kind, d.Reason)
	}
}

// TestApproveDoesNotChangePermissionMode 批准是执行层事件，不应改动基础档位。
func TestApproveDoesNotChangePermissionMode(t *testing.T) {
	ctrl := NewController()
	svc := permission.NewService(permission.Options{Mode: permission.ModeGuarded}, nil)
	svc.SetPlanModeProvider(ctrl.IsInPlanMode)

	_ = ctrl.EnterPlanMode()
	_ = ctrl.ExitPlanMode("do it", nil)
	_ = ctrl.ApprovePlan()

	if svc.Mode() != permission.ModeGuarded {
		t.Fatalf("mode after approval = %s, want guarded (approval must not touch the base mode)", svc.Mode())
	}
}
