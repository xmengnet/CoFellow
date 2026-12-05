package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// 本文件回归「模型标签一律显示 ID」。
//
// 演进：第一版用 DisplayName → 同名模型撞车；加供应商名后用户仍分不清，
// 因为同一供应商内部也可能有同名模型。最终规则：胶囊与列表主标签一律 model.ID，
// DisplayName 只作为辅助说明。

// TestModelLabelIsAlwaysID 主标签必须是模型 ID，而不是展示名。
func TestModelLabelIsAlwaysID(t *testing.T) {
	if got := modelLabel("glm-4.6"); got != "glm-4.6" {
		t.Errorf("modelLabel = %q, want the ID", got)
	}
	// 带空白的输入也收敛为 ID。
	if got := modelLabel("  deepseek-chat  "); got != "deepseek-chat" {
		t.Errorf("modelLabel should trim whitespace, got %q", got)
	}
}

// TestModelLabelWithIDSeparatesDisplayName 展示名只作辅助说明，且与 ID 相同时不重复。
func TestModelLabelWithIDSeparatesDisplayName(t *testing.T) {
	cases := []struct {
		name        string
		spec        config.ModelSpec
		wantLabel   string
		wantDisplay string
	}{
		{
			name:        "display name differs from id",
			spec:        config.ModelSpec{ID: "deepseek-chat", Name: "DeepSeek Chat"},
			wantLabel:   "deepseek-chat",
			wantDisplay: "DeepSeek Chat",
		},
		{
			name:        "display name equals id",
			spec:        config.ModelSpec{ID: "glm-4.6", Name: "glm-4.6"},
			wantLabel:   "glm-4.6",
			wantDisplay: "",
		},
		{
			name:        "no display name",
			spec:        config.ModelSpec{ID: "MiMo-V2.6-Pro"},
			wantLabel:   "MiMo-V2.6-Pro",
			wantDisplay: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			label, display := modelLabelWithID(tc.spec)
			if label != tc.wantLabel {
				t.Errorf("label = %q, want %q", label, tc.wantLabel)
			}
			if display != tc.wantDisplay {
				t.Errorf("display = %q, want %q", display, tc.wantDisplay)
			}
		})
	}
}

// TestModelLabelDistinguishesSameNameSameProvider 守住用户反馈的核心场景：
// 同一供应商内部两个模型的 DisplayName 相同，但 ID 不同 —— 显示 ID 才有区分度。
func TestModelLabelDistinguishesSameNameSameProvider(t *testing.T) {
	sameProvider := []config.ModelSpec{
		{ID: "MiMo-V2.6-Pro", Name: "MiMo V2.6 Pro"},
		{ID: "MiMo-V2.6-Flash", Name: "MiMo V2.6 Pro"}, // 故意同名
	}

	labels := map[string]bool{}
	for _, m := range sameProvider {
		label, _ := modelLabelWithID(m)
		if labels[label] {
			t.Fatalf("duplicate label %q for different model IDs", label)
		}
		labels[label] = true
	}
	if len(labels) != 2 {
		t.Fatalf("expected 2 distinct labels, got %d", len(labels))
	}
}

// TestUniqueModelLabelCompatibilityWrapper 旧调用点仍能拿到 ID。
func TestUniqueModelLabelCompatibilityWrapper(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.EnsureProviders()

	// 即便存在同名展示名，返回值也必须是 ID。
	if got := uniqueModelLabel(cfg, "zai", "glm-4.6", "glm-4.6"); got != "glm-4.6" {
		t.Errorf("uniqueModelLabel = %q, want the model ID", got)
	}
	if got := uniqueModelLabelFrom(cfg.Providers, "zhipu", "glm-4.6", "glm-4.6"); got != "glm-4.6" {
		t.Errorf("uniqueModelLabelFrom = %q, want the model ID", got)
	}
}
