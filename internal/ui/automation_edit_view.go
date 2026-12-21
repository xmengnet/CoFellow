package ui

// automation_edit_view.go：自动化编辑页（设置 / 运行历史）。
//
// 页面形态对齐原版「整页编辑」而不是弹窗：
//   - 顶部：面包屑返回 + 页标题 + 保存 / 立即运行 / 更多动作；
//   - 设置页：任务标题、调度（三形态）、指令、权限；
//   - 历史页：运行台账表格（触发来源、派发状态、结果、会话、错误）。
//
// 所有字段都直接读写 automationPage.Draft；业务事实仍在 automation.Store。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// permissionModeOptions 是无人值守执行档位（只由用户在此选择，模型不可改）。
func automationPermissionOptions() []struct {
	Value string
	Label string
	Desc  string
} {
	return []struct {
		Value string
		Label string
		Desc  string
	}{
		{"build", locales.AutomationEditPermissionBuildLabel(), locales.AutomationEditPermissionBuildDesc()},
		{"edit", locales.AutomationEditPermissionEditLabel(), locales.AutomationEditPermissionEditDesc()},
		{"guarded", locales.AutomationEditPermissionGuardedLabel(), locales.AutomationEditPermissionGuardedDesc()},
		{"yolo", locales.AutomationEditPermissionYoloLabel(), locales.AutomationEditPermissionYoloDesc()},
	}
}

// renderAutomationMainView 是自动化主视图入口：列表 / 编辑 / 历史三态路由。
func (app *ChatApp) renderAutomationMainView(c *ui.Context) {
	switch app.automationPage.View {
	case AutomationViewEditCron:
		app.renderAutomationEditView(c)
	case AutomationViewEditOffPeak:
		app.renderOffPeakEditView(c)
	default:
		app.renderAutomationListView(c)
	}
}

// renderAutomationListView 列表页。
func (app *ChatApp) renderAutomationListView(c *ui.Context) {
	var cronTasks []*automation.Automation
	if app.Scheduler != nil {
		if tasks, err := app.Scheduler.ListTasks(); err == nil {
			cronTasks = tasks
		}
	}
	sortAutomationsForList(cronTasks)

	var opTasks []*automation.OffPeakTask
	if app.OffPeakQueue != nil {
		opTasks = app.OffPeakQueue.List()
	}

	page := &app.automationPage

	components.AutomationView(c, cronTasks, opTasks, components.AutomationListOptions{
		Tab:           int(page.PageTab),
		PageTabLabels: automationPageTabLabels(),
		Filter:        int(page.StatusFilter),
		FilterLabels:  automationStatusFilterLabels(),
		Notice:        page.Notice,
		NoticeIsError: page.NoticeIsError,
		ProjectNames:  app.automationProjectNames(),
		CreatorNames:  app.automationCreatorNames(cronTasks),
	}, components.AutomationActions{
		OnCreateCron:     app.OpenAutomationCreate,
		OnCreateMemory:   func() { app.OpenAutomationCreateTemplate(automation.TemplateMemoryMaintenance) },
		OnCreateOffPeak:  app.OpenOffPeakCreate,
		OnOpenCron:       app.OpenAutomationEdit,
		OnOpenOffPeak:    app.OpenOffPeakEdit,
		OnDeleteCron:     func(id string) { app.automationPage.DeleteConfirmID = id },
		OnTogglePause:    app.ToggleCronPause,
		OnRunNow:         app.RunAutomationNow,
		OnRestart:        app.RestartAutomation,
		OnCancelOffPeak:  app.CancelOffPeakTask,
		OnToggleOffPeak:  app.ToggleOffPeakTask,
		OnRunNextOffPeak: app.RunNextOffPeakTask,
		OnSelectTab: func(index int) {
			app.automationPage.PageTab = AutomationPageTab(index)
			// 切页签时把状态筛选复位，避免「闲时任务」页残留定时任务的筛选条件。
			app.automationPage.StatusFilter = AutomationFilterAll
			app.automationPage.resetAutomationNotice()
		},
		OnSelectFilter: func(index int) {
			app.automationPage.StatusFilter = AutomationStatusFilter(index)
			app.automationPage.resetAutomationNotice()
		},
	})

	app.renderAutomationDeleteConfirm(c)
}

// renderAutomationEditView 编辑页（整页，非弹窗）。
func (app *ChatApp) renderAutomationEditView(c *ui.Context) {
	tk := themeutil.Of(c)
	page := &app.automationPage
	draft := &page.Draft

	// 与列表页、会话列同底色（BgContainer），见 components.AutomationView。
	ui.Column(c).Fill().Background(tk.BgContainer).Children(func() {
		scroll := ui.Scroll(c).Vertical().Fill()
		scroll.Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 24, 40, 24).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(components.AutomationContentWidth()).Gap(14).Children(func() {
					// 面包屑返回
					app.renderAutomationBreadcrumb(c, tk)

					// 标题区：编辑态固定「编辑定时任务」，新建态「新建定时任务」。
					headline := locales.AutomationEditHeadlineEdit()
					subtitle := locales.AutomationEditSubtitleEdit()
					if draft.IsNew {
						headline = locales.AutomationEditHeadlineNew()
						subtitle = locales.AutomationEditSubtitleNew()
					}
					display.Text(c, headline, display.TextProps{FontSize: FontPage, Strong: true})
					display.Text(c, subtitle, display.TextProps{FontSize: FontBody, Type: display.TextSecondary})

					// 页签 + 右侧动作
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						tab := int(page.EditTab)
						before := tab
						action.Segmented(c, &tab, automationEditTabLabels(),
							action.SegmentedProps{Variant: action.SegmentedOutlined, Size: theme.Middle})
						if tab != before {
							page.EditTab = AutomationEditTab(tab)
							if page.EditTab == AutomationEditTabHistory && !draft.IsNew {
								app.LoadAutomationRuns(draft.ID)
							}
						}

						ui.Spacer(c)

						if page.EditTab == AutomationEditTabSettings {
							if !draft.IsNew {
								if action.Button(c, locales.AutomationEditRunNow(), action.ButtonProps{
									Variant: action.Default, Size: theme.Middle,
								}).Clicked() {
									app.RunAutomationNow(draft.ID)
								}
							}
							save := action.Button(c, locales.CommonSave(), action.ButtonProps{
								Variant: action.Primary, Size: theme.Middle,
							})
							if draft.Saving {
								save.Disabled(true)
							}
							if save.Clicked() {
								app.SaveAutomationDraft()
							}
						}

						if !draft.IsNew {
							if action.Button(c, locales.CommonDelete(), action.ButtonProps{
								Variant: action.Default, Size: theme.Middle,
							}).Clicked() {
								page.DeleteConfirmID = draft.ID
							}
						}
					})

					if page.Notice != "" {
						renderAutomationInlineNotice(c, tk, page.Notice, page.NoticeIsError)
					}

					switch page.EditTab {
					case AutomationEditTabHistory:
						app.renderAutomationHistory(c, tk)
					default:
						app.renderAutomationSettingsForm(c, tk)
					}
				})
			})
		})
	})

	app.renderAutomationDeleteConfirm(c)
}

