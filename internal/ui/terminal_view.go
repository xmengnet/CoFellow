package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"zcode-go/internal/terminal"
)

// 本文件承担底部终端抽屉（对齐原版 ZCode 的终端面板观感）：
//   - 头部：终端类型 + shell 名 + 每个会话一个标签（工作区名 + ×）+ 新建 / 关闭；
//   - 主体：真实 PTY 会话的字符网格，等宽渲染并保留 ANSI 颜色；
//   - 输入：获得焦点的网格把按键直接写回 PTY，和系统终端行为一致。

// 终端网格的排版常量。字号取 12/DIP，行高按等宽字体习惯略放大。
const (
	terminalFontSize float32 = 12
	terminalLineGap  float32 = 1.45
	terminalPaddingX float32 = 10
	terminalPaddingY float32 = 6
	terminalHeaderH  float32 = 34
	// terminalMinCols/terminalMinRows 是网格的下限，避免面板极窄时把 shell 压成不可用。
	terminalMinCols = 20
	terminalMinRows = 4
)

// terminalDividerColor 终端抽屉顶边的分隔线：底板是固定深色 #14161b，
// 这条线在两套主题下都固定，保证分界始终可见（对齐原版抽屉顶边 ≈ #323232）。
var terminalDividerColor = ui.RGB(50, 52, 58)

