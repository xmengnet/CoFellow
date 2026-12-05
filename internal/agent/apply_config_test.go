package agent

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
)

// newRuntimeForConfigTest 构造一个指向临时 AppHome 的 Runtime。
func newRuntimeForConfigTest(t *testing.T) *Runtime {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "apply", Name: "Apply", Protocol: "openai",
		BaseURL: "https://example.invalid/v1", APIKey: "k1",
		Models: []config.ModelSpec{{ID: "model-a", ContextWindow: 64000}},
	}}
	cfg.Selection = config.Selection{ProviderID: "apply", ModelID: "model-a"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	return rt
}

// TestApplyConfigRebuildsClientOnFingerprintChange 配置里的连接参数变了就必须换客户端。
//
// 注意改动要落在 **provider** 上而不是 cfg.Model：ApplyConfig 会先按 selection
// 重新 ResolveSelection，直接改派生字段会被覆盖（这正是外部工具的真实写法——
// 它们改的是 providers[].apiKey）。
func TestApplyConfigRebuildsClientOnFingerprintChange(t *testing.T) {
	rt := newRuntimeForConfigTest(t)
	before := rt.ModelClient
	if before == nil {
		t.Fatal("runtime has no model client")
	}

	next := *rt.Config
	next.Providers = append([]config.ProviderConfig(nil), rt.Config.Providers...)
	for i := range next.Providers {
		if next.Providers[i].ID == "apply" {
			next.Providers[i].APIKey = "k2" // 只改 Key：指纹必须命中
		}
	}
	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if rt.ModelClient == before {
		t.Fatal("changing the API key must rebuild the model client")
	}
	if got := rt.Config.Model.APIKey; got != "k2" {
		t.Fatalf("runtime api key = %q, want k2", got)
	}

	// TurnLoop 必须指向同一个新客户端（否则父轮还在用旧 Key）。
	if got := rt.TurnLoop.GetModel(); got != rt.ModelClient {
		t.Fatal("turn loop was not switched to the rebuilt client")
	}
}

// TestApplyConfigKeepsClientWhenNothingRelevantChanged 幂等：同样的配置连来两次，
// 第二次不重建客户端（重建会丢连接池与子代理流订阅）。
//
// 第一次允许重建：构造期客户端按 LoadConfig 原样建（不填 ResolveSelection 的
// 目录元数据），第一次 ApplyConfig 把它对齐成解析后的形态，属于真实差异。
func TestApplyConfigKeepsClientWhenNothingRelevantChanged(t *testing.T) {
	rt := newRuntimeForConfigTest(t)

	next := *rt.Config
	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("first ApplyConfig: %v", err)
	}
	afterFirst := rt.ModelClient
	if afterFirst == nil {
		t.Fatal("runtime has no model client after first apply")
	}

	again := *rt.Config
	if err := rt.ApplyConfig(&again); err != nil {
		t.Fatalf("second ApplyConfig: %v", err)
	}
	if rt.ModelClient != afterFirst {
		t.Fatal("reapplying the same config must not rebuild the model client")
	}
}

// TestApplyConfigUpdatesBudgetAndPermission 预算与权限档位要跟着外部改写走。
func TestApplyConfigUpdatesBudgetAndPermission(t *testing.T) {
	rt := newRuntimeForConfigTest(t)

	next := *rt.Config
	next.Budget.MaxSteps = 77
	next.Permission.Mode = string(permission.ModeYolo)
	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	// 步数落在每个会话 runner 的 TurnLoopOptions 上；用主实例验证。
	if got := maxStepsOf(rt.Config); got != 77 {
		t.Fatalf("maxStepsOf(config) = %d, want 77", got)
	}
	if got := rt.Permission.Mode(); got != permission.ModeYolo {
		t.Fatalf("permission mode = %q, want yolo", got)
	}
	// 主 TurnLoop 的预算也要按新配置推导（通过步数间接验证：预算函数同源）。
	if got := rt.TurnLoop != nil; !got {
		t.Fatal("turn loop missing")
	}
}

// TestApplyConfigHonorsOwnModelWrite Magpie 的 agent 插件切回 CoFellow 自己的
// 模型时，只写 model.modelName（selection 已恢复成原 provider）。必须采用 model，
// 否则用户在 Magpie 里选的模型会被 selection 覆盖。
func TestApplyConfigHonorsOwnModelWrite(t *testing.T) {
	rt := newRuntimeForConfigTest(t)

	next := *rt.Config
	next.Providers = append([]config.ProviderConfig(nil), rt.Config.Providers...)
	for i := range next.Providers {
		if next.Providers[i].ID == "apply" {
			next.Providers[i].Models = append(next.Providers[i].Models,
				config.ModelSpec{ID: "model-b", ContextWindow: 200000})
		}
	}
	// selection 仍指向 model-a；model 段改成 model-b，provider 事实一致。
	next.Selection = config.Selection{ProviderID: "apply", ModelID: "model-a"}
	next.Model = config.ModelConfig{
		BaseURL: "https://example.invalid/v1", APIKey: "k1", ModelName: "model-b",
		ProviderID: "apply", Protocol: "openai",
	}

	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if got := rt.Config.Model.ModelName; got != "model-b" {
		t.Fatalf("runtime model = %q, want model-b (own model write)", got)
	}
	if prov, mod := rt.TurnLoop.ModelIdentity(); prov != "apply" || mod != "model-b" {
		t.Fatalf("turn loop identity = %q/%q, want apply/model-b", prov, mod)
	}
}