// renderAutomationBreadcrumb 面包屑返回条：自动化 / 任务名。
func (app *ChatApp) renderAutomationBreadcrumb(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		back := ui.ButtonBase(c).Height(28).Padding(0, 8).Radius(tk.BorderRadiusSM).
			Cursor(ui.CursorPointer).Label(locales.AutomationEditBackToList())
		if back.Hovered() {
			back.Background(tk.FillSecondary)
		}
		back.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				display.Icon(c, lucide.ChevronLeft(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
				display.Text(c, locales.ShellAutomations(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
			})
		})
		if back.Clicked() {
			app.CloseAutomationEdit()
		}
	})
}

// renderAutomationInlineNotice 表单内提示条（保存失败等）。
func renderAutomationInlineNotice(c *ui.Context, tk *theme.Tokens, text string, isError bool) {
	bg, fg, border := tk.FillTertiary, tk.TextSecondary, tk.BorderSecondary
	icon := lucide.Check()
	if isError {
		bg, fg, border = tk.ErrorFillTertiary, tk.ErrorText, tk.ErrorBorder
		icon = lucide.CircleAlert()
	}
	ui.Row(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Gap(6).
		Background(bg).Border(1, border).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(fg)
		display.Text(c, text, display.TextProps{FontSize: FontCaption, Rows: 2}).TextColor(fg)
		ui.Spacer(c)
	})
}

// renderAutomationSettingsForm 设置页表单。
func (app *ChatApp) renderAutomationSettingsForm(c *ui.Context, tk *theme.Tokens) {
	page := &app.automationPage
	draft := &page.Draft

	ui.Column(c).FillWidth().Padding(20).Gap(16).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
		// 状态（仅编辑已有任务）
		if !draft.IsNew {
			if a, ok := app.Scheduler.Store().Get(draft.ID); ok {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					fieldLabel(c, locales.AutomationEditStatus(), "")
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						text, color := components.CronStatusStyle(a.Status)
						components.StatusChip(c, text, color)
						if a.Template != "" {
							components.StatusChip(c, locales.AutomationEditTemplateMemoryChip(), display.TagProcessing)
						}
						if creator := app.automationCreatorNames([]*automation.Automation{a})[a.ID]; creator != "" {
							display.Text(c, creator, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
						}
						if a.Running {
							display.Text(c, locales.AutomationEditRunning(), display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
						}
						if !a.NextRun.IsZero() && a.Status == automation.StatusActive {
							display.Text(c, locales.AutomationEditNextRunPrefix()+a.NextRun.Format("01-02 15:04:05"),
								display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
						}
						display.Text(c, locales.AutomationEditRunCount(a.RunCount, a.ScheduledRunCount),
							display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
					})
				})
			}
		}

		// 任务标题
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			fieldLabel(c, locales.AutomationEditTaskTitle(), "")
			field.Input(c, &draft.Title, field.InputProps{
				Variant: field.InputOutlined, Size: theme.Middle,
				Placeholder: locales.AutomationEditTitlePlaceholder(),
			})
		})

		// 调度
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			fieldLabel(c, locales.AutomationEditSchedule(), locales.AutomationEditScheduleHint())
			ui.Column(c).FillWidth().Padding(12).Gap(10).Radius(tk.BorderRadius).
				Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Children(func() {
				app.renderScheduleEditor(c, tk)
			})
		})

		// 指令复合框：正文在上，项目/权限/模型/思考作为工具栏 chip 在下
		// （对齐原版编辑页：这四项是执行上下文，不是独立表单字段）。
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			label, hint := locales.AutomationEditInstructions(), locales.AutomationEditInstructionsHint()
			if automation.NormalizeTemplate(draft.Template) != "" {
				label, hint = locales.AutomationEditExecutionMode(), locales.AutomationEditExecutionModeHint()
			}
			fieldLabel(c, label, hint)
			app.renderInstructionsComposer(c, tk)
		})

		// 绑定会话（只读信息：结果最终写到哪里）
		if !draft.IsNew {
			if a, ok := app.Scheduler.Store().Get(draft.ID); ok {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					fieldLabel(c, locales.AutomationEditExecutionSession(), locales.AutomationEditExecutionSessionHint())
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						sessionLabel := a.SessionID
						if sessionLabel == "" {
							if a.OriginSessionID != "" {
								sessionLabel = a.OriginSessionID + locales.AutomationEditOriginSessionSuffix()
							} else {
								sessionLabel = locales.AutomationEditNewSessionOnFirstRun()
							}
						}
						display.Text(c, sessionLabel, display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					})
					scopeLabel := locales.AutomationEditScopeFollowOrigin()
					switch automation.NormalizeExecutionScope(a.ExecutionScope) {
					case automation.ExecutionScopeProject:
						scopeLabel = locales.AutomationEditScopeProject()
					case automation.ExecutionScopeAssistant:
						scopeLabel = locales.AutomationEditScopeAssistant()
					}
					display.Text(c, locales.AutomationEditScopePrefix()+scopeLabel, display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
					})
				})
			}
		}

		if draft.Error != "" {
			renderAutomationInlineNotice(c, tk, draft.Error, true)
		}

		// 底部保存
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{
				Variant: action.Default, Size: theme.Middle,
			}).Clicked() {
				app.CloseAutomationEdit()
			}
			save := action.Button(c, locales.AutomationEditSaveTask(), action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			})
			if draft.Saving {
				save.Disabled(true)
			}
			if save.Clicked() {
				app.SaveAutomationDraft()
			}
		})
	})
}

