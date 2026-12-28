package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// 设置内容列按 Lobe 桌面示例的 form 版式收敛：
// 官方 examples/desktop/page_settings.go 用 Filled 分组 + 横向字段行，
// 这里保留项目现有的弹窗/导航外壳，只复用它的内容列、卡片与行距规则。
const (
	settingsContentMaxWidth float32 = 896
	settingsPagePadding     float32 = 20
	settingsRowPaddingX     float32 = 16
	settingsRowPaddingY     float32 = 14
	settingsRowMinHeight    float32 = 58
	settingsControlMinWidth float32 = 180
	settingsRailBottomGap   float32 = 18
)

// settingsGroupTitle 分组标题：比页面标题小一级、比正文大一级，用字重和字号建立层级。
func settingsGroupTitle(c *ui.Context, title string) {
	display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})
}

// settingsPageIntro 页面标题 + 一句说明。所有一级设置分区只在内容列顶部出现一次。
func settingsPageIntro(c *ui.Context, title, desc string) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		display.Text(c, title, display.TextProps{FontSize: FontPage, Strong: true})
		if desc != "" {
			display.Text(c, desc, display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody, Rows: 2,
			})
		}
	})
}

// settingsCardGroup 一个 Lobe 风格分组：标题 + 说明 + 圆角卡片。
// 卡片内只容纳 settingsCardRow；调用方不需要再手写圆角、边框与分隔线。
func settingsCardGroup(c *ui.Context, tk *theme.Tokens, title, desc string, body func()) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		if title != "" {
			settingsGroupTitle(c, title)
		}
		if desc != "" {
			display.Text(c, desc, display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody, Rows: 3,
			})
		}
		settingsPanel(c, tk, body)
	})
}

// settingsCardRow 卡片内一行：左侧标题/说明，右侧固定宽度的控件列。
// 与 Lobe form.Field 的 Horizontal 结构一致，避免长说明把控件挤到不可见。
func settingsCardRow(c *ui.Context, title, desc string, control func()) {
	ui.Row(c).FillWidth().MinHeight(settingsRowMinHeight).
		Padding(settingsRowPaddingY, settingsRowPaddingX).
		AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			if title != "" {
				// 条目是页面里最低一级信息：常规字重，不再与分组标题抢层级。
				display.Text(c, title, display.TextProps{FontSize: FontBody})
			}
			if desc != "" {
				display.Text(c, desc, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Rows: 3,
				})
			}
		})
		ui.Row(c).Shrink(0).MinWidth(settingsControlMinWidth).
			AlignItems(ui.Center).Justify(ui.End).Children(control)
	})
}

// settingsCardDivider 卡片内行间分隔线。用 FillSecondary，深色下比 BorderSecondary 可见。
func settingsCardDivider(c *ui.Context, tk *theme.Tokens) {
	ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
}

// settingsSectionHeading 数据可视化等自定义区块的标题与说明。
func settingsSectionHeading(c *ui.Context, title, desc string, body func()) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		settingsGroupTitle(c, title)
		if desc != "" {
			display.Text(c, desc, display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody, Rows: 2,
			})
		}
		body()
	})
}

// settingsPanel 无标题的自定义内容卡片。
func settingsPanel(c *ui.Context, tk *theme.Tokens, body func()) {
	ui.Column(c).FillWidth().Radius(tk.BorderRadiusLG).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Clip().Children(body)
}

// settingsListCard 统一的列表卡片：圆角描边容器 + 可选表头 + 行内容。
//
// 设置页里所有「一列可扫读的条目」（项目 / 归档 / worktree / 导入项目树）都走
// 这一套容器，避免有的页面用独立灰底卡片、有的用描边列表。header 非 nil 时渲染
// 一条带底部分隔线的常驻表头（标题 / 统计 / 刷新）；body 内由调用方用
// settingsCardDivider 分隔各行。
func settingsListCard(c *ui.Context, tk *theme.Tokens, header func(), body func()) {
	settingsPanel(c, tk, func() {
		if header != nil {
			ui.Row(c).FillWidth().MinHeight(44).Padding(0, settingsRowPaddingX).
				AlignItems(ui.Center).Gap(10).Children(header)
			settingsCardDivider(c, tk)
		}
		body()
	})
}

// settingsPopoverStyle 设置页浮层的尺寸与间距。
type settingsPopoverStyle struct {
	Width     float32
	MaxHeight float32
	Gap       float32
}

// styleSettingsPopover 给浮层面板套上统一的 Lobe 面板皮：圆角 LG、BgElevated、
// 1px BorderSecondary、BoxShadowSecondary。四个设置页下拉不再各自手写这套圆角/
// 底色/描边/阴影，只有锚点位置与尺寸由调用方决定。
func styleSettingsPopover(panel ui.Element, tk *theme.Tokens, p settingsPopoverStyle) {
	panel.Radius(tk.BorderRadiusLG).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Padding(6)
	if p.Width > 0 {
		panel.Width(p.Width)
	}
	if p.MaxHeight > 0 {
		panel.MaxHeight(p.MaxHeight)
	}
	if p.Gap > 0 {
		panel.Gap(p.Gap)
	}
	tk.Elevate(panel, theme.BoxShadowSecondary)
}

// settingsCardInfoRow 只读信息行：左侧标题，右侧等宽值与复制按钮。
func settingsCardInfoRow(c *ui.Context, tk *theme.Tokens, label, value string, copyValue func()) {
	ui.Row(c).FillWidth().MinHeight(settingsRowMinHeight).
		Padding(settingsRowPaddingY, settingsRowPaddingX).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
		display.Text(c, label, display.TextProps{
			// 只读路径以值为主：标签不要再抢视觉焦点。
			Type: display.TextSecondary, FontSize: FontBody, Rows: 1,
		}).Grow(1).Basis(0).MinWidth(0)
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, value, display.TextProps{
				FontSize: FontSmall, Code: true, Rows: 1,
			})
			if copyValue != nil {
				if action.ActionIcon(c, lucide.Copy(), action.ActionIconProps{
					Size: theme.Small, Title: locales.SettingsCopyLabel() + label,
				}).Clicked() {
					copyValue()
				}
			}
		})
	})
}
