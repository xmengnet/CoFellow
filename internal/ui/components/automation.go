package components

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/ui/themeutil"
)

// AutomationActions 汇总自动化看板上的交互回调。
// 回调为空时看板仍可只读渲染，便于快照测试与无运行时场景。
type AutomationActions struct {
	OnCreateCron     func()
	OnCreateMemory   func()
	OnCreateOffPeak  func()
	OnOpenCron       func(id string)
	OnDeleteCron     func(id string)
	OnTogglePause    func(id string)
	OnRunNow         func(id string)
	OnRestart        func(id string)
	OnCancelOffPeak  func(id string)
	OnToggleOffPeak  func(id string)
	OnRunNextOffPeak func()
	OnOpenOffPeak    func(id string)
	// OnSelectTab / OnSelectFilter 是列表页的页签与状态筛选（页面状态归 ChatApp）。
	OnSelectTab    func(index int)
	OnSelectFilter func(index int)
}

// AutomationListOptions 是列表页的视图状态（页签、状态筛选、提示条）。
type AutomationListOptions struct {
	Tab           int
	PageTabLabels []string
	Filter        int
	FilterLabels  []string
	Notice        string
	NoticeIsError bool
	// ProjectNames / CreatorNames 是 UI 层解析后的展示文案：
	// 项目 ID → 项目名、自动化 ID → 创建者（助手名）。
	ProjectNames map[string]string
	CreatorNames map[string]string
}

// 自动化页面几何：与插件市场共用同一条居中内容列。
const (
	automationContentWidth float32 = 1000
	automationRowHeight    float32 = 64
)

// AutomationContentWidth 导出内容列宽度，供编辑页与列表页保持同一栅格。
func AutomationContentWidth() float32 { return automationContentWidth }

// AutomationView 自动化任务与闲时算力队列管理看板（列表页）。
//
// 布局对齐插件市场：标题、动作栏、分组标题与列表全部落在同一条居中内容列内，
// 不再让内容铺满整个窗口宽度。
func AutomationView(
	c *ui.Context,
	cronTasks []*automation.Automation,
	offPeakTasks []*automation.OffPeakTask,
	opts AutomationListOptions,
	actions AutomationActions,
) {
	tk := themeutil.Of(c)

	// 页面底色与会话列 / 侧栏同一块（BgContainer），不铺 BgLayout：
	// 否则 Alucard 这类「容器奶油、布局灰米」的浅色主题会把正文割成两半。
	ui.Column(c).Fill().Background(tk.BgContainer).Children(func() {
		scroll := ui.Scroll(c).Vertical().Fill()
		scroll.Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 24, 36, 24).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(automationContentWidth).Gap(16).Children(func() {
					renderAutomationHeader(c, tk, opts, len(offPeakTasks), actions)
					if opts.Notice != "" {
						renderAutomationNotice(c, tk, opts.Notice, opts.NoticeIsError)
					}

					switch opts.Tab {
					case 1:
						renderOffPeakSection(c, tk, offPeakTasks, actions)
					default:
						renderCronSection(c, tk, cronTasks, opts, actions)
					}
				})
			})
		})
	})
}

// filterCronTasks 按状态筛选任务（筛选值由 UI 层枚举传入，这里只按语义匹配）。
func filterCronTasks(tasks []*automation.Automation, filter int) []*automation.Automation {
	if filter <= 0 {
		return tasks
	}
	want := []automation.AutomationStatus{
		"", // 全部
		automation.StatusActive,
		automation.StatusPaused,
		automation.StatusCompleted,
		automation.StatusFailed,
	}
	if filter >= len(want) {
		return tasks
	}
	out := make([]*automation.Automation, 0, len(tasks))
	for _, t := range tasks {
		if t.Status == want[filter] {
			out = append(out, t)
		}
	}
	return out
}

// countCronByFilter 计算各筛选状态下对应的任务数，用于筛选标签角标展示。
func countCronByFilter(tasks []*automation.Automation, filter int) int {
	return len(filterCronTasks(tasks, filter))
}

