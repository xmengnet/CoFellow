package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 本文件锁定「过程折叠」的渲染行为（docs/ui/message-stream-rendering-spec.md §3.3）。
//
// 触发场景（用户截图）：一轮里跑了十几个工具，工具卡全堆在上面，
// 所有旁白与最终答复挤在下面。
// 期望：完成后过程收成一行「已工作 N 秒」，只有最后一段正文常驻；
// 运行中/中断时强制展开，用户能看见 Agent 在做什么。

// renderAssistant 渲染一条 assistant 消息，返回该帧文本。
func renderAssistant(t *testing.T, m *ChatMessageItem, streaming bool) []string {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "跑一下", Done: true},
		m,
	}
	if streaming {
		markSessionRunning(app, nil)
	}
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	return tt.Texts()
}

// 构造一条典型的多步轮次：思考 → 工具 → 旁白 → 工具 → 最终答复。
func multiStepMessage(done bool) *ChatMessageItem {
	m := &ChatMessageItem{
		ID:            2,
		Role:          types.RoleAssistant,
		Done:          done,
		TurnStartedAt: time.Now().Add(-12 * time.Second),
	}
	appendReasoning(m, "先看看仓库里有什么")
	upsertToolStart(m, "c1", "Read", `{"file_path":"a.go"}`)
	upsertToolEnd(m, "c1", "Read", "package a", false)
	appendText(m, "读完了，接下来跑测试")
	upsertToolStart(m, "c2", "Bash", `{"command":"go test"}`)
	upsertToolEnd(m, "c2", "Bash", "ok", false)
	appendText(m, "测试全部通过，改动没有破坏既有行为。")
	rebuildDerived(m)
	return m
}

// 完成后：过程收起，只剩折叠标题与最终答复。
func TestFoldCollapsesProcessWhenDone(t *testing.T) {
	texts := renderAssistant(t, multiStepMessage(true), false)
	joined := strings.Join(texts, "\n")

	if !strings.Contains(joined, "已工作") {
		t.Fatalf("fold header missing: %q", texts)
	}
	// 最终答复常驻。
	if !strings.Contains(joined, "测试全部通过") {
		t.Fatalf("final answer hidden: %q", texts)
	}
	// 过程内容必须被收起（收起时不构建内部元素）。
	if strings.Contains(joined, "先看看仓库里有什么") {
		t.Fatalf("collapsed reasoning leaked: %q", texts)
	}
	// 中途旁白也是过程，不该常驻。
	if strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("mid narration should be folded: %q", texts)
	}
}

// 运行中：强制展开，用户要能看见 Agent 正在做什么。
func TestFoldForcedOpenWhileRunning(t *testing.T) {
	texts := renderAssistant(t, multiStepMessage(false), true)
	joined := strings.Join(texts, "\n")

	if !strings.Contains(joined, "工作中") {
		t.Fatalf("running header missing: %q", texts)
	}
	// 思考卡标题属于过程，运行中应可见。
	if !strings.Contains(joined, "思考") {
		t.Fatalf("running work hidden: %q", texts)
	}
}

// 失败：标题保留「本轮失败」，但过程默认收起且允许用户展开。
//
// 2026-11-27 报障：长任务失败/停止后折叠区被强制展开且点不动，一屏工具卡收不起来。
// 异常上下文已经由标题与（最新一轮的）错误卡保留，过程区应当交还给用户。
func TestFoldFailedDefaultsCollapsedButExpandable(t *testing.T) {
	m := multiStepMessage(true)
	m.Failed = true
	m.ErrorTitle = "模型请求失败"
	texts := renderAssistant(t, m, false)
	joined := strings.Join(texts, "\n")

	// 执行失败与用户主动停止的标题必须不同：否则用户按了停止键会看到
	// 「本轮失败」，以为程序出错。
	if !strings.Contains(joined, "本轮失败") {
		t.Fatalf("failed header missing: %q", texts)
	}
	if strings.Contains(joined, "已停止") {
		t.Fatalf("failure must not be labelled as user stop: %q", texts)
	}
	// 最新一轮失败仍显示红色错误卡（标题来自 ErrorTitle）。
	if !strings.Contains(joined, "模型请求失败") {
		t.Fatalf("latest failure must keep the error card: %q", texts)
	}
	// 过程默认收起：失败不再强制展开。
	if strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("failed turn process must start collapsed: %q", texts)
	}
	if strings.Contains(joined, "终端") {
		t.Fatalf("failed turn tool cards must start collapsed: %q", texts)
	}

	// 用户点开后必须能看到完整过程。
	m.FoldOpen = true
	joined = strings.Join(renderAssistant(t, m, false), "\n")
	if !strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("expanded failed turn must show process: %q", joined)
	}
	if !strings.Contains(joined, "终端") {
		t.Fatalf("expanded failed turn must show tool cards: %q", joined)
	}
}

