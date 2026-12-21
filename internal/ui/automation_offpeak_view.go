package ui

// automation_offpeak_view.go：闲时任务编辑页。
//
// 闲时任务与定时任务共享表单骨架（标题 / 指令 / 权限），差异只有两处：
//   - 没有调度：任务排队后在「没有用户轮次」时自动消费；
//   - 队列位次与执行状态是只读信息，不作为表单字段。

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// OffPeakEditDraft 是闲时任务编辑页的表单草稿。
type OffPeakEditDraft struct {
	IsNew  bool
	ID     string
	Title  string
	Prompt string
	// 执行上下文四项（项目 / 权限 / 模型 / 思考）与定时任务共用同一份定义。
	automationContextDraft
	Error  string
	Saving bool
}

// OpenOffPeakCreate 打开新建闲时任务页。
//
// 权限默认沿用当前会话档位；**不继承计划模式**：无人值守没有审批方，
// 计划闸门会让任务必然失败。
func (app *ChatApp) OpenOffPeakCreate() {
	perm := app.PermissionMode
	if strings.TrimSpace(perm) == "" {
		perm = "build"
	}
	app.automationPage.OffPeakDraft = OffPeakEditDraft{
		IsNew:          true,
		PermissionMode: perm,
		ProjectID:      app.automationProjectID(),
		WorkspacePath:  app.automationWorkspace(),
	}
	app.automationPage.View = AutomationViewEditOffPeak
	app.automationPage.resetAutomationNotice()
}

// OpenOffPeakEdit 打开已有闲时任务的编辑页。
func (app *ChatApp) OpenOffPeakEdit(id string) {
	if app.OffPeakQueue == nil {
		return
	}
	task, ok := app.OffPeakQueue.Get(id)
	if !ok {
		app.automationPage.Notice = locales.AutomationOffpeakErrTaskNotFound()
		app.automationPage.NoticeIsError = true
		return
	}
	draft := OffPeakEditDraft{
		ID:             task.ID,
		Title:          task.Title,
		Prompt:         task.Prompt,
		PermissionMode: task.PermissionMode,
		WorkspacePath:  task.WorkspacePath,
		ProjectID:      task.ProjectID,
	}
	if task.ModelSelection != nil && task.ModelSelection.IsValid() {
		draft.ModelProvider = task.ModelSelection.ProviderID
		draft.ModelID = task.ModelSelection.ModelID
		draft.ReasoningLevel = task.ModelSelection.ReasoningLevel
	}
	app.automationPage.OffPeakDraft = draft
	app.automationPage.View = AutomationViewEditOffPeak
	app.automationPage.resetAutomationNotice()
}

// SaveOffPeakDraft 保存闲时任务（新建入队；已有任务改标题/指令/权限）。
func (app *ChatApp) SaveOffPeakDraft() {
	draft := &app.automationPage.OffPeakDraft
	if draft.Saving {
		return
	}
	if strings.TrimSpace(draft.Title) == "" {
		draft.Error = locales.AutomationStateErrTitleRequired()
		return
	}
	if strings.TrimSpace(draft.Prompt) == "" {
		draft.Error = locales.AutomationOffpeakErrPromptRequired()
		return
	}
	if app.OffPeakQueue == nil {
		draft.Error = locales.AutomationStateErrOffPeakQueueNotReady()
		return
	}
	draft.Saving = true
	defer func() { draft.Saving = false }()

	if draft.IsNew {
		_, pos, err := app.OffPeakQueue.EnqueueWithOptions(automation.OffPeakEnqueueOptions{
			Title:          strings.TrimSpace(draft.Title),
			Prompt:         strings.TrimSpace(draft.Prompt),
			PermissionMode: draft.PermissionMode,
			// 项目决定工作区根目录；不选项目时跟随当前会话。
			WorkspacePath: app.resolveProjectWorkspace(draft.ProjectID),
			ProjectID:     strings.TrimSpace(draft.ProjectID),
			ModelSelection: draftModelSelection(AutomationEditDraft{
				ModelProvider:  draft.ModelProvider,
				ModelID:        draft.ModelID,
				ReasoningLevel: draft.ReasoningLevel,
			}),
			OriginSessionID: app.automationOriginSession(),
		})
		if err != nil {
			draft.Error = err.Error()
			return
		}
		app.automationPage.View = AutomationViewList
		app.automationPage.PageTab = AutomationTabOffPeak
		app.automationPage.Notice = locales.AutomationOffpeakQueuedAt(pos)
		app.automationPage.NoticeIsError = false
		return
	}

	// 已有任务：只有排队中/已暂停的可以改（运行中的任务不接受编辑）。
	if _, err := app.OffPeakQueue.UpdateEditableFields(draft.ID, automation.OffPeakTaskEdit{
		Title:          strings.TrimSpace(draft.Title),
		Prompt:         strings.TrimSpace(draft.Prompt),
		PermissionMode: draft.PermissionMode,
	}); err != nil {
		draft.Error = err.Error()
		return
	}
	app.automationPage.View = AutomationViewList
	app.automationPage.PageTab = AutomationTabOffPeak
	app.automationPage.Notice = locales.AutomationOffpeakSaved()
	app.automationPage.NoticeIsError = false
}

