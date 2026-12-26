package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	mygoterm "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/terminal"
	"liyp.cc/cofellow/locales"
	"liyp.cc/cofellow/pkg/shell"
)

// 本文件承担底部终端抽屉（参考 finallyshell，使用 mygo 的 Ghostty VT 终端插件）：
//   - 头部：终端类型 + shell 名 + 每个会话一个标签（工作区名 + ×）+ 新建 / 关闭；
//   - 主体：基于 github.com/egoist/mygo/plugins/terminal，自带完善的 libghostty-vt 终端模拟器、
//     CJK/全角字符对齐、光标与选区管理、滚动条、ANSI/真彩高亮与快捷键支持。
const (
	terminalPaddingX float32 = 10
	terminalPaddingY float32 = 6
	terminalHeaderH  float32 = 34
)

// terminalDividerColor 终端抽屉顶边的分隔线：底板是固定深色 #14161b，
// 这条线在两套主题下都固定，保证分界始终可见（对齐原版抽屉顶边 ≈ #323232）。
var terminalDividerColor = ui.RGB(50, 52, 58)

// TerminalTab 是右侧/底部终端里的一个会话标签。
type TerminalTab struct {
	ID    string
	Title string
	Term  *mygoterm.Terminal
	// focusPending 置位时，下一帧把键盘焦点交给这个终端网格。
	focusPending bool
	// ShellPath 是这个会话实际启动的 shell。标题栏显示它而不是重新解析
	// 偏好：偏好可能在建会话之后改过，也可能因为被卸载而回落。
	ShellPath string
}

// Text 返回终端屏幕与回看缓冲区文本。
func (tab *TerminalTab) Text() string {
	if tab != nil && tab.Term != nil {
		return tab.Term.Text()
	}
	return ""
}

// PlainText 兼容旧测试接口，返回终端屏幕文本。
func (tab *TerminalTab) PlainText() string {
	return tab.Text()
}

// Close 关闭终端会话与底层进程。
func (tab *TerminalTab) Close() {
	if tab != nil && tab.Term != nil {
		tab.Term.Close()
	}
}

// defaultTerminalTheme 返回终端的主题配色。
// 终端抽屉始终位于暗色底板（#14161b）上，因此无论应用全局处于浅色还是深色模式，
// 都必须指定明确的暗色 Theme 与 DarkTheme，对齐 finallyshell 默认采用的 Ghostty "Tomorrow Night" 主题，
// 避免因未显式指定而在浅色宿主下 fallback 到 LightTheme 导致终端默认正文与光标发黑不可读。
func defaultTerminalTheme() *mygoterm.Theme {
	if th, err := mygoterm.GhosttyTheme("Tomorrow Night"); err == nil && th != nil {
		return th
	}
	return mygoterm.DarkTheme()
}

// activeTerminalShellName 返回激活会话实际运行的 shell 短名；
// 没有会话时显示偏好解析结果（与「点击 + 时会启动什么」一致）。
func (app *ChatApp) activeTerminalShellName() string {
	if tab := app.ActiveTerminalSession(); tab != nil && tab.ShellPath != "" {
		return tab.ShellPath
	}
	return shell.ResolvePreference(app.TerminalShell).Path
}

// terminalWorkspaceState 是一个工作区离开底部终端抽屉时的快照。
// 切走只暂存标签列表与开关状态、不关闭 PTY，长时间运行的命令跨项目切换不会被杀（对齐原版）。
type terminalWorkspaceState struct {
	open        bool
	tabs        []*TerminalTab
	activeTabID string
}

// terminalWorkspaceKeyForPath 把工作目录归一化成终端隔离键（绝对路径）。
func (app *ChatApp) terminalWorkspaceKeyForPath(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" || dir == "." {
		dir = config.DefaultWorkspaceDir()
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return filepath.Clean(dir)
}

// terminalWorkspaceDirLocked 返回当前底部终端归属的工作目录（唯一解析来源）：
// 草稿态（Draft 或 CurrentSession 为空）取 DraftWorkspacePath → DraftProjectID 对应项目路径 → 默认工作区；
// 非草稿态取当前会话工作区。隔离 key 与 PTY 启动 cwd 共用本函数，保证两者永不分叉。
func (app *ChatApp) terminalWorkspaceDirLocked() string {
	if !app.Draft && app.CurrentSession != nil {
		if ws := strings.TrimSpace(app.workspacePathForSession(sessionMetaOf(app.CurrentSession))); ws != "" {
			return ws
		}
	}
	if ws := strings.TrimSpace(app.DraftWorkspacePath); ws != "" {
		return ws
	}
	if strings.TrimSpace(app.DraftProjectID) != "" {
		if p := app.GetProject(app.DraftProjectID); p != nil && strings.TrimSpace(p.Path) != "" {
			return p.Path
		}
	}
	return config.DefaultWorkspaceDir()
}

