package tui

import (
	"strings"
	"testing"
)

// TestPermissionOverlay_DefaultsToAllowOnce 钉住默认选中项。
//
// 「本会话始终允许」是本会话内持续放行的授权，不该是一回车就生效的默认值。
func TestPermissionOverlay_DefaultsToAllowOnce(t *testing.T) {
	ov := NewPermissionOverlay(&PermissionAskedView{
		RequestID: "req_1", ToolName: "bash", Risk: "dangerous", Input: "rm -rf /tmp/x",
	})
	if ov.Cursor() != 0 {
		t.Fatalf("默认应选中第一项（允许一次），实际 %d", ov.Cursor())
	}
	dec, ok := ov.Confirm()
	if !ok {
		t.Fatal("应能确认")
	}
	if dec.Choice != 0 {
		t.Fatalf("默认确认应为「允许一次」，实际 choice=%d", dec.Choice)
	}
	if dec.RequestID != "req_1" {
		t.Fatalf("RequestID=%q", dec.RequestID)
	}
}

// TestPermissionOverlay_NavigateAndChoose 方向键切换选项。
func TestPermissionOverlay_NavigateAndChoose(t *testing.T) {
	ov := NewPermissionOverlay(&PermissionAskedView{RequestID: "r", ToolName: "bash"})
	ov.MoveCursor(1)
	if ov.Cursor() != 1 {
		t.Fatalf("下移后应选中第二项，实际 %d", ov.Cursor())
	}
	dec, _ := ov.Confirm()
	if dec.Choice != 1 {
		t.Fatalf("应选中「本会话始终允许」，实际 %d", dec.Choice)
	}

	// 循环：从第一项往上回到最后一项。
	ov2 := NewPermissionOverlay(&PermissionAskedView{RequestID: "r", ToolName: "bash"})
	ov2.MoveCursor(-1)
	if ov2.Cursor() != len(permissionOptions)-1 {
		t.Fatalf("上移应循环到最后一项，实际 %d", ov2.Cursor())
	}
}

// TestPermissionOverlay_CancelMeansDecline Esc 等于放弃作答。
func TestPermissionOverlay_CancelMeansDecline(t *testing.T) {
	ov := NewPermissionOverlay(&PermissionAskedView{RequestID: "r", ToolName: "bash"})
	dec := ov.Cancel()
	if !dec.Cancelled {
		t.Fatal("Esc 应标记 Cancelled")
	}
	if dec.Kind != OverlayPermission {
		t.Fatalf("Kind=%v", dec.Kind)
	}
}

// TestPermissionOverlay_RenderShowsRiskAndInput 渲染要带风险等级与输入。
//
// 审批卡如果只显示工具名，用户无法判断该不该放行。
func TestPermissionOverlay_RenderShowsRiskAndInput(t *testing.T) {
	ov := NewPermissionOverlay(&PermissionAskedView{
		RequestID: "r", ToolName: "bash", Risk: "destructive",
		Input: "rm -rf /important", Reason: "删除目录",
	})
	out := StripANSI(strings.Join(ov.Render(60), "\n"))
	for _, want := range []string{"bash", "破坏性", "rm -rf /important", "删除目录"} {
		if !strings.Contains(out, want) {
			t.Errorf("渲染缺少 %q：\n%s", want, out)
		}
	}
}

// TestPermissionOverlay_UnknownRiskShowsRaw 未知风险等级照原样显示。
//
// 宁可让用户看到陌生的词，也不能静默当成「安全」。
func TestPermissionOverlay_UnknownRiskShowsRaw(t *testing.T) {
	ov := NewPermissionOverlay(&PermissionAskedView{RequestID: "r", ToolName: "x", Risk: "weird-level"})
	out := StripANSI(strings.Join(ov.Render(60), "\n"))
	if !strings.Contains(out, "weird-level") {
		t.Fatalf("未知风险等级应原样显示：\n%s", out)
	}
}

// TestQuestionOverlay_SingleChoice 单选题：选中后提交。
func TestQuestionOverlay_SingleChoice(t *testing.T) {
	ov := NewQuestionOverlay(&QuestionAskedView{
		RequestID: "q1",
		Questions: []QuestionItem{{
			Question: "用哪个方案？",
			Options: []QuestionOptionItem{
				{Label: "方案 A"}, {Label: "方案 B"},
			},
		}},
	})
	out := StripANSI(strings.Join(ov.Render(60), "\n"))
	if !strings.Contains(out, "用哪个方案？") || !strings.Contains(out, "方案 A") {
		t.Fatalf("渲染不完整：\n%s", out)
	}

	ov.MoveCursor(1)
	dec, ok := ov.Confirm()
	if !ok {
		t.Fatal("单选题应能直接确认")
	}
	if got := dec.Answers["用哪个方案？"]; got != "方案 B" {
		t.Fatalf("答案=%q，期望「方案 B」", got)
	}
}

// TestQuestionOverlay_MultiQuestionWalksThrough 多题必须逐题作答。
func TestQuestionOverlay_MultiQuestionWalksThrough(t *testing.T) {
	ov := NewQuestionOverlay(&QuestionAskedView{
		RequestID: "q2",
		Questions: []QuestionItem{
			{Question: "第一题", Options: []QuestionOptionItem{{Label: "A1"}, {Label: "A2"}}},
			{Question: "第二题", Options: []QuestionOptionItem{{Label: "B1"}}},
		},
	})
	ov.MoveCursor(1) // 第一题选 A2
	// 还有下一题，Confirm 不该生效。
	if _, ok := ov.Confirm(); ok {
		t.Fatal("多题未走完时不应提交")
	}
	if !ov.NextQuestion() {
		t.Fatal("应能进入第二题")
	}
	dec, ok := ov.Confirm()
	if !ok {
		t.Fatal("最后一题应能提交")
	}
	if dec.Answers["第一题"] != "A2" {
		t.Errorf("第一题答案=%q，期望 A2", dec.Answers["第一题"])
	}
	if dec.Answers["第二题"] != "B1" {
		t.Errorf("第二题答案=%q，期望 B1", dec.Answers["第二题"])
	}
}

