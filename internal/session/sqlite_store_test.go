package session

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

func TestSqliteSessionStore_Lifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sessions.db")

	store, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore failed: %v", err)
	}
	defer store.Close()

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

	// 2. 创建会话 2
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

	// 7. 测试未读与归档标记
	if err := store.SetSessionUnread(sess3.ID, true); err != nil {
		t.Fatalf("SetSessionUnread failed: %v", err)
	}
	loaded3Unread, _ := store.LoadSession(sess3.ID)
	if !loaded3Unread.Unread {
		t.Fatalf("expected Unread = true")
	}

	if err := store.SetSessionArchived(sess3.ID, true); err != nil {
		t.Fatalf("SetSessionArchived failed: %v", err)
	}
	loaded3Archived, _ := store.LoadSession(sess3.ID)
	if !loaded3Archived.Archived {
		t.Fatalf("expected Archived = true")
	}

	// 8. 级联删除测试：验证 session 被删除时，messages 自动级联清理
	if err := store.DeleteSession(sess1.ID); err != nil {
		t.Fatalf("DeleteSession failed: %v", err)
	}
	remaining, _ := store.ListSessions()
	if len(remaining) != 2 {
		t.Fatalf("unexpected remaining count after delete: %d", len(remaining))
	}

	var msgCount int
	err = store.DB().QueryRow("SELECT COUNT(*) FROM messages WHERE session_id = ?", sess1.ID).Scan(&msgCount)
	if err != nil {
		t.Fatalf("check orphaned messages: %v", err)
	}
	if msgCount != 0 {
		t.Fatalf("expected 0 orphaned messages after delete, got %d", msgCount)
	}

	// 9. 测试会话专属执行偏好（模型/模式）的持久化与读取
	planTrue := true
	sess3.ProviderID = "openai"
	sess3.ModelID = "gpt-5"
	sess3.ReasoningLevel = "high"
	sess3.PermissionMode = "guarded"
	sess3.PlanEnabled = &planTrue
	if err := store.SaveSession(sess3); err != nil {
		t.Fatalf("SaveSession with execution config failed: %v", err)
	}

	loadedSess3, err := store.LoadSession(sess3.ID)
	if err != nil {
		t.Fatalf("LoadSession failed: %v", err)
	}
	if loadedSess3.ProviderID != "openai" || loadedSess3.ModelID != "gpt-5" || loadedSess3.ReasoningLevel != "high" ||
		loadedSess3.PermissionMode != "guarded" || loadedSess3.PlanEnabled == nil || !*loadedSess3.PlanEnabled {
		t.Fatalf("loaded execution config mismatch: %+v", loadedSess3)
	}

	// 验证 ListSessions 元数据也携带了这些字段
	metaList, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	found := false
	for _, m := range metaList {
		if m.ID == sess3.ID {
			found = true
			if m.ProviderID != "openai" || m.ModelID != "gpt-5" || m.ReasoningLevel != "high" ||
				m.PermissionMode != "guarded" || m.PlanEnabled == nil || !*m.PlanEnabled {
				t.Fatalf("meta execution config mismatch: %+v", m)
			}
		}
	}
	if !found {
		t.Fatalf("expected to find sess3 in ListSessions")
	}
}

