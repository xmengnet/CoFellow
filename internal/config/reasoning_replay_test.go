package config

import "testing"

// ReasoningReplay 是高级覆盖：必须从全局 model 配置进入运行时 ModelConfig，
// 否则用户改了配置也不会生效。
func TestResolveSelection_CarriesReasoningReplay(t *testing.T) {
	cfg := AppConfig{
		Model: ModelConfig{ReasoningReplay: "none"},
		Providers: []ProviderConfig{{
			ID:       "p",
			Name:     "p",
			Protocol: ProtocolOpenAI,
			BaseURL:  "http://example.com/v1",
			Models:   []ModelSpec{{ID: "m"}},
		}},
		Selection: Selection{ProviderID: "p", ModelID: "m"},
	}
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		t.Fatal("ResolveSelection failed")
	}
	if resolved.ReasoningReplay != "none" {
		t.Fatalf("ReasoningReplay = %q, want none", resolved.ReasoningReplay)
	}
}

// 指纹必须覆盖 ReasoningReplay：改投影范围后热更新要重建客户端。
func TestModelFingerprint_CoversReasoningReplay(t *testing.T) {
	base := ModelConfig{ProviderID: "p", ModelName: "m"}
	changed := base
	changed.ReasoningReplay = "current-turn"
	if ModelFingerprint(base) == ModelFingerprint(changed) {
		t.Fatal("ModelFingerprint must change with ReasoningReplay")
	}
}