// TerminalTab 是右侧/底部终端里的一个会话标签。
type TerminalTab struct {
	ID    string
	Title string
	Sess  *terminal.Session
	// focusPending 置位时，下一帧把键盘焦点交给这个终端网格。
	focusPending bool
	// preedit 是输入法当前组字内容（还没上屏）：只在光标处画出来，
	// 绝不写进 PTY；输入法提交时才作为 InputText 上屏。
	preedit string
	// scroll 是向上回看的行数（0 = 实时屏幕）。滚轮改它，敲键时归零。
	scroll int
	// sel 是网格上的选区（内容坐标），geom 是每帧网格几何；
	// 语义与手势见 terminal_selection.go（spec §17）。
	sel  terminalSel
	geom terminalGeom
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

// StartTerminalSession 新建一个终端会话并激活它。
// 工作目录取当前会话的工作区；标题用该目录的末级名（与原版一致，重名自动编号）。
func (app *ChatApp) StartTerminalSession() *TerminalTab {
	dir := app.terminalWorkdir()
	title := filepath.Base(dir)
	if title == "" || title == "." || title == "/" {
		// 工作区是 "." 时，标题取真实目录名而不是「.」。
		if abs, err := filepath.Abs(dir); err == nil {
			title = filepath.Base(abs)
		}
	}
	if title == "" || title == "." || title == "/" {
		title = "终端"
	}

	sess, err := terminal.New(dir, terminal.DefaultCols, terminal.DefaultRows)
	if err != nil {
		app.StatusMessage = "终端启动失败: " + err.Error()
		return nil
	}
	// PTY 有输出就请求一帧重绘；回调来自读取协程，必须走派发器。
	sess.OnUpdate = func() {
		if app.Dispatcher != nil {
			app.Dispatcher(func() {})
		}
	}

	app.mu.Lock()
	tab := &TerminalTab{
		ID:    fmt.Sprintf("term-%d", len(app.Terminals)+1),
		Title: app.uniqueTerminalTitle(title),
		Sess:  sess,
	}
	tab.focusPending = true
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
	if app.CurrentSession != nil && strings.TrimSpace(app.CurrentSession.WorkspacePath) != "" {
		return app.CurrentSession.WorkspacePath
	}
	return "."
}

// StopTerminalSession 关闭指定终端：结束 PTY 并激活相邻标签。
func (app *ChatApp) StopTerminalSession(id string) {
	app.mu.Lock()
	idx := -1
	for i, t := range app.Terminals {
		if t != nil && t.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		app.mu.Unlock()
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

	if tab.Sess != nil {
		tab.Sess.Close()
	}
}

// CloseAllTerminals 关闭所有终端会话（应用退出时调用）。
func (app *ChatApp) CloseAllTerminals() {
	app.mu.Lock()
	tabs := app.Terminals
	app.Terminals = nil
	app.ActiveTerminalID = ""
	app.mu.Unlock()

	for _, t := range tabs {
		if t != nil && t.Sess != nil {
			t.Sess.Close()
		}
	}
}

// ToggleTerminalDrawer 开关底部终端抽屉；首次展开且没有会话时自动建一个。
func (app *ChatApp) ToggleTerminalDrawer() {
	app.TerminalDrawerOpen = !app.TerminalDrawerOpen
	if app.TerminalDrawerOpen && app.ActiveTerminalSession() == nil {
		app.StartTerminalSession()
	}
}

// EnsureTerminalSession 确保至少有一个终端会话在运行（侧栏「终端」入口用）。
func (app *ChatApp) EnsureTerminalSession() {
	if app.ActiveTerminalSession() == nil {
		app.StartTerminalSession()
	}
	app.TerminalDrawerOpen = true
	if tab := app.ActiveTerminalSession(); tab != nil {
		tab.focusPending = true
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
			display.Text(c, "终端", display.TextProps{FontSize: FontSmall, Strong: true}).
				TextColor(ui.RGB(226, 232, 240))
			display.Text(c, terminal.ShellName(terminal.Shell()), display.TextProps{FontSize: FontSmall}).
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
			// 回看历史时给一个明确的「不在最新」提示，点一下回到底部。
			if tab := app.ActiveTerminalSession(); tab != nil && tab.scroll > 0 {
				back := ui.ButtonBase(c).Height(20).Padding(0, 8).Radius(10).
					Background(ui.RGBA(255, 255, 255, 0.10)).AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorPointer).Label("回到最新")
				back.Children(func() {
					display.Text(c, fmt.Sprintf("↑ 历史 %d 行 · 回到最新", tab.scroll),
						display.TextProps{FontSize: FontCaption}).TextColor(ui.RGB(190, 198, 212))
				})
				if back.Clicked() {
					tab.scroll = 0
				}
			}
		})

		// 新建 / 关闭
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			plus := ui.ButtonBase(c).Size(24, 22).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label("新建终端")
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
				Cursor(ui.CursorPointer).Label("关闭终端面板")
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

	closed := false
	chip.Children(func() {
		titleColor := ui.RGB(150, 158, 174)
		if active {
			titleColor = ui.RGB(232, 238, 248)
		}
		display.Text(c, tab.Title, display.TextProps{FontSize: FontSmall, Strong: active, Rows: 1}).
			TextColor(titleColor)

		closeBtn := ui.ButtonBase(c).Size(14, 14).Radius(3).
			AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
			Label("关闭终端 " + tab.Title)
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
	}
}

// terminalBody 渲染激活会话的字符网格。
func (app *ChatApp) terminalBody(c *ui.Context, height float32) {
	tab := app.ActiveTerminalSession()
	if tab == nil || tab.Sess == nil {
		ui.Row(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Text(c, "点击 + 新建一个终端会话", display.TextProps{FontSize: FontSmall}).
				TextColor(ui.RGB(120, 128, 144))
		})
		return
	}

	// 网格尺寸由面板宽度和等宽字符宽度换算出列数，再由高度换算行数。
	// 面板宽度 = 窗口 - 左侧栏（若展开，含拖拽后的实际宽度）- 右侧面板（若展开，取收敛后的渲染宽度）。
	winW, _ := c.Size()
	panelW := winW
	if sw := app.sidebarWidth(c); sw > 0 {
		panelW -= sw
	}
	if pw := app.sidePaneWidth(c); pw > 0 {
		panelW -= pw
	}
	if panelW < 200 {
		panelW = 200
	}

	adv := app.terminalCellWidth(c)
	cellH := terminalFontSize * terminalLineGap

	cols := int((panelW - 2*terminalPaddingX) / adv)
	if cols < terminalMinCols {
		cols = terminalMinCols
	}
	rows := int((height - 2*terminalPaddingY) / cellH)
	if rows < terminalMinRows {
		rows = terminalMinRows
	}
	tab.Sess.Resize(cols, rows)

	// 回看行数按当前历史夹取（滚动过程中历史可能被截断/清空）。
	if back := tab.Sess.Scrollback(); tab.scroll > back {
		tab.scroll = back
	}
	if tab.scroll < 0 {
		tab.scroll = 0
	}
	snap := tab.Sess.SnapshotAt(tab.scroll)
	// 以会话实际网格为准（Resize 后可能被 shell 侧改写）。
	cols, rows = snap.Cols, snap.Rows

	// 网格几何供指针手势换算格子坐标；baseL 锚定这一帧的行号基准。
	tab.geom = terminalGeom{adv: adv, cellH: cellH, cols: cols, rows: rows, baseL: snap.Scrollback - tab.scroll}
	// 选区按内容坐标重定基（历史截断时修正锚点），渲染只取归一化结果。
	selFrom, selTo, hasSel := tab.sel.fromTo(snap.Scrollback)

	grid := ui.Column(c).FillWidth().FillHeight().Padding(terminalPaddingY, terminalPaddingX).
		Font("monospace").FontSize(terminalFontSize).LineHeight(terminalLineGap).
		Focusable().Cursor(ui.CursorText).Label("终端输入区")

	// 把系统输入法接到终端网格上（这也是「拼音打不进去」的根因）：
	// mygo 只在元素声明了 TextCaret 时才把它当文本输入目标，进而
	//   · 让 GTK 的 IMContext 接管按键（surface.go: textInput && filterKeypress），
	//   · 把组字（预编辑）作为 InputCompose 送进来；
	// 没有 TextCaret 时 IME 完全不介入，拼音字母会原样写进 PTY。
	// caret 相对元素边框盒，所以要加上内边距才是网格里那一格的位置。
	caretRect := ui.Rect{
		X: terminalPaddingX + float32(snap.CursorX)*adv,
		Y: terminalPaddingY + float32(snap.CursorY)*cellH,
		W: adv,
		H: cellH,
	}
	grid.TextCaret(caretRect)

	// 抽屉刚打开（或刚新建会话）时把焦点直接交给终端，用户可以立刻开始敲命令。
	// 用 Focus 而不是 AutoFocus（后者只在元素当帧新建时生效，网格是逐帧复用的）。
	// 焦点可能在同一帧被别的元素抢走（例如草稿态输入框在布局变化后被重建、
	// 触发 AutoFocus），所以一直重试到真正拿到焦点为止。
	if tab.focusPending {
		if grid.Focused() {
			tab.focusPending = false
		} else {
			grid.Focus()
		}
	}

	// 右键菜单（复制/粘贴/全选）挂在网格上；右键事件由 handleTerminalInput
	// 放行，经 mygo 的 menuPress 在这里弹出。
	app.terminalContextMenu(c, grid, tab)

	svc := c.Services()
	grid.HandleInput(func(ev ui.InputEvent) bool {
		return app.handleTerminalInput(tab, ev, svc)
	})

	grid.Children(func() {
		for y := 0; y < rows && y < len(snap.Lines); y++ {
			line := snap.Lines[y]
			// 这一行在选区里的列范围（不在选区里时 sx0 > sx1）。
			sx0, sx1 := 1, 0
			if hasSel {
				l := tab.geom.baseL + y
				if l >= selFrom.l && l <= selTo.l {
					sx0, sx1 = 0, cols-1
					if l == selFrom.l {
						sx0 = selFrom.x
					}
					if l == selTo.l {
						sx1 = selTo.x
					}
				}
			}
			app.terminalRow(c, line, y == snap.CursorY, snap.CursorX, snap.CursorVisible, sx0, sx1)
		}
		// 输入法组字：画在光标格上，用下划线提示「还没上屏」，
		// 底色取终端默认底色，避免被下面的字符透出来。
		if tab.preedit != "" {
			ui.Row(c).Absolute().
				Left(caretRect.X).Top(caretRect.Y).
				Height(caretRect.H).Children(func() {
				ui.Text(c, tab.preedit).Font("monospace").FontSize(terminalFontSize).
					TextColor(rgbToColor(defaultTerminalFg)).
					Background(rgbToColor(defaultTerminalBg)).
					Underline()
			})
		}
		if snap.Exited {
			display.Text(c, "[进程已退出]", display.TextProps{FontSize: FontSmall}).
				TextColor(ui.RGB(200, 120, 120))
		}
	})

	// 点击网格把焦点交给它，键盘输入才会直达 PTY。
	if grid.Clicked() {
		grid.Focus()
	}
}

