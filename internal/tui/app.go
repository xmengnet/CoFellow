package tui

import (
	"strings"
	"sync"

	"github.com/mattn/go-runewidth"
	"time"
)

// App 是 TUI 的状态与主循环。
//
// 分三层：
//   - transcript：对话内容（用户消息、思考块、工具卡、助手正文）；
//   - editor：输入框；
//   - status：底部状态栏（模型、上下文、提示）。
//
// 渲染顺序固定为 transcript → 输入框 → 状态栏。所有层拼成一个字符串
// 数组交给 Screen，由它做差量。
type App struct {
	mu sync.Mutex

	transcript *Container
	screen     *Screen
	editor     *Editor

	// state 是交互状态。
	state AppState

	// 底部状态栏字段。
	modelName   string
	contextInfo string
	statusMsg   string
	workspace   string

	// 流式正文与思考块（每轮重建）。
	assistant *StreamingText
	thinking  *ThinkingBlock

	// 事件回调：主循环把提交与中断转交给外部。
	onSubmit func(text string)
	onStop   func()
	// onDecide 接收浮层的作答结果（审批/提问/方案）。
	onDecide func(Decision)
	// overlay 是当前浮层；nil 表示没有。
	overlay *Overlay
	// completion 是输入补全浮层。
	completion *CompletionMenu
	// completer 提供补全候选（宿主注入）。
	completer Completer

	// pendingTool 在测试与调试时记录最近一次工具卡。
	lastCompletionQuery string

	// 当前轮的进行状态。
	running bool
	// renderCh 是渲染请求通道，由 Run 设置。
	renderCh chan struct{}
	// 展开切换用：记录当前展开状态。
	detailExpanded bool
}

// AppState 是交互状态机。
type AppState int

const (
	// StateIdle 空闲，可输入。
	StateIdle AppState = iota
	// StateStreaming 轮次执行中。
	StateStreaming
	// StateAwaitingPermission 等待审批。
	StateAwaitingPermission
)

// NewApp 创建 TUI 应用。
func NewApp(screen *Screen) *App {
	return &App{
		transcript: NewContainer(),
		screen:     screen,
		editor:     NewEditor(),
		state:      StateIdle,
		completion: NewCompletionMenu(),
	}
}

// SetModel 更新状态栏的模型名。
func (a *App) SetModel(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modelName = name
}

// SetWorkspace 更新状态栏的工作区。
func (a *App) SetWorkspace(path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.workspace = path
}

// SetContextInfo 更新状态栏的上下文占用（如 "45k/128k"）。
func (a *App) SetContextInfo(info string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.contextInfo = info
}

// SetStatus 更新状态栏的一行提示。
func (a *App) SetStatus(msg string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.statusMsg = msg
}

// SetOnSubmit 注册提交回调。
func (a *App) SetOnSubmit(fn func(string)) { a.onSubmit = fn }

// SetOnStop 注册停止回调。
func (a *App) SetOnStop(fn func()) { a.onStop = fn }

// SetOnDecide 注册浮层作答回调。
func (a *App) SetOnDecide(fn func(Decision)) { a.onDecide = fn }

// SetCompleter 注入补全候选来源。
func (a *App) SetCompleter(c Completer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.completer = c
}

// refreshCompletionLocked 根据输入与光标刷新补全浮层。
func (a *App) refreshCompletionLocked() {
	if a.completion == nil {
		return
	}
	// 浮层（审批/提问）打开时不做补全：用户的注意力在作答上。
	if a.overlay != nil {
		a.completion.Visible = false
		return
	}
	row, col := a.editor.Cursor()
	caret := a.editor.runeOffsetAt(row, col)
	a.completion.Update(a.editor.Text(), caret, a.completer)
}

// CompletionVisible 报告补全浮层是否打开（供测试）。
func (a *App) CompletionVisible() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.completion != nil && a.completion.Visible
}

// CompletionItems 返回当前候选（供测试）。
func (a *App) CompletionItems() []Completion {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.completion == nil {
		return nil
	}
	return a.completion.Items
}