// renderScheduleEditor 调度编辑器：三种形态共享同一组状态。
func (app *ChatApp) renderScheduleEditor(c *ui.Context, tk *theme.Tokens) {
	page := &app.automationPage
	draft := &page.Draft

	kind := int(draft.ScheduleKind)
	before := kind
	action.Segmented(c, &kind, automationScheduleKindLabels(), action.SegmentedProps{Size: theme.Small})
	if kind != before {
		draft.ScheduleKind = AutomationScheduleKind(kind)
		page.Draft.ScheduleEdited = true
		if draft.ScheduleKind == AutomationScheduleOnce {
			draft.Recurring = false
		}
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		switch draft.ScheduleKind {
		case AutomationScheduleInterval:
			// 每 N 个 <单位>
			display.Text(c, locales.AutomationEditEveryPrefix(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
			app.renderIntervalCountField(c, tk)
			unitLabel := automationUnitLabel(draft.IntervalUnit)
			selected := unitLabel
			opts := make([]field.SelectOption, 0, len(automationUnitOrder))
			for _, unit := range automationUnitOrder {
				opts = append(opts, field.SelectOption{Value: automationUnitLabel(unit), Label: automationUnitLabel(unit)})
			}
			trigger := field.Select(c, &selected, field.SelectProps{
				Options: opts, Variant: field.InputOutlined, Size: theme.Middle,
			})
			_ = trigger
			if selected != unitLabel {
				draft.IntervalUnit = automationUnitFromLabel(selected)
				page.Draft.ScheduleEdited = true
			}
			display.Text(c, locales.AutomationEditRunOnce(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
			ui.Spacer(c)
			display.Text(c, intervalAnchorHint(draft.IntervalUnit),
				display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})

		case AutomationScheduleCron:
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				beforeCron := draft.Cron
				field.Input(c, &draft.Cron, field.InputProps{
					Variant: field.InputOutlined, Size: theme.Middle,
					Placeholder: "0 9 * * *",
					Invalid:     draft.Cron != "" && !automation.IsValidCronExpr(draft.Cron),
				})
				if draft.Cron != beforeCron {
					page.Draft.ScheduleEdited = true
				}
				display.Text(c, locales.AutomationEditCronHint(),
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
			})

		case AutomationScheduleOnce:
			display.Text(c, locales.AutomationEditInPrefix(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
			app.renderDelayField(c, tk)
			display.Text(c, locales.AutomationEditMinutesLaterRunOnce(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
			ui.Spacer(c)
			display.Text(c, locales.AutomationEditOnceHint(),
				display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
		}
	})

	// 循环任务显示执行次数上限
	if draft.ScheduleKind != AutomationScheduleOnce {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			recurring := draft.Recurring
			ui.Checkbox(c, &recurring, locales.AutomationEditRecurringInfinite())
			if recurring != draft.Recurring {
				draft.Recurring = recurring
				page.Draft.ScheduleEdited = true
			}
			if !draft.Recurring {
				ui.Spacer(c)
				display.Text(c, locales.AutomationEditMaxRunsPrefix(), display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
				app.renderMaxRunsField(c, tk)
				display.Text(c, locales.AutomationEditMaxRunsSuffix(), display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			}
		})
	}
}

// intervalAnchorHint 说明各单位的锚点语义（分钟不按墙钟刻度，其它走本地日历）。
func intervalAnchorHint(unit automation.ScheduleUnit) string {
	if unit == automation.UnitMinute {
		return locales.AutomationEditAnchorFromSave()
	}
	return locales.AutomationEditAnchorCalendar()
}

// renderIntervalCountField 间隔数字输入（1..200）。
func (app *ChatApp) renderIntervalCountField(c *ui.Context, tk *theme.Tokens) {
	draft := &app.automationPage.Draft
	value := fmt.Sprintf("%d", draft.Interval)

	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
		if stepperButton(c, tk, "-", locales.AutomationEditDecreaseInterval()).Clicked() && draft.Interval > 1 {
			draft.Interval--
			app.automationPage.Draft.ScheduleEdited = true
		}
		before := value
		automationNumericInput(c, tk, &value, 56, "1")
		if value != before {
			n := parseIntClamped(value, 1, automation.MaxSessionInterval, draft.Interval)
			draft.Interval = n
			app.automationPage.Draft.ScheduleEdited = true
		}
		if stepperButton(c, tk, "+", locales.AutomationEditIncreaseInterval()).Clicked() && draft.Interval < automation.MaxSessionInterval {
			draft.Interval++
			app.automationPage.Draft.ScheduleEdited = true
		}
	})
}

// renderDelayField 延迟分钟数输入。
func (app *ChatApp) renderDelayField(c *ui.Context, tk *theme.Tokens) {
	draft := &app.automationPage.Draft
	value := fmt.Sprintf("%d", draft.DelayMinutes)

	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
		if stepperButton(c, tk, "-", locales.AutomationEditDecreaseDelay()).Clicked() && draft.DelayMinutes > 1 {
			draft.DelayMinutes--
			app.automationPage.Draft.ScheduleEdited = true
		}
		before := value
		automationNumericInput(c, tk, &value, 64, "30")
		if value != before {
			draft.DelayMinutes = parseIntClamped(value, 1, automation.MaxRelativeDelayMinutes, draft.DelayMinutes)
			app.automationPage.Draft.ScheduleEdited = true
		}
		if stepperButton(c, tk, "+", locales.AutomationEditIncreaseDelay()).Clicked() {
			draft.DelayMinutes++
			app.automationPage.Draft.ScheduleEdited = true
		}
	})
}

// renderMaxRunsField 有限次任务的上限输入。
func (app *ChatApp) renderMaxRunsField(c *ui.Context, tk *theme.Tokens) {
	draft := &app.automationPage.Draft
	if draft.MaxRuns < 1 {
		draft.MaxRuns = 1
	}
	value := fmt.Sprintf("%d", draft.MaxRuns)

	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
		if stepperButton(c, tk, "-", locales.AutomationEditDecreaseMaxRuns()).Clicked() && draft.MaxRuns > 1 {
			draft.MaxRuns--
			app.automationPage.Draft.ScheduleEdited = true
		}
		before := value
		automationNumericInput(c, tk, &value, 56, "1")
		if value != before {
			draft.MaxRuns = parseIntClamped(value, 1, 10000, draft.MaxRuns)
			app.automationPage.Draft.ScheduleEdited = true
		}
		if stepperButton(c, tk, "+", locales.AutomationEditIncreaseMaxRuns()).Clicked() {
			draft.MaxRuns++
			app.automationPage.Draft.ScheduleEdited = true
		}
	})
}

