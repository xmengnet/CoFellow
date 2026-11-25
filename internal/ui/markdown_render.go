package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
)

// 本文件把「外观」设置投影到会话正文的 Markdown 渲染：
//   - 渲染器从 Lobe Markdown 换成 MyGo Markdown：支持 CodeColors（代码高亮主题）、
//     WrapCode（长行换行）、SetZoom 全局缩放；
//   - 字号/代码字号/代码主题/换行全部集中在这里，会话正文与外观预览共用同一套参数，
//     保证「预览里看到的就是会话里渲染的」。

// effectiveAppearance 返回当前"正在生效"的外观配置：
//   - 设置面板开启时用草稿实时渲染；修改时即时持久化到磁盘与 app.Appearance；
//   - 其它时候用已保存的配置。
func (app *ChatApp) effectiveAppearance() *config.AppearanceConfig {
	// UIScale > 0 说明草稿已经从磁盘装配过（OpenSettings 保证）。
	if app.SettingsOpen && app.SettingsDraft.Appearance.UIScale > 0 {
		return &app.SettingsDraft.Appearance
	}
	return &app.Appearance
}

// uiScale 全局内容缩放（1 = 100%）。MyGo 的 SetZoom 会连布局与图标一起缩放，
// 等效浏览器缩放，能覆盖所有页面，而不是只放大某个菜单。
func (app *ChatApp) uiScale() float32 {
	scale := app.effectiveAppearance().UIScale
	if scale <= 0 {
		scale = 100
	}
	if scale < 80 {
		scale = 80
	}
	if scale > 150 {
		scale = 150
	}
	return float32(scale) / 100
}

// markdownOptions 会话正文的 Markdown 渲染参数。
func (app *ChatApp) markdownOptions(c *ui.Context) *mmd.Options {
	tk := theme.TokensOf(c)
	body := app.chatFontSize()
	codeSize := app.codeFontSize() / body
	if codeSize <= 0 || codeSize > 2 {
		codeSize = 0.875
	}

	th := &mmd.Theme{
		FontSize:       body,
		CodeSize:       codeSize,
		Text:           tk.Text,
		Muted:          tk.TextSecondary,
		Link:           tk.InfoText,
		Strong:         tk.Text,
		Code:           tk.Text,
		CodeBackground: tk.FillSecondary,
		// 代码块用叠加填充而不是容器底色：深色下能看出层次，浅色下是浅灰面板。
		CodeBlockBackground: tk.FillSecondary,
		CodeBlockBorder:     tk.BorderSecondary,
		CodeColors:          app.codeColors(tk),
	}

	return &mmd.Options{
		Theme: th,
		// 代码保持横向滚动：换行会破坏缩进与列对齐，聊天里更难读。
		// 这是产品规则，不再暴露为单模块外观开关。
		WrapCode: false,
		// 必须显式赋 Default：MyGo 约定 Extensions==0 才代表默认值，
		// 而我们还要并上 ExtDollarMath（单美元行内公式，Web 端也开）。
		// 若不写这一行只做 |=，会得到非零值，把表格/脚注/提醒块一起关掉。
		Extensions: parser.Default | parser.ExtDollarMath,
		// 公式走 untie 排版（见 markdown_math.go）；字体不可用时回调内部降级为原始 TeX。
		InlineMath: app.mathInlineMath,
		Math:       app.mathDisplayMath,
		// Mermaid 流程图走纯 Go 自研引擎（见 markdown_mermaid.go 与 pkg/mermaid）；不支持时自动降级。
		Code: map[string]func(c *ui.Context, b *mmd.CodeBlockView){
			"mermaid": app.mermaidCodeBlock,
			"svg":     app.svgCodeBlock,
		},
	}
}

// codeColors 按当前明暗选择用户配置的代码高亮主题。
//   - lobe：跟随 Lobe 设计令牌；
//   - github-light / github-dark：MyGo 的 editor.DefaultTheme 就是 GitHub 配色。
func (app *ChatApp) codeColors(tk *theme.Tokens) *editor.Theme {
	a := app.effectiveAppearance()
	preset := a.CodeThemeDark
	if !tk.Dark {
		preset = a.CodeThemeLight
	}

	switch preset {
	case config.CodeThemeGitHubLight:
		return editor.DefaultTheme(theme.Default().Theme(false))
	case config.CodeThemeGitHubDark:
		return editor.DefaultTheme(theme.Default().Theme(true))
	default: // config.CodeThemeLobe
		return code.Theme(tk)
	}
}

// renderMarkdown 按消息是否完成选择 Stream / View：
// MyGo 的 Stream 负责逐字淡入（Reveal），完成后改 View 让解析延续。
//
// 入口先做单美元公式消毒（markdown_math_guard.go）：开了 ExtDollarMath 后
// `$PATH` 这类正文会被误判为公式，必须在交给解析器之前转义。
func (app *ChatApp) renderMarkdown(c *ui.Context, src string, done bool) {
	opts := app.markdownOptions(c)
	src = normalizeSingleDollarMath(src)
	if done {
		mmd.View(c, src, opts)
		return
	}
	mmd.Stream(c, src, opts)
}