// applyCompletionLocked 把当前候选写进编辑器。
func (a *App) applyCompletionLocked() bool {
	item, ok := a.completion.Current()
	if !ok {
		return false
	}
	a.completion.Visible = false
	// 用候选替换触发符之后的部分（起始位置由菜单记录）。
	a.editor.ReplaceRange(a.completion.Start, a.completion.Caret, item.Insert)
	return true
}

// ShowPermission 显示权限审批浮层。
func (a *App) ShowPermission(v *PermissionAskedView) {
	a.mu.Lock()
	a.overlay = NewPermissionOverlay(v)
	a.state = StateAwaitingPermission
	a.mu.Unlock()
	a.RequestRender()
}

// ShowQuestion 显示提问浮层。
func (a *App) ShowQuestion(v *QuestionAskedView) {
	a.mu.Lock()
	a.overlay = NewQuestionOverlay(v)
	a.state = StateAwaitingPermission
	a.mu.Unlock()
	a.RequestRender()
}

// ShowPlanApproval 显示方案审批浮层。
func (a *App) ShowPlanApproval(v *PlanApprovalView) {
	a.mu.Lock()
	a.overlay = NewPlanOverlay(v)
	a.state = StateAwaitingPermission
	a.mu.Unlock()
	a.RequestRender()
}

// HasOverlay 报告是否有浮层在等待作答。
func (a *App) HasOverlay() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.overlay != nil
}

// dismissOverlayLocked 收起浮层并回到对话状态。
func (a *App) dismissOverlayLocked() {
	a.overlay = nil
	// 如果轮次仍在跑就回到 streaming，否则回到 idle。
	if a.running {
		a.state = StateStreaming
	} else {
		a.state = StateIdle
	}
}

// BeginUserMessage 把用户输入追加到对话流。
func (a *App) BeginUserMessage(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.transcript.Add(NewText("")) // 与上一条留空行
	a.transcript.Add(NewUserMessage(text))
}

// BeginAssistant 开始一段新的助手正文。
func (a *App) BeginAssistant() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.assistant = NewStreamingText("")
	a.transcript.Add(a.assistant)
}

// AppendAssistant 追加正文增量。
func (a *App) AppendAssistant(chunk string) {
	a.mu.Lock()
	if a.assistant == nil {
		a.assistant = NewStreamingText("")
		a.transcript.Add(a.assistant)
	}
	a.assistant.Append(chunk)
	// 子组件自己已标脏，容器只需重拼一次。不标脏容器的话它会直接返回
	// 上一帧的缓存——表现为「流式输出不实时，要等整轮结束才出现」。
	a.transcript.MarkDirty()
	a.mu.Unlock()
	a.RequestRender()
}

// BeginThinking 开始一段思考。
func (a *App) BeginThinking() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.thinking = NewThinkingBlock()
	a.transcript.Add(a.thinking)
}

// AppendThinking 追加思考增量。
func (a *App) AppendThinking(chunk string) {
	a.mu.Lock()
	if a.thinking == nil {
		a.thinking = NewThinkingBlock()
		a.transcript.Add(a.thinking)
	}
	a.thinking.Append(chunk)
	a.transcript.MarkDirty()
	a.mu.Unlock()
	a.RequestRender()
}

// EndThinking 结束思考块。
func (a *App) EndThinking() {
	a.mu.Lock()
	if a.thinking != nil {
		a.thinking.Done()
		// 清掉引用：下一轮的 BeginThinking 必须新建一个块，
		// 否则思考内容会被追加到上一轮的块里。
		a.thinking = nil
	}
	a.transcript.MarkDirty()
	a.mu.Unlock()
	a.RequestRender()
}

// StartTool 记录一次工具调用开始，返回卡片句柄。
//
// 返回的卡片结算后必须调用 a.InvalidateTranscript()，否则父容器的缓存
// 不会失效，界面会永远停在「运行中」——这是保留模式渲染最容易踩的坑。
func (a *App) StartTool(name, args string) *ToolCard {
	card := NewToolCard(name, args)
	a.mu.Lock()
	a.transcript.Add(card)
	a.mu.Unlock()
	a.RequestRender()
	return card
}

