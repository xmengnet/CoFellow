package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/assets"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
	"liyp.cc/cofellow/pkg/sysproc"
)

// 本文件承担原版「窗口外壳」的几何：自绘标题栏、264px 侧栏、48px Header。
// 外壳与侧栏样式依据 docs/ui-reference/01-app-shell.md 与 docs/ui-reference/02-sidebar.md 复刻：
//   - 标题栏：CoFellow 原生高清图标 + 导航箭头 + 侧栏开关（移除更新胶囊）；
//   - 侧栏 264px 规范；
//   - 主导航三项：新建任务 (Ctrl+N)、自动化、插件市场；
//   - 任务列表分类：【项目】与【任务】两大可折叠分区；
//   - 任务项：相对时间、置顶标记、右键菜单（置顶/复制ID/删除）与“显示更多”；
//   - 底部状态栏。

// sidebarTaskPreviewLimit 侧栏任务列表默认展示条数（项目节点下与「任务」区共用）。
// 超出部分通过「显示更多」展开，对齐原版 ProjectTaskRows 的 pageSize=5。
const sidebarTaskPreviewLimit = 5

// formatRelativeTime 格式化相对时间，精确对齐侧栏显示（如 22分、23分、11小时、昨天、2天前）
func formatRelativeTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return locales.ShellJustNow()
	}
	if d < time.Hour {
		return locales.ShellMinutesShort(int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return locales.ShellHoursShort(int(d.Hours()))
	}
	if d < 48*time.Hour {
		return locales.ShellYesterday()
	}
	days := int(d.Hours() / 24)
	if days < 30 {
		return locales.ShellDaysAgo(days)
	}
	return t.Format("01-02")
}

// topBar 单行通栏顶栏（48px），无边框窗口下由它承担系统标题栏的全部职责。
//
// 布局（对齐 ZCode / 图二）：
//
//	┌ [应用图标][←][→][侧栏开关] │ 会话标题 / ID（拖拽区） │ [变更][计划][视图] [▤][▤][◫] │ [—][▢][✕] ┐
//
// 左侧段与会话列左边界对齐（宽度=侧栏宽度），右侧段是三个面板开关
// （线程详情 / 底部终端抽屉 / 右侧面板）与自绘窗口控制按钮。
// 整行 DragWindow：除按钮外任意空白处都可拖动窗口，双击切换最大化。
func (app *ChatApp) topBar(c *ui.Context, title, sessionID string) {
	tk := themeutil.Of(c)

	ui.Row(c).Height(HeaderHeight).Shrink(0).AlignItems(ui.Stretch).DragWindow().
		Background(tk.BgContainer).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
		Children(func() {
			app.topBarBrand(c)
			app.topBarTitle(c, title, sessionID)
			app.topBarActions(c)
		})
}

// topBarBrand 顶栏左段：应用图标 + 前进后退 + 侧栏开关，宽度与侧栏对齐。
func (app *ChatApp) topBarBrand(c *ui.Context) {
	tk := themeutil.Of(c)

	brand := ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 10, 0, 10)
	if width := app.sidebarWidth(c); width > 0 {
		// 与下方侧栏同宽并共享右边框，视觉上连成一栏；拖拽改宽时同步跟随。
		brand.Width(width).BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary)
	}
	brand.Children(func() {
		if icon := assets.AppIconBitmap(); icon != nil {
			ui.Image(c, icon).Size(22, 22).Radius(5)
		}

		back := action.ActionIcon(c, lucide.ArrowLeft(), action.ActionIconProps{
			Size: theme.Small, Title: "Back",
		})
		back.Disabled(!app.canGoBack())
		if back.Clicked() {
			app.goBack()
		}
		forward := action.ActionIcon(c, lucide.ArrowRight(), action.ActionIconProps{
			Size: theme.Small, Title: "Forward",
		})
		forward.Disabled(!app.canGoForward())
		if forward.Clicked() {
			app.goForward()
		}

		app.sidebarToggle(c)
	})
}

// topBarModelChipMaxWidth 顶栏模型胶囊的最大宽度（DIP）。
// 窄窗口下动作区能占掉一半以上，160 既放得下常见模型 ID，
// 又不至于把会话标题压到只剩几个字；超出部分省略，悬停可看全名。
const topBarModelChipMaxWidth float32 = 160

// topBarSessionIDMaxWidth 顶栏 sessionID 的最大宽度（DIP）：单行省略，
// 避免长 ID 在窄窗口里折行。
const topBarSessionIDMaxWidth float32 = 260

// topBarTitle 顶栏中段：会话标题与元信息（sessionID + 模型），同时充当窗口拖拽区。
// 插件市场（ActiveTab==3）自带大标题与动作栏，这里只保留拖拽区，避免标题重复。
//
// 标题独占第一行，模型胶囊和 sessionID 一起放第二行：两者都是元信息，
// 挤在标题行里会互相抢宽度——长标题 + 长模型名时模型名只能折行。
func (app *ChatApp) topBarTitle(c *ui.Context, title, sessionID string) {
	tk := themeutil.Of(c)
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Justify(ui.Center).Gap(2).
		Padding(0, 12, 0, 12).Children(func() {
		if app.ActiveTab == 2 || app.ActiveTab == 3 {
			return
		}
		display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})

		modelLabel := app.CurrentModelLabel
		if modelLabel == "" {
			modelLabel = app.CurrentModel
		}
		if sessionID == "" && modelLabel == "" {
			return
		}
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if sessionID != "" {
				// 单行截断：窗口窄时 ID 也不许折行撑破 48px 标题栏。
				display.Text(c, sessionID, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
				}).MaxWidth(topBarSessionIDMaxWidth)
			}
			if modelLabel != "" {
				// 模型名（如 deepseek-v4.1-flash）必须单行 + 宽度上限，
				// 超出省略；悬停看全名。
				chip := ui.Row(c).Height(18).Shrink(0).Padding(0, 6).Radius(9).
					Background(tk.FillTertiary).AlignItems(ui.Center).Gap(4)
				chip.Children(func() {
					display.Text(c, modelLabel, display.TextProps{
						Type:     display.TextSecondary,
						FontSize: FontCaption,
						Rows:     1,
					}).MaxWidth(topBarModelChipMaxWidth)
				})
				overlay.Tooltip(c, chip, modelLabel, overlay.TooltipProps{Placement: overlay.Bottom})
			}
		})
	})
}

// topBarActions 顶栏右段：变更/计划胶囊、视图切换、三个面板开关、窗口控制按钮。
func (app *ChatApp) topBarActions(c *ui.Context) {
	tk := themeutil.Of(c)
	changesCount := app.GetChangesCount()

	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 8, 0, 8).Children(func() {
		// 1. 代码变更胶囊：有修改文件时高亮显示，点击直接在右侧面板展开 Review 审查
		if changesCount > 0 {
			changeBadge := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(13).
				Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
				Cursor(ui.CursorPointer).Label("Open changed files")
			changeBadge.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
					display.Icon(c, lucide.GitCompare(), display.IconProps{Size: 12}).TextColor(tk.Primary)
					display.Text(c, locales.ShellChanges(changesCount), display.TextProps{FontSize: FontCaption, Strong: true})
				})
			})
			if changeBadge.Clicked() {
				app.OpenChangesTab()
			}
		}

		// 2. 计划入口：只有确实产出了方案时才出现。
		// 计划模式本身已经由会话顶部的横幅提示；没有方案内容时再放一个「计划」胶囊只会让人困惑。
		if ctrl := app.currentPlanCtrlLocked(); ctrl != nil && ctrl.IsInPlanMode() {
			if planText, _, status := ctrl.GetPlan(); planText != "" {
				planBtn := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(13).
					Background(tk.FillSecondary).Border(1, tk.Warning).
					Cursor(ui.CursorPointer).Label("Open active plan")
				planBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
						display.Icon(c, lucide.ListTodo(), display.IconProps{Size: 12}).TextColor(tk.Warning)
						display.Text(c, locales.ShellViewPlan(), display.TextProps{FontSize: FontCaption, Strong: true})
					})
				})
				if planBtn.Clicked() {
					app.OpenPlanTab(planText, string(status))
				}
			}
		}

		// 3. 视图切换 Segmented。
		// 插件市场（ActiveTab==2）与知识库（ActiveTab==3）自带页面级 Header 与动作栏，
		// 这里不再重复提供 Chat/Files/Automations 切换，避免顶栏出现两套并列导航。
		//
		// 该控件只有 0..1 两段，若把 &app.ActiveTab 直接交给它，Segmented 会把 2/3
		// 夹回 1，打开对应页面后一帧就被切回自动化页，因此用局部值接点击。
		// 「文件与变更」已并入文件变更胶囊与侧栏 Review，不再占一个 Tab。
		if app.ActiveTab != 2 && app.ActiveTab != 3 {
			segment := app.ActiveTab
			if segment < 0 || segment > 1 {
				segment = 0
			}
			before := segment
			action.Segmented(c, &segment,
				[]string{locales.ShellTabChat(), locales.ShellTabAutomations()},
				action.SegmentedProps{Size: theme.Small},
			)
			if segment != before {
				app.ActiveTab = segment
			}
		}

		// 4. 面板开关（对齐图二右侧两按钮）：任务详情已改为 composer 上方
		// 常驻状态胶囊行（见 composer_status.go），不再占用顶栏按钮。
		app.terminalToggle(c)
		app.sidePaneToggle(c)

		// 5. 分隔线 + 自绘窗口控制（无边框窗口从此不再依赖系统标题栏）
		ui.Box(c).Width(1).Height(18).Shrink(0).Margin(0, 4, 0, 4).Background(tk.BorderSecondary)
		app.windowControls(c)
	})
}

