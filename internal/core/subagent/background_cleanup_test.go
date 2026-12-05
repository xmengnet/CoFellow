package subagent

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
)

// backgroundBashModel 第一步派生一条后台 bash，随后阻塞直到轮次被取消。
type backgroundBashModel struct {
	calls int32
}

func (m *backgroundBashModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	if atomic.AddInt32(&m.calls, 1) == 1 {
		args, _ := json.Marshal(map[string]interface{}{
			"command":           "sleep 30",
			"run_in_background": true,
			"description":       "wait in background",
		})
		return &loop.ModelStepResponse{
			ToolCalls: []types.ModelToolCall{{ID: "call_bg", Name: "bash", Input: args}},
		}, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestCancelStopsSubagentOwnedBackgroundBash 验证子代理取消时，它派生的
// 后台 bash 被按 owner 一并终止（原版 subagent_child scope 的清理合同）。
func TestCancelStopsSubagentOwnedBackgroundBash(t *testing.T) {
	bg := bash.NewBackgroundManager(t.TempDir())
	defer bg.Close()

	reg := tools.NewRegistry()
	if err := reg.Register(&bash.BashTool{WorkDir: t.TempDir(), Background: bg}); err != nil {
		t.Fatalf("register bash: %v", err)
	}
	mgr := NewManager(reg, &backgroundBashModel{})
	mgr.SetBackgroundManager(bg)

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:     "bg bash owner",
		Prompt:          "start something",
		RunInBackground: true,
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}

	// 等后台命令真正启动（模型第二步会阻塞，实例保持 running）。
	var taskID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, snap := range bg.Snapshot("") {
			if snap.Running {
				taskID = snap.ID
			}
		}
		if taskID != "" {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if taskID == "" {
		t.Fatal("subagent did not start a background bash task")
	}

	if !mgr.Cancel(inst.ID) {
		t.Fatal("Cancel returned false for a running subagent")
	}
	select {
	case <-inst.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("subagent did not stop after Cancel")
	}

	snap, ok := bg.SnapshotByID(taskID)
	if !ok {
		t.Fatalf("background task %s disappeared", taskID)
	}
	if snap.Running || !snap.Canceled {
		t.Fatalf("owned background task should be cancelled: %+v", snap)
	}
}
