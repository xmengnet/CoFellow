package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/tools/bash"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件承载 composer 上方的常驻状态胶囊行（对齐原版 ZCode 最新版的
// ComposerStatusRow / ConversationStatusPanel）。
//
// 改造前：任务详情是顶栏按钮触发的右上角浮层（detailsToggle），待办与 Git
// 状态藏在浮层里，运行中用户不点按钮就看不到进度。
//
// 改造后：浮层整体移除，改为输入框上方一排状态胶囊，运行中常驻可见：
//   - 待办胶囊：「处理中 X/Y」（TodoWrite 生成待办时出现）；
//   - 文件变更胶囊：「N 个文件变更 +A -M」（工作区有未提交改动时出现）；
//   - 活跃胶囊：「活跃中 N」（有运行中的子代理时出现）。
//
// 每个胶囊点击弹出对应详情（待办列表 / 变更文件列表 / 子代理列表），
// 详情内容与原浮层同源，只是入口从顶栏移到了胶囊上。
//
// 数据源全部复用现有只读派生：currentTodosLocked / workspaceDiffStats /
// Messages 里的 Subagent 进度，不新增内核状态。

// 三枚胶囊的展开状态（同一时刻最多展开一个，由 statusCapsuleOpen 统一互斥）。
// PopoverBase 需要 *bool，所以不用单个 string；切换入口统一走 toggleStatusCapsule。

// renderComposerStatusRow 在输入卡上方渲染状态胶囊行。
// 由 renderComposer 在队列面板之后、输入卡之前调用。
// 胶囊组整体居中（对齐原版：胶囊行在输入卡上方水平居中）；
// 没有任何胶囊时本行不渲染子节点，不占视觉空间。
func (app *ChatApp) renderComposerStatusRow(c *ui.Context) {
	tk := themeutil.Of(c)

	ui.Row(c).FillWidth().Padding(0, 16, 6, 16).AlignItems(ui.Center).Children(func() {
		ui.Spacer(c)
		app.todoCapsule(c, tk)
		app.fileChangeCapsule(c, tk)
		app.activityCapsule(c, tk)
		app.buddyTaskCapsule(c, tk)
		ui.Spacer(c)
	})
}

// statusCapsuleShell 画一枚胶囊的公共外壳：圆角、边框、悬停反馈与点击展开。
// 点击经 toggleStatusCapsule 互斥切换：打开这枚就收起其它两枚。
func (app *ChatApp) statusCapsuleShell(c *ui.Context, open *bool) ui.Element {
	tk := themeutil.Of(c)
	pill := ui.ButtonBase(c).Height(26).Padding(0, 10).Radius(13).
		Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
		Margin(0, 3, 0, 3)
	if pill.Hovered() {
		pill.Background(tk.FillTertiary)
	}
	if pill.Clicked() {
		app.toggleStatusCapsule(open)
	}
	return pill
}

// toggleStatusCapsule 互斥地切换一枚胶囊的展开态：打开它就收起其它两枚。
func (app *ChatApp) toggleStatusCapsule(open *bool) {
	if *open {
		*open = false
		return
	}
	app.closeStatusCapsules()
	*open = true
}

// closeStatusCapsules 收起全部状态胶囊详情（新一轮开始、打开 Review 等场景调用）。
func (app *ChatApp) closeStatusCapsules() {
	app.StatusTodoOpen = false
	app.StatusFilesOpen = false
	app.StatusActivityOpen = false
	app.StatusBuddyTasksOpen = false
}

// todoCapsule 待办胶囊：「处理中 X/Y」。没有待办时不渲染。
func (app *ChatApp) todoCapsule(c *ui.Context, tk *theme.Tokens) {
	todos := app.currentTodosLocked()
	if len(todos) == 0 {
		return
	}
	var completed int
	for _, it := range todos {
		if it.Status == "completed" {
			completed++
		}
	}
	label := locales.ComposerStatusPending()
	if completed >= len(todos) {
		label = locales.ComposerStatusDone()
	} else {
		for _, it := range todos {
			if it.Status == "in_progress" || it.Status == "inProgress" {
				label = locales.ComposerStatusInProgress()
				break
			}
		}
	}

	pill := app.statusCapsuleShell(c, &app.StatusTodoOpen)
	pill.Children(func() {
		icon := lucide.ListTodo()
		if completed >= len(todos) {
			icon = lucide.CheckCircle2()
		}
		display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, label, display.TextProps{FontSize: FontCaption})
		display.Text(c, fmt.Sprintf("%d/%d", completed, len(todos)), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
	})

	// 展开的详情：待办列表（复用原浮层的待办区块）。
	if app.StatusTodoOpen {
		app.statusCapsulePanel(c, tk, pill, &app.StatusTodoOpen, func() {
			app.detailsTodoSection(c, tk)
		})
	}
}

