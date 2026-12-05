package ui

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 本文件回归「子智能体详情退回摘要视图后不自动恢复」的缺陷：
// 记录器异步落盘，打开面板那一刻子会话可能还没写进库；一次未命中若
// 永久停留在兜底视图，用户会看到「明明有完整对话，却只显示实例 ID/任务」。

// newSubagentLookupApp 建一个带真实 SQLite 会话库的应用（空库，便于先失败后成功）。
func newSubagentLookupApp(t *testing.T) (*ChatApp, *session.SqliteSessionStore, *session.Session) {
	t.Helper()
	store, err := session.NewSqliteSessionStore(t.TempDir() + "/db.sqlite")
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	parent, err := store.CreateSession(t.TempDir(), "父会话")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	app := NewChatApp(nil, store, nil, func(fn func()) { fn() })
	app.mu.Lock()
	app.CurrentSession = parent
	app.Service = service.New(service.Deps{Store: store})
	app.mu.Unlock()
	return app, store, parent
}

// seedSubagentSession 在库里造一条属于父会话的子会话（含一条 user + 一条 assistant）。
func seedSubagentSession(t *testing.T, store *session.SqliteSessionStore, parent *session.Session, agentID, toolCallID string) *session.Session {
	t.Helper()
	child, err := store.CreateSession(t.TempDir(), "子会话任务")
	if err != nil {
		t.Fatalf("CreateSession(child): %v", err)
	}
	child.TaskType = session.SubagentTaskType
	child.ParentSessionID = parent.ID
	child.SubagentID = agentID
	child.ParentToolCallID = toolCallID
	child.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("调研一下")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("已经查完了。")},
	}
	if err := store.SaveSession(child); err != nil {
		t.Fatalf("SaveSession(child): %v", err)
	}
	return child
}

// TestOpenSubagentTabSelfHealsWhenChildSessionAppearsLater 是缺陷的回归：
// 打开面板时子会话尚未落盘 → 兜底视图 → 子会话出现后自愈重试切回对话视图。
func TestOpenSubagentTabSelfHealsWhenChildSessionAppearsLater(t *testing.T) {
	const agentID = "agent_late"
	const toolCallID = "call_late"

	app, store, parent := newSubagentLookupApp(t)

	tool := &ToolDisplayItem{
		ToolCallID: toolCallID,
		ToolName:   "Agent",
		Input:      `{"description":"调研 Cherry Studio","subagent_type":"explore","prompt":"调研…"}`,
		State:      types.ToolStateCompleted,
	}

	// 第一次打开：库中还没有子会话。
	app.OpenSubagentTab(tool)
	app.mu.Lock()
	if len(app.SidePaneTabs) != 1 {
		app.mu.Unlock()
		t.Fatalf("tabs = %d, want 1", len(app.SidePaneTabs))
	}
	data, _ := app.SidePaneTabs[0].Data.(*SubagentTabData)
	app.mu.Unlock()
	if data == nil {
		t.Fatal("tab data is nil")
	}
	if data.ChildSessionID != "" || len(data.Messages) != 0 {
		t.Fatalf("expected fallback at first open, got child=%q msgs=%d", data.ChildSessionID, len(data.Messages))
	}
	if data.ParentSessionID != parent.ID {
		t.Errorf("ParentSessionID = %q, want %q", data.ParentSessionID, parent.ID)
	}
	if data.childLookupAttempts == 0 {
		t.Fatal("first miss must schedule a retry, otherwise it stays in fallback forever")
	}

	// 记录器随后落盘（模拟异步写入完成）。
	child := seedSubagentSession(t, store, parent, agentID, toolCallID)

	// 渲染触发自愈：这里直接把退避时间拨到过去，等价于「等待到期后重绘」。
	data.nextChildLookup = time.Now().Add(-time.Second)
	app.retrySubagentChildLookup(data)

	if data.ChildSessionID != child.ID {
		t.Fatalf("ChildSessionID = %q, want %q", data.ChildSessionID, child.ID)
	}
	if len(data.Messages) == 0 {
		t.Fatal("hydrated messages are empty: page would keep rendering the fallback")
	}
	if !messageTextContains(data.Messages, "已经查完了。") {
		t.Error("hydrated messages lost the subagent reply")
	}
}

