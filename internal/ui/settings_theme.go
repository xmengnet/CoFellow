package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
	"liyp.cc/cofellow/pkg/themepalette"
)

// 本文件实现「设置 → 外观 → 界面主题」：
//   - 主题目录（内置 lobe + Catppuccin 四个 flavor + ~/.cofellow/themes/*.json）；
//   - 主题编译与缓存（pkg/themepalette 负责色值推导，这里只管生命周期）；
//   - 网格卡片、缩略图、「新建主题」与坏文件提示。
//
// 与代码高亮主题刻意同构：浅色一组、深色一组，跟随系统时按当前明暗取
// 对应的那一份，选中即生效并自动保存。

// themesDir 是用户主题目录，与 ~/.cofellow/config.json 同级。
func themesDir() string {
	return filepath.Join(config.AppHome(), "themes")
}

// uiTheme 是设置页上的一张界面主题卡片。
type uiTheme struct {
	ID      string
	Name    string
	Dark    bool
	Builtin bool
	Order   int
	// Tokens 是编译后的完整设计令牌，缩略图与 Theme 都由它派生。
	Tokens *theme.Tokens
	// Source 是原始主题声明，用于「新建主题」时复制成模板；lobe 没有。
	Source *themepalette.Theme
	// cfg 长期持有：lobe-mygo 的 NewConfig 会把每份 Config 记在全局表里，
	// 每帧/每次打开设置页都新建会持续增长。
	cfg *theme.Config
}

// themeCatalog 是当前进程可用的界面主题集合。
type themeCatalog struct {
	mu      sync.Mutex
	dir     string
	entries []*uiTheme
	errs    []string
	loaded  bool
}

func newThemeCatalog(dir string) *themeCatalog {
	return &themeCatalog{dir: dir}
}

func (cat *themeCatalog) newLobeEntry(dark bool) *uiTheme {
	name := locales.SettingsThemeLobeLight()
	tokens := theme.Light()
	if dark {
		name = locales.SettingsThemeLobeDark()
		tokens = theme.Dark()
	}
	return &uiTheme{
		ID:      config.ThemeLobe,
		Name:    name,
		Dark:    dark,
		Builtin: true,
		Order:   -1,
		Tokens:  tokens,
		cfg:     theme.Default(),
	}
}

// reload 重新扫描内置与用户主题。
//
// 缓存策略：令牌完全相同的主题复用旧的 *uiTheme（连同它的 Config），
// 这样反复打开设置页不会往 lobe-mygo 的全局表里堆积新主题。
func (cat *themeCatalog) reload() {
	cat.mu.Lock()
	defer cat.mu.Unlock()

	prev := make(map[string]*uiTheme, len(cat.entries))
	for _, entry := range cat.entries {
		prev[entry.ID] = entry
	}

	entries := []*uiTheme{cat.newLobeEntry(false), cat.newLobeEntry(true)}
	var errs []string
	seen := map[string]bool{config.ThemeLobe: true}

	add := func(t *themepalette.Theme, builtin bool) {
		if seen[t.ID] {
			errs = append(errs, locales.SettingsThemeIDConflict(t.ID))
			return
		}
		tokens, err := t.Build()
		if err != nil {
			errs = append(errs, locales.SettingsThemeFileError(t.ID, err.Error()))
			return
		}
		if old, ok := prev[t.ID]; ok && old.Builtin == builtin && *old.Tokens == *tokens {
			seen[t.ID] = true
			entries = append(entries, old)
			return
		}
		entries = append(entries, newUITheme(t, tokens, builtin))
		seen[t.ID] = true
	}

	for _, t := range themepalette.Builtin() {
		add(t, true)
	}
	scanned := themepalette.LoadDir(cat.dir)
	for name, err := range scanned.Errors {
		errs = append(errs, locales.SettingsThemeFileError(name, err.Error()))
	}
	for _, t := range scanned.Themes {
		add(t, false)
	}

	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Dark != b.Dark {
			return !a.Dark
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		if a.Builtin != b.Builtin {
			return a.Builtin
		}
		return a.Name < b.Name
	})

	cat.entries = entries
	cat.errs = errs
	cat.loaded = true
}

func newUITheme(t *themepalette.Theme, tokens *theme.Tokens, builtin bool) *uiTheme {
	// lobe-mygo 的 Config 需要明暗两套；主题只提供自己那一种，另一侧用 Lobe 基底补齐，
	// 查找时只会用到与它 appearance 一致的那一半。
	var light, dark theme.Tokens
	if t.Dark() {
		light, dark = *theme.Light(), *tokens
	} else {
		light, dark = *tokens, *theme.Dark()
	}
	return &uiTheme{
		ID:      t.ID,
		Name:    t.Name,
		Dark:    t.Dark(),
		Builtin: builtin,
		Order:   t.Order,
		Tokens:  tokens,
		Source:  t,
		cfg:     theme.NewConfig(light, dark),
	}
}