// fileChangeCapsule 文件变更胶囊：「N 个文件变更 +A -M」。
// 工作区没有未提交改动时不渲染。
func (app *ChatApp) fileChangeCapsule(c *ui.Context, tk *theme.Tokens) {
	_, projectPath := app.currentProject()
	if projectPath == "" {
		return
	}
	add, del, files := workspaceDiffStats(projectPath)
	if add == 0 && del == 0 && files == 0 {
		return
	}

	pill := app.statusCapsuleShell(c, &app.StatusFilesOpen)
	pill.Children(func() {
		display.Icon(c, lucide.FileDiff(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ComposerStatusFileChanges(files), display.TextProps{FontSize: FontCaption})
		if add > 0 {
			display.Text(c, fmt.Sprintf("+%d", add), display.TextProps{FontSize: FontCaption, Strong: true}).
				TextColor(tk.Success)
		}
		if del > 0 {
			display.Text(c, fmt.Sprintf("-%d", del), display.TextProps{FontSize: FontCaption, Strong: true}).
				TextColor(tk.Error)
		}
	})

	// 展开的详情：变更文件列表（每文件 +/- 行数）+ Git 操作入口。
	if app.StatusFilesOpen {
		app.statusCapsulePanel(c, tk, pill, &app.StatusFilesOpen, func() {
			app.fileChangeDetails(c, tk, projectPath)
			app.detailsGitSection(c, tk, projectPath)
		})
	}
}

// fileChangeDetails 文件变更胶囊的详情：逐文件列出 +/- 行数，
// 点击行打开该文件相对 HEAD 的差异审查（对齐原版：变更文件行可点击，
// 点击后在代码视图里看这枚文件的 patch）。
func (app *ChatApp) fileChangeDetails(c *ui.Context, tk *theme.Tokens, projectPath string) {
	changes := workspaceDiffFiles(projectPath)
	if len(changes) == 0 {
		return
	}
	var openPath string
	ui.Scroll(c).Vertical().MaxHeight(260).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, ch := range changes {
				change := ch
				row := ui.Row(c).Padding(4, 8).MinHeight(26).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Gap(8).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
				if row.Hovered() {
					row.Background(tk.FillTertiary)
				}
				row.Children(func() {
					display.Text(c, change.Path, display.TextProps{FontSize: FontSmall, Rows: 1})
					ui.Spacer(c)
					if change.Add > 0 {
						display.Text(c, fmt.Sprintf("+%d", change.Add), display.TextProps{
							FontSize: FontCaption, Strong: true,
						}).TextColor(tk.Success)
					}
					if change.Del > 0 {
						display.Text(c, fmt.Sprintf("-%d", change.Del), display.TextProps{
							FontSize: FontCaption, Strong: true,
						}).TextColor(tk.Error)
					}
					// 与下方「Git 工具」行同一套可点击暗示：悬停高亮 + 右侧箭头。
					display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).
						TextColor(tk.TextTertiary)
				})
				if row.Clicked() {
					openPath = change.Path
				}
			}
		})
	})
	if openPath != "" {
		app.openWorkspaceFileDiff(projectPath, openPath)
	}
}

// openWorkspaceFileDiff 打开工作区里单个变更文件的差异（文件变更胶囊的行点击）。
//
// 先收起胶囊详情再切标签页：原版点击文件行同样是「收起胶囊 → 打开审查」，
// 否则侧栏打开后浮层继续压在输入框上方。diff 取不到时只提示不跳转，
// 避免打开一个空白的差异页。
func (app *ChatApp) openWorkspaceFileDiff(projectPath, relPath string) {
	app.closeStatusCapsules()
	diffText := workspaceFileDiff(projectPath, relPath)
	if strings.TrimSpace(diffText) == "" {
		app.toast(feedback.ToastError, locales.ComposerStatusDiffReadFailed(), relPath)
		return
	}
	app.OpenDiffTab(relPath, diffText)
}

