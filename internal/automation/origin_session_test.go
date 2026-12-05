package automation

import (
	"context"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

// 任务归属只能由执行期 ctx 捕获，模型无法指定（automation-parity-spec §4.5 / A7）。
// 同时：权限档位也不能由模型传入（A22），本文件同时回归这两条边界。

// 工具从 ctx 拿到会话身份，并写进 Automation.OriginSessionID。
func TestCronCreateCapturesOriginSessionFromContext(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	ctx := tools.ContextWithSession(context.Background(), "sess_origin")
	if _, err := tool.Execute(ctx, []byte(`{"title":"t","prompt":"do it","cron":"0 9 * * *"}`)); err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}

	list := store.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	if list[0].OriginSessionID != "sess_origin" {
		t.Fatalf("OriginSessionID = %q, want sess_origin", list[0].OriginSessionID)
	}
}

// 模型在入参里伪造归属必须无效：CreateOptions 没有该字段，会被 json 解码丢弃。
func TestCronCreateIgnoresModelSuppliedOrigin(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	// 模型试图把结果写进 sess_victim，但 ctx 里是 sess_real。
	ctx := tools.ContextWithSession(context.Background(), "sess_real")
	payload := `{"title":"t","prompt":"do it","cron":"0 9 * * *","originSessionId":"sess_victim","origin_session_id":"sess_victim"}`
	if _, err := tool.Execute(ctx, []byte(payload)); err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}

	list := store.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	if list[0].OriginSessionID != "sess_real" {
		t.Fatalf("model must not control ownership: got %q, want sess_real", list[0].OriginSessionID)
	}
}

// 无会话归属时留空，由执行期归属规则决定（不编造归属）。
func TestCronCreateWithoutSessionLeavesOriginEmpty(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	if _, err := tool.Execute(context.Background(), []byte(`{"title":"t","prompt":"do it","cron":"0 9 * * *"}`)); err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}
	list := store.List()
	if len(list) != 1 || list[0].OriginSessionID != "" {
		t.Fatalf("origin should stay empty without a session context: %+v", list)
	}
}

// 模型伪造 permission_mode 必须被拒绝（不允许把未来无人值守任务提权到 yolo）。
func TestCronCreateRejectsModelSuppliedPermissionMode(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	_, err = tool.Execute(context.Background(),
		[]byte(`{"title":"t","prompt":"do it","cron":"0 9 * * *","permission_mode":"yolo"}`))
	if err == nil {
		t.Fatal("model-supplied permission_mode must be rejected")
	}
	// 校验失败不得落库。
	if len(store.List()) != 0 {
		t.Fatalf("rejected create must not persist anything: %d rows", len(store.List()))
	}
}

// 权限只能来自宿主注入的上下文。
func TestCronCreateInheritsHostPermission(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	providers := &ToolContextProviders{
		DefaultWorkspace:     func() string { return "/tmp/ws-inherit" },
		PermissionForSession: func(sessionID, ws string) string { return "guarded" },
		ModelForSession: func(sessionID, ws string) *ModelSelection {
			return &ModelSelection{ProviderID: "p", ModelID: "m", ReasoningLevel: "high"}
		},
	}
	tool := NewCronCreateTool(sched, providers)

	if _, err := tool.Execute(context.Background(), []byte(`{"title":"t","prompt":"do it","cron":"0 9 * * *"}`)); err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}
	list := store.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	if list[0].PermissionMode != "guarded" {
		t.Fatalf("permission mode = %q, want host-injected guarded", list[0].PermissionMode)
	}
	if list[0].ModelSelection == nil || list[0].ModelSelection.ModelID != "m" {
		t.Fatalf("model selection not captured from host: %+v", list[0].ModelSelection)
	}
	if list[0].WorkspacePath != NormalizeWorkspacePath("/tmp/ws-inherit") {
		t.Fatalf("workspace = %q, want host default workspace", list[0].WorkspacePath)
	}
}