// currentTerminalWorkspaceKeyLocked 返回当前应归属的终端工作区键。
func (app *ChatApp) currentTerminalWorkspaceKeyLocked() string {
	return app.terminalWorkspaceKeyForPath(app.terminalWorkspaceDirLocked())
}

// syncTerminalWorkspace 确保底部终端工作副本属于当前工作区（跨协程安全）。
func (app *ChatApp) syncTerminalWorkspace() {
	app.mu.Lock()
	app.syncTerminalWorkspaceLocked()
	app.mu.Unlock()
}

// syncTerminalWorkspaceLocked 把工作副本切到当前工作区；仅当工作区键变化时才暂存/恢复。
// 调用方需持有 app.mu。
func (app *ChatApp) syncTerminalWorkspaceLocked() {
	key := app.currentTerminalWorkspaceKeyLocked()
	if app.terminalWorkspace == key {
		return
	}
	if app.terminalWorkspaces == nil {
		app.terminalWorkspaces = make(map[string]terminalWorkspaceState)
	}
	if app.terminalWorkspace == "" {
		// 首次同步：把已存在的工作副本直接认领给当前工作区（不清空既有终端）。
		app.terminalWorkspace = key
		return
	}
	app.terminalWorkspaces[app.terminalWorkspace] = terminalWorkspaceState{
		open:        app.TerminalDrawerOpen,
		tabs:        app.Terminals,
		activeTabID: app.ActiveTerminalID,
	}
	app.terminalWorkspace = key
	if state, ok := app.terminalWorkspaces[key]; ok {
		// 剔除快照里已被关闭的标签（如后台退出回调清理过）。
		tabs := make([]*TerminalTab, 0, len(state.tabs))
		activeFound := false
		for _, t := range state.tabs {
			if t == nil {
				continue
			}
			tabs = append(tabs, t)
			if t.ID == state.activeTabID {
				activeFound = true
			}
		}
		app.Terminals = tabs
		app.ActiveTerminalID = ""
		if activeFound {
			app.ActiveTerminalID = state.activeTabID
		} else if len(tabs) > 0 {
			app.ActiveTerminalID = tabs[0].ID
		}
		app.TerminalDrawerOpen = state.open && len(tabs) > 0
		return
	}
	app.Terminals = nil
	app.ActiveTerminalID = ""
	app.TerminalDrawerOpen = false
}

// ActiveTerminalSession 返回当前激活的终端标签，没有则返回 nil。
func (app *ChatApp) ActiveTerminalSession() *TerminalTab {
	for _, t := range app.Terminals {
		if t != nil && t.ID == app.ActiveTerminalID {
			return t
		}
	}
	if len(app.Terminals) > 0 {
		return app.Terminals[0]
	}
	return nil
}

// nextTerminalID 分配跨所有工作区（含后台保活终端）唯一的标签 ID，
// 避免不同工作区都生成 term-1 导致隐藏终端退出回调误关当前工作区的同名标签。
func (app *ChatApp) nextTerminalID() string {
	app.mu.Lock()
	defer app.mu.Unlock()
	used := make(map[string]bool)
	collect := func(tabs []*TerminalTab) {
		for _, t := range tabs {
			if t != nil {
				used[t.ID] = true
			}
		}
	}
	collect(app.Terminals)
	for _, ws := range app.terminalWorkspaces {
		collect(ws.tabs)
	}
	for {
		app.nextTerminalSeq++
		id := fmt.Sprintf("term-%d", app.nextTerminalSeq)
		if !used[id] {
			return id
		}
	}
}

