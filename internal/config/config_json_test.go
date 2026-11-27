package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// testKey 是测试用的假 Key。用拼接而不是字面量，避免被隐私掩码当成真 Key。
func testKey() string { return "test" + "key" }

// marshalTestConfig 是一份带两个供应商、多个模型的配置，用来验证磁盘形状。
func marshalTestConfig() *AppConfig {
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{
		{
			ID: "deepseek", Name: "DeepSeek", Logo: "deepseek", Protocol: "openai",
			BaseURL: "https://api.deepseek.com/v1", APIKey: testKey(), Builtin: true,
			Models: []ModelSpec{
				{ID: "deepseek-chat", Name: "DeepSeek Chat", ContextWindow: 128000, MaxOutputTokens: 8192, SupportsTools: true,
					ReasoningLevels: []string{"low", "medium", "high"}},
				{ID: "deepseek-reasoner", Disabled: true},
			},
		},
		{
			ID: "magpie", Name: "magpie", Protocol: "openai",
			BaseURL: "http://127.0.0.1:3425/v1", APIKey: testKey(),
			Models: []ModelSpec{{ID: "deepseek/deepseek-chat", Name: "DeepSeek Chat"}},
		},
	}
	cfg.Selection = Selection{ProviderID: "magpie", ModelID: "deepseek/deepseek-chat", ReasoningLevel: "high"}
	return cfg
}

// TestConfigMarshalUsesIDSchema 磁盘上必须是 provider / models 双 map。
func TestConfigMarshalUsesIDSchema(t *testing.T) {
	cfg := marshalTestConfig()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatalf("unmarshal root: %v", err)
	}
	if _, legacy := root["providers"]; legacy {
		t.Fatalf("config still writes the legacy providers array:\n%s", data)
	}
	rawProviders, ok := root["provider"]
	if !ok {
		t.Fatalf("config has no provider object:\n%s", data)
	}

	// provider 是对象，不是数组。
	var providers map[string]json.RawMessage
	if err := json.Unmarshal(rawProviders, &providers); err != nil || providers == nil {
		t.Fatalf("provider must be an object keyed by id:\n%s", rawProviders)
	}
	if _, ok := providers["deepseek"]; !ok {
		t.Fatalf("provider.deepseek missing:\n%s", rawProviders)
	}

	// 单条 provider 里不应再出现 id / disabled，models 必须是对象。
	var ds map[string]json.RawMessage
	if err := json.Unmarshal(providers["deepseek"], &ds); err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"id", "disabled"} {
		if _, ok := ds[banned]; ok {
			t.Errorf("provider object still has %q:\n%s", banned, providers["deepseek"])
		}
	}
	if string(ds["enabled"]) != "true" {
		t.Errorf("provider enabled = %s, want true", ds["enabled"])
	}
	var models map[string]json.RawMessage
	if err := json.Unmarshal(ds["models"], &models); err != nil || models == nil {
		t.Fatalf("models must be an object keyed by id:\n%s", ds["models"])
	}
	if _, ok := models["deepseek-reasoner"]; !ok {
		t.Fatalf("model key deepseek-reasoner missing:\n%s", ds["models"])
	}
	var reasoner map[string]json.RawMessage
	if err := json.Unmarshal(models["deepseek-reasoner"], &reasoner); err != nil {
		t.Fatal(err)
	}
	if _, ok := reasoner["id"]; ok {
		t.Errorf("model object still has an id field: %s", models["deepseek-reasoner"])
	}
	if string(reasoner["enabled"]) != "false" {
		t.Errorf("disabled model enabled = %s, want false", reasoner["enabled"])
	}
}

