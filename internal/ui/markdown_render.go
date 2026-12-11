package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/internal/chat/view"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是 internal/chat/view 在外壳里的适配层。
//
// Markdown 的版式、代码块外观、公式、Mermaid 全部在 internal/chat/view——
// 那是原生手机端也要复用的一层。这里只做两件事：
//
//  1. 把外壳的外观配置（app.Appearance）翻译成 view.Options；
//  2. 把「点链接进侧栏」「SVG 动画卡片」这些**外壳行为**作为钩子注入。

// effectiveAppearance 返回当前"正在生效"的外观配置：
// 设置面板开启时用草稿实时渲染；修改时即时持久化到磁盘与 app.Appearance；
// 其它时候用已保存的配置。
func (app *ChatApp) effectiveAppearance() *config.AppearanceConfig {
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

// markdownOptions 是外壳对外暴露的渲染参数入口。
//
// 设置页的外观预览要拿同一套参数画样张，所以保留这个名字；
// 实际组装在 view 里。
func (app *ChatApp) markdownOptions(c *ui.Context) *mmd.Options {
	return view.MarkdownOptions(c, app.viewOptions())
}

// viewOptions 把当前生效的外观设置翻译成渲染参数。
//
// 「生效」的判定留在外壳：设置面板打开时用草稿实时预览，
// 其它时候用已保存的配置（见 effectiveAppearance）。
func (app *ChatApp) viewOptions() view.Options {
	a := app.effectiveAppearance()
	contentWidth := app.conversationWidth
	if app.paneRenderWidth > 0 {
		// 侧栏面板复用主对话渲染：块级内容按面板宽度折行。
		width := app.paneRenderWidth
		contentWidth = func(*ui.Context) float32 { return width }
	}
	return view.Options{
		BodySize:       app.chatFontSize(),
		CodeSize:       app.codeFontSize(),
		CodeThemeLight: a.CodeThemeLight,
		CodeThemeDark:  a.CodeThemeDark,
		// 块级公式的折行宽度与消息列完全同源：已扣掉侧栏与右侧面板。
		ContentWidth: contentWidth,
		OnLink:       app.openMarkdownLink,
		LinkMenu:     app.markdownLinkMenu,
		SVGBlock:     app.svgCodeBlock,
	}
}

// withPaneRenderWidth 在侧栏面板里复用主对话渲染时临时切换正文宽度。
//
// 渲染是同步构建，defer 恢复保证不会把面板宽度泄漏给同一帧后续渲染的
// 主对话或其它面板。
func (app *ChatApp) withPaneRenderWidth(width float32, build func()) {
	prevWidth, prevSuppress := app.paneRenderWidth, app.suppressSelectionAsk
	app.paneRenderWidth = width
	app.suppressSelectionAsk = true
	defer func() {
		app.paneRenderWidth = prevWidth
		app.suppressSelectionAsk = prevSuppress
	}()
	build()
}

// viewOptionsShared 是会话语境专用的渲染参数：正文共享外层 Selectable 容器的选区，
// 让「选中 → 右键 → 在辅助对话中提问」用上外壳自己的菜单（见 selection_ask.go）。
//
// 调用它的每一处都必须把正文包在 ui.Selectable 容器里；否则 MyGo 会因为没有
// 外层作用域而让正文完全不可选。设置页样张、预览等不包容器的场景仍用 viewOptions。
func (app *ChatApp) viewOptionsShared() view.Options {
	opts := app.viewOptions()
	opts.ShareSelection = true
	return opts
}

// codeColors 按当前明暗返回代码高亮主题。
//
// 保留这个外壳入口是因为侧面板、终端回显等地方也要同一份主题；
// 缓存与构造都在 view 里，这里只传参数。
func (app *ChatApp) codeColors(tk *theme.Tokens) *editor.Theme {
	return view.CodeColors(tk, app.viewOptions())
}

// highlightCode 把源码切成带颜色的 Span（终端命令行回显等复用）。
func (app *ChatApp) highlightCode(tk *theme.Tokens, lang, src string) []ui.Span {
	return view.HighlightCode(tk, lang, src, app.viewOptions())
}

// renderMarkdown 渲染一条消息的正文：按是否完成选择 Stream / View。
//
// MyGo 的 Stream 负责逐字淡入（Reveal），完成后改 View 让解析延续。
// 入口先做单美元公式消毒（view.NormalizeSingleDollarMath）：
// 开了 ExtDollarMath 后 `$PATH` 这类正文会被误判为公式。
func (app *ChatApp) renderMarkdown(c *ui.Context, src string, done bool) {
	view.Markdown(c, src, done, app.viewOptionsShared())
}

// renderMarkdownInPane 渲染右侧面板里的正文。
//
// 版式与主对话完全同源（同一套 markdownOptions），只把「正文可用宽度」
// 换成面板宽度：ContentWidth 只影响块级公式的折行，主对话用的
// conversationWidth 是「窗口 − 侧栏 − 面板」，在面板里会多算出一倍宽度。
//
// 调用方必须用 Selectable 容器包住（selectionAskContainer 或等价容器），
// 因为这里走的是 ShareSelection 路径。
func (app *ChatApp) renderMarkdownInPane(c *ui.Context, src string, done bool, width float32) {
	opts := app.viewOptionsShared()
	opts.ContentWidth = func(*ui.Context) float32 { return width }
	view.Markdown(c, src, done, opts)
}

// renderMarkdownWithCitations 渲染带引用角标的正文。
//
// 角标在这里插而不是在写入正文时插：正文是模型输出的事实，要原样回放给
// 模型、参与 prompt cache 前缀；只有这一帧的显示需要 [n](url)。
func (app *ChatApp) renderMarkdownWithCitations(c *ui.Context, src string, citations []types.Citation, done bool) {
	if len(citations) > 0 {
		src = model.ApplyCitations(src, citations)
	}
	view.Markdown(c, src, done, app.viewOptionsShared())
}

// markdownCodeBlock 是所有普通围栏代码块的渲染入口。
//
// Mermaid 与 SVG 由 view 的 Code 钩子接管；外壳的 SVG 卡片在三处降级分支里
// 需要直接画原始代码，所以 view 把这个入口导出了。
func (app *ChatApp) markdownCodeBlock(c *ui.Context, b *mmd.CodeBlockView) {
	view.RenderCodeBlock(c, b, app.viewOptions())
}
