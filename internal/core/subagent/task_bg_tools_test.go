package subagent

import (
	"context"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
)

// TestTaskOutputTool_BackgroundTask 覆盖 TaskOutput 读取后台 bash 任务：
// 运行中能看到命令与已产生输出，列表模式同时列出后台任务。
func TestTaskOutputTool_BackgroundTask(t *testing.T) {
	bg := bash.NewBackgroundManager(t.TempDir())
	defer bg.Close()

	ctx := tools.ContextWithSession(context.Background(), "sess_bg_tool")
	task, err := bg.Start(ctx, "printf 'bg-output'; sleep 30", "watch build", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = bg.Stop(task.ID) }()

	tool := NewTaskOutputTool(NewManager(tools.NewRegistry(), instantModel{text: "x"}), bg)

	out, err := tool.Execute(ctx, []byte(`{"task_id":"`+task.ID+`"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{task.ID, "watch build", "Status: running", "bg-output", task.OutputPath} {
		if !strings.Contains(out, want) {
			t.Fatalf("TaskOutput missing %q:\n%s", want, out)
		}
	}

	list, err := tool.Execute(ctx, []byte(`{}`))
	if err != nil {
		t.Fatalf("Execute list: %v", err)
	}
	if !strings.Contains(list, "Background bash tasks (1)") || !strings.Contains(list, task.ID) {
		t.Fatalf("list mode missing background task:\n%s", list)
	}

	if _, err := tool.Execute(ctx, []byte(`{"task_id":"missing"}`)); err == nil {
		t.Fatal("unknown task_id should fail")
	}
}

// TestTaskOutputTool_RequiresBackgroundManager 验证无后台能力的宿主给出明确错误。
func TestTaskOutputTool_RequiresBackgroundManager(t *testing.T) {
	tool := NewTaskOutputTool(NewManager(tools.NewRegistry(), instantModel{text: "x"}), nil)
	if _, err := tool.Execute(context.Background(), []byte(`{"task_id":"bg_1"}`)); err == nil ||
		!strings.Contains(err.Error(), "not available") {
		t.Fatalf("want background-unavailable error, got %v", err)
	}
}

// TestTaskStopTool_BackgroundTask 覆盖 task_id 停止：
// 运行中任务被终止，已结束任务按幂等返回说明而不是报错。
func TestTaskStopTool_BackgroundTask(t *testing.T) {
	bg := bash.NewBackgroundManager(t.TempDir())
	defer bg.Close()

	ctx := tools.ContextWithSession(context.Background(), "sess_bg_stop")
	task, err := bg.Start(ctx, "sleep 30", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	tool := NewTaskStopTool(NewManager(tools.NewRegistry(), instantModel{text: "x"}), bg)
	out, err := tool.Execute(ctx, []byte(`{"task_id":"`+task.ID+`"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "stopped") {
		t.Fatalf("TaskStop = %q, want stopped", out)
	}

	select {
	case <-task.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("background task still running after TaskStop")
	}
	snap, ok := bg.SnapshotByID(task.ID)
	if !ok || snap.Running || !snap.Canceled {
		t.Fatalf("snapshot after stop = %+v, ok=%v", snap, ok)
	}

	again, err := tool.Execute(ctx, []byte(`{"task_id":"`+task.ID+`"}`))
	if err != nil {
		t.Fatalf("idempotent stop failed: %v", err)
	}
	if !strings.Contains(again, "nothing to stop") {
		t.Fatalf("second stop = %q, want idempotent note", again)
	}

	if _, err := tool.Execute(ctx, []byte(`{}`)); err == nil {
		t.Fatal("missing both ids should fail")
	}
}
