package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
)

// 本文件是过程区的「行骨架」：折叠头、分组头、单条工具/思考行共用
// 同一套高度、内边距、悬停底色与右侧状态槽。
//
// 改造前每个卡片各写一套 Padding（4,6 / PaddingX(4) / 2,2,2,0），
// 行首与行尾都对不齐，视觉上像一堆浮在背景上的文字。统一骨架后，
// 用户扫视的是一条稳定的左轴 + 右轴。

const (
	// workRowHeight 是过程行的最小高度：28 足够容纳 12px 文字与 12px 图标，
	// 又不会把工具流拉成两屏。
	workRowHeight float32 = 28
	// workRowTrailWidth 是右侧状态槽的固定宽度：对勾、箭头、计数都落在同一竖线。
	workRowTrailWidth float32 = 56
	// workRailWidth 是组内时间轴的槽宽：16px 放得下 6px 节点与上下两段导线。
	workRailWidth float32 = 16
	// workCollapseDuration 是折叠区/分组/思考的展开时长。
	workCollapseDuration = 200 * time.Millisecond
)

// workProgress 把布尔展开态映射成动画目标值。
func workProgress(open bool) float32 {
	if open {
		return 1
	}
	return 0
}

// workRowBase 建立过程行的骨架，不含内容。
//
// capsule 为 true 时给分组头一层常驻浅底（分组头是「一块」而不是一行文字），
// 悬停时再提一级；普通行默认透明，只在悬停时浮出底色。
//
// 悬停底色直接换色，不做 120ms 渐变：AnimateColor 是「元素动画」，在 mygo
// 里会走重建视图那条路径（每次约 16ms，鼠标扫过侧栏时会一直重建）；
// 直接换色只是 look 变化，走整窗重绘，成本低一个数量级。
func workRowBase(c *ui.Context, tk *theme.Tokens, label string, capsule bool) ui.Element {
	row := ui.ButtonBase(c).Row().FillWidth().MinHeight(workRowHeight).
		Gap(8).PaddingX(6).Radius(tk.BorderRadiusSM).
		Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)

	base := ui.Transparent
	if capsule {
		base = tk.FillTertiary
	}
	target := base
	if row.Hovered() {
		target = tk.FillTertiary
		if capsule {
			target = tk.FillSecondary
		}
	}
	row.Background(target)
	return row
}

// workRow 创建一条整行可点的过程行。
func workRow(c *ui.Context, tk *theme.Tokens, label string, capsule bool, body func()) ui.Element {
	row := workRowBase(c, tk, label, capsule)
	row.Children(body)
	return row
}

// workRowStatic 是「不可收起」的折叠头骨架。
//
// 原版对「整轮只有过程、没有最终正文」的轮次默认展开且不允许收起：这时
// 折叠头只是说明（已工作 N 秒），不是开关。所以它与 workRowBase 共用高度
// 与内边距，但不带指针光标、悬停底色和按钮语义。
func workRowStatic(c *ui.Context, label string) ui.Element {
	return ui.Row(c).FillWidth().MinHeight(workRowHeight).
		Gap(8).PaddingX(6).AlignItems(ui.Center).Label(label)
}

// workRowAnimated 是折叠触发器专用：body 收到 0→1 的展开进度。
//
// 箭头必须与面板同速转动，进度只能取自创建子元素之前；所以把动画放在
// 骨架建好、内容未建之间，和 mygo CollapsibleBase 的顺序保持一致。
func workRowAnimated(c *ui.Context, tk *theme.Tokens, label string, capsule, open bool, body func(progress float32)) ui.Element {
	row := workRowBase(c, tk, label, capsule)
	progress := row.Animate("work-row-open", workProgress(open), workCollapseDuration)
	row.Children(func() { body(progress) })
	return row
}