// renderAutomationNotice 页面顶部提示条（保存/运行/删除结果）。
func renderAutomationNotice(c *ui.Context, tk *theme.Tokens, text string, isError bool) {
	alertType := feedback.Success
	if isError {
		alertType = feedback.Error
	}
	feedback.Alert(c, text, feedback.AlertProps{
		Type:    alertType,
		Variant: feedback.Soft,
	})
}

// renderAutomationHeader 标题与动作栏（内容列内，与列表同轴）。
func renderAutomationHeader(c *ui.Context, tk *theme.Tokens, opts AutomationListOptions, offPeakCount int, actions AutomationActions) {
	ui.Column(c).FillWidth().Gap(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				display.Text(c, "自动化", display.TextProps{FontSize: FontPage, Strong: true})
				display.Text(c, "按计划自动执行的定时任务，以及排入低峰算力队列的闲时任务。",
					display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})

			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
				if opts.Tab == 1 {
					if actions.OnRunNextOffPeak != nil {
						runBtn := headerActionButton(c, tk, "运行下一个闲时", lucide.Play(), false)
						if offPeakCount == 0 {
							runBtn.Disabled(true)
						}
						if runBtn.Clicked() {
							actions.OnRunNextOffPeak()
						}
					}
					if actions.OnCreateOffPeak != nil {
						if headerActionButton(c, tk, "新建闲时任务", lucide.Plus(), true).Clicked() {
							actions.OnCreateOffPeak()
						}
					}
				} else if actions.OnCreateCron != nil {
					if actions.OnCreateMemory != nil {
						memBtn := headerActionButton(c, tk, "记忆整理", lucide.Sparkles(), false)
						if memBtn.Clicked() {
							actions.OnCreateMemory()
						}
					}
					if headerActionButton(c, tk, "新建定时任务", lucide.Plus(), true).Clicked() {
						actions.OnCreateCron()
					}
				}
			})
		})

		if len(opts.PageTabLabels) > 0 {
			selectedTab := opts.Tab
			tabItems := make([]nav.TabItem, 0, len(opts.PageTabLabels))
			for i, label := range opts.PageTabLabels {
				var icon *ui.SVG
				if i == 0 {
					icon = lucide.CalendarClock()
				} else if i == 1 {
					icon = lucide.Moon()
				}
				tabItems = append(tabItems, nav.TabItem{Label: label, Icon: icon})
			}
			nav.Tabs(c, &selectedTab, nav.TabsProps{
				Items:   tabItems,
				Variant: nav.TabsSquare,
				Size:    theme.Middle,
			}, nil)
			if selectedTab != opts.Tab && actions.OnSelectTab != nil {
				actions.OnSelectTab(selectedTab)
			}
		}
	})
}

// renderStatusFilterRow 状态筛选行（全部 / 进行中 / 已暂停 / 已完成 / 失败）。
func renderStatusFilterRow(c *ui.Context, tk *theme.Tokens, tasks []*automation.Automation, opts AutomationListOptions, actions AutomationActions) {
	if len(opts.FilterLabels) == 0 {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		for i, label := range opts.FilterLabels {
			idx := i
			selected := idx == opts.Filter
			count := countCronByFilter(tasks, idx)

			btn := ui.ButtonBase(c).Height(28).Padding(0, 10).Radius(tk.BorderRadiusSM).
				Cursor(ui.CursorPointer).Label(label)
			if selected {
				btn.Background(tk.BgContainer).Border(1, tk.Border)
			} else {
				btn.Background(tk.FillQuaternary)
				if btn.Hovered() {
					btn.Background(tk.FillTertiary)
				}
			}
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
					fg := tk.TextSecondary
					if selected {
						fg = tk.Text
					}
					display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: selected}).TextColor(fg)
					if count > 0 {
						display.Text(c, fmt.Sprintf("%d", count), display.TextProps{
							FontSize: FontCaption,
						}).TextColor(tk.TextTertiary)
					}
				})
			})
			if btn.Clicked() && actions.OnSelectFilter != nil && idx != opts.Filter {
				actions.OnSelectFilter(idx)
			}
		}
		ui.Spacer(c)
	})
}

