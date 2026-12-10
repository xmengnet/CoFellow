package subagent

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归「子代理默认模型」的解析顺序：
// 规格显式覆盖 → 发起它的那一轮的模型 → 运行时全局客户端。
//
// 缺陷背景：Manager 是 Runtime 级单例，客户端只在全局模型变化时被替换。
// 修复前没有规格覆盖的子代理一律使用全局客户端，用户在会话里切换到别的
// 模型后，子代理仍跑在全局模型上（并按错误的上下文窗口压缩）。

// parentModelTestClient 记录被调用的次数，用来判断子代理实际用了哪个客户端。
type parentModelTestClient struct {
	calls atomic.Int32
}

func (c *parentModelTestClient) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	c.calls.Add(1)
	return &loop.ModelStepResponse{Text: "done"}, nil
}

// TestSpawnInheritsParentModel 没有规格覆盖时，子代理必须继承父轮模型，
// 而不是 Manager 持有的全局客户端。
func TestSpawnInheritsParentModel(t *testing.T) {
	globalClient := &parentModelTestClient{}
	parentClient := &parentModelTestClient{}

	mgr := NewManager(tools.NewRegistry(), globalClient)
	var resolved ModelSelection
	mgr.SetModelClientFactory(func(sel ModelSelection) loop.ModelClient {
		resolved = sel
		return parentClient
	})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "child",
		Prompt:       "do it",
		SubagentType: TypeExplore,
		ParentModel: ModelSelection{
			ProviderID: "session-provider",
			ModelID:    "session-model",
			Reasoning:  "high",
		},
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	if parentClient.calls.Load() == 0 {
		t.Fatal("subagent did not use the parent turn's model client")
	}
	if globalClient.calls.Load() != 0 {
		t.Fatal("subagent fell back to the global model client despite a parent model")
	}
	if resolved.ProviderID != "session-provider" || resolved.ModelID != "session-model" || resolved.Reasoning != "high" {
		t.Fatalf("factory resolved %+v, want the parent model", resolved)
	}
	if got := instSelection(inst); got.ProviderID != "session-provider" || got.ModelID != "session-model" {
		t.Fatalf("instance recorded selection %+v, want the parent model", got)
	}
}

// TestSpawnSpecOverrideBeatsParentModel 规格显式配置优先于父轮模型。
func TestSpawnSpecOverrideBeatsParentModel(t *testing.T) {
	globalClient := &parentModelTestClient{}
	specClient := &parentModelTestClient{}
	parentClient := &parentModelTestClient{}

	mgr := NewManager(tools.NewRegistry(), globalClient)
	mgr.SetModelClientFactory(func(sel ModelSelection) loop.ModelClient {
		if sel.ModelID == "spec-model" {
			return specClient
		}
		return parentClient
	})
	mgr.RegisterSpec(SubagentSpec{
		Type:           "model-override-role",
		Name:           "model-override-role",
		Enabled:        true,
		ModelSelection: &ModelSelection{ProviderID: "spec-provider", ModelID: "spec-model"},
	})

	if _, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "child",
		Prompt:       "do it",
		SubagentType: "model-override-role",
		ParentModel:  ModelSelection{ProviderID: "session-provider", ModelID: "session-model"},
	}); err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	if specClient.calls.Load() == 0 {
		t.Fatal("spec-level model override was ignored")
	}
	if parentClient.calls.Load() != 0 || globalClient.calls.Load() != 0 {
		t.Fatalf("wrong client used: parent=%d global=%d", parentClient.calls.Load(), globalClient.calls.Load())
	}
}

// TestSpawnFallsBackToGlobalWithoutParentModel 无 ctx 的编程式派生保持原行为：
// 没有父轮模型也没有规格覆盖时使用 Manager 的全局客户端。
func TestSpawnFallsBackToGlobalWithoutParentModel(t *testing.T) {
	globalClient := &parentModelTestClient{}

	mgr := NewManager(tools.NewRegistry(), globalClient)
	var factoryCalls int
	mgr.SetModelClientFactory(func(ModelSelection) loop.ModelClient {
		factoryCalls++
		return &parentModelTestClient{}
	})

	if _, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "child",
		Prompt:       "do it",
		SubagentType: TypeExplore,
	}); err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	if globalClient.calls.Load() == 0 {
		t.Fatal("subagent without parent model should use the global client")
	}
	if factoryCalls != 0 {
		t.Fatal("factory should not run when there is no selection to resolve")
	}
}

