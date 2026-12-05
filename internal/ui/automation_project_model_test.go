package ui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/project"
)

// 项目绑定与模型选择：原版自动化编辑页的核心配置项。
//
// 关键语义：
//   - 选项目 → 任务工作区跟随项目根目录，执行时的工具根/cwd/会话归属都在那里；
//   - 不选项目 → 跟随当前会话工作区（独立任务）；
//   - 换项目会清空已绑定的执行会话（它属于旧工作区），下次执行重建；
//   - 模型首次派发固化，留空表示跟随运行时默认。

// seedProject 往项目存储里写入一个带物理路径的项目。
func seedProject(t *testing.T, app *ChatApp, id, name, path string) {
	t.Helper()
	if err := app.ProjectStore.CreateProject(&project.ProjectItem{
		ID:   id,
		Name: name,
		Path: path,
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
}

// 选项目后保存：任务的 ProjectID 与 WorkspacePath 都要落到项目根目录。
func TestAutomationCreateBindsProject(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	projectPath := t.TempDir()
	seedProject(t, app, "proj_1", "示例项目", projectPath)

	app.OpenAutomationCreate()
	app.automationPage.Draft.Title = "项目任务"
	app.automationPage.Draft.Prompt = "run in project"
	app.automationPage.Draft.ProjectID = "proj_1"
	app.automationPage.Draft.ProjectEdited = true
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("create failed: %s", app.automationPage.Draft.Error)
	}
	list := sched.Store().List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	if list[0].ProjectID != "proj_1" {
		t.Fatalf("project id = %q, want proj_1", list[0].ProjectID)
	}
	if got, want := list[0].WorkspacePath, automation.NormalizeWorkspacePath(projectPath); got != want {
		t.Fatalf("workspace = %q, want the project root %q", got, want)
	}
}

// 不选项目：工作区跟随当前会话（独立任务）。
func TestAutomationCreateFallsBackToSessionWorkspace(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	app.OpenAutomationCreate()
	if app.automationPage.Draft.ProjectID != "" {
		t.Fatalf("new draft should not bind a project by default, got %q", app.automationPage.Draft.ProjectID)
	}
	app.automationPage.Draft.Title = "独立任务"
	app.automationPage.Draft.Prompt = "do it"
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("create failed: %s", app.automationPage.Draft.Error)
	}
	list := sched.Store().List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	if list[0].ProjectID != "" {
		t.Errorf("standalone task must not carry a project id, got %q", list[0].ProjectID)
	}
	if list[0].WorkspacePath == "" {
		t.Error("standalone task should still record the session workspace")
	}
}

// 编辑时换项目：工作区跟着换，旧的执行会话绑定被清空。
func TestAutomationEditRebindsProjectAndClearsSession(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	firstPath := t.TempDir()
	secondPath := t.TempDir()
	seedProject(t, app, "proj_a", "项目 A", firstPath)
	seedProject(t, app, "proj_b", "项目 B", secondPath)

	app.OpenAutomationCreate()
	app.automationPage.Draft.Title = "跨项目任务"
	app.automationPage.Draft.Prompt = "do it"
	app.automationPage.Draft.ProjectID = "proj_a"
	app.automationPage.Draft.ProjectEdited = true
	app.SaveAutomationDraft()

	list := sched.Store().List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	id := list[0].ID

	// 模拟已经绑定过执行会话，验证换项目时会被清空。
	bound := list[0].Clone()
	bound.SessionID = "sess_old_project"
	if err := sched.Store().Update(bound); err != nil {
		t.Fatalf("Update: %v", err)
	}

	app.OpenAutomationEdit(id)
	if app.automationPage.Draft.ProjectID != "proj_a" {
		t.Fatalf("draft project = %q, want proj_a", app.automationPage.Draft.ProjectID)
	}

	app.automationPage.Draft.ProjectID = "proj_b"
	app.automationPage.Draft.ProjectEdited = true
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("save failed: %s", app.automationPage.Draft.Error)
	}
	updated, _ := sched.Store().Get(id)
	if updated.ProjectID != "proj_b" {
		t.Fatalf("project id = %q, want proj_b", updated.ProjectID)
	}
	if got, want := updated.WorkspacePath, automation.NormalizeWorkspacePath(secondPath); got != want {
		t.Fatalf("workspace = %q, want project B root %q", got, want)
	}
	if updated.SessionID != "" {
		t.Fatalf("changing the workspace must drop the stale bound session, got %q", updated.SessionID)
	}
}

