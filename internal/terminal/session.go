// Package terminal 提供无 CGO 的 PTY 终端会话：
// 启动本机 shell，把 PTY 输出喂给 VT 解析器（vt10x），并对外暴露可渲染的字符网格。
//
// 设计边界：
//   - 只负责「会话 + 屏幕状态」，不涉及任何 UI 类型，UI 层从这里取快照自行绘制；
//   - 所有导出方法线程安全（内部一把锁），读取快照与写入按键可来自不同协程；
//   - 不实现完整 VT100（滚动区、鼠标上报等），覆盖 shell 日常交互的常用子集即可。
package terminal

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/hinshun/vt10x"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/pkg/shell"
)

// DefaultCols/DefaultRows 会话创建时的初始网格尺寸，随后由 UI 按面板尺寸 Resize。
const (
	DefaultCols = 120
	DefaultRows = 30
)

// maxScrollback 是保留的回溯行数上限（约 4000 行，足够翻看一次长输出）。
// vt10x 本身没有滚动缓冲，这里用「前后两帧屏幕行指纹对齐」的方式把滚出屏幕的
// 行攒下来：整行向前平移即判定为滚动，遇到全屏程序（alt screen）不记录。
const maxScrollback = 4000

// Style 表示一格字符的样式，UI 层据此上色。
type Style struct {
	Fg, Bg    uint32
	DefaultFg bool
	DefaultBg bool
	Bold      bool
	Italic    bool
	Underline bool
	Reverse   bool
}

// Cell 是屏幕上的一个字符格。
type Cell struct {
	Ch    rune
	Style Style
}

// Snapshot 是某一帧的终端屏幕快照。
type Snapshot struct {
	Cols, Rows int
	// Lines 每行长度为 Cols，空白格 Ch 为空格。
	Lines [][]Cell
	// Cursor 是光标位置（0 起）；CursorVisible 为 false 时不画光标。
	CursorX, CursorY int
	CursorVisible    bool
	// Title 是 shell 通过 OSC 设置过的窗口标题（可能为空）。
	Title string
	// Scrollback 是当前可向上回看的行数（0 表示没有历史）。
	Scrollback int
	// Exited 表示 shell 已退出；ExitErr 为退出原因（正常退出为 nil）。
	Exited  bool
	ExitErr error
}

// Session 是一个运行中的 PTY 终端会话。
type Session struct {
	mu sync.Mutex
	// proc 是该平台的终端后端：POSIX 实现是 /dev/ptmx，Windows 实现是
	// ConPTY。抽象成接口后，上层（快照/滚动/WebSocket）不再关心平台。
	proc   ptyProc
	vt     vt10x.Terminal
	title  string
	exited bool
	err    error
	closed bool

	// OnUpdate 在每次有输出写入后被调用（在读取协程内），UI 用它触发重绘。
	OnUpdate func()

	// listeners 记录实时输出订阅者（如 WebSocket 客户端流式下发）
	nextListenerID uint64
	listeners      map[uint64]func([]byte)

	// history 保存滚出屏幕顶部的行（最旧在前），供滚轮回看。
	history [][]Cell
}

// Shell 返回当前环境使用的 shell 可执行文件。
//
// 非 Windows：$SHELL，缺失时 /bin/bash、/bin/sh（原有行为）。
// Windows：没有 $SHELL 的语义（Git Bash 会注入无效的 /usr/bin/bash），
// 用 pkg/shell.ResolveTerminal 挑一个——它与桌面终端（mygo 插件）的
// 选择顺序一致，因此标题显示的 shell 就是实际在跑的那个。
// 此前 Windows 上这里会拼出 "/bin/sh" 这种不存在的路径。
func Shell() string {
	return shell.ResolveTerminal().Path
}

// ShellName 返回 shell 的短名（如 zsh、bash），用于终端标题。
func ShellName(shell string) string {
	base := filepath.Base(shell)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// shellPreference 读取「集成终端 Shell」偏好（config.terminal.shell）。
//
// 为什么在这里读盘而不是让调用方传入：桌面端由 ChatApp 直接持有偏好，
// 但 Web 端（cmd/web 与桌面内嵌 webapi）走的是 http handler → New 的路径，
// 没有 ChatApp 可问。两边共用同一个落盘事实，行为才不会分叉。
// 读盘失败按自动选择处理：终端不该因为配置读不出来就打不开。
func shellPreference() string {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return ""
	}
	return cfg.Terminal.ShellValue()
}

