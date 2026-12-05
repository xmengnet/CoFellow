package automation

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// 助手会话里创建项目任务：必须解析成 project scope，并使用目标项目的
// 权限/模型，而不是继承助手会话的 yolo。
func TestCronCreateProjectScopeUsesTargetDefaults(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	providers := &ToolContextProviders{
		DefaultWorkspace:     func() string { return "/tmp/sess-buddy" },
		PermissionForSession: func(sessionID, ws string) string { return "yolo" },
		ModelForSession: func(sessionID, ws string) *ModelSelection {
			return &ModelSelection{ProviderID: "buddy", ModelID: "buddy-model"}
		},
		IsAssistantSession: func(sessionID string) bool { return sessionID == "sess_buddy" },
		ResolveProjectPath: func(path string) (*ProjectTarget, bool) {
			if path != "/tmp/work" {
				return nil, false
			}
			return &ProjectTarget{
				ID:             "proj_work",
				Path:           "/tmp/work",
				PermissionMode: "guarded",
				Model:          &ModelSelection{ProviderID: "work", ModelID: "work-model", ReasoningLevel: "high"},
			}, true
		},
	}
	tool := NewCronCreateTool(sched, providers)
	ctx := tools.ContextWithSession(context.Background(), "sess_buddy")

	out, err := tool.Execute(ctx, []byte(`{"title":"项目巡检","prompt":"检查构建","project_path":"/tmp/work","cron":"0 9 * * *"}`))
	if err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}
	if !strings.Contains(out, "proj_work") {
		t.Fatalf("result should echo target project, got %q", out)
	}

	list := store.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	auto := list[0]
	if auto.ExecutionScope != ExecutionScopeProject {
		t.Fatalf("scope = %q, want project", auto.ExecutionScope)
	}
	if auto.ProjectID != "proj_work" {
		t.Fatalf("project = %q, want proj_work", auto.ProjectID)
	}
	if auto.WorkspacePath != "/tmp/work" {
		t.Fatalf("workspace = %q, want /tmp/work", auto.WorkspacePath)
	}
	if auto.PermissionMode != "guarded" {
		t.Fatalf("permission = %q, want target project default guarded", auto.PermissionMode)
	}
	if auto.ModelSelection == nil || auto.ModelSelection.ModelID != "work-model" {
		t.Fatalf("model should come from target project, got %+v", auto.ModelSelection)
	}
	if auto.OriginSessionID != "sess_buddy" {
		t.Fatalf("origin = %q, want sess_buddy", auto.OriginSessionID)
	}
}

// 助手会话里不允许再创建「没有归属、默认落回助手对话」的定时任务。
func TestCronCreateAssistantSessionRequiresExplicitTarget(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched, &ToolContextProviders{
		DefaultWorkspace:   func() string { return "/tmp/sess-buddy" },
		IsAssistantSession: func(sessionID string) bool { return sessionID == "sess_buddy" },
	})
	ctx := tools.ContextWithSession(context.Background(), "sess_buddy")

	if _, err := tool.Execute(ctx, []byte(`{"title":"t","prompt":"do it","cron":"0 9 * * *"}`)); err == nil {
		t.Fatal("assistant session must require project_path or scope=assistant")
	}
	if len(store.List()) != 0 {
		t.Fatal("rejected create must not persist")
	}

	// 显式 assistant scope 是助手自己的提醒，允许留在主会话。
	if _, err := tool.Execute(ctx, []byte(`{"title":"喝水","prompt":"提醒我喝水","scope":"assistant","cron":"0 9 * * *"}`)); err != nil {
		t.Fatalf("assistant scope should be allowed: %v", err)
	}
	list := store.List()
	if len(list) != 1 || list[0].ExecutionScope != ExecutionScopeAssistant {
		t.Fatalf("expected assistant-scope task, got %+v", list)
	}
}

