package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestFillMissingModelMeta 验证重新获取模型列表时只补空字段，不覆盖用户手改的值。
func TestFillMissingModelMeta(t *testing.T) {
	t.Run("空字段被补全", func(t *testing.T) {
		local := config.ModelSpec{ID: "m"}
		remote := config.ModelSpec{
			ID: "m", Name: "Model M", ContextWindow: 131072, MaxOutputTokens: 8192,
			SupportsVision: true, SupportsTools: true,
			ReasoningLevels: []string{"low", "medium", "high"},
		}
		if !fillMissingModelMeta("custom-1", &local, remote) {
			t.Fatal("expected change for empty local metadata")
		}
		if local.ContextWindow != 131072 || local.MaxOutputTokens != 8192 {
			t.Errorf("context/output not filled: %+v", local)
		}
		if !local.SupportsVision || !local.SupportsTools {
			t.Errorf("capabilities not filled: %+v", local)
		}
		if len(local.ReasoningLevels) != 3 {
			t.Errorf("reasoning levels not filled: %v", local.ReasoningLevels)
		}
		if local.Name != "Model M" {
			t.Errorf("name not filled: %q", local.Name)
		}
	})

	t.Run("用户手改的值不被覆盖", func(t *testing.T) {
		local := config.ModelSpec{ID: "m", Name: "我的名字", ContextWindow: 64000, MaxOutputTokens: 4096}
		remote := config.ModelSpec{ID: "m", Name: "远端名", ContextWindow: 131072, MaxOutputTokens: 8192}
		if fillMissingModelMeta("custom-1", &local, remote) {
			t.Error("已填的字段不应改写，返回值应为 false")
		}
		if local.ContextWindow != 64000 || local.MaxOutputTokens != 4096 || local.Name != "我的名字" {
			t.Errorf("local values overwritten: %+v", local)
		}
	})

	t.Run("档位刷新以远端为准并补回缺失档位", func(t *testing.T) {
		// 历史数据被旧版本折叠成 low/high；远端已声明 low/high/max。
		// 这里必须补回 max，否则用户重新刷新模型后仍然只有两档。
		local := config.ModelSpec{ID: "m", ReasoningLevels: []string{"low", "high"}}
		remote := config.ModelSpec{ID: "m", ReasoningLevels: []string{"low", "high", "max"}}
		if !fillMissingModelMeta("custom-1", &local, remote) {
			t.Fatal("expected reasoning levels to be refreshed")
		}
		want := []string{"low", "high", "max"}
		if len(local.ReasoningLevels) != len(want) {
			t.Fatalf("reasoning levels = %v, want %v", local.ReasoningLevels, want)
		}
		for i := range want {
			if local.ReasoningLevels[i] != want[i] {
				t.Errorf("reasoning levels[%d] = %q, want %q", i, local.ReasoningLevels[i], want[i])
			}
		}
	})
}

// TestMissingModelMetaCount 统计仍缺元数据的模型数，用于导入结果提示。
func TestMissingModelMetaCount(t *testing.T) {
	models := []config.ModelSpec{
		{ID: "a", ContextWindow: 131072, MaxOutputTokens: 8192},
		{ID: "b"},
		{ID: "c", ContextWindow: 131072},
	}
	if got := missingModelMetaCount(models); got != 2 {
		t.Errorf("missing = %d, want 2", got)
	}
}