// New 在 dir 目录下启动一个新的 shell 会话。
// cols/rows 是初始网格尺寸；dir 为空时使用进程当前目录。
//
// 平台差异在这里收敛：POSIX 用 /dev/ptmx（ptyproc_unix.go），
// Windows 用 ConPTY（ptyproc_windows.go）。上层只看到 ptyProc。
func New(dir string, cols, rows int) (*Session, error) {
	return newSessionWithSpec(dir, cols, rows, shell.ResolvePreference(shellPreference()))
}

// newSessionWithSpec 用指定的 shell 启动会话。
//
// 单独抽出来是为了测试：默认路径起的是用户自己的 login shell（bash/zsh -l），
// rc 文件里可能挂着 p10k、zinit、nvm 之类，启动时间从毫秒到数秒不等，
// 甚至会在 rc 里拉网络。用例要验证的是终端行为（滚动回溯、resize、
// 输出监听），不该由开发者的 shell 配置决定成败。
func newSessionWithSpec(dir string, cols, rows int, spec shell.Spec) (*Session, error) {
	if cols <= 0 {
		cols = DefaultCols
	}
	if rows <= 0 {
		rows = DefaultRows
	}
	if dir == "" {
		dir = "."
	}

	proc, err := startPTY(dir, cols, rows, spec)
	if err != nil {
		return nil, fmt.Errorf("terminal: start %s: %w", spec.Path, err)
	}

	s := &Session{
		proc:      proc,
		vt:        vt10x.New(vt10x.WithSize(cols, rows)),
		listeners: make(map[uint64]func([]byte)),
	}

	go s.readLoop()
	return s, nil
}

// shellEnv 继承当前环境，但强制一个支持颜色的 TERM 与 UTF-8 locale。
func shellEnv() []string {
	// Windows 上先清洗宿主环境：从 Git Bash / WSL 启动时会带着
	// SHELL=/usr/bin/bash 与 /c/... 形式的 PATH，终端里的 shell 拉起的
	// 子进程（node、git、npx）会找不到。POSIX 平台原样透传。
	env := shell.SanitizeEnv(os.Environ())
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "TERM="), strings.HasPrefix(kv, "COLORTERM="), strings.HasPrefix(kv, "LC_ALL="):
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
	return out
}

// readLoop 持续把 PTY 输出喂给 VT 解析器。
func (s *Session) readLoop() {
	// proc 必须在锁内取快照：New 返回后调用方可能立刻 Close（例如
	// TestSessionCloseIsIdempotent），Close 会在锁内把 s.proc 置 nil。
	// 裸读 s.proc 与该写并发会被 -race 判为数据竞争（读到的还是旧接口，
	// 功能上碰巧没事，但不是可以依赖的语义）。
	s.mu.Lock()
	proc := s.proc
	s.mu.Unlock()
	if proc == nil {
		return
	}
	reader := bufio.NewReaderSize(proc, 32*1024)
	buf := make([]byte, 32*1024)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			s.mu.Lock()
			if !s.closed {
				s.feedLocked(buf[:n])
				s.title = s.vt.Title()
			}
			cb := s.OnUpdate
			var notifyList []func([]byte)
			if len(s.listeners) > 0 {
				notifyList = make([]func([]byte), 0, len(s.listeners))
				for _, fn := range s.listeners {
					notifyList = append(notifyList, fn)
				}
			}
			s.mu.Unlock()

			if cb != nil {
				cb()
			}
			for _, fn := range notifyList {
				fn(buf[:n])
			}
		}
		if err != nil {
			s.mu.Lock()
			s.exited = true
			if err != io.EOF {
				s.err = err
			}
			cb := s.OnUpdate
			s.mu.Unlock()
			if cb != nil {
				cb()
			}
			return
		}
	}
}

// AddOutputListener 注册一个原始输出监听器，返回用于注销的清理函数。
func (s *Session) AddOutputListener(listener func([]byte)) func() {
	if listener == nil {
		return func() {}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listeners == nil {
		s.listeners = make(map[uint64]func([]byte))
	}
	s.nextListenerID++
	id := s.nextListenerID
	s.listeners[id] = listener

	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.listeners, id)
	}
}

// Write 把按键字节写入 PTY（相当于用户在终端里敲键盘）。
func (s *Session) Write(b []byte) error {
	s.mu.Lock()
	proc := s.proc
	closed := s.closed || s.exited
	s.mu.Unlock()
	if closed || proc == nil {
		return nil
	}
	_, err := proc.Write(b)
	return err
}