// activityCapsule 活跃胶囊：「活跃中 N」= 运行中的子代理 + 后台 bash；
// 本轮刚结束的子代理会让胶囊继续保留（「子智能体 N」），直到下一次真实发送。
// 对齐原版：结束即整枚胶囊消失会让用户点不进去看结果，这里保留本轮落地结果。
func (app *ChatApp) activityCapsule(c *ui.Context, tk *theme.Tokens) {
	bgTasks := app.runningBackgroundTasks()
	running := app.runningSubagentCountLocked() + len(bgTasks)
	ended := app.subagentCapsuleEndedLocked()
	if running == 0 && len(ended) == 0 {
		return
	}

	// 有运行中的任务时显示「活跃中 N」；只剩本轮已结束的子代理时显示「子智能体 N」。
	label := locales.ComposerStatusActive()
	count := running
	if running == 0 {
		label = locales.ComposerStatusSubagent()
		count = len(ended)
	}

	pill := app.statusCapsuleShell(c, &app.StatusActivityOpen)
	pill.Children(func() {
		display.Icon(c, lucide.MonitorActivity(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, label, display.TextProps{FontSize: FontCaption})
		display.Text(c, fmt.Sprintf("%d", count), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
	})

	// 展开的详情：后台 bash 任务 + 运行中/本轮已结束的子代理。
	if app.StatusActivityOpen {
		app.statusCapsulePanel(c, tk, pill, &app.StatusActivityOpen, func() {
			app.activityCapsuleDetails(c, tk)
		})
	}
}

// capsuleSessionID 返回状态胶囊使用的会话 ID（空串=无会话归属）。
func (app *ChatApp) capsuleSessionID() string {
	if app.CurrentSession == nil {
		return ""
	}
	return app.CurrentSession.ID
}

// backgroundTaskSnapshots 列出当前会话的后台 bash 任务快照。
// BackgroundTasks 由宿主注入；未接线（测试/无头）时返回 nil。
// 无会话归属时返回 nil：Snapshot 的空串语义是「全部任务」，
// 直接透传会把别的会话的任务画进当前界面。
func (app *ChatApp) backgroundTaskSnapshots() []bash.BackgroundTaskSnapshot {
	if app.BackgroundTasks == nil {
		return nil
	}
	sessionID := app.capsuleSessionID()
	if sessionID == "" {
		return nil
	}
	return app.BackgroundTasks.Snapshot(sessionID)
}

// backgroundTaskSnapshot 按任务 ID 取当前会话下的快照。
// 输出面板用它把标签页同步到任务的最新状态（结束/停止/退出码）。
func (app *ChatApp) backgroundTaskSnapshot(id string) (bash.BackgroundTaskSnapshot, bool) {
	for _, snap := range app.backgroundTaskSnapshots() {
		if snap.ID == id {
			return snap, true
		}
	}
	return bash.BackgroundTaskSnapshot{}, false
}

// runningBackgroundTasks 只保留运行中的后台 bash 任务快照。
func (app *ChatApp) runningBackgroundTasks() []bash.BackgroundTaskSnapshot {
	all := app.backgroundTaskSnapshots()
	running := make([]bash.BackgroundTaskSnapshot, 0, len(all))
	for _, snap := range all {
		if snap.Running {
			running = append(running, snap)
		}
	}
	return running
}

// runningSubagentCountLocked 统计当前会话消息里处于 running 状态的子代理数。
// 调用方必须持有 app.mu。
func (app *ChatApp) runningSubagentCountLocked() int {
	count := 0
	for _, msg := range app.Messages {
		if msg == nil {
			continue
		}
		for _, item := range msg.Tools {
			if item == nil || item.Subagent == nil {
				continue
			}
			if item.Subagent.Status == string(subagent.StatusRunning) {
				count++
			}
		}
	}
	return count
}

// activityCapsuleDetails 活跃胶囊的详情：后台 bash 任务 + 运行中的子代理。
// 皮肤与待办/文件变更详情完全一致：1px 分隔线 + 分区标题 + 限高滚动列表；
// 每行 Padding(4,8)/MinHeight(26)，悬停高亮，点击进入对应详情
// （bash 打开输出面板，子代理打开右侧子会话标签页）。
func (app *ChatApp) activityCapsuleDetails(c *ui.Context, tk *theme.Tokens) {
	// 1. 后台 bash：运行中优先，最近结束的跟在后面（最多 3 条）。
	snapshots := app.backgroundTaskSnapshots()
	sort.Slice(snapshots, func(i, j int) bool {
		if snapshots[i].Running != snapshots[j].Running {
			return snapshots[i].Running
		}
		return snapshots[i].StartedAt.After(snapshots[j].StartedAt)
	})
	visible := make([]bash.BackgroundTaskSnapshot, 0, len(snapshots))
	endedShown := 0
	for _, snap := range snapshots {
		if !snap.Running {
			if endedShown >= 3 {
				continue
			}
			endedShown++
		}
		visible = append(visible, snap)
	}
	running := len(app.runningBackgroundTasks())

	// 2. 子代理：运行中的在前，本轮已结束的在后（已结束的没有停止入口，点开看结果）。
	var runningSubs []*ToolDisplayItem
	for _, msg := range app.Messages {
		if msg == nil {
			continue
		}
		for _, item := range msg.Tools {
			if item == nil || item.Subagent == nil ||
				item.Subagent.Status != string(subagent.StatusRunning) {
				continue
			}
			runningSubs = append(runningSubs, item)
		}
	}
	running += len(runningSubs)
	endedSubs := app.subagentCapsuleEndedLocked()

	if len(visible) == 0 && len(runningSubs) == 0 && len(endedSubs) == 0 {
		display.Text(c, locales.ComposerStatusNoRunningTasks(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
		return
	}

	// 分区标题：与待办/文件变更详情同款分隔线与标题行。
	ui.Box(c).Height(1).Margin(4, 0).AlignSelf(ui.Stretch).Background(tk.BorderSecondary)
	ui.Row(c).Padding(6, 8).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Icon(c, lucide.MonitorActivity(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ComposerStatusActiveTasks(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		ui.Spacer(c)
		// 有运行中的任务时显示「N 运行中」；只剩已结束的显示「N 已结束」。
		summary := locales.ComposerStatusRunningCount(running)
		if running == 0 {
			summary = locales.ComposerStatusEndedCount(len(endedSubs))
		}
		display.Text(c, summary, display.TextProps{
			FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
		})
	})

	ui.Scroll(c).Vertical().MaxHeight(260).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, snap := range visible {
				app.backgroundTaskRow(c, tk, snap)
			}
			for _, sub := range runningSubs {
				app.subagentActivityRow(c, tk, sub, true)
			}
			for _, sub := range endedSubs {
				app.subagentActivityRow(c, tk, sub, false)
			}
		})
	})
}

// subagentActivityRow 渲染一条子代理：与待办/文件行同款尺寸与悬停，
// 点击收起浮层并打开子会话详情标签页。
//
// running=false 表示本轮已结束的子代理：右侧改为展示终态徽标（不再显示步数或
// 停止入口），点击仍能进侧栏看完整时间线与报告——这就是「结束不消失、能看具体」。
//
// 停止入口与后台 bash 行同规格（用户明确要求「子代理也要加上停止按钮」）：
// 标题区 Grow(1).Basis(0).MinWidth(0) 只吃剩余宽度，停止图标是它的兄弟节点，
// 悬停才出现、未悬停时用 20×20 同宽占位——否则鼠标移入会重排这一行。
func (app *ChatApp) subagentActivityRow(c *ui.Context, tk *theme.Tokens, item *ToolDisplayItem, running bool) {
	row := ui.Row(c).FillWidth().MinHeight(28).Padding(2, 4).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(6).AlignSelf(ui.Stretch)
	hovered := row.Hovered()
	if hovered {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		open := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(24).Padding(2, 4).
			Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Gap(6).
			Cursor(ui.CursorPointer).Label(locales.ComposerStatusViewSubagent())
		open.Children(func() {
			display.Icon(c, lucide.Bot(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary).Shrink(0)
			desc := item.Subagent.Description
			if desc == "" {
				desc = item.Subagent.Type
			}
			if desc == "" {
				desc = locales.ComposerStatusSubagentShort()
			}
			display.Text(c, desc, display.TextProps{
				FontSize: FontSmall, Rows: 1,
			}).Grow(1).Basis(0).MinWidth(0)
		})
		if open.Clicked() {
			app.StatusActivityOpen = false
			app.OpenSubagentTab(item)
		}

		if running {
			if step := item.Subagent.Step; step > 0 {
				display.Text(c, locales.ComposerStatusSteps(step), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				}).Shrink(0)
			}
		} else {
			// 已结束：展示终态徽标（Success / Failed / Stopped），不再显示步数。
			label, tone := subagentPresentation(item, item.Subagent)
			display.Tag(c, label, display.TagProps{Size: theme.Small, Color: tone})
		}

		// 停止入口只给运行中的子代理；已结束的用同宽占位，保证行高与右侧对齐不跳。
		if running && hovered {
			if iconButton(c, lucide.CircleStop(), iconButtonProps{
				Label: locales.ComposerStatusStopSubagent(), Tip: locales.ComposerStatusStopSubagentTip(),
				Size: iconBtnSmall, Danger: true,
			}).Clicked() {
				app.stopSubagent(item.Subagent.AgentID)
			}
		} else {
			ui.Box(c).Width(20).Height(20).Shrink(0)
		}
	})
}