// workTrailing 是固定宽度的右侧槽：状态图标、展开箭头、计数都放在这里，
// 保证所有行的右边界重合。
func workTrailing(c *ui.Context, children func()) {
	ui.Row(c).Width(workRowTrailWidth).Shrink(0).Justify(ui.End).
		AlignItems(ui.Center).Gap(4).Children(children)
}

// workChevron 画展开箭头；展开态固定旋转 90°。
func workChevron(c *ui.Context, tk *theme.Tokens, open bool) {
	workChevronAt(c, tk, 90*workProgress(open))
}

// workChevronAt 画旋转 deg 度的展开箭头。
// 动画展开时传 90*progress，箭头与内容同速转动，不会先跳后展。
func workChevronAt(c *ui.Context, tk *theme.Tokens, deg float32) {
	chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).
		TextColor(tk.TextTertiary)
	if deg != 0 {
		chevron.Rotate(deg)
	}
}

// workRailBox 画组内时间轴的左槽：一条竖线加一个 6px 节点。
//
// last 为 true 时竖线止于节点中心，表示时间轴到此结束；否则贯穿整行，
// 与下一行的导线首尾相接。槽宽固定 16px，节点落在槽中心，所有层级的
// 左轴因此对齐。
func workRailBox(c *ui.Context, tk *theme.Tokens, last bool) {
	ui.Box(c).Width(workRailWidth).Shrink(0).AlignSelf(ui.Stretch).
		Draw(func(p *ui.Painter, r ui.Rect) {
			cx := r.X + workRailWidth/2
			cy := r.Y + r.H/2
			p.Line(cx, r.Y, cx, cy, 1, tk.FillSecondary)
			if !last {
				p.Line(cx, cy, cx, r.Y+r.H, 1, tk.FillSecondary)
			}
			p.Fill(ui.Rect{X: cx - 3, Y: cy - 3, W: 6, H: 6}, tk.TextTertiary, 3)
		})
}

// renderPartOnRail 把一条组内过程行挂在时间轴左槽上。
//
// 导线画在行容器上而不是每张卡片里：卡片未知自己的位置，行容器才拿得到
// 整行高度；把槽与内容放进同一个 Stretch 行，导线才能随行高连续。
func (app *ChatApp) renderPartOnRail(c *ui.Context, m *ChatMessageItem, p MessagePart, last bool) {
	tk := themeutil.Of(c)
	ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
		workRailBox(c, tk, last)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			app.renderPart(c, m, p, false)
		})
	})
}

// workBody 把展开正文挂在过程行下方，并用左侧 2px 导线连回父级。
//
// 改造前终端块与差异块是一张独立浮卡：卡片左边与上面的过程行没有任何
// 视觉连接，看起来像凭空插进来的一段内容。导线与思考正文同色（FillSecondary，
// 深色下约 10% 白），比 BorderSecondary 更可靠地可见。
func workBody(c *ui.Context, tk *theme.Tokens, body func()) {
	ui.Row(c).Gap(12).Padding(2, 0, 4, 6).AlignItems(ui.Stretch).Children(func() {
		ui.Box(c).Width(2).Shrink(0).AlignSelf(ui.Stretch).Background(tk.FillSecondary)
		ui.Column(c).Grow(1).MinWidth(0).Children(body)
	})
}

// collapsiblePanel 复刻 mygo CollapsibleBase.Panel 的裁高展开。
//
// 不能直接用 ui.CollapsibleBase：它不导出 Panel 与 Progress，而过程行
// 需要自定义整行骨架。这里取上一帧内容高度乘以 progress 裁高，闭包内的
// 内容先完整构建、再被裁掉，所以动画期间不会有布局跳变。
//
// 返回值的 Valid() 为 false 表示折叠区完全收起、本次未构建任何内容。
func collapsiblePanel(c *ui.Context, open bool, progress float32, fn func()) ui.Element {
	if !open && progress == 0 {
		return ui.Element{}
	}
	clip := ui.Column(c).Shrink(0)
	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column(c).Shrink(0)
		inner.Children(fn)
	})
	if progress < 1 {
		clip.ClipY().Height(progress * inner.Bounds().H)
	}
	return inner
}