// StartTerminalSession 新建一个终端会话并激活它。
// 工作目录取当前会话的工作区；标题用该目录的末级名（与原版一致，重名自动编号）。
func (app *ChatApp) StartTerminalSession() *TerminalTab {
	app.syncTerminalWorkspace()
	dir := app.terminalWorkdir()
	// 默认工作区（~/.cofellow/workspace）或尚未首次发消息的草稿工作区可能还没落盘；
	// 若 cwd 不存在 PTY 子进程会立即退出并触发 OnExit 把抽屉关掉。
	if err := os.MkdirAll(dir, 0755); err != nil {
		if cwd, cwdErr := os.Getwd(); cwdErr == nil {
			dir = cwd
		}
	}
	title := filepath.Base(dir)
	if title == "" || title == "." || title == "/" {
		// 工作区是 "." 时，标题取真实目录名而不是「.」。
		if abs, err := filepath.Abs(dir); err == nil {
			title = filepath.Base(abs)
		}
	}
	if title == "" || title == "." || title == "/" {
		title = locales.TerminalViewFallbackTitle()
	}

	tab := &TerminalTab{
		ID:           app.nextTerminalID(),
		focusPending: true,
	}
	tab.Title = app.uniqueTerminalTitle(title)

	th := defaultTerminalTheme()
	// shell 偏好来自 config.terminal.shell：解析成具体 spec，再换成 mygo
	// 终端要的 argv（Options.Command，argv[0] 是程序名）。
	// 偏好失效（shell 被卸载/写错）时 ResolvePreference 静默回落到自动选择，
	// 终端照常能开——这与「绝不设启动门槛」的基线一致。
	shellSpec := shell.ResolvePreference(app.TerminalShell)
	tab.ShellPath = shellSpec.Path
	opts := mygoterm.Options{
		Command:     append([]string{shellSpec.Path}, shellSpec.Args...),
		Dir:         dir,
		Theme:       th,
		DarkTheme:   th,
		Transparent: true,
		Padding:     mygoterm.Padding{X: terminalPaddingX, Y: terminalPaddingY},
		Font: mygoterm.Font{
			Family: "JetBrains Mono, Cascadia Mono, Consolas, Menlo, DejaVu Sans Mono, monospace",
			Size:   13.5,
		},
		OnTitle: func(t string) {
			if strings.TrimSpace(t) != "" && app.Dispatcher != nil {
				app.Dispatcher(func() {
					app.termTitleMu.Lock()
					tab.Title = t
					app.termTitleMu.Unlock()
				})
			}
		},
		OnExit: func(int) {
			if app.Dispatcher != nil {
				app.Dispatcher(func() {
					app.StopTerminalSession(tab.ID)
				})
			}
		},
	}

	term, err := mygoterm.New(opts)
	if err != nil {
		app.StatusMessage = locales.TerminalViewStartFailed(err.Error())
		return nil
	}
	tab.Term = term

	app.mu.Lock()
	app.Terminals = append(app.Terminals, tab)
	app.ActiveTerminalID = tab.ID
	app.mu.Unlock()
	return tab
}

// uniqueTerminalTitle 给重名终端加序号（ZCode、ZCode 2、ZCode 3…）。
func (app *ChatApp) uniqueTerminalTitle(base string) string {
	taken := make(map[string]bool, len(app.Terminals))
	for _, t := range app.Terminals {
		if t != nil {
			taken[t.Title] = true
		}
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s %d", base, i)
		if !taken[candidate] {
			return candidate
		}
	}
}

// terminalWorkdir 返回新终端应使用的工作目录。
func (app *ChatApp) terminalWorkdir() string {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.terminalWorkspaceDirLocked()
}

// StopTerminalSession 关闭指定终端：结束 PTY 并激活相邻标签。
// 兼容后台工作区里已退出 PTY 的异步回调：当前工作副本找不到时去快照里清理。
func (app *ChatApp) StopTerminalSession(id string) {
	app.mu.Lock()
	app.syncTerminalWorkspaceLocked()
	idx := -1
	for i, t := range app.Terminals {
		if t != nil && t.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		var closed *TerminalTab
		for key, state := range app.terminalWorkspaces {
			for i, t := range state.tabs {
				if t == nil || t.ID != id {
					continue
				}
				closed = t
				state.tabs = append(state.tabs[:i], state.tabs[i+1:]...)
				if len(state.tabs) == 0 {
					state.open = false
				} else if state.activeTabID == id {
					next := min(i, len(state.tabs)-1)
					state.activeTabID = state.tabs[next].ID
				}
				app.terminalWorkspaces[key] = state
				break
			}
			if closed != nil {
				break
			}
		}
		app.mu.Unlock()
		if closed != nil {
			closed.Close()
		}
		return
	}
	tab := app.Terminals[idx]
	app.Terminals = append(app.Terminals[:idx], app.Terminals[idx+1:]...)
	if app.ActiveTerminalID == id {
		if len(app.Terminals) == 0 {
			app.ActiveTerminalID = ""
			// 最后一个终端关掉后，底部抽屉没有内容了，直接收起。
			app.TerminalDrawerOpen = false
		} else {
			next := idx
			if next >= len(app.Terminals) {
				next = len(app.Terminals) - 1
			}
			app.ActiveTerminalID = app.Terminals[next].ID
		}
	}
	app.mu.Unlock()

	tab.Close()
}

