package ui

// automation_state.go：自动化管理页的视图状态与业务动作。
//
// 分层约定（与插件市场一致）：
//   - 页面状态只存在 ChatApp（视图模式、筛选、编辑草稿、运行历史缓存）；
//   - 业务事实只存在 automation.Store（SQLite 权威）；UI 每帧重读快照，
//     不缓存任务定义，避免「界面上改了但库里没改」的双份事实；
//   - 所有写动作都调 Scheduler/Store 的领域方法，不在 UI 里拼状态机。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/locales"
)

// AutomationViewMode 是自动化主视图的页面模式（列表 / 编辑定时任务 / 编辑闲时任务）。
type AutomationViewMode int

const (
	// AutomationViewList 列表页（默认）。
	AutomationViewList AutomationViewMode = iota
	// AutomationViewEditCron 定时任务编辑页。
	AutomationViewEditCron
	// AutomationViewEditOffPeak 闲时任务编辑页。
	AutomationViewEditOffPeak
)

// AutomationPageTab 是列表页顶部的两个页签。
type AutomationPageTab int

const (
	AutomationTabScheduled AutomationPageTab = iota
	AutomationTabOffPeak
)

// AutomationStatusFilter 是列表页的状态筛选。
type AutomationStatusFilter int

const (
	AutomationFilterAll AutomationStatusFilter = iota
	AutomationFilterActive
	AutomationFilterPaused
	AutomationFilterCompleted
	AutomationFilterFailed
)

// AutomationEditTab 是编辑页的两个页签。
type AutomationEditTab int

const (
	AutomationEditTabSettings AutomationEditTab = iota
	AutomationEditTabHistory
)

// AutomationScheduleKind 是编辑页「调度」字段的三种形态。
type AutomationScheduleKind int

const (
	// AutomationScheduleInterval 「每 N 个 <单位>」的循环任务（默认）。
	AutomationScheduleInterval AutomationScheduleKind = iota
	// AutomationScheduleCron 标准 5 段 cron（本地时区）。
	AutomationScheduleCron
	// AutomationScheduleOnce 从现在起 N 分钟后只执行一次。
	AutomationScheduleOnce
)

// automationUnitLabels 是「每 N 个单位」的单位文案与顺序（与调度规则单位一一对应）。
var automationUnitOrder = []automation.ScheduleUnit{
	automation.UnitMinute,
	automation.UnitHourly,
	automation.UnitDaily,
	automation.UnitWeekly,
	automation.UnitMonthly,
	automation.UnitYearly,
}

func automationUnitLabel(unit automation.ScheduleUnit) string {
	switch unit {
	case automation.UnitMinute:
		return locales.AutomationStateUnitMinute()
	case automation.UnitHourly:
		return locales.AutomationStateUnitHour()
	case automation.UnitDaily:
		return locales.AutomationStateUnitDay()
	case automation.UnitWeekly:
		return locales.AutomationStateUnitWeek()
	case automation.UnitMonthly:
		return locales.AutomationStateUnitMonth()
	case automation.UnitYearly:
		return locales.AutomationStateUnitYear()
	default:
		return string(unit)
	}
}

func automationUnitFromLabel(label string) automation.ScheduleUnit {
	for _, unit := range automationUnitOrder {
		if automationUnitLabel(unit) == label {
			return unit
		}
	}
	return automation.UnitMinute
}

// automationScheduleKindLabels / values 供分段控件使用（下标即枚举值）。
//
// 这些文案随语言切换，因此必须是函数而不是包级变量：包级变量会在 init 时
// 把当时的语言固化下来，之后切换语言不会生效。
func automationScheduleKindLabels() []string {
	return []string{
		locales.AutomationStateScheduleInterval(),
		locales.AutomationStateScheduleCron(),
		locales.AutomationStateScheduleOnce(),
	}
}

func automationStatusFilterLabels() []string {
	return []string{
		locales.AutomationStateFilterAll(),
		locales.AutomationStateFilterActive(),
		locales.AutomationStateFilterPaused(),
		locales.AutomationStateFilterCompleted(),
		locales.AutomationStateFilterFailed(),
	}
}

func automationPageTabLabels() []string {
	return []string{
		locales.AutomationStateTabScheduled(),
		locales.AutomationStateTabOffPeak(),
	}
}

func automationEditTabLabels() []string {
	return []string{
		locales.AutomationStateTabSettings(),
		locales.AutomationStateTabHistory(),
	}
}

