package subagent

import (
	"context"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件锁定「子代理继承父级上下文预算与摘要器」这条装配契约。
//
// 为什么必须锁：缺任何一条，长探索任务都会进入死循环——
//   - 没有 BudgetOpts → TurnLoop 回落到 32k，读十几个文件就撞线；
//   - 没有 Summarizer → 压缩只能本地裁剪，把中段历史（含工具结果）整段丢掉。
//
// 两者叠加的效果是「压缩 → 模型看不到读过什么 → 重读同一批文件 → 再次压缩」。
// 2026-12-08 现场：一条 280 步的子智能体反复读同样 4 个文件，341 条
// [Old tool result content cleared]。

// recordingSummarizer 只用于确认工厂被按客户端调用了一次。
type recordingSummarizer struct {
	client loop.ModelClient
}

func (s *recordingSummarizer) Summarize(context.Context, []types.ModelMessage, string) (string, error) {
	return "summary", nil
}

// TestChildOptions_InheritsBudgetOptions 子代理必须拿到父级推导出的预算。
func TestChildOptions_InheritsBudgetOptions(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), instantModel{text: "x"})
	want := corecontext.BudgetOptions{MaxTokens: 170000, KeepRecentToolTurns: 3}
	mgr.SetBudgetOptions(want)

	inst := &SubagentInstance{ID: "agent_budget", Type: TypeExplore}
	opts := mgr.childOptions(SubagentSpec{Type: TypeExplore}, 10, inst, SpawnOptions{}, instantModel{text: "x"}, nil)

	if opts.BudgetOpts.MaxTokens != want.MaxTokens {
		t.Fatalf("child MaxTokens = %d, want %d (parent budget must be inherited)",
			opts.BudgetOpts.MaxTokens, want.MaxTokens)
	}
	if opts.BudgetOpts.KeepRecentToolTurns != want.KeepRecentToolTurns {
		t.Fatalf("child KeepRecentToolTurns = %d, want %d",
			opts.BudgetOpts.KeepRecentToolTurns, want.KeepRecentToolTurns)
	}
}

// TestChildOptions_BudgetFollowsChildModel 验证预算按子代理**实际模型**推导，
// 而不是沿用全局预算：模型窗口不一致时压缩阈值必须跟着子代理走。
//
// 缺陷背景：childOptions 曾直接用 m.budgetOpts（全局模型窗口推导）。子代理
// 继承父轮模型或规格覆盖后，窗口与全局不同——1M 窗口的模型按 64k 压缩，
// 聊几轮就被压成摘要、失忆重读。
func TestChildOptions_BudgetFollowsChildModel(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), instantModel{text: "x"})
	mgr.SetBudgetOptions(corecontext.BudgetOptions{MaxTokens: 64000, KeepRecentToolTurns: 3})
	mgr.SetBudgetFactory(func(sel ModelSelection) corecontext.BudgetOptions {
		if sel.ModelID == "big-window" {
			return corecontext.BudgetOptions{MaxTokens: 900000, KeepRecentToolTurns: 3}
		}
		return corecontext.BudgetOptions{}
	})

	inst := &SubagentInstance{ID: "agent_budget_model", Type: TypeExplore}
	opts := mgr.childOptions(SubagentSpec{Type: TypeExplore}, 10, inst, SpawnOptions{}, instantModel{text: "x"},
		&ModelSelection{ProviderID: "p", ModelID: "big-window"})
	if opts.BudgetOpts.MaxTokens != 900000 {
		t.Fatalf("child MaxTokens = %d, want 900000 (must follow the child's own model)", opts.BudgetOpts.MaxTokens)
	}

	// 工厂返回零值（模型解析失败）时回落到全局预算。
	opts = mgr.childOptions(SubagentSpec{Type: TypeExplore}, 10, inst, SpawnOptions{}, instantModel{text: "x"},
		&ModelSelection{ProviderID: "p", ModelID: "unknown"})
	if opts.BudgetOpts.MaxTokens != 64000 {
		t.Fatalf("fallback MaxTokens = %d, want 64000", opts.BudgetOpts.MaxTokens)
	}

	// 没有 selection（回落到全局客户端）时也用全局预算。
	opts = mgr.childOptions(SubagentSpec{Type: TypeExplore}, 10, inst, SpawnOptions{}, instantModel{text: "x"}, nil)
	if opts.BudgetOpts.MaxTokens != 64000 {
		t.Fatalf("nil selection MaxTokens = %d, want 64000", opts.BudgetOpts.MaxTokens)
	}
}

// TestChildOptions_SummarizerBoundToChildClient 摘要器必须绑定子代理自己的客户端。
//
// 规格可以给子代理配独立的模型（ModelSelection），此时用父会话的客户端去总结
// 子代理的历史，会把摘要请求打到错误的模型与上下文窗口上。
func TestChildOptions_SummarizerBoundToChildClient(t *testing.T) {
	parentClient := instantModel{text: "parent"}
	childClient := instantModel{text: "child"}

	mgr := NewManager(tools.NewRegistry(), parentClient)
	var got loop.ModelClient
	mgr.SetSummarizerFactory(func(client loop.ModelClient) corecontext.Summarizer {
		got = client
		return &recordingSummarizer{client: client}
	})

	inst := &SubagentInstance{ID: "agent_client", Type: TypeExplore}
	opts := mgr.childOptions(SubagentSpec{Type: TypeExplore}, 10, inst, SpawnOptions{}, childClient, nil)

	if opts.Summarizer == nil {
		t.Fatal("child options must carry a summarizer; otherwise compaction only trims locally")
	}
	if got != childClient {
		t.Fatalf("summarizer factory got %#v, want the child's own client", got)
	}
}

// TestChildOptions_NoFactoryLeavesSummarizerNil 未注入工厂时保持 nil（不 panic）。
func TestChildOptions_NoFactoryLeavesSummarizerNil(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), instantModel{text: "x"})
	inst := &SubagentInstance{ID: "agent_nofactory", Type: TypeExplore}

	opts := mgr.childOptions(SubagentSpec{Type: TypeExplore}, 10, inst, SpawnOptions{}, instantModel{text: "x"}, nil)
	if opts.Summarizer != nil {
		t.Fatal("summarizer should stay nil when no factory is injected")
	}
}

// TestDefaultBudgetIsTheTrap 是上面三条的反面证据：
// 不继承预算时 TurnLoop 会落到 32k——这正是修复前的行为，也是死循环的起点。
// 这条断言锁住「这个数字是什么」，默认值一旦改动，manager.go 里的论证要同步更新。
func TestDefaultBudgetIsTheTrap(t *testing.T) {
	if got := corecontext.DefaultBudgetOptions().MaxTokens; got != 32000 {
		t.Fatalf("default budget drifted to %d; 同步更新 manager.go 里关于 32k 落差的注释", got)
	}
}
