package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/worktree"
	"liyp.cc/cofellow/locales"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件承担 Git worktree 的桌面入口：
//   - 草稿态勾选「在新 worktree 中运行」并在首条消息时创建 worktree；
//   - 项目菜单里的 Worktrees 管理弹窗（设备级列表 / 删除）；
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
// 按项目哈希分目录：同一个仓库的 worktree 聚在一起，也与项目记忆哈希同源。
// 管理弹窗是设备级的，会把所有项目哈希目录一起扫描。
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
// 创建流程与 Web 端共用 worktree.CreateManaged，保证目录、清理与文案一致。
func (app *ChatApp) CreateDraftWorktree(projectPath, ref string) (*worktree.CreateResult, error) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil, fmt.Errorf("%s", locales.WorktreeNeedsProjectDir())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return worktree.CreateManaged(ctx, projectWorktreeLayout(projectPath), projectPath, ref)
}

// CreateForkWorktree 为「在新 worktree 中分叉」创建 worktree：
// 从父任务执行目录检出，并带入未提交改动。
//
// 与 CreateDraftWorktree 的差别：检出源是父 cwd（可能本身是 worktree），
// 且带入父目录的未提交改动（原版 docs/git/worktree.md §3.6）。
// 受管目录仍按项目主目录分组，保证管理弹窗能按项目找到它。
func (app *ChatApp) CreateForkWorktree(parentCwd, projectRoot string) (*worktree.CreateResult, error) {
	parentCwd = strings.TrimSpace(parentCwd)
	projectRoot = strings.TrimSpace(projectRoot)
	if projectRoot == "" {
		return nil, fmt.Errorf("%s", locales.WorktreeNeedsProjectDir())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return worktree.CreateManagedWithOptions(ctx, projectWorktreeLayout(projectRoot), worktree.CreateManagedOptions{
		RepoRoot:     parentCwd,
		CarryChanges: true,
	})
}

// worktreeCreationLog 把创建输出整理成会话开头「已创建 worktree」卡片的正文。
func worktreeCreationLog(result *worktree.CreateResult) string {
	return worktree.CreationLog(result)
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
		Cursor(ui.CursorPointer).Label(locales.WorktreeToggleLabel())
	if toggle.Hovered() {
		toggle.Background(tk.FillTertiary)
	}
	overlay.Tooltip(c, toggle, locales.WorktreeToggleTooltip(),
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

// canManageWorktrees 在项目右键菜单里提供「Worktrees…」入口的条件判断。
// 非 Git 项目不显示（与 worktree 入口同一门槛）；弹窗内容是设备级的。
func (app *ChatApp) canManageWorktrees(projectPath string) bool {
	return canUseWorktreeFor(projectPath)
}

// WorktreeEntry 是管理弹窗里的一行（设备级扫描 + 会话归属的只读视图）。
type WorktreeEntry struct {
	Path          string
	SourceRepo    string
	ProjectID     string
	ProjectName   string
	RepoName      string
	Bucket        string
	Head          string
	Subject       string
	Branch        string
	Detached      bool
	Missing       bool
	SourceMissing bool
	// Incomplete 表示目录还在但 .git 已没了（上次删除没删干净）。
	Incomplete bool
	// TaskCount 是当前已知的、cwd 落在这个 worktree 里的会话数。
	TaskCount int
	// TaskID / TaskTitle 是使用它的任务里创建最早的一个（原版用它当主标题与「打开任务」目标）。
	TaskID    string
	TaskTitle string
	// Dirty / DirtyCount 是未提交改动；原版列表的「有改动」标签。
	Dirty      bool
	DirtyCount int
	// Size 是目录占用估算（字节）。
	Size int64
}

// ListManagedWorktrees 扫描本机受管根下的全部 worktree（含遗留项）。
//
// 与原版 §3.10 一致：管理面按设备而不是按项目；归属项目来自任务或源仓库匹配，
// 都匹配不到时归入「未关联项目」，仍然可见、可删。
func (app *ChatApp) ListManagedWorktrees() ([]WorktreeEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	projects := app.worktreeProjects()
	repoRoots := make([]string, 0, len(projects))
	for _, p := range projects {
		if p == nil {
			continue
		}
		if strings.TrimSpace(p.Path) != "" {
			repoRoots = append(repoRoots, p.Path)
		}
	}
	scanned, err := worktree.ScanManaged(ctx, worktreeRootFor(), repoRoots)
	if err != nil {
		return nil, err
	}
	metas := app.sessionMetasForWorktreeCount()
	out := make([]WorktreeEntry, 0, len(scanned))
	for _, m := range scanned {
		entry := WorktreeEntry{
			Path:          m.Path,
			SourceRepo:    m.SourceRepo,
			RepoName:      m.RepoName,
			Bucket:        m.Bucket,
			Head:          m.Head,
			Subject:       m.Subject,
			Branch:        m.Branch,
			Detached:      m.Detached,
			Missing:       m.Missing,
			SourceMissing: m.SourceMissing,
			Incomplete:    m.Incomplete,
			Dirty:         m.Dirty,
			DirtyCount:    m.DirtyCount,
			Size:          m.Size,
		}
		entry.TaskCount, entry.TaskID, entry.TaskTitle = collectWorktreeSessions(metas, m.Path)
		entry.ProjectID, entry.ProjectName = worktreeOwnerProject(m, projects, metas)
		out = append(out, entry)
	}
	return out, nil
}

// worktreeProjects 读取项目实体列表；侧栏尚未加载时回落到项目表。
func (app *ChatApp) worktreeProjects() []*ProjectItem {
	app.mu.Lock()
	projects := app.Projects
	projectStore := app.ProjectStore
	app.mu.Unlock()
	if len(projects) > 0 {
		return projects
	}
	if projectStore == nil {
		return nil
	}
	list, err := projectStore.ListProjects()
	if err != nil {
		return nil
	}
	return list
}

// worktreeOwnerProject 推导 worktree 的归属项目。
//
// 顺序与原版一致：先看使用它的任务（project_id 是权威），没有任务时看源仓库
// 与哪个项目绑定，最后按受管目录的哈希兜底。都找不到时归入「未关联项目」。
func worktreeOwnerProject(m worktree.Managed, projects []*ProjectItem, metas []session.SessionMeta) (string, string) {
	for i := range metas {
		if !pathWithin(m.Path, metas[i].WorkspacePath) {
			continue
		}
		pid := strings.TrimSpace(metas[i].ProjectID)
		if pid == "" {
			continue
		}
		for _, p := range projects {
			if p != nil && p.ID == pid {
				return p.ID, p.Name
			}
		}
		return pid, pid
	}
	if m.SourceRepo != "" {
		for _, p := range projects {
			if p != nil && (pathWithin(p.Path, m.SourceRepo) || pathWithin(m.SourceRepo, p.Path)) {
				return p.ID, p.Name
			}
		}
		hash := store.ComputeProjectHash(m.SourceRepo)
		for _, p := range projects {
			if p != nil && store.ComputeProjectHash(p.Path) == hash {
				return p.ID, p.Name
			}
		}
	}
	return "", locales.WorktreeUnassignedProject()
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

// collectWorktreeSessions 统计 cwd 落在这个 worktree 里的任务数，
// 并返回创建最早的任务（ID + 标题）；都为空时用任务数兜底当标题。
func collectWorktreeSessions(metas []session.SessionMeta, path string) (int, string, string) {
	count := 0
	taskID := ""
	title := ""
	var earliest time.Time
	for i := range metas {
		if !pathWithin(path, metas[i].WorkspacePath) {
			continue
		}
		count++
		if count == 1 || (!metas[i].CreatedAt.IsZero() && (earliest.IsZero() || metas[i].CreatedAt.Before(earliest))) {
			taskID = metas[i].ID
			title = metas[i].Title
			earliest = metas[i].CreatedAt
		}
	}
	if title == "" && count > 0 {
		title = locales.WorktreeHistoryTasks(count)
	}
	return count, taskID, title
}

// pathWithin 判断 path 是否等于 root 或位于 root 之下。
func pathWithin(root, path string) bool {
	root = filepath.Clean(strings.TrimSpace(root))
	path = filepath.Clean(strings.TrimSpace(path))
	if root == "" || root == "." || path == "" || path == "." {
		return false
	}
	if path == root {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

// RefreshWorktreeManager 异步重新扫描受管根并刷新管理弹窗。
//
// 扫描要为每个 worktree 跑 git，不能放在渲染路径上；重复点击时复用进行中的加载。
func (app *ChatApp) RefreshWorktreeManager() {
	app.mu.Lock()
	if app.WorktreeManagerLoading {
		app.mu.Unlock()
		return
	}
	app.WorktreeManagerLoading = true
	app.WorktreeManagerErr = ""
	app.mu.Unlock()

	go func() {
		entries, err := app.ListManagedWorktrees()
		app.dispatchUI(func() {
			app.mu.Lock()
			app.WorktreeManagerLoading = false
			app.WorktreeManagerLoaded = true
			if err != nil {
				app.WorktreeManagerErr = err.Error()
			} else {
				app.WorktreeManagerEntries = entries
				app.WorktreeManagerErr = ""
			}
			app.mu.Unlock()
		})
	}()
}

// ensureWorktreeManagerLoaded 首次进入设置页时触发一次扫描。
//
// 设置页每帧都会调用它，因此加载失败也记为「已加载」，避免每帧重复扫描；
// 用户可以用刷新按钮重试。
func (app *ChatApp) ensureWorktreeManagerLoaded() {
	app.mu.Lock()
	loaded := app.WorktreeManagerLoaded
	loading := app.WorktreeManagerLoading
	app.mu.Unlock()
	if !loaded && !loading {
		app.RefreshWorktreeManager()
	}
}

// startDeleteWorktree 在后台删除一个受管 worktree。
//
// 对齐原版 §3.11：有任务使用也允许删除，任务保留但变为只读；是否丢弃未提交
// 改动由弹窗里的确认文案负责告知。删除过程不阻塞 UI。
func (app *ChatApp) startDeleteWorktree(entry WorktreeEntry) {
	app.mu.Lock()
	if app.WorktreeManagerDeleting {
		app.mu.Unlock()
		return
	}
	app.WorktreeManagerDeleting = true
	app.WorktreeManagerConfirmPath = ""
	app.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := worktree.RemoveManaged(ctx, worktree.Managed{
			Path:          entry.Path,
			SourceRepo:    entry.SourceRepo,
			SourceMissing: entry.SourceMissing,
			Missing:       entry.Missing,
			Incomplete:    entry.Incomplete,
		})
		app.dispatchUI(func() {
			if err == nil {
				app.closeTerminalsForWorkspace(entry.Path)
			}
			app.mu.Lock()
			app.WorktreeManagerDeleting = false
			if err != nil {
				app.StatusMessage = locales.WorktreeDeleteFailed() + err.Error()
			} else {
				app.StatusMessage = locales.WorktreeDeleted()
			}
			app.mu.Unlock()
			app.RefreshWorktreeManager()
		})
	}()
}

// worktreeDeleteWarning 生成删除确认文案（原版按「有无任务 / 有无改动」分级提示）。
func worktreeDeleteWarning(entry WorktreeEntry) string {
	switch {
	case entry.Missing:
		return locales.WorktreeWarnMissing()
	case entry.Incomplete:
		return locales.WorktreeWarnIncomplete()
	case entry.SourceMissing:
		return locales.WorktreeWarnSourceMissing()
	case entry.TaskCount > 0 && entry.Dirty:
		return locales.WorktreeWarnTasksDirty(entry.TaskCount, entry.DirtyCount)
	case entry.TaskCount > 0:
		return locales.WorktreeWarnTasks(entry.TaskCount)
	case entry.Dirty:
		return locales.WorktreeWarnDirty(entry.DirtyCount)
	default:
		return locales.WorktreeWarnDefault()
	}
}

// worktreeGroup 是管理弹窗里的项目分组。
type worktreeGroup struct {
	// Key 是稳定分组键（项目 ID，或未关联项目的固定哨兵）。
	Key string
	// Name 是展示名（随界面语言）。
	Name string
	// Unassigned 标记「未关联项目」分组，排序时固定排最后。
	Unassigned bool
	Entries    []WorktreeEntry
}

// groupWorktreeEntries 按归属项目分组，「未关联项目」固定排在最后。
func groupWorktreeEntries(entries []WorktreeEntry) []worktreeGroup {
	index := make(map[string]int)
	groups := make([]worktreeGroup, 0, 4)
	for _, entry := range entries {
		key := entry.ProjectID
		if key == "" {
			key = entry.ProjectName
		}
		name := entry.ProjectName
		unassigned := false
		if key == "" {
			key = "\x00unassigned"
			name = locales.WorktreeUnassignedProject()
			unassigned = true
		}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, worktreeGroup{Key: key, Name: name, Unassigned: unassigned})
		}
		groups[i].Entries = append(groups[i].Entries, entry)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].Unassigned {
			return false
		}
		if groups[j].Unassigned {
			return true
		}
		return groups[i].Name < groups[j].Name
	})
	return groups
}

// renderWorktreeManager 渲染设备级 Worktrees 管理弹窗。
//
// 列表包含所有项目的受管 worktree 与遗留项；数据由 RefreshWorktreeManager
// 异步加载，渲染只读缓存，避免每帧启动 git 进程。
func (app *ChatApp) renderWorktreeManager(c *ui.Context, tk *theme.Tokens) {
	if !app.WorktreeManagerOpen {
		return
	}

	appModal(c, &app.WorktreeManagerOpen, 680, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.GitBranch(), display.IconProps{Size: 16}).TextColor(tk.Primary)
				display.Text(c, "Worktrees", display.TextProps{FontSize: FontTitle, Strong: true})
				display.Text(c, locales.WorktreeAllProjects(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
				ui.Spacer(c)
				refresh := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.FillSecondary).Cursor(ui.CursorPointer).Label(locales.SettingsWorktreesRefreshList())
				if refresh.Hovered() {
					refresh.Background(tk.Fill)
				}
				refresh.Children(func() {
					display.Text(c, locales.CommonRefresh(), display.TextProps{FontSize: FontCaption})
				})
				if refresh.Clicked() {
					app.RefreshWorktreeManager()
				}
			})

			if app.WorktreeManagerLoading {
				display.Text(c, locales.SettingsWorktreesScanning(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
				return
			}
			if app.WorktreeManagerErr != "" {
				display.Text(c, locales.SettingsWorktreesReadFailed()+app.WorktreeManagerErr, display.TextProps{
					Type: display.TextDanger, FontSize: FontSmall,
				})
				return
			}
			if len(app.WorktreeManagerEntries) == 0 {
				display.Text(c, locales.SettingsWorktreesEmpty(),
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				return
			}

			ui.Scroll(c).Vertical().MaxHeight(420).FillWidth().Children(func() {
				settingsListCard(c, tk, nil, func() {
					app.renderWorktreeGroups(c, tk, app.WorktreeManagerEntries)
				})
			})
		})
	})
	_ = choice.Switch
}

