package ui

import (
	"context"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
	"liyp.cc/cofellow/pkg/gitgraph"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件实现桌面端「Git 图谱」弹窗，对齐原版 ZCode 的 GitGraphDialog/GitGraphPane：
// 左列自绘泳道与节点，右列四列提交列表（描述/日期/作者/提交），
// 点击行展开提交详情，悬停行高亮相关泳道，滚动到底自动加载下一页。
//
// 数据全部来自 gitgraph 包（拉取 + 布局 + 像素换算），本文件只负责画。
// 轨道与文字行放在同一个 Scroll 里、行高一致，保证左列不会和右侧行错位。
//
// 用居中弹窗而不是右侧面板：原版就是弹窗（max-w-5xl），而右侧面板默认
// 420px 宽装不下「泳道 + 四列」，描述列会被压成省略号。

// gitGraphState 是图谱弹窗的全部状态。
// 只保存展示所需事实与用户交互状态，不持有 git 进程或外部对象。
type gitGraphState struct {
	// WorkspacePath 是这个图谱对应的仓库目录。
	WorkspacePath string
	// Commits 是已加载的提交（分页累加）。
	Commits []gitgraph.Commit
	// Graph 是按 Commits 算出的布局与像素线，随 Commits 一起更新。
	Graph gitgraph.Graph
	// HasMore 表示还能继续加载。
	HasMore bool
	// Loading 表示正在做首次加载或翻页。
	Loading bool
	// Refreshing 表示正在刷新（保留现有内容，只转按钮）。
	Refreshing bool
	// Loaded 表示首次加载已经结束（成功或失败），用于区分骨架与空态。
	Loaded bool
	// Error 是最近一次失败摘要；空表示正常。
	Error string
	// SelectedHash 是被选中的提交。
	SelectedHash string
	// HoverHash 是鼠标悬停的提交，用于高亮相关泳道。
	HoverHash string
	// ExpandedHash 是展开详情区的提交（再次点击同一行收起）。
	ExpandedHash string
	// Scroll 是列表的纵向滚动偏移，用于判断是否滚到底自动翻页。
	Scroll ui.ScrollState
	// generation 让「关闭后重开」「换目录」时旧请求的结果失效，
	// 防止慢响应覆盖新状态。只在 UI 线程读写。
	generation int
}

// gitGraphPageSize 与原版一致：一次取 50 条。
const gitGraphPageSize = 50

// gitGraphRowHeight 是列表行高；左侧泳道用同一个行高，保证两边逐行对齐。
const gitGraphRowHeight float32 = 42

// gitGraphStyle 是绘制图谱用的尺寸：行高与右侧列表行严格一致，
// 纵向零偏移、节点落在每行中线。
//
// 不能直接用 gitgraph.DefaultGraphStyle()：它的 TopPadding=20 且 Y(0) 在
// 首行顶端，会和右侧「从 0 开始、每行 42 高」的列表错开半个行高。
func gitGraphStyle() gitgraph.GraphStyle {
	return gitgraph.GraphStyle{
		RowHeight:   gitGraphRowHeight,
		LaneGap:     18,
		LanePadding: 16,
		TopPadding:  gitGraphRowHeight / 2,
	}
}

// OpenGitGraph 打开当前工作区的 Git 图谱。
func (app *ChatApp) OpenGitGraph() {
	app.OpenGitGraphForPath(app.resolveCurrentWorkspaceRoot())
}

// OpenGitGraphForPath 打开指定目录的 Git 图谱并触发首次加载。
// path 为空时回落到当前会话的工作区（分支菜单没记过目标目录的场景）。
func (app *ChatApp) OpenGitGraphForPath(path string) {
	if strings.TrimSpace(path) == "" {
		path = app.resolveCurrentWorkspaceRoot()
	}
	if path == "" {
		return
	}
	state := &gitGraphState{WorkspacePath: path, Loading: true}
	app.mu.Lock()
	app.gitGraph = state
	app.GitGraphOpen = true
	app.mu.Unlock()
	app.loadGitGraphPage(state, 0, true)
}

// closeGitGraph 关闭弹窗并让在途请求失效。
func (app *ChatApp) closeGitGraph() {
	app.mu.Lock()
	app.GitGraphOpen = false
	if app.gitGraph != nil {
		app.gitGraph.generation++
	}
	app.mu.Unlock()
}

// loadGitGraphPage 在后台读取一页提交，完成后派发回 UI 线程合并。
//
// replace=true 用于首次加载（替换整个列表），false 用于翻页（追加）。
func (app *ChatApp) loadGitGraphPage(state *gitGraphState, skip int, replace bool) {
	if state == nil {
		return
	}
	app.mu.Lock()
	state.Loading = true
	if replace {
		state.Error = ""
	}
	gen := state.generation
	path := state.WorkspacePath
	app.mu.Unlock()

	go func() {
		result, err := gitgraph.Load(context.Background(), path, skip, gitGraphPageSize)
		app.dispatchUI(func() {
			app.mu.Lock()
			defer app.mu.Unlock()

			// 关闭/换目录后 generation 会变，旧结果直接丢弃。
			if state.generation != gen {
				return
			}
			state.Loading = false
			state.Loaded = true

			if err != nil {
				state.Error = err.Error()
				return
			}

			if replace {
				state.Commits = result.Commits
				state.HasMore = result.HasMore
				state.SelectedHash = ""
				if len(result.Commits) > 0 {
					state.SelectedHash = result.Commits[0].Hash
				}
			} else {
				state.Commits = append(state.Commits, result.Commits...)
				state.HasMore = result.HasMore
			}
			state.Graph = gitgraph.BuildWithStyle(state.Commits, gitGraphStyle())
		})
	}()
}

// refreshGitGraph 重新取第一页，保留选中项（若仍存在）。
func (app *ChatApp) refreshGitGraph(state *gitGraphState) {
	if state == nil {
		return
	}
	app.mu.Lock()
	if state.Loading {
		app.mu.Unlock()
		return
	}
	state.generation++
	gen := state.generation
	path := state.WorkspacePath
	selected := state.SelectedHash
	state.Refreshing = true
	state.Error = ""
	app.mu.Unlock()

	go func() {
		result, err := gitgraph.Load(context.Background(), path, 0, gitGraphPageSize)
		app.dispatchUI(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			if state.generation != gen {
				return
			}
			state.Refreshing = false
			state.Loaded = true
			if err != nil {
				state.Error = err.Error()
				return
			}
			state.Commits = result.Commits
			state.HasMore = result.HasMore
			state.Graph = gitgraph.BuildWithStyle(state.Commits, gitGraphStyle())
			state.SelectedHash = ""
			for _, c := range state.Commits {
				if c.Hash == selected {
					state.SelectedHash = c.Hash
					break
				}
			}
			if state.SelectedHash == "" && len(state.Commits) > 0 {
				state.SelectedHash = state.Commits[0].Hash
			}
		})
	}()
}