// CloseAllTerminals 关闭所有终端会话（应用退出时调用），含各工作区后台保活的终端。
func (app *ChatApp) CloseAllTerminals() {
	app.mu.Lock()
	tabs := app.Terminals
	seen := make(map[*TerminalTab]bool)
	for _, t := range tabs {
		if t != nil {
			seen[t] = true
		}
	}
	for _, ws := range app.terminalWorkspaces {
		for _, t := range ws.tabs {
			if t != nil && !seen[t] {
				seen[t] = true
				tabs = append(tabs, t)
			}
		}
	}
	app.Terminals = nil
	app.ActiveTerminalID = ""
	app.TerminalDrawerOpen = false
	app.terminalWorkspace = ""
	app.terminalWorkspaces = make(map[string]terminalWorkspaceState)
	app.mu.Unlock()

	for _, t := range tabs {
		if t != nil {
			t.Close()
		}
	}
}

// closeTerminalsForWorkspace 关闭并移除指定工作区的全部终端（含后台快照）：
// 用于 worktree 等工作目录被永久删除的场景，避免后台保活 PTY 挂在已不存在的目录里泄漏。
func (app *ChatApp) closeTerminalsForWorkspace(dir string) {
	key := app.terminalWorkspaceKeyForPath(dir)
	app.mu.Lock()
	app.syncTerminalWorkspaceLocked()
	var closed []*TerminalTab
	if state, ok := app.terminalWorkspaces[key]; ok {
		closed = append(closed, state.tabs...)
		delete(app.terminalWorkspaces, key)
	}
	if app.terminalWorkspace == key {
		closed = append(closed, app.Terminals...)
		app.Terminals = nil
		app.ActiveTerminalID = ""
		app.TerminalDrawerOpen = false
		app.terminalWorkspace = ""
	}
	app.mu.Unlock()

	for _, t := range closed {
		if t != nil {
			t.Close()
		}
	}
}

// ToggleTerminalDrawer 开关底部终端抽屉；首次展开且没有会话时自动建一个。
func (app *ChatApp) ToggleTerminalDrawer() {
	app.mu.Lock()
	app.syncTerminalWorkspaceLocked()
	app.TerminalDrawerOpen = !app.TerminalDrawerOpen
	needStart := app.TerminalDrawerOpen && app.ActiveTerminalSession() == nil
	app.mu.Unlock()
	if needStart {
		app.StartTerminalSession()
	}
}

// EnsureTerminalSession 确保至少有一个终端会话在运行（侧栏「终端」入口用）。
func (app *ChatApp) EnsureTerminalSession() {
	app.mu.Lock()
	app.syncTerminalWorkspaceLocked()
	app.mu.Unlock()
	app.StartTerminalSessionIfNeeded()
	app.mu.Lock()
	app.TerminalDrawerOpen = true
	if tab := app.ActiveTerminalSession(); tab != nil {
		tab.focusPending = true
	}
	app.mu.Unlock()
}

// StartTerminalSessionIfNeeded 确保当前工作区已有一个终端会话在运行。
func (app *ChatApp) StartTerminalSessionIfNeeded() {
	app.mu.Lock()
	existing := app.ActiveTerminalSession()
	app.mu.Unlock()
	if existing == nil {
		app.StartTerminalSession()
	}
}

// defaultTerminalDrawerHeight 终端抽屉的默认高度（双击分隔条复位到这里）。
const defaultTerminalDrawerHeight float32 = 260

// terminalMinDrawerHeight 拖拽改高的下限；terminalMaxDrawerRatio 是会话态上限
// （抽屉最多占会话列高度的这个比例，留出消息区）。
// terminalComposerGap 是草稿态抽屉顶边与输入卡之间的留白。
const (
	terminalMinDrawerHeight float32 = 120
	terminalMaxDrawerRatio  float32 = 0.75
	terminalComposerGap     float32 = 12
)

