package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/powermgr"
)

// 设置页「常规」保留应用级行为；Agent 行为已迁往「行为与工具」。
func TestGeneralSettingsGroups(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionGeneral)

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	// 新增分组在页面下部，滚动到底才能收集到全部文本。
	joined := settingsAllText(tt)
	for _, want := range []string{"界面语言", "离开电脑时", "保持电脑唤醒"} {
		if !strings.Contains(joined, want) {
			t.Errorf("设置页缺少 %q", want)
		}
	}
	if strings.Contains(joined, "执行策略") {
		t.Error("执行策略分组应已删除")
	}
	if strings.Contains(joined, "运行中发送方式") {
		t.Error("运行中发送方式应已迁到「行为与工具」")
	}
}

// 「行为与工具」分区必须包含工具加载、消息输入与 Agent 行为三组。
func TestAgentBehaviorSettingsGroups(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	tt := ui.NewTester(app.View, 1180, 1200)
	tt.Frame()
	joined := settingsAllText(tt)
	for _, want := range []string{
		"Agent 工具", "工具加载", "按需加载", "全量下发",
		"消息输入", "运行中发送方式",
		"Agent 行为", "回复语言", "提问自动继续", "子智能体总在后台运行",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("行为与工具页缺少 %q", want)
		}
	}
}

// 子智能体总在后台运行：写盘后投影到草稿，并回调宿主。
func TestSetAgentAlwaysBackgroundWritesAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	var got []bool
	app.OnAgentAlwaysBackgroundChanged = func(enabled bool) { got = append(got, enabled) }

	app.SetAgentAlwaysBackground(false)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Behavior.IsAgentAlwaysBackground() {
		t.Fatal("disk agentAlwaysBackground should be false")
	}
	if app.SettingsDraft.AgentAlwaysBackground {
		t.Fatal("draft agentAlwaysBackground should be false")
	}
	if len(got) != 1 || got[0] != false {
		t.Fatalf("callback = %v, want [false]", got)
	}

	app.SetAgentAlwaysBackground(true)
	if !app.SettingsDraft.AgentAlwaysBackground {
		t.Fatal("draft agentAlwaysBackground should be true")
	}
}

// 回复语言：写盘后规范化、清空会删除字段，并同步草稿。
func TestSetReplyLanguageWritesAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	app.SetReplyLanguage("  简体中文  ")
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Behavior.ReplyLanguageValue(); got != "简体中文" {
		t.Fatalf("replyLanguage = %q, want 简体中文", got)
	}
	if app.SettingsDraft.ReplyLanguage != "简体中文" || app.SettingsDraft.replyLanguageSaved != "简体中文" {
		t.Fatalf("draft not projected: language=%q saved=%q",
			app.SettingsDraft.ReplyLanguage, app.SettingsDraft.replyLanguageSaved)
	}

	app.SetReplyLanguage("")
	cfg, _ = config.LoadConfig()
	if got := cfg.Behavior.ReplyLanguageValue(); got != "" {
		t.Fatalf("replyLanguage = %q, want empty", got)
	}
	if app.SettingsDraft.ReplyLanguage != "" {
		t.Fatalf("draft reply language = %q, want empty", app.SettingsDraft.ReplyLanguage)
	}
}

// 提问自动继续：写盘后投影到草稿，并回调宿主。
func TestSetAskAutoContinueWritesAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	var got []bool
	app.OnAskAutoContinueChanged = func(enabled bool) { got = append(got, enabled) }

	app.SetAskAutoContinue(false)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Behavior.IsAskAutoContinue() {
		t.Fatal("disk askAutoContinue should be false")
	}
	if app.SettingsDraft.AskAutoContinue {
		t.Fatal("draft ask auto continue should be false")
	}
	if len(got) != 1 || got[0] != false {
		t.Fatalf("callback = %v, want [false]", got)
	}

	app.SetAskAutoContinue(true)
	if !app.SettingsDraft.AskAutoContinue {
		t.Fatal("draft ask auto continue should be true")
	}
}

