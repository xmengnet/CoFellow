package tui

import (
	"strings"
	"testing"
)

func newTestApp(t *testing.T) (*App, *fakeTerminal) {
	t.Helper()
	term := newFakeTerminal(60, 20)
	screen := NewScreen(term)
	return NewApp(screen), term
}

// TestApp_SubmitOnEnter 钉住提交路径：回车把输入交给 onSubmit 并清空输入框。
func TestApp_SubmitOnEnter(t *testing.T) {
	app, _ := newTestApp(t)
	var got string
	app.SetOnSubmit(func(text string) { got = text })

	app.handleKey(Key{Runes: []rune("你好")})
	if app.EditorText() != "你好" {
		t.Fatalf("输入框=%q", app.EditorText())
	}
	app.handleKey(Key{Name: "enter"})

	if got != "你好" {
		t.Fatalf("提交内容=%q，期望「你好」", got)
	}
	if app.EditorText() != "" {
		t.Fatalf("提交后输入框应清空，实际 %q", app.EditorText())
	}
}

// TestApp_EmptyEnterDoesNotSubmit 空输入回车不提交。
func TestApp_EmptyEnterDoesNotSubmit(t *testing.T) {
	app, _ := newTestApp(t)
	called := false
	app.SetOnSubmit(func(string) { called = true })
	app.handleKey(Key{Name: "enter"})
	if called {
		t.Fatal("空输入不应提交")
	}
}

// TestApp_MultilineInput 覆盖「输入框支持多行」。
//
// 这一点决定了长提示词的可用性：只能单行时，用户没法排版。
func TestApp_MultilineInput(t *testing.T) {
	app, _ := newTestApp(t)
	app.handleKey(Key{Runes: []rune("第一行")})
	app.handleKey(Key{Name: "tab"}) // Tab 换行
	app.handleKey(Key{Runes: []rune("第二行")})

	if got := app.EditorText(); got != "第一行\n第二行" {
		t.Fatalf("多行输入=%q", got)
	}
}

// TestApp_CtrlCStopsWhenStreaming 执行中 Ctrl+C 只停止，不退出。
func TestApp_CtrlCStopsWhenStreaming(t *testing.T) {
	app, _ := newTestApp(t)
	stopped := false
	app.SetOnStop(func() { stopped = true })
	app.SetState(StateStreaming)

	quit := app.handleKey(Key{Name: "c", Ctrl: true})
	if quit {
		t.Fatal("执行中 Ctrl+C 不应退出程序")
	}
	if !stopped {
		t.Fatal("应触发停止回调")
	}
}

// TestApp_CtrlCIdleClearsInput 空闲时 Ctrl+C 清空输入（原版 app.clear 语义）。
func TestApp_CtrlCIdleClearsInput(t *testing.T) {
	app, _ := newTestApp(t)
	app.handleKey(Key{Runes: []rune("写了一半")})
	quit := app.handleKey(Key{Name: "c", Ctrl: true})
	if quit {
		t.Fatal("空闲 Ctrl+C 不应退出")
	}
	if app.EditorText() != "" {
		t.Fatalf("应清空输入，实际 %q", app.EditorText())
	}
}

// TestApp_CtrlDQuitsWhenEmpty 空输入 Ctrl+D 退出。
func TestApp_CtrlDQuitsWhenEmpty(t *testing.T) {
	app, _ := newTestApp(t)
	if quit := app.handleKey(Key{Name: "d", Ctrl: true}); !quit {
		t.Fatal("空输入 Ctrl+D 应退出")
	}
	// 有内容时 Ctrl+D 只是删除字符。
	app.handleKey(Key{Runes: []rune("ab")})
	if quit := app.handleKey(Key{Name: "d", Ctrl: true}); quit {
		t.Fatal("有内容时 Ctrl+D 不应退出")
	}
}