// terminalDraftLayout 判断当前是否处于「草稿态」：没有消息、没有流式、且停在对话页。
// 此时输入卡垂直居中，抽屉要以上拉覆盖层出现，不能顶动输入框。
func (app *ChatApp) terminalDraftLayout() bool {
	return app.ActiveTab == 0 && len(app.Messages) == 0 && !app.isStreamingLocked()
}

// terminalDrawerCap 当前模式下抽屉允许的最大高度。
//   - 草稿态：顶边不能越过输入卡下沿（对齐原版：上拉时输入框不动，终端最多拉到它下方）；
//   - 会话态：最多占会话列 75%，给消息区留空间；
//   - 其它页（文件/自动化/插件市场）：同会话态。
func (app *ChatApp) terminalDrawerCap(c *ui.Context) float32 {
	_, winH := c.Size()
	areaH := winH - HeaderHeight
	if app.terminalDraftLayout() && app.composerBottom > 0 {
		// composerBottom 是上一帧输入卡的底边（窗口坐标）；留一点缝。
		cap := winH - app.composerBottom - terminalComposerGap
		if cap < 0 {
			cap = 0
		}
		return cap
	}
	cap := areaH * terminalMaxDrawerRatio
	if cap > areaH-terminalMinDrawerHeight {
		cap = areaH - terminalMinDrawerHeight
	}
	if cap < 0 {
		cap = 0
	}
	return cap
}

// clampTerminalDrawerHeight 把抽屉高度夹到 [下限, cap]；cap 比下限还小时以 cap 为准
// （宁可抽屉矮一点，也不能盖住输入卡）。
func clampTerminalDrawerHeight(h, cap float32) float32 {
	lo := terminalMinDrawerHeight
	if cap > 0 && cap < lo {
		lo = cap
	}
	if h < lo {
		return lo
	}
	if cap > 0 && h > cap {
		return cap
	}
	return h
}

// terminalDrawerHeight 返回这一帧实际渲染的抽屉高度。
func (app *ChatApp) terminalDrawerHeight(c *ui.Context) float32 {
	h := app.TerminalDrawerHeight
	if h <= 0 {
		h = defaultTerminalDrawerHeight
	}
	return clampTerminalDrawerHeight(h, app.terminalDrawerCap(c))
}

// terminalDrawer 底部终端抽屉：头部标签条 + 真实终端网格。
// 占位（会话态）与覆盖层（草稿态）两种挂载方式共用这个函数体，
// 高度由调用方算好，避免再出现两套夹取逻辑。
func (app *ChatApp) terminalDrawer(c *ui.Context, height float32) {
	if !app.TerminalDrawerOpen {
		return
	}

	// 抽屉底板固定深色（终端在明暗主题下都保持深色）。顶边的分界线由
	// terminalResizeBar 提供（固定浅色，暗色下 tk.BorderSecondary #1a1a1a 压在
	// #14161b 上只差 6 级，看不出分界）。
	body := ui.Column(c).Shrink(0).Clip().FillWidth().Height(height).
		Background(ui.RGB(20, 22, 27))

	body.Children(func() {
		app.terminalHeader(c)
		app.terminalBody(c, height-terminalHeaderH)
	})
}

// terminalResizeHit 是抽屉顶边拖拽条的厚度（布局内 4px，整条都可拖）。
const terminalResizeHit float32 = 4

// terminalDock 抽屉 + 顶部拖拽条（两种挂载方式共用）。
// 拖拽条是布局内的普通元素而不是 Absolute：Absolute 覆盖层在无头与真机上都
// 出现过命中不到的情况，流内元素最稳，也顺便给抽屉顶边留出了抓取高度。
func (app *ChatApp) terminalDock(c *ui.Context, height float32) {
	app.terminalResizeBar(c)
	app.terminalDrawer(c, height-terminalResizeHit)
}

// terminalDrawerOverlay 草稿态的覆盖式抽屉：绝对贴在会话列底部，不参与布局，
// 所以输入卡与欢迎区不会随抽屉上移（对齐原版 ZCode 草稿态的上拉观感）。
func (app *ChatApp) terminalDrawerOverlay(c *ui.Context, height float32) {
	ui.Column(c).Absolute().Left(0).Right(0).Bottom(0).Height(height).Children(func() {
		app.terminalDock(c, height)
	})
}