// backgroundTaskRow 渲染一条后台 bash 任务：标题 + 紧凑时长，
// 悬停时右侧浮出中止图标；点击标题区打开实时输出面板。
//
// 布局约束（旧实现的三个毛病）：
//   - 标题按钮曾用 FillWidth 独占整行，把停止按钮挤出了 300px 面板的
//     可视区，界面上看起来「根本没有中止入口」。现在标题列
//     Grow(1).Basis(0).MinWidth(0)，只吃剩余宽度，长命令在单行内省略；
//   - 时长曾用「1 分 25 秒」（types.FormatDuration），带空格的文案在右侧
//     窄列里被折成「1 分 25 / 秒」两行。改用无空格的紧凑格式并强制单行；
//   - 中止入口改为悬停出现（用户要求）：未悬停时用同宽占位，避免鼠标
//     移入后多出按钮导致标题重排、指针下的内容跳动。
func (app *ChatApp) backgroundTaskRow(c *ui.Context, tk *theme.Tokens, snap bash.BackgroundTaskSnapshot) {
	row := ui.Row(c).FillWidth().MinHeight(28).Padding(2, 4).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(6).AlignSelf(ui.Stretch)
	hovered := row.Hovered()
	if hovered {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		// 标题区整体是按钮：图标、标题都是「查看输出」的点击目标。
		// 停止按钮是兄弟节点，避免嵌套按钮把点击事件吞掉。
		open := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(24).Padding(2, 4).
			Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Gap(6).
			Cursor(ui.CursorPointer).Label(locales.ComposerStatusViewBackgroundOutput())
		open.Children(func() {
			display.Icon(c, lucide.Terminal(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary).Shrink(0)

			label, command := snap.Description, false
			if label == "" {
				label, command = snap.Command, true
			}
			// 只取首行并设上限：脚本型命令可能带换行与几百行内容，
			// 单行标题只需要一眼能认出的开头。
			if i := strings.IndexByte(label, '\n'); i >= 0 {
				label = label[:i]
			}
			label = truncateRunes(label, 200)
			// 命令型标题用等宽字体，与自然语言描述区分；单行省略交给宽度。
			display.Text(c, label, display.TextProps{
				FontSize: FontSmall, Rows: 1, Code: command,
			}).Grow(1).Basis(0).MinWidth(0)
		})
		if open.Clicked() {
			// 先收起详情浮层再开侧栏：浮层只是入口，任务内容由面板承载。
			app.StatusActivityOpen = false
			app.OpenBashOutputTab(snap)
		}

		// 时长：运行中用「至今」，结束后用「总耗时」。
		elapsed := time.Since(snap.StartedAt)
		if !snap.Running && !snap.FinishedAt.IsZero() {
			elapsed = snap.FinishedAt.Sub(snap.StartedAt)
		}
		display.Text(c, backgroundElapsedLabel(elapsed), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
		}).Shrink(0)

		if snap.Running {
			if hovered {
				if iconButton(c, lucide.CircleStop(), iconButtonProps{
					Label: locales.ComposerStatusStopBackground(), Tip: locales.ComposerStatusStopBackgroundTip(),
					Size: iconBtnSmall, Danger: true,
				}).Clicked() {
					app.stopBackgroundTask(snap.ID)
				}
			} else {
				// 20×20 与 iconBtnSmall 同宽，悬停时布局不跳。
				ui.Box(c).Width(20).Height(20).Shrink(0)
			}
			return
		}

		status := locales.ComposerStatusDone()
		switch {
		case snap.Canceled:
			status = locales.ComposerStatusStopped()
		case snap.ExitCode != 0:
			status = locales.ComposerStatusFailedExit(snap.ExitCode)
		}
		display.Text(c, status, display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
		}).Shrink(0)
	})
}