// TestApp_EscClearsInput Esc 清空输入。
func TestApp_EscClearsInput(t *testing.T) {
	app, _ := newTestApp(t)
	app.handleKey(Key{Runes: []rune("草稿")})
	app.handleKey(Key{Name: "esc"})
	if app.EditorText() != "" {
		t.Fatalf("Esc 应清空输入，实际 %q", app.EditorText())
	}
}

// TestApp_StreamingRejectsEnter 执行中回车不提交新任务。
//
// M1 不做排队输入：允许提交会让同一会话出现两个并发轮次，
// 而内核的队列语义要到 M2 才接。
func TestApp_StreamingRejectsEnter(t *testing.T) {
	app, _ := newTestApp(t)
	called := false
	app.SetOnSubmit(func(string) { called = true })

	app.handleKey(Key{Runes: []rune("排队任务")})
	app.SetState(StateStreaming)
	app.handleKey(Key{Name: "enter"})

	if called {
		t.Fatal("执行中不应提交")
	}
	// 输入内容要保留，不能让用户白打一遍。
	if app.EditorText() != "排队任务" {
		t.Fatalf("输入应保留，实际 %q", app.EditorText())
	}
}

// TestApp_TranscriptAccumulates 对话流按提交顺序累积。
func TestApp_TranscriptAccumulates(t *testing.T) {
	app, _ := newTestApp(t)
	app.BeginUserMessage("第一个问题")
	app.BeginAssistant()
	app.AppendAssistant("回答内容")

	lines := app.TranscriptLines(60)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "第一个问题") {
		t.Error("对话流应包含用户消息")
	}
	if !strings.Contains(joined, "回答内容") {
		t.Error("对话流应包含助手正文")
	}
}

// TestApp_ToolCardRenders 工具卡显示名字与参数。
func TestApp_ToolCardRenders(t *testing.T) {
	app, _ := newTestApp(t)
	card := app.StartTool("bash", "go build ./...")
	lines := app.TranscriptLines(60)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "bash") {
		t.Error("工具卡应显示工具名")
	}
	if !strings.Contains(joined, "go build") {
		t.Error("工具卡应显示参数")
	}
	// 运行中显示等待图标。
	if !strings.Contains(joined, "⏳") {
		t.Error("运行中应显示 ⏳")
	}

	app.SettleTool(card, "ok", false, 0)
	lines = app.TranscriptLines(60)
	if !strings.Contains(strings.Join(lines, "\n"), "✓") {
		t.Error("完成后应显示 ✓")
	}
}

// TestApp_ToolCardTruncatesLongArgs 参数过长时只显示首行。
func TestApp_ToolCardTruncatesLongArgs(t *testing.T) {
	card := NewToolCard("edit", "第一行参数\n第二行参数\n第三行参数")
	lines := card.Render(80)
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "第二行参数") {
		t.Error("折叠状态不应显示多行参数")
	}
	// 展开后可见。
	card.Toggle()
	lines = card.Render(80)
	if !strings.Contains(strings.Join(lines, "\n"), "第二行参数") {
		t.Error("展开后应显示完整参数")
	}
}

// TestApp_StatusBarShowsModelAndContext 状态栏包含模型与上下文。
func TestApp_StatusBarShowsModelAndContext(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetModel("deepseek-v4")
	app.SetContextInfo("45k/128k")
	app.SetWorkspace("~/project")

	app.mu.Lock()
	status := app.renderStatus(80)
	app.mu.Unlock()

	for _, want := range []string{"deepseek-v4", "45k/128k", "~/project"} {
		if !strings.Contains(status, want) {
			t.Errorf("状态栏缺少 %q：%q", want, status)
		}
	}
}

// TestApp_StatusBarShowsStopHint 执行中状态栏提示如何停止。
func TestApp_StatusBarShowsStopHint(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetState(StateStreaming)
	app.mu.Lock()
	status := app.renderStatus(80)
	app.mu.Unlock()
	if !strings.Contains(status, "Ctrl+C") {
		t.Errorf("执行中应提示 Ctrl+C 停止：%q", status)
	}
}