// 用户主动停止：标题是「已停止」，不显示失败卡，过程可收起。
func TestFoldStoppedIsCollapsible(t *testing.T) {
	m := multiStepMessage(true)
	m.Failed = true
	m.Stopped = true
	m.ErrorTitle = "已停止本轮响应"
	texts := renderAssistant(t, m, false)
	joined := strings.Join(texts, "\n")

	if !strings.Contains(joined, "已停止") {
		t.Fatalf("stopped header missing: %q", texts)
	}
	if strings.Contains(joined, "本轮失败") {
		t.Fatalf("user cancel must not be labelled as failure: %q", texts)
	}
	// 手动停止不是错误：错误卡标题不应出现。
	if strings.Contains(joined, "已停止本轮响应") {
		t.Fatalf("stopped turn must not render the error card: %q", texts)
	}
	// 过程默认收起。
	if strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("stopped turn process must start collapsed: %q", texts)
	}

	m.FoldOpen = true
	joined = strings.Join(renderAssistant(t, m, false), "\n")
	if !strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("expanded stopped turn must show process: %q", joined)
	}
}

// 模型首个请求就失败（没有任何过程 part）的历史失败轮，
// 也要保留「本轮失败」标题，不能整条消息消失。
func TestHistoricalFailureWithoutPartsKeepsHeader(t *testing.T) {
	failed := &ChatMessageItem{
		ID: 2, Role: types.RoleAssistant, Done: true,
		Failed: true, ErrorTitle: "密钥无效或无权限",
	}
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "hi", Done: true},
		failed,
		{ID: 3, Role: types.RoleUser, Text: "换了个模型", Done: true},
		{ID: 4, Role: types.RoleAssistant, Done: true, Text: "好的"},
	}
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")

	if !strings.Contains(joined, "本轮失败") {
		t.Fatalf("part-less historical failure must keep the fold header: %q", joined)
	}
	if strings.Contains(joined, "密钥无效或无权限") {
		t.Fatalf("historical failure card must stay hidden: %q", joined)
	}
}

// 历史失败轮不再常驻红色错误卡：只有最新一轮失败才显示现场提示。
// 旧轮次保留「本轮失败」折叠标题，展开后仍能在折叠区里看到失败原因。
func TestHistoricalFailureCardHidden(t *testing.T) {
	failed := multiStepMessage(true)
	failed.Failed = true
	failed.ErrorTitle = "模型请求失败"
	failed.ErrorSummary = "upstream 502"

	laterUser := &ChatMessageItem{ID: 3, Role: types.RoleUser, Text: "继续", Done: true}
	laterAssist := &ChatMessageItem{ID: 4, Role: types.RoleAssistant, Done: true, Text: "好的"}
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "跑一下", Done: true},
		failed,
		laterUser,
		laterAssist,
	}
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")

	if strings.Contains(joined, "模型请求失败") {
		t.Fatalf("historical failure must not keep the red card: %q", joined)
	}
	if !strings.Contains(joined, "本轮失败") {
		t.Fatalf("historical failure must keep the fold header: %q", joined)
	}

	// 展开后原因仍可追溯。
	failed.FoldOpen = true
	tt = ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	joined = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "模型请求失败") || !strings.Contains(joined, "upstream 502") {
		t.Fatalf("expanded historical failure must show the reason: %q", joined)
	}
}

// 用户手动展开后，过程内容必须出现。
func TestFoldUserExpandedShowsProcess(t *testing.T) {
	m := multiStepMessage(true)
	m.FoldOpen = true
	texts := renderAssistant(t, m, false)
	joined := strings.Join(texts, "\n")

	// 中途旁白属于过程，收起时看不到、展开后必须出现。
	if !strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("expanded narration missing: %q", texts)
	}
	// 思考 + 查阅合并成组：组头统计可见，组内工具默认收起。
	if !strings.Contains(joined, "已探索 1 项") {
		t.Fatalf("work group header missing: %q", texts)
	}
	// Bash 前后都是正文边界，退化为单条摘要行，直接可见。
	// 旧调用没有 description，终端卡回退为「终端 + $ 命令」（与原版一致）。
	if !strings.Contains(joined, "go test") {
		t.Fatalf("single tool summary missing: %q", texts)
	}
}