// renderOffPeakEditView 闲时任务编辑页。
func (app *ChatApp) renderOffPeakEditView(c *ui.Context) {
	tk := themeutil.Of(c)
	page := &app.automationPage
	draft := &page.OffPeakDraft

	// 与列表页、会话列同底色（BgContainer），见 components.AutomationView。
	ui.Column(c).Fill().Background(tk.BgContainer).Children(func() {
		scroll := ui.Scroll(c).Vertical().Fill()
		scroll.Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 24, 40, 24).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(components.AutomationContentWidth()).Gap(16).Children(func() {
					app.renderAutomationBreadcrumb(c, tk)

					headline := locales.AutomationOffpeakHeadlineEdit()
					subtitle := locales.AutomationOffpeakSubtitleEdit()
					if draft.IsNew {
						headline = locales.AutomationOffpeakHeadlineNew()
						subtitle = locales.AutomationOffpeakSubtitleNew()
					}

					// 标题与主动作同排，避免下面单独多出一行孤立按钮。
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
							display.Text(c, headline, display.TextProps{FontSize: FontPage, Strong: true})
							display.Text(c, subtitle, display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
						})

						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
							if action.Button(c, locales.CommonCancel(), action.ButtonProps{
								Variant: action.Default, Size: theme.Middle,
							}).Clicked() {
								app.CloseAutomationEdit()
							}
							if !draft.IsNew {
								if action.Button(c, locales.CommonDelete(), action.ButtonProps{
									Variant: action.Default, Size: theme.Middle,
								}).Clicked() {
									page.DeleteConfirmID = draft.ID
								}
							}
							save := action.Button(c, locales.CommonSave(), action.ButtonProps{
								Variant: action.Primary, Size: theme.Middle,
							})
							if draft.Saving {
								save.Disabled(true)
							}
							if save.Clicked() {
								app.SaveOffPeakDraft()
							}
						})
					})

					if page.Notice != "" {
						renderAutomationInlineNotice(c, tk, page.Notice, page.NoticeIsError)
					}

					// LobeUI 表单主卡片：白底容器承托所有输入域，与 BgLayout 拉开层级。
					ui.Column(c).FillWidth().Padding(20).Gap(16).Radius(tk.BorderRadiusLG).
						Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
						// 只读状态（编辑已有任务）
						if !draft.IsNew {
							if task, ok := app.OffPeakQueue.Get(draft.ID); ok {
								ui.Column(c).FillWidth().Gap(6).Children(func() {
									fieldLabel(c, locales.AutomationEditStatus(), "")
									ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
										text, color := components.OffPeakStatusStyle(task.Status)
										components.StatusChip(c, text, color)
										display.Text(c, locales.AutomationOffpeakAttempts(task.AttemptCount),
											display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
										if task.RetryAt != nil {
											display.Text(c, locales.AutomationOffpeakRetryAtPrefix()+task.RetryAt.Format("15:04:05"),
												display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
										}
									})
								})
							}
						}

						ui.Column(c).FillWidth().Gap(6).Children(func() {
							fieldLabel(c, locales.AutomationEditTaskTitle(), locales.AutomationOffpeakTitleHint())
							field.Input(c, &draft.Title, field.InputProps{
								Variant: field.InputOutlined, Size: theme.Middle,
								Placeholder: locales.AutomationOffpeakTitlePlaceholder(),
							})
						})

						// 指令 + 执行上下文合一：与定时任务编辑页保持同一套 Composer 交互语言。
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							fieldLabel(c, locales.AutomationOffpeakPromptLabel(), locales.AutomationOffpeakPromptHint())
							ui.Column(c).FillWidth().Radius(tk.BorderRadiusLG).Background(tk.FillTertiary).
								Border(1, tk.BorderSecondary).Children(func() {
								ui.TextArea(c, &draft.Prompt).FillWidth().Height(128).MinHeight(128).
									Padding(12, 12).Radius(0).Border(0, ui.Color{}).
									Background(ui.Color{}).
									Placeholder(locales.AutomationOffpeakPromptPlaceholder())
								ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
								app.renderOffPeakContextToolbar(c, tk)
							})
						})

						if draft.Error != "" {
							renderAutomationInlineNotice(c, tk, draft.Error, true)
						}
					})

					feedback.Alert(c, locales.AutomationOffpeakQuotaNote(), feedback.AlertProps{
						Type:    feedback.Info,
						Variant: feedback.Soft,
					})
				})
			})
		})
	})

	app.renderAutomationDeleteConfirm(c)
}

// renderOffPeakContextToolbar 闲时任务的执行上下文工具栏。
//
// 与定时任务编辑页共用同一组 chip 组件（项目 / 权限 / 模型 / 思考），
// 只是草稿来源不同——两处必须看起来是同一套控件，否则用户会以为语义不同。
func (app *ChatApp) renderOffPeakContextToolbar(c *ui.Context, tk *theme.Tokens) {
	draft := &app.automationPage.OffPeakDraft.automationContextDraft
	ui.Row(c).FillWidth().MinHeight(40).Padding(6, 6).AlignItems(ui.Center).Gap(2).Children(func() {
		app.renderAutomationProjectChip(c, tk, draft)
		app.renderAutomationPermissionChip(c, tk, draft)
		ui.Spacer(c)
		app.renderAutomationModelChip(c, tk, draft)
		app.renderAutomationThoughtChip(c, tk, draft)
	})
}