// sidebarToggle 侧栏开关：图标随展开态切换，点击写回 ChatApp 状态。
func (app *ChatApp) sidebarToggle(c *ui.Context) {
	icon := lucide.PanelLeftClose()
	if !app.SidebarOpen {
		icon = lucide.PanelLeftOpen()
	}
	if action.ActionIcon(c, icon, action.ActionIconProps{
		Size: theme.Small, Title: "Toggle sidebar", Active: !app.SidebarOpen,
	}).Clicked() {
		app.SidebarOpen = !app.SidebarOpen
	}
}

// CurrentTodos 获取当前会话最新的待办事项列表（倒序查找最新一条 TodoWrite 工具调用）。
func (app *ChatApp) CurrentTodos() []TodoItemParsed {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.currentTodosLocked()
}

func (app *ChatApp) currentTodosLocked() []TodoItemParsed {
	for i := len(app.Messages) - 1; i >= 0; i-- {
		msg := app.Messages[i]
		if msg == nil {
			continue
		}
		// 优先从时序化的 Parts 中反向查找
		for j := len(msg.Parts) - 1; j >= 0; j-- {
			part := msg.Parts[j]
			if part.Kind == PartTool && part.Tool != nil {
				if isTodoToolName(part.Tool.ToolName) {
					todos := parseTodoInput(part.Tool.Input)
					if len(todos) == 0 {
						todos = parseTodoInput(part.Tool.Output)
					}
					if len(todos) > 0 {
						return todos
					}
				}
			}
		}
		// 兼容直接存在 Tools 切片中的旧数据或手工测试构造
		for j := len(msg.Tools) - 1; j >= 0; j-- {
			t := msg.Tools[j]
			if t != nil {
				if isTodoToolName(t.ToolName) {
					todos := parseTodoInput(t.Input)
					if len(todos) == 0 {
						todos = parseTodoInput(t.Output)
					}
					if len(todos) > 0 {
						return todos
					}
				}
			}
		}
	}
	return nil
}

// detailsTodoSection 渲染详情浮层里的待办任务区块（对齐原版 ConversationStatusPanel 的「待办」分区）。
// 实时呈现当前会话由 TodoWrite 生成的已完成与未完成任务列表及进度。
func (app *ChatApp) detailsTodoSection(c *ui.Context, tk *theme.Tokens) {
	todos := app.currentTodosLocked()
	if len(todos) == 0 {
		return
	}

	var completedCount int
	for _, it := range todos {
		if it.Status == "completed" {
			completedCount++
		}
	}
	totalCount := len(todos)
	allCompleted := totalCount > 0 && completedCount >= totalCount

	ui.Box(c).Height(1).Margin(4, 0).AlignSelf(ui.Stretch).Background(tk.BorderSecondary)

	// 分区标题行：图标 + locales.ShellTodoTitle() + 完成比 "X/Y"
	ui.Row(c).Padding(6, 8).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Icon(c, lucide.ListTodo(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ShellTodoTitle(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		ui.Spacer(c)
		ratio := display.Text(c, fmt.Sprintf("%d/%d", completedCount, totalCount), display.TextProps{
			FontSize: FontCaption,
			Strong:   true,
		})
		if allCompleted {
			ratio.TextColor(tk.Success)
		} else {
			ratio.TextColor(tk.TextSecondary)
		}
	})

	// 任务项滚动列表（限制最大高度，防止长列表撑爆弹层）
	ui.Scroll(c).Vertical().MaxHeight(220).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, it := range todos {
				item := it
				isDone := item.Status == "completed"
				isInProgress := item.Status == "in_progress" || item.Status == "inProgress"

				row := ui.Row(c).Padding(4, 8).MinHeight(26).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Start).Gap(8).AlignSelf(ui.Stretch)
				if row.Hovered() {
					row.Background(tk.FillTertiary)
				}
				row.Children(func() {
					if isDone {
						display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.Success)
					} else if isInProgress {
						display.Icon(c, lucide.ArrowRight(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.Primary)
					} else {
						display.Icon(c, lucide.Circle(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.TextTertiary)
					}

					txt := display.Text(c, item.Content, display.TextProps{
						FontSize: FontSmall,
						Rows:     2,
						Strong:   isInProgress,
					})
					if isDone {
						txt.TextColor(tk.TextTertiary)
					} else {
						txt.TextColor(tk.Text)
					}
				})
			}
		})
	})
}

// detailsGitSection 渲染详情浮层里的 Git 工具区块。
// 数据全部来自只读的本地 Git 解析（gitinfo.go），不依赖 git 可执行文件；
// 分支切换仍走 switchWorkspaceBranch（会真正改动工作树）。
func (app *ChatApp) detailsGitSection(c *ui.Context, tk *theme.Tokens, workspacePath string) {
	branch := workspaceRepoBranch(workspacePath)
	if branch == "" {
		// 非 Git 仓库时不画空壳区块：没有分支就没有可展示的 Git 事实。
		return
	}

	ui.Box(c).Height(1).Margin(4, 0).AlignSelf(ui.Stretch).Background(tk.BorderSecondary)

	ui.Row(c).Padding(6, 8).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Text(c, locales.ShellGitTools(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
	})

	// 更改行：点击直接用右侧面板打开 Review。
	add, del, files := workspaceDiffStats(workspacePath)
	changesRow := ui.Row(c).Padding(6, 8).MinHeight(32).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(10).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
	if changesRow.Hovered() {
		changesRow.Background(tk.FillTertiary)
	}
	changesRow.Children(func() {
		display.Icon(c, lucide.FileDiff(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ShellGitChanges(), display.TextProps{FontSize: FontBody})
		ui.Spacer(c)
		if add > 0 || del > 0 {
			display.Text(c, fmt.Sprintf("+%d", add), display.TextProps{FontSize: FontCaption, Strong: true}).
				TextColor(tk.Success)
			display.Text(c, fmt.Sprintf("-%d", del), display.TextProps{FontSize: FontCaption, Strong: true}).
				TextColor(tk.Error)
		} else {
			display.Text(c, locales.ShellGitFiles(files), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
	})
	if changesRow.Clicked() {
		app.OpenChangesTab()
		app.closeStatusCapsules()
	}

	// 图谱行：打开该工作区的 Git 提交图谱（与原版详情区入口一致）。
	graphRow := ui.Row(c).Padding(6, 8).MinHeight(32).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(10).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
	if graphRow.Hovered() {
		graphRow.Background(tk.FillTertiary)
	}
	graphRow.Children(func() {
		display.Icon(c, lucide.GitGraph(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ShellGitGraph(), display.TextProps{FontSize: FontBody})
		ui.Spacer(c)
		display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
	})
	if graphRow.Clicked() {
		app.OpenGitGraphForPath(workspacePath)
		app.closeStatusCapsules()
	}

	// 分支行：悬停时列出本地分支，点击切分支。
	branchRow := ui.Row(c).Padding(6, 8).MinHeight(32).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(10).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
	if branchRow.Hovered() {
		branchRow.Background(tk.FillTertiary)
	}
	branchRow.Children(func() {
		display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, branch, display.TextProps{FontSize: FontBody, Rows: 1})
		ui.Spacer(c)
		display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
	})
	if branchRow.Clicked() {
		app.BranchTargetPath = workspacePath
		app.BranchMenuOpen = !app.BranchMenuOpen
	}
	// 分支子菜单：与 composer 分支 chip 共用同一份只读分支列表与切换实现。
	ui.PopoverBase(c, branchRow, &app.BranchMenuOpen, func(sub ui.Element) {
		sub.AttachTo(branchRow, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(6, 0, 0, 0).
			Width(260).Padding(4).Gap(2).Radius(tk.BorderRadius).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		tk.Elevate(sub, theme.BoxShadowSecondary)
		sub.Children(func() {
			if time.Since(app.BranchChoicesAt) > time.Second {
				app.RefreshBranches()
			}
			display.Text(c, locales.ShellSwitchBranch(), display.TextProps{FontSize: FontSmall, Strong: true})
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 0)
			if len(app.BranchChoices) == 0 {
				ui.Row(c).Padding(6, 8).Children(func() {
					display.Text(c, locales.ShellNoLocalBranches(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})
				return
			}
			// 同 composer 分支菜单：面板高度会被窗口剩余空间裁短，列表必须
			// 放进可收缩的滚动容器，否则分支一多就溢出面板背景。
			ui.Scroll(c).Vertical().FillWidth().MaxHeight(branchMenuMaxHeight).
				Shrink(1).Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, b := range app.BranchChoices {
						name := b
						isCurrent := name == branch
						row := ui.ButtonBase(c).FillWidth().Padding(6, 8).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
						if row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall})
								display.Text(c, name, display.TextProps{FontSize: FontSmall, Strong: isCurrent})
								ui.Spacer(c)
								if isCurrent {
									display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
								}
							})
						}).Clicked() {
							app.BranchTargetPath = workspacePath
							app.SwitchBranch(name)
						}
					}
				})
			})
		})
	})

	// 提交/推送行：当前只读把工作区路径与分支交给终端，由用户在终端执行 git 命令。
	commitRow := ui.Row(c).Padding(6, 8).MinHeight(32).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(10).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
	if commitRow.Hovered() {
		commitRow.Background(tk.FillTertiary)
	}
	commitRow.Children(func() {
		display.Icon(c, lucide.GitCommitVertical(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ShellCommitOrPush(), display.TextProps{FontSize: FontBody})
	})
	if commitRow.Clicked() {
		app.StatusMessage = locales.ShellCommitPushHint()
		app.closeStatusCapsules()
	}
}

