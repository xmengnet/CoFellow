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

	"zcode-go/internal/config"
)

// 本文件承载「外观」设置分区：
//   - 主题模式 → 每帧切明暗；
//   - 界面缩放 → MyGo 的 Context.SetZoom，整窗（所有页面）一起缩放；
//   - 会话正文字号 / 代码字号 / 代码高亮主题 / 长行换行 → 会话正文的 MyGo Markdown 渲染；
//   - 预览卡：直接用会话同一套渲染参数，所见即所得。
//
// 版式对齐原版 ZCode：分组标题 + 说明 → 圆角卡片 → 每一行「左标题/说明 + 右控件」，
// 字号密度与应用其它页面一致（13/11），不放大。

// applyTheme 应用明暗主题与全局缩放。必须在每帧 View 的第一行调用。
func (app *ChatApp) applyTheme(c *ui.Context) {
	switch app.effectiveAppearance().ThemeMode {
	case config.ThemeModeLight:
		c.SetTheme(theme.Default().Theme(false))
	case config.ThemeModeDark:
		c.SetTheme(theme.Default().Theme(true))
	default:
		theme.Apply(c)
	}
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

	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(18).Children(func() {
			// 页面标题
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				display.Text(c, "外观", display.TextProps{FontSize: FontPage, Strong: true})
				display.Text(c, "设置应用主题、界面缩放与代码显示方式。所有页面共用同一套字号阶梯；修改即时预览，点击右上角「保存并生效」写入配置。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})

			// 1. 界面设置
			app.appearanceSection(c, "界面设置", "设置应用主题与整体缩放，版面与字号按同一比例变化。", func() {
				app.appearanceCard(c, tk, func() {
					app.appearanceRow(c, "界面主题", "选择浅色、深色或跟随系统主题。", func() {
						field.Select(c, &d.Appearance.ThemeMode, field.SelectProps{
							Variant: field.InputOutlined, Size: formFieldSize,
							Options: []field.SelectOption{
								{Value: config.ThemeModeSystem, Label: "跟随系统"},
								{Value: config.ThemeModeLight, Label: "浅色"},
								{Value: config.ThemeModeDark, Label: "深色"},
							},
						}).Width(180)
					})

					app.appearanceRowDivider(c, tk)

					app.appearanceRow(c, "界面缩放", "按比例缩放整个应用（文字、图标与布局），所有页面一致。", func() {
						app.appearanceStepper(c, tk, "界面缩放", fmt.Sprintf("%d%%", d.Appearance.UIScale), 5, func(delta int) {
							d.Appearance.UIScale += delta
							d.Appearance.Normalize()
						})
					})
				})
			})

			// 2. 代码设置
			app.appearanceSection(c, "代码设置", "设置代码内容的主题、字号和显示方式；代码字号在界面缩放之外单独设置。", func() {
				app.appearanceCard(c, tk, func() {
					app.appearanceRow(c, "浅色代码主题", "浅色界面下代码内容使用的高亮主题。", func() {
						codeThemeSelect(c, &d.Appearance.CodeThemeLight)
					})

					app.appearanceRowDivider(c, tk)

					app.appearanceRow(c, "深色代码主题", "深色界面下代码内容使用的高亮主题。", func() {
						codeThemeSelect(c, &d.Appearance.CodeThemeDark)
					})

					app.appearanceRowDivider(c, tk)

					app.appearanceRow(c, "显示行号", "在代码块中显示行号（当前渲染器暂不支持，敬请期待）。", func() {
						// 不给假开关：代码块渲染器还没有行号能力。
						display.Tag(c, "即将支持", display.TagProps{Size: theme.Small, Color: display.TagGray})
					})

					app.appearanceRowDivider(c, tk)

					app.appearanceRow(c, "长行自动换行", "代码内容过长时自动换行，而不是横向滚动。", func() {
						settingsToggle(c, tk, d.Appearance.WrapCodeLines, "切换长行自动换行", func() {
							d.Appearance.WrapCodeLines = !d.Appearance.WrapCodeLines
						})
					})

					app.appearanceRowDivider(c, tk)

					app.appearanceRow(c, "代码字号", "代码块与右侧面板代码预览的字号。", func() {
						app.appearanceStepper(c, tk, "代码字号", fmt.Sprintf("%d px", d.Appearance.CodeFontSize), 1, func(delta int) {
							d.Appearance.CodeFontSize += delta
							d.Appearance.Normalize()
						})
					})
				})
			})

			// 3. 文字
			app.appearanceSection(c, "文字", "会话正文的排版。", func() {
				app.appearanceCard(c, tk, func() {
					app.appearanceRow(c, "会话正文字号", "助手回复与用户消息的正文大小，不影响界面控件。", func() {
						app.appearanceStepper(c, tk, "会话正文字号", fmt.Sprintf("%d px", d.Appearance.ChatFontSize), 1, func(delta int) {
							d.Appearance.ChatFontSize += delta
							d.Appearance.Normalize()
						})
					})
				})
			})

			// 4. 代码预览
			app.appearanceSection(c, "代码预览", "同时预览浅色与深色主题下的效果，当前界面使用的主题会标记为「当前生效」。", func() {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
					app.appearancePreviewCard(c, tk, "浅色预览", codeThemeLabel(d.Appearance.CodeThemeLight), false)
					app.appearancePreviewCard(c, tk, "深色预览", codeThemeLabel(d.Appearance.CodeThemeDark), true)
				})
			})
		})
	})
}

