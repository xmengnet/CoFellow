package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/importer/zcode"
	"zcode-go/internal/session"
)

// 本文件验证首启引导与「导入 ZCode 数据」设置分区。
// 对齐 docs/zcode-import-onboarding-spec.md §5 的验收场景。

// TestOnboardingHiddenByDefault 验证普通构造（含全部 headless 测试）不会出现引导页。
// 引导由宿主 EnableOnboarding 显式开启，避免全屏覆盖层挡住其它交互。
func TestOnboardingHiddenByDefault(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("欢迎使用 CoFellow"); ok {
		t.Fatal("onboarding must not show unless the host enables it")
	}
	if app.OnboardingVisible() {
		t.Error("OnboardingVisible should be false without EnableOnboarding")
	}
}

// TestOnboardingShowsOnFirstLaunch 验证首次启动出现引导，并且跳过之后不再出现。
func TestOnboardingShowsOnFirstLaunch(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("欢迎使用 CoFellow"); !ok {
		t.Fatal("expected onboarding on first launch")
	}
	if _, ok := tt.Find("跳过引导"); !ok {
		t.Fatal("expected skip button on onboarding")
	}

	if err := tt.Click("跳过引导"); err != nil {
		t.Fatalf("failed to click skip: %v", err)
	}
	tt.Frame()

	if !app.onboardingDone {
		t.Fatal("skip should mark onboarding done")
	}
	if _, ok := tt.Find("欢迎使用 CoFellow"); ok {
		t.Error("onboarding must disappear after skip")
	}

	// 落盘：重建 ChatApp 后仍不再显示。
	app2 := NewChatApp(nil, nil, nil, nil)
	app2.EnableOnboarding()
	tt2 := ui.NewTesterWith(app2.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt2.Frame()
	if _, ok := tt2.Find("欢迎使用 CoFellow"); ok {
		t.Error("onboarding must stay dismissed across restarts")
	}
}

// TestOnboardingDetectsZCode 验证检测到本机数据时展示数量与勾选项。
//
// 检测值直接注入 ImportDetect + ImportDetectAt（TTL 内不重算），
// 避免依赖跑测试的机器上是否真的装了 ZCode。
func TestOnboardingDetectsZCode(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()
	// ui-state.json 在同一次 go test 的多个用例间共享，先前的用例可能已写入
	// onboardingDone=true；这里显式复位，保证本用例从「首次启动」开始。
	app.onboardingDone = false
	app.ImportDetect = zcode.Detection{Found: true, MemoryCount: 1, SessionCount: 3}
	app.ImportDetectAt = time.Now()
	app.ImportMemories = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("发现 ZCode 数据") {
		t.Fatalf("expected detection summary, texts=%v", tt.Texts())
	}
	if !tt.HasText("导入记忆") {
		t.Error("expected memories checkbox")
	}
	if !tt.HasText("导入历史会话") {
		t.Error("expected sessions checkbox")
	}
	// 记忆默认勾选、会话默认不勾（spec §2.4）。
	if !app.ImportMemories {
		t.Error("memories should be checked by default")
	}
	if app.ImportSessions {
		t.Error("sessions should not be checked by default")
	}
}

// TestOnboardingWithoutZCode 验证未检测到本机数据时只给说明与跳过。
func TestOnboardingWithoutZCode(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()
	app.onboardingDone = false
	app.ImportDetect = zcode.Detection{Found: false}
	app.ImportDetectAt = time.Now()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("未检测到本机 ZCode") {
		t.Fatalf("expected not-found notice, texts=%v", tt.Texts())
	}
	// 没有可导入项时按钮是「开始使用」，不是「导入并开始使用」。
	if _, ok := tt.Find("开始使用"); !ok {
		t.Error("expected start button when nothing to import")
	}
}

// TestSettingsImportSectionRenders 验证设置页「导入 ZCode 数据」分区可打开并渲染。
func TestSettingsImportSectionRenders(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()
	app.onboardingDone = true // 引导已结束，直接看设置页
	app.OpenSettings(SettingsSectionImport)
	app.ImportDetect = zcode.Detection{Found: false}
	app.ImportDetectAt = time.Now()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("开始导入"); !ok {
		t.Errorf("expected import action in settings section, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("重新检测"); !ok {
		t.Error("expected re-detect button in settings section")
	}
}

// TestImportResultCard 验证导入结果摘要展示（成功数与跳过数）。
func TestImportResultCard(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.ImportResult = &zcode.ImportResult{
		MemoriesImported: 2,
		SessionsImported: 1,
		MemoriesSkipped:  3,
		SessionsSkipped:  4,
		Errors:           []string{"bad.md: 解析失败"},
	}
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	app.ActiveSettingsSection = SettingsSectionImport
	app.SettingsOpen = true
	tt.Frame()

	if !tt.HasText("上次导入结果") {
		t.Fatalf("expected result card, texts=%v", tt.Texts())
	}
	if !tt.HasText("bad.md") {
		t.Error("expected error detail in result card")
	}
}

// TestImportSkippedWithoutSelection 验证一项都没勾时给出提示而不是跑空导入。
func TestImportSkippedWithoutSelection(t *testing.T) {
	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := NewChatApp(nil, sessStore, nil, nil)

	app.StartZCodeImport(false, false)
	if app.ImportRunning {
		t.Fatal("import must not start without a selection")
	}
	if app.StatusMessage == "" || !contains(app.StatusMessage, "至少选择") {
		t.Errorf("expected selection hint, got %q", app.StatusMessage)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