// terminalToggle 面板开关二：底部终端抽屉（图四 Toggle terminal drawer）。
func (app *ChatApp) terminalToggle(c *ui.Context) {
	icon := lucide.PanelBottomOpen()
	if app.TerminalDrawerOpen {
		icon = lucide.PanelBottomClose()
	}
	btn, fg := iconButtonLook(c, iconButtonProps{
		Label: "Toggle terminal drawer", Size: iconBtnLarge, Toggle: true, Active: app.TerminalDrawerOpen,
	})
	iconButtonWithIcon(c, btn, icon, iconBtnLarge, fg)
	// 顶栏按钮只有图标，必须靠 tooltip 说明作用；快捷键与原版 toggleTerminal 一致。
	overlay.Tooltip(c, btn, locales.ShellToggleTerminal(), overlay.TooltipProps{Placement: overlay.Bottom, Hotkey: "mod+j"})
	if btn.Clicked() {
		// 首次展开时若还没有会话，自动起一个真实 shell。
		app.ToggleTerminalDrawer()
	}
}

// sidePaneToggle 面板开关三：右侧面板（图五 Toggle side pane）。
func (app *ChatApp) sidePaneToggle(c *ui.Context) {
	icon := lucide.PanelRightClose()
	if !app.SidePaneOpen {
		icon = lucide.PanelRightOpen()
	}
	btn, fg := iconButtonLook(c, iconButtonProps{
		Label: "Toggle side pane", Size: iconBtnLarge, Toggle: true, Active: app.SidePaneOpen,
	})
	iconButtonWithIcon(c, btn, icon, iconBtnLarge, fg)
	overlay.Tooltip(c, btn, locales.ShellToggleSidePane(), overlay.TooltipProps{Placement: overlay.Bottom, Hotkey: "mod+alt+b"})
	if btn.Clicked() {
		app.ToggleSidePane()
	}
}

// windowControls 自绘窗口控制：最小化 / 最大化切换 / 关闭，替代系统标题栏按钮。
func (app *ChatApp) windowControls(c *ui.Context) {
	tk := themeutil.Of(c)

	button := func(title string, icon *ui.SVG, danger bool) bool {
		btn := ui.ButtonBase(c).Size(28, 26).Radius(tk.BorderRadiusSM).
			AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label(title)
		switch {
		case btn.Pressed() && danger:
			btn.Background(tk.ErrorBg)
		case btn.Hovered() && danger:
			btn.Background(tk.ErrorBgHover)
		case btn.Hovered():
			btn.Background(tk.FillTertiary)
		}
		iconColor := tk.Text
		if danger && btn.Hovered() {
			iconColor = tk.Error
		}
		btn.Children(func() {
			display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(iconColor)
		})
		// 窗口控制只有图标；Label 只给无障碍名称，不会产生视觉提示，需另加 tooltip。
		overlay.Tooltip(c, btn, windowControlLabel(title), overlay.TooltipProps{Placement: overlay.Bottom})
		return btn.Clicked()
	}

	if button("Minimize window", lucide.Minus(), false) && app.OnMinimize != nil {
		app.OnMinimize()
	}
	if button("Maximize window", lucide.Square(), false) && app.OnMaximize != nil {
		app.OnMaximize()
	}
	if button("Close window", lucide.X(), true) && app.OnClose != nil {
		app.OnClose()
	}
}

// windowControlLabel 把窗口控制的内部标签映射为悬停提示文案。
// 内部标签同时是无障碍名称与测试入口，保持英文不变；提示面向中文界面。
func windowControlLabel(title string) string {
	switch title {
	case "Minimize window":
		return locales.ShellMinimize()
	case "Maximize window":
		return locales.ShellMaximize()
	case "Close window":
		return locales.ShellClose()
	}
	return title
}

// currentProject 返回当前视图所属的项目名与工作区路径。
//
// 草稿态（尚未提交、会话还没有落盘）必须优先看 DraftProjectID：用户从项目里
// 新建任务时，输入框还没提交就已经属于该项目，此时 CurrentSession 仍为空。
// 旧实现只看 CurrentSession，导致项目下新建任务时详情浮层显示「独立任务」，
// 提交后才突然变成项目名（见用户反馈）。
// 独立任务（项目归属为空）不拿工作区目录名冒充项目名，统一显示「独立任务」；
// 路径仍返回真实工作区，供「在文件管理器中打开」等操作使用。
func (app *ChatApp) currentProject() (name, path string) {
	if app.Draft && strings.TrimSpace(app.DraftProjectID) != "" {
		path = app.DraftWorkspacePath
		if path == "" || path == "." {
			path = config.DefaultWorkspaceDir()
		}
		if p := app.GetProject(app.DraftProjectID); p != nil {
			return p.Name, path
		}
		if app.DraftProjectName != "" {
			return app.DraftProjectName, path
		}
		return app.DraftProjectID, path
	}
	if app.Draft && strings.TrimSpace(app.DraftProjectName) == "" {
		// 草稿态且没有项目归属：独立任务，但工作区路径仍是本次草稿的。
		path = app.DraftWorkspacePath
		if path == "" || path == "." {
			path = config.DefaultWorkspaceDir()
		}
		return locales.ShellStandaloneTask(), path
	}

	name, path = locales.ShellStandaloneTask(), config.DefaultWorkspaceDir()
	if app.CurrentSession == nil {
		return
	}
	path = app.CurrentSession.WorkspacePath
	if path == "" || path == "." {
		path = config.DefaultWorkspaceDir()
	}
	if app.CurrentSession.ProjectID == "" {
		return
	}
	if p := app.GetProject(app.CurrentSession.ProjectID); p != nil {
		return p.Name, path
	}
	name = app.CurrentSession.ProjectID
	return
}

// sidebar 左侧侧栏容器：宽度由 ChatApp 决定，收起时不渲染。
// 右缘叠加 4px 拖拽把手（见 sidebar_resize.go），宽度与顶栏品牌区、消息列换算同源。
func (app *ChatApp) sidebar(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	width := app.sidebarWidth(c)
	if width <= 0 {
		return
	}
	tk := themeutil.Of(c)
	ui.Column(c).Width(width).Shrink(0).FillHeight().Clip().
		Background(tk.BgContainer).BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		app.sidebarBody(c, sessions, currentID)
		app.sidebarResizeHandle(c)
	})
}