// maybeLoadMoreGitGraph 在滚动接近底部时自动翻页。
func (app *ChatApp) maybeLoadMoreGitGraph(state *gitGraphState, hasMore bool) {
	if !hasMore {
		return
	}
	app.mu.Lock()
	loading := state.Loading
	at := len(state.Commits)
	app.mu.Unlock()
	if loading {
		return
	}
	// 与原版一致：距底部 96px 以内就开始取下一页。
	const threshold = 96
	s := &state.Scroll
	if s.MaxY <= 0 {
		return
	}
	if s.MaxY-s.Y <= threshold {
		app.loadGitGraphPage(state, at, false)
	}
}

// gitGraphDialogSpan 按窗口推导弹窗尺寸：尽量接近原版的 max-w-5xl × 78vh。
func gitGraphDialogSpan(c *ui.Context) (width, height float32) {
	winW, winH := c.Size()
	return gitGraphDialogSize(winW, winH)
}

// gitGraphDialogSize 是 gitGraphDialogSpan 的纯函数形式，便于测试。
func gitGraphDialogSize(winW, winH float32) (width, height float32) {
	width = clampFloat(winW-160, 720, 1040)
	height = clampFloat(winH-140, 420, 720)
	return width, height
}

func clampFloat(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// renderGitGraphDialog 是图谱弹窗入口（在 ChatApp.View 里调用）。
//
// DialogBase 点击遮罩或按 Escape 时会把传入的 *bool 置 false，
// 所以这里直接把真实字段的指针交给它，而不是用局部变量回写：
// 局部变量回写要等渲染结束才同步，中间帧会出现「点击后弹窗还在」的闪动。
func (app *ChatApp) renderGitGraphDialog(c *ui.Context) {
	app.mu.Lock()
	open := app.GitGraphOpen
	state := app.gitGraph
	app.mu.Unlock()
	if !open || state == nil {
		return
	}

	tk := themeutil.Of(c)
	width, height := gitGraphDialogSpan(c)

	ui.DialogBase(c, &app.GitGraphOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.6))

		panel.Width(width).Height(height).Radius(12).Clip().
			Background(tk.BgContainer).Border(1, tk.Border).AlignItems(ui.Stretch)
		panel.Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45)).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.3))

		panel.Children(func() {
			app.gitGraphContent(c, tk, state)
		})
	})

	// DialogBase 已把 app.GitGraphOpen 置 false 时，让在途请求失效。
	if !app.GitGraphOpen {
		app.mu.Lock()
		state.generation++
		app.mu.Unlock()
	}
}

