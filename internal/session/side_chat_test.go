package session

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestStableForkBoundarySkipsPendingToolCall 覆盖辅助对话的关键前提：
// 父会话正在生成时末尾可能留下「已发出、无结果」的工具调用，边界必须回退到
// 最后一个闭合位置，否则子会话会带着悬空 tool call 请求模型（铁律 2）。
func TestStableForkBoundarySkipsPendingToolCall(t *testing.T) {
	msgs := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("第一问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("第一答")},
		{Role: types.RoleUser, Content: types.NewTextContent("第二问")},
		{
			Role:    types.RoleAssistant,
			Content: types.NewTextContent("调用工具"),
			ToolCalls: []types.ModelToolCall{
				{ID: "call_pending", Name: "read"},
			},
		},
	}

	if got, want := StableForkBoundary(msgs), 3; got != want {
		t.Fatalf("StableForkBoundary = %d, want %d (must drop the half-open tool call)", got, want)
	}
}

// TestStableForkBoundaryAllComplete 覆盖正常已闭合历史：整段都可复制。
func TestStableForkBoundaryAllComplete(t *testing.T) {
	msgs := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("问")},
		{
			Role:      types.RoleAssistant,
			ToolCalls: []types.ModelToolCall{{ID: "call_1", Name: "read"}},
		},
		{Role: types.RoleTool, ToolCallID: "call_1", Content: types.NewTextContent("结果")},
	}
	if got, want := StableForkBoundary(msgs), len(msgs); got != want {
		t.Fatalf("StableForkBoundary = %d, want %d", got, want)
	}
}

// TestStableForkBoundaryProviderExecutedIgnored 覆盖 Provider 端已执行的调用：
// 它们不需要本地 ToolResult，不应把边界往前推。
func TestStableForkBoundaryProviderExecutedIgnored(t *testing.T) {
	executed := true
	msgs := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("问")},
		{
			Role: types.RoleAssistant,
			ToolCalls: []types.ModelToolCall{
				{ID: "call_provider", Name: "web_search", ProviderExecuted: &executed},
			},
		},
	}
	if got, want := StableForkBoundary(msgs), len(msgs); got != want {
		t.Fatalf("StableForkBoundary = %d, want %d (provider-executed calls need no local result)", got, want)
	}
}

// TestForkSideChatSessionIsolatesFromTaskList 覆盖辅助对话的隔离与边界记录：
// TaskType 必须标记为 selection_side_chat、ForkBoundaryCount 等于继承条数、
// 且内容只复制稳定边界之前的消息。
func TestForkSideChatSessionIsolatesFromTaskList(t *testing.T) {
	// NewSessionStore 只写入调用方给的目录，不涉及 AppHome；无需覆盖全局根目录。
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	parent, err := store.CreateSessionWithProject(t.TempDir(), "父任务", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	parent.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("问一")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("答一")},
		{Role: types.RoleUser, Content: types.NewTextContent("问二")},
		{
			Role:      types.RoleAssistant,
			ToolCalls: []types.ModelToolCall{{ID: "call_open", Name: "read"}},
		},
	}
	if err := store.SaveSession(parent); err != nil {
		t.Fatalf("SaveSession(parent): %v", err)
	}

	child, err := store.ForkSideChatSession(parent.ID)
	if err != nil {
		t.Fatalf("ForkSideChatSession: %v", err)
	}
	if child.TaskType != SideChatTaskType {
		t.Fatalf("TaskType = %q, want %q", child.TaskType, SideChatTaskType)
	}
	if child.ForkBoundaryCount != 3 {
		t.Fatalf("ForkBoundaryCount = %d, want 3", child.ForkBoundaryCount)
	}
	if len(child.Messages) != 3 {
		t.Fatalf("child copied %d messages, want 3 (pending tool call excluded)", len(child.Messages))
	}
	if child.ParentSessionID != parent.ID {
		t.Errorf("ParentSessionID = %q, want %q", child.ParentSessionID, parent.ID)
	}
	if child.WorkspacePath != parent.WorkspacePath || child.ProjectID != parent.ProjectID {
		t.Errorf("child must inherit workspace/project: %+v", child)
	}

	// 主任务列表必须排除它（侧栏/项目统计/搜索都用 ListSessions）；
	// 完整列表（内部反查用）仍能看到，用于按 ID 定位与级联清理。
	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for _, m := range metas {
		if m.ID == child.ID {
			t.Fatalf("side chat must not appear in the main task list: %+v", m)
		}
	}

	all, err := store.ListSessionsIncludingSideChats()
	if err != nil {
		t.Fatalf("ListSessionsIncludingSideChats: %v", err)
	}
	found := false
	for _, m := range all {
		if m.ID == child.ID {
			found = true
			if !m.IsSideChat() {
				t.Errorf("side chat meta must report IsSideChat: %+v", m)
			}
		}
	}
	if !found {
		t.Fatal("side chat session missing from the full session list")
	}

	// 父会话必须完全不受影响。
	reloaded, err := store.LoadSession(parent.ID)
	if err != nil {
		t.Fatalf("LoadSession(parent): %v", err)
	}
	if len(reloaded.Messages) != 4 {
		t.Fatalf("parent history mutated: %d messages", len(reloaded.Messages))
	}
}

// TestForkSideChatSessionRefusesEmptyParent 覆盖空父会话：没有可继承内容时
// 明确报错，调用方据此提示用户先发一条消息，而不是创建一个空壳。
func TestForkSideChatSessionRefusesEmptyParent(t *testing.T) {
	// NewSessionStore 只写入调用方给的目录，不涉及 AppHome；无需覆盖全局根目录。
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	parent, err := store.CreateSessionWithProject(t.TempDir(), "空任务", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	if _, err := store.ForkSideChatSession(parent.ID); err == nil {
		t.Fatal("expected error for empty parent session")
	} else if !strings.Contains(err.Error(), "stable boundary") {
		t.Errorf("error should explain the boundary problem, got %v", err)
	}
}

// TestDeleteSessionCascadesSideChats 覆盖父会话删除：
// 辅助对话 child 属于父任务的隐藏附属记录，父会话没了就级联清理，
// 避免库里留下永远没有 UI 入口的孤儿。
func TestDeleteSessionCascadesSideChats(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	parent, err := store.CreateSessionWithProject(t.TempDir(), "父任务", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	parent.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("父问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
	}
	if err := store.SaveSession(parent); err != nil {
		t.Fatalf("SaveSession(parent): %v", err)
	}
	child, err := store.ForkSideChatSession(parent.ID)
	if err != nil {
		t.Fatalf("ForkSideChatSession: %v", err)
	}

	if err := store.DeleteSession(parent.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := store.LoadSession(child.ID); err == nil {
		t.Fatal("deleting the parent must cascade-delete the side chat child")
	}
}