// dragTerminalDrawer 处理一帧拖拽：delta 向上为正。越界距离记在
// terminalOvershoot 里，回拖时先抵消，避免把手在上下限处抖动。
func (app *ChatApp) dragTerminalDrawer(delta, cap float32) {
	if delta == 0 {
		return
	}
	base := clampTerminalDrawerHeight(app.TerminalDrawerHeight, cap)
	want := base + delta + app.terminalOvershoot
	got := clampTerminalDrawerHeight(want, cap)
	app.terminalOvershoot = want - got
	app.TerminalDrawerHeight = got
}

// terminalResizeBar 抽屉顶边 4px 的拖拽条：也叫分隔线。
// 会话态向上拖会把输入框顶上去；草稿态最多拉到输入卡下沿（由 cap 决定）。
//
// 拖拽用 HandleInput 自己算位移，而不是 Dragged()：这条 4px 的分隔线在
// 覆盖层/普通列两种挂载下 Dragged() 都拿不到 deltas（按下状态在，位移恒为 0），
// 而终端网格本来就走 HandleInput，这条路径稳定。
// 按下位置存在 ChatApp 上（闭包每帧重建，不能放局部变量）。
func (app *ChatApp) terminalResizeBar(c *ui.Context) {
	cap := app.terminalDrawerCap(c)

	bar := ui.Box(c).FillWidth().Height(terminalResizeHit).Shrink(0).
		Background(terminalDividerColor).
		Cursor(ui.CursorResizeNS).Focusable().Role(ui.RoleSplitter).Label("Resize terminal")

	bar.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			app.terminalDragging = true
			app.terminalPressY = ev.Y
			return true
		case ui.InputPointerMove:
			if !app.terminalDragging {
				return false
			}
			// 向上拖 = 抽屉变高。
			app.dragTerminalDrawer(app.terminalPressY-ev.Y, cap)
			app.terminalPressY = ev.Y
			return true
		case ui.InputPointerUp:
			if !app.terminalDragging {
				return false
			}
			app.terminalDragging = false
			app.terminalOvershoot = 0
			return true
		}
		return false
	})

	// 双击复位到默认高度（与原 SplitVertical 的 SplitReset 一致）。
	if bar.DoubleClicked() {
		app.terminalOvershoot = 0
		app.TerminalDrawerHeight = clampTerminalDrawerHeight(defaultTerminalDrawerHeight, cap)
	}

	// 键盘：↑ 变高、↓ 变矮，Home 复位默认高度。
	if bar.Shortcut(0, ui.KeyUp) {
		app.dragTerminalDrawer(16, cap)
	}
	if bar.Shortcut(0, ui.KeyDown) {
		app.dragTerminalDrawer(-16, cap)
	}
	if bar.Shortcut(0, ui.KeyHome) {
		app.TerminalDrawerHeight = clampTerminalDrawerHeight(defaultTerminalDrawerHeight, cap)
	}
	if bar.Hovered() || app.terminalDragging {
		bar.Background(ui.RGB(88, 92, 102))
	}
}

// terminalHeader 终端头部：左侧「终端 zsh」，中间会话标签，右侧 + / ×。
func (app *ChatApp) terminalHeader(c *ui.Context) {
	ui.Row(c).Height(terminalHeaderH).Shrink(0).FillWidth().PaddingX(10).
		AlignItems(ui.Center).Gap(8).Children(func() {
		// 终端类型 + shell 名
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.SquareTerminal(), display.IconProps{Size: 13}).
				TextColor(ui.RGB(140, 148, 164))
			display.Text(c, locales.TerminalViewTitle(), display.TextProps{FontSize: FontSmall, Strong: true}).
				TextColor(ui.RGB(226, 232, 240))
			// 显示当前激活会话真正在跑的 shell：偏好可能在建会话之后改过，
			// 也可能因为 shell 被卸载而回落，重新解析一次会与实际进程不符。
			display.Text(c, terminal.ShellName(app.activeTerminalShellName()), display.TextProps{FontSize: FontSmall}).
				TextColor(ui.RGB(120, 128, 144))
		})

		// 会话标签
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
			for _, t := range app.Terminals {
				tab := t
				if tab == nil {
					continue
				}
				app.terminalTabChip(c, tab)
			}
		})

		// 新建 / 关闭
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			plus := ui.ButtonBase(c).Size(24, 22).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label(locales.TerminalViewNewTerminal())
			if plus.Hovered() {
				plus.Background(ui.RGBA(255, 255, 255, 0.10))
			}
			plus.Children(func() {
				display.Icon(c, lucide.Plus(), display.IconProps{Size: 13}).TextColor(ui.RGB(200, 208, 222))
			})
			if plus.Clicked() {
				app.StartTerminalSession()
			}

			closeBtn := ui.ButtonBase(c).Size(24, 22).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label(locales.TerminalViewClosePane())
			if closeBtn.Hovered() {
				closeBtn.Background(ui.RGBA(255, 255, 255, 0.10))
			}
			closeBtn.Children(func() {
				display.Icon(c, lucide.X(), display.IconProps{Size: 13}).TextColor(ui.RGB(200, 208, 222))
			})
			if closeBtn.Clicked() {
				app.TerminalDrawerOpen = false
			}
		})
	})
}