// headerActionButton 顶栏动作按钮（基于 lobe-mygo action.Button 风格）。
func headerActionButton(c *ui.Context, tk *theme.Tokens, label string, icon *ui.SVG, emphasis bool) ui.Element {
	variant := action.Default
	if emphasis {
		variant = action.Primary
	}
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: variant,
		Size:    theme.Middle,
	}).Label(label)
	fg := tk.Text
	if emphasis {
		fg = tk.PrimaryForeground
	}
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			if icon != nil {
				display.Icon(c, icon, display.IconProps{Size: 14}).TextColor(fg)
			}
			display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: emphasis}).TextColor(fg)
		})
	})
	return btn
}

// sectionTitle 分组标题：名称 + 数量。
func sectionTitle(c *ui.Context, name string, count int) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, name, display.TextProps{FontSize: FontTitle, Strong: true})
		if count > 0 {
			display.Tag(c, fmt.Sprintf("%d", count), display.TagProps{Size: theme.Small, Color: display.TagGray})
		}
		ui.Spacer(c)
	})
}

// renderCronSection 定时任务分组：状态筛选 + 卡片网格。
func renderCronSection(c *ui.Context, tk *theme.Tokens, allTasks []*automation.Automation, opts AutomationListOptions, actions AutomationActions) {
	filtered := filterCronTasks(allTasks, opts.Filter)
	total := len(allTasks)

	ui.Column(c).FillWidth().Gap(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Wrap().Children(func() {
			sectionTitle(c, "已创建任务", total)
		})
		renderStatusFilterRow(c, tk, allTasks, opts, actions)

		if len(filtered) == 0 {
			hint := "点击下方「新建定时任务」设置周期与指令，或在对话中让 Agent 用 CronCreate 工具创建。"
			ctaLabel := "新建定时任务"
			onCTA := actions.OnCreateCron
			if total > 0 {
				hint = "当前筛选条件下没有任务，换个状态试试。"
				ctaLabel = ""
				onCTA = nil
			}
			renderAutomationEmpty(c, tk, lucide.Clock(), "暂无定时任务", hint, ctaLabel, onCTA)
			return
		}

		// 两列卡片网格：宽屏一次看到更多任务，窄屏自然退化成单列。
		ui.Grid(c).FillWidth().Columns(2).Gap(12).Children(func() {
			for _, item := range filtered {
				renderCronCard(c, tk, item, actions, opts.ProjectNames, opts.CreatorNames)
			}
		})
	})
}