// scope=project 必须带 project_path，不能靠隐式回退。
func TestCronCreateProjectScopeRequiresProjectPath(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	_, err = tool.Execute(context.Background(),
		[]byte(`{"title":"t","prompt":"do it","scope":"project","cron":"0 9 * * *"}`))
	if err == nil {
		t.Fatal("scope=project without project_path must fail")
	}
	if len(store.List()) != 0 {
		t.Fatal("rejected create must not persist")
	}
}

// 记忆整理模板必须绑定已登记项目，并写入固定指令与 project scope。
func TestCronCreateMemoryTemplateRequiresProject(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	providers := &ToolContextProviders{
		DefaultWorkspace: func() string { return "/tmp/sess-buddy" },
		ResolveProjectPath: func(path string) (*ProjectTarget, bool) {
			if path != "/tmp/work" {
				return nil, false
			}
			return &ProjectTarget{ID: "proj_work", Path: "/tmp/work", PermissionMode: "build"}, true
		},
	}
	tool := NewCronCreateTool(sched, providers)

	_, err = tool.Execute(context.Background(),
		[]byte(`{"title":"记忆","template":"memory-maintenance","cron":"0 9 * * *"}`))
	if err == nil {
		t.Fatal("memory template without project_path must fail")
	}

	if _, err := tool.Execute(context.Background(),
		[]byte(`{"title":"记忆","template":"memory-maintenance","project_path":"/tmp/work","cron":"0 9 * * *"}`)); err != nil {
		t.Fatalf("memory template create failed: %v", err)
	}
	list := store.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	auto := list[0]
	if auto.Template != TemplateMemoryMaintenance {
		t.Fatalf("template = %q, want %q", auto.Template, TemplateMemoryMaintenance)
	}
	if auto.ExecutionScope != ExecutionScopeProject {
		t.Fatalf("scope = %q, want project", auto.ExecutionScope)
	}
	if auto.ProjectID != "proj_work" {
		t.Fatalf("project = %q, want proj_work", auto.ProjectID)
	}
	if auto.Prompt != TemplatePrompt(TemplateMemoryMaintenance) {
		t.Fatalf("prompt = %q, want canonical template prompt", auto.Prompt)
	}
}

// 自由 prompt 不能把应用内部数据库/记忆目录当成后台脚本入口。
func TestCronCreateRejectsInternalStoragePrompt(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	for _, prompt := range []string{
		"用 sqlite3 读 /home/user/.cofellow/db.sqlite",
		"直接改 .cofellow/memories/projects/abc/memory/MEMORY.md",
	} {
		if _, err := tool.Execute(context.Background(),
			[]byte(`{"title":"t","prompt":"`+prompt+`","cron":"0 9 * * *"}`)); err == nil {
			t.Fatalf("prompt referencing internal storage must be rejected: %q", prompt)
		}
	}
	if len(store.List()) != 0 {
		t.Fatal("rejected creates must not persist")
	}
}

// 助手创建跨项目任务后，CronList 仍能在当前会话看到它（只读并集）。
func TestCronListIncludesTasksCreatedByCurrentSession(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)

	if _, err := sched.CreateAutomation(CreateOptions{
		Title:           "跨项目任务",
		Prompt:          "do it",
		Cron:            "0 9 * * *",
		WorkspacePath:   "/tmp/project-a",
		ProjectID:       "proj_a",
		ExecutionScope:  ExecutionScopeProject,
		OriginSessionID: "sess_buddy",
	}); err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	tool := NewCronListTool(sched)
	tool.workspacePath = "/tmp/project-b"
	out, err := tool.Execute(tools.ContextWithSession(context.Background(), "sess_buddy"), nil)
	if err != nil {
		t.Fatalf("CronList: %v", err)
	}
	if !strings.Contains(out, "跨项目任务") || !strings.Contains(out, "proj_a") {
		t.Fatalf("cross-project task should be visible to its creator, got %q", out)
	}
}