// 顺序：工具与旁白交错呈现，而不是先全部工具再全部文字。
//
// 判定方式：工具组头 → 旁白 → 单条 Bash → 最终答复 的相对位置。
// 旧实现按三段平铺，会得到「查阅、终端、旁白、最终答复」，本条会失败。
func TestFoldExpandedKeepsInterleavedOrder(t *testing.T) {
	m := multiStepMessage(true)
	m.FoldOpen = true
	texts := renderAssistant(t, m, false)

	readIdx := indexOfText(texts, "已探索 1 项")
	narrationIdx := indexOfText(texts, "读完了，接下来跑测试")
	bashIdx := indexOfText(texts, "go test")
	finalIdx := indexOfText(texts, "测试全部通过")

	if readIdx < 0 || narrationIdx < 0 || bashIdx < 0 || finalIdx < 0 {
		t.Fatalf("missing expected item: %q", texts)
	}
	if !(readIdx < narrationIdx && narrationIdx < bashIdx && bashIdx < finalIdx) {
		t.Fatalf("order not interleaved: read=%d narration=%d bash=%d final=%d (%q)",
			readIdx, narrationIdx, bashIdx, finalIdx, texts)
	}
}

// 没有带 parts 的消息退回旧三段平铺，保证兼容。
func TestLegacyMessageStillRenders(t *testing.T) {
	m := &ChatMessageItem{
		ID:        2,
		Role:      types.RoleAssistant,
		Done:      true,
		Text:      "旧消息正文",
		Reasoning: "旧消息思考",
		Tools: []*ToolDisplayItem{
			{ToolCallID: "c1", ToolName: "Read", State: types.ToolStateCompleted},
		},
	}
	texts := renderAssistant(t, m, false)
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "旧消息正文") {
		t.Fatalf("legacy text missing: %q", texts)
	}
}

// 回归：历史轮次不得因为「别的轮正在流式」而显示「工作中」并强制展开。
//
// 旧实现用全局 IsStreaming 判定运行态，它对所有历史消息都为真，
// 于是本轮流式期间整个会话的历史折叠区全部被撑开。
func TestFinishedTurnStaysFoldedWhileAnotherIsStreaming(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false

	finished := multiStepMessage(true) // 已完成的旧轮次
	finished.ID = 2
	// 完成态工时取已冻结的 TurnDurationMs，不再随当前时钟增长。
	finished.TurnDurationMs = 12 * time.Second
	running := &ChatMessageItem{
		ID:            4,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: time.Now().Add(-3 * time.Second),
	}
	appendReasoning(running, "新一轮正在思考")
	rebuildDerived(running)

	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "第一问", Done: true},
		finished,
		{ID: 3, Role: types.RoleUser, Text: "第二问", Done: true},
		running,
	}
	markSessionRunning(app, nil)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")

	// 旧轮次必须仍是「已工作」且保持收起。
	if !strings.Contains(joined, "已工作 12 秒") {
		t.Fatalf("finished turn lost its worked label: %q", tt.Texts())
	}
	if strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("finished turn was force-expanded by global streaming: %q", tt.Texts())
	}
	// 新轮次才是「工作中」。
	if !strings.Contains(joined, "工作中") {
		t.Fatalf("running turn missing its working label: %q", tt.Texts())
	}
}

