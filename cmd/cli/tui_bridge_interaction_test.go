package main

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tui"
)

// 交互事件 → 浮层的桥接。
//
// 这层最容易出的错是字段漏拷：内核载荷是 wire 结构（JSON tag 驱动），
// 浮层是展示结构，中间靠手工映射。漏一个字段不会编译失败，
// 只会让浮层显示「工具名空」之类的残缺内容。

// captureOverlay 记录 bridge 抛出的浮层请求。
func captureOverlay(b *turnBridge) (*tui.OverlayKind, *any) {
	var kind tui.OverlayKind
	var payload any
	b.onInteraction = func(k tui.OverlayKind, p any) {
		kind = k
		payload = p
	}
	return &kind, &payload
}

// TestBridge_PermissionAsked 权限事件转浮层，字段完整。
func TestBridge_PermissionAsked(t *testing.T) {
	b, _ := newBridgeForTest(t)
	kind, payload := captureOverlay(b)

	b.Handle(event(t, types.EventPermissionAsked, types.PermissionAskedPayload{
		RequestID: "req_1",
		ToolName:  "bash",
		Risk:      "destructive",
		Reason:    "删除目录",
		Input:     `{"command":"rm -rf /tmp/x"}`,
	}))

	if *kind != tui.OverlayPermission {
		t.Fatalf("Kind=%v", *kind)
	}
	v, ok := (*payload).(*tui.PermissionAskedView)
	if !ok {
		t.Fatalf("payload 类型=%T", *payload)
	}
	if v.RequestID != "req_1" || v.ToolName != "bash" || v.Risk != "destructive" {
		t.Errorf("字段缺失：%+v", v)
	}
	if v.Reason != "删除目录" {
		t.Errorf("Reason=%q", v.Reason)
	}
	if v.Input == "" {
		t.Error("Input 应完整传递——用户看不到命令就无法判断该不该放行")
	}
}

// TestBridge_QuestionAsked 提问事件转浮层，含选项与多选标记。
func TestBridge_QuestionAsked(t *testing.T) {
	b, _ := newBridgeForTest(t)
	kind, payload := captureOverlay(b)

	b.Handle(event(t, types.EventQuestionAsked, types.QuestionAskedPayload{
		RequestID: "q1",
		Questions: []types.QuestionPayload{{
			Header:      "方案",
			Question:    "选哪个？",
			MultiSelect: true,
			Options: []types.QuestionOptionPayload{
				{Label: "A", Description: "第一个"},
				{Label: "B"},
			},
		}},
	}))

	if *kind != tui.OverlayQuestion {
		t.Fatalf("Kind=%v", *kind)
	}
	v, ok := (*payload).(*tui.QuestionAskedView)
	if !ok {
		t.Fatalf("payload 类型=%T", *payload)
	}
	if v.RequestID != "q1" || len(v.Questions) != 1 {
		t.Fatalf("字段缺失：%+v", v)
	}
	q := v.Questions[0]
	if q.Header != "方案" || q.Question != "选哪个？" || !q.MultiSelect {
		t.Errorf("题目字段缺失：%+v", q)
	}
	if len(q.Options) != 2 || q.Options[0].Description != "第一个" {
		t.Errorf("选项缺失：%+v", q.Options)
	}
}

// TestBridge_PlanApprovalAsked 方案审批转浮层。
func TestBridge_PlanApprovalAsked(t *testing.T) {
	b, _ := newBridgeForTest(t)
	kind, payload := captureOverlay(b)

	b.Handle(event(t, types.EventPlanApprovalAsked, types.PlanApprovalAskedPayload{
		RequestID: "p1",
		Plan:      "第一步\n第二步",
		AllowedPrompts: []types.AllowedPromptPayload{
			{Tool: "bash", Prompt: "运行测试"},
		},
	}))

	if *kind != tui.OverlayPlanApproval {
		t.Fatalf("Kind=%v", *kind)
	}
	v, ok := (*payload).(*tui.PlanApprovalView)
	if !ok {
		t.Fatalf("payload 类型=%T", *payload)
	}
	if v.Plan != "第一步\n第二步" {
		t.Errorf("Plan=%q", v.Plan)
	}
	if len(v.AllowedPrompts) != 1 || v.AllowedPrompts[0].Tool != "bash" {
		t.Errorf("权限项缺失：%+v", v.AllowedPrompts)
	}
}

// TestBridge_InteractionWithoutHandlerDoesNotPanic 未注册回调时忽略。
//
// 单测与无头场景不会设置 onInteraction，事件到达时不能崩。
func TestBridge_InteractionWithoutHandlerDoesNotPanic(t *testing.T) {
	b, _ := newBridgeForTest(t)
	// 故意不设置 onInteraction。
	b.Handle(event(t, types.EventPermissionAsked, types.PermissionAskedPayload{
		RequestID: "r", ToolName: "bash",
	}))
}
