package session

import (
	"liyp.cc/cofellow/internal/core/types"
	"os"
	"testing"
	"time"
)

func TestSessionStore_Lifecycle(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "cofellow-session-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	store, err := NewSessionStore(tmpDir)
	if err != nil {
		t.Fatalf("failed to create session store: %v", err)
	}

	// 1. 创建会话 1
	sess1, err := store.CreateSession("/home/user/projectA", "First Refactoring Task")
	if err != nil {
		t.Fatalf("CreateSession 1 failed: %v", err)
	}
	if sess1.ID == "" || sess1.Title != "First Refactoring Task" {
		t.Fatalf("unexpected sess1 properties: %+v", sess1)
	}

	// 追加消息并保存
	sess1.Messages = append(sess1.Messages, types.ModelMessage{
		Role: types.RoleUser,
		Content: types.ModelMessageContent{
			IsText: true,
			Text:   "Please check main.go",
		},
	})
	if err := store.SaveSession(sess1); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	// 2. 创建会话 2 (间隔一小段时间以测试排序)
	time.Sleep(5 * time.Millisecond)
	sess2, err := store.CreateSession("/home/user/projectB", "Second Debugging Task")
	if err != nil {
		t.Fatalf("CreateSession 2 failed: %v", err)
	}

	// 3. 读取会话 1 并验证
	loaded1, err := store.LoadSession(sess1.ID)
	if err != nil {
		t.Fatalf("LoadSession failed: %v", err)
	}
	if len(loaded1.Messages) != 1 || loaded1.Messages[0].Content.Text != "Please check main.go" {
		t.Fatalf("loaded session content mismatch: %+v", loaded1)
	}

	// 4. 列出所有会话，验证按最新更新时间倒序
	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(metas) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(metas))
	}
	// sess2 是最新创建的，应排在首位
	if metas[0].ID != sess2.ID {
		t.Fatalf("expected latest session %s at index 0, got %s", sess2.ID, metas[0].ID)
	}

	// 5. 测试 Rename 和 TogglePin
	if err := store.RenameSession(sess1.ID, "Renamed Task 1"); err != nil {
		t.Fatalf("RenameSession failed: %v", err)
	}
	pinned, err := store.TogglePinSession(sess1.ID)
	if err != nil || !pinned {
		t.Fatalf("TogglePinSession failed: pinned=%v, err=%v", pinned, err)
	}

	// 验证置顶后 sess1 排在首位
	metasAfterPin, err := store.ListSessions()
	if err != nil || len(metasAfterPin) != 2 || metasAfterPin[0].ID != sess1.ID || metasAfterPin[0].Title != "Renamed Task 1" {
		t.Fatalf("expected pinned sess1 to be first, got: %+v", metasAfterPin)
	}

	// 6. 测试带项目归属的新建与分组更新
	sess3, err := store.CreateSessionWithProject("/home/user/projectC", "Project C Task", "ProjectC", "Core")
	if err != nil {
		t.Fatalf("CreateSessionWithProject failed: %v", err)
	}
	if sess3.ProjectID != "ProjectC" || sess3.GroupID != "Core" {
		t.Fatalf("unexpected project/group: %+v", sess3)
	}

	if err := store.UpdateSessionProjectAndGroup(sess3.ID, "ProjectC", "NewGroup"); err != nil {
		t.Fatalf("UpdateSessionProjectAndGroup failed: %v", err)
	}
	loaded3, _ := store.LoadSession(sess3.ID)
	if loaded3.GroupID != "NewGroup" {
		t.Fatalf("expected GroupID NewGroup, got %s", loaded3.GroupID)
	}

	// 7. 删除会话 1 并验证
	if err := store.DeleteSession(sess1.ID); err != nil {
		t.Fatalf("DeleteSession failed: %v", err)
	}
	remaining, _ := store.ListSessions()
	if len(remaining) != 2 {
		t.Fatalf("unexpected remaining count after delete: %d", len(remaining))
	}
}

