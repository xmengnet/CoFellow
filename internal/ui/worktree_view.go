package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/worktree"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件承担 Git worktree 的桌面入口：
//   - 草稿态勾选「在新 worktree 中运行」并在首条消息时创建 worktree；
//   - 项目菜单里的 Worktrees 管理弹窗（查看 / 打开 / 删除）；
//
// 核心心智（对齐原版 docs/git/worktree.md §1.1）：
// **worktree 不是新项目，它只是会话的 cwd。** 项目身份、记忆、权限规则
// 仍挂在源仓库；这里只负责把目录准备好并把会话指过去。

// DraftWorktreeEnabled 记录草稿态「在新 worktree 中运行」的勾选。
// 纯内存：与正文草稿一样，切走再切回来不强制保留（避免用户忘了自己勾过）。
// 通过 ChatApp 字段暴露而非局部变量，是因为渲染与提交跨越两帧。
//
// 见 ChatApp.DraftWorktree。

// worktreeRootFor 返回受管 worktree 的根目录（~/.cofellow/worktrees）。
// 与实际数据根目录一致：用 AppHome 而不是硬编码路径。
func worktreeRootFor() string {
	return filepath.Join(config.AppHome(), "worktrees")
}

// projectWorktreeLayout 返回某个项目下的受管布局。
//
// 按项目哈希分目录：同一个仓库的 worktree 聚在一起，也与项目记忆哈希同源，
// 管理弹窗里不会混入其它仓库的 worktree。
func projectWorktreeLayout(projectPath string) worktree.Layout {
	return worktree.Layout{
		Root: filepath.Join(worktreeRootFor(), store.ComputeProjectHash(projectPath)),
	}
}

// canUseWorktreeFor 判断项目目录是否可用于创建 worktree（必须是 Git 仓库）。
// 用短超时（git 探测失败时要快速回落，不阻塞 UI 线程）。
func canUseWorktreeFor(projectPath string) bool {
	if strings.TrimSpace(projectPath) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return worktree.IsGitRepo(ctx, projectPath)
}

// CreateDraftWorktree 为草稿任务准备一个 worktree，返回创建结果（路径 + git 输出）。
//
// 调用时机：首条消息提交前（草稿态提交路径）。失败返回错误，调用方据此
// 阻止提交——不能先建会话再报错，否则会留一个 cwd 不存在的任务。
func (app *ChatApp) CreateDraftWorktree(projectPath, ref string) (*worktree.CreateResult, error) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil, fmt.Errorf("worktree 需要一个项目目录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	layout := projectWorktreeLayout(projectPath)
	target, err := worktree.Allocate(ctx, layout.ManagedRoot(""), worktree.RepoName(projectPath))
	if err != nil {
		return nil, fmt.Errorf("分配 worktree 目录失败: %w", err)
	}

	result, err := worktree.Create(ctx, worktree.CreateOptions{
		RepoRoot:     projectPath,
		Target:       target,
		Ref:          ref,
		CopyIncluded: true,
	})
	if err != nil {
		// 失败时把已占用的 bucket 清掉，不留「半套目录」。
		_ = os.RemoveAll(filepath.Dir(target))
		return nil, err
	}
	return result, nil
}

// worktreeCreationLog 把创建输出整理成会话开头「已创建 worktree」卡片的正文。
//
// 首尾两行由应用补上（git 自己只输出中间两行），与用户看到的执行过程一致：
//
//	[info] Starting worktree creation
//	Preparing worktree (detached HEAD abc1234)
//	HEAD is now at abc1234 <subject>
//	Worktree created at /path/to/worktree
func worktreeCreationLog(result *worktree.CreateResult) string {
	if result == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("[info] Starting worktree creation\n")
	if out := strings.TrimRight(result.Output, "\n"); out != "" {
		b.WriteString(out)
		b.WriteString("\n")
	}
	b.WriteString("Worktree created at ")
	b.WriteString(result.Path)
	b.WriteString("\n")
	return b.String()
}

// ApplyWorktreeToSession 把刚创建的 worktree 写进会话的 cwd 与归属。
//
// 三个字段分别是：WorkspacePath = worktree cwd（工具/终端/Git 面板），
// ProjectRoot = 源仓库（记忆与项目设置），WorktreeRoot = worktree 根（标识反查）；
// WorktreeLog 保存创建输出，供会话开头回放「已创建 worktree」卡片。
func (app *ChatApp) ApplyWorktreeToSession(sess *session.Session, projectRoot, worktreePath, creationLog string) {
	if sess == nil {
		return
	}
	sess.WorkspacePath = worktreePath
	sess.ApplyWorktreePlacement(projectRoot, worktreePath)
	sess.WorktreeLog = creationLog
}