// renderCronCard 单张定时任务卡（自适应高度，LobeUI 卡片规范）。
func renderCronCard(
	c *ui.Context,
	tk *theme.Tokens,
	t *automation.Automation,
	actions AutomationActions,
	projectNames, creatorNames map[string]string,
) {
	statusText, statusColor := cronStatusStyle(t.Status)
	scheduleInfo := automation.DescribeSchedule(t)

	card := ui.Column(c).FillWidth().MinHeight(128).Padding(16).Gap(10).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary)
	if card.Hovered() {
		card.Border(1, tk.Border)
	}
	if t.Status == automation.StatusCompleted {
		card = card.Opacity(0.72)
	}
	card.Children(func() {
		// 顶行：标题 + 状态胶囊 + 紧凑图标操作组
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, t.Title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				statusChip(c, statusText, statusColor)
				if t.Template != "" {
					statusChip(c, automationTemplateLabel(t.Template), display.TagProcessing)
				}
			})

			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
				if actions.OnRunNow != nil && t.Status != automation.StatusCompleted && t.Status != automation.StatusFailed {
					if action.ActionIcon(c, lucide.Play(), action.ActionIconProps{
						Size: theme.Small, Title: "立即运行",
					}).Clicked() {
						actions.OnRunNow(t.ID)
					}
				}
				if actions.OnTogglePause != nil {
					switch t.Status {
					case automation.StatusPaused:
						if action.ActionIcon(c, lucide.Play(), action.ActionIconProps{
							Size: theme.Small, Title: "恢复",
						}).Clicked() {
							actions.OnTogglePause(t.ID)
						}
					case automation.StatusActive:
						if action.ActionIcon(c, lucide.Pause(), action.ActionIconProps{
							Size: theme.Small, Title: "暂停",
						}).Clicked() {
							actions.OnTogglePause(t.ID)
						}
					}
				}
				if actions.OnRestart != nil && t.Status == automation.StatusFailed {
					if action.ActionIcon(c, lucide.RotateCcw(), action.ActionIconProps{
						Size: theme.Small, Title: "重新启动",
					}).Clicked() {
						actions.OnRestart(t.ID)
					}
				}
				if actions.OnOpenCron != nil {
					if action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
						Size: theme.Small, Title: "编辑",
					}).Clicked() {
						actions.OnOpenCron(t.ID)
					}
				}
				if actions.OnDeleteCron != nil {
					if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
						Size: theme.Small, Title: "删除", Danger: true,
					}).Clicked() {
						actions.OnDeleteCron(t.ID)
					}
				}
			})
		})

		// 指令摘要：两行截断。模板任务显示模板说明，不把宿主占位 prompt 当正文。
		summary := strings.TrimSpace(t.Prompt)
		if t.Template != "" {
			summary = automationTemplateDescription(t.Template)
		}
		if summary == "" {
			summary = "未填写执行指令"
		}
		display.Text(c, summary, display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
		})

		if t.LastError != "" {
			ui.Row(c).FillWidth().Padding(4, 8).Radius(tk.BorderRadiusSM).Background(tk.ErrorFillTertiary).Children(func() {
				display.Text(c, "上次错误："+firstLine(t.LastError), display.TextProps{
					FontSize: FontCaption, Type: display.TextDanger, Rows: 1,
				})
			})
		}

		ui.Spacer(c)

		// 底行：来源/项目 + 调度徽标 + 下次运行 + 运行次数
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if creator := creatorNames[t.ID]; creator != "" {
				display.Text(c, creator, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
			}
			if project := projectNames[t.ProjectID]; project != "" {
				display.Text(c, "项目 "+project, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
			} else if t.ProjectID != "" {
				display.Text(c, "项目 "+t.ProjectID, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
			} else {
				display.Text(c, "未归属项目", display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
			}
			scheduleBadge(c, tk, scheduleInfo)
			if next := automationNextRunLabel(t); next != "" {
				display.Text(c, next, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
			}
			ui.Spacer(c)
			display.Text(c, fmt.Sprintf("已运行 %d 次", t.RunCount), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
		})
	})
}

// automationNextRunLabel 生成「下次 …」文案；终态与非活动任务不展示（它们不会再跑）。
func automationNextRunLabel(t *automation.Automation) string {
	if t.Status != automation.StatusActive || t.NextRun.IsZero() {
		return ""
	}
	d := time.Until(t.NextRun)
	if d < 0 {
		return "等待调度"
	}
	if d < time.Minute {
		return "下次 即将"
	}
	if d < time.Hour {
		return fmt.Sprintf("下次 %d 分钟后", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("下次 %s", t.NextRun.Format("15:04"))
	}
	return fmt.Sprintf("下次 %s", t.NextRun.Format("01-02 15:04"))
}

// scheduleBadge 绿色调度徽标（频率摘要）。
func scheduleBadge(c *ui.Context, tk *theme.Tokens, text string) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
		Background(tk.SuccessFillTertiary).Children(func() {
		display.Icon(c, lucide.Clock(), display.IconProps{Size: 11}).TextColor(tk.SuccessText)
		display.Text(c, text, display.TextProps{FontSize: FontCaption}).TextColor(tk.SuccessText)
	})
}

// statusChip 状态胶囊（语义色）。
func statusChip(c *ui.Context, text string, color display.TagColor) {
	display.Tag(c, text, display.TagProps{Size: theme.Small, Color: color, Round: true})
}

// renderOffPeakSection 闲时任务分组：标题 + 列表/空态。
func renderOffPeakSection(c *ui.Context, tk *theme.Tokens, tasks []*automation.OffPeakTask, actions AutomationActions) {
	ui.Column(c).FillWidth().Gap(12).Children(func() {
		sectionTitle(c, "闲时任务", len(tasks))

		if len(tasks) == 0 {
			renderAutomationEmpty(c, tk, lucide.Moon(),
				"暂无闲时任务",
				"点击下方「新建闲时任务」把耗时工作排入低峰队列，或在对话中让 Agent 使用 OffPeakCreate 工具。",
				"新建闲时任务",
				actions.OnCreateOffPeak)
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, item := range tasks {
				renderOffPeakRow(c, tk, item, actions)
			}
		})
	})
}