// gitGraphContent 是弹窗主体：标题栏 + 列表/空态/错误态。
func (app *ChatApp) gitGraphContent(c *ui.Context, tk *theme.Tokens, state *gitGraphState) {
	app.mu.Lock()
	loading := state.Loading
	loaded := state.Loaded
	refreshing := state.Refreshing
	errMsg := state.Error
	commits := append([]gitgraph.Commit(nil), state.Commits...)
	graph := state.Graph
	hasMore := state.HasMore
	selected := state.SelectedHash
	hover := state.HoverHash
	expanded := state.ExpandedHash
	count := len(state.Commits)
	lanes := state.Graph.LaneCount
	app.mu.Unlock()

	ui.Column(c).Fill().AlignItems(ui.Stretch).Children(func() {
		// 标题栏
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 14).Gap(10).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			display.Icon(c, lucide.GitGraph(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)

			ui.Column(c).Grow(1).Basis(0).Gap(1).Children(func() {
				display.Text(c, locales.GitGraphTitle(), display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				subtitle := locales.GitGraphSubtitle()
				if count > 0 {
					if hasMore {
						subtitle = locales.GitGraphSubtitleRecent(count, lanes)
					} else {
						subtitle = locales.GitGraphSubtitleAll(count, lanes)
					}
				}
				display.Text(c, subtitle, display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
				})
			})

			if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
				Size: theme.Small, Title: locales.GitGraphRefresh(), Active: refreshing,
			}).Clicked() {
				app.refreshGitGraph(state)
			}
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
				Size: theme.Small, Title: locales.GitGraphClose(),
			}).Clicked() {
				app.closeGitGraph()
			}
		})

		switch {
		case loading && !loaded:
			app.gitGraphSkeleton(c, tk)
		case errMsg != "":
			app.gitGraphError(c, tk, state, errMsg)
		case len(commits) == 0:
			app.gitGraphEmpty(c, tk)
		default:
			app.gitGraphBody(c, tk, state, commits, graph, hasMore, selected, hover, expanded)
		}
	})
}

// gitGraphSkeleton 是首次加载时的占位。
func (app *ChatApp) gitGraphSkeleton(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Fill().Padding(20, 16).Gap(12).Children(func() {
		for i := 0; i < 10; i++ {
			w := float32(240)
			if i%3 == 0 {
				w = 320
			}
			display.Skeleton(c, display.SkeletonProps{Width: w, Height: 14})
		}
	})
}

// gitGraphEmpty 是空仓库的空态。
func (app *ChatApp) gitGraphEmpty(c *ui.Context, tk *theme.Tokens) {
	ui.Box(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.GitGraph(),
			Title:       locales.GitGraphNoCommits(),
			Description: locales.GitGraphNoCommitsDesc(),
		})
	})
}

// gitGraphError 是加载失败态，提供重试。
func (app *ChatApp) gitGraphError(c *ui.Context, tk *theme.Tokens, state *gitGraphState, msg string) {
	ui.Column(c).Fill().Padding(20).Gap(12).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		display.Icon(c, lucide.AlertCircle(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.Warning)
		display.Text(c, msg, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
		if action.Button(c, locales.GitGraphRetry(), action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
			app.loadGitGraphPage(state, 0, true)
		}
	})
}

