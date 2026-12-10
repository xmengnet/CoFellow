package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
)

// 本文件承载「外观」设置分区：
//   - 主题模式 → 每帧切明暗；
//   - 界面主题（浅色/深色两组）→ settings_theme.go，选中即生效；
//   - 界面缩放 → MyGo 的 Context.SetZoom，整窗（所有页面）一起缩放；
//   - 会话正文字号 / 代码字号 / 代码高亮主题 / 长行换行 → 会话正文的 MyGo Markdown 渲染；
//   - 预览卡：直接用会话同一套渲染参数，所见即所得。
//
// 版式复用设置页统一的 Lobe 卡片层级：页面标题 > 分组标题 > 常规字重条目。

// applyTheme 应用明暗主题、界面主题与全局缩放。必须在每帧 View 的第一行调用。
func (app *ChatApp) applyTheme(c *ui.Context) {
	appearance := app.effectiveAppearance()
	// 跟随系统时取窗口当前明暗；c.Theme() 在 SetTheme 之前仍是系统外观。
	dark := c.Theme().Dark
	switch appearance.ThemeMode {
	case config.ThemeModeLight:
		dark = false
	case config.ThemeModeDark:
		dark = true
	}
	entry := appThemeCatalog().entry(uiThemeID(appearance, dark), dark)
	// 选中的主题自带明暗（浅色主题只在浅色组出现），Theme 必须按它自己的明暗取，
	// 不匹配的组合在 entry() 里已经回落成 Lobe 默认。
	c.SetTheme(entry.cfg.Theme(entry.Dark))
	// 整窗缩放：文字、图标、间距与布局一起缩放（等效浏览器缩放），所有页面一致。
	c.SetZoom(app.uiScale())
}

// chatFontSize 会话正文字号（px）。
func (app *ChatApp) chatFontSize() float32 {
	size := app.effectiveAppearance().ChatFontSize
	if size <= 0 {
		size = config.DefaultAppearance().ChatFontSize
	}
	return float32(size)
}

// codeFontSize 代码字号（px），用于右侧面板与 Markdown 代码块。
func (app *ChatApp) codeFontSize() float32 {
	size := app.effectiveAppearance().CodeFontSize
	if size <= 0 {
		size = config.DefaultAppearance().CodeFontSize
	}
	return float32(size)
}

// appearancePreviewMarkdown 预览卡里的样例：一段带围栏代码的 Markdown，
// 用会话同一套渲染参数绘制，因此代码主题/换行/字号看到的就是会话里的效果。
const appearancePreviewMarkdown = "```ts\nconst themePreview: ThemeConfig = {\n  surface: \"sidebar\",\n  accent: \"#339CFF\",\n  contrast: 45,\n};\n```\n"

// renderAppearanceSettings 渲染「外观」分区。
func (app *ChatApp) renderAppearanceSettings(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	d.Appearance.Normalize()
	before := d.Appearance

	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(16).Children(func() {
			settingsPageIntro(c, "外观", "设置应用主题、界面缩放与代码显示方式。修改即时生效并自动保存。")

			// 1. 界面设置
			settingsCardGroup(c, tk, "界面设置", "设置应用主题与整体缩放，版面与字号按同一比例变化。", func() {
				settingsCardRow(c, "界面主题", "选择浅色、深色或跟随系统主题。", func() {
					field.Select(c, &d.Appearance.ThemeMode, field.SelectProps{
						Variant: field.InputOutlined, Size: formFieldSize,
						Options: []field.SelectOption{
							{Value: config.ThemeModeSystem, Label: "跟随系统"},
							{Value: config.ThemeModeLight, Label: "浅色"},
							{Value: config.ThemeModeDark, Label: "深色"},
						},
					}).Width(180)
				})

				settingsCardDivider(c, tk)

				settingsCardRow(c, "界面缩放", "按比例缩放整个应用（文字、图标与布局），所有页面一致。", func() {
					app.appearanceStepper(c, tk, "界面缩放", fmt.Sprintf("%d%%", d.Appearance.UIScale), 5, func(delta int) {
						d.Appearance.UIScale += delta
						d.Appearance.Normalize()
					})
				})
			})

			// 2. 界面主题：浅色 / 深色各一组，与代码高亮主题同构。
			app.renderThemeGroup(c, tk, false)
			app.renderThemeGroup(c, tk, true)
			app.renderThemeErrors(c)

			// 3. 代码设置
			settingsCardGroup(c, tk, "代码设置", "设置代码内容的主题、字号和显示方式；Lobe 跟随界面设计令牌，GitHub Light/Dark 为 GitHub 原生配色。", func() {
				settingsCardRow(c, "浅色代码主题", "浅色界面下代码内容使用的高亮主题。", func() {
					codeThemeSelect(c, &d.Appearance.CodeThemeLight)
				})

				settingsCardDivider(c, tk)

				settingsCardRow(c, "深色代码主题", "深色界面下代码内容使用的高亮主题。", func() {
					codeThemeSelect(c, &d.Appearance.CodeThemeDark)
				})

				settingsCardDivider(c, tk)

				settingsCardRow(c, "代码字号", "代码块与右侧面板代码预览的字号。", func() {
					app.appearanceStepper(c, tk, "代码字号", fmt.Sprintf("%d px", d.Appearance.CodeFontSize), 1, func(delta int) {
						d.Appearance.CodeFontSize += delta
						d.Appearance.Normalize()
					})
				})
			})

			// 4. 文字
			settingsCardGroup(c, tk, "文字", "会话正文的排版。", func() {
				settingsCardRow(c, "会话正文字号", "助手回复与用户消息的正文大小，不影响界面控件。", func() {
					app.appearanceStepper(c, tk, "会话正文字号", fmt.Sprintf("%d px", d.Appearance.ChatFontSize), 1, func(delta int) {
						d.Appearance.ChatFontSize += delta
						d.Appearance.Normalize()
					})
				})
			})

			// 5. 主题预览
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				settingsGroupTitle(c, "主题预览")
				display.Text(c, "同时预览浅色与深色界面主题下的正文与代码块；窗口此刻正在使用的一侧会标记为「当前生效」。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
					app.appearancePreviewCard(c, tk, "浅色预览", appThemeCatalog().entry(d.Appearance.ThemeLight, false))
					app.appearancePreviewCard(c, tk, "深色预览", appThemeCatalog().entry(d.Appearance.ThemeDark, true))
				})
			})
		})
	})

	// 外观设置点击即生效并自动持久化，离开设置页后不会回退。
	if d.Appearance != before {
		app.SaveAppearance(d.Appearance)
	}
}