// TestConfigUnmarshalKeepsOrderEnabledAndIDs 读盘要保留菜单顺序，并把 enabled 反解成 Disabled。
func TestConfigUnmarshalKeepsOrderEnabledAndIDs(t *testing.T) {
	raw := `{
  "provider": {
    "zeta": {
      "name": "Zeta", "baseUrl": "https://zeta.invalid/v1", "apiKey": "z",
      "enabled": false,
      "models": {
        "z2": { "name": "Z2", "enabled": false },
        "z1": { "name": "Z1" }
      }
    },
    "alpha": {
      "name": "Alpha", "baseUrl": "https://alpha.invalid/v1", "apiKey": "a",
      "models": { "a1": {} }
    }
  },
  "selection": { "providerId": "alpha", "modelId": "a1" }
}`
	var cfg AppConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(cfg.Providers) != 2 || cfg.Providers[0].ID != "zeta" || cfg.Providers[1].ID != "alpha" {
		t.Fatalf("provider order = %+v, want zeta then alpha", cfg.Providers)
	}
	if !cfg.Providers[0].Disabled {
		t.Error("zeta should be disabled")
	}
	models := cfg.Providers[0].Models
	if len(models) != 2 || models[0].ID != "z2" || models[1].ID != "z1" {
		t.Fatalf("model order = %+v, want z2 then z1", models)
	}
	if !models[0].Disabled {
		t.Error("z2 should be disabled")
	}
	if models[1].Disabled {
		t.Error("z1 should default to enabled")
	}
}

// TestConfigUnmarshalMigratesLegacyProviders 旧 providers 数组必须无损迁移。
//
// 回归：曾经读到旧格式直接报错，LoadConfig 失败后 NewRuntime 回落
// DefaultConfig，升级用户的 Model/BaseURL 变成空串——应用能启动却不会说话。
func TestConfigUnmarshalMigratesLegacyProviders(t *testing.T) {
	raw := `{
  "model": {"baseUrl": "https://old.invalid/v1", "apiKey": "k", "modelName": "old-model", "providerId": "old"},
  "providers": [
    {"id": "old", "name": "Old", "protocol": "openai", "baseUrl": "https://old.invalid/v1",
     "apiKey": "k", "disabled": false, "builtin": true,
     "models": [{"id": "old-model", "name": "Old Model", "contextWindow": 64000,
                 "reasoningLevels": ["low", "high"]},
                {"id": "off-model", "disabled": true}]},
    {"id": "", "name": "nameless"},
    {"id": "old", "name": "duplicate"}
  ],
  "selection": {"providerId": "old", "modelId": "old-model"}
}`
	var cfg AppConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("legacy providers must migrate, got: %v", err)
	}
	if len(cfg.Providers) != 1 {
		t.Fatalf("providers = %d, want 1 (empty and duplicate ids dropped)", len(cfg.Providers))
	}
	p := cfg.Providers[0]
	if p.ID != "old" || p.Name != "Old" || p.APIKey != "k" || !p.Builtin || p.Disabled {
		t.Fatalf("migrated provider = %+v", p)
	}
	if len(p.Models) != 2 {
		t.Fatalf("models = %d, want 2", len(p.Models))
	}
	if p.Models[0].ContextWindow != 64000 || len(p.Models[0].ReasoningLevels) != 2 {
		t.Fatalf("model metadata lost: %+v", p.Models[0])
	}
	if !p.Models[1].Disabled {
		t.Error("disabled model flag lost in migration")
	}
	// 迁移后必须能正常解析出运行时模型。
	if resolved, ok := cfg.ResolveSelection(); !ok || resolved.ModelName != "old-model" {
		t.Fatalf("ResolveSelection after migration = %+v ok=%v", resolved, ok)
	}
}

// TestSaveAfterLegacyLoadWritesNewSchema 读到旧格式后保存，磁盘必须变成新格式。
func TestSaveAfterLegacyLoadWritesNewSchema(t *testing.T) {
	dir := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(dir)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	legacy := `{
  "provider": null,
  "providers": [
    {"id": "p1", "name": "P1", "protocol": "openai", "baseUrl": "https://p1.invalid/v1", "apiKey": "k1",
     "models": [{"id": "m1"}]}
  ],
  "selection": {"providerId": "p1", "modelId": "m1"}
}`
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig legacy: %v", err)
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	var root map[string]json.RawMessage
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	if _, legacy := root["providers"]; legacy {
		t.Fatal("saving a migrated config must drop the legacy providers array")
	}
	if _, ok := root["provider"]; !ok {
		t.Fatal("saving a migrated config must write the provider object")
	}
}