// sidebarBody 侧栏完整结构：
// 1. 主导航：新建任务 (Ctrl+N) / 自动化 / 插件市场
// 2. 任务列表头：任务列表 + 搜索按钮
// 3. 两大分类：【项目】与【任务】可折叠分区
// 4. 底部区：引擎状态与设置入口
func (app *ChatApp) sidebarBody(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	tk := themeutil.Of(c)

	// 1. 主导航三项：新建任务 (Ctrl+N)、自动化、插件市场
	ui.Column(c).Padding(8, 12, 6, 12).Gap(2).Shrink(0).Children(func() {
		// ➕ 新建任务
		navBtn := layout.Block(c, layout.BlockProps{Variant: layout.BlockBorderless, Clickable: true}).
			Label("+ New Task") // 保持测试兼容契约
		if navBtn.Children(func() {
			row := ui.Row(c).Height(32).Padding(0, 8).Radius(tk.BorderRadiusSM).Gap(8).AlignItems(ui.Center)
			if row.Hovered() {
				row.Background(tk.FillTertiary)
			}
			row.Children(func() {
				display.Icon(c, lucide.MessageCirclePlus(), display.IconProps{Size: display.IconSmall})
				display.Text(c, locales.ShellNewTask(), display.TextProps{FontSize: FontBody})
				ui.Spacer(c)
				display.Text(c, "Ctrl+N", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})
		}).Clicked() {
			app.NewTask()
		}

		// 🕘 自动化
		if layout.Block(c, layout.BlockProps{Variant: layout.BlockBorderless, Clickable: true}).
			Label("Automations").Children(func() {
			row := ui.Row(c).Height(32).Padding(0, 8).Radius(tk.BorderRadiusSM).Gap(8).AlignItems(ui.Center)
			if app.ActiveTab == 1 {
				row.Background(tk.FillSecondary)
			} else if row.Hovered() {
				row.Background(tk.FillTertiary)
			}
			row.Children(func() {
				display.Icon(c, lucide.Clock(), display.IconProps{Size: display.IconSmall})
				display.Text(c, locales.ShellAutomations(), display.TextProps{FontSize: FontBody, Strong: app.ActiveTab == 1})
			})
		}).Clicked() {
			app.ActiveTab = 1
		}

		// 🧩 插件市场
		pluginBtn := layout.Block(c, layout.BlockProps{Variant: layout.BlockBorderless, Clickable: true}).
			Label("Plugins")
		if pluginBtn.Children(func() {
			row := ui.Row(c).Height(32).Padding(0, 8).Radius(tk.BorderRadiusSM).Gap(8).AlignItems(ui.Center)
			if app.ActiveTab == 2 {
				row.Background(tk.FillSecondary)
			} else if row.Hovered() {
				row.Background(tk.FillTertiary)
			}
			row.Children(func() {
				display.Icon(c, lucide.Blocks(), display.IconProps{Size: display.IconSmall})
				display.Text(c, locales.ShellPluginMarket(), display.TextProps{FontSize: FontBody, Strong: app.ActiveTab == 2})
			})
		}).Clicked() {
			app.OpenPluginStore()
		}

		// 📚 知识库
		if layout.Block(c, layout.BlockProps{Variant: layout.BlockBorderless, Clickable: true}).
			Label("Knowledge").Children(func() {
			row := ui.Row(c).Height(32).Padding(0, 8).Radius(tk.BorderRadiusSM).Gap(8).AlignItems(ui.Center)
			if app.ActiveTab == 3 {
				row.Background(tk.FillSecondary)
			} else if row.Hovered() {
				row.Background(tk.FillTertiary)
			}
			row.Children(func() {
				display.Icon(c, lucide.Library(), display.IconProps{Size: display.IconSmall})
				display.Text(c, locales.ShellKnowledge(), display.TextProps{FontSize: FontBody, Strong: app.ActiveTab == 3})
			})
		}).Clicked() {
			app.OpenKnowledgePage()
		}
	})

	// 2. 任务列表标题 + 搜索与筛选入口（行为见 sidebar_search.go）
	ui.Row(c).Padding(10, 12, 6, 12).Shrink(0).BorderWidth(1, 0, 0, 0).
		BorderColor(tk.BorderSecondary).AlignItems(ui.Center).Children(func() {
		display.Text(c, locales.ShellTaskList(), display.TextProps{FontSize: FontBody, Strong: true})
		ui.Spacer(c)
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			app.sidebarSearchToggle(c)
			app.sidebarFilterToggle(c)
		})
	})

	// 3. 滚动区域：按当前视图渲染（按项目 / 按分组 / 最近更新 / 按未读）
	ui.Column(c).Grow(1).Basis(0).Padding(0, 8, 4, 8).Children(func() {
		scroll := ui.Scroll(c).Vertical().Fill()
		scroll.Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				app.renderBuddySection(c, sessions, currentID)
				app.sidebarRenderTaskViews(c, sessions, currentID)
			})
		})
	})

	// 4. 底部状态与设置
	ui.Row(c).Padding(8, 12).Shrink(0).BorderWidth(1, 0, 0, 0).
		BorderColor(tk.BorderSecondary).AlignItems(ui.Center).Children(func() {
		// 绿色在线指示小圆点
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(ui.RGB(34, 197, 94))
			display.Text(c, config.AppName+" v"+config.AppVersion, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
		ui.Spacer(c)
		// 手机远控图标与设置齿轮并排：两者都是「本机能力」入口，
		// 放在同一行符合原版 ZCode 的信息架构（先看远控状态，再进设置）。
		app.renderSidebarRemoteIcon(c, tk)
		if action.ActionIcon(c, lucide.Settings(), action.ActionIconProps{
			Size:  theme.Small,
			Title: locales.ShellAppSettings(),
		}).Clicked() {
			app.OpenSettings(SettingsSectionGeneral)
		}
	})
}

// renderProjectsSection 渲染「项目」分类
func (app *ChatApp) renderProjectsSection(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	tk := themeutil.Of(c)

	// 折叠/展开头部
	head := ui.Row(c).FillWidth().Height(26).Padding(0, 6).Radius(4).
		AlignItems(ui.Center).Gap(4)
	hovered := head.Hovered()
	if hovered {
		head.Background(tk.FillTertiary)
	}
	head.Children(func() {
		chevron := lucide.ChevronRight()
		if app.ProjectsExpanded {
			chevron = lucide.ChevronDown()
		}
		headClick := ui.Row(c).AlignItems(ui.Center).Gap(4).Cursor(ui.CursorPointer)
		if headClick.Children(func() {
			display.Text(c, locales.ShellProjects(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody, Strong: true})
			display.Icon(c, chevron, display.IconProps{Size: display.IconSmall})
		}).Clicked() {
			app.SetProjectsExpanded(!app.ProjectsExpanded)
		}

		ui.Spacer(c)

		// 快捷操作只在悬停时出现：折叠/展开全部项目（同一按钮切换）与 新建项目 (+)。
		if !hovered {
			return
		}
		// 原版 Fold 按钮是「有展开项就全收起，全收起再点就全展开」，图标随之切换。
		anyExpanded := app.AnyProjectExpanded()
		foldIcon := lucide.ChevronsDownUp()
		foldTitle := locales.ShellCollapseAllProjects()
		if !anyExpanded {
			foldIcon = lucide.ChevronsUpDown()
			foldTitle = locales.ShellExpandAllProjects()
		}
		if action.ActionIcon(c, foldIcon, action.ActionIconProps{
			Size:  theme.Small,
			Title: foldTitle,
		}).Clicked() {
			app.ToggleAllProjects()
		}
		if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
			Size:  theme.Small,
			Title: locales.ShellNewProject(),
		}).Clicked() {
			app.OpenCreateProject()
		}
	})

	if app.ProjectsExpanded {
		ui.Column(c).FillWidth().Padding(2, 0, 4, 0).Gap(2).Children(func() {
			app.renderProjectTree(c, sessions, currentID)
		})
	}
}

