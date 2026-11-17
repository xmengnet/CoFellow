package config

import (
	"os"
	"testing"
)

// TestMemoryEnabledDefaultAndRoundTrip 锁定记忆开关的兼容语义：
// 缺失字段 = 开启（保留旧行为），显式 false = 关闭，Save/Load 不丢状态。
func TestMemoryEnabledDefaultAndRoundTrip(t *testing.T) {
	prev := AppHome()
	SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { SetCustomAppHome(prev) })

	// 1. 没有配置文件时默认开启。
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.MemoryEnabled() {
		t.Fatal("memory should default to enabled when config file is missing")
	}

	// 2. 显式 false 必须能写盘并读回。
	disabled := false
	cfg.Memory.Enabled = &disabled
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig after save: %v", err)
	}
	if loaded.MemoryEnabled() {
		t.Fatal("explicit memory.enabled=false must survive save/load")
	}

	// 3. 旧配置没有 memory 字段时仍按开启处理。
	legacy := []byte(`{"model":{"baseUrl":"https://api.deepseek.com/v1","modelName":"deepseek-chat"}}`)
	if err := os.WriteFile(ConfigFilePath(), legacy, 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	legacyCfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig legacy: %v", err)
	}
	if !legacyCfg.MemoryEnabled() {
		t.Fatal("legacy config without memory field must fall back to enabled")
	}

	// 4. 显式 true 写盘后保持开启。
	enabled := true
	legacyCfg.Memory.Enabled = &enabled
	if err := SaveConfig(legacyCfg); err != nil {
		t.Fatalf("SaveConfig enabled: %v", err)
	}
	final, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig final: %v", err)
	}
	if !final.MemoryEnabled() {
		t.Fatal("explicit memory.enabled=true must survive save/load")
	}
}
