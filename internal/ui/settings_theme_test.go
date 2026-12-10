package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestThemeCatalog_BuiltinGroups 钉住设置页的两组主题：
// 浅色组有 Lobe + Catppuccin Latte，深色组有 Lobe + 三个 Catppuccin 深色 flavor，
// 且深色组按 order 把 Mocha 排在最前（用户最常用）。
func TestThemeCatalog_BuiltinGroups(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cat := newThemeCatalog(themesDir())
	cat.reload()

	light := cat.list(false)
	dark := cat.list(true)

	wantLight := []string{
		config.ThemeLobe,
		"catppuccin-latte", "dracula-alucard", "gruvbox-light", "one-light",
		"rose-pine-dawn", "tokyonight-day", "everforest-light", "kanagawa-lotus",
	}
	if len(light) != len(wantLight) {
		t.Fatalf("浅色主题 = %d 个，期望 %d", len(light), len(wantLight))
	}
	for i, want := range wantLight {
		if light[i].ID != want {
			t.Fatalf("浅色主题第 %d 个 = %q，期望 %q", i, light[i].ID, want)
		}
	}
	wantDark := []string{
		config.ThemeLobe,
		"catppuccin-mocha", "catppuccin-macchiato", "catppuccin-frappe",
		"dracula", "nord", "gruvbox-dark", "one-dark",
		"rose-pine", "rose-pine-moon", "tokyonight-night", "everforest-dark", "kanagawa-wave",
	}
	if len(dark) != len(wantDark) {
		t.Fatalf("深色主题 = %d 个，期望 %d", len(dark), len(wantDark))
	}
	for i, want := range wantDark {
		if dark[i].ID != want {
			t.Fatalf("深色主题第 %d 个 = %q，期望 %q", i, dark[i].ID, want)
		}
	}
	if errs := cat.errors(); len(errs) != 0 {
		t.Fatalf("干净目录不应有错误：%v", errs)
	}
}

// TestThemeCatalog_EntryFallsBackToLobe 未知 id 或明暗不匹配都要回落，
// 不能把一张浅色主题硬塞进深色界面。
func TestThemeCatalog_EntryFallsBackToLobe(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cat := newThemeCatalog(themesDir())
	cat.reload()

	if got := cat.entry("does-not-exist", false); got.ID != config.ThemeLobe || got.Dark {
		t.Fatalf("未知 id 应回落 Lobe 浅色，得到 %q dark=%v", got.ID, got.Dark)
	}
	// latte 是浅色主题，被要求当深色用时要回落。
	if got := cat.entry("catppuccin-latte", true); got.ID != config.ThemeLobe || !got.Dark {
		t.Fatalf("明暗不匹配应回落 Lobe 深色，得到 %q dark=%v", got.ID, got.Dark)
	}
	if got := cat.entry("catppuccin-mocha", true); got.ID != "catppuccin-mocha" {
		t.Fatalf("合法主题不应被替换，得到 %q", got.ID)
	}
}

// TestThemeCatalog_UserThemeFromDisk 用户目录里的 JSON 要出现在列表里，
// 坏文件单独上报但不影响其它主题。
func TestThemeCatalog_UserThemeFromDisk(t *testing.T) {
	prev := config.AppHome()
	home := t.TempDir()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	dir := themesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	good := `{"id":"my-mocha","name":"我的深色","appearance":"dark","palette":{"bg":"#101018","fg":"#eeeeee"},"roles":{"bgLayout":"bg","text":"fg"}}`
	if err := os.WriteFile(filepath.Join(dir, "my-mocha.json"), []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte(`{"id":"broken"`), 0o644); err != nil {
		t.Fatal(err)
	}

	cat := newThemeCatalog(dir)
	cat.reload()

	entry := cat.entry("my-mocha", true)
	if entry.ID != "my-mocha" {
		t.Fatalf("用户主题没有加载：%q", entry.ID)
	}
	if entry.Tokens.BgLayout.R != 0x10 {
		t.Fatalf("用户主题没有生效：BgLayout=%v", entry.Tokens.BgLayout)
	}
	if len(cat.errors()) == 0 {
		t.Fatal("坏文件应上报错误")
	}
}

// TestApplyTheme_UsesSelectedTheme 是「设置页选中即换肤」的契约：
// 浅色模式取 ThemeLight，深色模式取 ThemeDark。
func TestApplyTheme_UsesSelectedTheme(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance = config.AppearanceConfig{
		ThemeMode:  config.ThemeModeLight,
		ThemeLight: "catppuccin-latte",
		ThemeDark:  "catppuccin-mocha",
	}
	app.Appearance.Normalize()

	var light ui.Color
	ui.NewTesterWith(func(c *ui.Context) {
		app.applyTheme(c)
		light = Tokens(c).BgLayout
	}, 400, 300, ui.TesterOptions{Dark: true}).Frame()
	// latte 的 mantle #e6e9ef
	if light.R != 0xe6 || light.G != 0xe9 || light.B != 0xef {
		t.Fatalf("浅色模式没有用 latte：%v", light)
	}

	app.Appearance.ThemeMode = config.ThemeModeDark
	app.Appearance.Normalize()
	var dark ui.Color
	ui.NewTesterWith(func(c *ui.Context) {
		app.applyTheme(c)
		dark = Tokens(c).BgLayout
	}, 400, 300, ui.TesterOptions{Dark: false}).Frame()
	// mocha 的 base #1e1e2e
	if dark.R != 0x1e || dark.G != 0x1e || dark.B != 0x2e {
		t.Fatalf("深色模式没有用 mocha：%v", dark)
	}
}