// terminalCellWidth 量出等宽字体下一个字符的宽度（按 "M" 计算），并做下限保护。
func (app *ChatApp) terminalCellWidth(c *ui.Context) float32 {
	if app.terminalAdv > 0 {
		return app.terminalAdv
	}
	w, _ := c.MeasureText(0, ui.Span{Text: "M", Font: "monospace", Size: terminalFontSize})
	if w <= 0 {
		w = terminalFontSize * 0.6
	}
	app.terminalAdv = w
	return w
}

// terminalRow 渲染一行：把相邻同样式的字符合并成 run，减少元素数量。
// sx0/sx1 是选区在这行的列范围（闭区间；sx0 > sx1 表示整行不在选区里）。
func (app *ChatApp) terminalRow(c *ui.Context, line []terminal.Cell, isCursorRow bool, cursorX int, cursorVisible bool, sx0, sx1 int) {
	ui.Row(c).FillWidth().Height(terminalFontSize * terminalLineGap).Shrink(0).Children(func() {
		var (
			run      strings.Builder
			runStyle terminal.Style
			runSet   bool
		)
		flush := func() {
			if !runSet || run.Len() == 0 {
				run.Reset()
				return
			}
			text := run.String()
			el := ui.Text(c, text).Font("monospace").FontSize(terminalFontSize)
			fg, bg, hasBg := terminalColors(runStyle)
			el.TextColor(fg)
			if hasBg {
				el.Background(bg)
			}
			if runStyle.Bold {
				el.FontWeight(700)
			}
			if runStyle.Underline {
				el.Underline()
			}
			run.Reset()
		}

		for x, cell := range line {
			style := cell.Style
			// 选中格换选区底色（字色保留）。放在光标反色之前，
			// 光标落在选区里时仍反色可见（同 GNOME Terminal）。
			if x >= sx0 && x <= sx1 {
				style.Bg = terminalSelBg
				style.DefaultBg = false
			}
			// 光标画成反色方块：正文字色当底色、底色当字色。
			if cursorVisible && isCursorRow && x == cursorX {
				cursorBg := defaultTerminalFg
				if !style.DefaultFg {
					cursorBg = ansiRGB(style.Fg)
				}
				style.Bg = cursorBg
				style.DefaultBg = false
				style.DefaultFg = false
				style.Fg = defaultTerminalBg
				style.Reverse = false
			}
			if runSet && style != runStyle {
				flush()
			}
			runStyle, runSet = style, true
			ch := cell.Ch
			if ch == 0 || ch == ' ' {
				// mygo 会裁掉文本末尾的空格，用不换行空格代替，
				// 否则每个颜色段末尾的空格都会消失、整行左移错位。
				ch = '\u00A0'
			}
			run.WriteRune(ch)
		}
		flush()
	})
}