// projectsWithOrphansLocked 返回侧栏要渲染的项目列表：清单里的项目 + 会话里出现但清单缺失的「孤儿项目」。
//
// 孤儿项目按会话的 workspacePath 推断路径与名称，只用于本次渲染，不写回 projects.json——
// 渲染路径不应有持久化副作用；用户确认后可以再显式「新建项目」把它固化。
//
// 伙伴的 Home 区项目（proj_<buddyID>，路径在 ~/.cofellow/buddies/ 下）一律不出现：
// 那是伙伴自己的家目录，不是用户的项目。伙伴已经由上方「伙伴」区承载入口，
// 同一条会话再作为一个项目列出来会让侧栏出现一坨没有意义的「小O」。
func (app *ChatApp) projectsWithOrphansLocked(sessionProjects map[string][]session.SessionMeta) []*ProjectItem {
	app.mu.Lock()
	known := append([]*ProjectItem(nil), app.Projects...)
	app.mu.Unlock()

	visible := known[:0:0]
	for _, p := range known {
		if p == nil || app.isAssistantProject(p) {
			continue
		}
		visible = append(visible, p)
	}
	known = visible

	seen := make(map[string]bool, len(known))
	for _, p := range known {
		seen[p.ID] = true
	}

	var orphans []*ProjectItem
	ids := make([]string, 0, len(sessionProjects))
	for id := range sessionProjects {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	// map 迭代无序，排序保证每次渲染顺序稳定（否则侧栏会跳）。
	sort.Strings(ids)

	for _, id := range ids {
		metas := sessionProjects[id]
		path := ""
		if len(metas) > 0 {
			path = metas[0].WorkspacePath
		}
		// 伙伴 Home 区同样不生成孤儿项目：伙伴会话的 projectID 是 proj_<id>，
		// 清单里被过滤掉之后会从这里重新冒出来。
		if buddy.IsHomeWorkspace(path) {
			continue
		}
		orphans = append(orphans, &ProjectItem{ID: id, Name: id, Path: path})
	}
	list := append(known, orphans...)
	// 置顶区在列表顶部，组内保持项目自己的基础顺序（内存顺序）。
	// LoadProjects 已按 sort_order 还原基础顺序；这里再排一次是为了让右键「置顶」
	// 在当前这一帧就改变位置，而不是等重启后从数据库读回新顺序。
	sort.SliceStable(list, func(i, j int) bool { return list[i].Pinned && !list[j].Pinned })
	return list
}

// renderTasksSection 渲染「任务」分类
func (app *ChatApp) renderTasksSection(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	tk := themeutil.Of(c)

	// 折叠/展开头部
	head := ui.Row(c).FillWidth().Height(26).Padding(0, 6).Radius(4).
		AlignItems(ui.Center).Gap(4)
	hovered := head.Hovered()
	if hovered {
		head.Background(tk.FillTertiary)
	}
	head.Children(func() {
		chevron := lucide.ChevronRight()
		if app.TasksExpanded {
			chevron = lucide.ChevronDown()
		}
		headClick := ui.Row(c).AlignItems(ui.Center).Gap(4).Cursor(ui.CursorPointer)
		if headClick.Children(func() {
			display.Text(c, locales.ShellTasks(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody, Strong: true})
			display.Icon(c, chevron, display.IconProps{Size: display.IconSmall})
		}).Clicked() {
			app.SetTasksExpanded(!app.TasksExpanded)
		}

		ui.Spacer(c)

		// 新建任务只在悬停时出现，避免常驻的 + 图标干扰阅读。
		if !hovered {
			return
		}
		if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
			Size:  theme.Small,
			Title: locales.ShellNewTask(),
		}).Clicked() {
			app.NewTask()
			if !app.TasksExpanded {
				app.SetTasksExpanded(true)
			}
		}
	})

	if !app.TasksExpanded {
		return
	}

	// 任务项列表展示：只显示未归入任何项目的独立任务（ProjectID 为空）。
	// 原版侧栏「项目区」与「任务区」互斥：项目内会话只在项目下出现，
	// 未归类会话（project_id IS NULL）才进入任务区。
	//
	// 过滤结果来自侧栏派生模型（见 sidebar_model.go）：同一份会话切片只算一次。
	// 模型切片共享只读，下面只用 [:limit] 切片，不得原地修改。
	standalone := app.sidebarModelFor(sessions, SidebarViewProjects).standalone

	// 缩进对齐：独立任务行与上方项目下的子会话保持一致的 12px 左侧缩进，
	// 避免视觉顶格突兀，统一侧栏条目的垂直对齐线。
	ui.Column(c).FillWidth().Padding(2, 0, 4, 12).Gap(2).Children(func() {
		if len(standalone) == 0 {
			ui.Row(c).Padding(4, 8).Children(func() {
				display.Text(c, locales.ShellNoStandaloneTasks(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})
			return
		}

		limit := sidebarTaskPreviewLimit
		displaySessions := standalone
		if len(standalone) > limit && !app.ShowMoreTasks {
			displaySessions = standalone[:limit]
		}

		for _, meta := range displaySessions {
			app.renderTaskItemRow(c, meta, currentID == meta.ID, tk)
		}

		// “显示更多”或“收起”
		if len(standalone) > limit {
			moreRow := ui.Row(c).FillWidth().Height(26).Padding(0, 8).Radius(tk.BorderRadiusSM).
				AlignItems(ui.Center)
			moreRow.Children(func() {
				label := locales.ShellShowMore()
				if app.ShowMoreTasks {
					label = locales.ShellShowLess()
				}
				display.Text(c, label, display.TextProps{
					Type:     display.TextSecondary,
					FontSize: FontSmall,
				})
			})
			if moreRow.Clicked() {
				app.ShowMoreTasks = !app.ShowMoreTasks
			}
		}
	})
}

// workspacePathForSession 返回任务所属的**执行目录**（工具、终端、Git 面板的基准）。
//
// 规则（对齐「worktree 只是会话 cwd」模型）：
//   - worktree 任务：会话的 WorkspacePath 就是 worktree 里的 cwd，必须原样使用；
//     不能用项目路径覆盖，否则工具会去改主 checkout；
//   - 普通任务归属项目时，使用项目创建时绑定的物理路径（Project.Path）；
//   - 独立任务使用会话自身记录的工作区路径；
//   - 仅当会话没有记录路径（"." 或空）时，才回退到默认工作区。
//
// 注意：项目身份/记忆库不走这个函数，见 projectPathForSession。
func (app *ChatApp) workspacePathForSession(s session.SessionMeta) string {
	if root := strings.TrimSpace(s.WorktreeRoot); root != "" {
		if cwd := strings.TrimSpace(s.WorkspacePath); cwd != "" && cwd != "." {
			return cwd
		}
		// 理论上不会发生（建会话时两者一起写）；回退到 worktree 根而不是项目目录，
		// 避免让工具去改主 checkout。
		return root
	}
	if p := strings.TrimSpace(s.WorkspacePath); p != "" && p != "." {
		return p
	}
	if s.ProjectID != "" {
		if proj := app.GetProject(s.ProjectID); proj != nil && strings.TrimSpace(proj.Path) != "" {
			return proj.Path
		}
	}
	return config.DefaultWorkspaceDir()
}

// projectPathForSession 返回任务的**项目主目录**（记忆库、项目设置与权限的归属）。
//
// worktree 任务与普通任务的区别正在这里：执行目录可能是 worktree，
// 但记忆/设置必须仍然落在源仓库上，否则每个 worktree 都会有一份空白记忆。
func (app *ChatApp) projectPathForSession(s session.SessionMeta) string {
	if root := strings.TrimSpace(s.ProjectRoot); root != "" {
		return root
	}
	if s.ProjectID != "" {
		if proj := app.GetProject(s.ProjectID); proj != nil && strings.TrimSpace(proj.Path) != "" {
			return proj.Path
		}
	}
	return app.workspacePathForSession(s)
}

// renderTaskItemRow 渲染单个任务行，支持 1:1 对齐原版的右键菜单、高亮态、时间戳、悬停快捷归档与置顶标记
func (app *ChatApp) renderTaskItemRow(c *ui.Context, meta session.SessionMeta, isSelected bool, tk *theme.Tokens) {
	s := meta
	// 项目组内部不需要再重复项目名：标题落盘时带了「<项目名> · 」前缀，
	// 这里按当前项目名剥掉（与 Web 端 cleanSessionTitle 同一规则）。
	title := app.displaySessionTitle(s)
	timeStr := formatRelativeTime(s.UpdatedAt)
	archived := false

	itemRow := ui.Row(c).FillWidth().Height(30).Padding(0, 8).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)

	// 任务右键菜单：使用 ContextMenuBase 自绘，支持「移动到分组」级联子菜单。
	// 子菜单条目来自真实会话的 GroupID（SidebarGroupOptions），并带「新建分组…」；
	// 规范：docs/ui/sidebar-task-groups-spec.md。
	app.taskContextMenu(c, itemRow, s, tk)

	// 悬停卡片：整行是触发器，鼠标停留后在行右侧展开工作区/路径/最近活动/分支。
	// 按项目、置顶、按分组、最近更新、按未读五种视图共用这一处渲染。
	app.taskRowHoverCard(c, itemRow, s, tk)

	// 前置状态指示（运行中 spinner / 未读蓝点）画在行左缘的留白槽里，
	// 不参与行内布局——这是「标题对齐线永不位移」的前提。
	//
	// 事实来源是 seat 状态（agent/session.Registry），不是一个全局 bool——
	// 后者只能回答「有没有东西在跑」，无法告诉侧栏是哪一条任务。
	// 未读点与它互斥：正在跑的任务用户必然正在看，蓝点只会造成干扰。
	//
	// 为什么必须 Absolute：指示器 12px + 行内 Gap 6px 一旦进流，同列任务
	// 里只有「在跑」的那一条标题会右移 18px，其余任务不动，对齐线就断了。
	// 原版靠「前置状态槽始终占位」换取对齐；这里改成画进任务列表容器本就
	// 留出的 12px 缩进槽：相对行左缘左移 10px、宽 12px，指示器正好落在
	// 槽内且完整可见，右缘离标题起点 6px，标题起点固定不变。
	// 缩进槽由各视图容器的 Padding 提供（项目/分组/任务区与平铺列表统一 12px）。
	running := app.isSessionRunningLocked(s.ID)

	itemRow.Children(func() {
		// 选中 / 悬停底色：绝对定位层，从行左缘再向左铺 16px 盖住状态槽。
		//
		// 状态槽画在行外（Left -10、横跨行左缘 10px）；若底色只铺行内区域，
		// 运行中的 spinner 会有一半露在选中底色之外，选中行看着像被切掉一块。
		// 放在 Children 首位：先画、压在指示器下面，且不参与行内布局。
		// 右缘补 -8px 抵掉行右内边距，让底色与内容右界对齐（不是悬在行外）。
		if isSelected {
			ui.Box(c).Absolute().Left(-16).Right(-8).Top(0).Bottom(0).
				Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).IgnoreInput(true)
		} else if itemRow.Hovered() {
			ui.Box(c).Absolute().Left(-16).Right(-8).Top(0).Bottom(0).
				Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).IgnoreInput(true)
		}
		if running || s.Unread || s.Pinned {
			ui.Row(c).Absolute().Left(-10).Top(0).Bottom(0).Width(12).
				Justify(ui.Center).AlignItems(ui.Center).IgnoreInput(true).Children(func() {
				switch {
				case running:
					spinner := ui.Spinner(c).Size(12, 12).Shrink(0)
					spinner.TextColor(tk.TextSecondary)
					spinner.Label(locales.ShellTaskRunning(title))
				case s.Unread:
					// 未读蓝点：原版 unread 用 7px 蓝点标记在标题前。
					ui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(tk.Primary)
				default:
					// 置顶与 loading 共用同一条前置状态槽（对齐原版 ZCode 的
					// leading slot：loading > unread > pin），12px + 三级文字色，
					// 和 spinner 同尺寸同位置——置顶行标题不再被图标右推。
					pin := display.Icon(c, lucide.Pin(), display.IconProps{Size: display.IconSmall})
					pin.FontSize(12).TextColor(tk.TextSecondary)
					pin.Label(locales.ShellTaskPinned(title))
				}
			})
		}

		textProps := display.TextProps{FontSize: FontBody, Rows: 1}
		if !isSelected {
			textProps.Type = display.TextSecondary
		}

		// 标题可用宽度：侧栏宽 - 左右内边距 - 右侧时间/确认按钮。
		// 等待确认胶囊比时间戳宽，按同一套基准额外让出它的宽度；
		// 来源/位置徽标排在标题之后，也按 16px 槽 + 6px 间距逐个扣掉，
		// 否则跑马灯会在标题其实没被截断时就开始滚动。
		forked := s.ParentSessionID != ""
		buddyOwner := app.buddyTaskOwner(s.ID)
		titleWidth := app.SidebarWidth - 118
		if forked {
			titleWidth -= 22
		}
		if buddyOwner != "" {
			titleWidth -= 22
		}
		awaiting := app.isSessionAwaiting(s.ID)
		if awaiting {
			titleWidth -= 44
		}
		hovered := itemRow.Hovered()

		ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
			// 超长标题在悬停时横向滚动（跑马灯），否则普通单行截断。
			offset := app.titleScrollOffset(c, s.ID, title, titleWidth, hovered)
			if offset > 0 {
				ui.Row(c).Gap(32).Shrink(0).Translate(-offset, 0).Children(func() {
					display.Text(c, title, textProps).FontWeight(500)
					display.Text(c, title, textProps).FontWeight(500)
				})
				return
			}
			display.Text(c, title, textProps).FontWeight(500)
		})

		// 来源与位置徽标：分支来源、伙伴来源、worktree。
		// 三者共用 taskRowMetaBadge 的 16×16 槽，排在标题之后、时间之前；
		// 左侧状态槽只留给运行中/未读/置顶，来源信息不再挤占标题起点。
		if forked {
			taskRowMetaBadge(c, lucide.GitFork(), locales.ShellBranchFromOtherSession(), locales.ShellBranchFromOtherSession(), tk)
		}
		if buddyOwner != "" {
			app.buddySourceBadge(c, s.ID, tk)
		}

		// worktree 标识：常驻显示（不随悬停切换成归档图标），悬停出信息面板。
		app.renderWorktreeBadge(c, s, tk)

		// 靠右：归档二次确认 > 等待确认胶囊 > 悬停归档图标 > 相对时间
		//
		// 「等待确认」压过时间与悬停图标：这是一条阻塞事实（审批/提问/方案在等），
		// 与手机端会话列表的优先级一致；归档图标悬停仍可用，只是让位给胶囊。
		if app.ArchiveConfirmID == s.ID {
			confirm := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
				Background(ui.RGBA(239, 68, 68, 0.9)).Cursor(ui.CursorPointer).Label(locales.ShellConfirmArchive())
			confirm.Children(func() {
				ui.Text(c, locales.ShellConfirm()).FontSize(FontCaption).Bold().TextColor(ui.RGB(255, 255, 255))
			})
			if confirm.Clicked() {
				app.ArchiveSession(s.ID)
				archived = true
			} else if confirm.PressedOutside() || confirm.Shortcut(0, ui.KeyEscape) {
				app.mu.Lock()
				app.ArchiveConfirmID = ""
				app.mu.Unlock()
			}
		} else if awaiting {
			// 绿色胶囊：不抢眼但能扫到，和手机端「等待确认」同一语义与同一颜色。
			display.Tag(c, locales.ShellAwaitingConfirmation(), display.TagProps{
				Size:  theme.Small,
				Color: display.TagSuccess,
			})
		} else if hovered {
			if action.ActionIcon(c, lucide.Archive(), action.ActionIconProps{
				Size:  theme.Small,
				Title: locales.ShellArchiveTask(),
			}).Clicked() {
				// 第一次点击进入确认态，再点「确认」才真正归档（对齐原版行内二次确认）。
				app.mu.Lock()
				app.ArchiveConfirmID = s.ID
				app.mu.Unlock()
			}
		} else if timeStr != "" {
			display.Text(c, timeStr, display.TextProps{
				Type:     display.TextSecondary,
				FontSize: FontCaption,
				Rows:     1,
			})
		}
	})

	if !archived && itemRow.Clicked() {
		app.SelectSession(s.ID)
	}
}