// automationNumericInput 水平与垂直均居中的紧凑数字输入框（供步进控件复用）。
//
// mygo 的单行 TextInputBase 始终从内容左缘起笔，因此按字数收紧输入框宽度并置于
// Justify(Center) + AlignItems(Center) 的容器中，实现真正的水平与垂直居中；
// 点击容器任意空白处也可直接聚焦输入。
func automationNumericInput(c *ui.Context, tk *theme.Tokens, value *string, width float32, placeholder string) {
	n := len([]rune(*value))
	if n < 1 {
		n = 1
	}
	inputW := float32(n)*8.5 + 2
	if maxW := width - 12; inputW > maxW {
		inputW = maxW
	}

	box := ui.Row(c).Width(width).Height(28).PaddingX(6).Radius(tk.BorderRadiusSM).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorText)
	var input ui.Element
	box.Children(func() {
		input = ui.TextInputBase(c, value).Width(inputW).FocusRing(false).
			FontSize(FontBody).TextColor(tk.Text).
			Placeholder(placeholder).PlaceholderColor(tk.TextPlaceholder)
	})
	if box.Clicked() && !input.Focused() {
		input.Focus()
	}
	if input.Focused() {
		box.Border(1, tk.Primary)
	} else if box.Hovered() {
		box.Border(1, tk.Border)
	}
}

// renderAutomationHistory 运行历史页。
func (app *ChatApp) renderAutomationHistory(c *ui.Context, tk *theme.Tokens) {
	page := &app.automationPage
	draft := &page.Draft

	if draft.IsNew {
		components.AutomationEmpty(c, tk, lucide.History(),
			locales.AutomationEditTaskNotSaved(), locales.AutomationEditTaskNotSavedDesc())
		return
	}

	hist := page.History
	if hist.AutomationID != draft.ID && !hist.Loading {
		app.LoadAutomationRuns(draft.ID)
		hist = page.History
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, locales.AutomationEditRunHistoryCount(len(hist.Runs)),
			display.TextProps{FontSize: FontBody, Strong: true})
		ui.Spacer(c)
		if components.RowButton(c, tk, locales.CommonRefresh(), "Refresh run history").Clicked() {
			app.LoadAutomationRuns(draft.ID)
		}
	})

	if hist.Err != "" {
		renderAutomationInlineNotice(c, tk, hist.Err, true)
		return
	}
	if len(hist.Runs) == 0 {
		components.AutomationEmpty(c, tk, lucide.History(),
			locales.AutomationEditNoRuns(),
			locales.AutomationEditNoRunsDesc())
		return
	}

	ui.Column(c).FillWidth().Radius(tk.BorderRadiusLG).Background(tk.BgContainer).
		Border(1, tk.BorderSecondary).Clip().Children(func() {
		// 表头
		ui.Row(c).FillWidth().Height(34).Padding(0, 12).Background(tk.FillQuaternary).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
			AlignItems(ui.Center).Gap(8).Children(func() {
			headerCell(c, locales.AutomationEditColTriggered(), 150)
			headerCell(c, locales.AutomationEditColSource(), 70)
			headerCell(c, locales.AutomationEditColDispatch(), 120)
			headerCell(c, locales.AutomationEditColResult(), 80)
			ui.Spacer(c)
		})
		// 数据行
		for i, run := range hist.Runs {
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
			}
			renderRunRow(c, tk, run)
		}
	})
}

func headerCell(c *ui.Context, label string, width float32) {
	ui.Row(c).Width(width).Shrink(0).Children(func() {
		display.Text(c, label, display.TextProps{
			FontSize: FontCaption, Strong: true, Type: display.TextSecondary, Rows: 1,
		})
	})
}

