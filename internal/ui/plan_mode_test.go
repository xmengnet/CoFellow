package ui

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestSelectPermissionModePersists 档位切换必须落盘、更新界面并通知宿主，
// 且重启后维持。档位现在不含 plan（计划是独立开关，见下一个用例）。
func TestSelectPermissionModePersists(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanCtrl = plan.NewController()

	var notified []string
	app.OnPermissionModeChanged = func(mode string) { notified = append(notified, mode) }

	app.selectPermissionMode(config.PermissionModeYolo)
	if app.PermissionMode != config.PermissionModeYolo {
		t.Errorf("permission mode = %q, want yolo", app.PermissionMode)
	}
	if len(notified) != 1 || notified[0] != config.PermissionModeYolo {
		t.Errorf("host should be notified of the switch, got %v", notified)
	}

	// 档位是配置事实：切换后必须立即落盘，重启后维持。
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Permission.Mode != config.PermissionModeYolo {
		t.Errorf("persisted mode = %q, want yolo", cfg.Permission.Mode)
	}

	restarted := NewChatApp(nil, nil, nil, nil)
	if restarted.PermissionMode != config.PermissionModeYolo {
		t.Errorf("restarted mode = %q, want yolo from config", restarted.PermissionMode)
	}
}

// TestPlanEnabledAndModeAreIndependent 计划开关与权限档位是两个独立事实：
// 切档位不能顺手改计划开关，关计划也不能改档位。它们分别写盘、分别回调。
func TestPlanEnabledAndModeAreIndependent(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanCtrl = plan.NewController()

	var modes []string
	var plans []bool
	app.OnPermissionModeChanged = func(mode string) { modes = append(modes, mode) }
	app.OnPlanEnabledChanged = func(enabled bool) { plans = append(plans, enabled) }

	// 默认计划开启（等价于旧版 plan 档位的首轮体验）。
	app.setPlanEnabled(true)
	if !app.PlanCtrl.IsInPlanMode() {
		t.Fatal("plan controller should enter plan mode when enabled")
	}

	// 切档位：计划态保持，档位回调触发，计划回调不触发。
	app.selectPermissionMode(config.PermissionModeBuild)
	if !app.PlanCtrl.IsInPlanMode() {
		t.Error("switching the permission mode must not turn plan mode off")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("mode = %q, want build", app.PermissionMode)
	}
	if len(modes) != 1 || len(plans) != 1 {
		t.Errorf("expected exactly one mode callback and one plan callback, got modes=%v plans=%v", modes, plans)
	}

	// 关计划：档位保持，计划态退出，计划回调触发。
	app.setPlanEnabled(false)
	if app.PlanCtrl.IsInPlanMode() {
		t.Error("plan mode should be off after setPlanEnabled(false)")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("turning plan off must not change the mode, got %q", app.PermissionMode)
	}
	if len(modes) != 1 || len(plans) != 2 {
		t.Errorf("expected mode callback unchanged and a second plan callback, got modes=%v plans=%v", modes, plans)
	}

	// 两者分别落盘。
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Permission.Mode != config.PermissionModeBuild {
		t.Errorf("persisted mode = %q, want build", cfg.Permission.Mode)
	}
	if cfg.Permission.PlanModeEnabled() {
		t.Error("persisted planEnabled should be false")
	}
}

// TestSessionSwitchResetsPlanState 计划运行态是会话级的：
// 切到另一个会话时必须清掉，不能把上一个会话的方案卡片带过去。
// 档位与计划开关都是配置事实，不随会话切换重置。
func TestSessionSwitchResetsPlanState(t *testing.T) {
	// 必须隔离 AppHome：切会话会把全局配置里的计划开关投影回界面
	// （applyExecutionBaselineLocked，这是「计划开关属于配置事实」的正确实现），
	// 不隔离时会读到真实 ~/.cofellow/config.json，上一个用例或用户的
	// planEnabled 会让 PlanEnabled 被改写，表现为「切会话重置了配置事实」。
	app, _, _ := newIsolatedChatApp(t)
	app.PlanCtrl = plan.NewController()
	app.PermissionMode = config.PermissionModeBuild
	app.PlanEnabled = true
	app.PlanExpanded = true
	app.PlanCtrl.EnterPlanMode()

	app.mu.Lock()
	app.activateSessionLocked(&session.Session{ID: "sess_other", WorkspacePath: "."}, false)
	app.mu.Unlock()

	if app.PlanCtrl.IsInPlanMode() {
		t.Error("plan mode leaked into another session")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("permission mode = %q, 档位是配置事实，切会话不应重置", app.PermissionMode)
	}
	if !app.PlanEnabled {
		t.Error("planEnabled is a config fact and must not reset on session switch")
	}
	if app.PlanExpanded {
		t.Error("PlanExpanded should reset when switching sessions")
	}
}

