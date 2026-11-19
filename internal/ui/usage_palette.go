package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 使用统计专用配色。
//
// 原版用 `--color-usage-chart-1..6`（sky/teal/violet/rose/indigo/cyan）
// 与 `--color-usage-heatmap-0..4`（sky 按明度递进）。
// Go 版没有这组 CSS 变量，这里从 Lobe 主题基色派生，禁止写裸 RGB 常量：
//   - 图表色取基色本身，保证深浅主题下都跟随主题；
//   - 热力图用基色与卡片底色按比例混合，模拟 color-mix 的明度阶梯。

// usageChartColors 模型图表色板（6 档）。
// 原版是 sky/teal/violet/rose/indigo/cyan；Lobe token 里没有 teal/violet/rose，
// 用语义最接近的 Cyan/Green/Purple/Red/Geekblue 顶替，保证深浅主题都跟随基色。
var usageChartColors = []func(theme.Tokens) ui.Color{
	func(t theme.Tokens) ui.Color { return t.Blue },
	func(t theme.Tokens) ui.Color { return t.Cyan },
	func(t theme.Tokens) ui.Color { return t.Purple },
	func(t theme.Tokens) ui.Color { return t.Red },
	func(t theme.Tokens) ui.Color { return t.Geekblue },
	func(t theme.Tokens) ui.Color { return t.Green },
}

// usageChartColor 取第 i 档图表色；超出色板时循环复用。
func usageChartColor(tk *theme.Tokens, i int) ui.Color {
	if len(usageChartColors) == 0 {
		return tk.Primary
	}
	idx := i % len(usageChartColors)
	return usageChartColors[idx](*tk)
}

// usageHeatmapMix 热力图 0..4 档与底色的混合比例。
// 原版 color-mix(sky 0%, surface) 让 0 档等于卡片底色；但 Go 版没有
// 网格背景层，0 档完全融入底色会让整张网格只剩有数据的那几个格子可见，
// 因此 0 档给一个很低的基数，保证「有格子但没用量」依然可辨认。
var usageHeatmapMix = [...]float32{0.06, 0.20, 0.38, 0.60, 0.84}

// usageHeatmapColor 取热力图第 level 档颜色。
func usageHeatmapColor(tk *theme.Tokens, level int) ui.Color {
	if level < 0 {
		level = 0
	}
	if level >= len(usageHeatmapMix) {
		level = len(usageHeatmapMix) - 1
	}
	// 深色主题下底色是 BgElevated（卡片底色），浅色同样用它，
	// 这样 0 档「无用量」格与卡片融为一体，不出现多余方块。
	base := tk.BgElevated
	return base.Mix(tk.Blue, usageHeatmapMix[level])
}
