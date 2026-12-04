package config

import "testing"

// TestImageGenerationFieldsRoundTrip 验证纯图片模型能力能写盘、读回，
// 并被 ResolveSelection 带进运行时配置。wire schema 漏字段会让
// 「设置页勾了、重启后失效」，且运行时无法据此切到图片端点客户端。
func TestImageGenerationFieldsRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID: "openai", BaseURL: "https://api.openai.com/v1", APIKey: "k",
		Protocol: ProtocolOpenAI,
		Models: []ModelSpec{{
			ID:              "gpt-image-1",
			ImageGeneration: true,
		}},
	}}
	cfg.Selection = Selection{ProviderID: "openai", ModelID: "gpt-image-1"}

	raw, err := cfg.MarshalJSON()
	if err != nil {
		t.Fatalf("序列化: %v", err)
	}
	var back AppConfig
	if err := back.UnmarshalJSON(raw); err != nil {
		t.Fatalf("反序列化: %v", err)
	}
	p, ok := back.FindProvider("openai")
	if !ok || len(p.Models) == 0 {
		t.Fatalf("读回的供应商不完整: %+v", back.Providers)
	}
	if !p.Models[0].ImageGeneration {
		t.Fatalf("imageGeneration 丢失: %+v", p.Models[0])
	}

	resolved, ok := back.ResolveSelection()
	if !ok {
		t.Fatal("ResolveSelection 失败")
	}
	if !resolved.ImageGeneration {
		t.Fatal("ResolveSelection 未带出 ImageGeneration")
	}
}