// SettleTool 结算一张工具卡并刷新对话流。
//
// 单独提供这个方法而不是让调用方直接用 card.Settle：
// 结算必须同时让父容器失效，两件事绑在一起才不会漏。
func (a *App) SettleTool(card *ToolCard, output string, isError bool, elapsed time.Duration) {
	a.mu.Lock()
	card.Settle(output, isError, elapsed)
	a.transcript.MarkDirty()
	a.mu.Unlock()
	a.RequestRender()
}

// InvalidateTranscript 让对话流整棵树失效（子组件内容变化后调用）。
func (a *App) InvalidateTranscript() {
	a.mu.Lock()
	a.transcript.Invalidate()
	a.mu.Unlock()
	a.RequestRender()
}

// SetState 更新交互状态。
func (a *App) SetState(s AppState) {
	a.mu.Lock()
	a.state = s
	a.running = s == StateStreaming
	a.mu.Unlock()
	a.RequestRender()
}

// State 返回当前状态。
func (a *App) State() AppState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

// Run 跑主事件循环，处理按键直到收到退出信号。
//
// 输入来源是 raw mode 下的字节流；渲染由 RequestRender 触发，
// 节流写屏幕。返回 false 表示用户要求退出。
func (a *App) Run(input <-chan []byte, quit <-chan struct{}) {
	renderCh := make(chan struct{}, 1)
	a.renderCh = renderCh

	go func() {
		for {
			select {
			case <-renderCh:
				a.render()
			case <-quit:
				return
			}
		}
	}()
	a.RequestRender()

	for {
		select {
		case <-quit:
			return
		case data, ok := <-input:
			if !ok {
				return
			}
			if a.handleKeys(ParseKeys(data)) {
				return
			}
		}
	}
}

// renderCh 是渲染请求通道，由 Run 设置。
func (a *App) RequestRender() {
	if a.renderCh == nil {
		return
	}
	select {
	case a.renderCh <- struct{}{}:
	default: // 已有待处理的渲染，合并请求
	}
}

// render 组装全部组件并交给 Screen。
func (a *App) render() {
	a.mu.Lock()
	width, _ := a.screen.Size()

	var all []string
	all = append(all, a.transcript.Render(width)...)

	// 浮层紧贴对话流之后、输入框之前：它是「打断对话的问答」，
	// 位置要显眼但不能盖住用户正在输入的内容。
	if a.overlay != nil {
		all = append(all, "")
		all = append(all, a.overlay.Render(width)...)
	}

	// 补全浮层贴在输入框**上方**：它是输入的附属面板，
	// 放下面会把状态栏挤走，也离光标更远。
	if a.completion != nil && a.completion.Visible {
		all = append(all, a.completion.Render(width)...)
	}

	// 输入框与状态栏之间留一个空行，避免贴得太紧。
	all = append(all, "")
	inputStart := len(all)
	inputLines, curLine, curCol := a.renderInput(width)
	all = append(all, inputLines...)
	all = append(all, "", a.renderStatus(width))

	// 光标必须落回输入框：内联渲染画完后停在末行（状态栏），
	// 不移回去的话用户敲的字和输入法预编辑都会写在状态栏上。
	cursorLine := -1
	if curLine >= 0 {
		cursorLine = inputStart + curLine
	}
	a.mu.Unlock()

	a.screen.RenderAt(all, cursorLine, curCol)
}

// renderInput 渲染输入框，并返回光标在返回行里的位置。
//
// cursorLine 是 lines 的下标（-1 表示不定位），cursorCol 是显示列（0-based）。
// 输入超过一行宽度时会换行，光标位置按换行后的实际行列算。
func (a *App) renderInput(width int) (lines []string, cursorLine, cursorCol int) {
	prompt := "❯ "
	if a.state == StateStreaming {
		prompt = "… "
	}
	prefixW := StringWidth(prompt)
	avail := width - prefixW
	if avail < 1 {
		avail = 1
	}

	text := a.editor.Text()
	editorLines := strings.Split(text, "\n")
	row, _ := a.editor.Cursor()
	col := a.editor.CursorColumn()

	cursorLine = -1
	for i, line := range editorLines {
		prefix := "  "
		if i == 0 {
			prefix = prompt
		}
		wrapped, wrapLine, wrapCol := wrapInputLine(line, avail, col)
		for j, w := range wrapped {
			p := prefix
			if j > 0 {
				p = strings.Repeat(" ", prefixW)
			}
			lines = append(lines, FgGreen+p+Reset+w)
			if i == row && j == wrapLine {
				cursorLine = len(lines) - 1
				cursorCol = prefixW + wrapCol
			}
		}
	}

	if a.editor.IsEmpty() {
		hint := "输入你的任务，/ 查看命令，Ctrl+D 退出"
		if a.overlay != nil {
			// 浮层打开时输入框不是主操作，提示改成「有问题待回答」，
			// 否则用户会对着输入框打字却不知道要先作答。
			hint = "请先回答上方的问题"
		}
		lines = []string{FgGreen + prompt + Reset + Dim + hint + Reset}
		cursorLine = 0
		cursorCol = prefixW
	}
	return lines, cursorLine, cursorCol
}