// 工时文案的边界。
func TestFoldDurationLabel(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{500 * time.Millisecond, "不到 1 秒"},
		{12 * time.Second, "12 秒"},
		{90 * time.Second, "1 分 30 秒"},
	}
	for _, tc := range cases {
		if got := foldDurationLabel(tc.d); got != tc.want {
			t.Fatalf("%v: got %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestResolveAssistantFoldWithMetrics(t *testing.T) {
	msg := &ChatMessageItem{
		Done:           true,
		TurnDurationMs: 12 * time.Second,
		Metrics: &types.TurnMetrics{
			DurationText:  "12 秒",
			TPSText:       "42.5 tok/s",
			CacheRateText: "85.0%",
		},
	}
	fold := resolveAssistantFold(msg)
	expected := "已工作 12 秒"
	if fold.Label != expected {
		t.Fatalf("got label %q, want %q", fold.Label, expected)
	}

	msgFallback := &ChatMessageItem{
		Done: true,
		Metrics: &types.TurnMetrics{
			DurationText:  "22 秒",
			TPSText:       "66.7 tok/s",
			CacheRateText: "98.9%",
		},
	}
	if got := resolveAssistantFold(msgFallback).Label; got != "已工作 22 秒" {
		t.Fatalf("fallback label = %q, want %q", got, "已工作 22 秒")
	}
}

func TestFormatMessageTimeLabel(t *testing.T) {
	loc := time.Local
	now := time.Date(2026, 11, 25, 15, 20, 0, 0, loc)

	cases := []struct {
		name string
		tm   time.Time
		want string
	}{
		{name: "zero", tm: time.Time{}, want: ""},
		{name: "today", tm: time.Date(2026, 11, 25, 9, 5, 12, 0, loc), want: "09:05"},
		{name: "yesterday", tm: time.Date(2026, 11, 24, 21, 30, 0, 0, loc), want: "昨天 21:30"},
		{name: "same_year", tm: time.Date(2026, 10, 3, 8, 4, 0, 0, loc), want: "10-03 08:04"},
		{name: "cross_year", tm: time.Date(2025, 12, 31, 23, 59, 0, 0, loc), want: "2025-12-31 23:59"},
	}
	for _, tc := range cases {
		if got := formatMessageTimeLabel(tc.tm, now); got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSchemeCFoldHeaderAndBottomMetricsLayout(t *testing.T) {
	now := time.Now()
	userTime := time.Date(now.Year(), now.Month(), now.Day(), 10, 12, 5, 0, time.Local)
	assistTime := time.Date(now.Year(), now.Month(), now.Day(), 10, 13, 27, 0, time.Local)

	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "方案 C 验证")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	app.CurrentSession = sess
	app.Draft = false
	// 操作栏（编辑入口）按「消息在落盘历史里可定位」判定：夹具必须给出真实历史，
	// 只填 SourceIndex 的时代已经过去（那种状态等价于「尚未落盘」，本就不该可编辑）。
	sess.Messages = []types.ModelMessage{
		{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent("请帮我看下构建情况")},
		{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("构建正常")},
	}

	assist := multiStepMessage(true)
	assist.TurnDurationMs = 22 * time.Second
	assist.CreatedAt = assistTime
	assist.SourceIndex = 1
	assist.SourceID = "m1"
	assist.Metrics = &types.TurnMetrics{
		DurationText:  "22 秒",
		TPSText:       "66.7 tok/s",
		CacheRateText: "98.9%",
		InputTokens:   12000,
		CachedTokens:  11868,
		OutputTokens:  450,
		TotalTokens:   12450,
	}

	app.Messages = []*ChatMessageItem{
		{
			ID:          1,
			Role:        types.RoleUser,
			Text:        "请帮我看下构建情况",
			Done:        true,
			SourceIndex: 0,
			SourceID:    "m0",
			CreatedAt:   userTime,
		},
		assist,
	}

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: false})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")

	if strings.Contains(joined, "⚡") {
		t.Fatalf("emoji ⚡ should be removed under Scheme C: %q", tt.Texts())
	}
	foldRect, ok := tt.Find("已工作 22 秒")
	if !ok {
		t.Fatalf("expected minimal fold header '已工作 22 秒', got %q", tt.Texts())
	}
	userTimeRect, ok := tt.Find("10:12")
	if !ok {
		t.Fatalf("expected user timestamp '10:12', got %q", tt.Texts())
	}
	editRect, ok := tt.Find("Edit user message")
	if !ok {
		t.Fatalf("expected 'Edit user message'")
	}
	copyUserRect, ok := tt.Find("Copy user message")
	if !ok {
		t.Fatalf("expected 'Copy user message'")
	}
	if !(userTimeRect.X < editRect.X && editRect.X < copyUserRect.X) {
		t.Fatalf("expected user row order [time] [edit] [copy], got x=%.1f, %.1f, %.1f",
			userTimeRect.X, editRect.X, copyUserRect.X)
	}

	copyRespRect, ok := tt.Find("Copy response")
	if !ok {
		t.Fatalf("expected 'Copy response'")
	}
	branchRect, ok := tt.Find("Branch to new chat")
	if !ok {
		t.Fatalf("expected 'Branch to new chat'")
	}
	assistTimeRect, ok := tt.Find("10:13")
	if !ok {
		t.Fatalf("expected assistant timestamp '10:13', got %q", tt.Texts())
	}
	metricsRect, ok := tt.Find("66.7 tok/s · 缓存 98.9%")
	if !ok {
		t.Fatalf("expected bottom-right metrics '66.7 tok/s · 缓存 98.9%%', got %q", tt.Texts())
	}
	if !(copyRespRect.X < branchRect.X && branchRect.X < assistTimeRect.X && assistTimeRect.X < metricsRect.X) {
		t.Fatalf("expected assistant action bar order [copy][branch][time]...[metrics], got x=%.1f, %.1f, %.1f, %.1f",
			copyRespRect.X, branchRect.X, assistTimeRect.X, metricsRect.X)
	}
	if metricsRect.X <= foldRect.X+foldRect.W {
		t.Fatalf("expected metrics on right side of action bar (x=%.1f > foldRight=%.1f)",
			metricsRect.X, foldRect.X+foldRect.W)
	}

	// 悬停时间戳显示完整日期时间 Tooltip。
	tt.Move(assistTimeRect.X+assistTimeRect.W/2, assistTimeRect.Y+assistTimeRect.H/2)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(assistTime.Format("2006-01-02 15:04:05")) {
		t.Fatalf("expected full timestamp tooltip, got %q", tt.Texts())
	}

	// 悬停右侧性能指标显示 token 明细 Tooltip。
	tt.Move(metricsRect.X+metricsRect.W/2, metricsRect.Y+metricsRect.H/2)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("输入 1.2 万") || !tt.HasText("输出 450") {
		t.Fatalf("expected token breakdown tooltip, got %q", tt.Texts())
	}

	// 零值时间与零指标不渲染占位文本。
	app.Messages[0].CreatedAt = time.Time{}
	assist.CreatedAt = time.Time{}
	assist.Metrics = &types.TurnMetrics{DurationText: "22 秒", TPSText: "0.0 tok/s", CacheRateText: "0%"}
	app.CurrentSession = &session.Session{ID: sess.ID}
	tt.Frame()
	if tt.HasText("10:12") || tt.HasText("10:13") || tt.HasText("tok/s") || tt.HasText("缓存") {
		t.Fatalf("zero timestamps and zero metrics should not render, got %q", tt.Texts())
	}
}

func indexOfText(texts []string, needle string) int {
	for i, s := range texts {
		if strings.Contains(s, needle) {
			return i
		}
	}
	return -1
}

// 验证在完整的多步流式执行结束后，onSubmissionFinished 收尾定稿绝不会把中途旁白覆盖进最终答复 PartText，
// 折叠收起时折叠外部只展示最终答复，前序旁白必须收拢在折叠区内部。
func TestOnSubmissionFinishedDoesNotLeakMidNarrationToVisibleText(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.Draft = false

	userMsg := &ChatMessageItem{ID: 1, Role: types.RoleUser, Text: "请通读并指导学习路线", Done: true}
	assistMsg := &ChatMessageItem{
		ID:            2,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: time.Now().Add(-66 * time.Second),
	}
	app.Messages = []*ChatMessageItem{userMsg, assistMsg}

	// 模拟流式事件依次到达：
	// Step 1: 思考 -> 旁白1 -> 工具1
	appendReasoning(assistMsg, "先看看你的项目结构")
	appendText(assistMsg, "我先看看你的项目结构，了解核心层代码。")
	upsertToolStart(assistMsg, "call_1", "ls", `{"path":"internal"}`)
	upsertToolEnd(assistMsg, "call_1", "ls", "core\ntools\nui", false)

	// Step 2: 思考 -> 旁白2 -> 工具2
	appendReasoning(assistMsg, "阅读核心循环")
	appendText(assistMsg, "这是一个类 Claude Code 的 Agent 项目，核心层结构很清晰。")
	upsertToolStart(assistMsg, "call_2", "read", `{"path":"loop.go"}`)
	upsertToolEnd(assistMsg, "call_2", "read", "func ExecuteTurn()", false)

	// Step 3: 最终答复
	appendReasoning(assistMsg, "整理路线")
	appendText(assistMsg, "我把你的核心层通读了一遍。先说结论：项目做得很整整齐齐。\n第一步：先看 loop.go")
	rebuildDerived(assistMsg)

	// 模拟内核 service 返回的完整 history
	newHistory := []types.ModelMessage{
		{
			Role:    types.RoleUser,
			Content: types.ModelMessageContent{IsText: true, Text: "请通读并指导学习路线"},
		},
		{
			Role:      types.RoleAssistant,
			Content:   types.ModelMessageContent{IsText: true, Text: "我先看看你的项目结构，了解核心层代码。"},
			ToolCalls: []types.ModelToolCall{{ID: "call_1", Name: "ls", Input: []byte(`{"path":"internal"}`)}},
		},
		{
			Role:       types.RoleTool,
			ToolCallID: "call_1",
			Content:    types.ModelMessageContent{IsText: true, Text: "core\ntools\nui"},
		},
		{
			Role:      types.RoleAssistant,
			Content:   types.ModelMessageContent{IsText: true, Text: "这是一个类 Claude Code 的 Agent 项目，核心层结构很清晰。"},
			ToolCalls: []types.ModelToolCall{{ID: "call_2", Name: "read", Input: []byte(`{"path":"loop.go"}`)}},
		},
		{
			Role:       types.RoleTool,
			ToolCallID: "call_2",
			Content:    types.ModelMessageContent{IsText: true, Text: "func ExecuteTurn()"},
		},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "我把你的核心层通读了一遍。先说结论：项目做得很整整齐齐。\n第一步：先看 loop.go"},
		},
	}

	clientRef := "ref_test_stream"
	app.pendingByRef = map[string]*pendingTurnUI{
		clientRef: {
			userMsg:   userMsg,
			assistMsg: assistMsg,
		},
	}

	// 触发定稿收尾
	app.onSubmissionFinished("sess_1", agentservice.Submission{ClientRef: clientRef}, agentservice.TurnDone{
		Outcome: agentsession.TurnOutcome{History: newHistory},
	})

	// 验证1：Parts 结构中，最后一个 text part 绝不应该包含前序旁白
	lastIdx := lastTextPartIndex(assistMsg)
	if lastIdx < 0 {
		t.Fatalf("expected lastTextPartIndex >= 0")
	}
	lastText := assistMsg.Parts[lastIdx].Text
	if strings.Contains(lastText, "我先看看你的项目结构") {
		t.Fatalf("lastTextPart contained mid narration 1: %q", lastText)
	}
	if strings.Contains(lastText, "这是一个类 Claude Code 的 Agent 项目") {
		t.Fatalf("lastTextPart contained mid narration 2: %q", lastText)
	}
	if !strings.Contains(lastText, "我把你的核心层通读了一遍") {
		t.Fatalf("lastTextPart missing final answer: %q", lastText)
	}

	// 验证2：折叠收起时渲染，中间旁白必须被收起进折叠区，绝不泄露到外层
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")

	if !strings.Contains(joined, "已完成本轮工作") && !strings.Contains(joined, "已工作") {
		t.Fatalf("expected fold header in output: %q", tt.Texts())
	}
	if !strings.Contains(joined, "我把你的核心层通读了一遍") {
		t.Fatalf("expected final answer to be visible outside fold: %q", tt.Texts())
	}
	if strings.Contains(joined, "我先看看你的项目结构") {
		t.Fatalf("mid narration 1 leaked outside fold: %q", tt.Texts())
	}
	if strings.Contains(joined, "这是一个类 Claude Code 的 Agent 项目") {
		t.Fatalf("mid narration 2 leaked outside fold: %q", tt.Texts())
	}
}

