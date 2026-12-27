package agent

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
)

func TestDeriveBudgetOptionsFromModelWindow(t *testing.T) {
	cfg := &config.AppConfig{
		Model:  config.ModelConfig{ContextWindow: 128000, MaxOutputTokens: 8192},
		Budget: config.BudgetConfig{MaxContextTokens: 64000, KeepRecentToolTurns: 2},
	}
	opts := deriveBudgetOptions(cfg)
	// 输出预留口径：outputReserve = min(maxOutput, max(21K, 8%窗口))，
	// 阈值 = 窗口 − outputReserve − 13K buffer。
	wantReserve := 8192 // min(maxOutput=8192, max(21K, 128000*8%=10240))
	want := 128000 - wantReserve - 13000
	if opts.MaxTokens != want {
		t.Fatalf("budget = %d, want %d", opts.MaxTokens, want)
	}
	if opts.OutputReserveTokens != wantReserve {
		t.Fatalf("output reserve = %d, want %d", opts.OutputReserveTokens, wantReserve)
	}
	if opts.KeepRecentToolTurns != 2 {
		t.Fatalf("keep recent = %d", opts.KeepRecentToolTurns)
	}

	// 无窗口元数据时回落到配置预算。
	fallback := deriveBudgetOptions(&config.AppConfig{
		Budget: config.BudgetConfig{MaxContextTokens: 32000, KeepRecentToolTurns: 3},
	})
	if fallback.MaxTokens != 32000 {
		t.Fatalf("fallback budget = %d", fallback.MaxTokens)
	}

	// 小窗口不能被更大的默认预算覆盖。
	small := deriveBudgetOptions(&config.AppConfig{
		Model:  config.ModelConfig{ContextWindow: 8192, MaxOutputTokens: 4096},
		Budget: config.BudgetConfig{MaxContextTokens: 64000},
	})
	if small.MaxTokens >= 8192 {
		t.Fatalf("small window budget should stay below window, got %d", small.MaxTokens)
	}

	if got := maxStepsOf(&config.AppConfig{Budget: config.BudgetConfig{MaxSteps: 55}}); got != 55 {
		t.Fatalf("max steps = %d", got)
	}
	if got := maxStepsOf(nil); got != config.DefaultMaxSteps {
		t.Fatalf("default max steps = %d", got)
	}
}