// renderOffPeakRow 单条闲时任务行。
func renderOffPeakRow(c *ui.Context, tk *theme.Tokens, t *automation.OffPeakTask, actions AutomationActions) {
	statusText, statusColor := offPeakStatusStyle(t.Status)

	meta := fmt.Sprintf("权限 %s · 创建于 %s", t.PermissionMode, t.CreatedAt.Format("01-02 15:04"))
	switch {
	case t.Status == automation.OffPeakCompleted && t.Output != "":
		meta = "输出：" + firstLine(t.Output)
	case t.Status == automation.OffPeakFailed && t.Error != "":
		meta = "失败：" + firstLine(t.Error)
	case t.Status == automation.OffPeakQueued && t.RetryAt != nil:
		meta = fmt.Sprintf("等待重试（第 %d 次失败）· 权限 %s", t.AttemptCount, t.PermissionMode)
	}

	row := ui.Row(c).FillWidth().MinHeight(automationRowHeight).Padding(12, 16).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Gap(12)
	if row.Hovered() {
		row.Border(1, tk.Border)
	}
	row.Children(func() {
		automationIconBadge(c, tk, lucide.Moon())

		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, t.Title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				statusChip(c, statusText, statusColor)
				display.Tag(c, "免配额", display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
			})
			display.Text(c, meta, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1})
			if t.Prompt != "" {
				display.Text(c, t.Prompt, display.TextProps{FontSize: FontCaption, Rows: 1}).TextColor(tk.TextTertiary)
			}
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			if actions.OnOpenOffPeak != nil &&
				(t.Status == automation.OffPeakQueued || t.Status == automation.OffPeakPaused) {
				if action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
					Size: theme.Small, Title: "编辑",
				}).Clicked() {
					actions.OnOpenOffPeak(t.ID)
				}
			}
			switch t.Status {
			case automation.OffPeakQueued:
				if actions.OnToggleOffPeak != nil {
					if action.ActionIcon(c, lucide.Pause(), action.ActionIconProps{
						Size: theme.Small, Title: "暂停",
					}).Clicked() {
						actions.OnToggleOffPeak(t.ID)
					}
				}
				if actions.OnCancelOffPeak != nil {
					if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
						Size: theme.Small, Title: "取消排队", Danger: true,
					}).Clicked() {
						actions.OnCancelOffPeak(t.ID)
					}
				}
			case automation.OffPeakPaused:
				if actions.OnToggleOffPeak != nil {
					if action.ActionIcon(c, lucide.Play(), action.ActionIconProps{
						Size: theme.Small, Title: "恢复",
					}).Clicked() {
						actions.OnToggleOffPeak(t.ID)
					}
				}
				if actions.OnCancelOffPeak != nil {
					if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
						Size: theme.Small, Title: "取消排队", Danger: true,
					}).Clicked() {
						actions.OnCancelOffPeak(t.ID)
					}
				}
			}
		})
	})
}

// renderAutomationEmpty 分组空态（LobeUI 虚线卡片 + display.Empty + 主行动按钮）。
func renderAutomationEmpty(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title, hint, ctaLabel string, onCTA func()) {
	ui.Column(c).FillWidth().Padding(32, 24).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).BorderStyle(ui.BorderDashed).
		AlignItems(ui.Center).Children(func() {
		var act func()
		if ctaLabel != "" && onCTA != nil {
			act = func() {
				if headerActionButton(c, tk, ctaLabel, lucide.Plus(), false).Clicked() {
					onCTA()
				}
			}
		}
		display.Empty(c, display.EmptyProps{
			Icon:        icon,
			Title:       title,
			Description: hint,
			Action:      act,
		})
	})
}