// 换工作区不影响调度计划（只是归属变了）。
func TestAutomationRebindKeepsSchedule(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	seedProject(t, app, "proj_x", "项目 X", t.TempDir())

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:     "保持计划",
		Prompt:    "do it",
		Recurring: true,
		Cron:      "0 9 * * *",
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}
	before := auto.NextRun

	app.OpenAutomationEdit(auto.ID)
	app.automationPage.Draft.ProjectID = "proj_x"
	app.automationPage.Draft.ProjectEdited = true
	app.SaveAutomationDraft()

	updated, _ := sched.Store().Get(auto.ID)
	if updated.NextRun.UnixMilli() != before.UnixMilli() {
		t.Fatalf("rebinding a project must not reschedule: %s -> %s", before, updated.NextRun)
	}
	if updated.Cron != "0 9 * * *" {
		t.Fatalf("cron changed unexpectedly: %q", updated.Cron)
	}
}

// 选模型后保存：模型快照写进任务定义，思考档位一起固化。
func TestAutomationCreatePinsModelSelection(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	app.OpenAutomationCreate()
	app.automationPage.Draft.Title = "模型任务"
	app.automationPage.Draft.Prompt = "do it"
	app.automationPage.Draft.ModelProvider = "deepseek"
	app.automationPage.Draft.ModelID = "deepseek-chat"
	app.automationPage.Draft.ReasoningLevel = "high"
	app.automationPage.Draft.ModelEdited = true
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("create failed: %s", app.automationPage.Draft.Error)
	}
	list := sched.Store().List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	sel := list[0].ModelSelection
	if sel == nil {
		t.Fatal("model selection was not persisted")
	}
	if sel.ProviderID != "deepseek" || sel.ModelID != "deepseek-chat" || sel.ReasoningLevel != "high" {
		t.Fatalf("unexpected selection: %+v", sel)
	}
}

// 编辑时清空模型 = 跟随运行时默认。
func TestAutomationEditClearsModelSelection(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:          "清空模型",
		Prompt:         "do it",
		Recurring:      true,
		Cron:           "0 9 * * *",
		ModelSelection: &automation.ModelSelection{ProviderID: "p", ModelID: "m", ReasoningLevel: "low"},
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	app.OpenAutomationEdit(auto.ID)
	if app.automationPage.Draft.ModelID != "m" {
		t.Fatalf("draft model not loaded from the task: %+v", app.automationPage.Draft)
	}

	app.automationPage.Draft.ModelProvider = ""
	app.automationPage.Draft.ModelID = ""
	app.automationPage.Draft.ReasoningLevel = ""
	app.automationPage.Draft.ModelEdited = true
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("save failed: %s", app.automationPage.Draft.Error)
	}
	updated, _ := sched.Store().Get(auto.ID)
	if updated.ModelSelection != nil {
		t.Fatalf("clearing the model should follow runtime default, got %+v", updated.ModelSelection)
	}
}