// 右列表格的固定宽度。描述列吃掉剩余空间。
const (
	gitGraphDateWidth   float32 = 104
	gitGraphAuthorWidth float32 = 96
	gitGraphHashWidth   float32 = 74
	gitGraphGraphMinW   float32 = 56
)

// gitGraphBody 是主体：左泳道 + 右四列列表，整体一个纵向滚动。
func (app *ChatApp) gitGraphBody(
	c *ui.Context,
	tk *theme.Tokens,
	state *gitGraphState,
	commits []gitgraph.Commit,
	graph gitgraph.Graph,
	hasMore bool,
	selected, hover, expanded string,
) {
	graphWidth := graph.Width + 12
	if graphWidth < gitGraphGraphMinW {
		graphWidth = gitGraphGraphMinW
	}

	scroll := ui.Scroll(c).Vertical().Fill().TrackScroll(&state.Scroll)
	scroll.Children(func() {
		ui.Column(c).FillWidth().Children(func() {
			// 表头
			ui.Row(c).FillWidth().Shrink(0).Height(32).
				BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
				ui.Row(c).Width(graphWidth).Padding(0, 10).AlignItems(ui.Center).Shrink(0).Children(func() {
					display.Text(c, locales.GitGraphColumnGraph(), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})
				ui.Row(c).Grow(1).Basis(0).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Grow(1).Basis(0).Padding(0, 10).AlignItems(ui.Center).Children(func() {
						display.Text(c, locales.GitGraphColumnDescription(), display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					})
					gitGraphHeaderCell(c, tk, locales.GitGraphColumnDate(), gitGraphDateWidth)
					gitGraphHeaderCell(c, tk, locales.GitGraphColumnAuthor(), gitGraphAuthorWidth)
					gitGraphHeaderCell(c, tk, locales.GitGraphColumnCommit(), gitGraphHashWidth)
				})
			})

			// 行区：左侧泳道用一个与行区等高的自绘 Box，右侧每行一个可点 Row。
			ui.Row(c).FillWidth().AlignItems(ui.Start).Children(func() {
				app.gitGraphLanes(c, tk, graph, commits, hover, graphWidth)
				ui.Column(c).Grow(1).Basis(0).Children(func() {
					for i := range commits {
						app.gitGraphRow(c, tk, state, commits[i], selected, expanded)
					}
					if hasMore {
						app.gitGraphLoadMore(c, state)
					}
				})
			})
		})
	})

	// 滚动到底自动翻页。
	app.maybeLoadMoreGitGraph(state, hasMore)
}

// gitGraphHeaderCell 是右列表头的一格。
func gitGraphHeaderCell(c *ui.Context, tk *theme.Tokens, label string, width float32) {
	ui.Row(c).Width(width).Shrink(0).Padding(0, 10).AlignItems(ui.Center).Children(func() {
		display.Text(c, label, display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
		})
	})
}