// wrapInputLine 把一行输入按可用宽度换行，并给出光标在换行后的位置。
//
// 光标列是显示列（CJK 算两列），与 Editor.CursorColumn 同口径。
// 不换行的话，长输入会超出终端宽度自动折行，渲染器的「上移 N 行」
// 就会算错，整块界面错位。
func wrapInputLine(line string, width, cursorCol int) (out []string, curLine, curCol int) {
	if width <= 0 {
		return []string{line}, 0, cursorCol
	}
	var cur strings.Builder
	curW := 0
	placed := false
	flush := func() {
		out = append(out, cur.String())
		cur.Reset()
		curW = 0
		curLine++
	}
	for _, r := range line {
		w := runewidth.RuneWidth(r)
		if curW+w > width && curW > 0 {
			// 光标正好落在换行点：它属于下一行的行首，不是本行末尾。
			atBoundary := !placed && cursorCol == curW
			flush()
			if atBoundary {
				curCol = 0
				placed = true
			}
		}
		if !placed && curW >= cursorCol {
			curCol = curW
			placed = true
		}
		cur.WriteRune(r)
		curW += w
	}
	out = append(out, cur.String())
	if !placed {
		curCol = curW
	}
	return out, curLine, curCol
}

// renderStatus 渲染底部状态栏。
func (a *App) renderStatus(width int) string {
	var parts []string
	if a.modelName != "" {
		parts = append(parts, a.modelName)
	}
	if a.contextInfo != "" {
		parts = append(parts, "上下文 "+a.contextInfo)
	}
	if a.workspace != "" {
		parts = append(parts, a.workspace)
	}
	left := strings.Join(parts, " · ")

	right := ""
	switch a.state {
	case StateStreaming:
		right = "Ctrl+C 停止"
	case StateAwaitingPermission:
		right = "等待审批"
	}
	if a.statusMsg != "" {
		right = a.statusMsg
	}

	if right == "" {
		return Dim + Truncate(left, width) + Reset
	}
	// 左右对齐：右侧贴边。
	pad := width - StringWidth(left) - StringWidth(right)
	if pad < 1 {
		return Dim + Truncate(left+" "+right, width) + Reset
	}
	return Dim + left + strings.Repeat(" ", pad) + right + Reset
}

// handleKeys 处理一批按键。
func (a *App) handleKeys(keys []Key) (quit bool) {
	for _, k := range keys {
		if a.handleKey(k) {
			return true
		}
	}
	a.RequestRender()
	return false
}