// renderDraftWorktreeToggle 渲染草稿输入卡头部的 worktree 开关（单行，紧贴右端）。
//
// 只有「归属 Git 项目」时才出现：非项目/非 Git 目录隐藏（worktree 无所依附）。
//
// 形态对齐原版 WorktreeToggle：圆角胶囊内「16px 方框 + worktree」，默认弱文字色，
// 悬停整块出现弱填充，勾选时方框实心并显示对勾。旧实现用「新 worktree」实心 chip
// 加对勾字符自成一排，比左侧项目/分支重一档，头部因此看起来比原版脏。
func (app *ChatApp) renderDraftWorktreeToggle(c *ui.Context, tk *theme.Tokens) {
	if !app.composerHasProject() {
		return
	}
	_, workspacePath := app.draftProjectContext()
	if !canUseWorktreeFor(workspacePath) {
		return
	}

	toggle := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 8).
		Radius(composerControlHeight / 2).AlignItems(ui.Center).Gap(8).
		Cursor(ui.CursorPointer).Label("切换到新 worktree 运行")
	if toggle.Hovered() {
		toggle.Background(tk.FillTertiary)
	}
	overlay.Tooltip(c, toggle, "在新的 worktree 中运行：创建独立副本，与本地并行工作",
		overlay.TooltipProps{Placement: overlay.Top})
	toggle.Children(func() {
		box := ui.Box(c).Size(16, 16).Radius(4).Shrink(0).
			AlignItems(ui.Center).Justify(ui.Center)
		if app.DraftWorktree {
			box.Background(tk.Primary)
		} else {
			// 深色主题 BorderSecondary 与 BgElevated 同为 #1a1a1a，直接用它画框等于没画
			// （规范 §8 已提示这一条）。这里用弱文字色压到 45% 透明度，得到可见但不抢眼的框线。
			box.Border(1, tk.TextTertiary.Alpha(0.45))
		}
		box.Children(func() {
			if app.DraftWorktree {
				display.Icon(c, lucide.Check(), display.IconProps{Size: 11}).TextColor(tk.PrimaryForeground)
			}
		})
		display.Text(c, "worktree", display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
	})
	if toggle.Clicked() {
		app.DraftWorktree = !app.DraftWorktree
	}
}

// renderWorktreeManagerEntry 在项目右键菜单里提供「Worktrees…」入口的条件判断。
// 非 Git 项目不显示（与 worktree 入口同一门槛）。
func (app *ChatApp) canManageWorktrees(projectPath string) bool {
	return canUseWorktreeFor(projectPath)
}

// WorktreeEntry 是管理弹窗里的一行（渲染所需的只读事实）。
type WorktreeEntry struct {
	Path     string
	Head     string
	Branch   string
	Detached bool
	Dirty    bool
	// TaskCount 是当前已知的、cwd 落在这个 worktree 里的会话数。
	TaskCount int
	// Managed 表示它位于本应用的受管布局内（否则不提供删除）。
	Managed bool
}

