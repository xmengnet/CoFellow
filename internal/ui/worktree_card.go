package ui

import (
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/internal/worktree"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件承担 worktree 的可读性投影（对齐原版 ZCode 的两处入口）：
//   - 会话开头回放「已创建 worktree」卡片，正文是建 worktree 时的 git 输出；
//   - 侧栏任务行常驻 worktree 图标；项目 / 路径 / 最近活动 / 分支统一由
//     整行悬停卡片（task_hover_card.go）展示，口径与原版一致。
//
// 事实来源仍是 session 上的 ProjectRoot / WorktreeRoot / WorktreeLog：
// 这里只读，不重跑 git 命令（悬停面板每帧都可能重建，必须廉价）。

// worktreeCardHeader 是会话开头卡片的标题文案。
const worktreeCardHeader = "已创建 worktree"

// worktreeCardVisible 报告当前会话是否需要在消息流开头展示 worktree 创建卡。
func (app *ChatApp) worktreeCardVisible() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.currentWorktreeRootLocked() != ""
}

// currentWorktreeRootLocked 返回当前会话的 worktree 根。调用方需持有 app.mu。
func (app *ChatApp) currentWorktreeRootLocked() string {
	if app.CurrentSession == nil {
		return ""
	}
	return strings.TrimSpace(app.CurrentSession.WorktreeRoot)
}

// worktreeCardLog 返回卡片正文：优先用落盘的创建日志；
// 旧会话没有日志（该特性上线前创建）时，用路径合成一条最小说明，
// 避免卡片展开后是空的。
func (app *ChatApp) worktreeCardLog() string {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.CurrentSession == nil {
		return ""
	}
	if log := strings.TrimSpace(app.CurrentSession.WorktreeLog); log != "" {
		return app.CurrentSession.WorktreeLog
	}
	root := strings.TrimSpace(app.CurrentSession.WorktreeRoot)
	if root == "" {
		return ""
	}
	return "[info] Starting worktree creation\nWorktree created at " + root + "\n"
}

// renderWorktreeCard 渲染会话开头的「已创建 worktree」卡片。
//
// 形态对齐工具卡：摘要行（图标 + 标题 + 展开箭头）+ 可折叠的等宽输出框。
// 默认展开，与创建完成后用户第一次看到的样子一致；折叠状态是会话级 UI 状态。
func (app *ChatApp) renderWorktreeCard(c *ui.Context) {
	log := app.worktreeCardLog()
	if log == "" {
		return
	}
	app.mu.Lock()
	collapsed := app.WorktreeCardCollapsed
	app.mu.Unlock()

	tk := themeutil.Of(c)
	ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
		toggleLabel := "Collapse worktree creation"
		if collapsed {
			toggleLabel = "Expand worktree creation"
		}
		summary := ui.ButtonBase(c).Row().FillWidth().Justify(ui.Start).Gap(8).AlignItems(ui.Center).PaddingX(4).
			Cursor(ui.CursorPointer).Label(toggleLabel)
		summary.Children(func() {
			display.Icon(c, lucide.FolderGit2(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, worktreeCardHeader, display.TextProps{FontSize: FontBody, Strong: !collapsed})
			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			if !collapsed {
				chevron.Rotate(90)
			}
		})
		if summary.Clicked() {
			app.mu.Lock()
			app.WorktreeCardCollapsed = !app.WorktreeCardCollapsed
			app.mu.Unlock()
		}

		if collapsed {
			return
		}
		ui.Column(c).Clip().Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).
			Background(tk.FillQuaternary).Children(func() {
			ui.Column(c).MaxHeight(240).Padding(8, 10).Children(func() {
				display.Text(c, strings.TrimRight(log, "\n"), display.TextProps{
					FontSize: FontBody, Code: true,
				}).Selectable()
			})
		})
	})
}

// renderWorktreeBadge 渲染任务行里的 worktree 标识。
//
// 图标常驻显示（不随行悬停切换）；工作区/路径/最近活动/分支统一由整行的
// 悬停卡片（taskRowHoverCard）承担，不再在这个小图标上挂第二套面板。
func (app *ChatApp) renderWorktreeBadge(c *ui.Context, s session.SessionMeta, tk *theme.Tokens) {
	root := strings.TrimSpace(s.WorktreeRoot)
	if root == "" {
		return
	}
	ui.Box(c).Size(16, 16).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Label("worktree 信息").Children(func() {
		display.Icon(c, lucide.FolderGit2(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
	})
}

// worktreeDisplayName 返回「项目名 · 短标识」。
//
// 短标识是受管布局里 worktree 上一级目录名（4 位十六进制 bucket），
// 与原版侧栏面板一致；布局异常时退化为目录名，仍能帮助辨认。
func (app *ChatApp) worktreeDisplayName(s session.SessionMeta, root string) string {
	name := ""
	if strings.TrimSpace(s.ProjectID) != "" {
		if proj := app.GetProject(s.ProjectID); proj != nil {
			name = strings.TrimSpace(proj.Name)
		}
	}
	if name == "" {
		source := strings.TrimSpace(s.ProjectRoot)
		if source == "" {
			source = root
		}
		name = worktree.RepoName(source)
	}
	short := filepath.Base(filepath.Dir(filepath.Clean(root)))
	if short == "" || short == "." || short == string(filepath.Separator) {
		return name
	}
	return name + " · " + short
}

// abbreviateHomePath 把家目录前缀缩成 ~，与设置页/文件链接的展示口径一致。
func abbreviateHomePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	prefix := strings.TrimRight(home, string(filepath.Separator)) + string(filepath.Separator)
	if strings.HasPrefix(path, prefix) {
		return "~" + string(filepath.Separator) + strings.TrimPrefix(path, prefix)
	}
	return path
}