// appearanceSection 分组标题 + 一行说明 + 内容。
func (app *ChatApp) appearanceSection(c *ui.Context, title, desc string, body func()) {
	ui.Column(c).FillWidth().Gap(7).Children(func() {
		display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
		if desc != "" {
			display.Text(c, desc, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
		body()
	})
}

// appearanceCard 圆角卡片容器：内容行自行带内边距，分隔线由调用方插入。
func (app *ChatApp) appearanceCard(c *ui.Context, tk *theme.Tokens, body func()) {
	ui.Column(c).FillWidth().Radius(10).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Clip().Children(body)
}

// appearanceRow 卡片内一行：左侧标题 + 说明，右侧控件。
func (app *ChatApp) appearanceRow(c *ui.Context, title, desc string, control func()) {
	ui.Row(c).FillWidth().Padding(12, 16).MinHeight(58).AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
			display.Text(c, desc, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		})
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(control)
	})
}

// appearanceRowDivider 卡片内的行间分隔线。
func (app *ChatApp) appearanceRowDivider(c *ui.Context, tk *theme.Tokens) {
	// 行间分隔线用 FillSecondary：BorderSecondary 在深色下几乎不可见。
	ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
}

// appearanceStepper 数值步进器：减 / 数值 / 增；step 为每次增减量。
func (app *ChatApp) appearanceStepper(c *ui.Context, tk *theme.Tokens, label, value string, step int, onChange func(delta int)) {
	ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
		if action.ActionIcon(c, lucide.Minus(), action.ActionIconProps{
			Size: theme.Small, Title: "减小" + label,
		}).Clicked() {
			onChange(-step)
		}
		ui.Box(c).Width(76).Height(30).Radius(8).Background(tk.Fill).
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
			{Value: config.CodeThemeGitHubLight, Label: "GitHub Light"},
			{Value: config.CodeThemeGitHubDark, Label: "GitHub Dark"},
			{Value: config.CodeThemeLobe, Label: "Lobe 默认"},
		},
	}).Width(180)
}

func codeThemeLabel(v string) string {
	switch v {
	case config.CodeThemeGitHubLight:
		return "GitHub Light"
	case config.CodeThemeGitHubDark:
		return "GitHub Dark"
	case config.CodeThemeLobe:
		return "Lobe 默认"
	}
	return v
}

// appearancePreviewCard 预览卡：标题 + 主题名 + 状态标签，下方用会话渲染器画代码块。
func (app *ChatApp) appearancePreviewCard(c *ui.Context, tk *theme.Tokens, title, themeName string, dark bool) {
	active := c.Theme().Dark == dark

	ui.Column(c).Grow(1).Basis(0).Radius(10).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Clip().Children(func() {
		// 卡头
		ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
				display.Text(c, themeName, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})
			ui.Spacer(c)
			label := "深色"
			if !dark {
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
			ui.Themed(c, theme.Default().Theme(dark)).Children(func() {
				itk := Tokens(c)
				ui.Column(c).FillWidth().Radius(8).Border(1, itk.FillSecondary).Clip().Children(func() {
					opts := app.markdownOptions(c)
					// 预览卡去掉代码块的语言头与复制按钮，只留干净的代码面板。
					opts.CodeBlock = func(c *ui.Context, b *mmd.CodeBlockView) {
						ui.Column(c).FillWidth().Padding(8, 10).Children(func() { b.Body(c) })
					}
					mmd.View(c, appearancePreviewMarkdown, opts)
				})
			})
		})
	})
}