// renderRunRow 单条运行记录行（46px，对齐原版历史表行高）。
func renderRunRow(c *ui.Context, tk *theme.Tokens, run *automation.AutomationRun) {
	scheduled := run.CreatedAt
	if run.ScheduledAt != nil {
		scheduled = *run.ScheduledAt
	}

	triggerLabel := locales.AutomationEditTriggerScheduled()
	if run.Trigger == automation.TriggerManual {
		triggerLabel = locales.AutomationEditTriggerManual()
	}

	dispatchLabel, dispatchColor := runDispatchStyle(run.DispatchStatus)
	outcomeLabel, outcomeColor := runOutcomeStyle(run.Outcome)

	ui.Row(c).FillWidth().MinHeight(46).Padding(0, 12).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Row(c).Width(150).Shrink(0).Children(func() {
			display.Text(c, scheduled.Format("01-02 15:04:05"),
				display.TextProps{FontSize: FontCaption, Rows: 1})
		})
		ui.Row(c).Width(70).Shrink(0).Children(func() {
			display.Text(c, triggerLabel, display.TextProps{FontSize: FontCaption, Rows: 1})
		})
		ui.Row(c).Width(120).Shrink(0).Children(func() {
			components.StatusChip(c, dispatchLabel, dispatchColor)
		})
		ui.Row(c).Width(80).Shrink(0).Children(func() {
			if outcomeLabel != "" {
				components.StatusChip(c, outcomeLabel, outcomeColor)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			if run.SessionID != "" {
				display.Text(c, locales.AutomationEditSessionPrefix()+run.SessionID,
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
			}
			if run.Error != "" {
				display.Text(c, firstLineOf(run.Error), display.TextProps{
					FontSize: FontCaption, Type: display.TextDanger, Rows: 1,
				})
			}
		})
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
			if run.SessionID != "" && components.RowButton(c, tk, locales.AutomationEditOpenSession(), "Open session "+run.SessionID).Clicked() {
				// 会话跳转由列表页的会话导航承担；编辑页只做提示，避免隐式切走编辑态。
			}
		})
	})
}

func runDispatchStyle(status automation.RunDispatchStatus) (string, display.TagColor) {
	switch status {
	case automation.RunDispatchDispatched:
		return locales.AutomationEditDispatchDispatched(), display.TagSuccess
	case automation.RunDispatchFailed:
		return locales.AutomationEditDispatchFailed(), display.TagError
	case automation.RunDispatchSkipped:
		return locales.AutomationEditDispatchSkipped(), display.TagGray
	default:
		return locales.AutomationEditDispatchClaimed(), display.TagProcessing
	}
}

func runOutcomeStyle(outcome automation.RunOutcome) (string, display.TagColor) {
	switch outcome {
	case automation.OutcomeSucceeded:
		return locales.AutomationEditOutcomeSucceeded(), display.TagSuccess
	case automation.OutcomeFailed:
		return locales.AutomationEditOutcomeFailed(), display.TagError
	case automation.OutcomeStopped:
		return locales.AutomationEditOutcomeStopped(), display.TagGray
	case automation.OutcomeRunning:
		return locales.AutomationEditOutcomeRunning(), display.TagProcessing
	default:
		return "", display.TagGray
	}
}

// renderAutomationDeleteConfirm 删除确认弹窗。
func (app *ChatApp) renderAutomationDeleteConfirm(c *ui.Context) {
	page := &app.automationPage
	open := page.DeleteConfirmID != ""
	if !open {
		return
	}
	title := page.DeleteConfirmID
	if app.Scheduler != nil && app.Scheduler.Store() != nil {
		if a, ok := app.Scheduler.Store().Get(page.DeleteConfirmID); ok {
			title = a.Title
		}
	}
	flag := true
	appConfirm(c, &flag, 420, appConfirmProps{
		Title:        locales.AutomationEditDeleteConfirmTitle(),
		Description:  locales.AutomationEditDeleteConfirmDesc(),
		Items:        []string{title},
		ConfirmLabel: locales.CommonDelete(),
		Danger:       true,
		OnConfirm: func() {
			app.DeleteAutomation(page.DeleteConfirmID)
		},
	})
	if !flag {
		page.DeleteConfirmID = ""
	}
}

// fieldLabel 表单字段标签（与设置页同规格）。
func fieldLabel(c *ui.Context, label, hint string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, label, display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
		})
		ui.Spacer(c)
		if hint != "" {
			display.Text(c, hint, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}
	})
}

// stepperButton 小号 ± 步进按钮。
func stepperButton(c *ui.Context, tk *theme.Tokens, label, accessibilityLabel string) ui.Element {
	btn := ui.ButtonBase(c).Size(24, 24).Radius(tk.BorderRadiusSM).
		Background(tk.FillSecondary).Cursor(ui.CursorPointer).Label(accessibilityLabel).
		AlignItems(ui.Center).Justify(ui.Center)
	if btn.Hovered() {
		btn.Background(tk.Fill)
	}
	btn.Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true})
	})
	return btn
}

// parseIntClamped 解析数字输入并把越界值夹到合法区间（保持领域层校验为准）。
func parseIntClamped(raw string, min, max, fallback int) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	value := 0
	for _, r := range trimmed {
		if r < '0' || r > '9' {
			return fallback
		}
		value = value*10 + int(r-'0')
		if value > max {
			return max
		}
	}
	if value < min {
		return min
	}
	return value
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// renderProjectPicker 项目归属选择。
//
// 选中项目时工作区跟随项目根目录（执行时的工具根、cwd 与会话归属都在那里）；
// 选「不归属项目」则跟随当前会话的工作区，作为独立任务。
func (app *ChatApp) renderProjectPicker(c *ui.Context, tk *theme.Tokens) {
	draft := &app.automationPage.Draft

	projects := app.automationProjects()
	current := strings.TrimSpace(draft.ProjectID)

	label := locales.AutomationEditNoProjectFollowSession()
	for _, p := range projects {
		if p != nil && p.ID == current {
			label = p.Name
			break
		}
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		selected := label
		opts := make([]field.SelectOption, 0, len(projects)+1)
		opts = append(opts, field.SelectOption{Value: locales.AutomationEditNoProjectFollowSession(), Label: locales.AutomationEditNoProjectFollowSession()})
		for _, p := range projects {
			if p == nil || p.ID == "" {
				continue
			}
			opts = append(opts, field.SelectOption{Value: p.Name, Label: p.Name})
		}
		field.Select(c, &selected, field.SelectProps{
			Options: opts, Variant: field.InputOutlined, Size: theme.Middle,
		})
		if selected != label {
			nextID := ""
			for _, p := range projects {
				if p != nil && p.Name == selected {
					nextID = p.ID
					break
				}
			}
			draft.ProjectID = nextID
			draft.ProjectEdited = true
		}

		// 只读展示解析后的工作区根目录，避免用户以为「选了项目但还在原地跑」。
		resolved := app.resolveProjectWorkspace(draft.ProjectID)
		if resolved != "" {
			display.Text(c, resolved, display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
			})
		}
	})
}