// ListProjectWorktrees 列出某个项目下由本应用管理的 worktree（不含主 checkout）。
func (app *ChatApp) ListProjectWorktrees(projectPath string) ([]WorktreeEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	all, err := worktree.List(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	layout := projectWorktreeLayout(projectPath)

	// 统计每个 worktree 里的会话数（按 WorkspacePath 前缀匹配）。
	sessions := app.sessionMetasForWorktreeCount()
	out := make([]WorktreeEntry, 0, len(all))
	for _, wt := range all {
		// 跳过主 checkout：管理弹窗只列「新建出来的工作树」。
		if filepath.Clean(wt.Path) == filepath.Clean(projectPath) {
			continue
		}
		entry := WorktreeEntry{
			Path:      wt.Path,
			Head:      wt.Head,
			Branch:    wt.Branch,
			Detached:  wt.Detached,
			Managed:   layout.IsManaged(wt.Path),
			TaskCount: countSessionsUnder(sessions, wt.Path),
		}
		out = append(out, entry)
	}
	return out, nil
}

// sessionMetasForWorktreeCount 返回用于统计会话数的元数据（辅助对话也算，它同样占用 cwd）。
func (app *ChatApp) sessionMetasForWorktreeCount() []session.SessionMeta {
	app.mu.Lock()
	store := app.SessionStore
	app.mu.Unlock()
	if store == nil {
		return nil
	}
	// 用包含辅助对话的完整列表：辅助对话与父任务共用 cwd，也应计入占用。
	metas, err := store.ListSessionsIncludingSideChats()
	if err != nil {
		return nil
	}
	return metas
}

// countSessionsUnder 统计 WorkspacePath 落在 path 前缀内的会话。
func countSessionsUnder(metas []session.SessionMeta, path string) int {
	clean := filepath.Clean(path) + string(filepath.Separator)
	count := 0
	for _, m := range metas {
		if strings.HasPrefix(filepath.Clean(m.WorkspacePath)+string(filepath.Separator), clean) {
			count++
		}
	}
	return count
}

// RemoveProjectWorktree 删除一个受管 worktree。
//
// 有多条会话使用它时拒绝删除：那些任务的 cwd 会变成不存在的目录，
// 变成只读残留（原版 §3.11 同一语义）。无任务时才允许强制删除残留。
func (app *ChatApp) RemoveProjectWorktree(projectPath, worktreePath string) error {
	layout := projectWorktreeLayout(projectPath)
	if !layout.IsManaged(worktreePath) {
		return fmt.Errorf("只能删除由本应用创建的 worktree")
	}
	metas := app.sessionMetasForWorktreeCount()
	if used := countSessionsUnder(metas, worktreePath); used > 0 {
		return fmt.Errorf("仍有 %d 个任务在使用这个 worktree，请先删除或归档它们", used)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// 无任务使用：即使有未提交改动也允许删除（确认由调用方 UI 负责）。
	return worktree.Remove(ctx, projectPath, worktreePath, true)
}

// renderWorktreeManager 渲染 Worktrees 管理弹窗。
//
// 极简实现：列表 + 「删除」按钮；不做「打开任务 / 在编辑器中打开」这类平台集成，
// 避免引入文件管理器调用与跨平台差异。
func (app *ChatApp) renderWorktreeManager(c *ui.Context, tk *theme.Tokens) {
	if !app.WorktreeManagerOpen {
		return
	}
	projectPath := app.WorktreeManagerProjectPath

	appModal(c, &app.WorktreeManagerOpen, 620, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.GitBranch(), display.IconProps{Size: 16}).TextColor(tk.Primary)
				display.Text(c, "Worktrees", display.TextProps{FontSize: FontTitle, Strong: true})
			})
			display.Text(c, projectPath, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
			})

			entries, err := app.ListProjectWorktrees(projectPath)
			if err != nil {
				display.Text(c, "读取失败："+err.Error(), display.TextProps{
					Type: display.TextDanger, FontSize: FontSmall,
				})
				return
			}
			if len(entries) == 0 {
				display.Text(c, "还没有 worktree。在新建任务时勾选「worktree」即可创建。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				return
			}

			ui.Scroll(c).Vertical().MaxHeight(360).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, e := range entries {
						entry := e
						ui.Column(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadius).
							Background(tk.FillTertiary).Gap(2).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								display.Text(c, filepath.Base(filepath.Dir(entry.Path))+"/"+filepath.Base(entry.Path),
									display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
								name := entry.Branch
								if name == "" {
									name = "detached"
								}
								display.Tag(c, name, display.TagProps{Size: theme.Small, Color: display.TagGray})
								if entry.TaskCount > 0 {
									display.Tag(c, fmt.Sprintf("%d 个任务", entry.TaskCount),
										display.TagProps{Size: theme.Small, Color: display.TagBlue})
								}
								ui.Spacer(c)
								if entry.Managed {
									del := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
										Background(tk.FillSecondary).Cursor(ui.CursorPointer).
										Label("删除 worktree " + entry.Path)
									if del.Hovered() {
										del.Background(tk.Fill)
									}
									del.Children(func() {
										display.Text(c, "删除", display.TextProps{FontSize: FontCaption})
									})
									if del.Clicked() {
										if err := app.RemoveProjectWorktree(projectPath, entry.Path); err != nil {
											app.mu.Lock()
											app.StatusMessage = "删除失败: " + err.Error()
											app.mu.Unlock()
										} else {
											app.mu.Lock()
											app.StatusMessage = "已删除 worktree"
											app.mu.Unlock()
										}
										app.dispatchUI(func() {})
									}
								}
							})
							display.Text(c, entry.Path, display.TextProps{
								Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
							})
						})
					}
				})
			})
		})
	})
	_ = choice.Switch
}