// TestAgentToolInjectsParentModelFromContext 验证 Agent 工具把 ctx 里的父轮
// 模型原样传给 Spawn：这是 loop → 工具 → Manager 的唯一通路，漏掉就等于
// 整个继承机制没接上。
func TestAgentToolInjectsParentModelFromContext(t *testing.T) {
	globalClient := &parentModelTestClient{}
	parentClient := &parentModelTestClient{}

	mgr := NewManager(tools.NewRegistry(), globalClient)
	var resolved ModelSelection
	mgr.SetModelClientFactory(func(sel ModelSelection) loop.ModelClient {
		resolved = sel
		return parentClient
	})

	ctx := tools.ContextWithParentModel(context.Background(), tools.ParentModel{
		ProviderID:     "session-provider",
		ModelID:        "session-model",
		ReasoningLevel: "medium",
	})

	if _, err := NewAgentTool(mgr).Execute(ctx, mustJSON(t, SpawnOptions{
		Description:  "child",
		Prompt:       "do it",
		SubagentType: TypeExplore,
	})); err != nil {
		t.Fatalf("agent tool failed: %v", err)
	}

	if parentClient.calls.Load() == 0 || globalClient.calls.Load() != 0 {
		t.Fatalf("wrong client used: parent=%d global=%d", parentClient.calls.Load(), globalClient.calls.Load())
	}
	if resolved.ProviderID != "session-provider" || resolved.ModelID != "session-model" || resolved.Reasoning != "medium" {
		t.Fatalf("factory resolved %+v, want the ctx parent model", resolved)
	}
}

// TestSendMessageKeepsInstanceModel 续跑沿用实例首次派生时的模型，
// 即使调用方这一轮的模型已经变了（中途换模型等于换执行者）。
func TestSendMessageKeepsInstanceModel(t *testing.T) {
	globalClient := &parentModelTestClient{}
	firstClient := &parentModelTestClient{}
	secondClient := &parentModelTestClient{}

	mgr := NewManager(tools.NewRegistry(), globalClient)
	mgr.SetModelClientFactory(func(sel ModelSelection) loop.ModelClient {
		if sel.ModelID == "first-model" {
			return firstClient
		}
		return secondClient
	})

	// 同步派生一次：实例记录下 first-model。
	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:     "child",
		Prompt:          "do it",
		SubagentType:    TypeExplore,
		RunInBackground: true,
		ParentModel:     ModelSelection{ProviderID: "p", ModelID: "first-model"},
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}
	waitForInstanceDone(t, inst)

	// 续跑时父轮已经切到别的模型：仍必须沿用 first-model。
	ctx := tools.ContextWithParentModel(context.Background(), tools.ParentModel{
		ProviderID: "p",
		ModelID:    "second-model",
	})
	if _, err := mgr.SendMessage(ctx, inst.ID, "continue"); err != nil {
		t.Fatalf("send message failed: %v", err)
	}

	if secondClient.calls.Load() != 0 {
		t.Fatal("resume switched to the caller's current model instead of the instance model")
	}
	if firstClient.calls.Load() < 2 {
		t.Fatalf("first client calls = %d, want the resumed turn too", firstClient.calls.Load())
	}
	if globalClient.calls.Load() != 0 {
		t.Fatal("resume fell back to the global client")
	}
}

func instSelection(inst *SubagentInstance) ModelSelection {
	if inst == nil {
		return ModelSelection{}
	}
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if inst.modelSelection == nil {
		return ModelSelection{}
	}
	return *inst.modelSelection
}

func waitForInstanceDone(t *testing.T, inst *SubagentInstance) {
	t.Helper()
	// 后台派生是异步的：轮询到终态再进入下一步，避免与 SendMessage 抢状态。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if status := inst.GetStatus(); status != StatusRunning && status != StatusPending {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("subagent %s did not finish", inst.ID)
}