// AutomationEditDraft 是编辑页的表单草稿。
//
// 里程碑：草稿只在内存里，保存时才写库。编辑已有任务时由 loadAutomationDraft
// 从任务快照填充；新建时用默认值。
type AutomationEditDraft struct {
	// IsNew 表示这是新建（保存时走 Create 而不是 Update）。
	IsNew bool
	// ID 是编辑已有任务时的 Automation ID；新建时为空。
	ID    string
	Title string
	// Prompt 是执行指令正文。
	Prompt string
	// ExecutionScope 决定结果写进哪个会话：session / project / assistant。
	// 从助手主会话新建时默认 assistant；项目任务由模板或显式选择决定。
	ExecutionScope string
	// Template 是内置任务模板；非空时指令正文只作说明，执行器按模板运行。
	Template string
	// automationContextDraft 是「执行上下文」四项（项目/权限/模型/思考）。
	// 定时任务与闲时任务共用同一组 chip 组件，因此字段也必须共用同一份定义，
	// 否则两页会出现「看起来一样、实际写不同字段」的分叉。
	automationContextDraft

	// 调度三选一。
	ScheduleKind AutomationScheduleKind
	Interval     int
	IntervalUnit automation.ScheduleUnit
	Cron         string
	DelayMinutes int
	Recurring    bool
	MaxRuns      int
	// ScheduleEdited 标记用户是否真的动过调度控件：
	// 只改标题/指令时不能重算 anchor，否则「每 10 分钟」会被悄悄重新计时。
	ScheduleEdited bool

	// Error 是校验或保存失败的提示，显示在表单底部。
	Error string
	// Saving 防止重复提交（保存/立即运行组合动作是 single-flight）。
	Saving bool
}

// automationContextDraft 是「执行上下文」的可编辑四项。
//
// 语义：
//   - 项目决定执行时的工作区根目录；不选则回落到当前会话工作区（独立任务）；
//   - 权限是无人值守执行档位，只能由用户选择，模型不可改；
//   - 模型三要素全空表示「跟随运行时默认」，否则首次派发时固化。
type automationContextDraft struct {
	PermissionMode string
	ProjectID      string
	WorkspacePath  string
	// ProjectEdited 标记用户真的换过项目/工作区：只有这时才重新绑定执行会话。
	ProjectEdited  bool
	ModelProvider  string
	ModelID        string
	ReasoningLevel string
	// ModelEdited 标记用户改过模型选择。
	ModelEdited bool
}

// automationRunHistoryState 是运行历史页的加载状态缓存。
type automationRunHistoryState struct {
	AutomationID string
	Runs         []*automation.AutomationRun
	Err          string
	Loading      bool
	LoadedAt     time.Time
}

// automationPageState 汇总自动化主视图的全部 UI 状态。
type automationPageState struct {
	View         AutomationViewMode
	PageTab      AutomationPageTab
	StatusFilter AutomationStatusFilter
	// EditTab 是编辑页当前页签（设置 / 运行历史）。
	EditTab AutomationEditTab
	// Draft 是定时任务编辑页草稿；View 为列表时无意义。
	Draft AutomationEditDraft
	// OffPeakDraft 是闲时任务编辑页草稿。
	OffPeakDraft OffPeakEditDraft
	// History 是当前编辑任务的运行历史缓存。
	History automationRunHistoryState
	// DeleteConfirmID 是待确认删除的任务 ID（弹窗）。
	DeleteConfirmID string
	// Notice / NoticeIsError 是页面顶部的即时反馈条。
	Notice        string
	NoticeIsError bool

	// 指令复合框工具栏的四个下拉开关（项目 / 权限 / 模型 / 思考）。
	ProjectMenuOpen    bool
	PermissionMenuOpen bool
	ModelMenuOpen      bool
	ThoughtMenuOpen    bool
}

// resetAutomationNotice 清掉一次性提示（切换页面时调用）。
func (s *automationPageState) resetAutomationNotice() {
	s.Notice = ""
	s.NoticeIsError = false
}

// automationMatchesFilter 判断任务是否符合当前状态筛选。
func automationMatchesFilter(a *automation.Automation, filter AutomationStatusFilter) bool {
	if filter == AutomationFilterAll {
		return true
	}
	switch filter {
	case AutomationFilterActive:
		return a.Status == automation.StatusActive
	case AutomationFilterPaused:
		return a.Status == automation.StatusPaused
	case AutomationFilterCompleted:
		return a.Status == automation.StatusCompleted
	case AutomationFilterFailed:
		return a.Status == automation.StatusFailed
	}
	return true
}

