package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	agentservice "zcode-go/internal/agent/service"
	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/core/types"
)

// 本文件锁定「过程折叠」的渲染行为（docs/message-stream-rendering-spec.md §3.3）。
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

// 失败/中断：强制展开并显示「已停止」，保留异常上下文。
// 注意思考正文仍在它自己的折叠卡里（默认收起），所以这里验证的是
// 「过程区的工具与旁白可见」，而不是思考正文本身。
func TestFoldForcedOpenWhenFailed(t *testing.T) {
	m := multiStepMessage(true)
	m.Failed = true
	m.ErrorTitle = "模型请求失败"
	texts := renderAssistant(t, m, false)
	joined := strings.Join(texts, "\n")

	if !strings.Contains(joined, "已停止") {
		t.Fatalf("stopped header missing: %q", texts)
	}
	if !strings.Contains(joined, "读完了，接下来跑测试") {
		t.Fatalf("failed turn must keep process visible: %q", texts)
	}
	if !strings.Contains(joined, "终端") {
		t.Fatalf("failed turn must keep tool cards visible: %q", texts)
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
	// 工具卡也要出现。
	if !strings.Contains(joined, "查阅") || !strings.Contains(joined, "终端") {
		t.Fatalf("expanded tool cards missing: %q", texts)
	}
}

// 顺序：工具与旁白交错呈现，而不是先全部工具再全部文字。
//
// 判定方式：查阅卡 → 旁白 → 终端卡 → 最终答复 的相对位置。
// 旧实现按三段平铺，会得到「查阅、终端、旁白、最终答复」，本条会失败。
func TestFoldExpandedKeepsInterleavedOrder(t *testing.T) {
	m := multiStepMessage(true)
	m.FoldOpen = true
	texts := renderAssistant(t, m, false)

	readIdx := indexOfText(texts, "查阅")
	narrationIdx := indexOfText(texts, "读完了，接下来跑测试")
	bashIdx := indexOfText(texts, "终端")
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
	expected := "已工作 12 秒 · ⚡ 42.5 tok/s · 缓存 85.0%"
	if fold.Label != expected {
		t.Fatalf("got label %q, want %q", fold.Label, expected)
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
