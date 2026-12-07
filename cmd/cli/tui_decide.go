package main

import (
	"liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/tui"
)

// 浮层作答 → 内核 Respond* 的翻译。
//
// 与行式 REPL 的 handlePermissionAsk / handleQuestionAsk / handlePlanApproval
// 是同一组语义，只是输入来自浮层而不是 stdin。三条路径必须保持一致：
// 桌面端、行式 REPL、TUI 浮层对同一事件给出相同的 Decision。

// respondDecision 把浮层结果提交给内核。
func respondDecision(svc *service.Service, sessionID string, d tui.Decision) {
	if svc == nil {
		return
	}
	switch d.Kind {
	case tui.OverlayPermission:
		respondPermission(svc, d)
	case tui.OverlayQuestion:
		respondQuestion(svc, sessionID, d)
	case tui.OverlayPlanApproval:
		respondPlan(svc, sessionID, d)
	}
}

// respondPermission 提交权限审批结果。
//
// 放弃作答（Esc / Ctrl+C）等价于拒绝：内核拿不到「允许」就是不放行，
// 这条语义与行式 REPL 的「非交互一律 Deny」一致，不能悄悄放行。
func respondPermission(svc *service.Service, d tui.Decision) {
	if d.Cancelled {
		_ = svc.RespondPermission(d.RequestID, permission.Decision{
			Kind:   permission.Deny,
			Reason: "用户在终端界面放弃了审批",
		})
		return
	}
	switch d.Choice {
	case 0:
		_ = svc.RespondPermission(d.RequestID, permission.Decision{
			Kind: permission.Allow, Scope: permission.ScopeOnce, Reason: "user allowed once",
		})
	case 1:
		_ = svc.RespondPermission(d.RequestID, permission.Decision{
			Kind: permission.Allow, Scope: permission.ScopeSession, Reason: "user allowed for this session",
		})
	default:
		_ = svc.RespondPermission(d.RequestID, permission.Decision{
			Kind: permission.Deny, Reason: "user rejected the tool call",
		})
	}
}

// respondQuestion 提交澄清提问的答案。
//
// 放弃作答时提交空答案（不是 nil）：内核据此判定「用户跳过」并让模型
// 自行收敛，与行式 REPL 的非交互兜底同义。
func respondQuestion(svc *service.Service, sessionID string, d tui.Decision) {
	answers := d.Answers
	if d.Cancelled || answers == nil {
		answers = map[string]string{}
	}
	_ = svc.RespondQuestions(sessionID, d.RequestID, answers)
}

// respondPlan 提交方案审批。
func respondPlan(svc *service.Service, sessionID string, d tui.Decision) {
	reason := ""
	if !d.Approved {
		reason = "user rejected the plan"
	}
	_ = svc.RespondPlanApproval(sessionID, d.RequestID, d.Approved, reason)
}