// taskRowMetaBadge 渲染任务行标题之后的元信息徽标（分支来源 / 伙伴来源 / worktree）。
//
// 统一 16×16 槽 + 14px 三级文字色：这三类图标表达的都是「来源 / 位置」这类
// 持久元信息，不属于运行状态，因此不占左侧状态槽（那条槽只表达运行中/未读/置顶），
// 也就永远不会把标题起点推开。排布上统一落在标题之后、时间之前。
func taskRowMetaBadge(c *ui.Context, icon *ui.SVG, label, tooltip string, tk *theme.Tokens) {
	badge := ui.Box(c).Size(16, 16).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Label(label).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
	})
	if tooltip != "" {
		overlay.Tooltip(c, badge, tooltip, overlay.TooltipProps{})
	}
}

// taskContextMenu 渲染任务右键菜单（自绘，含「移动到分组」级联子菜单）。
// 原版菜单分成四段：分组 → 组织（置顶/重命名/归档/未读）→ 路径操作 → 会话 ID。
func (app *ChatApp) taskContextMenu(c *ui.Context, target ui.Element, s session.SessionMeta, tk *theme.Tokens) {
	open := ui.Local(target, "taskContextMenu", func() bool { return false })
	m := ui.ContextMenuBase(c, target, open)

	m.Popup(func(panel ui.Element) {
		menuPanel(panel, tk)
		panel.Children(func() {
			// 1. 移动到项目（悬停向右展开子菜单）
			currentProjectID := strings.TrimSpace(s.ProjectID)
			projSub := m.SubmenuItem()
			menuSubmenuRow(c, projSub, tk, locales.ShellMoveToProject(), lucide.FolderGit2())
			m.Submenu(projSub, func(subPanel ui.Element) {
				menuPanel(subPanel, tk)
				subPanel.Width(200)
				subPanel.Children(func() {
					if currentProjectID != "" {
						if menuRow(c, m.Item(), tk, locales.ShellRemoveFromProject(), lucide.FolderMinus(), "", false) {
							app.MoveSessionToProject(s.ID, "")
						}
						menuDivider(c, tk)
					}
					for _, p := range app.Projects {
						proj := p
						isCurrent := proj.ID == currentProjectID
						if menuRow(c, m.Item().Disabled(isCurrent), tk, proj.Name, lucide.Folder(), "", false) && !isCurrent {
							app.MoveSessionToProject(s.ID, proj.ID)
						}
					}
					if len(app.Projects) == 0 {
						menuRow(c, m.Item().Disabled(true), tk, locales.ShellNoProjects(), lucide.Folder(), "", false)
					}
				})
			})

			// 2. 移动到分组（悬停向右展开子菜单）
			currentGroup := strings.TrimSpace(s.GroupID)
			groupOptions := app.GroupOptions()
			sub := m.SubmenuItem()
			menuSubmenuRow(c, sub, tk, locales.ShellMoveToGroup(), lucide.Folder())
			m.Submenu(sub, func(subPanel ui.Element) {
				menuPanel(subPanel, tk)
				subPanel.Width(200)
				subPanel.Children(func() {
					// 原版顺序：移出分组 → 分隔线 → 已有分组。
					// 「移出分组」只在任务已有分组时出现。
					if currentGroup != "" {
						if menuRow(c, m.Item(), tk, locales.ShellRemoveFromGroup(), lucide.FolderMinus(), "", false) {
							app.MoveSessionToGroup(s.ID, "")
						}
						menuDivider(c, tk)
					}
					for _, g := range groupOptions {
						group := g
						// 当前所在分组禁用；点击不产生重复写入。
						if menuRow(c, m.Item().Disabled(group == currentGroup), tk, group, lucide.Folder(), "", false) && group != currentGroup {
							app.MoveSessionToGroup(s.ID, group)
						}
					}
					if len(groupOptions) == 0 {
						// 还没有任何分组时给一行禁用提示，避免子菜单只剩「新建分组」。
						menuRow(c, m.Item().Disabled(true), tk, locales.ShellNoGroups(), lucide.Folder(), "", false)
					}
					menuDivider(c, tk)
					// 分组事实是会话上的 GroupID，没有独立分组表；新组由「移动当前任务」创建。
					if menuRow(c, m.Item(), tk, locales.ShellNewGroup(), lucide.FolderPlus(), "", false) {
						app.CreateGroupModalOpen = true
						app.NewGroupName = ""
						app.GroupTargetSessionID = s.ID
					}
				})
			})

			menuDivider(c, tk)

			// 2. 组织操作
			pinLabel := locales.ShellPinTask()
			if s.Pinned {
				pinLabel = locales.ShellUnpinTask()
			}
			if menuRow(c, m.Item(), tk, pinLabel, lucide.Pin(), "", false) {
				app.TogglePinSession(s.ID)
			}
			if menuRow(c, m.Item(), tk, locales.ShellRenameTask(), lucide.Pencil(), "", false) {
				app.RenamingTaskID = s.ID
				app.RenamingTaskTitle = s.Title
				app.RenameModalOpen = true
			}
			if menuRow(c, m.Item(), tk, locales.ShellArchiveTask(), lucide.Archive(), "", false) {
				// 右键菜单直接归档任务，不再触发二次确认
				app.ArchiveSession(s.ID)
			}
			if menuRow(c, m.Item(), tk, locales.ShellMarkUnread(), lucide.Circle(), "", false) {
				app.MarkSessionUnread(s.ID)
			}

			menuDivider(c, tk)

			// 3. 工作区路径
			if menuRow(c, m.Item(), tk, locales.ShellOpenInFileManager(), lucide.FolderOpen(), "", false) {
				app.openTaskInFileManager(s)
			}
			if menuRow(c, m.Item(), tk, locales.ShellCopyPath(), lucide.Copy(), "", false) {
				targetPath := app.workspacePathForSession(s)
				c.WriteClipboard(targetPath)
				app.StatusMessage = locales.ShellPathCopied(targetPath)
			}
			if menuRow(c, m.Item(), tk, locales.ShellCopyTaskPath(), lucide.FileJson(), "", false) {
				taskPath := app.workspacePathForSession(s)
				if app.SessionStore != nil {
					taskPath = app.SessionStore.TaskLocation(s.ID)
				}
				c.WriteClipboard(taskPath)
				app.StatusMessage = locales.ShellTaskPathCopied()
			}
			if menuRow(c, m.Item(), tk, locales.ShellCopySessionID(), lucide.Hash(), "", false) {
				c.WriteClipboard(s.ID)
				app.StatusMessage = locales.ShellSessionIDCopied(s.ID)
			}

			menuDivider(c, tk)

			// 4. 调用轨迹：在右侧面板查看该任务的模型调用、工具往返与用量。
			if menuRow(c, m.Item(), tk, locales.ShellViewTrace(), lucide.Route(), "", false) {
				app.OpenTraceTab(s.ID, s.Title)
			}

			menuDivider(c, tk)

			// 5. 物理删除（不可恢复）：走确认弹窗，与归档（软隐藏）区分开。
			if menuRow(c, m.Item(), tk, locales.ShellDeleteTask(), lucide.Trash2(), "", true) {
				app.RequestDeleteSession(s.ID)
			}
		})
	})
}

