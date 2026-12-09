// Package view 把「一条聊天消息怎么画」做成不依赖桌面外壳的一层。
//
// 桌面（internal/ui）与原生手机端（mygo 绘制）共用这里：markdown 版式、
// 代码块外观与高亮、LaTeX 公式、Mermaid 图表，都是两个月端要一模一样的东西。
// 各自只有外壳不同——桌面是侧栏 + 侧面板 + 窗口标题栏，手机是两页 +
// 底部输入区——所以外壳留在各自的包里，渲染留在这里。
//
// # 依赖边界
//
// 本包只依赖 github.com/egoist/mygo/ui（自绘 UI 内核）与 lobe-mygo（设计令牌），
// **不导入 internal/ui、internal/config、internal/agent**：
//   - 外观参数由调用方通过 [Options] 传入，本包不读配置、不读全局状态；
//   - 「点链接要打开侧栏」这类外壳行为通过 [Options.OnLink] 注入，
//     原生端没有侧栏，注入自己的行为即可。
//
// 这样原生客户端引入本包时不会把桌面外壳（44k 行）一起链进去。
package view

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	lobecode "github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// CodeTheme 是代码高亮预设的取值，与 internal/config 的同名字符串常量一致。
//
// 在这里重新声明而不是导入 internal/config：那个包会连带载入模型目录、
// 配置落盘等一堆东西，渲染层不该为了三个字符串依赖它。
const (
	CodeThemeLobe        = "lobe"
	CodeThemeGitHubLight = "github-light"
	CodeThemeGitHubDark  = "github-dark"
)

// Options 是一次渲染所需的外观参数与外壳钩子。
//
// 全部由调用方填：本包不读配置、不读全局状态，因此同一个进程里
// 桌面会话与（将来的）手机会话可以用不同参数并存。
type Options struct {
	// BodySize 是正文字号（DIP）。0 视为 16。
	BodySize float32
	// CodeSize 是代码字号（DIP）。0 视为 BodySize × 0.875。
	CodeSize float32
	// CodeThemeLight / CodeThemeDark 是浅色/深色下的高亮预设，
	// 取值见本包的 CodeTheme* 常量；未知值按 Lobe 处理。
	CodeThemeLight string
	CodeThemeDark  string

	// ContentWidth 是正文可用宽度（DIP），块级公式按它折行。
	// 0 表示「不知道」——此时块级公式回落到原始 TeX，而不是画歪。
	ContentWidth func(c *ui.Context) float32

	// OnLink 是点击链接时的外壳行为。nil 表示不接管：
	// 链接按 MyGo 默认走系统浏览器（原生端的合理选择）。
	// 带 *ui.Context 是因为外壳要用它打开侧栏/弹菜单。
	OnLink func(c *ui.Context, dest string)
	// LinkMenu 是右键链接的菜单项注入。nil 表示不给右键菜单（触屏端）。
	LinkMenu func(c *ui.Context, m *ui.Menu, dest string)
	// SVGBlock 接管 ```svg 代码块的渲染。nil 表示按普通代码块展示。
	//
	// 为什么是钩子而不是本地实现：桌面的 SVG 卡片带一套 1.4k 行的帧动画引擎
	// （internal/ui/svg_animation.go），那是外壳能力而不是渲染规则；
	// 手机端没有它也可以，直接看源码即可。
	SVGBlock func(c *ui.Context, b *mmd.CodeBlockView)

	// ShareSelection 让正文不自己建选区作用域，而是共享外层 Selectable 容器的。
	//
	// 只在调用方已经用 ui.Column(c).Selectable() 包住正文、并想用自己的右键菜单
	// （例如「在辅助对话中提问」）时置 true；否则正文会自建作用域，外层菜单被遮蔽。
	// 没有外层容器时保持 false，否则正文会彻底不可选。
	ShareSelection bool

	// HideInteractive 关掉所有「只在屏幕上才有意义」的浮层控件：代码块的复制按钮
	// 与语言标签、Mermaid 卡片的工具栏、展开/收起按钮等。
	//
	// 分享图片是静态产物，按钮画进去既点不了又抢眼（用户看到的截图右上角挂着
	// 一个复制图标就是这种情况）。离屏渲染分享卡时置 true。
	HideInteractive bool
}

// bodySize 返回生效的正文字号。
func (o Options) bodySize() float32 {
	if o.BodySize <= 0 {
		return 16
	}
	return o.BodySize
}

// codeSize 返回生效的代码字号。
func (o Options) codeSize() float32 {
	if o.CodeSize > 0 {
		return o.CodeSize
	}
	return o.bodySize() * 0.875
}