// automationIconBadge 36px 圆角图标块（与插件市场行图标同规格）。
func automationIconBadge(c *ui.Context, tk *theme.Tokens, icon *ui.SVG) {
	ui.Column(c).Size(36, 36).Shrink(0).Radius(tk.BorderRadiusLG).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 17}).TextColor(tk.TextSecondary)
	})
}

// rowButton 行内小按钮（供编辑页等复用）。
func rowButton(c *ui.Context, tk *theme.Tokens, label, accessibilityLabel string) ui.Element {
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Filled,
		Size:    theme.Small,
	}).Label(accessibilityLabel)
	btn.Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontCaption, Strong: true})
	})
	return btn
}

// RowButton 导出给同包的编辑页复用（同规格行内按钮）。
func RowButton(c *ui.Context, tk *theme.Tokens, label, accessibilityLabel string) ui.Element {
	return rowButton(c, tk, label, accessibilityLabel)
}

// HeaderActionButton 导出给编辑页复用（同规格头部按钮）。
func HeaderActionButton(c *ui.Context, tk *theme.Tokens, label string, icon *ui.SVG, emphasis bool) ui.Element {
	return headerActionButton(c, tk, label, icon, emphasis)
}

// StatusChip / ScheduleBadge / SectionTitle / AutomationEmpty 供编辑页复用。
func StatusChip(c *ui.Context, text string, color display.TagColor) { statusChip(c, text, color) }
func ScheduleBadge(c *ui.Context, tk *theme.Tokens, text string)    { scheduleBadge(c, tk, text) }
func SectionTitle(c *ui.Context, name string, count int)            { sectionTitle(c, name, count) }
func AutomationEmpty(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title, hint string) {
	renderAutomationEmpty(c, tk, icon, title, hint, "", nil)
}

// CronStatusStyle / OffPeakStatusStyle 导出状态样式（编辑页复用同一套语义色）。
func CronStatusStyle(status automation.AutomationStatus) (string, display.TagColor) {
	return cronStatusStyle(status)
}

func OffPeakStatusStyle(status automation.OffPeakStatus) (string, display.TagColor) {
	return offPeakStatusStyle(status)
}

// NextRunLabel 导出「下次 …」文案。
func NextRunLabel(t *automation.Automation) string { return automationNextRunLabel(t) }

// cronStatusStyle / automationTemplateLabel / automationTemplateDescription
func automationTemplateLabel(template string) string {
	switch automation.NormalizeTemplate(template) {
	case automation.TemplateMemoryMaintenance:
		return "记忆整理"
	default:
		return "模板任务"
	}
}

func automationTemplateDescription(template string) string {
	switch automation.NormalizeTemplate(template) {
	case automation.TemplateMemoryMaintenance:
		return "读取本项目最近会话，经记忆提炼后写入项目记忆库（自动维护 MEMORY.md）；不读取应用数据库。"
	default:
		return "内置模板任务。"
	}
}

func cronStatusStyle(status automation.AutomationStatus) (string, display.TagColor) {
	switch status {
	case automation.StatusPaused:
		return "已暂停", display.TagGray
	case automation.StatusCompleted:
		return "已完成", display.TagInfo
	case automation.StatusFailed:
		return "执行失败", display.TagError
	default:
		return "运行中", display.TagSuccess
	}
}

func offPeakStatusStyle(status automation.OffPeakStatus) (string, display.TagColor) {
	switch status {
	case automation.OffPeakCompleted:
		return "已完成", display.TagSuccess
	case automation.OffPeakRunning:
		return "执行中", display.TagProcessing
	case automation.OffPeakFailed:
		return "已失败", display.TagError
	case automation.OffPeakCancelled:
		return "已取消", display.TagGray
	case automation.OffPeakPaused:
		return "已暂停", display.TagWarning
	default:
		return "排队中", display.TagWarning
	}
}

// firstLine 只取多行输出的第一行，避免行高被撑开。
func firstLine(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			return s[:i]
		}
	}
	return s
}