// openTaskInFileManager 按任务所属项目绑定的物理路径打开系统文件管理器。
func (app *ChatApp) openTaskInFileManager(s session.SessionMeta) {
	target := app.workspacePathForSession(s)
	openInFileManager(target)
	app.StatusMessage = locales.ShellOpenedInFileManager(target)
}

// openInFileManager 使用操作系统原生文件管理器打开目录或文件所在目录。
// 目标路径由调用方给出（项目绑定路径或会话记录路径），这里不再猜测仓库根。
func openInFileManager(targetPath string) {
	if strings.TrimSpace(targetPath) == "" || targetPath == "." {
		if cwd, err := os.Getwd(); err == nil {
			targetPath = cwd
		}
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("open", "-R", targetPath).Start()
	case "windows":
		_ = startHidden("explorer", targetPath)
	default: // linux / unix
		dir := targetPath
		if fi, err := os.Stat(targetPath); err == nil && !fi.IsDir() {
			dir = filepath.Dir(targetPath)
		}
		_ = exec.Command("xdg-open", dir).Start()
	}
}

// startHidden 启动一个「只起到转交作用」的外部程序（explorer / cmd start）。
//
// 这类命令本身不显示输出，但它会短暂继承宿主的控制台状态；在 -H=windowsgui
// 构建下系统会为它新分配控制台窗口，表现为闪一下黑框。用 HideConsole 抑制。
func startHidden(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	sysproc.HideConsole(cmd)
	return cmd.Start()
}

// openFileInDefaultApp 用系统默认程序打开单个文件（区别于 openInFileManager 只定位目录）。
// 用于记忆浏览里的「打开」：.md 会交给默认编辑器/预览器，而不是只弹文件夹。
func openFileInDefaultApp(targetPath string) {
	if strings.TrimSpace(targetPath) == "" {
		return
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("open", targetPath).Start()
	case "windows":
		// start 的第一个参数是窗口标题，必须留空，否则带空格的路径会被当成标题。
		_ = startHidden("cmd", "/c", "start", "", targetPath)
	default: // linux / unix
		_ = exec.Command("xdg-open", targetPath).Start()
	}
}