// 执行轮内调用 CronCreate 必须被拒绝（防递归定时任务链）。
func TestCronCreateRejectedDuringAutomationTurn(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	ctx := tools.ContextWithAutomationID(context.Background(), "auto_running")
	_, err = tool.Execute(ctx, []byte(`{"title":"t","prompt":"do it","cron":"0 9 * * *"}`))
	if err == nil {
		t.Fatal("CronCreate must be denied inside an automation execution turn")
	}
	if len(store.List()) != 0 {
		t.Fatal("denied create must not persist anything")
	}
}

// 已绑定定时任务的会话内不允许再创建（普通用户轮同样 fail-closed）。
func TestCronCreateRejectedInBoundSession(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)
	providers := &ToolContextProviders{
		DefaultWorkspace: func() string { return "/tmp/ws-bound" },
	}
	tool := NewCronCreateTool(sched, providers)

	ctx := tools.ContextWithSession(context.Background(), "sess_bound")
	if _, err := tool.Execute(ctx, []byte(`{"title":"first","prompt":"do it","cron":"0 9 * * *"}`)); err != nil {
		t.Fatalf("first create should succeed: %v", err)
	}
	// 同一会话再建一次必须被拒。
	if _, err := tool.Execute(ctx, []byte(`{"title":"second","prompt":"do it","cron":"0 9 * * *"}`)); err == nil {
		t.Fatal("second create inside a bound session must be rejected")
	}
	if len(store.List()) != 1 {
		t.Fatalf("bound session guard must not persist a second task: %d", len(store.List()))
	}
}

// CronPauseSelf 只能在执行轮使用，且目标只能来自 ctx。
func TestCronPauseSelfRequiresAutomationContext(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)

	auto, err := sched.CreateAutomation(CreateOptions{
		Title:  "self pause",
		Prompt: "do it",
		Cron:   "0 9 * * *",
		// CronCreate 之外这里直接建，更贴近真实（状态 active）。
		Recurring: true,
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	pauseTool := NewCronPauseSelfTool(sched)
	if _, err := pauseTool.Execute(context.Background(), nil); err == nil {
		t.Fatal("CronPauseSelf must fail outside an automation turn")
	}

	ctx := tools.ContextWithAutomationID(context.Background(), auto.ID)
	if _, err := pauseTool.Execute(ctx, []byte(`{}`)); err != nil {
		t.Fatalf("CronPauseSelf failed: %v", err)
	}

	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusPaused || updated.Enabled {
		t.Fatalf("automation should be paused, got status=%s enabled=%v", updated.Status, updated.Enabled)
	}
	// 再次暂停是幂等空操作（不改终态）。
	if _, err := pauseTool.Execute(ctx, []byte(`{}`)); err != nil {
		t.Fatalf("second pause should be a no-op, got error: %v", err)
	}
}

// CronPauseSelf 不能改终态任务，也不能接受模型传的 id。
func TestCronPauseSelfNoArgsAndNoTerminalRewrite(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)

	completed := &Automation{
		ID: "auto_done", Title: "done", Prompt: "x",
		Status: StatusCompleted, Enabled: false, CreatedAt: nowUTC(),
	}
	if err := store.CreateWithLimit(completed); err != nil {
		t.Fatalf("create: %v", err)
	}

	pauseTool := NewCronPauseSelfTool(sched)
	ctx := tools.ContextWithAutomationID(context.Background(), "auto_done")
	if _, err := pauseTool.Execute(ctx, []byte(`{"id":"auto_other"}`)); err == nil {
		t.Fatal("CronPauseSelf must reject model-supplied arguments")
	}

	updated, _ := store.Get("auto_done")
	if updated.Status != StatusCompleted {
		t.Fatalf("completed automation must not be rewritten, got %s", updated.Status)
	}
}

func nowUTC() time.Time { return time.Now() }
