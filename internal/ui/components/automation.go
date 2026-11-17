package components

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/automation"
)

// AutomationActions 汇总自动化看板上的交互回调。
// 回调为空时看板仍可只读渲染，便于快照测试与无运行时场景。
type AutomationActions struct {
	OnCreateCron    func()
	OnCreateOffPeak func()
	OnDeleteCron    func(id string)
	OnTogglePause   func(id string)
	OnRunNow        func(id string)
	OnCancelOffPeak func(id string)
}

// 自动化页面几何：与插件市场共用同一条居中内容列。
const (
	automationContentWidth float32 = 1000
	automationRowHeight    float32 = 64
)

// AutomationView 自动化任务与闲时算力队列管理看板。
//
// 布局对齐插件市场：标题、动作栏、分组标题与列表全部落在同一条居中内容列内，
// 不再让内容铺满整个窗口宽度。
func AutomationView(
	c *ui.Context,
	cronTasks []*automation.Automation,
	offPeakTasks []*automation.OffPeakTask,
	actions AutomationActions,
) {
	tk := theme.TokensOf(c)

	ui.Column(c).Fill().Background(tk.BgLayout).Children(func() {
		scroll := ui.Scroll(c).Vertical().Fill()
		scroll.Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 24, 32, 24).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(automationContentWidth).Gap(16).Children(func() {
					renderAutomationHeader(c, tk, cronTasks, offPeakTasks, actions)
					renderCronSection(c, tk, cronTasks, actions)
					ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
					renderOffPeakSection(c, tk, offPeakTasks, actions)
				})
			})
		})
	})
}

// renderAutomationHeader 标题与动作栏（内容列内，与列表同轴）。
func renderAutomationHeader(
	c *ui.Context,
	tk *theme.Tokens,
	cronTasks []*automation.Automation,
	offPeakTasks []*automation.OffPeakTask,
	actions AutomationActions,
) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		// 与插件市场同一套头部：20px 标题在左，动作按钮群在右。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, "自动化", display.TextProps{FontSize: FontPage, Strong: true})

			ui.Spacer(c)

			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				if actions.OnCreateCron != nil {
					if headerActionButton(c, tk, "新建定时任务", lucide.Plus(), false).Clicked() {
						actions.OnCreateCron()
					}
				}
				if actions.OnCreateOffPeak != nil {
					if headerActionButton(c, tk, "新建闲时任务", lucide.Plus(), true).Clicked() {
						actions.OnCreateOffPeak()
					}
				}
			})
		})

		display.Text(c, "按计划自动执行的定时任务，以及排入低峰算力队列的闲时任务。",
			display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
	})
}

// headerActionButton 顶栏动作按钮（与插件市场「添加 / 插件管理」同规格）。
func headerActionButton(c *ui.Context, tk *theme.Tokens, label string, icon *ui.SVG, emphasis bool) ui.Element {
	btn := ui.ButtonBase(c).Height(34).Padding(0, 14).Radius(8).Cursor(ui.CursorPointer).Label(label)

	textColor := tk.Text
	if emphasis {
		btn.Background(tk.Primary)
		// 强调按钮必须成对设置前景色，否则深色主题下会退化成纯色块。
		textColor = tk.PrimaryForeground
		if btn.Hovered() {
			btn.Background(tk.PrimaryHover)
		}
	} else {
		btn.Background(tk.FillTertiary)
		if btn.Hovered() {
			btn.Background(tk.FillSecondary)
		}
	}

	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: emphasis}).TextColor(textColor)
			if icon != nil {
				display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(textColor)
			}
		})
	})
	return btn
}

// sectionTitle 分组标题：名称 + 数量（对齐插件市场的「应用插件 / 开发者工具」）。
func sectionTitle(c *ui.Context, name string, count int) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		display.Text(c, name, display.TextProps{FontSize: FontTitle, Strong: true})
		if count > 0 {
			display.Text(c, fmt.Sprintf("%d", count), display.TextProps{
				FontSize: FontSmall, Type: display.TextSecondary,
			})
		}
		ui.Spacer(c)
	})
}

