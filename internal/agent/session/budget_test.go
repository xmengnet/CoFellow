package session

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
)

// 回归：会话自己的模型有 1M 窗口时，压缩阈值必须按该模型推导，
// 不能落回全局模型（缺窗口元数据）的 64000。
//
// 触发过的真实故障：全局选了一个中转站的图片模型（配置里没有 contextWindow），
// 会话里用的却是 1M 窗口的对话模型；预算按全局推导 → 64000 → 聊几轮就弹
// 「上下文已自动压缩（约 6.4 万 → 1.2 万 token）」。
func TestSetBudgetForModelFollowsSessionModel(t *testing.T) {
	cfg := &config.AppConfig{
		// 全局模型没有任何窗口元数据，只能回落到 Budget.MaxContextTokens。
		Model:  config.ModelConfig{ModelName: "nano-banana-3-lite"},
		Budget: config.BudgetConfig{MaxContextTokens: 64000, KeepRecentToolTurns: 3},
	}
	sessionModel := config.ModelConfig{
		ModelName:       "deepseek-v4.1-flash",
		ContextWindow:   1048000,
		MaxOutputTokens: 328000,
	}

	if got := DeriveBudgetOptions(cfg, cfg.Model).MaxTokens; got != 64000 {
		t.Fatalf("全局模型预算 = %d, want 64000", got)
	}

	runner := &fakeRunner{}
	SetBudgetForModel(runner, cfg, sessionModel)
	applied := runner.opts
	// 输出预留口径：outputReserve = min(maxOutput, max(21K, 8%窗口))，
	// 阈值 = 窗口 − outputReserve − 13K buffer。
	wantReserve := 1048000 * 8 / 100 // 83840
	wantThreshold := 1048000 - wantReserve - 13000
	if applied.BudgetOpts.MaxTokens != wantThreshold {
		t.Fatalf("会话模型预算 = %d, want %d", applied.BudgetOpts.MaxTokens, wantThreshold)
	}
	if applied.BudgetOpts.ContextWindow != 1048000 {
		t.Fatalf("context window = %d", applied.BudgetOpts.ContextWindow)
	}
	if applied.BudgetOpts.OutputReserveTokens != wantReserve {
		t.Fatalf("output reserve = %d, want %d", applied.BudgetOpts.OutputReserveTokens, wantReserve)
	}
	if applied.BudgetOpts.BufferTokens != 13000 {
		t.Fatalf("buffer = %d", applied.BudgetOpts.BufferTokens)
	}
	if applied.BudgetOpts.MaxTokens <= cfg.Budget.MaxContextTokens {
		t.Fatalf("会话模型预算 %d 不应小于全局回落值 %d",
			applied.BudgetOpts.MaxTokens, cfg.Budget.MaxContextTokens)
	}
	if applied.BudgetOpts.KeepRecentToolTurns != 3 {
		t.Fatalf("keep recent = %d", applied.BudgetOpts.KeepRecentToolTurns)
	}
}

// 预算偏好仍然来自配置：会话模型只贡献窗口，其余字段沿用 cfg.Budget。
func TestDeriveBudgetOptionsKeepsConfigPreferences(t *testing.T) {
	auto, micro := true, false
	cfg := &config.AppConfig{
		Budget: config.BudgetConfig{
			MaxContextTokens:             32000,
			KeepRecentToolTurns:          2,
			AutoCompact:                  &auto,
			Microcompact:                 &micro,
			MicrocompactKeepRecentGroups: 5,
		},
	}
	opts := DeriveBudgetOptions(cfg, config.ModelConfig{ContextWindow: 200000, MaxOutputTokens: 8192})
	if opts.AutoCompactEnabled == nil || !*opts.AutoCompactEnabled {
		t.Fatalf("auto compact should be enabled, got %v", opts.AutoCompactEnabled)
	}
	if opts.MicrocompactEnabled != nil && *opts.MicrocompactEnabled {
		t.Fatalf("microcompact should be disabled, got %v", opts.MicrocompactEnabled)
	}
	// MicrocompactKeepRecentGroups 优先于 KeepRecentToolTurns。
	if opts.KeepRecentToolTurns != 5 {
		t.Fatalf("keep recent = %d", opts.KeepRecentToolTurns)
	}
}

// fakeRunner 只实现预算热更新需要的那部分能力。
type fakeRunner struct {
	TurnRunner
	opts loop.TurnLoopOptions
}

func (f *fakeRunner) UpdateOptions(fn func(*loop.TurnLoopOptions)) {
	fn(&f.opts)
}