// terminalTabChip 渲染单个终端标签：名称 + 关闭按钮（当前激活的高亮）。
func (app *ChatApp) terminalTabChip(c *ui.Context, tab *TerminalTab) {
	active := tab.ID == app.ActiveTerminalID

	chip := ui.Row(c).Shrink(0).Height(24).Padding(0, 6).Radius(6).
		AlignItems(ui.Center).Gap(6)
	if active {
		chip.Background(ui.RGBA(255, 255, 255, 0.10))
	} else if chip.Hovered() {
		chip.Background(ui.RGBA(255, 255, 255, 0.06))
	}

	// 标题可能正被 OnTitle 回调改写（见 ChatApp.termTitleMu），先取快照再画。
	app.termTitleMu.Lock()
	title := tab.Title
	app.termTitleMu.Unlock()

	closed := false
	chip.Children(func() {
		titleColor := ui.RGB(150, 158, 174)
		if active {
			titleColor = ui.RGB(232, 238, 248)
		}
		display.Text(c, title, display.TextProps{FontSize: FontSmall, Strong: active, Rows: 1}).
			TextColor(titleColor)

		closeBtn := ui.ButtonBase(c).Size(14, 14).Radius(3).
			AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
			Label(locales.TerminalViewCloseTerminal(title))
		if closeBtn.Hovered() {
			closeBtn.Background(ui.RGBA(255, 255, 255, 0.16))
		}
		closeBtn.Children(func() {
			color := ui.RGB(120, 128, 144)
			if active {
				color = ui.RGB(190, 198, 212)
			}
			display.Icon(c, lucide.X(), display.IconProps{Size: 10}).TextColor(color)
		})
		if closeBtn.Clicked() {
			app.StopTerminalSession(tab.ID)
			closed = true
		}
	})

	if !closed && chip.Clicked() {
		app.ActiveTerminalID = tab.ID
		tab.focusPending = true
	}
}

// terminalBody 渲染激活会话的字符网格。
// terminalBody 渲染激活会话的终端网格。
func (app *ChatApp) terminalBody(c *ui.Context, height float32) {
	tab := app.ActiveTerminalSession()
	if tab == nil || tab.Term == nil {
		ui.Row(c).Height(height).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Text(c, locales.TerminalViewEmptyHint(), display.TextProps{FontSize: FontSmall}).
				TextColor(ui.RGB(120, 128, 144))
		})
		return
	}

	view := mygoterm.View(c, tab.Term).Label(locales.TerminalViewInputArea()).Height(height).FillWidth()
	view.AutoFocus()
	if tab.focusPending {
		view.Focus()
		tab.focusPending = false
	}
}

// ansiPalette 是 xterm 的 16 基本色。
var ansiPalette = [16]uint32{
	0x1B1D23, // 0 black
	0xE06C75, // 1 red
	0x98C379, // 2 green
	0xE5C07B, // 3 yellow
	0x61AFEF, // 4 blue
	0xC678DD, // 5 magenta
	0x56B6C2, // 6 cyan
	0xC8CCD4, // 7 light grey
	0x5C6370, // 8 dark grey
	0xEF7A82, // 9 light red
	0xB6E38F, // 10 light green
	0xF0D08B, // 11 light yellow
	0x7FC4FF, // 12 light blue
	0xDA8BF0, // 13 light magenta
	0x6FD0DC, // 14 light cyan
	0xF5F7FA, // 15 white
}

// ansiRGB 把终端色值换成 0xRRGGBB：
// [0,16) 用基本色板，[16,256) 用 xterm 256 色立方，更大的值按 24 位真彩处理。
func ansiRGB(v uint32) uint32 {
	switch {
	case v < 16:
		return ansiPalette[v]
	case v < 256:
		return xterm256(v)
	default:
		return v & 0xFFFFFF
	}
}