// renderCronSection 定时任务分组：标题 + 分割线 + 行式条目。
func renderCronSection(c *ui.Context, tk *theme.Tokens, tasks []*automation.Automation, actions AutomationActions) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		sectionTitle(c, "定时任务", len(tasks))
		ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)

		if len(tasks) == 0 {
			renderAutomationEmpty(c, tk, lucide.Clock(),
				"暂无定时任务",
				"点击「新建定时任务」设置周期与指令，或在对话中让 Agent 用 CronCreate 工具创建。")
			return
		}

		for _, item := range tasks {
			renderCronRow(c, tk, item, actions)
		}
	})
}

// renderCronRow 单条定时任务：图标 + 标题/调度摘要 + 状态 + 行内动作。
func renderCronRow(c *ui.Context, tk *theme.Tokens, t *automation.Automation, actions AutomationActions) {
	statusText, statusColor := cronStatusStyle(tk, t.Status)

	scheduleInfo := t.Cron
	switch {
	case scheduleInfo != "":
	case t.IntervalMinutes > 0:
		scheduleInfo = fmt.Sprintf("每 %d 分钟", t.IntervalMinutes)
	case t.DelayMinutes > 0:
		scheduleInfo = fmt.Sprintf("%d 分钟后执行", t.DelayMinutes)
	default:
		scheduleInfo = "手动触发"
	}

	meta := scheduleInfo
	if !t.NextRun.IsZero() {
		next := t.NextRun.Format("15:04")
		if time.Until(t.NextRun) > 24*time.Hour {
			next = t.NextRun.Format("01-02 15:04")
		}
		meta += " · 下次 " + next
	}
	meta += fmt.Sprintf(" · 已执行 %d 次", t.RunCount)

	ui.Row(c).FillWidth().MinHeight(automationRowHeight).Padding(8, 10).Radius(10).
		AlignItems(ui.Center).Gap(10).Children(func() {
		automationIconBadge(c, tk, lucide.Clock())

		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, t.Title, display.TextProps{FontSize: FontBody, Rows: 1})
				statusPill(c, statusText, statusColor)
				if t.Recurring {
					display.Tag(c, "循环", display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				}
			})
			display.Text(c, meta, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1})
			switch {
			case t.LastError != "":
				display.Text(c, "上次错误："+t.LastError,
					display.TextProps{FontSize: FontCaption, Type: display.TextDanger, Rows: 1})
			case t.Prompt != "":
				display.Text(c, t.Prompt, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
			}
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			if actions.OnRunNow != nil {
				if rowButton(c, tk, "立即运行", "Run "+t.Title).Clicked() {
					actions.OnRunNow(t.ID)
				}
			}
			if actions.OnTogglePause != nil {
				label := "暂停"
				if t.Status == automation.StatusPaused {
					label = "恢复"
				}
				if rowButton(c, tk, label, "Toggle "+t.Title).Clicked() {
					actions.OnTogglePause(t.ID)
				}
			}
			if actions.OnDeleteCron != nil {
				if rowButton(c, tk, "删除", "Delete "+t.Title).Clicked() {
					actions.OnDeleteCron(t.ID)
				}
			}
		})
	})
}

// renderOffPeakSection 闲时任务分组：标题 + 分割线 + 行式条目。
func renderOffPeakSection(c *ui.Context, tk *theme.Tokens, tasks []*automation.OffPeakTask, actions AutomationActions) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		sectionTitle(c, "闲时任务", len(tasks))
		ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)

		if len(tasks) == 0 {
			renderAutomationEmpty(c, tk, lucide.Moon(),
				"暂无闲时任务",
				"点击「新建闲时任务」把耗时工作排入低峰队列，或在对话中让 Agent 使用 OffPeakCreate 工具。")
			return
		}

		for _, item := range tasks {
			renderOffPeakRow(c, tk, item, actions)
		}
	})
}