// codeTheme 返回当前明暗下的高亮预设。
func (o Options) codeTheme(dark bool) string {
	if dark {
		if o.CodeThemeDark != "" {
			return o.CodeThemeDark
		}
		return CodeThemeLobe
	}
	if o.CodeThemeLight != "" {
		return o.CodeThemeLight
	}
	return CodeThemeLobe
}

// Markdown 按消息是否完成选择 Stream / View 渲染一段正文。
//
// MyGo 的 Stream 负责逐字淡入（Reveal），完成后改 View 让解析延续——
// 这个切换是「流式观感」与「点击选中」的分界，必须由调用方告知完成态，
// 渲染层无法自己判断。
//
// 入口先做单美元公式消毒（见 mathguard.go）：开了 ExtDollarMath 后
// `$PATH` 这类正文会被误判为公式，必须在交给解析器之前转义。
func Markdown(c *ui.Context, src string, done bool, opts Options) {
	src = NormalizeSingleDollarMath(src)
	if done {
		mmd.View(c, src, mdOptions(c, opts))
		return
	}
	mmd.Stream(c, src, mdOptions(c, opts))
}

// MarkdownOptions 返回一段正文的渲染参数。
//
// 导出是因为外壳的「外观」设置页要拿同一套参数画样张：
// 预览里看到的就是会话里渲染的，两者不能各拼一份。
func MarkdownOptions(c *ui.Context, opts Options) *mmd.Options {
	return mdOptions(c, opts)
}

// mdOptions 组装 MyGo Markdown 的渲染参数。
func mdOptions(c *ui.Context, opts Options) *mmd.Options {
	tk := theme.TokensOf(c)
	body := opts.bodySize()
	codeSize := opts.codeSize() / body
	if codeSize <= 0 || codeSize > 2 {
		codeSize = 0.875
	}

	th := &mmd.Theme{
		FontSize:       body,
		CodeSize:       codeSize,
		CodeFont:       "monospace",
		CodeLineHeight: 1.8,
		LineHeight:     1.6,
		StrongWeight:   600,
		Text:           tk.Text,
		Muted:          tk.TextSecondary,
		Link:           tk.InfoText,
		Strong:         tk.Text,
		Code:           tk.Text,
		CodeBackground: tk.FillSecondary,
		// 段落与列表沿用 Lobe Markdown 的 Chat 版式：块距 0.5em、紧凑列表项 0.33em，
		// 比 MyGo 默认（0.75/0.25）更接近 Lobe 会话里的呼吸感。
		BlockSpacing:     0.5,
		ItemSpacing:      0.33,
		QuoteBar:         tk.Border,
		QuoteText:        tk.TextSecondary,
		QuoteBarWidth:    4,
		Alerts:           [5]ui.Color{tk.Info, tk.Success, tk.Purple, tk.Warning, tk.Error},
		Rule:             tk.Border,
		TableBorder:      tk.BorderSecondary,
		TableHeader:      tk.FillQuaternary,
		TableCellPadding: [2]float32{1, 0.75},
		Checkbox:         tk.Primary,
		// 代码块由 Lobe 风格钩子绘制（见 code.go），底色与圆角在那里处理；
		// 这里只保留代码内边距：16 DIP 换算成 em，跟随正文字号变化。
		CodeBlockPadding: 16 / body,
		CodeColors:       CodeColors(tk, opts),
	}
	// 标题层级对齐 Lobe Markdown 的 Chat 变体：只比正文略大（HeaderMultiple 0.25），
	// 逐级收敛到正文大小，避免会话里出现像文档标题那样的大字号。
	grow := [6]float32{1.5, 1, 0.5, 0.25, 0, 0}
	for i := range th.Headings {
		th.Headings[i] = mmd.HeadingStyle{
			Size:   1 + grow[i]*0.25,
			Weight: 700,
			Color:  tk.Text,
			Top:    1,
			Bottom: 1,
		}
	}

	ro := &mmd.Options{
		Theme: th,
		// 共享外层选区时，正文不再自建 Selectable 作用域与默认菜单。
		ShareSelection: opts.ShareSelection,
		// 代码保持横向滚动：换行会破坏缩进与列对齐，聊天里更难读。
		// 这是产品规则，不再暴露为单模块外观开关。
		WrapCode: false,
		// 必须显式赋 Default：MyGo 约定 Extensions==0 才代表默认值，
		// 而我们还要并上 ExtDollarMath（单美元行内公式，Web 端也开）。
		// 若不写这一行只做 |=，会得到非零值，把表格/脚注/提醒块一起关掉。
		Extensions: parser.Default | parser.ExtDollarMath,
		// 公式走 untie 排版（见 math.go）；字体不可用时回调内部降级为原始 TeX。
		InlineMath: func(tex string, size float32) (mmd.InlineObject, bool) {
			return inlineMath(tex, size, opts)
		},
		Math: func(c *ui.Context, tex string) { displayMath(c, tex, opts) },
		// 普通围栏代码块走 Lobe 风格（Snippet / Highlighter）；mermaid 与 svg
		// 由下面的 Code 钩子接管，未完成或解析失败时同样回落到这套外观。
		CodeBlock: func(c *ui.Context, b *mmd.CodeBlockView) { codeBlock(c, b, opts) },
		Code: map[string]func(c *ui.Context, b *mmd.CodeBlockView){
			"mermaid": func(c *ui.Context, b *mmd.CodeBlockView) { mermaidBlock(c, b, opts) },
			"svg": func(c *ui.Context, b *mmd.CodeBlockView) {
				if opts.SVGBlock == nil {
					// 没有外壳实现的 SVG 卡片时按普通代码块展示：
					// 宁可显示源码，也不要让内容凭空消失。
					codeBlock(c, b, opts)
					return
				}
				opts.SVGBlock(c, b)
			},
		},
	}
	if opts.OnLink != nil {
		// MyGo 的钩子签名不带 context，而外壳的实现需要它（开侧栏、弹菜单），
		// 所以在装配时把这一帧的 c 捕获进来——钩子只在本帧被调用。
		onLink := opts.OnLink
		ro.OnLink = func(dest string) { onLink(c, dest) }
	}
	if opts.LinkMenu != nil {
		linkMenu := opts.LinkMenu
		ro.LinkMenu = func(m *ui.Menu, dest string) { linkMenu(c, m, dest) }
	}
	return ro
}