// handleKey 处理单个按键，返回是否要求退出。
func (a *App) handleKey(k Key) bool {
	// 粘贴优先：整段插入，不再走按键路径。
	// 否则粘贴内容里的回车会被当成提交、Tab 变成换行。
	if k.Paste != "" {
		a.mu.Lock()
		// 浮层打开时不接收粘贴：用户此刻在作答，把大段文本塞进输入框
		// 没有任何作用，还会让人以为作答失败。
		if a.overlay == nil {
			a.editor.Insert(k.Paste)
			a.refreshCompletionLocked()
		}
		a.mu.Unlock()
		a.RequestRender()
		return false
	}

	// 浮层打开时输入全部导向浮层：对话流的输入快捷键必须让位，
	// 否则用户按 Enter 会把草稿发出去，而不是回答问题。
	if a.HasOverlay() {
		return a.handleOverlayKey(k)
	}

	// 补全浮层打开时，上下键与 Tab/Enter 优先给补全：
	// 用户在选候选，不该同时翻历史或提交。
	if a.completionOpen() && a.handleCompletionKey(k) {
		return false
	}

	// Ctrl 组合优先，不受输入状态影响。
	if k.Ctrl {
		switch k.Name {
		case "c":
			// 执行中：停止本轮，不退出。
			if a.State() == StateStreaming {
				if a.onStop != nil {
					a.onStop()
				}
				return false
			}
			// 空闲时 Ctrl+C：清空当前输入（与原版的 app.clear 一致）。
			a.mu.Lock()
			a.editor.Clear()
			a.mu.Unlock()
			return false
		case "d":
			// 空输入时 Ctrl+D = 退出；否则删除光标处字符。
			if a.editor.IsEmpty() {
				return true
			}
			a.mu.Lock()
			a.editor.Delete()
			a.mu.Unlock()
			return false
		case "o":
			a.toggleToolDetails()
			return false
		case "w":
			a.mu.Lock()
			a.editor.DeleteWordBackward()
			a.mu.Unlock()
			return false
		case "l":
			// 清屏并强制重绘（与 shell 的 Ctrl+L 习惯一致）。
			a.screen.Invalidate()
			a.RequestRender()
			return false
		}
		return false
	}

	switch k.Name {
	case "enter":
		// 执行中不允许提交新任务（M1 不做排队输入）。
		if a.State() == StateStreaming {
			a.SetStatus("执行中，Ctrl+C 可停止")
			return false
		}
		a.mu.Lock()
		text := strings.TrimSpace(a.editor.Text())
		if text == "" {
			a.mu.Unlock()
			return false
		}
		a.editor.Commit()
		a.mu.Unlock()
		a.BeginUserMessage(text)
		if a.onSubmit != nil {
			a.onSubmit(text)
		}
		return false
	case "esc":
		a.mu.Lock()
		a.editor.Clear()
		a.mu.Unlock()
		return false
	case "backspace":
		a.mu.Lock()
		a.editor.Backspace()
		a.mu.Unlock()
		return false
	case "delete":
		a.mu.Lock()
		a.editor.Delete()
		a.mu.Unlock()
		return false
	case "left":
		a.mu.Lock()
		a.editor.MoveLeft()
		a.mu.Unlock()
		return false
	case "right":
		a.mu.Lock()
		a.editor.MoveRight()
		a.mu.Unlock()
		return false
	case "up", "down":
		// Alt+方向键上下 = 在对话流里滚动（M1 先不做，留给 M2）。
		// 单按上下 = 编辑器内移动 / 翻历史。
		a.mu.Lock()
		if k.Name == "up" {
			a.editor.MoveUp()
		} else {
			a.editor.MoveDown()
		}
		a.mu.Unlock()
		return false
	case "home":
		a.mu.Lock()
		a.editor.MoveLineStart()
		a.mu.Unlock()
		return false
	case "end":
		a.mu.Lock()
		a.editor.MoveLineEnd()
		a.mu.Unlock()
		return false
	case "tab":
		// 输入框为空且对话流里有可展开的块 → Tab 展开/折叠，
		// 与块上的「Tab 展开」提示一致。否则 Tab 换行（多行输入）。
		if a.editor.IsEmpty() && a.toggleDetailsIfAny() {
			return false
		}
		a.mu.Lock()
		a.editor.NewLine()
		a.mu.Unlock()
		return false
	}

	if len(k.Runes) > 0 {
		a.mu.Lock()
		a.editor.Insert(string(k.Runes))
		a.refreshCompletionLocked()
		a.mu.Unlock()
		a.RequestRender()
	}
	return false
}

// completionOpen 报告补全浮层是否打开。
func (a *App) completionOpen() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.completion != nil && a.completion.Visible
}