// renderOffPeakRow 单条闲时任务行。
func renderOffPeakRow(c *ui.Context, tk *theme.Tokens, t *automation.OffPeakTask, actions AutomationActions) {
	statusText, statusColor := offPeakStatusStyle(tk, t.Status)

	meta := fmt.Sprintf("权限 %s · 创建于 %s", t.PermissionMode, t.CreatedAt.Format("01-02 15:04"))
	if t.Status == automation.OffPeakCompleted && t.Output != "" {
		meta = "输出：" + firstLine(t.Output)
	}
	if t.Status == automation.OffPeakFailed && t.Error != "" {
		meta = "失败：" + firstLine(t.Error)
	}

	ui.Row(c).FillWidth().MinHeight(automationRowHeight).Padding(8, 10).Radius(10).
		AlignItems(ui.Center).Gap(10).Children(func() {
		automationIconBadge(c, tk, lucide.Moon())

		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, t.Title, display.TextProps{FontSize: FontBody, Rows: 1})
				statusPill(c, statusText, statusColor)
				display.Tag(c, "免配额", display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
			})
			display.Text(c, meta, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1})
			if t.Prompt != "" {
				display.Text(c, t.Prompt, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
			}
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			if t.Status == automation.OffPeakQueued && actions.OnCancelOffPeak != nil {
				if rowButton(c, tk, "取消排队", "Cancel "+t.Title).Clicked() {
					actions.OnCancelOffPeak(t.ID)
				}
			}
		})
	})
}

// renderAutomationEmpty 分组空态（与插件市场空态同风格）。
func renderAutomationEmpty(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title, hint string) {
	ui.Column(c).FillWidth().Padding(20, 18).Radius(10).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 22}).TextColor(tk.TextTertiary)
		display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, hint, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
	})
}

// automationIconBadge 36px 圆角图标块（与插件市场行图标同规格）。
func automationIconBadge(c *ui.Context, tk *theme.Tokens, icon *ui.SVG) {
	ui.Column(c).Size(36, 36).Shrink(0).Radius(10).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 17}).TextColor(tk.TextSecondary)
	})
}

// statusPill 行内状态胶囊。
func statusPill(c *ui.Context, text string, color ui.Color) {
	ui.Row(c).Height(20).Padding(0, 8).Radius(10).
		Background(ui.RGBA(color.R, color.G, color.B, 0.14)).
		AlignItems(ui.Center).Children(func() {
		ui.Text(c, text).FontSize(FontCaption).Bold().TextColor(color)
	})
}

// rowButton 行内小按钮（与插件市场行内按钮同规格）。
func rowButton(c *ui.Context, tk *theme.Tokens, label, accessibilityLabel string) ui.Element {
	btn := ui.ButtonBase(c).Height(26).Padding(0, 12).Radius(8).
		Background(tk.FillSecondary).Cursor(ui.CursorPointer).Label(accessibilityLabel)
	if btn.Hovered() {
		btn.Background(tk.Fill)
	}
	btn.Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: true})
	})
	return btn
}

func cronStatusStyle(tk *theme.Tokens, status automation.AutomationStatus) (string, ui.Color) {
	switch status {
	case automation.StatusPaused:
		return "已暂停", tk.TextSecondary
	case automation.StatusCompleted:
		return "已完成", ui.RGB(59, 130, 246)
	case automation.StatusFailed:
		return "执行失败", ui.RGB(239, 68, 68)
	default:
		return "运行中", ui.RGB(34, 197, 94)
	}
}

func offPeakStatusStyle(tk *theme.Tokens, status automation.OffPeakStatus) (string, ui.Color) {
	switch status {
	case automation.OffPeakCompleted:
		return "已完成", ui.RGB(34, 197, 94)
	case automation.OffPeakRunning:
		return "执行中", ui.RGB(59, 130, 246)
	case automation.OffPeakFailed:
		return "已失败", ui.RGB(239, 68, 68)
	default:
		return "排队中", ui.RGB(234, 179, 8)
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