// TestApp_ThinkingBlock 思考块默认折叠，展开可见内容。
func TestApp_ThinkingBlock(t *testing.T) {
	app, _ := newTestApp(t)
	app.BeginThinking()
	app.AppendThinking("先看看目录结构")
	app.EndThinking()

	joined := strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "思考完成") {
		t.Errorf("应显示思考完成：%q", joined)
	}
	if strings.Contains(joined, "先看看目录结构") {
		t.Error("默认应折叠思考内容")
	}

	app.handleKey(Key{Name: "o", Ctrl: true})
	joined = strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "先看看目录结构") {
		t.Error("Ctrl+O 后应展开思考内容")
	}
}

// TestApp_RenderProducesFullFrame 整帧包含对话、输入框与状态栏。
func TestApp_RenderProducesFullFrame(t *testing.T) {
	term := newFakeTerminal(60, 20)
	screen := NewScreen(term)
	app := NewApp(screen)
	app.SetModel("test-model")
	app.BeginUserMessage("问题")

	app.render()
	out := term.output()
	for _, want := range []string{"问题", "❯", "test-model"} {
		if !strings.Contains(out, want) {
			t.Errorf("整帧缺少 %q", want)
		}
	}
}

// TestApp_Render_PositionsCursorInInput 钉住「光标落在输入框」。
//
// 回归：此前 render 从不定位光标，画完停在状态栏，用户敲的字与输入法
// 预编辑全写在状态栏上（表现为「输入内容不显示」「状态栏文字被覆盖」）。
func TestApp_Render_PositionsCursorInInput(t *testing.T) {
	app, term := newTestApp(t)
	app.render()
	term.reset()

	app.handleKey(Key{Runes: []rune("abc")})
	app.render()

	out := term.output()
	if !strings.Contains(out, "abc") {
		t.Fatalf("输入内容未渲染：%q", out)
	}
	// 输入行是 "❯ abc"，光标应在第 6 列（1-based）。
	if !strings.Contains(out, CursorToColumn(6)) {
		t.Fatalf("光标未落在输入框末尾：%q", out)
	}
}

// TestApp_Render_CursorFollowsLeftRight 左右移动后光标列跟着变。
func TestApp_Render_CursorFollowsLeftRight(t *testing.T) {
	app, term := newTestApp(t)
	app.handleKey(Key{Runes: []rune("abc")})
	app.render()
	term.reset()

	app.handleKey(Key{Name: "left"})
	app.render()
	if !strings.Contains(term.output(), CursorToColumn(5)) {
		t.Fatalf("左移后光标列不对：%q", term.output())
	}
}

// TestApp_Render_WideCharsCursorColumn 中文输入时光标按显示列算（汉字两列）。
func TestApp_Render_WideCharsCursorColumn(t *testing.T) {
	app, term := newTestApp(t)
	app.handleKey(Key{Runes: []rune("你好")})
	app.render()

	// "❯ " 占 2 列 + 两个汉字 4 列 = 第 7 列（1-based）。
	if !strings.Contains(term.output(), CursorToColumn(7)) {
		t.Fatalf("宽字符光标列不对：%q", term.output())
	}
}

// TestApp_Render_LongInputWraps 长输入换行，光标落在最后一段。
func TestApp_Render_LongInputWraps(t *testing.T) {
	app, term := newTestApp(t) // 宽 60
	long := strings.Repeat("x", 100)
	app.handleKey(Key{Runes: []rune(long)})
	app.render()

	out := term.output()
	// 100 个 x + 2 列前缀 = 102 列，按 60 列换行 → 两行。
	if strings.Count(out, "xxx") < 2 {
		t.Fatalf("长输入未换行：%q", out)
	}
	// 第二段带 2 列续行缩进，光标在 2+42=44 列（0-based）→ 第 45 列（1-based）。
	if !strings.Contains(out, CursorToColumn(45)) {
		t.Fatalf("换行后光标列不对：%q", out)
	}
}

