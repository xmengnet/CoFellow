package automation

import (
	"context"
	"testing"

	"zcode-go/internal/tools"
)

// 任务归属只能由执行期 ctx 捕获，模型无法指定（kernel-ui-decoupling-spec.md §4.1.1）。

// 工具从 ctx 拿到会话身份，并写进 Automation.OriginSessionID。
func TestCronCreateCapturesOriginSessionFromContext(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	ctx := tools.ContextWithSession(context.Background(), "sess_origin")
	if _, err := tool.Execute(ctx, []byte(`{"title":"t","prompt":"do it","permission_mode":"yolo"}`)); err != nil {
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
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	// 模型试图把结果写进 sess_victim，但 ctx 里是 sess_real。
	ctx := tools.ContextWithSession(context.Background(), "sess_real")
	payload := `{"title":"t","prompt":"do it","permission_mode":"yolo","originSessionId":"sess_victim","origin_session_id":"sess_victim"}`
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

// 无会话归属时留空，由执行期三级回退决定（不编造归属）。
func TestCronCreateWithoutSessionLeavesOriginEmpty(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/automations.json")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	sched := NewScheduler(store, nil)
	tool := NewCronCreateTool(sched)

	if _, err := tool.Execute(context.Background(), []byte(`{"title":"t","prompt":"do it"}`)); err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}
	list := store.List()
	if len(list) != 1 || list[0].OriginSessionID != "" {
		t.Fatalf("origin should stay empty without a session context: %+v", list)
	}
}