// renderProjectTree 渲染项目树。
// 与任务区严格互斥：项目节点下只显示 ProjectID 等于该项目 ID 的会话；
// 未归类会话（ProjectID 为空）只出现在下方「任务」区，不会重复出现在项目里。
func (app *ChatApp) renderProjectTree(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	tk := themeutil.Of(c)

	// 按项目 ID 聚类 + 桶内排序来自侧栏派生模型（见 sidebar_model.go）：
	// 同一份会话切片、同一运行态窗口内只算一次，不再每帧重排 305 个会话。
	// 模型里的切片是共享只读的——下面只做遍历与切片（[:limit]），
	// 绝不能原地排序或追加。
	model := app.sidebarModelFor(sessions, SidebarViewProjects)
	projectSessions := model.projectSessions

	// 孤儿项目兜底：会话带着 projectId，但项目清单里已经没有这个条目
	// （项目文件被清空/损坏、或从别的机器同步过来）。
	//
	// 若不在这里补出来，这些会话既不会出现在项目区（项目条目不存在），
	// 也不会出现在任务区（任务区只收 ProjectID 为空的），于是从侧栏彻底消失——
	// 但搜索走的是全部会话，仍能搜到。这就造成「项目丢了但还能继续聊」的观感。
	//
	// 只补内存态、不写盘：渲染阶段不应该顺手改写用户数据。
	projects := app.projectsWithOrphansLocked(projectSessions)

	// 只有清单里真实存在的项目才能拖动、才能当落点：孤儿项目只作兜底展示，
	// 拖它没有可落盘的位置（moveProjectItem 也会拒绝未知 ID，这里提前一档）。
	knownProjects := make(map[string]bool, len(app.Projects))
	app.mu.Lock()
	for _, kp := range app.Projects {
		if kp != nil {
			knownProjects[kp.ID] = true
		}
	}
	app.mu.Unlock()
	canReorder := len(knownProjects) > 1

	// 拖拽重排的收集器：同一帧里只会有「被落下的那一行」返回 Drop 命中，
	// 循环结束后统一提交一次，避免在遍历中改动 app.Projects。
	dragProjectID, dropProjectID := "", ""
	dropAfter := false

	for _, project := range projects {
		p := project
		isExpanded := app.IsProjectExpanded(p.ID)
		pSessions := projectSessions[p.ID]
		// 项目内顺序已由模型按 sortSidebarSessionsWithRunning 排好（两层排序：
		// 运行中置顶且按创建时间稳定，非运行按完成时间）。模型切片是共享只读的，
		// 这里绝不能再排一次，否则会和同一窗口内的其它帧抢同一份底层数组。

		// 项目文件夹行（对齐原版：悬停操作与右键上下文菜单）
		row := ui.Row(c).FillWidth().Height(28).Padding(0, 6).Radius(tk.BorderRadiusSM).
			AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)

		if row.Hovered() {
			row.Background(tk.FillTertiary)
		}

		// 拖拽重排（对齐原版 ZCode 的 SortableProjects）：整行既可拖也接落点，
		// 按下后移动几个像素才起拖，所以点击展开不受影响。
		// 用独立的 projectDragValue 而不是裸 string，避免与设置页等其它
		// string 拖拽互相接收；跨置顶区的重排由 moveProjectItem 拒绝。
		if canReorder && knownProjects[p.ID] {
			row.Drag(projectDragValue(p.ID))
			if dragged, over := ui.DragOver[projectDragValue](row); over && string(dragged) != p.ID {
				// 悬停落点时的插入指示：上半屏插到目标前、下半屏插到目标后。
				_, y, _ := row.PointerPosition()
				if y > row.Bounds().H/2 {
					row.BorderWidth(0, 0, 2, 0).BorderColor(tk.Primary)
				} else {
					row.BorderWidth(2, 0, 0, 0).BorderColor(tk.Primary)
				}
			}
			if dragged, ok := ui.Drop[projectDragValue](row); ok && string(dragged) != p.ID {
				_, y, over := row.PointerPosition()
				height := row.Bounds().H
				if height <= 0 {
					height = 28
				}
				dragProjectID, dropProjectID, dropAfter = string(dragged), p.ID, over && y > height/2
			}
		}

		// 项目行的悬停操作与右键菜单共用 projectContextMenu（见 project_menu.go）：
		// 「⋯」点击只翻转菜单的 open，右键仍由 mygo 在指针处展开。
		// 项目行本身没有悬停菜单按钮——图标只在 hover 时渲染，所以先收集点击、
		// 再构建菜单，保证「⋯」能在同一帧打开。
		//
		// 两个标志必须分开，不能合并：
		//   hoverActionClicked 只表示「这帧点了某个悬停图标」，用于抑制项目行的
		//                       展开/收起（图标点击会同时落到行上）；
		//   menuToggle         只由「⋯」置位，是菜单 open 的翻转信号。
		// 合并成一个会退化成「点『查看文件』『+』也弹出右键菜单」。
		hoverActionClicked := false
		menuToggle := false
		row.Children(func() {
			folderIcon := lucide.Folder()
			if isExpanded {
				folderIcon = lucide.FolderOpen()
			}
			display.Icon(c, folderIcon, display.IconProps{Size: display.IconSmall}).Shrink(0)

			// 悬停操作区宽度（更多 / 查看文件 / 新建任务，约 3 * 22 + gap = 76px）
			rightActionsW := float32(8)
			if row.Hovered() {
				rightActionsW = 86
			}
			titleWidth := app.SidebarWidth - 52 - rightActionsW
			textProps := display.TextProps{FontSize: FontBody, Rows: 1}
			if !isExpanded {
				textProps.Type = display.TextSecondary
			}

			// 超长项目名在悬停时横向滚动（跑马灯），单行截断，绝不撑开行高导致换行重叠
			ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
				offset := app.titleScrollOffset(c, "proj_"+p.ID, p.Name, titleWidth, row.Hovered())
				if offset > 0 {
					ui.Row(c).Gap(32).Shrink(0).Translate(-offset, 0).Children(func() {
						display.Text(c, p.Name, textProps).FontWeight(500)
						display.Text(c, p.Name, textProps).FontWeight(500)
					})
					return
				}
				display.Text(c, p.Name, textProps).FontWeight(500)
			})

			// 悬停时显示快捷操作图标（更多 / 查看文件 / 新建任务）
			if row.Hovered() {
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
					if action.ActionIcon(c, lucide.MoreHorizontal(), action.ActionIconProps{
						Size: theme.Small, Title: locales.ShellMore(),
					}).Clicked() {
						hoverActionClicked = true
						menuToggle = true
					}
					if action.ActionIcon(c, lucide.ListTree(), action.ActionIconProps{
						Size: theme.Small, Title: locales.ShellViewFiles(),
					}).Clicked() {
						hoverActionClicked = true
						app.OpenChangesTab()
						app.StatusMessage = locales.ShellViewProjectFiles(p.Name)
					}
					if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
						Size: theme.Small, Title: locales.ShellNewTaskInProject(),
					}).Clicked() {
						hoverActionClicked = true
						app.NewTaskWithProject(p.ID, p.Name, p.Path)
						app.SetProjectExpanded(p.ID, true)
					}
				})
			}
		})

		app.projectContextMenu(c, row, p, tk, menuToggle)

		// 点击悬停图标时不再顺带展开/收起项目（图标点击可能同时落到行上）。
		if row.Clicked() && !hoverActionClicked {
			app.SetProjectExpanded(p.ID, !isExpanded)
		}

		// 展开时缩进渲染该项目下的会话；空项目不写占位文案，保持列表克制
		// （原版项目节点展开后没有任务时同样不渲染空行）。
		//
		// 任务多时默认只显示前 sidebarTaskPreviewLimit 条（对齐原版 ProjectTaskRows
		// 的 pageSize=5），底部「显示更多 / 收起」切换全部与预览。
		if isExpanded && len(pSessions) > 0 {
			ui.Column(c).FillWidth().Padding(2, 0, 4, 12).Gap(2).Children(func() {
				showAll := app.IsProjectTasksShowAll(p.ID)
				visible := pSessions
				if len(pSessions) > sidebarTaskPreviewLimit && !showAll {
					visible = pSessions[:sidebarTaskPreviewLimit]
				}
				for _, s := range visible {
					app.renderTaskItemRow(c, s, currentID == s.ID, tk)
				}

				if len(pSessions) > sidebarTaskPreviewLimit {
					moreRow := ui.Row(c).FillWidth().Height(26).Padding(0, 8).
						Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if moreRow.Hovered() {
						moreRow.Background(tk.FillTertiary)
					}
					moreRow.Children(func() {
						label := locales.ShellShowMore()
						if showAll {
							label = locales.ShellShowLess()
						}
						display.Text(c, label, display.TextProps{
							Type:     display.TextSecondary,
							FontSize: FontSmall,
						})
					})
					if moreRow.Clicked() {
						app.SetProjectTasksShowAll(p.ID, !showAll)
					}
				}
			})
		}
	}

	// 拖拽松手发生在某一行上：循环结束、拿到完整的 from/target 后再改一次顺序，
	// 避免在遍历中改动 app.Projects 导致本帧剩余行错位或漏渲染。
	if dragProjectID != "" && dropProjectID != "" {
		app.MoveProject(dragProjectID, dropProjectID, dropAfter)
	}
}

// projectDragValue 是侧栏项目行拖拽的载荷。
//
// 单独定义类型而不是复用裸 string：设置页的搜索来源重排也用 string 载荷，
// 两个列表不能互相接收对方的拖拽（mygo 的 Drop 按「类型可断言」匹配）。
type projectDragValue string

// handleProjectContextMenuAction 处理项目右键菜单分发
func (app *ChatApp) handleProjectContextMenuAction(c *ui.Context, p *ProjectItem, key string) {
	switch key {
	case "new_task":
		app.NewTaskWithProject(p.ID, p.Name, p.Path)
		app.SetProjectExpanded(p.ID, true)
	case "view_files":
		app.OpenChangesTab()
		app.StatusMessage = locales.ShellViewProjectFiles(p.Name)
	case "open_fm":
		openInFileManager(p.Path)
		app.StatusMessage = locales.ShellOpenedInFileManager(p.Path)
	case "edit_project":
		app.OpenEditProject(p.ID)
	case "pin_project":
		// 置顶是项目清单的事实，必须落盘；只改内存会让下次启动又回到原顺序。
		// 保存后侧栏下一次渲染就会把它排到置顶区（projectsWithOrphansLocked）。
		app.mu.Lock()
		p.Pinned = !p.Pinned
		projects := append([]*ProjectItem(nil), app.Projects...)
		pinned := p.Pinned
		app.mu.Unlock()
		if err := SaveProjects(projects); err != nil {
			app.StatusMessage = locales.ShellProjectPinSaveFailed(err.Error())
			break
		}
		if pinned {
			app.StatusMessage = locales.ShellProjectPinned(p.Name)
		} else {
			app.StatusMessage = locales.ShellProjectUnpinned(p.Name)
		}
	case "delete_project":
		app.RemoveProject(p.ID)
	case "manage_projects":
		// 「管理项目」进入设置页的项目管理，而不是误开「新建项目」。
		app.OpenSettings(SettingsSectionProjects)
	}
}

// renderRenameModal 渲染重命名任务弹窗 (Modal)
func (app *ChatApp) renderRenameModal(c *ui.Context) {
	if !app.RenameModalOpen {
		return
	}
	tk := themeutil.Of(c)
	appModal(c, &app.RenameModalOpen, 380, func() {
		display.Text(c, locales.ShellRenameTask(), display.TextProps{FontSize: FontTitle, Strong: true})

		in := ui.TextInput(c, &app.RenamingTaskTitle).FillWidth().Height(36).
			Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).AutoFocus()

		if in.Submitted() {
			title := strings.TrimSpace(app.RenamingTaskTitle)
			if title != "" {
				app.RenameSession(app.RenamingTaskID, title)
			}
			app.RenameModalOpen = false
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.ShellCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.RenameModalOpen = false
			}
			if action.Button(c, locales.ShellConfirm(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				title := strings.TrimSpace(app.RenamingTaskTitle)
				if title != "" {
					app.RenameSession(app.RenamingTaskID, title)
				}
				app.RenameModalOpen = false
			}
		})
	})
}

// renderDeleteSessionModal 物理删除会话的确认弹窗（与软归档区分）。
func (app *ChatApp) renderDeleteSessionModal(c *ui.Context) {
	if app.DeleteConfirmID == "" {
		return
	}

	open := true
	appModal(c, &open, 420, func() {
		display.Text(c, locales.ShellDeleteTaskTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.ShellDeleteTaskDescription(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontBody,
		})

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.ShellCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				open = false
			}
			if action.Button(c, locales.ShellDeletePermanently(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.ConfirmDeleteSession()
				open = false
			}
		})
	})

	if !open {
		app.mu.Lock()
		app.DeleteConfirmID = ""
		app.mu.Unlock()
	}
}