// Resize 调整 PTY 与 VT 解析器的网格尺寸。
func (s *Session) Resize(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.exited || s.proc == nil {
		return
	}
	curCols, curRows := s.vt.Size()
	if curCols == cols && curRows == rows {
		return
	}
	s.vt.Resize(cols, rows)
	_ = s.proc.Resize(cols, rows)
}

// Snapshot 返回当前屏幕的可渲染快照（光标在实时位置）。
func (s *Session) Snapshot() Snapshot {
	return s.SnapshotAt(0)
}

// SnapshotAt 返回向上回看 offset 行后的快照：offset=0 即实时屏幕。
// 回看时只借出历史行，不改变会话状态；光标在回看态下隐藏（同真实终端）。
func (s *Session) SnapshotAt(offset int) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	cols, rows := s.vt.Size()
	live := s.readScreenLocked(cols, rows)
	if offset < 0 {
		offset = 0
	}
	lines := live
	scrolled := false
	if offset > 0 {
		if offset > len(s.history) {
			offset = len(s.history)
		}
		if offset > 0 {
			scrolled = true
			lines = s.windowLocked(live, offset, cols, rows)
		}
	}

	snap := Snapshot{
		Cols:       cols,
		Rows:       rows,
		Title:      s.title,
		Exited:     s.exited,
		ExitErr:    s.err,
		Lines:      lines,
		Scrollback: len(s.history),
	}
	cursor := s.vt.Cursor()
	snap.CursorX, snap.CursorY = cursor.X, cursor.Y
	snap.CursorVisible = s.vt.CursorVisible() && !s.exited && !scrolled
	return snap
}

// Scrollback 返回当前可回看的行数。
func (s *Session) Scrollback() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.history)
}

// readScreenLocked 把 vt10x 的当前屏幕读成 Cell 网格。
func (s *Session) readScreenLocked(cols, rows int) [][]Cell {
	lines := make([][]Cell, rows)
	for y := 0; y < rows; y++ {
		line := make([]Cell, cols)
		for x := 0; x < cols; x++ {
			g := s.vt.Cell(x, y)
			ch := g.Char
			if ch == 0 {
				ch = ' '
			}
			line[x] = Cell{Ch: ch, Style: styleOf(g)}
		}
		lines[y] = line
	}
	return lines
}

// feedLocked 把 PTY 输出喂给 vt10x，同时把滚出屏幕顶部的行记进 history。
//
// vt10x 没有滚动缓冲，也不报告滚动事件。这里按行切块喂解析器：光标已在末行时，
// 一次换行最多把屏幕顶行挤出去一行，所以在写这一块之前把顶行取下来，写完若
// 顶行变了就说明真的滚动了。这样检测代价是「每行一次 O(cols) 拷贝」，与输出量
// 线性相关，不依赖 UI 的刷新频率（整块直写会在一次突发里滚掉几十行、无法回推）。
func (s *Session) feedLocked(buf []byte) {
	if s.vt.Mode()&vt10x.ModeAltScreen != 0 {
		// 全屏程序（vim/less 等）自己不滚屏，不记历史。
		_, _ = s.vt.Write(buf)
		return
	}
	start := 0
	for i := 0; i < len(buf); i++ {
		if buf[i] != '\n' {
			continue
		}
		s.feedChunkLocked(buf[start : i+1])
		start = i + 1
	}
	if start < len(buf) {
		// 末尾没有换行的残块不会引起滚动。
		_, _ = s.vt.Write(buf[start:])
	}
}

// feedChunkLocked 写入一行（含换行）的输出，必要时把它顶掉的那一行收进历史。
func (s *Session) feedChunkLocked(chunk []byte) {
	cols, rows := s.vt.Size()
	if cols <= 0 || rows <= 1 {
		_, _ = s.vt.Write(chunk)
		return
	}
	atBottom := s.vt.Cursor().Y >= rows-1
	var top []Cell
	if atBottom {
		top = s.readLineLocked(0, cols)
	}
	_, _ = s.vt.Write(chunk)
	if !atBottom || s.vt.Mode()&vt10x.ModeAltScreen != 0 {
		return
	}
	now := s.readLineLocked(0, cols)
	// 顶行没变说明这一行没有把屏幕顶出去（比如只是在末行重画）。
	if sameLine(top, now) || isBlankLine(top) {
		return
	}
	s.history = append(s.history, top)
	if len(s.history) > maxScrollback {
		s.history = append([][]Cell(nil), s.history[len(s.history)-maxScrollback:]...)
	}
}

