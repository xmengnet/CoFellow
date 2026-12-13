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

// TestContextBreakdownNormalizeUnderestimate 估算低于真实总量时按比例放大。
//
// 旧实现把差额记成「其他」，用户在面板里看到 20% 的「其他」却无法判断
// 成分（实测是回放的 reasoning + 图片 + 分词器误差）。对齐原版 ZCode 的
// 分段条口径：只按已识别来源出占比，差额属于估算误差，等比摊回各来源。
func TestContextBreakdownNormalizeUnderestimate(t *testing.T) {
	b := ContextBreakdown{Messages: 1000, SystemTools: 200, Total: 5000}
	got := b.Normalize()
	if got.Sum() != 5000 {
		t.Fatalf("normalized sum = %d, want 5000: %+v", got.Sum(), got)
	}
	if got.Other != 0 {
		t.Fatalf("estimate gap must not become a category: %+v", got)
	}
	// 比例保持：消息占 5/6（整数截断的余数补回消息，允许 ±1）。
	wantMessages := 5000 * 1000 / 1200
	if diff := got.Messages - wantMessages; diff < -1 || diff > 1 {
		t.Fatalf("messages share = %d, want ≈%d: %+v", got.Messages, wantMessages, got)
	}
}

// TestContextBreakdownNormalizeLegacyOther 旧会话落盘的残差类要按比例吸收。
func TestContextBreakdownNormalizeLegacyOther(t *testing.T) {
	b := ContextBreakdown{Messages: 800, Other: 200, Total: 1200}
	got := b.Normalize()
	if got.Other != 0 {
		t.Fatalf("legacy residual should be dissolved: %+v", got)
	}
	if got.Sum() != 1200 || got.Messages != 1200 {
		t.Fatalf("single known source should absorb the whole total: %+v", got)
	}
}

// TestContextBreakdownNormalizeKeepsMetaUserContext 注入上下文是真实来源，不能被抹平。
func TestContextBreakdownNormalizeKeepsMetaUserContext(t *testing.T) {
	b := ContextBreakdown{Messages: 600, MetaUserContext: 200, SystemTools: 100, Total: 1000}
	got := b.Normalize()
	if got.MetaUserContext <= 0 {
		t.Fatalf("meta user context must survive normalization: %+v", got)
	}
	if got.Sum() != 1000 {
		t.Fatalf("normalized sum = %d, want 1000: %+v", got.Sum(), got)
	}
}

// Total 缺失时保持原样，交给调用方的字符估算路径。
func TestContextBreakdownNormalizeWithoutTotal(t *testing.T) {
	b := ContextBreakdown{Messages: 10, SystemTools: 3}
	if got := b.Normalize(); got != b {
		t.Fatalf("zero total must stay unchanged: got %+v, want %+v", got, b)
	}
}