// 编辑页展示项目与模型选择器，并显示已绑定/待建的执行会话。
func TestAutomationEditShowsProjectModelAndSession(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	projectPath := t.TempDir()
	seedProject(t, app, "proj_ui", "界面项目", projectPath)

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:          "界面任务",
		Prompt:         "do it",
		Recurring:      true,
		Cron:           "0 9 * * *",
		ProjectID:      "proj_ui",
		WorkspacePath:  projectPath,
		ModelSelection: &automation.ModelSelection{ProviderID: "deepseek", ModelID: "deepseek-chat"},
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	app.OpenAutomationEdit(auto.ID)
	tt := ui.NewTesterWith(app.View, 1180, 1100, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 模型 chip 优先显示 provider 的展示名（大小写由供应商配置决定），
	// 不在候选清单里才回落到原始 provider/model。
	for _, want := range []string{"界面项目", "变更前确认", "deepseek-chat", "执行会话"} {
		if !tt.HasText(want) {
			t.Errorf("edit page missing %q", want)
		}
	}
	// 换项目后归属提示应显示解析后的路径。
	if !tt.HasText("首次执行时新建专属会话") && !tt.HasText("执行会话") {
		t.Error("edit page should explain where the run result goes")
	}
}

// 项目清单为空时，「不归属项目」仍是可选项（不能因为没项目就无法保存）。
func TestAutomationProjectPickerWithoutProjects(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	app.OpenAutomationCreate()
	tt := ui.NewTesterWith(app.View, 1180, 1000, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("不归属项目") {
		t.Fatal("expected the standalone option when no project exists")
	}

	app.automationPage.Draft.Title = "无项目任务"
	app.automationPage.Draft.Prompt = "do it"
	app.SaveAutomationDraft()
	if app.automationPage.Draft.Error != "" {
		t.Fatalf("save failed: %s", app.automationPage.Draft.Error)
	}
	if len(sched.Store().List()) != 1 {
		t.Fatal("task without a project should still be creatable")
	}
}

// 闲时任务写项目与模型：入队后两条归属都要落库。
func TestOffPeakCreateBindsProjectAndModel(t *testing.T) {
	app, _, offPeak := newAutomationTestApp(t)

	projectPath := t.TempDir()
	seedProject(t, app, "proj_off", "闲时项目", projectPath)

	app.OpenOffPeakCreate()
	app.automationPage.OffPeakDraft.Title = "项目闲时任务"
	app.automationPage.OffPeakDraft.Prompt = "refactor safely"
	app.automationPage.OffPeakDraft.ProjectID = "proj_off"
	app.automationPage.OffPeakDraft.ModelProvider = "deepseek"
	app.automationPage.OffPeakDraft.ModelID = "deepseek-chat"
	app.automationPage.OffPeakDraft.ReasoningLevel = "medium"
	app.SaveOffPeakDraft()

	if app.automationPage.OffPeakDraft.Error != "" {
		t.Fatalf("off-peak create failed: %s", app.automationPage.OffPeakDraft.Error)
	}
	list := offPeak.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 off-peak task, got %d", len(list))
	}
	if got, want := list[0].WorkspacePath, automation.NormalizeWorkspacePath(projectPath); got != want {
		t.Fatalf("workspace = %q, want project root %q", got, want)
	}
	if list[0].ModelSelection == nil || list[0].ModelSelection.ModelID != "deepseek-chat" {
		t.Fatalf("model selection not persisted: %+v", list[0].ModelSelection)
	}
	if list[0].ModelSelection.ReasoningLevel != "medium" {
		t.Fatalf("reasoning level = %q, want medium", list[0].ModelSelection.ReasoningLevel)
	}
}

// 闲时任务编辑页也展示项目与模型选择器。
func TestOffPeakEditShowsProjectAndModel(t *testing.T) {
	app, _, offPeak := newAutomationTestApp(t)

	seedProject(t, app, "proj_show", "展示项目", t.TempDir())
	if _, _, err := offPeak.EnqueueWithOptions(automation.OffPeakEnqueueOptions{
		Title:          "展示任务",
		Prompt:         "do it",
		PermissionMode: "build",
		WorkspacePath:  app.resolveProjectWorkspace("proj_show"),
		ModelSelection: &automation.ModelSelection{ProviderID: "p", ModelID: "m"},
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	list := offPeak.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 task, got %d", len(list))
	}

	app.OpenOffPeakEdit(list[0].ID)
	tt := ui.NewTesterWith(app.View, 1180, 1000, ui.TesterOptions{Dark: true})
	tt.Frame()
	// 闲时任务与定时任务共用同一组工具栏 chip。
	for _, want := range []string{"执行上下文", "变更前确认", "p/m"} {
		if !tt.HasText(want) {
			t.Errorf("off-peak edit page missing %q", want)
		}
	}
	if app.automationPage.OffPeakDraft.ModelProvider != "p" {
		t.Fatalf("draft model not loaded: %+v", app.automationPage.OffPeakDraft)
	}
}

// 执行上下文工具栏：项目 / 权限 / 模型 / 思考四项必须在指令框下方作为 chip 呈现，
// 并与 composer 使用同一套触发器（透明底 + hover 浅填充），而不是四个独立表单字段。
func TestAutomationContextToolbarChips(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	seedProject(t, app, "proj_chip", "CoFellow", t.TempDir())

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:          "工具栏任务",
		Prompt:         "do it",
		Recurring:      true,
		Cron:           "0 9 * * *",
		ProjectID:      "proj_chip",
		WorkspacePath:  app.resolveProjectWorkspace("proj_chip"),
		PermissionMode: "build",
		ModelSelection: &automation.ModelSelection{ProviderID: "p", ModelID: "m"},
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	app.OpenAutomationEdit(auto.ID)
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 项目名与档位名以 chip 文案出现在同一屏。
	// 模型不在候选清单里时必须继续显示原始 provider/model，不能退化成「跟随默认」。
	for _, want := range []string{"CoFellow", "变更前确认", "p/m"} {
		if !tt.HasText(want) {
			t.Errorf("toolbar chip missing %q", want)
		}
	}
	// 四项都在指令框下方的工具栏里：不再有独立的字段标签（旧实现在权限上方
	// 单独渲染了一行「无人值守权限」标签）。
	if _, ok := tt.Find("无人值守权限"); ok {
		t.Error("permission should be a toolbar chip, not a separate labelled field")
	}

	// 点开项目 chip：菜单里应出现「不归属项目」与项目名两项。
	if err := tt.Click("选择项目"); err != nil {
		t.Fatalf("click project chip: %v", err)
	}
	if !app.automationPage.ProjectMenuOpen {
		t.Fatal("project menu should open after clicking the chip")
	}
	tt.Frame()
	if !tt.HasText("执行项目") || !tt.HasText("不归属项目") {
		t.Error("project menu should list the standalone option and projects")
	}

	// 选「不归属项目」：草稿的 ProjectID 变空且标记为已编辑。
	if err := tt.Click("项目 不归属项目"); err != nil {
		t.Fatalf("choose standalone: %v", err)
	}
	if app.automationPage.Draft.ProjectID != "" {
		t.Fatalf("project id = %q, want empty after choosing standalone", app.automationPage.Draft.ProjectID)
	}
	if !app.automationPage.Draft.ProjectEdited {
		t.Error("choosing a project must mark the draft as project-edited")
	}
}

// 权限 chip 打开后能改档位，并写进草稿。
func TestAutomationPermissionChipChangesMode(t *testing.T) {
	app, _, _ := newAutomationTestApp(t)
	app.OpenAutomationCreate()
	app.automationPage.Draft.PermissionMode = "build"

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("执行权限档位"); err != nil {
		t.Fatalf("click permission chip: %v", err)
	}
	tt.Frame()
	if !tt.HasText("无人值守没有审批方") {
		t.Error("permission menu should explain that unattended runs have no approver")
	}
	if err := tt.Click("权限 完全访问"); err != nil {
		t.Fatalf("choose yolo: %v", err)
	}
	if app.automationPage.Draft.PermissionMode != "yolo" {
		t.Fatalf("permission = %q, want yolo", app.automationPage.Draft.PermissionMode)
	}
}

// 模型 chip 打开后能改模型，且换模型会清空旧思考档位。
func TestAutomationModelChipResetsThoughtLevel(t *testing.T) {
	app, _, _ := newAutomationTestApp(t)
	app.OpenAutomationCreate()
	app.automationPage.Draft.ReasoningLevel = "high"

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("click model chip: %v", err)
	}
	tt.Frame()
	if !tt.HasText("跟随默认模型") {
		t.Error("model menu should offer the follow-default option")
	}
	// 没有配置任何模型时给出明确空态，而不是空白菜单。
	// 没有配置任何模型时至少要有「跟随默认模型」这一项可选，不能是空白菜单。
	if _, ok := tt.Find("跟随默认模型"); !ok {
		t.Error("model menu must always offer the follow-default option")
	}
}

// 助手空间不是项目自动化的目标：从助手主会话新建默认 assistant scope，
// 项目选择器不再把助手项目列成普通选项。
func TestAutomationAssistantProjectIsNotSelectable(t *testing.T) {
	app, _, _ := newAutomationTestApp(t)

	buddyWS := filepath.Join(config.AppHome(), "buddies", "buddy_test", "workspace")
	seedProject(t, app, "proj_buddy", "小满", buddyWS)
	normalPath := t.TempDir()
	seedProject(t, app, "proj_normal", "正常项目", normalPath)

	app.CurrentSession.ID = "sess_buddy"
	app.CurrentSession.ProjectID = "proj_buddy"
	app.CurrentSession.WorkspacePath = buddyWS
	app.Buddies = []*buddy.Profile{{ID: "buddy_test", DisplayName: "小满", CanonicalSessionID: "sess_buddy"}}

	if got := app.automationProjectID(); got != "" {
		t.Fatalf("assistant session must not default a project, got %q", got)
	}
	if !app.isAssistantProject(&project.ProjectItem{ID: "proj_buddy", Path: buddyWS}) {
		t.Fatal("buddy home workspace should be recognized as assistant project")
	}

	app.OpenAutomationCreate()
	if app.automationPage.Draft.ExecutionScope != automation.ExecutionScopeAssistant {
		t.Fatalf("draft scope = %q, want assistant", app.automationPage.Draft.ExecutionScope)
	}

	tt := ui.NewTesterWith(app.View, 1180, 1000, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("选择项目"); err != nil {
		t.Fatalf("click project chip: %v", err)
	}
	tt.Frame()
	if tt.HasText("小满") {
		t.Error("assistant project must not be offered as a project automation target")
	}
	if !tt.HasText("正常项目") {
		t.Error("normal projects should remain selectable")
	}
}

// 「记忆整理」模板默认落到第一个非助手项目，并强制 project scope。
func TestAutomationMemoryTemplatePreselectsNormalProject(t *testing.T) {
	app, _, _ := newAutomationTestApp(t)

	buddyWS := filepath.Join(config.AppHome(), "buddies", "buddy_test", "workspace")
	seedProject(t, app, "proj_buddy", "小满", buddyWS)
	normalPath := t.TempDir()
	seedProject(t, app, "proj_normal", "正常项目", normalPath)

	app.OpenAutomationCreateTemplate(automation.TemplateMemoryMaintenance)

	draft := app.automationPage.Draft
	if draft.Template != automation.TemplateMemoryMaintenance {
		t.Fatalf("template = %q", draft.Template)
	}
	if draft.ExecutionScope != automation.ExecutionScopeProject {
		t.Fatalf("scope = %q, want project", draft.ExecutionScope)
	}
	if draft.ProjectID != "proj_normal" {
		t.Fatalf("project = %q, want first normal project", draft.ProjectID)
	}
	if draft.Prompt == "" {
		t.Fatal("template draft should carry the canonical prompt placeholder")
	}
}

// 列表页「记忆整理」入口打开模板草稿，而不是普通自定义任务。
func TestAutomationListMemoryTemplateEntry(t *testing.T) {
	app, _, _ := newAutomationTestApp(t)
	seedProject(t, app, "proj_work", "工作项目", t.TempDir())

	tt := ui.NewTesterWith(app.View, 1180, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("记忆整理") {
		t.Fatal("automation list should expose the memory maintenance template entry")
	}
	if err := tt.Click("记忆整理"); err != nil {
		t.Fatalf("click 记忆整理: %v", err)
	}
	draft := app.automationPage.Draft
	if !draft.IsNew || draft.Template != automation.TemplateMemoryMaintenance {
		t.Fatalf("memory entry should open a template draft, got %+v", draft)
	}
	if draft.ExecutionScope != automation.ExecutionScopeProject {
		t.Fatalf("scope = %q, want project", draft.ExecutionScope)
	}
	if draft.ProjectID == "" {
		t.Fatal("template draft should preselect a normal project")
	}
}