// terminalColors 把终端样式换成前景/背景色。
// 背景为默认背景时 hasBg 为 false，避免整行铺满深色块。
func terminalColors(st terminal.Style) (fg, bg ui.Color, hasBg bool) {
	fg = rgbToColor(defaultTerminalFg)
	if !st.DefaultFg {
		fg = rgbToColor(ansiRGB(st.Fg))
	}
	if !st.DefaultBg {
		bg, hasBg = rgbToColor(ansiRGB(st.Bg)), true
	} else {
		bg = rgbToColor(defaultTerminalBg)
	}
	if st.Reverse {
		fg, bg = bg, fg
		hasBg = true
	}
	return fg, bg, hasBg
}

// 默认前景/背景，与终端面板底色配套（深色终端）。
const (
	defaultTerminalFg uint32 = 0xD6DCE8
	defaultTerminalBg uint32 = 0x14161B
	// terminalSelBg 选区高亮底色：深蓝灰，压在默认底色上对比明显，
	// 又不至于盖掉 ANSI 字色（字色保留，只换底色）。
	terminalSelBg uint32 = 0x2F5180
)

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

// handleTerminalInput 把输入事件翻译成终端字节写回 PTY，并处理选区手势与
// 复制粘贴（spec §17）。返回 true 表示事件已被消费，避免继续冒泡到窗口快捷键。
func (app *ChatApp) handleTerminalInput(tab *TerminalTab, ev ui.InputEvent, svc ui.Services) bool {
	if tab == nil || tab.Sess == nil {
		return false
	}

	switch ev.Kind {
	case ui.InputPointerDown, ui.InputPointerMove, ui.InputPointerUp:
		// 选区手势（左键）；右键放行给 mygo 弹 ContextMenu。
		return app.handleTerminalPointer(tab, ev)
	case ui.InputScroll:
		// 滚轮回看历史：DY 向下为正，向上翻是负值。按行高换算，至少一行。
		if ev.DY == 0 {
			return true
		}
		step := int(ev.DY / (terminalFontSize * terminalLineGap))
		if step == 0 {
			step = 1
			if ev.DY < 0 {
				step = -1
			}
		}
		back := tab.Sess.Scrollback()
		next := tab.scroll - step
		if next < 0 {
			next = 0
		}
		if next > back {
			next = back
		}
		tab.scroll = next
		return true
	case ui.InputCompose:
		// 输入法组字（拼音还没选词）：只更新预编辑串，绝不写进 PTY，
		// 否则会把 "nihao" 这类拉丁串打进 shell。空串表示组字结束。
		tab.preedit = ev.Text
		return true
	case ui.InputCommand:
		// 菜单栏/系统投递的编辑命令（macOS 的 Cmd+C/V 走这条路）。
		switch ev.Text {
		case "copy":
			tab.copySelection(svc)
			return true
		case "paste", "pasteAndMatchStyle":
			tab.pasteClipboard(svc)
			return true
		case "selectAll":
			tab.selectAll()
			return true
		}
		return false
	case ui.InputText:
		// 上屏：先清掉预编辑，再把提交的文本写进 PTY。
		tab.preedit = ""
		tab.scroll = 0
		tab.sel.clear()
		if ev.Text == "" {
			return false
		}
		_ = tab.Sess.Write([]byte(ev.Text))
		return true
	case ui.InputKeyDown:
		// Ctrl+Shift+C/V 是终端约定的复制/粘贴（Ctrl+C 必须保持 SIGINT，
		// 不能借用），在终端内消费掉，不再冒泡给应用。
		if ev.Mods&ui.Ctrl != 0 && ev.Mods&ui.Shift != 0 {
			if ev.Key == ui.KeyC {
				tab.copySelection(svc)
				return true
			}
			if ev.Key == ui.KeyV {
				tab.pasteClipboard(svc)
				return true
			}
		}
		if seq := terminalKeySequence(ev); seq != "" {
			// 组字期间按下控制键/回车：丢弃未上屏的拼音，与原版终端一致；
			// 同时回到实时屏幕（在历史里按键时，用户想操作的是当前提示符）。
			tab.preedit = ""
			tab.scroll = 0
			tab.sel.clear()
			_ = tab.Sess.Write([]byte(seq))
			return true
		}
	}
	return false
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
