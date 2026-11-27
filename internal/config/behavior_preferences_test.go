package config

import "testing"

// 「离开电脑时」与「消息输入」是本次新增的应用行为偏好。
// 全部用指针，缺失字段必须回落到原行为：保持唤醒默认关闭（不改变系统电源行为），
// Ctrl+Enter 发送默认关闭（Enter 仍是发送），运行中发送默认排队。

func TestBehaviorConfigKeepAwakeDefaultsOff(t *testing.T) {
	var b BehaviorConfig
	b.Normalize()
	if b.IsKeepAwake() {
		t.Error("缺失的 keepAwake 字段必须回落为关闭")
	}

	on := true
	b.KeepAwake = &on
	if !b.IsKeepAwake() {
		t.Error("显式开启后应为 true")
	}

	off := false
	b.KeepAwake = &off
	if b.IsKeepAwake() {
		t.Error("显式关闭后应为 false")
	}
}

func TestBehaviorConfigSendModeNormalize(t *testing.T) {
	var b BehaviorConfig
	b.Normalize()
	if b.SendMode() != SendModeQueue {
		t.Errorf("缺失的 sendMode 应回落为排队，得到 %q", b.SendMode())
	}

	// 已知取值保留。
	b.SendModeValue = SendModeSteer
	b.Normalize()
	if b.SendMode() != SendModeSteer {
		t.Errorf("显式插话应保留，得到 %q", b.SendMode())
	}

	// 未知取值收敛回排队，避免手改配置文件写入乱码后行为undefined。
	b.SendModeValue = "nonsense"
	b.Normalize()
	if b.SendMode() != SendModeQueue {
		t.Errorf("未知取值应回落为排队，得到 %q", b.SendMode())
	}
}

func TestBehaviorConfigCtrlEnterDefaultsOff(t *testing.T) {
	var b BehaviorConfig
	b.Normalize()
	if b.IsCtrlEnterSend() {
		t.Error("缺失的 ctrlEnterSend 字段必须回落为关闭（Enter 仍发送）")
	}

	on := true
	b.CtrlEnterSend = &on
	if !b.IsCtrlEnterSend() {
		t.Error("显式开启后应为 true")
	}
}

// Normalize 不能把已设置的其他字段抹掉。
func TestBehaviorConfigNormalizeKeepsOtherFields(t *testing.T) {
	on := true
	b := BehaviorConfig{
		CloseAction:   CloseActionQuit,
		KeepAwake:     &on,
		CtrlEnterSend: &on,
		SendModeValue: SendModeSteer,
	}
	b.Normalize()

	if b.CloseAction != CloseActionQuit {
		t.Errorf("CloseAction 被改写为 %q", b.CloseAction)
	}
	if !b.IsKeepAwake() || !b.IsCtrlEnterSend() {
		t.Error("Normalize 清掉了已设置的布尔开关")
	}
	if b.SendMode() != SendModeSteer {
		t.Errorf("SendMode 被改写为 %q", b.SendMode())
	}
}

// 新增字段必须能经 JSON 往返保存与读取（config_json 按结构体整体序列化）。
func TestBehaviorConfigJSONRoundTrip(t *testing.T) {
	home := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(home)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	on := true
	cfg := DefaultConfig()
	cfg.Behavior = BehaviorConfig{
		CloseAction:   CloseActionQuit,
		KeepAwake:     &on,
		CtrlEnterSend: &on,
		SendModeValue: SendModeSteer,
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !loaded.Behavior.IsKeepAwake() {
		t.Error("keepAwake 未往返")
	}
	if !loaded.Behavior.IsCtrlEnterSend() {
		t.Error("ctrlEnterSend 未往返")
	}
	if loaded.Behavior.SendMode() != SendModeSteer {
		t.Errorf("sendMode = %q, want steer", loaded.Behavior.SendMode())
	}
	if loaded.Behavior.CloseAction != CloseActionQuit {
		t.Errorf("closeAction = %q, want quit", loaded.Behavior.CloseAction)
	}
}