// gitGraphLanes 自绘全部泳道与节点。
//
// 一个 Box 覆盖整个行区高度，一次 Draw 画出所有线段与圆点：
// 比每行一个自绘元素少得多的开销，也不会在行间留下缝隙。
func (app *ChatApp) gitGraphLanes(
	c *ui.Context,
	tk *theme.Tokens,
	graph gitgraph.Graph,
	commits []gitgraph.Commit,
	hover string,
	width float32,
) {
	rows := len(commits)
	height := float32(rows) * gitGraphRowHeight
	if height <= 0 {
		height = gitGraphRowHeight
	}

	// 悬停高亮：与悬停提交同一链路（线段两端）的提交保持原色，其余降透明。
	// 没有悬停时 highlight 为 nil，全部按正常色画。
	var related map[string]bool
	if hover != "" {
		related = map[string]bool{hover: true}
		for _, line := range graph.Lines {
			if !relatedTo(line.Related, hover) {
				continue
			}
			for _, h := range line.Related {
				related[h] = true
			}
		}
	}

	ui.Box(c).Width(width).Height(height).Shrink(0).Clip().Draw(func(p *ui.Painter, r ui.Rect) {
		ox, oy := r.X, r.Y

		// 线先画、节点后画：线段端点就在圆心，节点底盘（半径 5.5）
		// 自然盖住线头，视觉上是连续的。不要再做「端点外扩」——
		// 那会在链头/链尾露出一小截多余的线头。
		for _, line := range graph.Lines {
			color := laneColor(tk, line.Lane)
			if related != nil && !relatedTo(line.Related, hover) {
				color = fadeColor(color, 0.25)
			} else {
				color = fadeColor(color, 0.85)
			}
			path := (&ui.Path{}).MoveTo(ox+line.X1, oy+line.Y1)
			if line.X1 == line.X2 {
				path.LineTo(ox+line.X2, oy+line.Y2)
			} else {
				path.CubeTo(
					ox+line.CX1, oy+line.CY1,
					ox+line.CX2, oy+line.CY2,
					ox+line.X2, oy+line.Y2,
				)
			}
			p.StrokePath(path, 2, color)
		}

		// 节点圆心必须与线段端点用同一套坐标（graph.Style），
		// 否则线头会偏出圆心 1~2px，看起来像没接上。
		for i := 0; i < rows && i < len(graph.Rows); i++ {
			lane := graph.Rows[i]
			cx := ox + graph.Style.X(lane)
			cy := oy + graph.Style.Y(i)

			// 先铺一圈背景色底盘，再画实心节点：交叉处看起来是「压在上面」。
			// 反过来用描边会在圆内部留一圈背景色，节点变成甜甜圈。
			p.FillPath((&ui.Path{}).Circle(cx, cy, 5.5), tk.BgContainer)

			color := laneColor(tk, lane)
			if related != nil && !related[commits[i].Hash] {
				color = fadeColor(color, 0.35)
			}
			p.FillPath((&ui.Path{}).Circle(cx, cy, 4), color)
		}
	})
}

// gitGraphRow 是右侧一行的提交。
func (app *ChatApp) gitGraphRow(
	c *ui.Context,
	tk *theme.Tokens,
	state *gitGraphState,
	commit gitgraph.Commit,
	selected, expanded string,
) {
	isSelected := commit.Hash == selected
	isExpanded := commit.Hash == expanded

	row := ui.ButtonBase(c).FillWidth().Height(gitGraphRowHeight).
		AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if isSelected {
		row.Background(tk.FillSecondary)
	}
	if row.Hovered() {
		if !isSelected {
			row.Background(tk.FillTertiary)
		}
		app.setGitGraphHover(state, commit.Hash)
	}

	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			// 描述列：引用标签 + 主题 + 合并图标
			ui.Row(c).Grow(1).Basis(0).Padding(0, 10).AlignItems(ui.Center).Gap(6).Children(func() {
				for _, ref := range commit.Refs {
					app.gitGraphRefTag(c, tk, ref)
				}
				subject := commit.Subject
				if subject == "" {
					subject = commit.ShortHash()
				}
				display.Text(c, subject, display.TextProps{FontSize: FontSmall, Rows: 1})
				if len(commit.Parents) > 1 {
					display.Icon(c, lucide.GitMerge(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextTertiary)
				}
			})

			author := commit.AuthorName
			if author == "" {
				author = "-"
			}
			gitGraphCell(c, formatCommitTime(commit.AuthoredAt), gitGraphDateWidth)
			gitGraphCell(c, author, gitGraphAuthorWidth)
			gitGraphCellCode(c, commit.ShortHash(), gitGraphHashWidth)
		})
	})

	if row.Clicked() {
		app.mu.Lock()
		state.SelectedHash = commit.Hash
		if state.ExpandedHash == commit.Hash {
			state.ExpandedHash = ""
		} else {
			state.ExpandedHash = commit.Hash
		}
		app.mu.Unlock()
	}

	if isExpanded {
		app.gitGraphDetail(c, tk, commit)
	}
}

// gitGraphCell 是右列表格的一个普通单元格。
func gitGraphCell(c *ui.Context, text string, width float32) {
	ui.Row(c).Width(width).Shrink(0).Padding(0, 10).AlignItems(ui.Center).Children(func() {
		display.Text(c, text, display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
		})
	})
}