// stopSubagent 停止一个运行中的子代理并提示失败原因。
//
// 真正的取消逻辑在 subagent.Manager.Cancel 里：它会写 killed 状态并把
// 「被用户停止」的通知回投给父会话，所以父模型会收到 follow-up 而不是干等。
// 这里只负责把宿主注入的回调翻译成一次提示。
func (app *ChatApp) stopSubagent(id string) {
	if app.SubagentCancel == nil {
		return
	}
	if err := app.SubagentCancel(id); err != nil {
		app.toast(feedback.ToastError, locales.ComposerStatusStopSubagentFailed(), err.Error())
	}
}

// stopBackgroundTask 停止一个后台任务并提示失败原因。
func (app *ChatApp) stopBackgroundTask(id string) {
	if app.BackgroundTasks == nil {
		return
	}
	if err := app.BackgroundTasks.Stop(id); err != nil {
		app.toast(feedback.ToastError, locales.ComposerStatusStopBackgroundFailed(), err.Error())
	}
}

// backgroundElapsedLabel 生成活跃任务行的紧凑时长文案（「45秒」「1分25秒」）。
// 不用 types.FormatDuration：它返回带空格的「1 分 25 秒」，在 300px 面板
// 的右侧窄列里会被折成两行，和命令文本挤在一起显得杂乱。
func backgroundElapsedLabel(d time.Duration) string {
	if d < time.Second {
		return locales.ComposerStatusUnderOneSecond()
	}
	total := int(d.Seconds())
	if total < 60 {
		return locales.ComposerStatusSeconds(total)
	}
	if total < 3600 {
		m, s := total/60, total%60
		if s == 0 {
			return locales.ComposerStatusMinutes(m)
		}
		return locales.ComposerStatusMinutesSeconds(m, s)
	}
	h, m := total/3600, total%3600/60
	if m == 0 {
		return locales.ComposerStatusHours(h)
	}
	return locales.ComposerStatusHoursMinutes(h, m)
}