// renderWorktreeGroups 渲染按项目分组的 worktree 列表（不含滚动容器与卡片外壳）。
//
// 弹窗与设置页共用：分组规则、行内容、删除确认都只在这里维护一份。调用方负责
// 用 settingsListCard 包一层描边卡片；这里只铺「组头 + 行 + 分隔线」。
func (app *ChatApp) renderWorktreeGroups(c *ui.Context, tk *theme.Tokens, entries []WorktreeEntry) {
	groups := groupWorktreeEntries(entries)
	for gi, group := range groups {
		if gi > 0 {
			settingsCardDivider(c, tk)
		}
		// 组头：项目名 + 数量，作为卡片内的分区标题。
		ui.Row(c).FillWidth().Padding(10, settingsRowPaddingX).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Text(c, group.Name, display.TextProps{
				FontSize: FontSmall, Strong: true, Type: display.TextSecondary, Rows: 1,
			})
			display.Text(c, locales.WorktreeGroupCount(len(group.Entries)), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
		for i, entry := range group.Entries {
			if i > 0 {
				settingsCardDivider(c, tk)
			}
			app.renderWorktreeRow(c, tk, entry)
		}
	}
}

// worktreeSmallButton 是管理列表里的紧凑文字按钮。
func worktreeSmallButton(c *ui.Context, tk *theme.Tokens, label, text string) ui.Element {
	btn := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
		Background(tk.FillSecondary).Cursor(ui.CursorPointer).Label(label)
	if btn.Hovered() {
		btn.Background(tk.Fill)
	}
	btn.Children(func() {
		display.Text(c, text, display.TextProps{FontSize: FontCaption})
	})
	return btn
}

// formatWorktreeSize 把字节数格式化成管理列表的占用估算。
func formatWorktreeSize(size int64) string {
	if size <= 0 {
		return "0 B"
	}
	const unit = int64(1024)
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := unit, 0
	for n := size / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(size)/float64(div), "KMGTPE"[exp])
}

