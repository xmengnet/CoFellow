package subagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// 本文件回归 parity spec P1-5 的子代理治理：
// (1) 子代理必须继承父级权限判定，不能用一次 Agent 调用绕过档位；
// (2) 后台子代理必须可取消，不能在「停止本轮」后继续改文件；
// (3) 父级热切模型后，新 Spawn 的子代理使用新客户端。

// countingModel 第一次返回 write 调用，之后返回终结文本。
type countingModel struct {
	calls int32
}

func (m *countingModel) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	if atomic.AddInt32(&m.calls, 1) == 1 {
		args, _ := json.Marshal(map[string]string{"file_path": "note.txt", "content": "hello"})
		return &loop.ModelStepResponse{
			ToolCalls: []types.ModelToolCall{{ID: "child_write", Name: "write", Input: args}},
		}, nil
	}
	return &loop.ModelStepResponse{Text: "done"}, nil
}

// blockingModel 一直阻塞到 ctx 取消，用于验证后台子代理可被取消。
type blockingModel struct{}

func (blockingModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// denyAllChecker 拒绝一切工具调用，用来证明子代理确实继承了判定。
type denyAllChecker struct{}

func (denyAllChecker) Check(context.Context, permission.Request) (permission.Decision, error) {
	return permission.Decision{Kind: permission.Deny, Reason: "blocked by inherited checker"}, nil
}

func (denyAllChecker) Remember(permission.Request, permission.Decision) {}

// TestSubagentInheritsPermission 验证子代理带上父级 Checker：
// 没有继承时 child loop 的 Permission 为 nil，工具直接执行，父级档位形同虚设。
func TestSubagentInheritsPermission(t *testing.T) {
	dir := t.TempDir()
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.WriteTool{Root: dir})

	mgr := NewManager(baseReg, &countingModel{})
	mgr.SetPermission(denyAllChecker{}, nil)

	if _, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "child write",
		Prompt:       "write a file",
		SubagentType: TypeGeneralPurpose,
	}); err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	// 继承生效时 write 被拒绝，文件不应该被创建。
	if _, err := os.Stat(filepath.Join(dir, "note.txt")); err == nil {
		t.Fatal("subagent bypassed the inherited permission checker and wrote the file")
	}
}

// TestSubagentBackgroundIsCancelable 验证取消后台子代理：旧实现用 context.Background()
// 跑，Stop 之后仍在后台消耗模型调用。
func TestSubagentBackgroundIsCancelable(t *testing.T) {
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{})
	mgr := NewManager(baseReg, blockingModel{})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:     "block forever",
		Prompt:          "wait",
		RunInBackground: true,
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	// 让 goroutine 进入运行态再取消。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if inst.GetStatus() == StatusRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	if !mgr.Cancel(inst.ID) {
		t.Fatalf("Cancel(%s) returned false; background run should be tracked", inst.ID)
	}

	select {
	case <-inst.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("background subagent did not stop after Cancel")
	}

	if status := inst.GetStatus(); status == StatusRunning {
		t.Fatalf("status still running after cancel: %s", status)
	}
}

// TestSubagentUsesLatestModelClient 验证父级热切模型后新 Spawn 用新客户端。
func TestSubagentUsesLatestModelClient(t *testing.T) {
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{})

	first := &countingModel{}
	mgr := NewManager(baseReg, first)

	// 模拟 Runtime.UpdateModelConfig：换成另一个客户端。
	second := &countingModel{}
	mgr.SetModelClient(second)

	if _, err := mgr.Spawn(context.Background(), SpawnOptions{Description: "d", Prompt: "p", SubagentType: TypeExplore}); err != nil {
		t.Fatalf("spawn failed: %v", err)
	}
	if atomic.LoadInt32(&second.calls) == 0 {
		t.Fatal("new subagent used the stale model client")
	}
	if atomic.LoadInt32(&first.calls) != 0 {
		t.Fatal("stale client should not receive any call after SetModelClient")
	}
}

// TestCancelAllStopsEveryBackgroundRun 验证 Runtime.Close 的级联清理。
func TestCancelAllStopsEveryBackgroundRun(t *testing.T) {
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{})
	mgr := NewManager(baseReg, blockingModel{})

	var instances []*SubagentInstance
	for i := 0; i < 2; i++ {
		inst, err := mgr.Spawn(context.Background(), SpawnOptions{
			Description:     "bg",
			Prompt:          "wait",
			RunInBackground: true,
		})
		if err != nil {
			t.Fatalf("spawn %d failed: %v", i, err)
		}
		instances = append(instances, inst)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		allRunning := true
		for _, inst := range instances {
			if inst.GetStatus() != StatusRunning {
				allRunning = false
			}
		}
		if allRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	if n := mgr.CancelAll(); n != 2 {
		t.Fatalf("CancelAll stopped %d runs, want 2", n)
	}

	for i, inst := range instances {
		select {
		case <-inst.Done():
		case <-time.After(2 * time.Second):
			t.Fatalf("instance %d still running after CancelAll", i)
		}
	}
}