// list 返回某个明暗分组下的主题（浅色在前由调用方决定，这里只过滤）。
func (cat *themeCatalog) list(dark bool) []*uiTheme {
	cat.mu.Lock()
	defer cat.mu.Unlock()
	out := make([]*uiTheme, 0, len(cat.entries))
	for _, entry := range cat.entries {
		if entry.Dark == dark {
			out = append(out, entry)
		}
	}
	return out
}

// entry 按 id + 明暗查找；找不到或明暗不匹配时回落到 Lobe 默认。
//
// 明暗不匹配也要回落：配置是手改的或主题文件被删了，宁可显示 Lobe，
// 也不要把一张浅色主题硬塞进深色界面。
func (cat *themeCatalog) entry(id string, dark bool) *uiTheme {
	cat.mu.Lock()
	defer cat.mu.Unlock()
	for _, entry := range cat.entries {
		if entry.ID == id && entry.Dark == dark {
			return entry
		}
	}
	for _, entry := range cat.entries {
		if entry.ID == config.ThemeLobe && entry.Dark == dark {
			return entry
		}
	}
	return cat.newLobeEntry(dark)
}

// errors 返回上次扫描时发现的坏主题文件。
func (cat *themeCatalog) errors() []string {
	cat.mu.Lock()
	defer cat.mu.Unlock()
	return append([]string(nil), cat.errs...)
}

// template 选择「新建主题」的底稿：当前选中的自定义/内置主题，否则该组的第一个。
func (cat *themeCatalog) template(id string, dark bool) *uiTheme {
	cat.mu.Lock()
	defer cat.mu.Unlock()
	for _, entry := range cat.entries {
		if entry.ID == id && entry.Dark == dark && entry.Source != nil {
			return entry
		}
	}
	for _, entry := range cat.entries {
		if entry.Dark == dark && entry.Source != nil {
			return entry
		}
	}
	return nil
}

// uniqueThemeID 生成不与现有主题冲突的 id。
func (cat *themeCatalog) uniqueThemeID(base string) string {
	cat.mu.Lock()
	defer cat.mu.Unlock()
	taken := make(map[string]bool, len(cat.entries))
	for _, entry := range cat.entries {
		taken[entry.ID] = true
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s-%d", base, i)
		if !taken[id] {
			return id
		}
	}
}

// 主题目录按主题目录路径共享：applyTheme 每帧都要拿到它，分享出图还会在
// 后台协程里用；用一把独立的注册表锁，避免在 ChatApp 上引入逐帧加锁。
var themeCatalogs = struct {
	mu   sync.Mutex
	byID map[string]*themeCatalog
}{byID: map[string]*themeCatalog{}}

// appThemeCatalog 返回当前 AppHome 下的主题目录（懒加载，首次用到时扫描一次磁盘）。
func appThemeCatalog() *themeCatalog {
	dir := themesDir()
	themeCatalogs.mu.Lock()
	cat, ok := themeCatalogs.byID[dir]
	if !ok {
		cat = newThemeCatalog(dir)
		themeCatalogs.byID[dir] = cat
	}
	themeCatalogs.mu.Unlock()
	cat.ensureLoaded()
	return cat
}

// ensureLoaded 首次使用时扫描一次；loaded 的读写都在目录锁里。
func (cat *themeCatalog) ensureLoaded() {
	cat.mu.Lock()
	loaded := cat.loaded
	cat.mu.Unlock()
	if !loaded {
		cat.reload()
	}
}

// reloadThemes 重扫主题目录；设置页「重新加载」与新建主题后调用。
func (app *ChatApp) reloadThemes() {
	appThemeCatalog().reload()
}

// uiThemeID 取当前明暗下应使用的界面主题 id。
func uiThemeID(a *config.AppearanceConfig, dark bool) string {
	if dark {
		return a.ThemeDark
	}
	return a.ThemeLight
}