// TestQuestionOverlay_MultiSelect 多选题：空格勾选，多次可选中多个。
func TestQuestionOverlay_MultiSelect(t *testing.T) {
	ov := NewQuestionOverlay(&QuestionAskedView{
		RequestID: "q3",
		Questions: []QuestionItem{{
			Question:    "要启用哪些？",
			MultiSelect: true,
			Options: []QuestionOptionItem{
				{Label: "甲"}, {Label: "乙"}, {Label: "丙"},
			},
		}},
	})
	ov.ToggleCurrentChoice() // 勾甲
	ov.MoveCursor(1)
	ov.ToggleCurrentChoice() // 勾乙
	dec, ok := ov.Confirm()
	if !ok {
		t.Fatal("应能提交")
	}
	got := dec.Answers["要启用哪些？"]
	if !strings.Contains(got, "甲") || !strings.Contains(got, "乙") {
		t.Fatalf("多选答案=%q，应包含甲与乙", got)
	}
	if strings.Contains(got, "丙") {
		t.Fatalf("多选答案=%q，不应包含未勾选的丙", got)
	}
}

// TestQuestionOverlay_OpenQuestion 无选项的开放题。
func TestQuestionOverlay_OpenQuestion(t *testing.T) {
	ov := NewQuestionOverlay(&QuestionAskedView{
		RequestID: "q4",
		Questions: []QuestionItem{{Question: "你的目标是什么？"}},
	})
	out := StripANSI(strings.Join(ov.Render(60), "\n"))
	if !strings.Contains(out, "输入你的回答") {
		t.Fatalf("开放题应提示用输入框作答：\n%s", out)
	}
}

// TestPlanOverlay_ApproveAndReject 方案审批两个选项。
func TestPlanOverlay_ApproveAndReject(t *testing.T) {
	ov := NewPlanOverlay(&PlanApprovalView{
		RequestID: "p1",
		Plan:      "1. 改 A\n2. 改 B",
		AllowedPrompts: []AllowedPromptItem{
			{Tool: "bash", Prompt: "运行测试"},
		},
	})
	out := StripANSI(strings.Join(ov.Render(60), "\n"))
	for _, want := range []string{"方案待审批", "改 A", "运行测试"} {
		if !strings.Contains(out, want) {
			t.Errorf("渲染缺少 %q：\n%s", want, out)
		}
	}

	dec, ok := ov.Confirm()
	if !ok || !dec.Approved {
		t.Fatalf("默认应批准：approved=%v", dec.Approved)
	}
	ov.MoveCursor(1)
	dec, _ = ov.Confirm()
	if dec.Approved {
		t.Fatal("第二项应是驳回")
	}
}

// TestApp_OverlayBlocksInput 浮层打开时 Enter 不能把草稿发出去。
//
// 这是浮层存在的根本理由：否则用户在回答审批时按回车，
// 会把输入框里的文字当成提示词发出去。
func TestApp_OverlayBlocksInput(t *testing.T) {
	app, _ := newTestApp(t)
	submitted := false
	app.SetOnSubmit(func(string) { submitted = true })

	app.handleKey(Key{Runes: []rune("草稿")})
	app.ShowPermission(&PermissionAskedView{RequestID: "r", ToolName: "bash"})

	app.handleKey(Key{Name: "enter"})
	if submitted {
		t.Fatal("浮层打开时回车不应提交草稿")
	}
}

// TestApp_OverlayDecisionDelivered 作答结果交给回调。
func TestApp_OverlayDecisionDelivered(t *testing.T) {
	app, _ := newTestApp(t)
	var got Decision
	app.SetOnDecide(func(d Decision) { got = d })

	app.ShowPermission(&PermissionAskedView{RequestID: "req_x", ToolName: "bash"})
	app.handleKey(Key{Name: "down"})
	app.handleKey(Key{Name: "enter"})

	if got.RequestID != "req_x" {
		t.Fatalf("RequestID=%q", got.RequestID)
	}
	if got.Choice != 1 {
		t.Fatalf("Choice=%d，期望 1（本会话始终允许）", got.Choice)
	}
	if app.HasOverlay() {
		t.Fatal("作答后浮层应收起")
	}
}

// TestApp_OverlayEscCancels Esc 收起浮层并报告放弃。
func TestApp_OverlayEscCancels(t *testing.T) {
	app, _ := newTestApp(t)
	var got Decision
	app.SetOnDecide(func(d Decision) { got = d })

	app.ShowQuestion(&QuestionAskedView{
		RequestID: "q",
		Questions: []QuestionItem{{Question: "问", Options: []QuestionOptionItem{{Label: "A"}}}},
	})
	app.handleKey(Key{Name: "esc"})

	if !got.Cancelled {
		t.Fail()
	}
	if app.HasOverlay() {
		t.Fatal("Esc 后浮层应收起")
	}
}

// TestApp_OverlayRenderedInFrame 浮层内容出现在整帧里。
func TestApp_OverlayRenderedInFrame(t *testing.T) {
	term := newFakeTerminal(60, 20)
	app := NewApp(NewScreen(term))
	app.ShowPermission(&PermissionAskedView{RequestID: "r", ToolName: "bash", Risk: "dangerous"})
	app.render()

	out := StripANSI(term.output())
	if !strings.Contains(out, "权限确认") || !strings.Contains(out, "bash") {
		t.Fatalf("整帧应包含浮层内容：\n%s", out)
	}
}