// TestQuestionFlowKeepsProgressPerRequest 验证多题澄清的 UI 进度按 RequestID 归属：
// 同一批提问内切题保留答案，新批次必须从第一题、空答案重新开始。
func TestQuestionFlowKeepsProgressPerRequest(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	questions := []plan.Question{
		{Question: "第一题", Options: []plan.QuestionOption{{Label: "A"}, {Label: "B"}}},
		{Question: "第二题", Options: []plan.QuestionOption{{Label: "C"}, {Label: "D"}}},
	}

	app.prepareQuestionFlow("req_1", questions)
	app.SelectedAnswers["第一题"] = "A"
	app.QuestionFlow.Index = 1
	app.prepareQuestionFlow("req_1", questions)
	if app.QuestionFlow.Index != 1 || app.SelectedAnswers["第一题"] != "A" {
		t.Fatalf("same request lost progress: flow=%+v answers=%+v", app.QuestionFlow, app.SelectedAnswers)
	}

	app.prepareQuestionFlow("req_2", questions)
	if app.QuestionFlow.RequestID != "req_2" || app.QuestionFlow.Index != 0 {
		t.Fatalf("new request did not reset flow: %+v", app.QuestionFlow)
	}
	if len(app.SelectedAnswers) != 0 {
		t.Fatalf("new request must clear previous answers, got %+v", app.SelectedAnswers)
	}

	app.prepareQuestionFlow("req_2", nil)
	if app.QuestionFlow != (QuestionFlowState{}) {
		t.Fatalf("empty pending questions should clear flow, got %+v", app.QuestionFlow)
	}
}

// TestYoloRequiresConfirmation 切到完全访问前必须二次确认：
// 直接调用 requestSwitchMode 不应立即落值，而是打开确认弹窗。
func TestYoloRequiresConfirmation(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PermissionMode = config.PermissionModeBuild

	app.requestSwitchMode(config.PermissionModeYolo)

	if !app.YoloConfirmOpen {
		t.Fatal("switching to yolo should open the confirmation modal")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("mode changed before confirmation: %q", app.PermissionMode)
	}
}

// TestNonYoloSwitchSkipsConfirmation 其它档位不走确认，直接落值。
func TestNonYoloSwitchSkipsConfirmation(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PermissionMode = config.PermissionModeBuild

	app.requestSwitchMode(config.PermissionModeGuarded)

	if app.YoloConfirmOpen {
		t.Fatal("guarded must not require yolo confirmation")
	}
	if app.PermissionMode != config.PermissionModeGuarded {
		t.Errorf("mode = %q, want guarded", app.PermissionMode)
	}
}

// TestApplyInitialPlanStateSyncsController 构造期 PlanCtrl 尚未注入，
// syncPermissionModeFromConfig 无法进入计划态；注入后必须补一次，
// 否则界面显示计划模式而控制器停在 none。
func TestApplyInitialPlanStateSyncsController(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanEnabled = true

	app.PlanCtrl = plan.NewController()
	if app.PlanCtrl.IsInPlanMode() {
		t.Fatal("controller should start outside plan mode")
	}

	app.ApplyInitialPlanState()

	if !app.PlanCtrl.IsInPlanMode() {
		t.Fatal("ApplyInitialPlanState should sync the controller with PlanEnabled")
	}
}

