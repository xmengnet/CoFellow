package ui

// inline_edit_source_index_test.go：回归「刚跑完的一轮，点编辑改完发不出去；
// 切到别的会话再回来就正常」。
//
// 根因是两套历史的下标被混用了：
//   - onSubmissionFinished 里 turnStart/末条下标都取自 Outcome.History，
//     那是**请求历史**：开头多了系统提示词（压缩后还多一条摘要）；
//   - 而 SourceIndex 的消费方（编辑/重试/删除/分支）索引的是
//     CurrentSession.Messages，即**落盘 transcript**，里面既没有系统提示词
//     也没有压缩摘要。
//
// 于是刚跑完那轮的用户消息 SourceIndex 恒偏大，编辑时
// `Messages[SourceIndex].Role != RoleUser` 直接判失败；切会话会走 hydrate，
// 下标按 transcript 重算，于是「又好了」。
//
// 失败路径还只写 StatusMessage —— 它当前没有任何渲染出口，用户看到的是
// 「点了保存什么也没发生」。

import (
	"testing"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
)

// TestOnSubmissionFinished_SourceIndexUsesTranscriptSpace 验证收尾写回的
// SourceIndex 落在 transcript 空间，而不是请求历史空间。
func TestOnSubmissionFinished_SourceIndexUsesTranscriptSpace(t *testing.T) {
	app, _, sess, disp, _ := setupInlineEditFixture(t)

	const ref = "ref_transcript_space"
	app.onSubmissionStarted(sess.ID, agentservice.Submission{
		SessionID:   sess.ID,
		ClientRef:   ref,
		DisplayText: "第二轮问题",
		Content:     types.NewTextContent("第二轮问题"),
	})

	// transcript 是落盘的历史：只有真实对话，没有 system。
	transcript := []types.ModelMessage{
		{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent("第一轮问题")},
		{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("第一轮回答")},
		{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent("第二轮问题")},
		{ID: "m3", Role: types.RoleAssistant, Content: types.NewTextContent("第二轮回答")},
	}
	// 请求历史 = 系统提示词 + transcript（TurnLoop 在首轮把 system 插到最前）。
	requestHistory := append([]types.ModelMessage{
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("system prompt")},
	}, transcript...)

	app.onSubmissionFinished(sess.ID, agentservice.Submission{
		SessionID: sess.ID,
		ClientRef: ref,
	}, agentservice.TurnDone{
		Outcome:       agentsession.TurnOutcome{History: requestHistory},
		HistoryBefore: transcript[:3],
		HistoryAfter:  transcript,
	})
	disp.Drain()

	app.mu.Lock()
	var userMsg *ChatMessageItem
	for _, m := range app.Messages {
		if m.Role == types.RoleUser && m.Text == "第二轮问题" {
			userMsg = m
		}
	}
	app.mu.Unlock()
	if userMsg == nil {
		t.Fatal("second-round user message missing from view")
	}

	if userMsg.SourceIndex < 0 || userMsg.SourceIndex >= len(transcript) {
		t.Fatalf("SourceIndex %d out of transcript range 0..%d", userMsg.SourceIndex, len(transcript)-1)
	}
	if got := transcript[userMsg.SourceIndex]; got.Role != types.RoleUser ||
		got.Content.PlainText() != "第二轮问题" {
		t.Fatalf("SourceIndex %d points at %s(%q), want the second-round user message",
			userMsg.SourceIndex, got.Role, got.Content.PlainText())
	}
}

// TestCommitMessageEdit_AfterFinishedTurnRegenerates 直接走真实按钮路径的
// 能力前提：刚跑完的那一轮必须能编辑并重新生成。
func TestCommitMessageEdit_AfterFinishedTurnRegenerates(t *testing.T) {
	app, _, sess, disp, _ := setupInlineEditFixture(t)

	const ref = "ref_edit_after_finish"
	app.onSubmissionStarted(sess.ID, agentservice.Submission{
		SessionID:   sess.ID,
		ClientRef:   ref,
		DisplayText: "第二轮问题",
		Content:     types.NewTextContent("第二轮问题"),
	})

	transcript := []types.ModelMessage{
		{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent("第一轮问题")},
		{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("第一轮回答")},
		{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent("第二轮问题")},
		{ID: "m3", Role: types.RoleAssistant, Content: types.NewTextContent("第二轮回答")},
	}
	requestHistory := append([]types.ModelMessage{
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("system prompt")},
	}, transcript...)

	app.onSubmissionFinished(sess.ID, agentservice.Submission{
		SessionID: sess.ID,
		ClientRef: ref,
	}, agentservice.TurnDone{
		Outcome:       agentsession.TurnOutcome{History: requestHistory},
		HistoryBefore: transcript[:3],
		HistoryAfter:  transcript,
	})
	disp.Drain()

	app.mu.Lock()
	var target *ChatMessageItem
	for _, m := range app.Messages {
		if m.Role == types.RoleUser && m.Text == "第二轮问题" {
			target = m
		}
	}
	app.mu.Unlock()
	if target == nil {
		t.Fatal("second-round user message missing from view")
	}
	if !app.canEditUserMessage(target) {
		t.Fatal("the just-finished turn must stay editable")
	}

	app.mu.Lock()
	target.EditText = "改写后的问题"
	app.mu.Unlock()

	app.commitMessageEdit(target)
	waitForTurnIdlePumping(t, app, disp.Drain)

	app.mu.Lock()
	defer app.mu.Unlock()
	// 编辑的是第二轮：截断后应保留第一轮，再把改写内容作为新一轮重新执行。
	var rewritten *ChatMessageItem
	lastRole := types.RoleSystem
	for _, m := range app.Messages {
		if m.Role == types.RoleUser && m.Text == "改写后的问题" {
			rewritten = m
		}
		lastRole = m.Role
	}
	if rewritten == nil {
		t.Fatalf("edit did not rewrite + resubmit the message, messages=%+v", app.Messages)
	}
	if rewritten.SourceIndex < 0 {
		t.Fatalf("rewritten message has no transcript index: %+v", rewritten)
	}
	if lastRole != types.RoleAssistant {
		t.Fatalf("edit must re-run the turn, last message role = %s", lastRole)
	}
	// 旧内容不能残留：它已被截断重发。
	for _, m := range app.Messages {
		if m.Role == types.RoleUser && m.Text == "第二轮问题" {
			t.Fatal("old second-round message should be truncated away")
		}
	}
}