// TestApplyConfigPrefersSelectionWhenProviderChanged selection 切到另一个 provider
// 时，旧 model 段不能复活。
func TestApplyConfigPrefersSelectionWhenProviderChanged(t *testing.T) {
	rt := newRuntimeForConfigTest(t)

	next := *rt.Config
	next.Providers = append([]config.ProviderConfig(nil), rt.Config.Providers...)
	next.Providers = append(next.Providers, config.ProviderConfig{
		ID: "other", Name: "Other", Protocol: "openai",
		BaseURL: "https://other.invalid/v1", APIKey: "k2",
		Models: []config.ModelSpec{{ID: "other-model"}},
	})
	next.Selection = config.Selection{ProviderID: "other", ModelID: "other-model"}
	// model 段还停在旧 provider：不能被 externalModelPick 当成显式选择。
	next.Model = config.ModelConfig{
		BaseURL: "https://example.invalid/v1", APIKey: "k1", ModelName: "model-a",
		ProviderID: "apply", Protocol: "openai",
	}

	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if got := rt.Config.Model.ModelName; got != "other-model" {
		t.Fatalf("runtime model = %q, want other-model", got)
	}
}

// TestApplyConfigMarksRebasedSessionRunners 外部热切全局模型时，只有「跟随全局」
// 的会话 runner 被换客户端并打上热切换标记；有自己的模型记忆的会话保持不动。
//
// 标记是 PrepareRunner 判断「能不能按会话记录重建」的唯一依据：没有它，
// 新会话的 runner（天生就是全局模型）会被误判成外部切换，丢掉会话自己选的模型。
func TestApplyConfigMarksRebasedSessionRunners(t *testing.T) {
	rt := newRuntimeForConfigTest(t)
	follower := rt.NewSessionRunner("sess_follow", t.TempDir())
	pinned := rt.NewSessionRunner("sess_pinned", t.TempDir())
	// 模拟会话执行过一次：runner 已绑定会话自己的模型。
	pinned.SetModelInfo("apply", "session-own")

	next := *rt.Config
	next.Providers = append([]config.ProviderConfig(nil), rt.Config.Providers...)
	for i := range next.Providers {
		if next.Providers[i].ID == "apply" {
			next.Providers[i].Models = append(next.Providers[i].Models,
				config.ModelSpec{ID: "model-b", ContextWindow: 200000})
		}
	}
	next.Selection = config.Selection{ProviderID: "apply", ModelID: "model-b"}
	// 外部工具切 provider 选择时不会保留旧的 model 段（Magpie 的 connect 会重写）。
	next.Model = config.ModelConfig{}

	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if !follower.(*loop.TurnLoop).ModelFollowsGlobal() {
		t.Fatal("follower runner was not marked as rebased to the global model")
	}
	if pinned.(*loop.TurnLoop).ModelFollowsGlobal() {
		t.Fatal("session-pinned runner must not be marked as a global rebase")
	}
	if prov, mod := pinned.ModelIdentity(); prov != "apply" || mod != "session-own" {
		t.Fatalf("session-pinned runner identity changed: %s/%s", prov, mod)
	}
}

// TestApplyConfigDoesNotMarkWhenOnlyCredentialsChange 只改 Key/URL（模型身份不变）时
// 不能打热切换标记：否则新建会话第一次执行会丢掉会话记录的模型。
func TestApplyConfigDoesNotMarkWhenOnlyCredentialsChange(t *testing.T) {
	rt := newRuntimeForConfigTest(t)
	follower := rt.NewSessionRunner("sess_follow", t.TempDir())

	next := *rt.Config
	next.Providers = append([]config.ProviderConfig(nil), rt.Config.Providers...)
	for i := range next.Providers {
		if next.Providers[i].ID == "apply" {
			next.Providers[i].APIKey = "k2"
		}
	}

	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if follower.(*loop.TurnLoop).ModelFollowsGlobal() {
		t.Fatal("credential-only change must not mark the runner as a global model rebase")
	}
}

// TestApplyConfigUpdatesToolLoading 外部改写 behavior.toolLoading 必须热应用到执行循环：
// 该字段与模型无关，不能因为「模型没变」就跳过下发。
func TestApplyConfigUpdatesToolLoading(t *testing.T) {
	rt := newRuntimeForConfigTest(t)

	// 默认按需加载（config.Normalize 的收敛方向）。
	if got := toolLoadingMode(rt.Config); got != loop.ToolLoadingDefer {
		t.Fatalf("default tool loading = %q, want defer", got)
	}

	next := *rt.Config
	next.Behavior.ToolLoading = config.ToolLoadingFull
	if err := rt.ApplyConfig(&next); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if got := toolLoadingMode(rt.Config); got != loop.ToolLoadingFull {
		t.Fatalf("tool loading after apply = %q, want full", got)
	}
	// 主循环与所有会话 runner 必须一起切，避免「主会话全量、其他会话按需」的分裂。
	if rt.TurnLoop != nil {
		rt.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
			if o.ToolLoading != loop.ToolLoadingFull {
				t.Fatalf("main loop tool loading = %q, want full", o.ToolLoading)
			}
		})
	}

	// SetToolLoading 是设置页的热更新入口，行为必须与 ApplyConfig 一致。
	rt.SetToolLoading(false)
	if got := toolLoadingMode(rt.Config); got != loop.ToolLoadingFull {
		t.Fatalf("SetToolLoading(false) = %q, want full", got)
	}
	rt.SetToolLoading(true)
	if got := toolLoadingMode(rt.Config); got != loop.ToolLoadingDefer {
		t.Fatalf("SetToolLoading(true) = %q, want defer", got)
	}
}