// readLineLocked 读屏幕第 y 行。
func (s *Session) readLineLocked(y, cols int) []Cell {
	line := make([]Cell, cols)
	for x := 0; x < cols; x++ {
		g := s.vt.Cell(x, y)
		ch := g.Char
		if ch == 0 {
			ch = ' '
		}
		line[x] = Cell{Ch: ch, Style: styleOf(g)}
	}
	return line
}

// sameLine 比较两行是否完全一致。
func sameLine(a, b []Cell) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// windowLocked 用历史行 + 实时行拼出回看窗口（宽度对齐当前列数）。
// 内容 = history ++ 实时屏幕；窗口取 [len(history)-offset, +rows)。
func (s *Session) windowLocked(live [][]Cell, offset, cols, rows int) [][]Cell {
	start := len(s.history) - offset
	out := make([][]Cell, 0, rows)
	for _, line := range s.history[start:] {
		if len(out) == rows {
			break
		}
		out = append(out, fitLine(line, cols))
	}
	for i := 0; len(out) < rows && i < len(live); i++ {
		out = append(out, live[i])
	}
	return out
}

// fitLine 把历史行裁/补到 cols 宽（Resize 后历史行可能更宽或更窄）。
//
// 补宽格子必须显式带上「默认样式」：Style 的零值是
// `DefaultBg=false, Bg=0`，渲染层会据此判定「这一格有显式背景」，
// 画成 ANSI 0 号黑底（#1B1D23），与周围默认底色（#14161B）形成明显色块。
// 这正是「非全屏跑命令 → 切全屏 → 出现两块不同底色」的根因：
// 全屏后列数变大，历史行被这里补宽，补出的格子就带上了黑底。
func fitLine(line []Cell, cols int) []Cell {
	out := make([]Cell, cols)
	copy(out, line)
	for i := len(line); i < cols; i++ {
		out[i] = defaultCell()
	}
	return out
}

// defaultCell 返回一个使用终端默认前/底色的空白格。
// 与 styleOf 对 vt10x.DefaultFG/DefaultBG 的处理保持一致，
// 保证「补出来的格子」和「vt 自己产出的空格子」渲染完全相同。
func defaultCell() Cell {
	return Cell{
		Ch:    ' ',
		Style: Style{DefaultFg: true, DefaultBg: true},
	}
}

// isBlankLine 判断一行是否全为空格（默认样式）。
func isBlankLine(line []Cell) bool {
	for _, c := range line {
		if c.Ch != ' ' && c.Ch != 0 {
			return false
		}
	}
	return true
}

// vt10x 把 SGR 属性存进 Glyph.Mode，但对应的 attr* 位常量没有导出。
// 这里按上游 state.go 的声明顺序镜像一份，只取渲染需要的四位。
const (
	vAttrReverse   int16 = 1 << iota // attrReverse
	vAttrUnderline                   // attrUnderline
	vAttrBold                        // attrBold
	_                                // attrGfx
	vAttrItalic                      // attrItalic
)

// StyleOf 暴露给测试与 UI：把 vt10x 的 glyph 转成本包样式。
func styleOf(g vt10x.Glyph) Style {
	st := Style{
		Bold:      g.Mode&vAttrBold != 0,
		Italic:    g.Mode&vAttrItalic != 0,
		Underline: g.Mode&vAttrUnderline != 0,
		Reverse:   g.Mode&vAttrReverse != 0,
	}
	switch {
	case g.FG == vt10x.DefaultFG:
		st.DefaultFg = true
	case g.FG >= 1<<24:
		st.DefaultFg = true
	default:
		st.Fg = uint32(g.FG)
	}
	switch {
	case g.BG == vt10x.DefaultBG:
		st.DefaultBg = true
	case g.BG >= 1<<24:
		st.DefaultBg = true
	default:
		st.Bg = uint32(g.BG)
	}
	return st
}

// Close 结束会话并回收 PTY。
func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	proc := s.proc
	s.proc = nil
	s.mu.Unlock()

	if proc != nil {
		_ = proc.Close()
	}
}

// Exited 报告 shell 是否已退出。
func (s *Session) Exited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exited || s.closed
}

// PlainText 返回屏幕纯文本（用于测试断言）。
func (s *Session) PlainText() string {
	snap := s.Snapshot()
	var b strings.Builder
	for _, line := range snap.Lines {
		for _, cell := range line {
			b.WriteRune(cell.Ch)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