// TestCreateThemeFile_WritesEditableJSON 「新建主题」写出的文件必须能被
// 再加载回来，并立刻成为当前选中的主题。
func TestCreateThemeFile_WritesEditableJSON(t *testing.T) {
	prev := config.AppHome()
	home := t.TempDir()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance = config.DefaultAppearance()
	app.SettingsOpen = true
	app.SettingsDraft.Appearance = config.DefaultAppearance()
	app.SettingsDraft.Appearance.ThemeDark = "catppuccin-mocha"

	app.createThemeFile(true)

	if got := app.SettingsDraft.Appearance.ThemeDark; got == "" || got == "catppuccin-mocha" {
		t.Fatalf("新建后应选中新主题，实际 %q", got)
	}
	path := filepath.Join(themesDir(), app.SettingsDraft.Appearance.ThemeDark+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("主题文件没有写出来：%v", err)
	}
	entry := appThemeCatalog().entry(app.SettingsDraft.Appearance.ThemeDark, true)
	if entry.ID != app.SettingsDraft.Appearance.ThemeDark {
		t.Fatalf("新建的主题没有被目录加载：%q", entry.ID)
	}
	// 模板应当沿用 mocha 的底色，用户可以在此基础上改。
	if entry.Tokens.BgLayout.R != 0x1e {
		t.Fatalf("模板没有沿用当前主题：%v (%d bytes)", entry.Tokens.BgLayout, len(data))
	}

	// 再建一次不能撞 id。
	app.createThemeFile(true)
	if app.SettingsDraft.Appearance.ThemeDark == config.ThemeLobe {
		t.Fatal("第二次新建没有生成新 id")
	}
}

// TestAppearanceThemesSnapshot 导出含两组主题网格的外观页整页快照（高窗，
// 便于人工核对浅色/深色两栏的缩略图与选中态）。
func TestAppearanceThemesSnapshot(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionAppearance)

	tt := ui.NewTesterWith(app.View, 1180, 1500, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil framebuffer image")
	}
	path := filepath.Join(os.TempDir(), "cofellow_appearance_themes.png")
	savePNG(t, path, img)
	t.Logf("themes snapshot: %s", path)
}

// TestChatApp_MochaThemeSnapshot 整窗快照：换肤必须覆盖会话界面本身，
// 而不只是设置页里的主题卡片。
func TestChatApp_MochaThemeSnapshot(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance = config.AppearanceConfig{
		ThemeMode: config.ThemeModeDark,
		ThemeDark: "catppuccin-mocha",
	}
	app.Appearance.Normalize()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil framebuffer image")
	}
	path := filepath.Join(os.TempDir(), "cofellow_mocha_window.png")
	savePNG(t, path, img)
	t.Logf("mocha window: %s", path)
}

// TestThemeCard_ThumbnailFillsCardOnHover 钉住「缩略图必须满铺」：
//
// ui.Themed 本身是带主题底色的 Column，默认按内容宽度排布；如果不显式
// FillWidth，卡片右侧会露出面板底色——看起来像选中/悬停的卡片被灰块盖住一半。
// 未选中的卡片只有悬停时才会把卡片底色换掉，所以这个 bug 只在 hover 时露出来。
func TestThemeCard_ThumbnailFillsCardOnHover(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance = config.DefaultAppearance()
	app.Appearance.ThemeMode = config.ThemeModeDark
	app.OpenSettings(SettingsSectionAppearance)
	// OpenSettings 会从磁盘重灌草稿；这里让选中项停在 Lobe，Mocha 卡片处于未选中态。
	app.SettingsDraft.Appearance = app.Appearance

	tt := ui.NewTesterWith(app.View, 1180, 1500, ui.TesterOptions{Dark: true})
	tt.Frame()

	rect, ok := tt.Find("界面主题 Catppuccin Mocha")
	if !ok || rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("找不到主题卡片：%+v ok=%v", rect, ok)
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil framebuffer image")
	}
	// Mocha 的 BgLayout = base #1e1e2e；右侧内边缘必须仍是它。
	want := [3]uint8{0x1e, 0x1e, 0x2e}
	for _, fy := range []float32{0.3, 0.5, 0.7} {
		x := int(rect.X + rect.W - 8)
		y := int(rect.Y + rect.H*fy)
		r, g, b, _ := img.At(x, y).RGBA()
		if got := [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}; got != want {
			t.Fatalf("卡片右侧 (%d,%d) = %v，期望主题底色 %v（缩略图没有满铺）", x, y, got, want)
		}
	}
}
