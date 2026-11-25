package types

import "testing"

// TestContextBreakdownNormalizeOvershoot 钉住真实故障：
// 分类估算超过供应商真实 prompt tokens 时（本机会话曾出现 messages=52 万、
// total=5.5 万），必须按真实总量归一，不能用估算自己当分母。
func TestContextBreakdownNormalizeOvershoot(t *testing.T) {
	b := ContextBreakdown{
		Messages:     524874,
		SystemPrompt: 538,
		Skills:       280,
		SystemTools:  2627,
		MCPTools:     0,
		Total:        55066,
	}
	got := b.Normalize()
	if got.Sum() != got.Total {
		t.Fatalf("normalized sum = %d, want total %d: %+v", got.Sum(), got.Total, got)
	}
	if got.Messages >= got.Total {
		t.Fatalf("messages must not exceed real total: %+v", got)
	}
	if got.Messages < got.SystemTools {
		t.Fatalf("relative order should be preserved: %+v", got)
	}
	if got.Other != 0 {
		t.Fatalf("overshoot must not leave a negative gap: %+v", got)
	}
}

// 未超量时差值进入 Other，且不超过真实总量。
func TestContextBreakdownNormalizeAddsOther(t *testing.T) {
	b := ContextBreakdown{Messages: 1000, SystemTools: 200, Total: 5000}
	got := b.Normalize()
	if got.Sum() != 5000 || got.Other != 3800 {
		t.Fatalf("unexpected normalized breakdown: %+v", got)
	}
}

// Total 缺失时保持原样，交给调用方的字符估算路径。
func TestContextBreakdownNormalizeWithoutTotal(t *testing.T) {
	b := ContextBreakdown{Messages: 10, SystemTools: 3}
	if got := b.Normalize(); got != b {
		t.Fatalf("zero total must stay unchanged: got %+v, want %+v", got, b)
	}
}