// 验证在没有流式事件到达（Parts 为空）时，onSubmissionFinished 能从历史正确重建有序 Parts，
// 且最后一个 text part 同样仅包含最终答复。
func TestOnSubmissionFinishedWithEmptyPartsHydratesProperly(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.Draft = false

	userMsg := &ChatMessageItem{ID: 1, Role: types.RoleUser, Text: "查一下", Done: true}
	assistMsg := &ChatMessageItem{
		ID:            2,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: time.Now().Add(-10 * time.Second),
	}
	app.Messages = []*ChatMessageItem{userMsg, assistMsg}

	newHistory := []types.ModelMessage{
		{
			Role:    types.RoleUser,
			Content: types.ModelMessageContent{IsText: true, Text: "查一下"},
		},
		{
			Role:      types.RoleAssistant,
			Content:   types.ModelMessageContent{IsText: true, Text: "先查一下目录"},
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "ls", Input: []byte(`{}`)}},
		},
		{
			Role:       types.RoleTool,
			ToolCallID: "c1",
			Content:    types.ModelMessageContent{IsText: true, Text: "file1 file2"},
		},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "查询完毕，共有两个文件。"},
		},
	}

	clientRef := "ref_test_empty_parts"
	app.pendingByRef = map[string]*pendingTurnUI{
		clientRef: {
			userMsg:   userMsg,
			assistMsg: assistMsg,
		},
	}

	app.onSubmissionFinished("sess_empty", agentservice.Submission{ClientRef: clientRef}, agentservice.TurnDone{
		Outcome: agentsession.TurnOutcome{History: newHistory},
	})

	lastIdx := lastTextPartIndex(assistMsg)
	if lastIdx < 0 {
		t.Fatalf("expected lastTextPartIndex >= 0")
	}
	if assistMsg.Parts[lastIdx].Text != "查询完毕，共有两个文件。" {
		t.Fatalf("unexpected last text: %q", assistMsg.Parts[lastIdx].Text)
	}

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")

	if strings.Contains(joined, "先查一下目录") {
		t.Fatalf("narration leaked outside fold in empty parts case: %q", tt.Texts())
	}
	if !strings.Contains(joined, "查询完毕，共有两个文件。") {
		t.Fatalf("final answer hidden: %q", tt.Texts())
	}
}