// renderThemeGroup 渲染一组主题卡片（浅色或深色）。
func (app *ChatApp) renderThemeGroup(c *ui.Context, tk *theme.Tokens, dark bool) {
	cat := appThemeCatalog()
	d := &app.SettingsDraft
	current := uiThemeID(&d.Appearance, dark)

	title, desc := locales.SettingsThemeLightTitle(), locales.SettingsThemeLightDescription()
	if dark {
		title, desc = locales.SettingsThemeDarkTitle(), locales.SettingsThemeDarkDescription()
	}

	settingsCardGroup(c, tk, title, desc, func() {
		ui.Column(c).FillWidth().Padding(14, 16).Gap(12).Children(func() {
			ui.Row(c).Wrap().FillWidth().Gap(12).Children(func() {
				for _, entry := range cat.list(dark) {
					entry := entry
					app.themeCard(c, tk, entry, entry.ID == current, func() {
						if dark {
							d.Appearance.ThemeDark = entry.ID
						} else {
							d.Appearance.ThemeLight = entry.ID
						}
						d.Appearance.Normalize()
					})
				}
			})

			ui.Row(c).Wrap().FillWidth().AlignItems(ui.Center).Gap(16).Children(func() {
				if action.Button(c, locales.SettingsThemeCreateButton(), action.ButtonProps{
					Variant: action.Text, Size: theme.Middle,
				}).Label(locales.SettingsThemeCreateButtonLabel()).Clicked() {
					app.createThemeFile(dark)
				}
				if action.Button(c, locales.SettingsThemeOpenFolder(), action.ButtonProps{
					Variant: action.Text, Size: theme.Middle,
				}).Clicked() {
					app.openThemesDir()
				}
				if action.Button(c, locales.SettingsThemeReload(), action.ButtonProps{
					Variant: action.Text, Size: theme.Middle,
				}).Label(locales.SettingsThemeReloadLabel()).Clicked() {
					app.reloadThemes()
				}
				ui.Spacer(c)
				display.Text(c, themesDir(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1, Code: true,
				})
			})
		})
	})

}

// renderThemeErrors 展示坏主题文件；两组网格共用，只在页面里出现一次。
func (app *ChatApp) renderThemeErrors(c *ui.Context) {
	errs := appThemeCatalog().errors()
	if len(errs) == 0 {
		return
	}
	feedback.Alert(c, locales.SettingsThemeLoadErrorsTitle(), feedback.AlertProps{
		Type:        feedback.Warning,
		Variant:     feedback.Soft,
		Description: strings.Join(errs, "\n"),
		Selectable:  true,
	}).FillWidth()
}

// themeCard 是一张主题卡片：缩略图 + 名称，选中态用主色描边。
func (app *ChatApp) themeCard(c *ui.Context, tk *theme.Tokens, entry *uiTheme, active bool, pick func()) {
	ui.Column(c).Width(196).Gap(6).Children(func() {
		// ButtonBase 默认把子元素在行内居中并让它们按内容大小排布；
		// 缩略图必须撑满整张卡片，所以显式拉伸。
		// 底色直接铺在卡片上（用主题自己的 BgLayout 而不是当前令牌）：
		// 缩略图必须满铺，否则深色卡片会露出默认背景。
		card := ui.ButtonBase(c).Width(196).Height(104).Padding(0).
			AlignItems(ui.Stretch).Justify(ui.Start).Background(entry.Tokens.BgLayout).
			Radius(tk.BorderRadius).Clip().Cursor(ui.CursorPointer).
			Label(locales.SettingsThemeCardLabel(entry.Name))
		switch {
		case active:
			card.Border(2, tk.Primary)
		case card.Hovered():
			// 悬停只加描边、不改底色：底色由缩略图自己的主题填满，
			// 改成半透明填充会让卡片底色和缩略图底色打架。
			card.Border(1, tk.Border)
		default:
			card.Border(1, tk.BorderSecondary)
		}
		card.Children(func() { themeThumbnail(c, entry) })
		if card.Clicked() {
			pick()
		}

		props := display.TextProps{FontSize: FontSmall, Rows: 1}
		if active {
			props.Strong = true
		} else {
			props.Type = display.TextSecondary
		}
		display.Text(c, entry.Name, props)
	})
}