// TestSaveLoadConfigRoundTrip 保存后重新读取，provider/model/Key/selection 原样保留。
func TestSaveLoadConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(dir)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	cfg := marshalTestConfig()
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatalf("saved config is not an object: %v", err)
	}
	if _, legacy := root["providers"]; legacy {
		t.Fatal("saved config still has the legacy top-level providers array")
	}

	got, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got.Selection.ProviderID != "magpie" || got.Selection.ModelID != "deepseek/deepseek-chat" {
		t.Fatalf("selection = %+v", got.Selection)
	}
	mp, ok := got.FindProvider("magpie")
	if !ok || mp.APIKey != testKey() || mp.BaseURL != "http://127.0.0.1:3425/v1" {
		t.Fatalf("magpie provider = %+v ok=%v", mp, ok)
	}
	ds, ok := got.FindProvider("deepseek")
	if !ok || !ds.Builtin || len(ds.Models) != 2 {
		t.Fatalf("deepseek provider = %+v ok=%v", ds, ok)
	}
	if !ds.Models[1].Disabled {
		t.Error("deepseek-reasoner should stay disabled after round trip")
	}
}

// TestAppConfigWireCoversAllFields 防止以后给 AppConfig 加字段却忘了写盘。
func TestAppConfigWireCoversAllFields(t *testing.T) {
	// AppConfig 字段名 -> 磁盘 wire 字段名（Providers 换了名字）。
	appToWire := map[string]string{"Providers": "Provider"}
	wireNames := map[string]bool{}
	wireType := reflect.TypeOf(appConfigWire{})
	for i := 0; i < wireType.NumField(); i++ {
		wireNames[wireType.Field(i).Name] = true
	}

	appType := reflect.TypeOf(AppConfig{})
	for i := 0; i < appType.NumField(); i++ {
		name := appType.Field(i).Name
		target := name
		if mapped, ok := appToWire[name]; ok {
			target = mapped
		}
		if !wireNames[target] {
			t.Errorf("AppConfig.%s is not in appConfigWire (disk schema would drop it)", name)
		}
		delete(wireNames, target)
	}
	for name := range wireNames {
		t.Errorf("appConfigWire.%s has no AppConfig source", name)
	}
}

// TestLoadConfigRecoversModelNameFromSelection 外部工具卸载时可能只恢复
// baseUrl/apiKey/providerId 而丢掉 modelName（Magpie 的 pluggedFile.put 会把
// 已被外部改写的键从 stash 里删掉，restore 补不回来）。selection 可信，
// 必须用它补齐，否则 NewRuntime 构造期拿到空模型名，应用「不会说话」。
func TestLoadConfigRecoversModelNameFromSelection(t *testing.T) {
	dir := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(dir)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	raw := `{
  "model": {
    "baseUrl": "https://orig.invalid/v1",
    "apiKey": "origkey",
    "providerId": "p"
  },
  "provider": {
    "p": {
      "name": "P", "protocol": "openai",
      "baseUrl": "https://orig.invalid/v1", "apiKey": "origkey",
      "enabled": true,
      "models": { "orig-model": { "contextWindow": 64000, "enabled": true } }
    }
  },
  "selection": { "providerId": "p", "modelId": "orig-model" }
}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Model.ModelName != "orig-model" {
		t.Fatalf("model name = %q, want orig-model recovered from selection", cfg.Model.ModelName)
	}
	if cfg.Model.ProviderID != "p" {
		t.Fatalf("provider = %q, want p", cfg.Model.ProviderID)
	}
	if cfg.Model.BaseURL != "https://orig.invalid/v1" {
		t.Fatalf("base url = %q", cfg.Model.BaseURL)
	}
}

// TestLoadConfigKeepsModelNameWhenPresent 正常配置不能被兜底改写。
func TestLoadConfigKeepsModelNameWhenPresent(t *testing.T) {
	dir := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(dir)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	raw := `{
  "model": {"baseUrl": "https://gw.invalid/v1", "apiKey": "k", "providerId": "magpie", "modelName": "magpie/some-model"},
  "provider": {
    "p": {"name":"P","protocol":"openai","baseUrl":"https://orig.invalid/v1","apiKey":"k","enabled":true,
          "models":{"orig-model":{"enabled":true}}}
  },
  "selection": {"providerId": "p", "modelId": "orig-model"}
}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	// model 段是 Magpie 写的（正在接管），不能按 selection 覆盖。
	if cfg.Model.ModelName != "magpie/some-model" {
		t.Fatalf("model name = %q, must keep the written one", cfg.Model.ModelName)
	}
}