// statusCapsulePanel 胶囊详情浮层的公共外壳：水平居中地挂在胶囊旁
// （输入框贴近窗口底部，实际翻到胶囊正上方）。
// 与原浮层同一套皮肤。用居中的物理锚点（AnchorBottom/AnchorTop）而不是
// End 对齐：胶囊靠近输入框右侧时，右对齐会把 300px 宽的面板整体甩到左边，
// 看起来不像从这枚胶囊弹出的。窗口底部放不下时 mygo 会自动翻到上方，
// 居中关系保持不变。
//
// 用 PopoverBase 而不是 Overlay：它的既定语义是「点击面板外任意位置或按 Esc
// 就收起」（见 mygo base.go popover），与原版 ZCode 状态胶囊的交互一致。
// open 由调用方持有（每枚胶囊一个 bool），收起时 PopoverBase 自动写回 false。
func (app *ChatApp) statusCapsulePanel(c *ui.Context, tk *theme.Tokens, anchor ui.Element, open *bool, body func()) {
	ui.PopoverBase(c, anchor, open, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorBottom, ui.AnchorTop).
			Margin(6, 0, 0, 0).AttachedOrigin().
			Width(300).Padding(6).Gap(2).Radius(tk.BorderRadius).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		tk.Elevate(panel, theme.BoxShadowSecondary)
		panel.Children(body)
	})
}