// TestInteractionDockShowsOneCardAtATime 验证交互坞同一时刻只展示最优先的一张阻塞卡片
// （权限审批 → 澄清提问 → 方案审批），处理完一张后自动展示下一张，绝不叠放在一起。
func TestInteractionDockShowsOneCardAtATime(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.PermissionRisk = func(string, json.RawMessage) permission.Risk { return permission.RiskDangerous }
	// 审批卡只展示「当前显示会话」的请求：本用例的请求都标了 s1，
	// 必须真的停在该会话上，否则（正确地）不会出卡。
	app.CurrentSession = &session.Session{ID: "s1"}
	ctrl := plan.NewController()
	app.PlanCtrl = ctrl
	_ = ctrl.EnterPlanMode()
	_ = ctrl.ExitPlanMode("Step 1: Review plan", nil)

	// 1. 先进入澄清提问 + 计划卡片并存状态：只应展示澄清提问，不与计划卡片叠放。
	qDone := make(chan map[string]string, 1)
	go func() {
		ans, _ := ctrl.AskQuestions(context.Background(), []plan.Question{{
			Header:   "Clarify",
			Question: "Select runtime mode",
			Options:  []plan.QuestionOption{{Label: "Fast"}, {Label: "Safe"}},
		}})
		qDone <- ans
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(ctrl.GetPendingQuestions()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}

	// 2. 同时发起两条权限审批：应优先展示第 1 条权限卡（并显示待审批 1 / 2），
	//    同时隐藏澄清提问和计划审批卡。
	permCtx, permCancel := context.WithCancel(context.Background())
	defer permCancel()
	go func() {
		_, _ = app.AskPermission(permCtx, permission.Request{ToolName: "bash", SessionID: "s1"})
	}()
	go func() {
		_, _ = app.AskPermission(permCtx, permission.Request{ToolName: "write", SessionID: "s1"})
	}()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		n := len(app.PendingPermissions)
		app.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderInteractionDock(c, 640)
	}, 760, 560, ui.TesterOptions{Dark: true})

	tt.Frame()
	if !tt.HasText("权限确认") || !tt.HasText("待审批 1 / 2") {
		t.Fatalf("expected single permission dock with queue badge, got texts=%v", tt.Texts())
	}
	if tt.HasText("Select runtime mode") || tt.HasText("Step 1: Review plan") {
		t.Fatal("permission dock must not stack with question card or plan card")
	}

	// 审批完第 1 条权限 → 切换到第 2 条权限，仍不显示澄清提问。
	app.SubmitPermission(permission.Allow, permission.ScopeOnce, "ok", false)
	tt.Frame()
	if !tt.HasText("权限确认") || tt.HasText("待审批 1 / 2") {
		t.Fatalf("expected second permission dock without multi badge, got texts=%v", tt.Texts())
	}
	if tt.HasText("Select runtime mode") {
		t.Fatal("question card must wait until all pending permissions settle")
	}

	// 审批完第 2 条权限 → 自动切到澄清提问卡（计划卡片仍等待提问提交）。
	app.SubmitPermission(permission.Allow, permission.ScopeOnce, "ok", false)
	tt.Frame()
	if !tt.HasText("Select runtime mode") {
		t.Fatalf("expected question card after permissions settled, got texts=%v", tt.Texts())
	}
	if tt.HasText("Step 1: Review plan") {
		t.Fatal("plan card must not stack with question card")
	}

	// 提交澄清答案 → 自动切到计划审批卡片。
	if err := tt.Click("Fast"); err != nil {
		t.Fatalf("click option: %v", err)
	}
	if err := tt.Click("提交"); err != nil {
		t.Fatalf("submit question: %v", err)
	}
	<-qDone
	tt.Frame()
	if !tt.HasText("Step 1: Review plan") {
		t.Fatalf("expected plan card after question submitted, got texts=%v", tt.Texts())
	}
}

func TestToggleMultiAnswer(t *testing.T) {
	got := toggleMultiAnswer("", "Go")
	got = toggleMultiAnswer(got, "Go 1.27")
	if got != "Go, Go 1.27" {
		t.Fatalf("after adding two options = %q", got)
	}
	got = toggleMultiAnswer(got, "Go")
	if got != "Go 1.27" {
		t.Fatalf("removing Go must not corrupt Go 1.27 or leave comma, got %q", got)
	}
	got = toggleMultiAnswer(got, "Go 1.27")
	if got != "" {
		t.Fatalf("removing last option must produce empty string, got %q", got)
	}
}

func TestSessionSwitchWithRegistryKeepsBackgroundPlan(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanReg = plan.NewRegistry(func(string) *plan.Controller {
		return plan.NewController()
	})

	sessA := &session.Session{ID: "sess_plan_a", WorkspacePath: "."}
	sessB := &session.Session{ID: "sess_plan_b", WorkspacePath: "."}

	app.mu.Lock()
	app.activateSessionLocked(sessA, false)
	app.mu.Unlock()

	ctrlA := app.PlanReg.For(sessA.ID)
	_ = ctrlA.EnterPlanMode()
	_ = ctrlA.ExitPlanMode("Plan A", nil)

	app.mu.Lock()
	app.activateSessionLocked(sessB, false)
	app.mu.Unlock()

	if !ctrlA.IsInPlanMode() {
		t.Fatal("switching away in multi-session mode must not cancel session A's plan controller")
	}
	if app.PlanReg.For(sessB.ID).IsInPlanMode() {
		t.Fatal("session B must not inherit session A's plan mode")
	}
}