// settingsAllText 滚动收集设置页全文，避免断言依赖分组是否恰好落在首屏。
func settingsAllText(tt *ui.Tester) string {
	var b strings.Builder
	b.WriteString(strings.Join(tt.Texts(), " ¶ "))
	for i := 0; i < 12; i++ {
		tt.Move(700, 600)
		tt.Scroll(700, 600, 0, 300)
		tt.Frame()
		b.WriteString(" ¶ ")
		b.WriteString(strings.Join(tt.Texts(), " ¶ "))
	}
	return b.String()
}

// 「保持电脑唤醒」开关写盘后要投影到 UI 与底层服务。
func TestSetKeepAwakeWritesAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	app.SetKeepAwake(true)
	if !app.KeepAwake {
		t.Error("UI 投影未更新")
	}
	if !app.SettingsDraft.KeepAwake {
		t.Error("设置草稿未更新")
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.Behavior.IsKeepAwake() {
		t.Error("磁盘上未保存 keepAwake=true")
	}

	app.SetKeepAwake(false)
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Behavior.IsKeepAwake() {
		t.Error("磁盘上未保存 keepAwake=false")
	}
}

// 保持唤醒写盘应同步驱动底层服务（无 KeepAwake 能力时为惰性）。
func TestSetKeepAwakeDrivesManager(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	k := &countingKeeper{}
	app.PowerMgr = newPowerManagerForTest(k)

	app.SetKeepAwake(true)
	if k.acquires != 1 {
		t.Errorf("开启后 Acquire 次数 = %d, want 1", k.acquires)
	}
	app.SetKeepAwake(false)
	if k.releases != 1 {
		t.Errorf("关闭后 release 次数 = %d, want 1", k.releases)
	}
}

// 消息输入两项写盘：分段与开关互不覆盖。
func TestSetComposerPreferencesKeepsBothFields(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	app.SetComposerPreferences(true, config.SendModeSteer)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.Behavior.IsCtrlEnterSend() {
		t.Error("ctrlEnterSend 未写盘")
	}
	if cfg.Behavior.SendMode() != config.SendModeSteer {
		t.Errorf("sendMode = %q, want steer", cfg.Behavior.SendMode())
	}

	// 只改分段：Ctrl+Enter 开关必须保持 true，不能被覆盖回默认。
	app.SetComposerPreferences(true, config.SendModeQueue)
	cfg, _ = config.LoadConfig()
	if !cfg.Behavior.IsCtrlEnterSend() {
		t.Error("改发送方式时把 Ctrl+Enter 开关清掉了")
	}
	if cfg.Behavior.SendMode() != config.SendModeQueue {
		t.Errorf("sendMode = %q, want queue", cfg.Behavior.SendMode())
	}
}

// 打开设置页时草稿必须来自磁盘，而不是零值。
func TestSettingsDraftCarriesBehaviorFromDisk(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	on := true
	cfg.Behavior.KeepAwake = &on
	cfg.Behavior.CtrlEnterSend = &on
	cfg.Behavior.SendModeValue = config.SendModeSteer
	cfg.Behavior.CloseAction = config.CloseActionQuit
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app.OpenSettings(SettingsSectionGeneral)

	if !app.SettingsDraft.KeepAwake {
		t.Error("KeepAwake 草稿未从磁盘读取")
	}
	if !app.SettingsDraft.CtrlEnterSend {
		t.Error("CtrlEnterSend 草稿未从磁盘读取")
	}
	if app.SettingsDraft.SendMode != config.SendModeSteer {
		t.Errorf("SendMode 草稿 = %q, want steer", app.SettingsDraft.SendMode)
	}
	if app.SettingsDraft.CloseAction != config.CloseActionQuit {
		t.Errorf("CloseAction 草稿 = %q, want quit", app.SettingsDraft.CloseAction)
	}
}

// 改关闭行为不能抹掉同一段里的其它偏好。
func TestSetCloseBehaviorKeepsOtherPreferences(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	on := true
	cfg.Behavior.KeepAwake = &on
	cfg.Behavior.CtrlEnterSend = &on
	cfg.Behavior.SendModeValue = config.SendModeSteer
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	app.KeepAwake = true
	app.CtrlEnterSend = true
	app.SendMode = config.SendModeSteer

	app.SetCloseBehavior(config.CloseActionQuit)

	cfg, _ = config.LoadConfig()
	if !cfg.Behavior.IsKeepAwake() {
		t.Error("改关闭行为把 keepAwake 抹掉了")
	}
	if !cfg.Behavior.IsCtrlEnterSend() {
		t.Error("改关闭行为把 ctrlEnterSend 抹掉了")
	}
	if cfg.Behavior.SendMode() != config.SendModeSteer {
		t.Error("改关闭行为把 sendMode 抹掉了")
	}
}