const codeColorsCacheLimit = 16

// codeColorsKey 是代码高亮主题的缓存键。
//
// preset 与 dark 覆盖 github-light / github-dark 两个固定预设（它们与界面令牌
// 无关）；tokens 只在 lobe 预设下参与比较，因为 lobe 的每种 token 色都由令牌决定。
// theme.Tokens 全是 ui.Color，可直接比较。
type codeColorsKey struct {
	preset string
	dark   bool
	tokens theme.Tokens
}

var (
	codeColorsMu    sync.Mutex
	codeColorsCache = map[codeColorsKey]*editor.Theme{}
)

// CodeColors 按当前明暗返回代码高亮主题。
//
// 返回的指针必须跨帧稳定：MyGo 的 Markdown 视图用 `th != st.th` 判断主题是否变化，
// 而 CodeColors 是指针字段——每帧新建指针会让每次重绘都清空全部代码块的高亮缓存
// 并重新 tokenize（实测 1500 行代码块 1.6ms/帧 → 3.7ms/帧）。因此这里按
// 「预设 + 明暗 + 令牌」缓存，主题不变就复用同一个 *editor.Theme。
//
// 缓存的 theme 只被读取（mmd 用 ct.TokenColor / ct.Text），调用方不得修改。
func CodeColors(tk *theme.Tokens, opts Options) *editor.Theme {
	preset := opts.codeTheme(tk.Dark)

	key := codeColorsKey{preset: preset, dark: tk.Dark}
	if preset == CodeThemeLobe {
		// lobe 主题直接由设计令牌派生，令牌变了（例如换主题模式、个性化改色）
		// 必须重建，因此把令牌本身纳入键。
		key.tokens = *tk
	}

	codeColorsMu.Lock()
	defer codeColorsMu.Unlock()
	if cached, ok := codeColorsCache[key]; ok {
		return cached
	}
	ct := buildCodeColors(preset, tk)
	// 键里带整份令牌，理论上只有换主题/改个性化才会新增；仍设上限，
	// 避免将来某个动效逐帧改令牌把这张表撑成内存泄漏。
	if len(codeColorsCache) >= codeColorsCacheLimit {
		clear(codeColorsCache)
	}
	codeColorsCache[key] = ct
	return ct
}

// buildCodeColors 按预设构造代码高亮主题，不做缓存。
func buildCodeColors(preset string, tk *theme.Tokens) *editor.Theme {
	switch preset {
	case CodeThemeGitHubLight:
		return editor.DefaultTheme(theme.Default().Theme(false))
	case CodeThemeGitHubDark:
		return editor.DefaultTheme(theme.Default().Theme(true))
	default: // CodeThemeLobe
		return lobecode.Theme(tk)
	}
}
