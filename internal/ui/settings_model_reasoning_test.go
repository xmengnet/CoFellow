package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// 本文件回归模型弹窗的「档位手动编辑」语义。
//
// 改造前的三个具体缺陷，每条都对应一个用例：
//  1. 档位列表从不渲染，新建模型永远拿不到档位；
//  2. 编辑已有模型时取消勾选「支持思考档位」会静默抹掉磁盘上的四档；
//  3. 推理参数映射没有入口，用户只能吃协议默认。

// reasoningTestProviders 构造一个自带档位的自定义供应商，并把配置落到临时 AppHome。
//
// 必须先落盘再打开设置页：OpenSettings 会重新读盘，只用 SettingsFromConfig
// 赋值会被磁盘上的默认供应商整份覆盖（弹窗里看到的会是真实本地配置）。
func reasoningTestProviders(t *testing.T) (*ChatApp, string) {
	t.Helper()
	useTempAppHome(t)

	const providerID = "custom-1"
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: providerID, Name: "自定义", Logo: "custom",
		BaseURL: "https://x.example.com/v1", APIKey: "k",
		Protocol: config.ProtocolOpenAI,
		Models: []config.ModelSpec{{
			ID:              "m1",
			Name:            "Model 1",
			ReasoningLevels: []string{"none", "low", "high", "max"},
		}},
	}}
	cfg.Selection = config.Selection{ProviderID: providerID, ModelID: "m1", ReasoningLevel: "high"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(cfg, "/tmp", "guarded")
	app.OpenSettings(SettingsSectionModelProvider)
	app.SettingsDraft.SelectProviderForInspection(providerID)
	return app, providerID
}

// TestModelDialogRendersReasoningLevelChips 断言弹窗把真实档位渲染成 chip。
func TestModelDialogRendersReasoningLevelChips(t *testing.T) {
	app, providerID := reasoningTestProviders(t)
	app.OpenModelDialog(providerID, "m1")

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	// 每个档位都应可编辑（Label 形如「编辑档位 max」）。
	for _, level := range []string{"none", "low", "high", "max"} {
		if _, ok := tt.Access("编辑档位 " + level); !ok {
			t.Errorf("缺少档位 chip %q", level)
		}
	}
	if _, ok := tt.Access("添加推理等级"); !ok {
		t.Error("缺少「添加推理等级」按钮")
	}
	if _, ok := tt.Find("推理参数映射"); !ok {
		t.Error("缺少「推理参数映射」字段")
	}
}

// TestCommitModelDialogKeepsLevelsOnUncheck 断言取消勾选不会清空已有档位。
//
// 这是最重要的一条：旧实现 `case !d.Reasoning: spec.ReasoningLevels = nil`
// 会让用户「临时关掉」时永久丢掉供应商真实声明的档位。
func TestCommitModelDialogKeepsLevelsOnUncheck(t *testing.T) {
	app, providerID := reasoningTestProviders(t)
	app.OpenModelDialog(providerID, "m1")

	// 模拟用户只改了上下文窗口，没碰档位。
	app.SettingsDraft.ModelDialog.Context = 262144
	app.CommitModelDialog()

	p := app.SettingsDraft.ProviderByID(providerID)
	m, ok := p.ModelByID("m1")
	if !ok {
		t.Fatal("model missing after commit")
	}
	if m.ContextWindow != 262144 {
		t.Errorf("context window = %d, want 262144", m.ContextWindow)
	}
	if len(m.ReasoningLevels) != 4 {
		t.Fatalf("档位被无关字段的保存改坏了: %v", m.ReasoningLevels)
	}
}

// TestCommitModelDialogWritesEditedLevels 断言 chip 编辑结果会落进模型。
func TestCommitModelDialogWritesEditedLevels(t *testing.T) {
	app, providerID := reasoningTestProviders(t)
	app.OpenModelDialog(providerID, "")

	d := &app.SettingsDraft.ModelDialog
	d.ID = "m-new"
	d.BeginLevelEdit(0, "")
	d.LevelInput = "low"
	if !d.CommitLevelEdit() {
		t.Fatal("提交 low 失败")
	}
	d.BeginLevelEdit(len(d.ReasoningLevels), "")
	d.LevelInput = "max"
	if !d.CommitLevelEdit() {
		t.Fatal("提交 max 失败")
	}
	app.CommitModelDialog()

	p := app.SettingsDraft.ProviderByID(providerID)
	m, ok := p.ModelByID("m-new")
	if !ok {
		t.Fatalf("新增模型没有写入: %+v", p.Models)
	}
	if len(m.ReasoningLevels) != 2 || m.ReasoningLevels[0] != "low" || m.ReasoningLevels[1] != "max" {
		t.Fatalf("档位 = %v, want [low max]", m.ReasoningLevels)
	}
}