func TestSessionStore_ForkSession(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	src, err := store.CreateSessionWithProject("/tmp/project", "源任务", "proj", "对话")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	// 模拟 worktree 会话：执行目录是 worktree cwd，项目身份是源仓库。
	src.WorkspacePath = "/tmp/project/.cofellow/worktrees/ab12/project"
	src.ProjectRoot = "/tmp/project"
	src.WorktreeRoot = src.WorkspacePath
	src.WorktreeLog = "[info] worktree created"
	src.KnowledgeBaseIDs = []string{"kb1"}
	src.ProviderID = "prov"
	src.ModelID = "model"
	src.ReasoningLevel = "high"
	src.PermissionMode = "acceptEdits"
	src.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "system prompt"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "原始问题"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "我来执行"},
			ToolCalls: []types.ModelToolCall{
				{ID: "call_1", Name: "bash", Input: []byte(`{"command":"pwd"}`)},
			},
		},
		{Role: types.RoleTool, ToolCallID: "call_1", Content: types.ModelMessageContent{IsText: true, Text: "/tmp/project"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "完成"}},
	}
	if err := store.SaveSession(src); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	branch, err := store.ForkSession(src.ID, 4, "")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if branch.ParentSessionID != src.ID {
		t.Fatalf("parentSessionId = %q, want %q", branch.ParentSessionID, src.ID)
	}
	if branch.Title != "分支 · 源任务" {
		t.Fatalf("title = %q, want 分支 · 源任务", branch.Title)
	}
	if branch.WorkspacePath != src.WorkspacePath || branch.ProjectID != src.ProjectID || branch.GroupID != src.GroupID {
		t.Fatalf("fork did not inherit workspace/project/group: %+v", branch)
	}
	// 项目身份与 worktree 标识必须继承（对齐原版 buildForkedSessionInput 默认分支）；
	// 创建日志属于父会话，不继承。
	if branch.ProjectRoot != src.ProjectRoot || branch.WorktreeRoot != src.WorktreeRoot {
		t.Fatalf("fork did not inherit worktree placement: ProjectRoot=%q WorktreeRoot=%q", branch.ProjectRoot, branch.WorktreeRoot)
	}
	if branch.WorktreeLog != "" {
		t.Fatalf("WorktreeLog = %q, want empty", branch.WorktreeLog)
	}
	if branch.ProviderID != src.ProviderID || branch.ModelID != src.ModelID ||
		branch.ReasoningLevel != src.ReasoningLevel || branch.PermissionMode != src.PermissionMode {
		t.Fatalf("fork did not inherit execution preferences: %+v", branch)
	}
	if len(branch.KnowledgeBaseIDs) != 1 || branch.KnowledgeBaseIDs[0] != "kb1" {
		t.Fatalf("KnowledgeBaseIDs = %v, want [kb1]", branch.KnowledgeBaseIDs)
	}
	if len(branch.Messages) != 5 {
		t.Fatalf("fork copied %d messages, want 5", len(branch.Messages))
	}
	if branch.Messages[3].Role != types.RoleTool || branch.Messages[3].ToolCallID != "call_1" {
		t.Fatalf("tool result not copied: %+v", branch.Messages[3])
	}

	// 子会话必须是深拷贝：改子会话消息不能影响源会话对象。
	cloned, err := cloneMessages(src.Messages)
	if err != nil {
		t.Fatalf("cloneMessages: %v", err)
	}
	cloned[1].Content.Text = "被改写的副本"
	if src.Messages[1].Content.Text != "原始问题" {
		t.Fatal("cloneMessages returned a shallow copy")
	}

	// fork 点落在悬空的 assistant(toolCalls) 上必须拒绝。
	if _, err := store.ForkSession(src.ID, 2, ""); err == nil {
		t.Fatal("expected ForkSession to reject a prefix with pending tool calls")
	}
	if _, err := store.ForkSession(src.ID, -1, ""); err == nil {
		t.Fatal("expected ForkSession to reject a negative boundary")
	}
	if _, err := store.ForkSession(src.ID, len(src.Messages), ""); err == nil {
		t.Fatal("expected ForkSession to reject an out-of-range boundary")
	}

	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	found := false
	for _, meta := range metas {
		if meta.ID == branch.ID {
			found = true
			if meta.ParentSessionID != src.ID {
				t.Fatalf("SessionMeta parentSessionId = %q, want %q", meta.ParentSessionID, src.ID)
			}
			if meta.MessageCount != 5 {
				t.Fatalf("SessionMeta messageCount = %d, want 5", meta.MessageCount)
			}
		}
	}
	if !found {
		t.Fatal("forked session not listed")
	}
}

// TestSessionStore_ForkSessionWithPlacement 验证 JSON store 的「在新 worktree 中分叉」：
// 放置覆盖写到子会话，与 SQLite 版同一口径。
func TestSessionStore_ForkSessionWithPlacement(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	src, err := store.CreateSession("/repo", "普通任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	src.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "问题"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "回答"}},
	}
	if err := store.SaveSession(src); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	placement := ForkPlacement{
		WorkspacePath: "/repo/.cofellow/worktrees/ab12/repo",
		ProjectRoot:   "/repo",
		WorktreeRoot:  "/repo/.cofellow/worktrees/ab12/repo",
		WorktreeLog:   "[info] worktree created",
	}
	branch, err := store.ForkSessionWithPlacement(src.ID, 1, "", placement)
	if err != nil {
		t.Fatalf("ForkSessionWithPlacement: %v", err)
	}
	if branch.WorkspacePath != placement.WorkspacePath || branch.ProjectRoot != placement.ProjectRoot ||
		branch.WorktreeRoot != placement.WorktreeRoot || branch.WorktreeLog != placement.WorktreeLog {
		t.Fatalf("placement not applied: %+v", branch)
	}

	reloaded, err := store.LoadSession(branch.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if reloaded.WorkspacePath != placement.WorkspacePath || reloaded.ProjectRoot != placement.ProjectRoot ||
		reloaded.WorktreeRoot != placement.WorktreeRoot || reloaded.WorktreeLog != placement.WorktreeLog {
		t.Fatalf("持久化后放置信息丢失: %+v", reloaded)
	}
}