// appearanceStepper 数值步进器：减 / 数值 / 增；step 为每次增减量。
func (app *ChatApp) appearanceStepper(c *ui.Context, tk *theme.Tokens, label, value string, step int, onChange func(delta int)) {
	ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
		if action.ActionIcon(c, lucide.Minus(), action.ActionIconProps{
			Size: theme.Small, Title: "减小" + label,
		}).Clicked() {
			onChange(-step)
		}
		ui.Box(c).Width(76).Height(30).Radius(tk.BorderRadius).Background(tk.Fill).
			Border(1, tk.BorderSecondary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Text(c, value, display.TextProps{FontSize: FontSmall, Code: true})
		})
		if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
			Size: theme.Small, Title: "增大" + label,
		}).Clicked() {
			onChange(step)
		}
	})
}

// codeThemeSelect 代码高亮主题下拉框。
func codeThemeSelect(c *ui.Context, value *string) {
	field.Select(c, value, field.SelectProps{
		Variant: field.InputOutlined, Size: formFieldSize,
		Options: []field.SelectOption{
			{Value: config.CodeThemeLobe, Label: "Lobe（默认）"},
			{Value: config.CodeThemeGitHubLight, Label: "GitHub Light"},
			{Value: config.CodeThemeGitHubDark, Label: "GitHub Dark"},
		},
	}).Width(180)
}

// appearancePreviewCard 预览卡：标题 + 主题名 + 状态标签，下方用该主题的令牌
// 和会话同一套渲染参数画一段代码，因此网格里点哪个主题，预览就是哪个样子。
func (app *ChatApp) appearancePreviewCard(c *ui.Context, tk *theme.Tokens, title string, entry *uiTheme) {
	// 「当前生效」按窗口此刻的真实明暗标记（跟随系统时配置读不出真值）。
	active := c.Theme().Dark == entry.Dark

	ui.Column(c).Grow(1).Basis(0).Radius(10).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Clip().Children(func() {
		// 卡头
		ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
				display.Text(c, entry.Name, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})
			ui.Spacer(c)
			label := "深色"
			if !entry.Dark {
				label = "浅色"
			}
			if active {
				label = "当前生效"
			}
			display.Tag(c, label, display.TagProps{Size: theme.Small, Color: display.TagGray})
		})

		ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)

		// 代码样例：切到该主题的 token，再用会话同一套 Markdown 参数渲染
		ui.Column(c).FillWidth().Padding(10, 12).Children(func() {
			ui.Themed(c, entry.cfg.Theme(entry.Dark)).Children(func() {
				itk := Tokens(c)
				// 预览直接用会话的 Markdown 参数（含 Lobe 代码块），看到的就是会话里的效果。
				ui.Column(c).FillWidth().Radius(tk.BorderRadius).Border(1, itk.FillSecondary).Clip().Children(func() {
					opts := app.markdownOptions(c)
					mmd.View(c, appearancePreviewMarkdown, opts)
				})
			})
		})
	})
}