// TestOnSubmissionFinished_UsesKernelTurnStartID 验证内核给出的
// TurnStartMessageID 优先于任何下标推算：即便请求历史比 transcript 多出
// 系统提示词 + 压缩摘要 + synthetic 公告三条，定位依然精确。
func TestOnSubmissionFinished_UsesKernelTurnStartID(t *testing.T) {
	app, _, sess, disp, _ := setupInlineEditFixture(t)

	const ref = "ref_kernel_anchor"
	app.onSubmissionStarted(sess.ID, agentservice.Submission{
		SessionID:   sess.ID,
		ClientRef:   ref,
		DisplayText: "第二轮问题",
		Content:     types.NewTextContent("第二轮问题"),
	})

	// transcript：真实落盘的历史（无 system、无摘要）。
	transcript := []types.ModelMessage{
		{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent("第一轮问题")},
		{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("第一轮回答")},
		{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent("第二轮问题")},
		{ID: "m3", Role: types.RoleAssistant, Content: types.NewTextContent("第二轮回答")},
	}
	// 请求历史：摘要 + 系统提示词 + transcript + synthetic 公告。
	requestHistory := []types.ModelMessage{
		{ID: "summary", Role: types.RoleSystem, Content: types.NewTextContent("compact summary"), CompactSummary: true},
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("system prompt")},
	}
	requestHistory = append(requestHistory, transcript...)
	requestHistory = append(requestHistory, types.ModelMessage{
		ID: "notice", Role: types.RoleUser, Content: types.NewTextContent("[System Note] 公告"), Synthetic: true,
	})

	app.onSubmissionFinished(sess.ID, agentservice.Submission{
		SessionID: sess.ID,
		ClientRef: ref,
	}, agentservice.TurnDone{
		Outcome:            agentsession.TurnOutcome{History: requestHistory},
		HistoryBefore:      transcript[:3],
		HistoryAfter:       transcript,
		TurnStartMessageID: "m2",
	})
	disp.Drain()

	app.mu.Lock()
	defer app.mu.Unlock()
	var userMsg *ChatMessageItem
	for _, m := range app.Messages {
		if m.Role == types.RoleUser && m.Text == "第二轮问题" {
			userMsg = m
		}
	}
	if userMsg == nil {
		t.Fatal("second-round user message missing from view")
	}
	if userMsg.SourceID != "m2" {
		t.Fatalf("SourceID = %q, want m2 (kernel anchor)", userMsg.SourceID)
	}
	// 关键：SourceIndex 必须指向 transcript 里的 m2，而不是请求历史的第 4 位。
	if userMsg.SourceIndex != 2 {
		t.Fatalf("SourceIndex = %d, want 2 (transcript space)", userMsg.SourceIndex)
	}
	if got := app.transcriptIndexOf(userMsg); got != 2 {
		t.Fatalf("transcriptIndexOf = %d, want 2", got)
	}
}

// TestTranscriptIndexOf_PrefersIDOverIndex 验证 ID 优先于已漂移的下标。
func TestTranscriptIndexOf_PrefersIDOverIndex(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "ID 定位测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent("q2")},
	}
	app.CurrentSession = sess

	app.mu.Lock()
	defer app.mu.Unlock()

	// 下标指向 m0，但 ID 是 m2：以 ID 为准。
	drifted := &ChatMessageItem{ID: 1, Role: types.RoleUser, Text: "q2", SourceIndex: 0, SourceID: "m2"}
	if got := app.transcriptIndexOf(drifted); got != 2 {
		t.Fatalf("transcriptIndexOf = %d, want 2 (ID wins over stale index)", got)
	}

	// ID 不在历史里时明确失败，不能回退到会指向错误消息的下标。
	missing := &ChatMessageItem{ID: 2, Role: types.RoleUser, Text: "gone", SourceIndex: 0, SourceID: "m404"}
	if got := app.transcriptIndexOf(missing); got != -1 {
		t.Fatalf("transcriptIndexOf = %d, want -1 for unknown ID", got)
	}

	// 没有 ID 的旧数据仍能按索引 + 角色定位。
	legacy := &ChatMessageItem{ID: 3, Role: types.RoleUser, Text: "q1", SourceIndex: 0}
	if got := app.transcriptIndexOf(legacy); got != 0 {
		t.Fatalf("transcriptIndexOf = %d, want 0 for legacy item", got)
	}
}