func TestMemoryRecallRowCollapsedAndExpandable(t *testing.T) {
	m := &ChatMessageItem{
		ID:   2,
		Role: types.RoleAssistant,
		Done: true,
	}
	appendMemoryRecall(m, []types.RecalledMemoryItem{
		{Filename: "prefer-pure-go.md", Title: "纯 Go 约束", Description: "禁用 CGO 依赖", Type: "feedback"},
		{Filename: "zcode-layout.md", Title: "布局规范", Description: "遵循 Lobe tokens", Type: "project"},
	})
	appendText(m, "可以直接按纯 Go 方案实现。")
	rebuildDerived(m)

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "怎么实现", Done: true},
		m,
	}

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "已参考 2 条记忆") {
		t.Fatalf("expected memory recall row, got %q", tt.Texts())
	}
	if strings.Contains(joined, "已工作") {
		t.Fatalf("unexpected empty work fold when only recall + text exist: %q", tt.Texts())
	}
	if strings.Contains(joined, "禁用 CGO 依赖") || strings.Contains(joined, "纯 Go 约束") {
		t.Fatalf("memory recall details should be collapsed by default: %q", tt.Texts())
	}

	if err := tt.Click("已参考 2 条记忆"); err != nil {
		t.Fatalf("click memory recall toggle: %v", err)
	}
	tt.Frame()
	joined = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "纯 Go 约束") || !strings.Contains(joined, "纠偏") || !strings.Contains(joined, "禁用 CGO 依赖") {
		t.Fatalf("expanded memory details missing: %q", tt.Texts())
	}
	if !strings.Contains(joined, "布局规范") || !strings.Contains(joined, "项目") {
		t.Fatalf("second memory item missing: %q", tt.Texts())
	}

	if err := tt.Click("已参考 2 条记忆"); err != nil {
		t.Fatalf("collapse memory recall toggle: %v", err)
	}
	tt.Frame()
	if tt.HasText("禁用 CGO 依赖") {
		t.Fatalf("memory details should hide again after collapse: %q", tt.Texts())
	}
}