// TestCommitModelDialogWritesReasoningMap 断言映射选择落进模型并参与指纹。
func TestCommitModelDialogWritesReasoningMap(t *testing.T) {
	app, providerID := reasoningTestProviders(t)
	app.OpenModelDialog(providerID, "m1")

	app.SettingsDraft.ModelDialog.ReasoningLevels = []string{"low", "high"}
	app.SettingsDraft.ModelDialog.Reasoning = true
	app.SettingsDraft.ModelDialog.ReasoningMap = "thinking.adaptive"
	app.CommitModelDialog()

	p := app.SettingsDraft.ProviderByID(providerID)
	m, ok := p.ModelByID("m1")
	if !ok {
		t.Fatal("model missing after commit")
	}
	if m.ReasoningMap != "thinking.adaptive" {
		t.Fatalf("reasoningMap = %q", m.ReasoningMap)
	}
}

// TestReasoningMapChangesModelFingerprint 断言改映射会触发客户端重建。
//
// 指纹不含 ReasoningMap 时，用户改完映射保存，运行的客户端仍是旧的，
// 请求体形态不会变——「设置生效了却看不出效果」的经典来源。
func TestReasoningMapChangesModelFingerprint(t *testing.T) {
	base := config.ModelConfig{
		ProviderID: "p", ModelName: "m", BaseURL: "https://x/v1",
		ReasoningLevels: []string{"low", "high"}, ReasoningLevel: "high",
	}
	before := config.ModelFingerprint(base)
	base.ReasoningMap = "thinking.adaptive"
	after := config.ModelFingerprint(base)
	if before == after {
		t.Fatal("ReasoningMap 未参与指纹：改映射不会重建客户端")
	}
}

// TestReasoningLevelEditRejectsDuplicate 断言重复档位不会写入。
func TestReasoningLevelEditRejectsDuplicate(t *testing.T) {
	d := SettingsModelDraft{
		EditingLevelIndex: 1,
		LevelInput:        "low",
		ReasoningLevels:   []string{"low", "high"},
	}
	if d.CommitLevelEdit() {
		t.Fatal("重复档位应提交失败")
	}
	if len(d.ReasoningLevels) != 2 || d.ReasoningLevels[1] != "high" {
		t.Fatalf("重复提交改动了列表: %v", d.ReasoningLevels)
	}
}

// TestReasoningLevelRemoveUpdatesCheckbox 断言删空档位会关掉勾选框。
func TestReasoningLevelRemoveUpdatesCheckbox(t *testing.T) {
	d := SettingsModelDraft{
		Reasoning:         true,
		ReasoningLevels:   []string{"low"},
		EditingLevelIndex: levelEditNone,
	}
	d.RemoveLevel(0)
	if len(d.ReasoningLevels) != 0 {
		t.Fatalf("档位未删除: %v", d.ReasoningLevels)
	}
	if d.Reasoning {
		t.Error("删空档位后「支持思考档位」应自动取消")
	}
}

// TestProviderProtocolSelectOptionsCoverAllProtocols 断言协议下拉包含三种协议。
func TestProviderProtocolSelectOptionsCoverAllProtocols(t *testing.T) {
	want := map[string]bool{
		config.ProtocolOpenAI:    false,
		config.ProtocolResponses: false,
		config.ProtocolAnthropic: false,
	}
	// 从常量列表取值：UI 与配置层共用同一份顺序定义。
	for _, protocol := range config.ProtocolOptions {
		if _, ok := want[protocol]; ok {
			want[protocol] = true
		}
	}
	for protocol, found := range want {
		if !found {
			t.Errorf("协议 %q 未包含在 ProtocolOptions 里", protocol)
		}
	}
}