// renderModelPicker 模型与思考档位选择。
func (app *ChatApp) renderModelPicker(c *ui.Context, tk *theme.Tokens) {
	draft := &app.automationPage.Draft
	options := app.automationModelOptions()

	followLabel := locales.AutomationEditFollowRuntimeDefault()
	current := followLabel
	if draft.ModelProvider != "" && draft.ModelID != "" {
		for _, m := range options {
			if m.ProviderID == draft.ModelProvider && m.ModelID == draft.ModelID {
				current = m.ProviderName + " / " + m.ModelName
				break
			}
		}
		if current == followLabel {
			// 已保存的模型已不在候选里：继续显示原值（不静默改成别的）。
			current = draft.ModelProvider + " / " + draft.ModelID
		}
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		selected := current
		opts := make([]field.SelectOption, 0, len(options)+1)
		opts = append(opts, field.SelectOption{Value: followLabel, Label: followLabel})
		for _, m := range options {
			opts = append(opts, field.SelectOption{
				Value: m.ProviderName + " / " + m.ModelName,
				Label: m.ProviderName + " / " + m.ModelName,
			})
		}
		field.Select(c, &selected, field.SelectProps{
			Options: opts, Variant: field.InputOutlined, Size: theme.Middle,
		})
		if selected != current {
			draft.ModelEdited = true
			draft.ReasoningLevel = ""
			if selected == followLabel {
				draft.ModelProvider = ""
				draft.ModelID = ""
			} else {
				for _, m := range options {
					if m.ProviderName+" / "+m.ModelName == selected {
						draft.ModelProvider = m.ProviderID
						draft.ModelID = m.ModelID
						break
					}
				}
			}
		}

		// 思考档位：只有目标模型支持时才出现。
		levels := app.reasoningLevelsFor(draft.ModelProvider, draft.ModelID)
		if len(levels) > 0 {
			levelCurrent := draft.ReasoningLevel
			levelSelected := levelCurrent
			levelOpts := make([]field.SelectOption, 0, len(levels)+1)
			levelOpts = append(levelOpts, field.SelectOption{Value: "", Label: locales.AutomationEditReasoningDefault()})
			for _, lv := range levels {
				levelOpts = append(levelOpts, field.SelectOption{Value: lv, Label: lv})
			}
			field.Select(c, &levelSelected, field.SelectProps{
				Options: levelOpts, Variant: field.InputOutlined, Size: theme.Middle,
			})
			if levelSelected != levelCurrent {
				draft.ModelEdited = true
				draft.ReasoningLevel = levelSelected
			}
		}
	})
}

// renderInstructionsComposer 渲染「指令复合框」：正文 textarea 在上，
// 项目 / 权限 / 模型 / 思考四个 chip 的工具栏在下。
//
// 为什么不用四个独立表单字段：这四项都是「执行上下文」，语义上从属于指令——
// 到点后 Agent 在哪个项目、用什么档位、哪个模型、多少思考去执行这条指令。
// 原版把它们收在输入框下沿，就是为了让「同一件事」在视觉上是一组。
func (app *ChatApp) renderInstructionsComposer(c *ui.Context, tk *theme.Tokens) {
	draft := &app.automationPage.Draft

	// 外层复合框：surface + 细描边表达层级，内部 textarea 不再画边框。
	ui.Column(c).FillWidth().Radius(tk.BorderRadiusLG).Background(tk.FillTertiary).
		Border(1, tk.BorderSecondary).Children(func() {
		if template := automation.NormalizeTemplate(draft.Template); template != "" {
			ui.Column(c).FillWidth().Padding(12, 12).Gap(6).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Sparkles(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
					display.Text(c, locales.AutomationEditBuiltinTemplateMemory(), display.TextProps{FontSize: FontSmall, Strong: true})
				})
				display.Text(c, locales.AutomationEditBuiltinTemplateMemoryDesc(), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary, Rows: 3,
				})
			})
		} else {
			ui.Column(c).FillWidth().Padding(0, 0).Children(func() {
				ui.TextArea(c, &draft.Prompt).FillWidth().Height(116).MinHeight(116).
					Padding(12, 12).Radius(0).Border(0, ui.Color{}).
					Background(ui.Color{}).
					Placeholder(locales.AutomationEditPromptPlaceholder())
			})
		}

		// 正文与工具栏之间用 1px 分隔线分层（原版同样靠这条线表达「同一框内两区」）。
		ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)

		// 工具栏：左 项目 / 权限，右 模型 / 思考
		ui.Row(c).FillWidth().MinHeight(40).Padding(6, 6).AlignItems(ui.Center).Gap(2).Children(func() {
			ctx := &draft.automationContextDraft
			app.renderAutomationProjectChip(c, tk, ctx)
			app.renderAutomationPermissionChip(c, tk, ctx)
			ui.Spacer(c)
			app.renderAutomationModelChip(c, tk, ctx)
			app.renderAutomationThoughtChip(c, tk, ctx)
		})
	})
}

// automationChip 是编辑页工具栏 chip 的统一外观：
// 透明底 + hover/展开时浅填充，与 composer 的触发器保持同一套视觉。
func automationChip(c *ui.Context, tk *theme.Tokens, open bool, label string) ui.Element {
	chip := ui.ButtonBase(c).Height(28).Padding(0, 8).Radius(8).
		Cursor(ui.CursorPointer).Label(label)
	if chip.Hovered() || open {
		chip.Background(tk.FillSecondary)
	}
	return chip
}

// automationPopover 是编辑页上下文工具栏弹层的统一外壳（带裁剪防溢出与左/右对齐）。
func automationPopover(c *ui.Context, anchor ui.Element, open *bool, alignEnd bool, content func()) ui.Element {
	if anchor.Clicked() {
		*open = !*open
	}
	tk := themeutil.Of(c)
	return ui.PopoverBase(c, anchor, open, func(panel ui.Element) {
		if alignEnd {
			panel.AttachTo(anchor, ui.AnchorTopEnd, ui.AnchorBottomEnd).Margin(0, 0, 6, 0).AttachedOrigin()
		} else {
			panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 6, 0).AttachedOrigin()
		}
		composerMenuShell(panel, tk)
		panel.Clip()
		panel.Children(content)
	})
}