func TestMemoryRecallWithToolsKeepsRecallOutsideWorkFold(t *testing.T) {
	m := &ChatMessageItem{
		ID:             2,
		Role:           types.RoleAssistant,
		Done:           true,
		TurnDurationMs: 12 * time.Second,
	}
	appendMemoryRecall(m, []types.RecalledMemoryItem{
		{Filename: "niri.md", Title: "Niri 环境配置", Description: "KWallet 环境变量", Type: "project"},
	})
	appendReasoning(m, "先检查配置")
	upsertToolStart(m, "c1", "Read", `{"file_path":"binds.kdl"}`)
	upsertToolEnd(m, "c1", "Read", "ok", false)
	appendText(m, "已确认原因。")
	rebuildDerived(m)

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "排查一下", Done: true},
		m,
	}

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	texts := tt.Texts()
	recallIdx := indexOfText(texts, "已参考 1 条记忆")
	workIdx := indexOfText(texts, "已工作 12 秒")
	finalIdx := indexOfText(texts, "已确认原因。")
	if recallIdx < 0 || workIdx < 0 || finalIdx < 0 {
		t.Fatalf("missing expected rows: %q", texts)
	}
	if !(recallIdx < workIdx && workIdx < finalIdx) {
		t.Fatalf("unexpected row order recall=%d work=%d final=%d (%q)", recallIdx, workIdx, finalIdx, texts)
	}

	if err := tt.Click("已参考 1 条记忆"); err != nil {
		t.Fatalf("click recall row: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Niri 环境配置") || tt.HasText("查阅") {
		t.Fatalf("expanding memory recall must not expand work fold: %q", tt.Texts())
	}
}