// TestApp_StreamingAppendsAreVisible 钉住「流式输出实时可见」。
//
// 回归：AppendAssistant 只标脏了子组件，父容器仍是「干净」的，于是
// Container.Render 直接返回上一帧缓存——表现为「不实时，要等整轮结束」。
func TestApp_StreamingAppendsAreVisible(t *testing.T) {
	sim := newSimTerminal(60, 20)
	app := NewApp(NewScreen(sim))

	app.BeginAssistant()
	app.AppendAssistant("第一段")
	app.render()
	if !strings.Contains(strings.Join(simLines(sim), "\n"), "第一段") {
		t.Fatalf("首段未显示：%v", simLines(sim))
	}

	app.AppendAssistant("第二段")
	app.render()
	if !strings.Contains(strings.Join(simLines(sim), "\n"), "第一段第二段") {
		t.Fatalf("追加内容未实时显示：%v", simLines(sim))
	}
}

// TestApp_TabExpandsWhenInputEmpty 输入框为空时 Tab 展开块，而不是插换行。
func TestApp_TabExpandsWhenInputEmpty(t *testing.T) {
	app, _ := newTestApp(t)
	card := app.StartTool("bash", `{"command":"ls"}`)
	app.SettleTool(card, "a.go", false, 0)

	if card.Expanded {
		t.Fatal("工具卡默认应折叠")
	}
	app.handleKey(Key{Name: "tab"})
	if !card.Expanded {
		t.Fatal("输入框为空时 Tab 应展开工具卡")
	}
	if app.EditorText() != "" {
		t.Fatalf("Tab 不应往空输入框插内容：%q", app.EditorText())
	}
}

// TestApp_TabInsertsNewlineWhenTyping 有输入时 Tab 仍是换行（多行输入）。
func TestApp_TabInsertsNewlineWhenTyping(t *testing.T) {
	app, _ := newTestApp(t)
	card := app.StartTool("bash", `{"command":"ls"}`)
	app.SettleTool(card, "a.go", false, 0)

	app.handleKey(Key{Runes: []rune("第一行")})
	app.handleKey(Key{Name: "tab"})
	if card.Expanded {
		t.Fatal("有输入时 Tab 不应展开块")
	}
	if got := app.EditorText(); got != "第一行\n" {
		t.Fatalf("Tab 应插入换行，实际 %q", got)
	}
}

// TestWrapInputLine_CursorAtBoundary 光标正好落在换行点时属于下一行行首。
//
// 回归：此前会算成「下一行的第 5 列」，光标跑到行中间。
func TestWrapInputLine_CursorAtBoundary(t *testing.T) {
	out, line, col := wrapInputLine("abcdefghijklmno", 10, 10)
	if len(out) != 2 {
		t.Fatalf("应换行成 2 段：%q", out)
	}
	if line != 1 || col != 0 {
		t.Fatalf("光标在换行点应落在 (1,0)，实际 (%d,%d)", line, col)
	}
}

// TestEditor_PasteStripsCarriageReturn 粘贴 Windows 换行不能留下行内 \r。
//
// 行内 \r 会让终端回到列 0，随后 ClearToEnd 把整行擦掉——粘贴后内容「消失」。
func TestEditor_PasteStripsCarriageReturn(t *testing.T) {
	app, _ := newTestApp(t)
	app.handleKey(Key{Paste: "hello\r\nworld"})

	if got := app.EditorText(); got != "hello\nworld" {
		t.Fatalf("粘贴结果 = %q，期望 hello\\nworld", got)
	}
	if strings.ContainsRune(app.EditorText(), '\r') {
		t.Fatal("粘贴结果不应含 \\r")
	}
}