// renderAutomationProjectChip 项目 chip：文件夹图标 + 项目名 + 下箭头。
func (app *ChatApp) renderAutomationProjectChip(c *ui.Context, tk *theme.Tokens, draft *automationContextDraft) {
	projects := app.automationProjects()
	isCronEdit := app.automationPage.View == AutomationViewEditCron

	template := ""
	if isCronEdit {
		template = automation.NormalizeTemplate(app.automationPage.Draft.Template)
	}
	followLabel := locales.AutomationEditNoProject()
	if isCronEdit && app.automationPage.Draft.ExecutionScope == automation.ExecutionScopeAssistant {
		followLabel = locales.AutomationEditAssistantChat()
	}
	if template != "" {
		followLabel = locales.AutomationEditSelectProjectRequired()
	}
	name := followLabel
	for _, p := range projects {
		if p != nil && p.ID == draft.ProjectID {
			name = p.Name
			break
		}
	}

	chip := automationChip(c, tk, app.automationPage.ProjectMenuOpen, locales.AutomationEditSelectProject())
	chip.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			display.Text(c, name, display.TextProps{FontSize: FontSmall})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
		})
	})

	automationPopover(c, chip, &app.automationPage.ProjectMenuOpen, false, func() {
		ui.Column(c).Width(260).Gap(2).Children(func() {
			display.Text(c, locales.AutomationEditExecutionProject(), display.TextProps{
				FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
			})
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)

			rows := []struct {
				ID   string
				Name string
				Hint string
			}{}
			if template == "" {
				rows = append(rows, struct {
					ID   string
					Name string
					Hint string
				}{ID: "", Name: followLabel, Hint: app.automationWorkspace()})
			}
			for _, p := range projects {
				if p == nil || p.ID == "" {
					continue
				}
				// 助手空间不是工作目标：已有任务仍显示当前项目，便于编辑迁移；
				// 新建/换项目时不再把它列成普通选项。
				if app.isAssistantProject(p) && p.ID != draft.ProjectID {
					continue
				}
				rows = append(rows, struct {
					ID   string
					Name string
					Hint string
				}{ID: p.ID, Name: p.Name, Hint: p.Path})
			}

			ui.Scroll(c).Vertical().MaxHeight(260).Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, r := range rows {
						item := r
						selected := item.ID == draft.ProjectID
						row := ui.ButtonBase(c).FillWidth().Padding(7, 8).Radius(composerControlRadius).
							Cursor(ui.CursorPointer).Label(locales.AutomationEditProjectPrefix() + item.Name)
						composerMenuRowState(row, tk, selected)
						if row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									display.Text(c, item.Name, display.TextProps{FontSize: FontSmall, Strong: selected, Rows: 1})
									if item.Hint != "" {
										display.Text(c, item.Hint, display.TextProps{
											FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
										})
									}
								})
								if selected {
									display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
								}
							})
						}).Clicked() {
							draft.ProjectID = item.ID
							draft.ProjectEdited = true
							// 选项目 = 项目任务；清空 = 跟随当前会话。助手会话里
							// 清空仍表示「留在助手对话」，所以 scope 回 assistant。
							// 闲时任务复用同一 chip，但没有 ExecutionScope 字段，
							// 不能改到定时任务草稿上。
							if isCronEdit {
								if item.ID != "" {
									app.automationPage.Draft.ExecutionScope = automation.ExecutionScopeProject
								} else if app.automationIsAssistantSession() {
									app.automationPage.Draft.ExecutionScope = automation.ExecutionScopeAssistant
								} else {
									app.automationPage.Draft.ExecutionScope = automation.ExecutionScopeSession
								}
							}
							app.automationPage.ProjectMenuOpen = false
						}
					}
				})
			})
		})
	})

	// 换项目会重建执行会话，这是用户看得见的副作用，必须在 chip 旁说明。
	if draft.ProjectEdited {
		display.Text(c, locales.AutomationEditWillRebuildSession(), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
	}
}

// renderAutomationPermissionChip 权限档位 chip：图标 + 档位名。
func (app *ChatApp) renderAutomationPermissionChip(c *ui.Context, tk *theme.Tokens, draft *automationContextDraft) {
	current := draft.PermissionMode
	if current == "" {
		current = config.DefaultPermissionMode
	}
	opt := modeOptionOf(current)

	chip := automationChip(c, tk, app.automationPage.PermissionMenuOpen, locales.AutomationEditPermissionChip())
	chip.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			icon := display.Icon(c, opt.icon(), display.IconProps{Size: display.IconSmall})
			title := display.Text(c, opt.title, display.TextProps{FontSize: FontSmall})
			// 高权限档位持续显示风险色（与 composer 的档位 chip 同一规则）。
			if color, ok := modeTriggerColor(opt.key, tk); ok {
				icon.TextColor(color)
				title.TextColor(color)
			} else {
				icon.TextColor(tk.TextSecondary)
			}
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
		})
	})

	automationPopover(c, chip, &app.automationPage.PermissionMenuOpen, false, func() {
		ui.Column(c).Width(272).Gap(2).Children(func() {
			display.Text(c, locales.AutomationEditUnattendedPermission(), display.TextProps{
				FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
			})
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)
			for _, item := range availableModes {
				mo := item
				selected := mo.key == current
				row := ui.ButtonBase(c).FillWidth().Padding(8, 8).Radius(composerControlRadius).
					Cursor(ui.CursorPointer).Label(locales.AutomationEditPermissionPrefix() + mo.title)
				composerMenuRowState(row, tk, selected)
				if row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Children(func() {
						icon := display.Icon(c, mo.icon(), display.IconProps{Size: 16})
						if color, ok := modeTriggerColor(mo.key, tk); ok {
							icon.TextColor(color)
						}
						ui.Column(c).Grow(1).Gap(2).Children(func() {
							title := display.Text(c, mo.title, display.TextProps{FontSize: FontBody, Strong: true})
							if color, ok := modeTriggerColor(mo.key, tk); ok {
								title.TextColor(color)
							}
							display.Text(c, mo.desc, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
						})
						if selected {
							display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
						}
					})
				}).Clicked() {
					draft.PermissionMode = mo.key
					app.automationPage.PermissionMenuOpen = false
				}
			}
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)
			display.Text(c, locales.AutomationEditUnattendedNoApprover(),
				display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		})
	})
}