// xterm256 生成 xterm 256 色中 16..255 的 RGB。
func xterm256(v uint32) uint32 {
	if v < 232 {
		// 6x6x6 色立方：16 起，每级 0/95/135/175/215/255。
		idx := v - 16
		levels := [6]uint32{0, 95, 135, 175, 215, 255}
		r := levels[(idx/36)%6]
		g := levels[(idx/6)%6]
		b := levels[idx%6]
		return r<<16 | g<<8 | b
	}
	// 232..255 是 24 级灰阶。
	grey := 8 + (v-232)*10
	return grey<<16 | grey<<8 | grey
}

// rgbToColor 把 0xRRGGBB 换成 ui.Color。
func rgbToColor(v uint32) ui.Color {
	return ui.RGB(uint8(v>>16&0xFF), uint8(v>>8&0xFF), uint8(v&0xFF))
}

// terminalKeySequence 把一次按键映射成 VT 转义序列。
func terminalKeySequence(ev ui.InputEvent) string {
	ctrl := ev.Mods&ui.Ctrl != 0
	alt := ev.Mods&ui.Alt != 0

	// Ctrl+字母 → 控制字符（Ctrl+A = 0x01 … Ctrl+Z = 0x1A）。
	if ctrl && !alt {
		if r, ok := controlRune(ev.Key); ok {
			return string([]byte{r})
		}
	}

	prefix := ""
	if alt {
		prefix = "\x1b"
	}

	var seq string
	switch ev.Key {
	case ui.KeyEnter:
		seq = "\r"
	case ui.KeyTab:
		if ev.Mods&ui.Shift != 0 {
			seq = "\x1b[Z"
		} else {
			seq = "\t"
		}
	case ui.KeyBackspace:
		seq = "\x7f"
	case ui.KeyEscape:
		seq = "\x1b"
	case ui.KeySpace:
		seq = " "
	case ui.KeyUp:
		seq = "\x1b[A"
	case ui.KeyDown:
		seq = "\x1b[B"
	case ui.KeyRight:
		seq = "\x1b[C"
	case ui.KeyLeft:
		seq = "\x1b[D"
	case ui.KeyHome:
		seq = "\x1b[H"
	case ui.KeyEnd:
		seq = "\x1b[F"
	case ui.KeyDelete:
		seq = "\x1b[3~"
	case ui.KeyInsert:
		seq = "\x1b[2~"
	case ui.KeyPageUp:
		seq = "\x1b[5~"
	case ui.KeyPageDown:
		seq = "\x1b[6~"
	case ui.KeyF1:
		seq = "\x1bOP"
	case ui.KeyF2:
		seq = "\x1bOQ"
	case ui.KeyF3:
		seq = "\x1bOR"
	case ui.KeyF4:
		seq = "\x1bOS"
	case ui.KeyF5:
		seq = "\x1b[15~"
	case ui.KeyF6:
		seq = "\x1b[17~"
	case ui.KeyF7:
		seq = "\x1b[18~"
	case ui.KeyF8:
		seq = "\x1b[19~"
	case ui.KeyF9:
		seq = "\x1b[20~"
	case ui.KeyF10:
		seq = "\x1b[21~"
	case ui.KeyF11:
		seq = "\x1b[23~"
	case ui.KeyF12:
		seq = "\x1b[24~"
	default:
		if alt {
			// Alt+字符：ESC 前缀 + 该键对应的字符（由 InputText 负责正文，这里不重复发）。
			return ""
		}
		return ""
	}
	return prefix + seq
}

// controlRune 把 Ctrl+键 映射成控制字符。
func controlRune(key ui.Key) (byte, bool) {
	switch {
	case key >= ui.KeyA && key <= ui.KeyZ:
		// 控制字符是字母序 +1：Ctrl+A = 0x01，Ctrl+C = 0x03。
		return byte(key-ui.KeyA) + 1, true
	case key == ui.KeySpace:
		return 0, true
	case key == ui.KeyBracketLeft:
		return 0x1b, true
	case key == ui.KeyBackslash:
		return 0x1c, true
	case key == ui.KeyBracketRight:
		return 0x1d, true
	case key == ui.KeySlash:
		return 0x1f, true
	}
	return 0, false
}
