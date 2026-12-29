package adapter

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// newProjector 建一个只写不读的连接，用来捕获投影出来的 session/update。
func newProjector(t *testing.T) (*Agent, *sessionState, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	a := New(conn, Config{})
	st := newSessionState("sess_1", "/tmp")
	return a, st, &buf
}

// updates 解析缓冲区里的所有 session/update 通知。
func updates(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var msg struct {
			Method string `json:"method"`
			Params struct {
				SessionID string         `json:"sessionId"`
				Update    map[string]any `json:"update"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("通知不是合法 JSON：%v（%s）", err, line)
		}
		if msg.Method != "session/update" {
			t.Fatalf("意外的通知方法：%s", msg.Method)
		}
		if msg.Params.SessionID != "sess_1" {
			t.Fatalf("sessionId = %q", msg.Params.SessionID)
		}
		out = append(out, msg.Params.Update)
	}
	return out
}

func event(t *testing.T, kind types.EventKind, payload any) types.TurnEvent {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("序列化 payload 失败：%v", err)
	}
	return types.TurnEvent{SessionID: "sess_1", TurnID: "turn_1", Kind: kind, Payload: raw}
}

func TestProject_TextDeltaBecomesAgentMessageChunk(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventText, types.DeltaPayload{Text: "hello"}))
	a.project(st, event(t, types.EventText, types.DeltaPayload{Text: " world"}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望 2 条更新，实际 %d", len(ups))
	}
	for i, up := range ups {
		if up["sessionUpdate"] != acp.UpdateAgentMessageChunk {
			t.Fatalf("第 %d 条判别值 = %v", i, up["sessionUpdate"])
		}
		if up["messageId"] != "msg_agent_turn_1" {
			t.Fatalf("同一轮内 messageId 必须稳定：%v", up["messageId"])
		}
	}
	content := ups[0]["content"].(map[string]any)
	if content["text"] != "hello" {
		t.Fatalf("正文 = %v", content["text"])
	}
}

func TestProject_ReasoningDeltaBecomesThoughtChunk(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventReasoning, types.DeltaPayload{Text: "thinking"}))

	ups := updates(t, buf)
	if len(ups) != 1 || ups[0]["sessionUpdate"] != acp.UpdateAgentThoughtChunk {
		t.Fatalf("思考增量投影错误：%+v", ups)
	}
	if ups[0]["messageId"] != "msg_thought_turn_1" {
		t.Fatalf("思考 messageId = %v", ups[0]["messageId"])
	}
}

func TestProject_ToolStartCreatesCard(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{
		CallID: "call_1",
		Name:   "read",
		Input:  `{"file_path":"/p/main.go"}`,
	}))

	ups := updates(t, buf)
	if len(ups) != 1 {
		t.Fatalf("期望 1 条更新，实际 %d", len(ups))
	}
	up := ups[0]
	if up["sessionUpdate"] != acp.UpdateToolCall {
		t.Fatalf("判别值 = %v", up["sessionUpdate"])
	}
	// 内核的 tool.start 在权限检查之后发出，等价于「开始执行」：
	// 自动放行的调用直接建 in_progress 卡（需要审批的调用由权限桥先建 pending）。
	if up["toolCallId"] != "call_1" || up["kind"] != "read" || up["status"] != "in_progress" {
		t.Fatalf("工具卡字段错误：%+v", up)
	}
	if up["title"] != "读取 p/main.go" {
		t.Fatalf("标题 = %v", up["title"])
	}
	locs, ok := up["locations"].([]any)
	if !ok || len(locs) != 1 {
		t.Fatalf("locations = %v", up["locations"])
	}
	if locs[0].(map[string]any)["path"] != "/p/main.go" {
		t.Fatalf("location path = %v", locs[0])
	}
	if _, ok := up["rawInput"].(map[string]any); !ok {
		t.Fatalf("rawInput 应是对象：%v", up["rawInput"])
	}
}

// TestProject_ToolStartPromotesExistingCard 验证权限桥先建的 pending 卡
// 会在 tool.start 时被推进到 in_progress（而不是重复建卡）。
func TestProject_ToolStartPromotesExistingCard(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")
	st.markCard("call_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{
		CallID: "call_1", Name: "bash", Input: `{"command":"ls"}`,
	}))

	ups := updates(t, buf)
	if len(ups) != 1 || ups[0]["sessionUpdate"] != acp.UpdateToolCallUpdate {
		t.Fatalf("期望 1 条 tool_call_update，实际 %+v", ups)
	}
	if ups[0]["status"] != "in_progress" {
		t.Fatalf("status = %v", ups[0]["status"])
	}
}

// TestProject_ToolStartIncludesPreviewDiff 验证写文件类工具在建卡时就带
// proposed diff（编辑器据此在执行前展示改动）。
func TestProject_ToolStartIncludesPreviewDiff(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")
	old := "a\n"
	a.cfg.PreviewDiff = func(cwd, name, input string) (string, *string, string, bool) {
		return "/p/a.txt", &old, "b\n", true
	}

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{
		CallID: "call_1", Name: "write", Input: `{"file_path":"/p/a.txt","content":"b\n"}`,
	}))

	ups := updates(t, buf)
	if len(ups) != 1 {
		t.Fatalf("期望 1 条更新，实际 %d", len(ups))
	}
	content, ok := ups[0]["content"].([]any)
	if !ok || len(content) != 1 {
		t.Fatalf("content = %v", ups[0]["content"])
	}
	block := content[0].(map[string]any)
	if block["type"] != "diff" || block["path"] != "/p/a.txt" || block["newText"] != "b\n" {
		t.Fatalf("diff 内容块错误：%+v", block)
	}
}

// TestFlushDeltas_CoalescesTextAndThought 验证正文/思考增量会合并成一条更新，
// 而不是每个 SSE chunk 一帧。
func TestFlushDeltas_CoalescesTextAndThought(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.bufferDelta(st, event(t, types.EventText, types.DeltaPayload{Text: "he"}))
	a.bufferDelta(st, event(t, types.EventText, types.DeltaPayload{Text: "llo"}))
	a.bufferDelta(st, event(t, types.EventReasoning, types.DeltaPayload{Text: "think"}))
	a.flushDeltas(st)

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望 2 条更新（正文+思考），实际 %d：%+v", len(ups), ups)
	}
	if ups[0]["sessionUpdate"] != acp.UpdateAgentMessageChunk {
		t.Fatalf("第一条应是正文：%+v", ups[0])
	}
	content, ok := ups[0]["content"].(map[string]any)
	if !ok || content["text"] != "hello" {
		t.Fatalf("正文未合并：%+v", ups[0]["content"])
	}
	if ups[1]["sessionUpdate"] != acp.UpdateAgentThoughtChunk {
		t.Fatalf("第二条应是思考：%+v", ups[1])
	}
}

func TestProject_ToolEndUpdatesCard(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{CallID: "call_1", Name: "bash", Input: `{"command":"ls"}`}))
	a.project(st, event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "call_1", Name: "bash", Output: "a.go\nb.go"}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望 2 条更新，实际 %d", len(ups))
	}
	end := ups[1]
	if end["sessionUpdate"] != acp.UpdateToolCallUpdate || end["status"] != "completed" {
		t.Fatalf("结算更新错误：%+v", end)
	}
	content := end["content"].([]any)
	first := content[0].(map[string]any)
	if first["type"] != "content" {
		t.Fatalf("内容块类型 = %v", first["type"])
	}
	inner := first["content"].(map[string]any)
	if !strings.Contains(inner["text"].(string), "a.go") {
		t.Fatalf("内容文本 = %v", inner["text"])
	}
}

func TestProject_ToolEndWithoutStartBackfillsCard(t *testing.T) {
	// 事件环容量有限，极端情况下可能只看到 end。必须先补建卡，
	// 否则客户端会丢弃孤儿 update，工具卡永远停在「进行中」。
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "call_x", Name: "read", Output: "ok"}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望补建卡 + 结算共 2 条，实际 %d", len(ups))
	}
	if ups[0]["sessionUpdate"] != acp.UpdateToolCall {
		t.Fatalf("第一条应是 tool_call：%v", ups[0]["sessionUpdate"])
	}
	if ups[1]["sessionUpdate"] != acp.UpdateToolCallUpdate {
		t.Fatalf("第二条应是 tool_call_update：%v", ups[1]["sessionUpdate"])
	}
}

func TestProject_ToolEndWithErrorIsFailed(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{CallID: "c1", Name: "bash"}))
	a.project(st, event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "c1", Name: "bash", Err: "exit 1"}))

	ups := updates(t, buf)
	if ups[1]["status"] != "failed" {
		t.Fatalf("失败工具状态 = %v", ups[1]["status"])
	}
	raw, ok := ups[1]["rawOutput"].(map[string]any)
	if !ok || raw["error"] != "exit 1" {
		t.Fatalf("rawOutput 应带 error：%v", ups[1]["rawOutput"])
	}
}

func TestProject_TurnFinishedCancelled(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventTurnFinished, types.TurnFinishedPayload{Status: "cancelled"}))

	if got := st.stopReason(); got != acp.StopCancelled {
		t.Fatalf("stopReason = %q，期望 cancelled", got)
	}
	if ups := updates(t, buf); len(ups) != 0 {
		t.Fatalf("turn.finished 不应产生 session/update：%+v", ups)
	}
}

func TestProject_ModelStepBecomesUsage(t *testing.T) {
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	a := New(conn, Config{ContextWindow: func(string) int { return 200000 }})
	st := newSessionState("sess_1", "/tmp")
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventModelStep, types.StepUsage{
		InputTokens:   1200,
		ContextTokens: 1200,
		Breakdown:     &types.ContextBreakdown{Total: 1200},
	}))

	ups := updates(t, &buf)
	if len(ups) != 1 || ups[0]["sessionUpdate"] != acp.UpdateUsage {
		t.Fatalf("用量更新错误：%+v", ups)
	}
	if ups[0]["used"] != float64(1200) || ups[0]["size"] != float64(200000) {
		t.Fatalf("用量数值错误：%+v", ups[0])
	}
}

func TestProject_IgnoresUnknownEvents(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	// 这些是 CoFellow 内部观测事件，ACP 没有对应语义，必须静默忽略。
	for _, kind := range []types.EventKind{
		types.EventRetrying,
		types.EventStreamDiscarded,
		types.EventMemoryRecalled,
		types.EventContextCompacted,
		types.EventCitations,
	} {
		a.project(st, event(t, kind, map[string]any{"x": 1}))
	}
	if ups := updates(t, buf); len(ups) != 0 {
		t.Fatalf("内部事件不应投影：%+v", ups)
	}
}

func TestProject_TodoWriteEmitsPlan(t *testing.T) {
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	a := New(conn, Config{
		PlanEntries: func(string) []acp.PlanEntry {
			return []acp.PlanEntry{
				{Content: "读配置", Priority: acp.PlanPriorityHigh, Status: acp.PlanStatusCompleted},
				{Content: "改代码", Priority: acp.PlanPriorityMedium, Status: acp.PlanStatusInProgress},
			}
		},
	})
	st := newSessionState("sess_1", "/tmp")
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{CallID: "c1", Name: "TodoWrite"}))
	a.project(st, event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "c1", Name: "TodoWrite", Output: "ok"}))

	ups := updates(t, &buf)
	var plan map[string]any
	for _, up := range ups {
		if up["sessionUpdate"] == acp.UpdatePlan {
			plan = up
		}
	}
	if plan == nil {
		t.Fatalf("TodoWrite 之后应推 plan：%+v", ups)
	}
	entries := plan["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("计划条目数 = %d", len(entries))
	}
}

func TestProject_ProviderToolBecomesCard(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	// 服务端内置工具：start 与 done 分两条事件到达。
	a.project(st, event(t, types.EventProviderToolStart, types.ProviderToolPayload{
		ID: "pt_1", Name: "web_search", Input: `{"query":"acp"}`, Done: false,
	}))
	a.project(st, event(t, types.EventProviderToolStart, types.ProviderToolPayload{
		ID: "pt_1", Name: "web_search", Output: "结果", Done: true,
	}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望建卡 + 结算共 2 条，实际 %d", len(ups))
	}
	if ups[0]["sessionUpdate"] != acp.UpdateToolCall || ups[0]["kind"] != acp.ToolKindFetch {
		t.Fatalf("服务端工具卡错误：%+v", ups[0])
	}
	if ups[0]["title"] != "联网搜索" {
		t.Fatalf("标题 = %v", ups[0]["title"])
	}
	if ups[1]["sessionUpdate"] != acp.UpdateToolCallUpdate || ups[1]["status"] != "completed" {
		t.Fatalf("结算错误：%+v", ups[1])
	}
}

func TestProject_EditToolEmitsDiffContent(t *testing.T) {
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	old := "package v1\n"
	a := New(conn, Config{
		Diff: func(sessionID, callID string) (string, *string, string, bool) {
			if sessionID != "sess_1" || callID != "call_edit" {
				return "", nil, "", false
			}
			return "/p/a.go", &old, "package v2\n", true
		},
	})
	st := newSessionState("sess_1", "/tmp")
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{
		CallID: "call_edit", Name: "edit", Input: `{"file_path":"/p/a.go"}`,
	}))
	a.project(st, event(t, types.EventToolEnd, types.ToolEndPayload{
		CallID: "call_edit", Name: "edit", Output: "已修改",
	}))

	ups := updates(t, &buf)
	if len(ups) != 2 {
		t.Fatalf("期望 2 条更新，实际 %d", len(ups))
	}
	content := ups[1]["content"].([]any)
	diff := content[0].(map[string]any)
	if diff["type"] != "diff" {
		t.Fatalf("写文件工具应产出 diff 内容块：%+v", diff)
	}
	if diff["path"] != "/p/a.go" || diff["oldText"] != "package v1\n" || diff["newText"] != "package v2\n" {
		t.Fatalf("diff 字段错误：%+v", diff)
	}
}

func TestProject_NewFileDiffOmitsOldText(t *testing.T) {
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	a := New(conn, Config{
		Diff: func(string, string) (string, *string, string, bool) {
			return "/p/new.go", nil, "package a\n", true
		},
	})
	st := newSessionState("sess_1", "/tmp")
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{CallID: "c1", Name: "write"}))
	a.project(st, event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "c1", Name: "write", Output: "ok"}))

	ups := updates(t, &buf)
	diff := ups[1]["content"].([]any)[0].(map[string]any)
	if _, ok := diff["oldText"]; ok {
		t.Fatalf("新建文件不应带 oldText：%+v", diff)
	}
	if diff["newText"] != "package a\n" {
		t.Fatalf("newText = %v", diff["newText"])
	}
}

func TestProject_DiffUnavailableFallsBackToText(t *testing.T) {
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	a := New(conn, Config{
		Diff: func(string, string) (string, *string, string, bool) { return "", nil, "", false },
	})
	st := newSessionState("sess_1", "/tmp")
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventToolStart, types.ToolStartPayload{CallID: "c1", Name: "write"}))
	a.project(st, event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "c1", Name: "write", Output: "已写入"}))

	ups := updates(t, &buf)
	content := ups[1]["content"].([]any)
	if content[0].(map[string]any)["type"] != "content" {
		t.Fatalf("拿不到 diff 时应退化为文本内容块：%+v", content[0])
	}
}

// withNotices 让投影器认为客户端声明了 session.notices。
func withNotices(a *Agent) {
	a.mu.Lock()
	a.clientCaps = acp.ClientCapabilities{
		Session: &acp.ClientSessionCapabilities{Notices: &struct{}{}},
	}
	a.mu.Unlock()
}

func TestProject_CompactingBecomesNotice(t *testing.T) {
	a, st, buf := newProjector(t)
	withNotices(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{
		OperationID: "op1", Status: types.ContextCompactingStarted, Trigger: "auto",
	}))
	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{
		OperationID: "op1", Status: types.ContextCompactingCompleted, PreTokens: 100000, PostTokens: 20000,
	}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望 2 条提示，实际 %d：%+v", len(ups), ups)
	}
	for _, up := range ups {
		if up["sessionUpdate"] != acp.UpdateNotice {
			t.Fatalf("判别值 = %v", up["sessionUpdate"])
		}
	}
	if ups[0]["title"] != "正在压缩上下文" || ups[0]["severity"] != acp.NoticeInfo {
		t.Fatalf("开始提示错误：%+v", ups[0])
	}
	if ups[1]["title"] != "上下文已压缩" {
		t.Fatalf("完成提示错误：%+v", ups[1])
	}
	if desc, _ := ups[1]["description"].(string); !strings.Contains(desc, "100000") {
		t.Fatalf("完成提示应带 token 变化：%q", desc)
	}
}

func TestProject_CompactingSkippedAndRetryingAreSilent(t *testing.T) {
	// 内部细节不刷屏：skipped/retrying 不发提示。
	a, st, buf := newProjector(t)
	withNotices(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{Status: types.ContextCompactingSkipped}))
	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{Status: types.ContextCompactingRetrying}))

	if ups := updates(t, buf); len(ups) != 0 {
		t.Fatalf("skipped/retrying 不应发提示：%+v", ups)
	}
}

func TestProject_CompactingFailedIsWarning(t *testing.T) {
	a, st, buf := newProjector(t)
	withNotices(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{Status: types.ContextCompactingFailed}))

	ups := updates(t, buf)
	if len(ups) != 1 || ups[0]["severity"] != acp.NoticeWarning {
		t.Fatalf("失败应为 warning：%+v", ups)
	}
}

func TestProject_StreamDiscardedBecomesNotice(t *testing.T) {
	a, st, buf := newProjector(t)
	withNotices(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventStreamDiscarded, types.StreamDiscardedPayload{
		Step: 1, Attempt: 2, MaxAttempts: 3, Reason: "read_stream_failed",
	}))

	ups := updates(t, buf)
	if len(ups) != 1 || ups[0]["title"] != "输出中断，正在重试" {
		t.Fatalf("断流提示错误：%+v", ups)
	}
	if desc, _ := ups[0]["description"].(string); !strings.Contains(desc, "2/3") {
		t.Fatalf("应带重试次数：%q", desc)
	}
}

func TestProject_RetryingBecomesNotice(t *testing.T) {
	a, st, buf := newProjector(t)
	withNotices(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventRetrying, types.RetryingPayload{
		Kind: "adapter_retry", Attempt: 1, MaxAttempts: 5, Reason: "http_429",
	}))

	ups := updates(t, buf)
	if len(ups) != 1 || ups[0]["title"] != "模型请求重试中" {
		t.Fatalf("重试提示错误：%+v", ups)
	}
}

func TestProject_NoticesRequireCapability(t *testing.T) {
	// 客户端没声明 session.notices：一条都不能发（规范要求）。
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{Status: types.ContextCompactingStarted}))
	a.project(st, event(t, types.EventStreamDiscarded, types.StreamDiscardedPayload{Attempt: 1}))
	a.project(st, event(t, types.EventRetrying, types.RetryingPayload{Attempt: 1}))

	if ups := updates(t, buf); len(ups) != 0 {
		t.Fatalf("未声明能力时不应发提示：%+v", ups)
	}
}

func TestStopReasonOfPayload(t *testing.T) {
	cases := []struct {
		name string
		in   types.TurnFinishedPayload
		want acp.StopReason
	}{
		{"正常结束", types.TurnFinishedPayload{Status: "completed"}, acp.StopEndTurn},
		{"取消", types.TurnFinishedPayload{Status: "cancelled"}, acp.StopCancelled},
		{"取消优先于截断", types.TurnFinishedPayload{Status: "cancelled", StopReason: "max_tokens"}, acp.StopCancelled},
		{"截断", types.TurnFinishedPayload{Status: "completed", StopReason: "max_tokens"}, acp.StopMaxTokens},
		{"拒答", types.TurnFinishedPayload{Status: "completed", StopReason: "refusal"}, acp.StopRefusal},
		{"未知原因按正常", types.TurnFinishedPayload{Status: "completed", StopReason: "weird"}, acp.StopEndTurn},
	}
	for _, c := range cases {
		if got := stopReasonOfPayload(c.in); got != c.want {
			t.Errorf("%s: got %q，期望 %q", c.name, got, c.want)
		}
	}
}

func withCompaction(a *Agent) {
	a.mu.Lock()
	a.clientCaps = acp.ClientCapabilities{
		Session: &acp.ClientSessionCapabilities{Compaction: &struct{}{}},
	}
	a.mu.Unlock()
}

func TestProject_CompactionUpdateWhenClientSupportsIt(t *testing.T) {
	// 声明了 session.compaction 的客户端走结构化时间线，不再发 notice。
	a, st, buf := newProjector(t)
	withCompaction(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{
		OperationID: "op1", Status: types.ContextCompactingStarted,
	}))
	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{
		OperationID: "op1", Status: types.ContextCompactingCompleted,
	}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望 2 条压缩更新，实际 %d：%+v", len(ups), ups)
	}
	for _, up := range ups {
		if up["sessionUpdate"] != acp.UpdateCompaction {
			t.Fatalf("判别值 = %v", up["sessionUpdate"])
		}
		if up["compactionId"] != "op1" {
			t.Fatalf("compactionId = %v", up["compactionId"])
		}
	}
	if ups[0]["status"] != acp.CompactionInProgress {
		t.Fatalf("开始状态 = %v", ups[0]["status"])
	}
	if ups[1]["status"] != acp.CompactionCompleted {
		t.Fatalf("完成状态 = %v", ups[1]["status"])
	}
}

func TestProject_CompactionSkippedSendsNothing(t *testing.T) {
	a, st, buf := newProjector(t)
	withCompaction(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventContextCompacting, types.ContextCompactingPayload{
		OperationID: "op1", Status: types.ContextCompactingSkipped,
	}))

	if ups := updates(t, buf); len(ups) != 0 {
		t.Fatalf("skipped 不应发压缩更新：%+v", ups)
	}
}

func TestCompactionStatus(t *testing.T) {
	cases := map[types.ContextCompactingStatus]string{
		types.ContextCompactingStarted:     acp.CompactionInProgress,
		types.ContextCompactingRetrying:    acp.CompactionInProgress,
		types.ContextCompactingCompleted:   acp.CompactionCompleted,
		types.ContextCompactingFailed:      acp.CompactionFailed,
		types.ContextCompactingInterrupted: acp.CompactionCancelled,
		types.ContextCompactingSkipped:     "",
	}
	for in, want := range cases {
		if got := compactionStatus(in); got != want {
			t.Errorf("compactionStatus(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func withSubagents(a *Agent) {
	a.mu.Lock()
	a.clientCaps = acp.ClientCapabilities{Subagents: &struct{}{}}
	a.mu.Unlock()
}

func TestProject_SubagentBecomesUpdate(t *testing.T) {
	a, st, buf := newProjector(t)
	withSubagents(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventSubagent, types.SubagentEventPayload{
		AgentID: "agent_1", ChildSessionID: "sess_child", Description: "调研 ACP", Kind: "started",
	}))
	a.project(st, event(t, types.EventSubagent, types.SubagentEventPayload{
		AgentID: "agent_1", ChildSessionID: "sess_child", Description: "调研 ACP", Kind: "finished", Status: "completed",
	}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望 2 条子代理更新，实际 %d：%+v", len(ups), ups)
	}
	for _, up := range ups {
		if up["sessionUpdate"] != acp.UpdateSubagent {
			t.Fatalf("判别值 = %v", up["sessionUpdate"])
		}
		// 用子会话 ID 归并同一个子代理的多次更新。
		if up["sessionId"] != "sess_child" {
			t.Fatalf("sessionId = %v", up["sessionId"])
		}
		if up["title"] != "调研 ACP" {
			t.Fatalf("title = %v", up["title"])
		}
	}
	first := ups[0]["state"].(map[string]any)
	if first["status"] != acp.SubagentRunning {
		t.Fatalf("开始状态 = %v", first["status"])
	}
	last := ups[1]["state"].(map[string]any)
	if last["status"] != acp.SubagentIdle || last["stopReason"] != "end_turn" {
		t.Fatalf("结束状态 = %+v", last)
	}
}

func TestProject_SubagentFallsBackToAgentID(t *testing.T) {
	// 子会话未落盘时用 agentID 兜底：对客户端同样是不透明标识。
	a, st, buf := newProjector(t)
	withSubagents(a)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventSubagent, types.SubagentEventPayload{
		AgentID: "agent_9", Description: "跑测试", Kind: "started",
	}))

	ups := updates(t, buf)
	if len(ups) != 1 || ups[0]["sessionId"] != "agent_9" {
		t.Fatalf("应回退到 agentID：%+v", ups)
	}
}

func TestProject_SubagentIntermediateEventsAreSilent(t *testing.T) {
	// 中间的工具/正文事件不发：细节由 Agent 工具卡承载，全发会刷屏。
	a, st, buf := newProjector(t)
	withSubagents(a)
	st.beginTurn("turn_1")

	for _, kind := range []string{"text", "tool_start", "tool_end"} {
		a.project(st, event(t, types.EventSubagent, types.SubagentEventPayload{
			AgentID: "agent_1", Kind: kind, Text: "x", Tool: "read",
		}))
	}
	if ups := updates(t, buf); len(ups) != 0 {
		t.Fatalf("中间事件不应发子代理更新：%+v", ups)
	}
}

func TestProject_SubagentRequiresCapability(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventSubagent, types.SubagentEventPayload{
		AgentID: "agent_1", Kind: "started",
	}))
	if ups := updates(t, buf); len(ups) != 0 {
		t.Fatalf("未声明 subagents 能力时不应发：%+v", ups)
	}
}

func TestSubagentStopReason(t *testing.T) {
	cases := map[string]string{
		"completed": "end_turn",
		"failed":    "error",
		"killed":    string(acp.StopCancelled),
		"":          "end_turn",
	}
	for in, want := range cases {
		if got := subagentStopReason(in); got != want {
			t.Errorf("subagentStopReason(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestProject_UsageUsesContextWindowAsSize(t *testing.T) {
	// 回归：size 曾用 Breakdown.Total（本步用量），导致 used==size，
	// 客户端永远显示 100%。
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	a := New(conn, Config{ContextWindow: func(string) int { return 200000 }})
	st := newSessionState("sess_1", "/tmp")
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventModelStep, types.StepUsage{
		ContextTokens: 12000,
		Breakdown:     &types.ContextBreakdown{Total: 12000},
	}))

	ups := updates(t, &buf)
	if len(ups) != 1 {
		t.Fatalf("期望 1 条用量更新，实际 %d", len(ups))
	}
	if ups[0]["used"] != float64(12000) {
		t.Fatalf("used = %v，期望 12000", ups[0]["used"])
	}
	if ups[0]["size"] != float64(200000) {
		t.Fatalf("size = %v，期望模型窗口 200000（不是本步用量）", ups[0]["size"])
	}
}

func TestProject_UsageFallsBackWhenWindowUnknown(t *testing.T) {
	var buf bytes.Buffer
	conn := acp.NewConn(strings.NewReader(""), &buf)
	a := New(conn, Config{}) // 没有 ContextWindow
	st := newSessionState("sess_1", "/tmp")
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventModelStep, types.StepUsage{ContextTokens: 5000}))

	ups := updates(t, &buf)
	if len(ups) != 1 {
		t.Fatalf("期望 1 条用量更新，实际 %d", len(ups))
	}
	if ups[0]["size"] != float64(defaultContextWindow) {
		t.Fatalf("窗口未知时应回落到 %d，实际 %v", defaultContextWindow, ups[0]["size"])
	}
}

func TestProject_CitationsBecomeSourcesList(t *testing.T) {
	// ACP 没有「角标」概念，正文已经流式发完，只能补一段来源列表。
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")

	a.project(st, event(t, types.EventText, types.DeltaPayload{Text: "答案"}))
	a.project(st, event(t, types.EventCitations, types.CitationsPayload{
		Step: 1,
		Citations: []types.Citation{
			{URL: "https://a.example", Title: "来源 A"},
			{URL: "https://b.example"},
			{URL: "https://a.example", Title: "重复的 A"},
		},
	}))
	a.project(st, event(t, types.EventTurnFinished, types.TurnFinishedPayload{Status: "completed"}))

	ups := updates(t, buf)
	if len(ups) != 2 {
		t.Fatalf("期望正文 + 来源列表共 2 条，实际 %d：%+v", len(ups), ups)
	}
	last := ups[1]["content"].(map[string]any)["text"].(string)
	if !strings.Contains(last, "参考来源") {
		t.Fatalf("缺少来源列表：%q", last)
	}
	if !strings.Contains(last, "https://a.example") || !strings.Contains(last, "https://b.example") {
		t.Fatalf("来源缺失：%q", last)
	}
	// 同一 URL 只列一次。
	if strings.Count(last, "https://a.example") != 1 {
		t.Fatalf("重复 URL 未去重：%q", last)
	}
}

func TestProject_NoCitationsNoExtraChunk(t *testing.T) {
	a, st, buf := newProjector(t)
	st.beginTurn("turn_1")
	a.project(st, event(t, types.EventText, types.DeltaPayload{Text: "答案"}))
	a.project(st, event(t, types.EventTurnFinished, types.TurnFinishedPayload{Status: "completed"}))

	if ups := updates(t, buf); len(ups) != 1 {
		t.Fatalf("没有引用时不应多出内容块：%+v", ups)
	}
}