// renderAutomationModelChip 模型 chip：provider/model 名 + 下箭头。
func (app *ChatApp) renderAutomationModelChip(c *ui.Context, tk *theme.Tokens, draft *automationContextDraft) {
	options := app.automationModelOptions()

	label := locales.AutomationEditFollowDefaultModel()
	if draft.ModelProvider != "" && draft.ModelID != "" {
		// 已保存但不在候选清单里的模型必须继续显示原值（与编辑页同一条规则：
		// 不静默把用户的模型选择改成别的）。
		label = draft.ModelProvider + "/" + draft.ModelID
		for _, m := range options {
			if m.ProviderID == draft.ModelProvider && m.ModelID == draft.ModelID {
				label = m.ProviderName + "/" + m.ModelName
				break
			}
		}
	}

	chip := automationChip(c, tk, app.automationPage.ModelMenuOpen, locales.ComposerSelectModel())
	chip.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			display.Icon(c, lucide.Cpu(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			display.Text(c, label, display.TextProps{FontSize: FontSmall, Rows: 1})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
		})
	})

	automationPopover(c, chip, &app.automationPage.ModelMenuOpen, true, func() {
		ui.Column(c).Width(300).Gap(2).Children(func() {
			display.Text(c, locales.AutomationEditExecutionModel(), display.TextProps{
				FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
			})
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)

			// 「跟随默认」永远是第一项：不固化模型时，运行时切模型任务也会跟着切。
			followSelected := draft.ModelProvider == "" || draft.ModelID == ""
			followRow := ui.ButtonBase(c).FillWidth().Padding(7, 8).Radius(composerControlRadius).
				Cursor(ui.CursorPointer).Label(locales.AutomationEditFollowDefaultModel())
			composerMenuRowState(followRow, tk, followSelected)
			if followRow.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.Sparkles(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
					display.Text(c, locales.AutomationEditFollowDefaultModel(), display.TextProps{FontSize: FontSmall, Strong: followSelected})
					ui.Spacer(c)
					if followSelected {
						display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
					}
				})
			}).Clicked() {
				draft.ModelProvider = ""
				draft.ModelID = ""
				draft.ReasoningLevel = ""
				draft.ModelEdited = true
				app.automationPage.ModelMenuOpen = false
			}

			if len(options) == 0 {
				display.Text(c, locales.AutomationEditNoModelsConfigured(), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
				return
			}

			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)
			ui.Scroll(c).Vertical().MaxHeight(260).Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, m := range options {
						mo := m
						selected := mo.ProviderID == draft.ModelProvider && mo.ModelID == draft.ModelID
						row := ui.ButtonBase(c).FillWidth().Padding(7, 8).Radius(composerControlRadius).
							Cursor(ui.CursorPointer).Label(locales.AutomationEditModelPrefix() + mo.ProviderName + "/" + mo.ModelName)
						composerMenuRowState(row, tk, selected)
						if row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									display.Text(c, mo.ModelName, display.TextProps{FontSize: FontSmall, Strong: selected, Rows: 1})
									display.Text(c, mo.ProviderName, display.TextProps{
										FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
									})
								})
								if selected {
									display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
								}
							})
						}).Clicked() {
							draft.ModelProvider = mo.ProviderID
							draft.ModelID = mo.ModelID
							// 换模型必须清空旧思考档位：新模型未必支持同一档。
							draft.ReasoningLevel = ""
							draft.ModelEdited = true
							app.automationPage.ModelMenuOpen = false
						}
					}
				})
			})
		})
	})
}

// renderAutomationThoughtChip 思考档位 chip：只在该模型声明了档位时出现。
func (app *ChatApp) renderAutomationThoughtChip(c *ui.Context, tk *theme.Tokens, draft *automationContextDraft) {
	levels := app.reasoningLevelsFor(draft.ModelProvider, draft.ModelID)
	if len(levels) == 0 {
		return
	}

	label := locales.AutomationEditReasoningDefault()
	if draft.ReasoningLevel != "" {
		label = draft.ReasoningLevel
	}

	chip := automationChip(c, tk, app.automationPage.ThoughtMenuOpen, locales.AutomationEditThoughtLevel())
	chip.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			display.Icon(c, lucide.Brain(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			display.Text(c, label, display.TextProps{FontSize: FontSmall})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
		})
	})

	automationPopover(c, chip, &app.automationPage.ThoughtMenuOpen, true, func() {
		ui.Column(c).Width(200).Gap(2).Children(func() {
			display.Text(c, locales.AutomationEditThoughtLevel(), display.TextProps{
				FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
			})
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)
			opts := append([]string{""}, levels...)
			for _, lv := range opts {
				level := lv
				text := level
				if text == "" {
					text = locales.AutomationEditReasoningDefault()
				}
				selected := draft.ReasoningLevel == level
				row := ui.ButtonBase(c).FillWidth().Padding(7, 8).Radius(composerControlRadius).
					Cursor(ui.CursorPointer).Label(locales.AutomationEditThoughtLevelPrefix() + text)
				composerMenuRowState(row, tk, selected)
				if row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						display.Text(c, text, display.TextProps{FontSize: FontSmall, Strong: selected})
						ui.Spacer(c)
						if selected {
							display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
						}
					})
				}).Clicked() {
					draft.ReasoningLevel = level
					draft.ModelEdited = true
					app.automationPage.ThoughtMenuOpen = false
				}
			}
		})
	})
}
