package modelcatalog

import "testing"

// TestImageGenerationSupported 验证纯图片端点模型按家族规则识别。
// 这些模型没有 Chat 接口，必须与「回复里附带图片」的模型区分开。
func TestImageGenerationSupported(t *testing.T) {
	tests := []struct {
		model string
		want  bool
	}{
		{"gpt-image-1", true},
		{"openai/gpt-image-1-mini", true},
		{"dall-e-3", true},
		{"dall-e-2", true},
		{"chatgpt-image-latest", true},
		// Imagen 原生端点不是 OpenAI /images/generations，不自动判定，交给手动开关。
		{"imagen-3.0-generate-002", false},
		{"gemini-2.5-flash-image", false}, // 走 chat 出图
		{"flux-dev", false},               // 各中转形态不一，交给手动配置
		{"gpt-4o", false},
		{"", false},
	}
	for _, c := range tests {
		if got := ImageGenerationSupported("openai", c.model); got != c.want {
			t.Errorf("ImageGenerationSupported(%q) = %v, want %v", c.model, got, c.want)
		}
	}
}