// 回归：回车后首字还没到时，轮次必须立刻给出「工作中 X 秒」。
//
// 旧实现在 Parts 为空时走 legacy 三段渲染：没有思考、工具和正文就什么都不画，
// 于是从发送到首字之间界面看起来像卡住（用户报障）。
func TestLiveAssistantWithoutOutputShowsWorkingStatus(t *testing.T) {
	m := &ChatMessageItem{
		ID:            2,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: time.Now().Add(-5 * time.Second),
	}
	texts := renderAssistant(t, m, true)
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "工作中") {
		t.Fatalf("working status must show before the first token, texts: %q", texts)
	}
}

// 轮尾指标行在 TPS / 缓存率之后追加首字时间。
func TestAssistantMetricsShowsFirstTokenLatency(t *testing.T) {
	metrics := types.ComputeTurnMetrics(types.TurnUsageRecord{
		DurationMs:   2000,
		InputTokens:  1000,
		OutputTokens: 100,
		CachedTokens: 800,
		TTFTMs:       1234,
	}, 0)
	m := &ChatMessageItem{
		ID:             2,
		Role:           types.RoleAssistant,
		Done:           true,
		TurnDurationMs: 2 * time.Second,
		Metrics:        &metrics,
	}
	texts := renderAssistant(t, m, false)
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "首字 1.2s") {
		t.Fatalf("metrics row missing first-token latency: %q", texts)
	}
	if !strings.Contains(joined, "tok/s") || !strings.Contains(joined, "缓存") {
		t.Fatalf("metrics row lost tps/cache: %q", texts)
	}
}

// processOnlyMessage 构造一轮「只有过程、没有最终正文」的轮次（工具轮，
// 或被下一次插话截断的工作段）。
func processOnlyMessage(done bool) *ChatMessageItem {
	m := &ChatMessageItem{
		ID:            2,
		Role:          types.RoleAssistant,
		Done:          done,
		TurnStartedAt: time.Now().Add(-12 * time.Second),
	}
	upsertToolStart(m, "c1", "Read", `{"file_path":"a.go"}`)
	upsertToolEnd(m, "c1", "Read", "package a", false)
	rebuildDerived(m)
	return m
}

// 原版 assistantHistoryDefaultOpen 第三条：整轮只有过程、没有最终正文时
// 默认展开且不可收起——没有常驻正文，收起等于整轮消失。
func TestFoldProcessOnlyDefaultsOpenAndStatic(t *testing.T) {
	m := processOnlyMessage(true)
	m.TurnDurationMs = 12 * time.Second
	fold := resolveAssistantFold(m)

	if !fold.Open || !fold.Static {
		t.Fatalf("process-only turn must default open and be non-collapsible: %+v", fold)
	}
	if fold.Label != "已工作 12 秒" {
		t.Fatalf("label = %q, want %q", fold.Label, "已工作 12 秒")
	}
}

// 异常轮仍按 CoFellow 既定口径：标题保留异常，过程是否展开交给用户。
func TestFoldProcessOnlyFailedStaysCollapsed(t *testing.T) {
	m := processOnlyMessage(true)
	m.Failed = true
	fold := resolveAssistantFold(m)

	if fold.Open || fold.Static {
		t.Fatalf("failed process-only turn must stay collapsible: %+v", fold)
	}
}

// 渲染层：只有过程的轮次默认可看到工具行，点击折叠头不会收起。
func TestProcessOnlyTurnRendersExpandedAndCannotCollapse(t *testing.T) {
	m := processOnlyMessage(true)
	m.TurnDurationMs = 12 * time.Second
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "跑一下", Done: true},
		m,
	}
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()

	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "已工作 12 秒") {
		t.Fatalf("fold header missing: %q", tt.Texts())
	}
	if !strings.Contains(joined, "a.go") {
		t.Fatalf("process-only turn must show its work by default: %q", tt.Texts())
	}

	if err := tt.Click("已工作 12 秒"); err != nil {
		t.Fatalf("click fold header: %v", err)
	}
	tt.Frame()
	if !tt.HasText("a.go") {
		t.Fatalf("process-only turn must not collapse: %q", tt.Texts())
	}
}