// TestQuestionCustomAnswerMergesAndClearsOption 验证「输入你的回答」与原版一致的语义：
// 单选题里输入自定义回答会清掉已选选项，提交时按题面合并成一条答案。
func TestQuestionCustomAnswerMergesAndClearsOption(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	questions := []plan.Question{
		{Question: "用哪种方案？", Options: []plan.QuestionOption{{Label: "A"}, {Label: "B"}}},
		{Question: "注意事项？", Options: []plan.QuestionOption{{Label: "无"}}},
	}

	// 先选选项，再输入：单选应互斥。
	app.SelectedAnswers["用哪种方案？"] = "A"
	app.applyQuestionCustomChange("用哪种方案？", "用一个自定义方案", false)
	if _, ok := app.SelectedAnswers["用哪种方案？"]; ok {
		t.Fatalf("typing a custom answer must clear the single-select option, got %+v", app.SelectedAnswers)
	}

	// 多选允许并存。
	app.SelectedAnswers["注意事项？"] = "无"
	app.applyQuestionCustomChange("注意事项？", "记得跑测试", true)
	if app.SelectedAnswers["注意事项？"] != "无" {
		t.Fatalf("multi-select option must survive custom input, got %+v", app.SelectedAnswers)
	}

	merged := composeQuestionAnswers(questions, app.SelectedAnswers, app.QuestionCustomAnswers)
	if merged["用哪种方案？"] != "用一个自定义方案" {
		t.Fatalf("single-select answer = %q, want the custom text", merged["用哪种方案？"])
	}
	if merged["注意事项？"] != "无, 记得跑测试" {
		t.Fatalf("multi-select answer = %q, want option and custom joined", merged["注意事项？"])
	}

	// 完全未作答的题目不能以空字符串出现在答案里。
	empty := composeQuestionAnswers(questions, map[string]string{}, map[string]string{})
	if len(empty) != 0 {
		t.Fatalf("unanswered questions must be omitted, got %+v", empty)
	}

	// 换批必须清空手输答案与缓冲，避免下一批复用。
	app.resetQuestionAnswers()
	if len(app.QuestionCustomAnswers) != 0 || app.QuestionCustomText != "" || app.QuestionCustomFor != "" {
		t.Fatalf("resetQuestionAnswers left state: custom=%+v text=%q for=%q",
			app.QuestionCustomAnswers, app.QuestionCustomText, app.QuestionCustomFor)
	}
}

// TestQuestionCustomBufferFollowsQuestion 验证手输缓冲按「批次 + 题面」回填：
// 翻页时换成该题已存的答案，同一题不重置（否则每次敲字都被覆盖）。
func TestQuestionCustomBufferFollowsQuestion(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	questions := []plan.Question{
		{Question: "第一题", Options: []plan.QuestionOption{{Label: "A"}}},
		{Question: "第二题", Options: []plan.QuestionOption{{Label: "B"}}},
	}
	app.QuestionCustomAnswers = map[string]string{"第二题": "已存答案"}

	app.syncQuestionCustomBuffer("req_1", questions)
	if app.QuestionCustomText != "" {
		t.Fatalf("first question has no saved answer, buffer = %q", app.QuestionCustomText)
	}

	// 用户在第一题输入，然后翻到第二题：缓冲换成第二题已存答案。
	app.QuestionCustomText = "第一题的输入"
	app.QuestionFlow.Index = 1
	app.syncQuestionCustomBuffer("req_1", questions)
	if app.QuestionCustomText != "已存答案" {
		t.Fatalf("buffer should follow the question, got %q", app.QuestionCustomText)
	}

	// 同一题重复渲染不重置缓冲（否则每帧都把用户正在敲的字覆盖掉）。
	app.QuestionCustomText = "正在输入"
	app.syncQuestionCustomBuffer("req_1", questions)
	if app.QuestionCustomText != "正在输入" {
		t.Fatalf("same question must keep the live buffer, got %q", app.QuestionCustomText)
	}
}

