package agent

import (
	"sync/atomic"
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/loop"
)

// 本文件回归「热更新必须广播到每会话 runner」这个机制。
//
// 改造前所有热更新只作用于 r.TurnLoop（主实例），而 UI 用的是
// NewSessionRunner 创建的独立实例——它们永远拿不到新的提示词、
// 记忆库、模型与权限档位。用户侧表现为：
//   - 切到项目 B 的会话仍按项目 A 的提示词推理、召回 A 的记忆（答非所问）；
//   - 切换模型后多会话仍在用旧模型；
//   - 切换权限档位后新会话的审批策略不生效。
//
// 这里直接验证广播机制本身：syncSessionRunners 必须覆盖所有已创建的 runner。

func TestSyncSessionRunnersReachesEveryRunner(t *testing.T) {
	rt := newTestRuntime(t)

	// 建三个会话的 runner。
	ids := []string{"sess_1", "sess_2", "sess_3"}
	var created []agentsession.TurnRunner
	for _, id := range ids {
		runner := rt.NewSessionRunner(id, t.TempDir())
		if runner == nil {
			t.Fatalf("NewSessionRunner(%s) returned nil", id)
		}
		created = append(created, runner)
	}

	var hits int32
	rt.syncSessionRunners(func(agentsession.TurnRunner) { atomic.AddInt32(&hits, 1) })

	if got := atomic.LoadInt32(&hits); got != int32(len(ids)) {
		t.Fatalf("syncSessionRunners reached %d runners, want %d", got, len(ids))
	}
}

// 全局模型热切换不覆盖每会话 runner：
// 会话有自己的模型记忆，由 PrepareRunner 在执行前按该会话的选择重建。
// 若全局切换广播到所有 runner，其他会话的模型会被静默改掉，
// 下一轮再被会话记录切回去，表现为「切了模型但请求仍用旧模型」。
func TestUpdateModelConfigLeavesSessionRunnersAlone(t *testing.T) {
	rt := newTestRuntime(t)
	runner := rt.NewSessionRunner("sess_model", t.TempDir())
	if runner == nil {
		t.Fatal("NewSessionRunner returned nil")
	}

	beforeProvider, beforeModel := runner.ModelIdentity()
	if beforeProvider == "" || beforeModel == "" {
		t.Skip("runtime has no resolved model selection to compare")
	}

	cfg := rt.Config.Model
	cfg.ModelName = "some-other-model"
	cfg.ReasoningLevel = "high"
	if err := rt.UpdateModelConfig(cfg); err != nil {
		t.Fatalf("UpdateModelConfig failed: %v", err)
	}

	afterProvider, afterModel := runner.ModelIdentity()
	if afterProvider != beforeProvider || afterModel != beforeModel {
		t.Fatalf("session runner identity changed by global hot swap: %s/%s -> %s/%s",
			beforeProvider, beforeModel, afterProvider, afterModel)
	}
}

// 设置页主动保存全局模型后，之前外部热切换留下的标记必须清掉：
// 该标记只描述「外部工具刚切换过」，继续保留会让下一轮无条件跳过会话记录的模型。
func TestUpdateModelConfigClearsGlobalRebaseMark(t *testing.T) {
	rt := newTestRuntime(t)
	runner := rt.NewSessionRunner("sess_mark", t.TempDir())
	if runner == nil {
		t.Fatal("NewSessionRunner returned nil")
	}
	runner.(*loop.TurnLoop).SetModelFollowsGlobal(true)

	cfg := rt.Config.Model
	cfg.ModelName = "some-other-model"
	if err := rt.UpdateModelConfig(cfg); err != nil {
		t.Fatalf("UpdateModelConfig failed: %v", err)
	}

	if runner.(*loop.TurnLoop).ModelFollowsGlobal() {
		t.Fatal("global rebase mark survived an explicit settings save")
	}
}

// 记忆开关必须作用于每会话 runner（切到项目 B 的会话不能继续用 A 的记忆库）。
func TestMemoryToggleReachesSessionRunners(t *testing.T) {
	rt := newTestRuntime(t)
	runner := rt.NewSessionRunner("sess_mem", t.TempDir())
	if runner == nil {
		t.Fatal("NewSessionRunner returned nil")
	}
	if !runner.HasMemory() {
		t.Fatal("runner should start with memory enabled")
	}

	rt.SetMemoryEnabled(false)
	if runner.HasMemory() {
		t.Fatal("runner still has retriever after disabling memory")
	}

	rt.SetMemoryEnabled(true)
	if !runner.HasMemory() {
		t.Fatal("runner did not regain retriever after enabling memory")
	}
}

// 编译器断言用：确保接口方法名拼写正确。
var _ = func(r agentsession.TurnRunner) {
	r.SetMemory(nil, nil)
	r.UpdateOptions(func(*loop.TurnLoopOptions) {})
}