// openWorktreeTask 打开使用该 worktree 的最早任务（设置页/弹窗都先收起）。
func (app *ChatApp) openWorktreeTask(entry WorktreeEntry) {
	if entry.TaskID == "" {
		return
	}
	app.WorktreeManagerOpen = false
	app.CloseSettings()
	app.SelectSession(entry.TaskID)
}

// renderWorktreeRow 渲染一行 worktree：标题、分支、路径、操作与删除确认。
//
// 行本身不再自带灰底卡片，而是列表卡片内的一行：悬停高亮，行间由调用方插分隔线。
func (app *ChatApp) renderWorktreeRow(c *ui.Context, tk *theme.Tokens, entry WorktreeEntry) {
	row := ui.Column(c).FillWidth().Padding(10, settingsRowPaddingX).Gap(3)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			title := entry.TaskTitle
			if title == "" {
				title = entry.RepoName + " · " + entry.Bucket
			}
			display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			if entry.Missing {
				display.Tag(c, locales.WorktreeTagMissing(), display.TagProps{Size: theme.Small, Color: display.TagGray})
			}
			if entry.Incomplete {
				display.Tag(c, locales.WorktreeTagIncomplete(), display.TagProps{Size: theme.Small, Color: display.TagGray})
			}
			if entry.SourceMissing {
				display.Tag(c, locales.WorktreeTagSourceMissing(), display.TagProps{Size: theme.Small, Color: display.TagRed})
			}
			if entry.TaskCount > 0 {
				display.Tag(c, locales.WorktreeTagTaskCount(entry.TaskCount),
					display.TagProps{Size: theme.Small, Color: display.TagBlue})
			} else {
				display.Tag(c, locales.WorktreeTagNoTasks(), display.TagProps{Size: theme.Small, Color: display.TagGray})
			}
			if entry.Dirty {
				display.Tag(c, locales.WorktreeTagDirty(entry.DirtyCount),
					display.TagProps{Size: theme.Small, Color: display.TagOrange})
			}
			ui.Spacer(c)
			display.Text(c, formatWorktreeSize(entry.Size), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
			if entry.TaskID != "" {
				openTask := worktreeSmallButton(c, tk, locales.WorktreeOpenTaskLabel()+entry.TaskID, locales.WorktreeOpenTask())
				if openTask.Clicked() {
					app.openWorktreeTask(entry)
				}
			}
			if app.WorktreeManagerDeleting {
				display.Text(c, locales.WorktreeDeleting(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			} else {
				del := worktreeSmallButton(c, tk, locales.WorktreeDeleteLabel()+entry.Path, locales.CommonDelete())
				if del.Clicked() {
					app.WorktreeManagerConfirmPath = entry.Path
				}
			}
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			branch := entry.Branch
			if entry.Detached || branch == "" {
				head := entry.Head
				if head == "" {
					head = "?"
				}
				branch = locales.WorktreeDetached() + head
			}
			display.Icon(c, lucide.GitBranch(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
			display.Text(c, branch, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Code: true,
			})
			if entry.Subject != "" {
				display.Text(c, entry.Subject, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			}
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, entry.Path, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
			}).Grow(1).Basis(0).MinWidth(0)
			if action.ActionIcon(c, lucide.Copy(), action.ActionIconProps{
				Size: theme.Small, Title: locales.WorktreeCopyPathTitle(),
			}).Clicked() {
				c.WriteClipboard(entry.Path)
				app.StatusMessage = locales.WorktreePathCopied() + entry.Path
			}
			if !entry.Missing {
				if action.ActionIcon(c, lucide.FolderOpen(), action.ActionIconProps{
					Size: theme.Small, Title: locales.ShellOpenInFileManager(),
				}).Clicked() {
					openInFileManager(entry.Path)
					app.StatusMessage = locales.WorktreeOpenedInFileManager() + entry.Path
				}
			}
		})

		if app.WorktreeManagerConfirmPath == entry.Path {
			display.Text(c, worktreeDeleteWarning(entry), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				confirm := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.FillSecondary).Cursor(ui.CursorPointer).
					Label(locales.WorktreeConfirmDeleteLabel() + entry.Path)
				if confirm.Hovered() {
					confirm.Background(tk.Fill)
				}
				confirm.Children(func() {
					display.Text(c, locales.WorktreeConfirmDelete(), display.TextProps{
						Type: display.TextDanger, FontSize: FontCaption,
					})
				})
				if confirm.Clicked() {
					app.startDeleteWorktree(entry)
				}

				cancel := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.FillSecondary).Cursor(ui.CursorPointer).Label(locales.WorktreeCancelDelete())
				if cancel.Hovered() {
					cancel.Background(tk.Fill)
				}
				cancel.Children(func() {
					display.Text(c, locales.CommonCancel(), display.TextProps{FontSize: FontCaption})
				})
				if cancel.Clicked() {
					app.WorktreeManagerConfirmPath = ""
				}
			})
		}
	})
}