// gitGraphCellCode 是等宽形式（短哈希）。
func gitGraphCellCode(c *ui.Context, text string, width float32) {
	ui.Row(c).Width(width).Shrink(0).Padding(0, 10).AlignItems(ui.Center).Children(func() {
		display.Text(c, text, display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary, Rows: 1, Code: true,
		})
	})
}

// gitGraphRefTag 是提交上的一个引用标签（HEAD / 分支 / 标签 / 远端分支）。
func (app *ChatApp) gitGraphRefTag(c *ui.Context, tk *theme.Tokens, ref gitgraph.Ref) {
	color := display.TagGray
	icon := lucide.GitBranch()
	switch ref.Kind {
	case gitgraph.RefHead:
		color = display.TagBlue
	case gitgraph.RefTag:
		color = display.TagGreen
		icon = lucide.Tag()
	case gitgraph.RefRemote:
		icon = lucide.Cloud()
	}
	name := ref.Name
	if len(name) > 28 {
		name = name[:25] + "..."
	}
	display.Tag(c, name, display.TagProps{
		Size:    theme.Small,
		Color:   color,
		Variant: display.TagBorderless,
		Icon:    icon,
	})
}

// gitGraphDetail 是提交详情区（点击行展开）。
func (app *ChatApp) gitGraphDetail(c *ui.Context, tk *theme.Tokens, commit gitgraph.Commit) {
	ui.Column(c).FillWidth().Padding(10, 14).Gap(6).
		Background(tk.FillQuaternary).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		detailRow := func(label, value string, code bool) {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
				ui.Row(c).Width(64).Shrink(0).Children(func() {
					display.Text(c, label, display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})
				display.Text(c, value, display.TextProps{
					FontSize: FontCaption, Rows: 2, Code: code,
				})
			})
		}
		detailRow(locales.GitGraphColumnCommit(), commit.Hash, true)
		parents := "-"
		if len(commit.Parents) > 0 {
			parents = ""
			for i, p := range commit.Parents {
				if i > 0 {
					parents += ", "
				}
				parents += gitgraph.ShortHash(p)
			}
		}
		detailRow(locales.GitGraphDetailParents(), parents, true)
		detailRow(locales.GitGraphColumnAuthor(), commit.AuthorName, false)
		detailRow(locales.GitGraphColumnDate(), formatCommitTime(commit.AuthoredAt), false)
	})
}

// gitGraphLoadMore 是列表末尾的「加载更多」按钮（滚动不动时用）。
func (app *ChatApp) gitGraphLoadMore(c *ui.Context, state *gitGraphState) {
	ui.Row(c).FillWidth().Height(44).Padding(0, 12).AlignItems(ui.Center).Children(func() {
		app.mu.Lock()
		loading := state.Loading
		at := len(state.Commits)
		app.mu.Unlock()

		label := locales.GitGraphLoadMore()
		if loading {
			label = locales.GitGraphLoading()
		}
		btn := action.Button(c, label, action.ButtonProps{
			Variant: action.Default, Size: theme.Middle,
		}).FillWidth()
		if loading {
			btn.Disabled(true)
		}
		if btn.Clicked() && !loading {
			app.loadGitGraphPage(state, at, false)
		}
	})
}

// setGitGraphHover 记录悬停提交，供泳道高亮使用。
func (app *ChatApp) setGitGraphHover(state *gitGraphState, hash string) {
	app.mu.Lock()
	if state.HoverHash != hash {
		state.HoverHash = hash
	}
	app.mu.Unlock()
}

// laneColor 取泳道配色，循环使用四档彩色。
//
// 刻意不用 tk.Primary：它在深色主题是白色、浅色主题是近黑，
// 拿它当泳道色会让主分支画成一条白线/黑线，既不像原版的彩色轨道，
// 也会和背景糊在一起。这里用真实有色彩的四档语义色。
func laneColor(tk *theme.Tokens, lane int) ui.Color {
	palette := [...]ui.Color{tk.Info, tk.Purple, tk.Success, tk.Warning}
	return palette[((lane%len(palette))+len(palette))%len(palette)]
}

func relatedTo(related []string, hash string) bool {
	for _, h := range related {
		if h == hash {
			return true
		}
	}
	return false
}

// formatCommitTime 把提交时间格式化成「月-日 时:分」，与原版一致的展示精度。
func formatCommitTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("01-02 15:04")
}