// TestQuestionDockHidesComposer 验证提问卡出现时不再挂载输入卡：
// 卡片自带「输入你的回答...」，两张输入框并排会让人不知道往哪写。
func TestQuestionDockHidesComposer(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	ctrl := plan.NewController()
	app.PlanCtrl = ctrl
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "hi", Done: true}}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderChatWorkflow(c)
	}, 900, 640, ui.TesterOptions{Dark: true})
	// 输入卡的占位文案不是一段文本（它是编辑器的属性），只能从可访问树读；
	// 用「多行输入框 + 该占位符」判定 Composer 是否真的挂上了。
	composerVisible := func() bool {
		want := app.composerPlaceholder()
		for _, a := range tt.AccessAll() {
			if a.Multiline && a.Placeholder == want {
				return true
			}
		}
		return false
	}
	tt.Frame()
	if !composerVisible() {
		t.Fatalf("composer should render without a pending question, texts=%v", tt.Texts())
	}

	done := make(chan struct{})
	go func() {
		_, _ = ctrl.AskQuestions(context.Background(), []plan.Question{{
			Header:   "确认",
			Question: "选哪个方向？",
			Options:  []plan.QuestionOption{{Label: "左"}, {Label: "右"}},
		}})
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(ctrl.GetPendingQuestions()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}

	tt.Frame()
	if !tt.HasText("选哪个方向？") {
		t.Fatalf("question card should render, texts=%v", tt.Texts())
	}
	if composerVisible() {
		t.Fatal("composer must be hidden while the question card is shown")
	}

	// 忽略提问：卡片消失、输入卡回归，且内核收到的是 decline 而不是空答案。
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("click 忽略: %v", err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("忽略 did not unblock the pending question")
	}
	tt.Frame()
	if tt.HasText("选哪个方向？") {
		t.Fatal("question card should disappear after 忽略")
	}
	if !composerVisible() {
		t.Fatalf("composer should come back after 忽略, texts=%v", tt.Texts())
	}
}

// TestQuestionCardKeyboardSelection 验证截图里写明的键盘路径：
// Tab 进入选项、↓ 移动、空格选中（mygo 对聚焦的可点击元素内建 Space/Enter 激活）。
func TestQuestionCardKeyboardSelection(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	ctrl := plan.NewController()
	app.PlanCtrl = ctrl
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "hi", Done: true}}

	go func() {
		_, _ = ctrl.AskQuestions(context.Background(), []plan.Question{{
			Question: "选哪个方向？",
			Options:  []plan.QuestionOption{{Label: "左"}, {Label: "右"}},
		}})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(ctrl.GetPendingQuestions()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderChatWorkflow(c)
	}, 900, 640, ui.TesterOptions{Dark: true})
	tt.Frame()

	// Tab 从卡片外进入焦点组，↓ 在选项间移动，空格选中。
	// 焦点顺序：输入卡工具条 → 卡片内的选项组；逐个 Tab 直到落在选项上。
	reached := false
	for i := 0; i < 20 && !reached; i++ {
		tt.Key(0, ui.KeyTab)
		// 焦点组按 Tab 进入最后一个焦点项（首项），↓ 走到第二个选项。
		for j := 0; j < 4; j++ {
			if tt.Focused("左") {
				reached = true
				break
			}
			tt.Key(0, ui.KeyDown)
		}
	}
	if !reached {
		t.Fatal("Tab/↓ could not reach the option")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()

	if app.SelectedAnswers["选哪个方向？"] != "左" {
		t.Fatalf("keyboard selection did not land in SelectedAnswers, got %+v", app.SelectedAnswers)
	}
}

// 驳回后 ExitPlanMode 工具会把状态扳回 in_plan_mode；交互坞不能再按
// IsInPlanMode 渲染，否则计划卡会以“制定中”常驻（原版按 pending 交互生命周期）。
func TestPlanCardHiddenAfterRejectReturnsToPlanning(t *testing.T) {
	app := newProjectExecutionApp(t, "alpha")
	app.PlanCtrl = plan.NewController()
	app.enterDraft("", "", ".")

	if err := app.PlanCtrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if err := app.PlanCtrl.ExitPlanMode("# 方案", nil); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("实施计划"); !ok {
		t.Fatal("plan card should render while pending_review")
	}

	if err := app.PlanCtrl.RejectPlan("需要修改"); err != nil {
		t.Fatalf("RejectPlan: %v", err)
	}
	app.PlanCtrl.ReturnToPlanning()
	tt.Frame()
	if _, ok := tt.Find("实施计划"); ok {
		t.Fatal("plan card must disappear after reject returns to planning")
	}
}