// 配置热更新要投影保持唤醒，并驱动底层服务。
func TestApplyExternalConfigProjectsBehavior(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	k := &countingKeeper{}
	app.PowerMgr = newPowerManagerForTest(k)

	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	on := true
	cfg.Behavior.KeepAwake = &on
	cfg.Behavior.CtrlEnterSend = &on
	cfg.Behavior.SendModeValue = config.SendModeSteer

	app.ApplyExternalConfig(cfg)

	if !app.KeepAwake || !app.CtrlEnterSend {
		t.Error("热更新后 UI 投影未同步")
	}
	if app.SendMode != config.SendModeSteer {
		t.Errorf("SendMode 投影 = %q, want steer", app.SendMode)
	}
	if k.acquires != 1 {
		t.Errorf("热更新开启保持唤醒后 Acquire 次数 = %d, want 1", k.acquires)
	}
}

// countingKeeper 统计底层持锁次数，供行为服务断言。
type countingKeeper struct {
	acquires int
	releases int
}

func (c *countingKeeper) Acquire(string) func() {
	c.acquires++
	var once bool
	return func() {
		if once {
			return
		}
		once = true
		c.releases++
	}
}

// newPowerManagerForTest 用统计 Keeper 建立行为服务。
func newPowerManagerForTest(k *countingKeeper) *powermgr.Manager {
	return powermgr.New(k)
}

// 回归：询问弹窗里选关闭行为，也不能抹掉同段里的其它偏好。
func TestCloseConfirmChoiceKeepsOtherPreferences(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	on := true
	cfg.Behavior.KeepAwake = &on
	cfg.Behavior.CtrlEnterSend = &on
	cfg.Behavior.SendModeValue = config.SendModeSteer
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	app.KeepAwake = true
	app.CtrlEnterSend = true
	app.SendMode = config.SendModeSteer

	app.mu.Lock()
	app.closeConfirm.Open = true
	app.mu.Unlock()
	app.setCloseChoiceFromConfirm(config.CloseActionQuit)

	if !app.KeepAwake || !app.CtrlEnterSend {
		t.Error("询问弹窗选关闭行为后，界面投影被抹掉了")
	}
	cfg, _ = config.LoadConfig()
	if !cfg.Behavior.IsKeepAwake() || !cfg.Behavior.IsCtrlEnterSend() {
		t.Error("询问弹窗选关闭行为后，磁盘上的其它偏好被抹掉了")
	}
}

// 询问弹窗只保留一句说明：标题 + 一句后果 + 两个按钮。
//
// 原先有三层灰字（简介 + 按钮下方再补一句后果），小弹窗里堆成一片、读起来碎。
// 这里断言实际渲染出的文本行数，防止以后又把说明加回去。
func TestCloseConfirmDialogKeepsCopyTight(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.mu.Lock()
	app.closeConfirm.Open = true
	app.mu.Unlock()

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()

	var texts []string
	for _, s := range tt.Texts() {
		s = strings.TrimSpace(s)
		if s != "" {
			texts = append(texts, s)
		}
	}
	joined := strings.Join(texts, " ¶ ")

	if !strings.Contains(joined, "关闭主窗口时") {
		t.Fatalf("弹窗标题缺失，实际文本: %v", texts)
	}
	if !strings.Contains(joined, "最小化后留在状态栏") {
		t.Error("缺少「最小化」的真实语义说明")
	}
	// 不再出现原先那两句冗长铺垫。
	for _, gone := range []string{"每次关闭都按此设置执行", "可随时在设置里修改"} {
		if strings.Contains(joined, gone) {
			t.Errorf("弹窗仍包含已删除的冗长文案 %q", gone)
		}
	}
}
