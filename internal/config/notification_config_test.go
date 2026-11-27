package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestNotificationConfig_DefaultsEnabled 旧配置没有 notifications 段时按开启处理：
// 通知是有价值的新能力，默认关闭会让用户以为功能不存在。
func TestNotificationConfig_DefaultsEnabled(t *testing.T) {
	var c NotificationConfig
	c.Normalize()
	if !c.IsEnabled() {
		t.Fatal("missing notifications section should default to enabled")
	}
	if !c.IsSoundEnabled() {
		t.Fatal("sound should default to enabled")
	}
	if !c.IsAskEnabled() {
		t.Fatal("ask notifications should default to enabled")
	}
	if !c.IsAutomationEnabled() {
		t.Fatal("automation notifications should default to enabled")
	}
}

// TestNotificationConfig_ExplicitFalseKept 显式关闭必须被尊重，不能被 Normalize 改回来
// （否则用户在设置页关掉通知，下次启动又被打开）。
func TestNotificationConfig_ExplicitFalseKept(t *testing.T) {
	f := false
	c := NotificationConfig{Enabled: &f, Sound: &f, OnAsk: &f, OnAutomation: &f}
	c.Normalize()
	if c.IsEnabled() {
		t.Fatal("explicit false must survive Normalize")
	}
	if c.IsSoundEnabled() || c.IsAskEnabled() || c.IsAutomationEnabled() {
		t.Fatal("explicit false sub-switches must survive Normalize")
	}
}

// TestNotificationConfig_RoundTripJSON 配置必须能无损往返磁盘 schema：
// 漏写 appConfigWire 会让保存静默丢字段（反射测试也覆盖这一点）。
func TestNotificationConfig_RoundTripJSON(t *testing.T) {
	on, off := true, false
	cfg := DefaultConfig()
	cfg.Notifications = NotificationConfig{
		Enabled:      &on,
		Sound:        &off,
		OnAsk:        &on,
		OnAutomation: &off,
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	back := DefaultConfig()
	if err := json.Unmarshal(data, back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !back.Notifications.IsEnabled() {
		t.Fatal("enabled lost in round trip")
	}
	if back.Notifications.IsSoundEnabled() {
		t.Fatal("sound=false lost in round trip")
	}
	if !back.Notifications.IsAskEnabled() {
		t.Fatal("onAsk lost in round trip")
	}
	if back.Notifications.IsAutomationEnabled() {
		t.Fatal("onAutomation=false lost in round trip")
	}
}

// TestLoadConfig_NormalizesNotifications 读盘后缺失字段必须收敛成显式布尔，
// 保证设置页读到的永远是可用值。
func TestLoadConfig_NormalizesNotifications(t *testing.T) {
	home := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(home)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	path := filepath.Join(home, "config.json")
	if err := os.WriteFile(path, []byte(`{"model":{"temperature":0.2}}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.Notifications.IsEnabled() {
		t.Fatal("missing notifications section should normalize to enabled")
	}
	// 收敛后的配置写盘时必须是显式布尔：否则每个旧配置都会反复经历默认值推断。
	if cfg.Notifications.Enabled == nil {
		t.Fatal("Normalize must fill pointer fields before save")
	}
}