// workFontSize 是过程区主文本字号：与正文同号。
//
// 层级靠颜色与字重表达，不靠逐级缩小字号：改造前轮级 13 / 组级 12 / 单条 11-12
// 一路缩下去，和 14px 正文并排时显得又小又碎，用户反馈「不协调」。
func (app *ChatApp) workFontSize() float32 {
	return app.chatFontSize()
}

// workMetaFontSize 是过程区次要元数据字号（目录、计数、徽标、预览提示），
// 比主文本小一档，但不低于 Caption，避免小字糊成一团。
func (app *ChatApp) workMetaFontSize() float32 {
	if size := app.chatFontSize() - 2; size > FontCaption {
		return size
	}
	return FontCaption
}

// workActionText 是行首的动作词（已执行 / 查阅 / 正则搜索）。
// 它比标题低一级：动作词只是分类，标题才是用户要读的内容；层级用颜色区分，
// 字号与标题一致，仅靠颜色区分主次。
//
// running 为真时给动作词加「渐变扫光」：一条高亮带从左到右循环扫过，
// 与思考中的进行态同一套效果，作为运行中工具的默认动效。
func (app *ChatApp) workActionText(c *ui.Context, tk *theme.Tokens, text string, running bool) {
	display.Text(c, text, display.TextProps{FontSize: app.workFontSize(), Rows: 1, Shiny: running}).
		TextColor(tk.TextTertiary)
}

// workRowTitle 是行内主标题。
func (app *ChatApp) workRowTitle(c *ui.Context, tk *theme.Tokens, text string, strong bool) {
	display.Text(c, text, display.TextProps{FontSize: app.workFontSize(), Strong: strong, Rows: 1}).
		TextColor(tk.TextSecondary)
}

// toolRunning 报告工具是否处于运行中（含待执行）。
func toolRunning(tool *ToolDisplayItem) bool {
	return tool.State == types.ToolStateRunning || tool.State == types.ToolStatePending
}

// workStateIcon 在右侧槽画统一的状态图标。
//
// 完成态刻意用弱色对勾而不是绿色「完成」徽标：徽标每行一个色块，
// 会把一条安静的过程流变成满屏标签；对勾只占 12px，状态照样一眼可辨。
func workStateIcon(c *ui.Context, tk *theme.Tokens, state types.ToolState) {
	switch state {
	case types.ToolStatePending:
		display.Icon(c, lucide.Clock(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
	case types.ToolStateRunning:
		display.Icon(c, lucide.LoaderCircle(), display.IconProps{Size: display.IconSmall, Spin: true}).
			TextColor(tk.Info)
	case types.ToolStateError:
		display.Icon(c, lucide.X(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.Error)
	default:
		display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
	}
}

// compactDirPath 只保留目录末尾两级，把机器路径的前缀收成省略号。
//
// 完整路径对「定位文件」几乎没有增量信息，却会把文件名挤成 "zcode_im…"；
// 先收目录，再让文件名保持完整，行内主次才立得住。
func compactDirPath(dir string) string {
	dir = strings.TrimSuffix(strings.TrimSpace(dir), "/")
	if dir == "" || dir == "." {
		return ""
	}
	parts := strings.Split(dir, "/")
	if len(parts) <= 3 {
		return dir + "/"
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/") + "/"
}

// workCategoryTone 是分组头代表图标的状态色：探索蓝、执行绿、修改橙。
// 只给图标上色，不给整行上色——色块会把「过程」抬到和「正文」抢注意力。
func workCategoryTone(tk *theme.Tokens, category WorkCategory) ui.Color {
	switch category {
	case WorkCategoryExplore:
		return tk.Info
	case WorkCategoryRun:
		return tk.Success
	case WorkCategoryChange:
		return tk.Warning
	default:
		return tk.TextTertiary
	}
}