// TestRetrySubagentChildLookupStopsAfterMaxAttempts 验证旧数据不会无限打库：
// 重试次数用尽后不再安排新的查询时间点。
func TestRetrySubagentChildLookupStopsAfterMaxAttempts(t *testing.T) {
	app, _, _ := newSubagentLookupApp(t)

	data := &SubagentTabData{ParentSessionID: "missing", lookupAgentID: "agent_none"}
	for i := 0; i < maxChildLookupAttempts; i++ {
		data.scheduleChildLookup()
	}
	attempts := data.childLookupAttempts
	if attempts != maxChildLookupAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, maxChildLookupAttempts)
	}

	// 到期后重试一次：仍然查不到，也不应再累加次数。
	data.nextChildLookup = time.Now().Add(-time.Second)
	app.retrySubagentChildLookup(data)
	if data.childLookupAttempts != attempts {
		t.Errorf("attempts grew past the cap: %d -> %d", attempts, data.childLookupAttempts)
	}
}

// TestChildLookupBackoffGrowsAndCaps 验证退避序列单调递增且有上限。
func TestChildLookupBackoffGrowsAndCaps(t *testing.T) {
	prev := childLookupBackoff(1)
	if prev <= 0 {
		t.Fatalf("first backoff = %v, want > 0", prev)
	}
	for i := 2; i <= 12; i++ {
		d := childLookupBackoff(i)
		if d < prev {
			t.Fatalf("backoff decreased at attempt %d: %v < %v", i, d, prev)
		}
		if d > 30*time.Second {
			t.Fatalf("backoff exceeded cap at attempt %d: %v", i, d)
		}
		prev = d
	}
}

// messageTextContains 判断 hydrate 后的消息里是否含指定正文。
func messageTextContains(msgs []*ChatMessageItem, want string) bool {
	for _, m := range msgs {
		if m == nil {
			continue
		}
		if strings.Contains(m.Text, want) {
			return true
		}
	}
	return false
}

// TestRetrySubagentChildLookupWaitsForFirstMessages 验证第二种瞬时未命中：
// 子会话已经建好但记录器还没写快照（3s 间隔），此时不能停在兜底视图，
// 要等消息出现后自愈。
func TestRetrySubagentChildLookupWaitsForFirstMessages(t *testing.T) {
	app, store, parent := newSubagentLookupApp(t)

	// 先造一条子会话，但消息为空（记录器 Start 后、Append 之前的窗口）。
	child, err := store.CreateSession(t.TempDir(), "子会话任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	child.TaskType = session.SubagentTaskType
	child.ParentSessionID = parent.ID
	child.SubagentID = "agent_empty"
	child.Messages = nil
	if err := store.SaveSession(child); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	data := &SubagentTabData{
		ParentSessionID:  parent.ID,
		lookupAgentID:    "agent_empty",
		lookupToolCallID: "call_empty",
	}
	data.scheduleChildLookup()
	data.nextChildLookup = time.Now().Add(-time.Second)

	app.retrySubagentChildLookup(data)

	if data.ChildSessionID != child.ID {
		t.Fatalf("ChildSessionID = %q, want %q", data.ChildSessionID, child.ID)
	}
	if len(data.Messages) != 0 {
		t.Fatalf("messages = %d, want 0 (nothing written yet)", len(data.Messages))
	}
	// 关键：必须继续重试，而不是认为「查到会话 ID 就完事了」。
	if data.nextChildLookup.IsZero() || !data.nextChildLookup.After(time.Now()) {
		t.Fatal("empty transcript must keep the retry loop alive")
	}

	// 记录器写入第一批消息后再到期重试：应切换到对话视图。
	loaded, err := store.LoadSession(child.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	loaded.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("调研一下")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("第一批结果")},
	}
	if err := store.SaveSession(loaded); err != nil {
		t.Fatalf("SaveSession(messages): %v", err)
	}

	data.nextChildLookup = time.Now().Add(-time.Second)
	app.retrySubagentChildLookup(data)
	if len(data.Messages) == 0 {
		t.Fatal("still empty after transcripts were persisted")
	}
	if !messageTextContains(data.Messages, "第一批结果") {
		t.Error("hydrated messages lost the subagent output")
	}
}