// sortAutomationsForList 按「需要关注的在前」排序：执行中 → 进行中 → 暂停 → 失败 → 完成。
//
// 失败放暂停之后而不是最前：失败任务已经停止调度，不会持续产生问题；
// 仍在调度的任务才是用户需要立刻看到的状态。
func sortAutomationsForList(list []*automation.Automation) {
	rank := func(a *automation.Automation) int {
		switch {
		case a.Running:
			return 0
		case a.Status == automation.StatusActive:
			return 1
		case a.Status == automation.StatusPaused:
			return 2
		case a.Status == automation.StatusFailed:
			return 3
		default:
			return 4
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri, rj := rank(list[i]), rank(list[j])
		if ri != rj {
			return ri < rj
		}
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
}

// loadAutomationDraftFrom 从任务快照构造编辑草稿。
//
// 调度形态由任务的真实字段决定，而不是按「cron 是否恰好能被 UI 解析」猜：
// 相对延迟任务（DelayMinutes > 0）必须回显成「延迟一次」，否则用户一保存
// 就把它变成了循环任务。
func loadAutomationDraftFrom(a *automation.Automation) AutomationEditDraft {
	draft := AutomationEditDraft{
		IsNew:          false,
		ID:             a.ID,
		Title:          a.Title,
		Prompt:         a.Prompt,
		ExecutionScope: a.ExecutionScope,
		Template:       a.Template,
		PermissionMode: a.PermissionMode,
		ProjectID:      a.ProjectID,
		WorkspacePath:  a.WorkspacePath,
		Recurring:      a.Recurring,
		MaxRuns:        a.MaxRuns,
		Interval:       1,
		IntervalUnit:   automation.UnitMinute,
		Cron:           a.Cron,
	}
	if a.ModelSelection != nil && a.ModelSelection.IsValid() {
		draft.ModelProvider = a.ModelSelection.ProviderID
		draft.ModelID = a.ModelSelection.ModelID
		draft.ReasoningLevel = a.ModelSelection.ReasoningLevel
	}

	if a.DelayMinutes > 0 && !a.Recurring {
		draft.ScheduleKind = AutomationScheduleOnce
		draft.DelayMinutes = a.DelayMinutes
		return draft
	}
	if rule := a.ScheduleRule; rule != nil {
		draft.ScheduleKind = AutomationScheduleInterval
		draft.Interval = rule.Interval
		draft.IntervalUnit = rule.Unit
		return draft
	}
	if strings.TrimSpace(a.Cron) != "" {
		draft.ScheduleKind = AutomationScheduleCron
		return draft
	}
	draft.ScheduleKind = AutomationScheduleInterval
	if a.IntervalMinutes > 0 {
		draft.Interval = a.IntervalMinutes
	}
	return draft
}

// newAutomationDraft 构造新建草稿的默认值。
//
// 归属默认跟随「当前会话」：它已经在某个项目/工作区里，新建任务落在同一处最符合直觉；
// 用户可以在编辑页显式换成其它项目。
func newAutomationDraft(defaultPermission, workspacePath, projectID string) AutomationEditDraft {
	return AutomationEditDraft{
		IsNew:          true,
		ScheduleKind:   AutomationScheduleInterval,
		Interval:       1,
		IntervalUnit:   automation.UnitDaily,
		Cron:           "0 9 * * *",
		DelayMinutes:   30,
		Recurring:      true,
		PermissionMode: defaultPermission,
		WorkspacePath:  workspacePath,
		ProjectID:      projectID,
	}
}

// validateAutomationDraft 在提交前做与领域层一致的轻量校验（领域层仍是最终边界）。
func validateAutomationDraft(d AutomationEditDraft) error {
	if strings.TrimSpace(d.Title) == "" {
		return fmt.Errorf("%s", locales.AutomationStateErrTitleRequired())
	}
	template := automation.NormalizeTemplate(d.Template)
	if template == "" && strings.TrimSpace(d.Prompt) == "" {
		return fmt.Errorf("%s", locales.AutomationStateErrPromptRequired())
	}
	if template != "" && strings.TrimSpace(d.ProjectID) == "" {
		return fmt.Errorf("%s", locales.AutomationStateErrTemplateNeedsProject())
	}
	switch d.ScheduleKind {
	case AutomationScheduleInterval:
		if d.Interval < 1 || d.Interval > automation.MaxSessionInterval {
			return fmt.Errorf("%s", locales.AutomationStateErrIntervalRange(automation.MaxSessionInterval))
		}
	case AutomationScheduleCron:
		expr := strings.TrimSpace(d.Cron)
		if expr == "" {
			return fmt.Errorf("%s", locales.AutomationStateErrCronRequired())
		}
		if !automation.IsValidCronExpr(expr) {
			return fmt.Errorf("%s", locales.AutomationStateErrCronInvalid(expr))
		}
	case AutomationScheduleOnce:
		if d.DelayMinutes < 1 || d.DelayMinutes > automation.MaxRelativeDelayMinutes {
			return fmt.Errorf("%s", locales.AutomationStateErrDelayRange(automation.MaxRelativeDelayMinutes))
		}
	}
	return nil
}

// OpenAutomationEdit 打开编辑页（已有任务）。任务不存在时给出提示而不是空白页。
func (app *ChatApp) OpenAutomationEdit(id string) {
	if app.Scheduler == nil || app.Scheduler.Store() == nil {
		app.automationPage.Notice = locales.AutomationStateErrSchedulerNotReady()
		app.automationPage.NoticeIsError = true
		return
	}
	a, ok := app.Scheduler.Store().Get(id)
	if !ok {
		app.automationPage.Notice = locales.AutomationStateErrTaskNotFound()
		app.automationPage.NoticeIsError = true
		return
	}
	app.automationPage.Draft = loadAutomationDraftFrom(a)
	app.automationPage.View = AutomationViewEditCron
	app.automationPage.EditTab = AutomationEditTabSettings
	app.automationPage.History = automationRunHistoryState{AutomationID: id}
	app.automationPage.resetAutomationNotice()
}

// OpenAutomationCreate 打开新建任务页。
func (app *ChatApp) OpenAutomationCreate() {
	defaultPerm := app.PermissionMode
	if strings.TrimSpace(defaultPerm) == "" {
		defaultPerm = "build"
	}
	draft := newAutomationDraft(defaultPerm, app.automationWorkspace(), app.automationProjectID())
	// 助手主会话是控制面：从这里新建的任务默认是助手自己的提醒/日程，
	// 显式标 assistant；要做项目工作，用户在项目 chip 里选项目后由保存校验改 scope。
	if app.automationIsAssistantSession() {
		draft.ExecutionScope = automation.ExecutionScopeAssistant
	}
	app.automationPage.Draft = draft
	app.automationPage.View = AutomationViewEditCron
	app.automationPage.EditTab = AutomationEditTabSettings
	app.automationPage.History = automationRunHistoryState{}
	app.automationPage.resetAutomationNotice()
}

// OpenAutomationCreateTemplate 打开新建任务页并预置内置模板。
func (app *ChatApp) OpenAutomationCreateTemplate(template string) {
	template = automation.NormalizeTemplate(template)
	if template == "" {
		app.OpenAutomationCreate()
		return
	}
	defaultPerm := app.PermissionMode
	if strings.TrimSpace(defaultPerm) == "" {
		defaultPerm = "build"
	}
	draft := newAutomationDraft(defaultPerm, app.automationWorkspace(), app.automationProjectID())
	draft.Template = template
	draft.ExecutionScope = automation.ExecutionScopeProject
	draft.Title = locales.AutomationStateTemplateMemoryTitle()
	draft.Prompt = automation.TemplatePrompt(template)
	if strings.TrimSpace(draft.ProjectID) == "" {
		// 模板必须选项目：优先取第一个非助手项目，让用户少点一次。
		for _, p := range app.automationProjects() {
			if p != nil && p.ID != "" && !app.isAssistantProject(p) {
				draft.ProjectID = p.ID
				if strings.TrimSpace(p.Path) != "" {
					draft.WorkspacePath = p.Path
				}
				break
			}
		}
	}
	app.automationPage.Draft = draft
	app.automationPage.View = AutomationViewEditCron
	app.automationPage.EditTab = AutomationEditTabSettings
	app.automationPage.History = automationRunHistoryState{}
	app.automationPage.resetAutomationNotice()
}

// CloseAutomationEdit 返回列表页。
func (app *ChatApp) CloseAutomationEdit() {
	app.automationPage.View = AutomationViewList
	app.automationPage.Draft = AutomationEditDraft{}
	app.automationPage.History = automationRunHistoryState{}
	app.automationPage.DeleteConfirmID = ""
}

// automationWorkspace 返回新任务应归属的工作区：当前会话优先，其次草稿/默认目录。
func (app *ChatApp) automationWorkspace() string {
	if app.CurrentSession != nil && strings.TrimSpace(app.CurrentSession.WorkspacePath) != "" {
		return app.CurrentSession.WorkspacePath
	}
	return app.resolveCurrentWorkspaceRoot()
}

// automationProjectID 返回新任务默认归属的项目：跟随当前会话的项目。
//
// 助手主会话的项目是伙伴 Home，不是工作目标；从助手对话新建任务时
// 不默认选它，避免又出现「项目自动化落在小满空间」。
func (app *ChatApp) automationProjectID() string {
	if app.automationIsAssistantSession() {
		return ""
	}
	if app.CurrentSession != nil && strings.TrimSpace(app.CurrentSession.ProjectID) != "" {
		return app.CurrentSession.ProjectID
	}
	return ""
}

// automationProjects 返回可绑定的项目列表（含「不归属项目」的空项）。
func (app *ChatApp) automationProjects() []*ProjectItem {
	if app.ProjectStore != nil {
		if list, err := app.ProjectStore.ListProjects(); err == nil && len(list) > 0 {
			return list
		}
	}
	return app.Projects
}

// automationIsAssistantSession 报告当前会话是不是某个伙伴的主会话。
//
// 优先用侧栏已加载的投影，避免每帧查库；投影还没就绪时回落到服务查询。
func (app *ChatApp) automationIsAssistantSession() bool {
	if app.CurrentSession == nil || strings.TrimSpace(app.CurrentSession.ID) == "" {
		return false
	}
	for _, p := range app.Buddies {
		if p != nil && p.CanonicalSessionID == app.CurrentSession.ID {
			return true
		}
	}
	if app.BuddyService != nil {
		return app.BuddyService.IsCanonicalSession(app.CurrentSession.ID)
	}
	return false
}

// isAssistantProject 报告项目目录是否属于助手 Home 区。
//
// 助手项目仍是普通项目（列表/任务可见），但自动化把它当成工作目标会让
// 后台任务落进助手对话；项目选择器据此把它单列或过滤。
func (app *ChatApp) isAssistantProject(p *ProjectItem) bool {
	if p == nil {
		return false
	}
	return buddy.IsHomeWorkspace(p.Path)
}

// automationProjectNames 返回项目 ID → 展示名，供列表卡显示归属。
//
// 用侧栏缓存的 Projects 而不是每帧查 ProjectStore：列表卡每帧重绘，
// 一次 ListProjects 就是每帧一次 SQLite 查询。
func (app *ChatApp) automationProjectNames() map[string]string {
	out := make(map[string]string)
	for _, p := range app.Projects {
		if p != nil && p.ID != "" {
			out[p.ID] = p.Name
		}
	}
	return out
}

// automationCreatorNames 把「来源会话是某个助手的主会话」翻译成展示文案。
func (app *ChatApp) automationCreatorNames(tasks []*automation.Automation) map[string]string {
	out := make(map[string]string)
	if len(tasks) == 0 || len(app.Buddies) == 0 {
		return out
	}
	bySession := make(map[string]string)
	for _, p := range app.Buddies {
		if p != nil && p.CanonicalSessionID != "" {
			bySession[p.CanonicalSessionID] = p.DisplayName
		}
	}
	for _, t := range tasks {
		if t == nil || t.OriginSessionID == "" {
			continue
		}
		if name := bySession[t.OriginSessionID]; name != "" {
			out[t.ID] = locales.AutomationStateCreatedBy(name)
		}
	}
	return out
}

// resolveProjectWorkspace 把项目 ID 解析成工作区根目录；空项目返回当前会话工作区。
func (app *ChatApp) resolveProjectWorkspace(projectID string) string {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return app.automationWorkspace()
	}
	for _, p := range app.automationProjects() {
		if p != nil && p.ID == projectID && strings.TrimSpace(p.Path) != "" {
			return p.Path
		}
	}
	return app.automationWorkspace()
}

// automationOriginSession 返回新任务的创建会话（草稿态没有会话归属）。
func (app *ChatApp) automationOriginSession() string {
	if app.CurrentSession != nil && !app.Draft {
		return app.CurrentSession.ID
	}
	return ""
}

// SaveAutomationDraft 保存编辑页草稿（新建走 Create，已有走 UpdateDefinition）。
//
// 三件事必须成对发生：
//   - 调度改动必须重算下次运行时间（领域层负责）；
//   - 只改标题/指令时不能重算 anchor，否则「每 10 分钟」被悄悄重新计时；
//   - 权限档位只能由用户在这里选择并写进任务定义（模型工具路径不允许）。
func (app *ChatApp) SaveAutomationDraft() {
	draft := app.automationPage.Draft
	if draft.Saving {
		return
	}
	if err := validateAutomationDraft(draft); err != nil {
		app.automationPage.Draft.Error = err.Error()
		return
	}
	if app.Scheduler == nil || app.Scheduler.Store() == nil {
		app.automationPage.Draft.Error = locales.AutomationStateErrSchedulerNotReady()
		return
	}

	app.automationPage.Draft.Saving = true
	defer func() { app.automationPage.Draft.Saving = false }()

	if draft.IsNew {
		template := automation.NormalizeTemplate(draft.Template)
		projectID := strings.TrimSpace(draft.ProjectID)
		scope := automation.NormalizeExecutionScope(draft.ExecutionScope)
		if template != "" {
			scope = automation.ExecutionScopeProject
		} else if projectID != "" && scope == automation.ExecutionScopeAssistant {
			// 从助手对话里显式选了项目：这是项目工作，不能继续写回助手对话。
			scope = automation.ExecutionScopeProject
		}
		if scope == automation.ExecutionScopeAssistant && app.automationOriginSession() == "" {
			app.automationPage.Draft.Error = locales.AutomationStateErrNoAssistantSession()
			return
		}
		opts := automation.CreateOptions{
			Title:          strings.TrimSpace(draft.Title),
			Prompt:         strings.TrimSpace(draft.Prompt),
			ExecutionScope: scope,
			Template:       template,
			PermissionMode: draft.PermissionMode,
			// 归属：选了项目就用项目根目录，否则落到当前会话工作区（独立任务）。
			WorkspacePath:   app.resolveProjectWorkspace(projectID),
			ProjectID:       projectID,
			ModelSelection:  draftModelSelection(draft),
			OriginSessionID: app.automationOriginSession(),
			Recurring:       draft.Recurring,
			MaxRuns:         draft.MaxRuns,
		}
		switch draft.ScheduleKind {
		case AutomationScheduleInterval:
			opts.IntervalUnit = draft.IntervalUnit
			opts.Interval = draft.Interval
			opts.Cron = "* * * * *"
		case AutomationScheduleCron:
			opts.Cron = strings.TrimSpace(draft.Cron)
		case AutomationScheduleOnce:
			opts.DelayMinutes = draft.DelayMinutes
			opts.Recurring = false
			opts.MaxRuns = 0
		}
		auto, err := app.Scheduler.CreateAutomation(opts)
		if err != nil {
			app.automationPage.Draft.Error = err.Error()
			return
		}
		app.Scheduler.Wake()
		app.toast(feedback.ToastSuccess, locales.AutomationStateCreatedScheduled(), auto.Title)
		app.automationPage.View = AutomationViewList
		app.automationPage.Draft = AutomationEditDraft{}
		app.automationPage.Notice = locales.AutomationStateCreatedTaskPrefix() + auto.Title
		app.automationPage.NoticeIsError = false
		return
	}

	// 编辑已有任务：只提交用户真正动过的字段，避免无条件重算调度。
	opts := automation.UpdateOptions{}
	if title := strings.TrimSpace(draft.Title); title != "" {
		opts.Title = &title
	}
	if prompt := strings.TrimSpace(draft.Prompt); prompt != "" && automation.NormalizeTemplate(draft.Template) == "" {
		opts.Prompt = &prompt
	}
	perm := draft.PermissionMode
	opts.PermissionMode = &perm
	if draft.ProjectEdited {
		projectID := strings.TrimSpace(draft.ProjectID)
		ws := app.resolveProjectWorkspace(projectID)
		opts.ProjectID = &projectID
		opts.WorkspacePath = &ws
		scope := automation.NormalizeExecutionScope(draft.ExecutionScope)
		if automation.NormalizeTemplate(draft.Template) != "" || projectID != "" {
			scope = automation.ExecutionScopeProject
		}
		opts.ExecutionScope = &scope
	}
	if draft.ModelEdited {
		if sel := draftModelSelection(draft); sel != nil {
			opts.ModelSelection = sel
		} else {
			// 清空 = 跟随运行时默认。
			opts.ClearModelSelection = true
		}
	}
	if draft.ScheduleEdited {
		switch draft.ScheduleKind {
		case AutomationScheduleInterval:
			unit := draft.IntervalUnit
			interval := draft.Interval
			opts.IntervalUnit = &unit
			opts.Interval = &interval
		case AutomationScheduleCron:
			expr := strings.TrimSpace(draft.Cron)
			opts.Cron = &expr
			opts.ClearScheduleRule = true
		case AutomationScheduleOnce:
			delay := draft.DelayMinutes
			opts.DelayMinutes = &delay
		}
	}

	if _, err := app.Scheduler.Store().UpdateDefinition(draft.ID, "", opts, time.Now()); err != nil {
		app.automationPage.Draft.Error = err.Error()
		return
	}
	app.Scheduler.Wake()
	app.automationPage.ScheduleEditedReset()
	app.automationPage.Notice = locales.AutomationStateChangesSaved()
	app.automationPage.NoticeIsError = false
	app.toast(feedback.ToastSuccess, locales.AutomationStateSaved(), draft.Title)
}

// ScheduleEditedReset 在保存成功后复位「调度被改动」标记。
func (s *automationPageState) ScheduleEditedReset() {
	s.Draft.ScheduleEdited = false
}

// RunAutomationNow 从编辑页或列表页立即运行一次（独立 manual run）。
func (app *ChatApp) RunAutomationNow(id string) {
	if app.Scheduler == nil {
		return
	}
	if err := app.Scheduler.Trigger(context.Background(), id); err != nil {
		app.toast(feedback.ToastError, locales.AutomationStateTriggerFailed(), err.Error())
		return
	}
	// 用 toast 而不是页面内横幅：这类「操作已生效」的反馈在应用里统一从
	// 顶部弹出，页面横幅只是自动化页一家之言，位置与其余反馈不一致。
	app.toast(feedback.ToastSuccess, locales.AutomationStateRunTriggered(), locales.AutomationStateRunTriggeredDesc())
}

// RestartAutomation 重排失败任务（仅 failed 允许；completed 是自然终态）。
func (app *ChatApp) RestartAutomation(id string) {
	if app.Scheduler == nil || app.Scheduler.Store() == nil {
		return
	}
	if _, err := app.Scheduler.Store().Restart(id, "", time.Now()); err != nil {
		app.automationPage.Notice = err.Error()
		app.automationPage.NoticeIsError = true
		return
	}
	app.Scheduler.Wake()
	app.automationPage.Notice = locales.AutomationStateRestartedFailedTask()
	app.automationPage.NoticeIsError = false
}

// DeleteAutomation 删除任务并回到列表页。
func (app *ChatApp) DeleteAutomation(id string) {
	if app.Scheduler == nil {
		return
	}
	if err := app.Scheduler.DeleteTask(id); err != nil {
		app.automationPage.Notice = err.Error()
		app.automationPage.NoticeIsError = true
		return
	}
	app.automationPage.DeleteConfirmID = ""
	if app.automationPage.Draft.ID == id {
		app.CloseAutomationEdit()
	}
	app.automationPage.Notice = locales.AutomationStateTaskDeleted()
	app.automationPage.NoticeIsError = false
}

// LoadAutomationRuns 读取运行历史（切到历史页时调用；失败时保留旧列表并显示错误）。
func (app *ChatApp) LoadAutomationRuns(id string) {
	if app.Scheduler == nil || app.Scheduler.Store() == nil || id == "" {
		return
	}
	runs, err := app.Scheduler.Store().ListRuns(id, 50)
	if err != nil {
		app.automationPage.History = automationRunHistoryState{
			AutomationID: id,
			Err:          err.Error(),
		}
		return
	}
	app.automationPage.History = automationRunHistoryState{
		AutomationID: id,
		Runs:         runs,
		LoadedAt:     time.Now(),
	}
}

// RunNextOffPeakTask 手动消费一个闲时任务（真实执行在后台 goroutine）。
func (app *ChatApp) RunNextOffPeakTask() {
	if app.OffPeakQueue == nil || app.RunNextOffPeak == nil {
		app.automationPage.Notice = locales.AutomationStateErrOffPeakQueueNotReady()
		app.automationPage.NoticeIsError = true
		return
	}
	app.automationPage.Notice = locales.AutomationStateRunningHeadOffPeak()
	app.automationPage.NoticeIsError = false
	go func() {
		task, err := app.RunNextOffPeak(context.Background())
		app.dispatchUI(func() {
			if err != nil {
				app.automationPage.Notice = locales.AutomationStateOffPeakFailedPrefix() + err.Error()
				app.automationPage.NoticeIsError = true
				return
			}
			if task == nil {
				app.automationPage.Notice = locales.AutomationStateOffPeakQueueEmpty()
				return
			}
			app.automationPage.Notice = locales.AutomationStateOffPeakDonePrefix() + task.Title
		})
	}()
}

// ToggleOffPeakTask 暂停/恢复排队中的闲时任务。
func (app *ChatApp) ToggleOffPeakTask(id string) {
	if app.OffPeakQueue == nil {
		return
	}
	status, err := app.OffPeakQueue.TogglePause(id)
	if err != nil {
		app.automationPage.Notice = err.Error()
		app.automationPage.NoticeIsError = true
		return
	}
	if status == automation.OffPeakPaused {
		app.automationPage.Notice = locales.AutomationStateOffPeakPaused()
	} else {
		app.automationPage.Notice = locales.AutomationStateOffPeakResumed()
	}
	app.automationPage.NoticeIsError = false
}

// ToggleCronPause 切换定时任务的暂停/恢复（终态由领域层拒绝，UI 只是入口）。
func (app *ChatApp) ToggleCronPause(id string) {
	if app.Scheduler == nil {
		return
	}
	status, err := app.Scheduler.TogglePause(id)
	if err != nil {
		app.automationPage.Notice = err.Error()
		app.automationPage.NoticeIsError = true
		return
	}
	if status == automation.StatusPaused {
		app.automationPage.Notice = locales.AutomationStateScheduledPaused()
	} else {
		app.automationPage.Notice = locales.AutomationStateScheduledResumed()
	}
	app.automationPage.NoticeIsError = false
}

// CancelOffPeakTask 取消仍在排队的闲时任务。
func (app *ChatApp) CancelOffPeakTask(id string) {
	if app.OffPeakQueue == nil {
		return
	}
	if !app.OffPeakQueue.Cancel(id) {
		app.automationPage.Notice = locales.AutomationStateErrOffPeakNotCancelable()
		app.automationPage.NoticeIsError = true
		return
	}
	app.automationPage.Notice = locales.AutomationStateOffPeakCancelled()
	app.automationPage.NoticeIsError = false
}

// draftModelSelection 把草稿里的模型三要素转成领域快照。
// 任一为空都视为「未指定模型」，由执行期回落到绑定会话或运行时默认。
func draftModelSelection(d AutomationEditDraft) *automation.ModelSelection {
	provider := strings.TrimSpace(d.ModelProvider)
	model := strings.TrimSpace(d.ModelID)
	if provider == "" || model == "" {
		return nil
	}
	return &automation.ModelSelection{
		ProviderID:     provider,
		ModelID:        model,
		ReasoningLevel: strings.TrimSpace(d.ReasoningLevel),
	}
}

// AutomationModelOption 是编辑页模型下拉的一项。
type AutomationModelOption struct {
	ProviderID      string
	ProviderName    string
	ModelID         string
	ModelName       string
	ReasoningLevels []string
}

// automationModelOptions 返回可绑定的模型清单（只含已启用且配置了 key 的模型）。
func (app *ChatApp) automationModelOptions() []AutomationModelOption {
	available := app.getAvailableModels()
	out := make([]AutomationModelOption, 0, len(available))
	for _, m := range available {
		out = append(out, AutomationModelOption{
			ProviderID:      m.ProviderID,
			ProviderName:    m.ProviderName,
			ModelID:         m.ModelID,
			ModelName:       m.ModelName,
			ReasoningLevels: m.ReasoningLevels,
		})
	}
	return out
}

// reasoningLevelsFor 返回指定模型支持的思考档位（空表示该模型不支持思考）。
func (app *ChatApp) reasoningLevelsFor(providerID, modelID string) []string {
	for _, m := range app.automationModelOptions() {
		if m.ProviderID == providerID && m.ModelID == modelID {
			return m.ReasoningLevels
		}
	}
	return nil
}