// themeThumbnail 用主题自己的令牌画一张缩略图：窗口条 + 侧栏 + 几行「代码」。
//
// 缩略图是纯色块拼的，不走 Markdown/会话渲染——网格里可能有十几张卡片，
// 每张都真渲染一段会话会让设置页滚动变卡。
func themeThumbnail(c *ui.Context, entry *uiTheme) {
	// ui.Themed 本身就是一个「带主题底色的 Column」，默认按内容宽度排布；
	// 不显式撑满，右侧会露出卡片/面板底色（看起来像被灰块盖住一半）。
	themed := ui.Themed(c, entry.cfg.Theme(entry.Dark)).FillWidth().FillHeight()
	themed.Children(func() {
		itk := Tokens(c)
		ui.Column(c).FillWidth().FillHeight().Padding(8).Gap(6).Children(func() {
			// 窗口条：三个圆点 + 一条标题占位。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(itk.Error)
				ui.Box(c).Size(6, 6).Radius(3).Background(itk.Warning)
				ui.Box(c).Size(6, 6).Radius(3).Background(itk.Success)
				ui.Spacer(c)
				ui.Box(c).Width(34).Height(6).Radius(3).Background(itk.FillSecondary)
			})

			ui.Row(c).FillWidth().Grow(1).Gap(8).Children(func() {
				// 侧栏：几条长短不一的占位。
				ui.Column(c).Width(36).Gap(5).Children(func() {
					for i, width := range []float32{34, 26, 30, 22} {
						fill := itk.FillTertiary
						if i == 1 {
							fill = itk.PrimaryBg
						}
						ui.Box(c).Width(width).Height(6).Radius(3).Background(fill)
					}
				})

				// 正文：模拟语法高亮的多彩代码行。
				ui.Column(c).Grow(1).Basis(0).Gap(5).Children(func() {
					thumbCodeLine(c, itk, []float32{46, 30})
					thumbCodeLine(c, itk, []float32{18, 40, 22})
					thumbCodeLine(c, itk, []float32{52, 16})
					thumbCodeLine(c, itk, []float32{28, 34})
				})
			})
		})
	})
}

// thumbCodeLine 画一行「代码」：每段宽度交替用主色/成功/警告/紫/青，模拟高亮。
//
// 第一段当标识符，用主题文字色压暗一点；其余用满色，缩略图才有
// 「语法高亮」的样子，而不是一片灰。
func thumbCodeLine(c *ui.Context, tk *theme.Tokens, widths []float32) {
	palette := []ui.Color{tk.Primary, tk.Success, tk.Warning, tk.Purple, tk.Cyan, tk.Error}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
		for i, width := range widths {
			color := tk.Text.Alpha(0.55)
			if i > 0 {
				color = palette[(i-1+len(widths))%len(palette)]
			}
			ui.Box(c).Width(width).Height(6).Radius(3).Background(color)
		}
	})
}

// createThemeFile 在主题目录生成一份可编辑的 JSON 模板，并立即选中它。
func (app *ChatApp) createThemeFile(dark bool) {
	cat := appThemeCatalog()
	d := &app.SettingsDraft
	template := cat.template(uiThemeID(&d.Appearance, dark), dark)
	if template == nil {
		app.toast(feedback.ToastError, locales.SettingsThemeCreateFailed(),
			locales.SettingsThemeNoTemplate())
		return
	}

	id := cat.uniqueThemeID("custom")
	created := *template.Source
	created.ID = id
	created.Name = locales.SettingsThemeDefaultName()
	created.Order = 100

	dir := themesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		app.toast(feedback.ToastError, locales.SettingsThemeCreateFailed(), err.Error())
		return
	}
	path := filepath.Join(dir, id+".json")
	data, err := json.MarshalIndent(created, "", "  ")
	if err != nil {
		app.toast(feedback.ToastError, locales.SettingsThemeCreateFailed(), err.Error())
		return
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		app.toast(feedback.ToastError, locales.SettingsThemeCreateFailed(), err.Error())
		return
	}

	app.reloadThemes()
	if dark {
		d.Appearance.ThemeDark = id
	} else {
		d.Appearance.ThemeLight = id
	}
	d.Appearance.Normalize()
	if !config.RunningUnderTest() {
		openInFileManager(path)
	}
	app.toast(feedback.ToastSuccess, locales.SettingsThemeCreated(), path)
}

// openThemesDir 打开主题目录（不存在就先建出来，避免文件管理器报错）。
func (app *ChatApp) openThemesDir() {
	dir := themesDir()
	_ = os.MkdirAll(dir, 0o755)
	if config.RunningUnderTest() {
		return
	}
	openInFileManager(dir)
}

// shareTheme 返回分享出图应使用的外观主题。
//
// 在锁内读外观偏好：分享出图在后台协程跑，设置页可能同时在改配置。
func (app *ChatApp) shareTheme(dark bool) *ui.Theme {
	app.mu.Lock()
	appearance := app.Appearance
	app.mu.Unlock()
	entry := appThemeCatalog().entry(uiThemeID(&appearance, dark), dark)
	return entry.cfg.Theme(entry.Dark)
}