func TestSqliteSessionStore_RecordTurnUsage(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sessions.db")

	store, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession("/tmp", "Usage Task")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	rec1 := types.TurnUsageRecord{
		InputTokens:  100,
		OutputTokens: 50,
		CachedTokens: 10,
		TotalTokens:  150,
	}
	if err := store.RecordTurnUsage(sess.ID, rec1); err != nil {
		t.Fatalf("RecordTurnUsage 1 failed: %v", err)
	}

	rec2 := types.TurnUsageRecord{
		InputTokens:  200,
		OutputTokens: 80,
		CachedTokens: 20,
		TotalTokens:  280,
	}
	if err := store.RecordTurnUsage(sess.ID, rec2); err != nil {
		t.Fatalf("RecordTurnUsage 2 failed: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.TurnUsages) != 2 {
		t.Fatalf("expected 2 turn usages, got %d", len(loaded.TurnUsages))
	}
	if loaded.Usage == nil || loaded.Usage.TotalTokens != (150+280) {
		t.Fatalf("expected TotalTokens = 430, got %+v", loaded.Usage)
	}
}

func TestSqliteSessionStore_ForkSession(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sessions.db")

	store, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	src, err := store.CreateSessionWithProject("/tmp/project", "源任务", "proj", "对话")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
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
	if len(branch.Messages) != 5 {
		t.Fatalf("expected 5 messages, got %d", len(branch.Messages))
	}
}

// TestSqliteSessionStore_ForkSession_WorktreePlacement 验证分支继承父会话的
// 项目身份与 worktree 标识（对齐原版 buildForkedSessionInput 默认分支）。
//
// 回归背景：ForkSession 曾只复制 WorkspacePath/ProjectID，漏掉 ProjectRoot，
// 导致内核按 worktree 目录推导记忆库 hash，分支会话看到一份空白记忆。
func TestSqliteSessionStore_ForkSession_WorktreePlacement(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := NewSqliteSessionStore(filepath.Join(tmpDir, "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	src, err := store.CreateSessionWithProject("/repo/.cofellow/worktrees/ab12/repo", "worktree 任务", "proj", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	src.ProjectRoot = "/repo"
	src.WorktreeRoot = "/repo/.cofellow/worktrees/ab12/repo"
	src.WorktreeLog = "[info] worktree created"
	src.KnowledgeBaseIDs = []string{"kb1", "kb2"}
	src.ProviderID = "prov"
	src.ModelID = "model"
	src.ReasoningLevel = "high"
	src.PermissionMode = "acceptEdits"
	planEnabled := true
	src.PlanEnabled = &planEnabled
	src.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "问题"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "回答"}},
	}
	if err := store.SaveSession(src); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	branch, err := store.ForkSession(src.ID, 1, "")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if branch.ProjectRoot != src.ProjectRoot {
		t.Fatalf("ProjectRoot = %q, want %q", branch.ProjectRoot, src.ProjectRoot)
	}
	if branch.WorktreeRoot != src.WorktreeRoot {
		t.Fatalf("WorktreeRoot = %q, want %q", branch.WorktreeRoot, src.WorktreeRoot)
	}
	if branch.WorktreeLog != "" {
		t.Fatalf("WorktreeLog = %q, want empty（创建日志属于父会话，原版默认 fork 不产生创建卡）", branch.WorktreeLog)
	}
	if branch.ProviderID != src.ProviderID || branch.ModelID != src.ModelID ||
		branch.ReasoningLevel != src.ReasoningLevel || branch.PermissionMode != src.PermissionMode {
		t.Fatalf("执行偏好未继承: %+v", branch)
	}
	if branch.PlanEnabled == nil || !*branch.PlanEnabled {
		t.Fatalf("PlanEnabled 未继承")
	}
	if len(branch.KnowledgeBaseIDs) != 2 || branch.KnowledgeBaseIDs[0] != "kb1" {
		t.Fatalf("KnowledgeBaseIDs = %v, want [kb1 kb2]", branch.KnowledgeBaseIDs)
	}
	// 切片必须深拷贝：改分支不能影响父会话。
	branch.KnowledgeBaseIDs[0] = "mutated"
	if src.KnowledgeBaseIDs[0] != "kb1" {
		t.Fatalf("KnowledgeBaseIDs 与父会话共享底层数组")
	}

	// 重新加载验证持久化（sqlite 列）。
	reloaded, err := store.LoadSession(branch.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if reloaded.ProjectRoot != src.ProjectRoot || reloaded.WorktreeRoot != src.WorktreeRoot {
		t.Fatalf("持久化后放置信息丢失: ProjectRoot=%q WorktreeRoot=%q", reloaded.ProjectRoot, reloaded.WorktreeRoot)
	}
}

// TestSqliteSessionStore_ForkSessionWithPlacement 验证「在新 worktree 中分叉」：
// 放置覆盖写到子会话，项目身份仍是源仓库（记忆库不随 worktree 分裂）。
func TestSqliteSessionStore_ForkSessionWithPlacement(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := NewSqliteSessionStore(filepath.Join(tmpDir, "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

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
	if branch.WorkspacePath != placement.WorkspacePath {
		t.Fatalf("WorkspacePath = %q, want %q", branch.WorkspacePath, placement.WorkspacePath)
	}
	if branch.ProjectRoot != placement.ProjectRoot {
		t.Fatalf("ProjectRoot = %q, want %q", branch.ProjectRoot, placement.ProjectRoot)
	}
	if branch.WorktreeRoot != placement.WorktreeRoot {
		t.Fatalf("WorktreeRoot = %q, want %q", branch.WorktreeRoot, placement.WorktreeRoot)
	}
	if branch.WorktreeLog != placement.WorktreeLog {
		t.Fatalf("WorktreeLog = %q, want %q", branch.WorktreeLog, placement.WorktreeLog)
	}

	// 重新加载验证持久化。
	reloaded, err := store.LoadSession(branch.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if reloaded.WorkspacePath != placement.WorkspacePath || reloaded.ProjectRoot != placement.ProjectRoot ||
		reloaded.WorktreeRoot != placement.WorktreeRoot || reloaded.WorktreeLog != placement.WorktreeLog {
		t.Fatalf("持久化后放置信息丢失: %+v", reloaded)
	}
}

func TestSqliteSessionStore_SearchBodies(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sessions.db")

	store, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession("/tmp", "搜索任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "如何排查内存泄漏"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "使用 pprof 工具分析堆内存分布"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	bodies := store.SearchBodies()
	if len(bodies) != 1 {
		t.Fatalf("expected 1 body, got %d", len(bodies))
	}
	content, ok := bodies[sess.ID]
	if !ok || content != "如何排查内存泄漏 使用 pprof 工具分析堆内存分布" {
		t.Fatalf("unexpected search body content: %q", content)
	}
}

func TestMigrateJSONToSqlite(t *testing.T) {
	jsonDir := t.TempDir()
	sqliteDir := t.TempDir()
	dbPath := filepath.Join(sqliteDir, "sessions.db")

	// 1. 在 jsonDir 创建几个旧 JSON 会话
	jsonStore, err := NewSessionStore(jsonDir)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	sess1, _ := jsonStore.CreateSession("/ws1", "Legacy Task 1")
	sess1.Messages = append(sess1.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.ModelMessageContent{IsText: true, Text: "Legacy prompt 1"},
	})
	_ = jsonStore.SaveSession(sess1)

	sess2, _ := jsonStore.CreateSession("/ws2", "Legacy Task 2")
	sess2.Pinned = true
	_ = jsonStore.SaveSession(sess2)

	// 2. 初始化 SQLite 存储并执行迁移
	sqliteStore, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer sqliteStore.Close()

	report, err := MigrateJSONToSqlite(jsonDir, sqliteStore)
	if err != nil {
		t.Fatalf("MigrateJSONToSqlite failed: %v", err)
	}
	if report.TotalFound != 2 || report.Migrated != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}

	// 3. 验证 SQLite 中数据完整性
	metas, err := sqliteStore.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(metas) != 2 {
		t.Fatalf("expected 2 migrated sessions, got %d", len(metas))
	}
	// 置顶的 sess2 应在前面
	if metas[0].ID != sess2.ID || !metas[0].Pinned {
		t.Fatalf("expected pinned sess2 first: %+v", metas[0])
	}

	loaded1, err := sqliteStore.LoadSession(sess1.ID)
	if err != nil {
		t.Fatalf("LoadSession sess1: %v", err)
	}
	if len(loaded1.Messages) != 1 || loaded1.Messages[0].Content.Text != "Legacy prompt 1" {
		t.Fatalf("migrated content mismatch: %+v", loaded1)
	}

	// 4. 重复迁移验证幂等性
	report2, err := MigrateJSONToSqlite(jsonDir, sqliteStore)
	if err != nil {
		t.Fatalf("second MigrateJSONToSqlite failed: %v", err)
	}
	if report2.Skipped != 2 || report2.Migrated != 0 {
		t.Fatalf("expected 2 skipped on second run, got %+v", report2)
	}
}

func TestSqliteSessionStore_MessageCreatedAtAndForkTurnUsages(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := NewSqliteSessionStore(filepath.Join(tmpDir, "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	t1 := time.Date(2026, 11, 25, 10, 0, 1, 123000000, time.Local)
	t2 := time.Date(2026, 11, 25, 10, 0, 8, 456000000, time.Local)
	t3 := time.Date(2026, 11, 25, 10, 5, 0, 0, time.Local)
	t4 := time.Date(2026, 11, 25, 10, 5, 6, 0, time.Local)

	src, err := store.CreateSession(".", "时间与分支用量")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	src.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("带时间"), CreatedAt: t1},
		{Role: types.RoleAssistant, Content: types.NewTextContent("答1"), CreatedAt: t2},
		{Role: types.RoleUser, Content: types.NewTextContent("零时间")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("答2"), CreatedAt: t4},
	}
	if err := store.SaveSession(src); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	_ = store.RecordTurnUsage(src.ID, types.TurnUsageRecord{TurnID: "tu1", StartedAt: t1, CompletedAt: t2, DurationMs: 7000, TotalTokens: 100})
	_ = store.RecordTurnUsage(src.ID, types.TurnUsageRecord{TurnID: "tu2", StartedAt: t3, CompletedAt: t4, DurationMs: 6000, TotalTokens: 200})

	loaded, err := store.LoadSession(src.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 4 {
		t.Fatalf("loaded messages = %d, want 4", len(loaded.Messages))
	}
	if !loaded.Messages[0].CreatedAt.Equal(t1) || !loaded.Messages[1].CreatedAt.Equal(t2) {
		t.Fatalf("message CreatedAt mismatch: m0=%v m1=%v", loaded.Messages[0].CreatedAt, loaded.Messages[1].CreatedAt)
	}
	if !loaded.Messages[2].CreatedAt.IsZero() {
		t.Fatalf("zero CreatedAt should remain zero, got %v", loaded.Messages[2].CreatedAt)
	}

	// 分支只取第一轮前缀，重载分支后 TurnUsages 仍从 turn_usages 表读回，且 Usage 保持 nil。
	branch, err := store.ForkSession(src.ID, 1, "")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	reloadedBranch, err := store.LoadSession(branch.ID)
	if err != nil {
		t.Fatalf("LoadSession branch: %v", err)
	}
	if len(reloadedBranch.TurnUsages) != 1 || reloadedBranch.TurnUsages[0].TurnID != "tu1" {
		t.Fatalf("forked TurnUsages lost on sqlite reload: %+v", reloadedBranch.TurnUsages)
	}
	if reloadedBranch.Usage != nil {
		t.Fatalf("forked Usage should stay nil, got %+v", reloadedBranch.Usage)
	}
}

func TestMigrateJSONToSqlite_PreservesTurnUsagesAndCreatedAt(t *testing.T) {
	tmpDir := t.TempDir()
	jsonDir := filepath.Join(tmpDir, "json")
	dbPath := filepath.Join(tmpDir, "sqlite", "sessions.db")

	jsonStore, err := NewSessionStore(jsonDir)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	msgTime := time.Date(2026, 11, 25, 9, 30, 0, 0, time.Local)
	sess, err := jsonStore.CreateSession("/ws", "迁移用量")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi"), CreatedAt: msgTime},
	}
	sess.TurnUsages = []types.TurnUsageRecord{
		{TurnID: "mig_1", StartedAt: msgTime, CompletedAt: msgTime.Add(3 * time.Second), TotalTokens: 321},
	}
	if err := jsonStore.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	sqliteStore, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer sqliteStore.Close()

	report, err := MigrateJSONToSqlite(jsonDir, sqliteStore)
	if err != nil || report.Migrated != 1 {
		t.Fatalf("MigrateJSONToSqlite = %+v, err=%v", report, err)
	}

	loaded, err := sqliteStore.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 1 || !loaded.Messages[0].CreatedAt.Equal(msgTime) {
		t.Fatalf("migrated CreatedAt mismatch: %+v", loaded.Messages)
	}
	if len(loaded.TurnUsages) != 1 || loaded.TurnUsages[0].TurnID != "mig_1" {
		t.Fatalf("migrated TurnUsages mismatch: %+v", loaded.TurnUsages)
	}
}

// TestSqliteSessionStoreDisplayTextRoundTrip 展示原文（用户敲的 /命令）必须
// 与消息一起落盘：技能/插件命令的 Content 是展开后的长提示词，气泡恢复要靠它。
func TestSqliteSessionStoreDisplayTextRoundTrip(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession("/tmp/ws", "skill task")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{
			Role:        types.RoleUser,
			Content:     types.NewTextContent("Load and execute skill \"review\"...\nInstructions:\nvery long body"),
			DisplayText: "/review check auth",
		},
		{
			// 旧版消息没有 DisplayText：加载时应按模板补回。
			Role:    types.RoleUser,
			Content: types.NewTextContent(legacySkillContent("deploy", "/skills/deploy/SKILL.md", "prod", "body")),
		},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 2 {
		t.Fatalf("loaded messages = %d, want 2", len(loaded.Messages))
	}
	if got := loaded.Messages[0].DisplayText; got != "/review check auth" {
		t.Fatalf("DisplayText = %q, want %q", got, "/review check auth")
	}
	// 模型正文不能被 DisplayText 顶掉。
	if !strings.Contains(loaded.Messages[0].Content.Text, "very long body") {
		t.Fatalf("content lost after round trip: %q", loaded.Messages[0].Content.Text)
	}
	if got := loaded.Messages[1].DisplayText; got != "/deploy prod" {
		t.Fatalf("legacy message DisplayText = %q, want %q", got, "/deploy prod")
	}
}

// WorktreeLog 必须随会话落盘：它是创建 worktree 那一刻的 git 输出，
// 事后无法重建；会话开头的「已创建 worktree」卡片完全依赖它。
func TestSqliteSessionStore_WorktreeLogRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSqliteSessionStore(filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession("/tmp/worktrees/abc1/CoFellow", "worktree task")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.ProjectRoot = "/repo/CoFellow"
	sess.WorktreeRoot = "/tmp/worktrees/abc1/CoFellow"
	sess.WorktreeLog = "[info] Starting worktree creation\nWorktree created at /tmp/worktrees/abc1/CoFellow\n"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.WorktreeLog != sess.WorktreeLog {
		t.Fatalf("WorktreeLog = %q, want %q", loaded.WorktreeLog, sess.WorktreeLog)
	}
	if loaded.WorktreeRoot != sess.WorktreeRoot || loaded.ProjectRoot != sess.ProjectRoot {
		t.Fatalf("worktree placement lost: %+v", loaded)
	}
}

// TestSqliteSessionStore_PersistsArtifactsAndSynthetic 工具产物与宿主注入标记
// 必须随会话落盘，否则切回历史时截图缩略图与「不渲染用户气泡」都会丢。
func TestSqliteSessionStore_PersistsArtifactsAndSynthetic(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession("/tmp/ws", "Artifacts")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = append(sess.Messages,
		types.ModelMessage{
			Role:       types.RoleTool,
			ToolCallID: "c1",
			Content:    types.NewTextContent("shot saved"),
			Artifacts: []types.ToolArtifact{{
				ID: "a1", Kind: "image", Path: "/tmp/a.png", Name: "a.png",
				MIME: "image/png", Bytes: 12, Width: 10, Height: 20, Label: "shot",
			}},
		},
		types.ModelMessage{
			Role:      types.RoleUser,
			Content:   types.NewTextContent("synthetic"),
			Synthetic: true,
		},
	)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(loaded.Messages))
	}
	got := loaded.Messages[0].Artifacts
	if len(got) != 1 || got[0].Path != "/tmp/a.png" || got[0].Width != 10 || got[0].Label != "shot" {
		t.Fatalf("artifacts not persisted: %+v", got)
	}
	if !loaded.Messages[1].Synthetic {
		t.Fatal("synthetic flag not persisted")
	}
}

func TestSqliteSessionStore_WakeTurnColumnRoundTrip(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore failed: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession("/tmp/proj", "wake roundtrip")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	now := time.Now().Truncate(time.Millisecond)
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello"), CreatedAt: now},
		{Role: types.RoleUser, Content: types.NewTextContent("<task-notification>x</task-notification>"), Synthetic: true, WakeTurn: true, CreatedAt: now.Add(time.Second)},
		{Role: types.RoleUser, Content: types.NewTextContent("<task-notification>in-turn</task-notification>"), Synthetic: true, CreatedAt: now.Add(2 * time.Second)},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}
	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession failed: %v", err)
	}
	if len(loaded.Messages) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(loaded.Messages))
	}
	if loaded.Messages[0].WakeTurn {
		t.Fatal("plain user message should not have WakeTurn")
	}
	if !loaded.Messages[1].WakeTurn || !loaded.Messages[1].Synthetic {
		t.Fatalf("wake message WakeTurn/Synthetic lost on roundtrip: %+v", loaded.Messages[1])
	}
	if loaded.Messages[2].WakeTurn {
		t.Fatal("in-turn synthetic notification must not have WakeTurn")
	}
}

// TestSqliteStore_OriginRoundTrip 会话来源要能落盘并读回。
//
// 桌面侧栏据此把编辑器（ACP）创建的线程挡在任务列表之外。
func TestSqliteStore_OriginRoundTrip(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession(".", "编辑器线程")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	sess.Origin = "acp"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Origin != "acp" {
		t.Fatalf("Origin = %q，期望 acp", loaded.Origin)
	}

	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, m := range metas {
		if m.ID == sess.ID {
			found = true
			if m.Origin != "acp" {
				t.Fatalf("SessionMeta.Origin = %q，期望 acp", m.Origin)
			}
		}
	}
	if !found {
		t.Fatal("会话不在列表里")
	}
}