// handleCompletionKey 处理补全浮层里的按键，返回是否已消费。
func (a *App) handleCompletionKey(k Key) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	switch k.Name {
	case "up":
		a.completion.Move(-1)
		a.RequestRender()
		return true
	case "down":
		a.completion.Move(1)
		a.RequestRender()
		return true
	case "tab":
		// Tab 补全：把候选写进输入框，光标停在末尾。
		if a.applyCompletionLocked() {
			a.RequestRender()
		}
		return true
	case "enter":
		// Enter 也是补全（与 Tab 一致）：用户正在选候选时回车
		// 多半是想确认它，而不是把半截命令发出去。
		if a.applyCompletionLocked() {
			a.RequestRender()
		}
		return true
	case "esc":
		a.completion.Visible = false
		a.RequestRender()
		return true
	case "backspace":
		a.editor.Backspace()
		a.refreshCompletionLocked()
		a.RequestRender()
		return true
	}

	// 普通字符：继续输入并刷新候选（比如 /he → /hel）。
	if len(k.Runes) > 0 {
		a.editor.Insert(string(k.Runes))
		a.refreshCompletionLocked()
		a.RequestRender()
		return true
	}
	return false
}

// toggleToolDetails 展开/折叠全部工具卡。
// toggleDetailsIfAny 在对话流里有可展开块时切换展开态，返回是否处理了。
//
// 给 Tab 用：输入框为空时 Tab 应该展开块（块上写着「Tab 展开」），
// 而不是往空输入框里插一个换行。
func (a *App) toggleDetailsIfAny() bool {
	a.mu.Lock()
	has := false
	for _, child := range a.transcript.Children() {
		switch child.(type) {
		case *ToolCard, *ThinkingBlock:
			has = true
		}
		if has {
			break
		}
	}
	a.mu.Unlock()
	if !has {
		return false
	}
	a.toggleToolDetails()
	return true
}

func (a *App) toggleToolDetails() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.detailExpanded = !a.detailExpanded
	for _, child := range a.transcript.Children() {
		if card, ok := child.(*ToolCard); ok {
			card.Expanded = a.detailExpanded
			card.Invalidate()
		}
		if tb, ok := child.(*ThinkingBlock); ok {
			tb.Open = a.detailExpanded
			tb.Invalidate()
		}
	}
	// 子组件标脏后父容器仍是「干净」的，必须一并标脏，
	// 否则容器会直接返回旧缓存，展开/折叠看不到任何变化。
	a.transcript.MarkDirty()
}

// EditorText 返回当前输入框内容（供测试）。
func (a *App) EditorText() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.editor.Text()
}

// TranscriptLines 返回对话流当前渲染出的行（供测试）。
func (a *App) TranscriptLines(width int) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.transcript.Render(width)
}

// handleOverlayKey 把按键导向当前浮层，返回是否要求退出程序。
//
// 退出键（Ctrl+C / Ctrl+D）在浮层里仍然可用：用户随时能中断，
// 不应该被一个还没回答的问题困住。
func (a *App) handleOverlayKey(k Key) bool {
	if k.Ctrl {
		switch k.Name {
		case "c":
			// 浮层中等价于「放弃作答」，同时停止本轮。
			a.mu.Lock()
			dec := a.overlay.Cancel()
			a.dismissOverlayLocked()
			a.mu.Unlock()
			if a.onDecide != nil {
				a.onDecide(dec)
			}
			if a.onStop != nil {
				a.onStop()
			}
			a.RequestRender()
			return false
		case "d":
			return true
		}
		return false
	}

	a.mu.Lock()
	ov := a.overlay
	if ov == nil {
		a.mu.Unlock()
		return false
	}

	switch k.Name {
	case "up":
		ov.MoveCursor(-1)
	case "down":
		ov.MoveCursor(1)
	case "esc":
		dec := ov.Cancel()
		a.dismissOverlayLocked()
		a.mu.Unlock()
		if a.onDecide != nil {
			a.onDecide(dec)
		}
		a.RequestRender()
		return false
	case "enter":
		dec, done := ov.Confirm()
		if !done {
			// 多选题还没走完：进下一题。
			ov.NextQuestion()
			a.mu.Unlock()
			a.RequestRender()
			return false
		}
		a.dismissOverlayLocked()
		a.mu.Unlock()
		if a.onDecide != nil {
			a.onDecide(dec)
		}
		a.RequestRender()
		return false
	}

	// 多选：空格勾选当前项。
	if len(k.Runes) > 0 && k.Runes[0] == ' ' {
		ov.ToggleCurrentChoice()
	}
	a.mu.Unlock()
	a.RequestRender()
	return false
}
