package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/usage"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「设置 → 使用统计」的页面渲染（对齐原版 AppUsagePanel）。
// 数据来自 usageStatsState.Snapshot（由 internal/usage 聚合），渲染只读快照，
// 扫描与失效规则见 usage_view.go。

// usageRanges 范围 tab 顺序，与原版一致（all 只用于摘要，不提供切换）。
var usageRanges = []usage.Range{usage.Range7d, usage.Range30d}

func usageRangeLabel(r usage.Range) string {
	switch r {
	case usage.Range7d:
		return locales.SettingsUsageRange7d()
	case usage.Range30d:
		return locales.SettingsUsageRange30d()
	default:
		return locales.SettingsUsageRangeAll()
	}
}

// renderUsagePage 使用统计整页。
func (app *ChatApp) renderUsagePage(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.UsageStats
	// 范围默认值由状态自己补（带锁），渲染不直接写字段。
	st.setRangeIfEmpty(usage.Range7d)
	app.ensureUsageStats(st)
	// 一次性取快照：本帧后续渲染只看它，扫描协程期间回写不会撕裂本帧显示。
	view := st.view()

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.SettingsUsage(), locales.SettingsUsageIntro())

		// 范围 tabs + 刷新
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			app.renderUsageRangeTabs(c, tk, st, view.Range)
			ui.Spacer(c)
			if view.Scanning {
				display.Text(c, locales.SettingsUsageScanning(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			}
			if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
				Size: theme.Small, Title: locales.SettingsUsageRescan(),
			}).Clicked() {
				app.invalidateUsageStats()
			}
		})

		if view.ScanErr != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				feedback.Alert(c, locales.SettingsUsageLoadFailed(), feedback.AlertProps{
					Type:        feedback.Error,
					Variant:     feedback.Soft,
					Description: view.ScanErr,
					Selectable:  true,
				}).Grow(1)
				if action.Button(c, locales.CommonRetry(), action.ButtonProps{Variant: action.Text, Size: theme.Small}).Clicked() {
					app.invalidateUsageStats()
				}
			})
			return
		}

		// 首次扫描未完成：铺骨架屏，避免「读取中」一行文字下面大片空白，
		// 也让数据到位后布局不跳。
		if !view.Loaded {
			app.renderUsageSkeleton(c, tk)
			return
		}

		snap := view.Snapshot
		if !snap.HasData {
			app.renderUsageEmptyState(c, tk)
			return
		}

		app.renderUsageSummaryStrip(c, tk, snap)
		app.renderUsageHeatmap(c, tk, snap)
		app.renderUsageDailyTrend(c, tk, snap)
		app.renderUsageModelDonut(c, tk, snap)
		app.renderUsageModelList(c, tk, snap)
		app.renderUsageToolList(c, tk, snap)
	})
}

// renderUsageSkeleton 首次扫描未完成时的骨架屏。
//
// 按真实页面的分区顺序与大致高度铺占位块（摘要条 → 次级指标 → 热力图 → 趋势 →
// 环形 → 模型 → 工具），数据到位后布局不会突然跳高。用 Lobe 的 display.Skeleton
// 统一底色与圆角，动画走淡入淡出（比扫光更安静，适合整页占位）。
func (app *ChatApp) renderUsageSkeleton(c *ui.Context, tk *theme.Tokens) {
	const anim = display.SkeletonFade

	// 摘要条：5 列，每列一个数值块 + 标签块，与 renderUsageSummaryStrip 同构。
	settingsPanel(c, tk, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
			for i := 0; i < 5; i++ {
				if i > 0 {
					ui.Box(c).Width(1).Background(tk.BorderSecondary)
				}
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(12, 12).
					AlignItems(ui.Center).Gap(6).Children(func() {
					display.Skeleton(c, display.SkeletonProps{Width: 64, Height: 20, Animation: anim})
					display.Skeleton(c, display.SkeletonProps{Width: 48, Height: 12, Animation: anim})
				})
			}
		})
	})

	// 次级指标：5 张卡片，与 renderUsageSecondaryMetrics 同构。
	ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(8).Children(func() {
		for i := 0; i < 5; i++ {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(10, 12).Radius(10).
				Background(tk.BgElevated).Border(1, tk.BorderSecondary).Gap(6).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Skeleton(c, display.SkeletonProps{Width: 40, Height: 12, Animation: anim})
				display.Skeleton(c, display.SkeletonProps{Width: 56, Height: 16, Animation: anim})
			})
		}
	})

	// 各图表分区：标题骨架 + 内容块骨架，高度贴近真实区块。
	for _, h := range []float32{120, 200, 160, 180, 140} {
		usageSkeletonSection(c, h, anim)
	}
}

// usageSkeletonSection 一个图表分区的骨架：标题行 + 内容块。
func usageSkeletonSection(c *ui.Context, height float32, anim display.SkeletonAnimation) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		display.Skeleton(c, display.SkeletonProps{Width: 120, Height: 16, Animation: anim})
		display.Skeleton(c, display.SkeletonProps{Height: height, Animation: anim})
	})
}

// renderUsageDailyTrend 每日 Token 趋势：每个模型一条折线。
// X 轴按每日序列等分，Y 轴上限取可见序列的单点峰值（不是每日总量），
// 避免多条非堆叠折线被总量范围压扁。
func (app *ChatApp) renderUsageDailyTrend(c *ui.Context, tk *theme.Tokens, snap usage.Snapshot) {
	days := snap.DailyModelUsage
	if len(days) == 0 {
		return
	}

	// 取前 6 个模型作为独立折线，其余并入「其他」。
	series, otherSeries := usageTrendSeries(snap)

	// Y 上限：所有可见序列里的单点峰值。
	peak := float32(0)
	for _, values := range series {
		for _, v := range values {
			if v > peak {
				peak = v
			}
		}
	}
	for _, v := range otherSeries {
		if v > peak {
			peak = v
		}
	}
	if peak <= 0 {
		peak = 1
	}

	settingsSectionHeading(c, locales.SettingsUsageDailyTrend(),
		locales.SettingsUsageDailyTrendDescription(len(days)), func() {
			ui.Column(c).FillWidth().Gap(8).Padding(12).Radius(10).
				Background(tk.BgElevated).Border(1, tk.BorderSecondary).Children(func() {
				// 图例
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
					for i, m := range snap.Models {
						if i >= 6 {
							break
						}
						ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
							ui.Box(c).Size(8, 8).Radius(2).Background(usageChartColor(tk, i))
							display.Text(c, usageModelLabel(m.ModelID),
								display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
						})
					}
				})

				// 绘图区高 160：用 Draw 画网格与折线，坐标由 chart 换算。
				// 悬停：指针位置换算到最近的日期。Bounds 取上一帧，首帧宽为 0
				// 时不出读数；PointerPosition 会请求补帧，指针移动后自然出现。
				chartBox := ui.Box(c).FillWidth().Height(160)
				mx, _, over := chartBox.PointerPosition()
				chartWidth := chartBox.Bounds().W
				hoverIdx := -1
				if over && chartWidth > 0 && len(days) > 1 {
					hoverIdx = int(mx/chartWidth*float32(len(days)-1) + 0.5)
					if hoverIdx < 0 {
						hoverIdx = 0
					} else if hoverIdx >= len(days) {
						hoverIdx = len(days) - 1
					}
				}

				chartBox.Draw(func(p *ui.Painter, r ui.Rect) {
					ys := chart.NewLinear(0, float64(peak)).Nice(4)
					// 横向网格 + Y 轴刻度
					for _, tick := range ys.Ticks(4) {
						y := chart.Y(r, tick.At)
						p.Line(r.X, y, r.X+r.W, y, 1, tk.BorderSecondary)
					}
					// 每条序列：x 等分，y 按峰值换算。按模型顺序取色，与图例一致。
					modelIDs := usageTrendModelIDs(snap)
					for i, id := range modelIDs {
						drawUsageLine(p, r, series[id], ys, usageChartColor(tk, i))
					}
					if len(otherSeries) > 0 {
						drawUsageLine(p, r, otherSeries, ys, tk.TextTertiary)
					}
					if hoverIdx >= 0 {
						// 竖向指示线 + 每条序列的数据点，配合浮层读数。
						x := r.X + float32(hoverIdx)/float32(len(days)-1)*r.W
						p.Line(x, r.Y, x, r.Y+r.H, 1, tk.Border)
						for i, id := range modelIDs {
							drawUsageDot(p, r, x, ys, series[id][hoverIdx], usageChartColor(tk, i), tk)
						}
						if len(otherSeries) > 0 {
							drawUsageDot(p, r, x, ys, otherSeries[hoverIdx], tk.TextTertiary, tk)
						}
					}
				})

				if hoverIdx >= 0 {
					chartBox.Children(func() {
						usageTrendTooltip(c, tk, days, hoverIdx,
							usageTrendModelIDs(snap), series, otherSeries, chartWidth)
					})
				}

				// X 轴首尾日期标签（中间刻度省略，避免窄宽度下重叠）。
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
					display.Text(c, shortDate(days[0].Date),
						display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					display.Text(c, shortDate(days[len(days)-1].Date),
						display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				})
			})
		})
}

// drawUsageLine 在给定矩形里按归一化 x/峰值 y 画一条折线。
func drawUsageLine(p *ui.Painter, r ui.Rect, values []float32, ys chart.Linear, color ui.Color) {
	n := len(values)
	if n == 0 {
		return
	}
	xs := make([]float32, n)
	for i := range xs {
		if n == 1 {
			xs[i] = 0.5
		} else {
			xs[i] = float32(i) / float32(n-1)
		}
	}
	// 值转归一化 y（0..1），供 chart.Line 再换算到像素。
	yNorm := make([]float32, n)
	for i, v := range values {
		yNorm[i] = ys.At(float64(v))
	}
	p.StrokePath(chart.Line(r, xs, yNorm, chart.CurveMonotone), 1.5, color)
}

// drawUsageDot 画一个数据点：外圈用卡片底色垫底，内圈是序列色，
// 让交错的曲线在悬停指示线上仍然分得清。
func drawUsageDot(p *ui.Painter, r ui.Rect, x float32, ys chart.Linear, v float32, color ui.Color, tk *theme.Tokens) {
	y := chart.Y(r, ys.At(float64(v)))
	p.Fill(ui.Rect{X: x - 4, Y: y - 4, W: 8, H: 8}, tk.BgElevated, 4)
	p.Fill(ui.Rect{X: x - 3, Y: y - 3, W: 6, H: 6}, color, 3)
}

// usageTrendTooltip 悬停读数浮层：日期 + 各模型当日 Token + 合计。
// 固定在绘图区顶部，靠近哪半边就贴哪边，避免超出图表宽度。
func usageTrendTooltip(
	c *ui.Context, tk *theme.Tokens,
	days []usage.DayModels, idx int,
	modelIDs []string, series map[string][]float32, other []float32,
	chartWidth float32,
) {
	const tipWidth float32 = 224
	x := float32(idx) / float32(len(days)-1) * chartWidth
	left := x + 12
	if left+tipWidth > chartWidth {
		left = x - 12 - tipWidth
	}
	if left < 0 {
		left = 0
	}

	tip := ui.Column(c).Absolute().Left(left).Top(4).Width(tipWidth).Gap(3).
		Padding(8).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary)
	tk.Elevate(tip, theme.BoxShadowSecondary)
	tip.Children(func() {
		display.Text(c, shortDate(days[idx].Date), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})

		valueRow := func(label string, value float32, color ui.Color) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Size(6, 6).Shrink(0).Radius(1.5).Background(color)
				display.Text(c, label, display.TextProps{FontSize: FontCaption, Rows: 1}).
					Grow(1).Basis(0).MinWidth(0)
				display.Text(c, formatTokens(int(value)), display.TextProps{
					FontSize: FontCaption, Strong: true,
				})
			})
		}

		total := float32(0)
		hasOther := false
		for _, v := range other {
			if v > 0 {
				hasOther = true
				break
			}
		}
		if len(other) > 0 {
			total = other[idx]
		}
		for i, id := range modelIDs {
			valueRow(usageModelLabel(id), series[id][idx], usageChartColor(tk, i))
			total += series[id][idx]
		}
		if hasOther {
			valueRow(locales.SettingsUsageOtherModels(), other[idx], tk.TextTertiary)
		}
		ui.Box(c).FillWidth().Height(1).Margin(1, 0).Background(tk.BorderSecondary)
		valueRow(locales.SettingsUsageTotal(), total, tk.Primary)
	})
}

// usageTrendModelIDs 趋势图展示的模型 ID（前 6 个，按 token 降序）。
func usageTrendModelIDs(snap usage.Snapshot) []string {
	ids := make([]string, 0, 6)
	for i, m := range snap.Models {
		if i >= 6 {
			break
		}
		ids = append(ids, m.ModelID)
	}
	return ids
}

// usageTrendSeries 按模型拆出折线序列（前 6 个）与「其他」序列。
func usageTrendSeries(snap usage.Snapshot) (map[string][]float32, []float32) {
	ids := usageTrendModelIDs(snap)
	series := make(map[string][]float32, len(ids))
	for _, id := range ids {
		series[id] = make([]float32, len(snap.DailyModelUsage))
	}
	other := make([]float32, len(snap.DailyModelUsage))
	known := make(map[string]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}

	for di, day := range snap.DailyModelUsage {
		for _, m := range day.Models {
			if known[m.ModelID] {
				series[m.ModelID][di] += float32(m.Tokens)
			} else {
				other[di] += float32(m.Tokens)
			}
		}
	}
	return series, other
}

// renderUsageModelDonut 模型占比环形图：左图右明细。
func (app *ChatApp) renderUsageModelDonut(c *ui.Context, tk *theme.Tokens, snap usage.Snapshot) {
	if len(snap.Models) == 0 || snap.Summary.TotalTokens <= 0 {
		return
	}

	// 前 6 个模型 + 可能的「其他」构成扇区。
	shares := make([]float64, 0, 7)
	colors := make([]ui.Color, 0, 7)
	labels := make([]string, 0, 7)
	for i, m := range snap.Models {
		if i >= 6 {
			break
		}
		shares = append(shares, float64(m.Tokens))
		colors = append(colors, usageChartColor(tk, i))
		labels = append(labels, usageModelLabel(m.ModelID))
	}
	if _, restTokens := usageModelRest(snap); restTokens > 0 {
		shares = append(shares, float64(restTokens))
		colors = append(colors, tk.TextTertiary)
		labels = append(labels, locales.SettingsUsageOtherModels())
	}

	slices := chart.Pie(shares, 0.02)

	settingsSectionHeading(c, locales.SettingsUsageModelShare(), locales.SettingsUsageModelShareDescription(), func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(16).Children(func() {
			ui.Box(c).Width(160).Height(160).Draw(func(p *ui.Painter, r ui.Rect) {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				outer := minF(r.W, r.H) / 2 * 0.92
				inner := outer * 0.60
				for i, s := range slices {
					p.FillPath(chart.Sector(cx, cy, inner, outer, s), colors[i])
				}
			})

			// 右侧明细
			ui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
				total := 0
				for _, m := range snap.Models {
					total += m.Tokens
				}
				for i := range shares {
					share := 0.0
					if total > 0 {
						share = shares[i] / float64(total)
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Box(c).Size(8, 8).Radius(2).Background(colors[i])
						display.Text(c, labels[i], display.TextProps{FontSize: FontSmall, Rows: 1})
						ui.Spacer(c)
						display.Text(c, formatTokens(int(shares[i])), display.TextProps{
							FontSize: FontSmall, Code: true, Rows: 1,
						})
						display.Text(c, formatPercent(share), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
						})
					})
				}
			})
		})
	})
}

// minF 返回两个 float32 中较小者。
func minF(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

// shortDate 把 yyyy-MM-dd 缩成 MM-dd。
func shortDate(date string) string {
	if len(date) >= 10 {
		return date[5:10]
	}
	return date
}

// renderUsageRangeTabs 范围切换 pill。
// activeRange 由调用方从本帧快照传入：渲染期间不重新读状态，避免一帧内
// 出现「tab 已高亮但内容还是旧范围」的撕裂。
func (app *ChatApp) renderUsageRangeTabs(c *ui.Context, tk *theme.Tokens, st *usageStatsState, activeRange usage.Range) {
	rangeLabels := make([]string, len(usageRanges))
	rangeSelected := 0
	for i, r := range usageRanges {
		rangeLabels[i] = usageRangeLabel(r)
		if r == activeRange {
			rangeSelected = i
		}
	}
	action.Segmented(c, &rangeSelected, rangeLabels,
		action.SegmentedProps{Size: theme.Small})
	if rangeSelected >= 0 && rangeSelected < len(usageRanges) {
		if r := usageRanges[rangeSelected]; r != activeRange {
			// 切范围 = 换一份聚合口径，必须重算快照。
			st.setRange(r)
			app.invalidateUsageStats()
		}
	}
}

// renderUsageSummaryStrip 摘要条：5 项指标等分 + 1px 分隔线。
func (app *ChatApp) renderUsageSummaryStrip(c *ui.Context, tk *theme.Tokens, snap usage.Snapshot) {
	s := snap.Summary
	items := []struct {
		label string
		value string
	}{
		{locales.SettingsUsageTotalTokens(), formatTokens(s.TotalTokens)},
		{locales.SettingsUsagePeakTokens(), formatTokens(s.PeakDayTokens)},
		{locales.SettingsUsageLongestChat(), formatDurationMs(s.LongestSessionMs)},
		{locales.SettingsUsageCurrentStreak(), locales.CommonDays(s.CurrentStreakDays)},
		{locales.SettingsUsageLongestStreak(), locales.CommonDays(s.LongestStreakDays)},
	}

	settingsPanel(c, tk, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
			for i, item := range items {
				if i > 0 {
					ui.Box(c).Width(1).Background(tk.BorderSecondary)
				}
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(12, 12).
					AlignItems(ui.Center).Gap(4).Children(func() {
					display.Text(c, item.value,
						display.TextProps{FontSize: FontTitle, Strong: true, Rows: 1})
					display.Text(c, item.label,
						display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1})
				})
			}
		})

		if snap.HasEstimated {
			ui.Row(c).FillWidth().Padding(8, 12).AlignItems(ui.Center).Gap(6).
				BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
				display.Icon(c, lucide.Info(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
				// 必须说清「影响哪些指标」：用户看到命中率与账单对不上时，
				// 第一件事就是怀疑这个数怎么来的。token 总量仍含估算轮，
				// 但命中率不含——两者规则不同，这里逐项写出来。
				// 带上排除轮数，比「部分轮次」更能让用户判断影响有多大。
				display.Text(c, locales.SettingsUsageEstimatedNotice(s.CacheExcludedTurns),
					display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})
		}
	})

	// 次级指标：会话/轮次/工具/缓存命中率。
	app.renderUsageSecondaryMetrics(c, tk, s)
}

// renderUsageSecondaryMetrics 第二行指标卡（会话、轮次、工具调用、缓存命中）。
//
// 布局对齐上面一排摘要条：卡片内容水平居中，标签在上、数值在下，读数一眼可扫。
// 缓存卡的副标题不再常驻：命中率的分母口径（含缓存写入）与排除规则（估算轮
// 不计入）直接决定这个百分比能否与账单对得上，但一直摊在卡片里会把这一排
// 撑得高低参差。口径说明收进标签后的感叹号，悬停/聚焦才展开。
func (app *ChatApp) renderUsageSecondaryMetrics(c *ui.Context, tk *theme.Tokens, s usage.Summary) {
	cards := []struct {
		label string
		value string
		hint  string
	}{
		{locales.SettingsUsageSessions(), fmt.Sprintf("%d", s.TotalSessions), ""},
		{locales.SettingsUsageTurns(), fmt.Sprintf("%d", s.TotalTurns), ""},
		{locales.SettingsUsageActiveDays(), fmt.Sprintf("%d", s.ActiveDays), ""},
		{locales.SettingsUsageToolCalls(), fmt.Sprintf("%d", s.ToolCallCount), ""},
		{locales.SettingsUsageCacheHitRate(), cacheRateValue(s), cacheRateHint(s)},
	}
	ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(8).Children(func() {
		for _, card := range cards {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(10, 12).Radius(10).
				Background(tk.BgElevated).Border(1, tk.BorderSecondary).Gap(3).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					display.Text(c, card.label, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
					if card.hint != "" {
						usageHintIcon(c, tk, card.hint)
					}
				})
				display.Text(c, card.value, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			})
		}
	})
}

// usageHintIcon 渲染标签后的口径说明感叹号。
//
// 用 Box 而不是裸 Icon 当锚点：图标本身只有 14px，悬停目标太小；
// Box 的 16px 命中区在手感上更稳，也便于统一 Label 给读屏。
func usageHintIcon(c *ui.Context, tk *theme.Tokens, hint string) {
	anchor := ui.Box(c).Size(16, 16).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorHelp).Label(locales.SettingsUsageHintLabel()).Children(func() {
		display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
	})
	overlay.Tooltip(c, anchor, hint, overlay.TooltipProps{Placement: overlay.Top})
}

// cacheRateValue 返回缓存命中率的展示值。
//
// 没有实测数据时显示「暂无数据」而不是 0%：0% 是一个结论（「缓存完全没命中」），
// 而真相是「我们没有供应商返回的用量」。Claude Code 的 statusline 同样在
// 无数据时返回 null 而不是 0。
func cacheRateValue(s usage.Summary) string {
	if !s.CacheHitRateKnown {
		return locales.SettingsUsageNoData()
	}
	return formatPercent(s.CacheHitRate)
}

// cacheRateHint 返回命中率的口径说明，直接写在卡片里。
//
// 两段文案对应两个必须让用户知道的事实：
//   - 分母含缓存写入（刚写进缓存不是命中，但它确实是输入）；
//   - 估算轮被排除（否则会把真实命中率机械性拉低）。
func cacheRateHint(s usage.Summary) string {
	if !s.CacheHitRateKnown {
		return locales.SettingsUsageNoProviderUsage()
	}
	hint := locales.SettingsUsageCacheFormula()
	if s.CacheExcludedTurns > 0 {
		hint += locales.SettingsUsageCacheExcluded(s.CacheExcludedTurns)
	}
	return hint
}

// renderUsageHeatmap 52 周 Token 活动网格。
// 每列一周、每行从周日到周六；格色按单日 token 相对峰值分级。
func (app *ChatApp) renderUsageHeatmap(c *ui.Context, tk *theme.Tokens, snap usage.Snapshot) {
	hm := snap.Heatmap
	settingsSectionHeading(c, locales.SettingsUsageTokenActivity(), locales.SettingsUsageTokenActivityDescription(), func() {
		ui.Column(c).FillWidth().Gap(8).Padding(12).Radius(10).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary).Children(func() {
			// 52 列等分，每列 7 个固定尺寸格子。
			// 不用 AspectRatio：它按「宽度/比率」推高度，列宽由弹性分配得到、
			// 布局前为 0，算出来高度也是 0，整张网格会退化成一列竖条。
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(usageHeatmapGap).Children(func() {
				for _, week := range hm.Weeks {
					week := week
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(usageHeatmapGap).Children(func() {
						for _, cell := range week.Days {
							cell := cell
							box := ui.Box(c).FillWidth().Height(usageHeatmapCellSize).Radius(2).
								Background(usageHeatmapColor(tk, cell.Level))
							if !cell.Empty {
								box.Border(1, tk.BorderSecondary)
							}
							if cell.Empty {
								box.Label(locales.SettingsUsageNoUsageOn(cell.Date))
							} else {
								box.Label(usageHeatmapCellLabel(cell))
								box.Tooltip(usageHeatmapCellLabel(cell))
							}
						}
					})
				}
			})

			// 月份标签：按周首日所属月份分组，避免逐格重复文字。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(2).Children(func() {
				for _, label := range usageHeatmapMonthLabels(hm) {
					label := label
					ui.Box(c).Grow(float32(label.span)).Basis(0).Children(func() {
						if label.text != "" {
							display.Text(c, label.text,
								display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
						}
					})
				}
			})

			// 图例：较少 → 较多
			ui.Row(c).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(4).Children(func() {
				display.Text(c, locales.SettingsUsageLess(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				for level := 0; level <= 4; level++ {
					ui.Box(c).Size(10, 10).Radius(2).Background(usageHeatmapColor(tk, level))
				}
				display.Text(c, locales.SettingsUsageMore(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})
		})
	})
}

// renderUsageModelList 模型用量：顶部为占比条，下面是明细行。
func (app *ChatApp) renderUsageModelList(c *ui.Context, tk *theme.Tokens, snap usage.Snapshot) {
	if len(snap.Models) == 0 {
		return
	}
	settingsSectionHeading(c, locales.SettingsUsageModelUsage(), locales.SettingsUsageModelUsageDescription(), func() {
		ui.Column(c).FillWidth().Radius(10).Background(tk.BgElevated).
			Border(1, tk.BorderSecondary).Clip().Children(func() {
			// 顶部占比条：前 6 个模型用图表色，其余合并。
			app.renderUsageModelShareBar(c, tk, snap)

			for i, m := range snap.Models {
				if i >= 6 {
					break
				}
				m := m
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				ui.Row(c).FillWidth().Padding(10, 14).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(8, 8).Radius(2).Background(usageChartColor(tk, i))
					display.Text(c, usageModelLabel(m.ModelID), display.TextProps{
						FontSize: FontSmall, Rows: 1,
					})
					ui.Spacer(c)
					display.Text(c, formatTokens(m.Tokens), display.TextProps{
						FontSize: FontSmall, Code: true, Rows: 1,
					})
					display.Text(c, formatPercent(m.Share(snap.Summary.TotalTokens)),
						display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
				})
			}

			// 超出 6 个时的合并行。
			if rest, restTokens := usageModelRest(snap); rest > 0 {
				settingsCardDivider(c, tk)
				ui.Row(c).FillWidth().Padding(10, 14).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(8, 8).Radius(2).Background(tk.TextTertiary)
					display.Text(c, locales.SettingsUsageOtherModelsCount(rest), display.TextProps{
						FontSize: FontSmall, Rows: 1,
					})
					ui.Spacer(c)
					display.Text(c, formatTokens(restTokens), display.TextProps{
						FontSize: FontSmall, Code: true, Rows: 1,
					})
					display.Text(c, formatPercent(float64(restTokens)/float64(max(snap.Summary.TotalTokens, 1))),
						display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
				})
			}
		})
	})
}

// renderUsageModelShareBar 顶部横向占比条。
func (app *ChatApp) renderUsageModelShareBar(c *ui.Context, tk *theme.Tokens, snap usage.Snapshot) {
	total := snap.Summary.TotalTokens
	if total <= 0 {
		return
	}
	appearanceCardInner := ui.Row(c).FillWidth().Height(10).Children(func() {
		sum := 0
		for i, m := range snap.Models {
			if i >= 6 {
				break
			}
			share := float64(m.Tokens) / float64(total)
			if share <= 0 {
				continue
			}
			sum += m.Tokens
			ui.Box(c).Grow(float32(share)).Basis(0).Background(usageChartColor(tk, i))
		}
		// 剩余（第 7 个及以后）用弱色补齐，保证条总是满宽。
		if rest := total - sum; rest > 0 {
			ui.Box(c).Grow(float32(float64(rest) / float64(total))).Basis(0).
				Background(tk.TextTertiary)
		}
	})
	appearanceCardInner.Clip()
}

// renderUsageToolList 工具用量明细。
func (app *ChatApp) renderUsageToolList(c *ui.Context, tk *theme.Tokens, snap usage.Snapshot) {
	if len(snap.Tools) == 0 {
		return
	}
	settingsSectionHeading(c, locales.SettingsUsageToolUsage(), locales.SettingsUsageToolUsageDescription(), func() {
		ui.Column(c).FillWidth().Radius(10).Background(tk.BgElevated).
			Border(1, tk.BorderSecondary).Clip().Children(func() {
			for i, tool := range snap.Tools {
				if i >= 8 {
					break
				}
				tool := tool
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				ui.Row(c).FillWidth().Padding(10, 14).AlignItems(ui.Center).Gap(10).Children(func() {
					display.Text(c, tool.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
					ui.Spacer(c)
					display.Text(c, locales.CommonTimes(tool.Calls), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
					})
					if tool.Errors > 0 {
						display.Text(c, locales.SettingsUsageFailed(formatPercent(tool.ErrorRate())),
							display.TextProps{FontSize: FontCaption, Rows: 1}).TextColor(tk.Error)
					}
					display.Text(c, formatDurationMs(tool.AvgDurationMs()), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
					})
				})
			}
		})
	})
}

// renderUsageEmptyState 无记录时的空态：统一用 Lobe 的 display.Empty，
// 与插件市场等页的空态保持同一套图标/标题/说明间距。
func (app *ChatApp) renderUsageEmptyState(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillWidth().Padding(32).Radius(10).Border(1, tk.BorderSecondary).
		Children(func() {
			display.Empty(c, display.EmptyProps{
				Icon:        lucide.ChartBar(),
				Title:       locales.SettingsUsageEmptyTitle(),
				Description: locales.SettingsUsageEmptyDescription(),
			})
		})
}

// ---------------------------------------------------------------- 小工具

// 热力图几何：格子固定高度与间距。
// 原版用 CSS grid 的 minmax(0,1fr) 让格子随宽度变化；mygo 的弹性列在布局前
// 宽度为 0，无法再由宽度推高度，因此这里给固定高度，列宽仍由 Row 等分。
const (
	usageHeatmapCellSize float32 = 10
	usageHeatmapGap      float32 = 2
)

// usageHeatmapCellLabel 单格 tooltip/无障碍文案。
func usageHeatmapCellLabel(cell usage.HeatmapCell) string {
	parts := []string{cell.Date, formatTokens(cell.Tokens) + " tokens"}
	if cell.Turns > 0 {
		parts = append(parts, locales.SettingsUsageRounds(cell.Turns))
	}
	if cell.ToolCalls > 0 {
		parts = append(parts, locales.SettingsUsageToolCallsCount(cell.ToolCalls))
	}
	return strings.Join(parts, " · ")
}

type usageMonthLabel struct {
	text string
	span int
}

// usageHeatmapMonthLabels 按周首日所在月份分组生成底部标签。
// 跨 13 个月时只保留最近 12 个文案，多余起始段保留占位以维持列对齐。
func usageHeatmapMonthLabels(hm usage.Heatmap) []usageMonthLabel {
	if len(hm.Weeks) == 0 {
		return nil
	}
	var labels []usageMonthLabel
	for _, week := range hm.Weeks {
		m := week.Days[0].Date
		text := ""
		if len(m) >= 7 {
			// 月份文案：「11 月」
			text = locales.SettingsUsageMonthLabel(strings.TrimLeft(m[5:7], "0"))
		}
		if len(labels) > 0 && labels[len(labels)-1].text == text {
			labels[len(labels)-1].span++
			continue
		}
		labels = append(labels, usageMonthLabel{text: text, span: 1})
	}
	const visibleMonths = 12
	if extra := len(labels) - visibleMonths; extra > 0 {
		for i := 0; i < extra; i++ {
			labels[i].text = ""
		}
	}
	return labels
}

// usageModelRest 返回「其他模型」个数与 token 合计。
func usageModelRest(snap usage.Snapshot) (count, tokens int) {
	if len(snap.Models) <= 6 {
		return 0, 0
	}
	for _, m := range snap.Models[6:] {
		tokens += m.Tokens
	}
	return len(snap.Models) - 6, tokens
}

// usageModelLabel 模型展示名；空 ID 回落到「未知模型」。
func usageModelLabel(id string) string {
	if strings.TrimSpace(id) == "" {
		return locales.SettingsUsageUnknownModel()
	}
	return id
}

// formatDurationMs 把毫秒格式化成「N 天 M 小时」这类紧凑中文。
//
// 只保留两级单位：摘要条一列只有约 130px 宽，「4 天 21 小时 56 分钟」
// 在最小窗口下会被截断；分钟级精度对「最长聊天时长」这个指标没有意义。
func formatDurationMs(ms int64) string {
	if ms <= 0 {
		return locales.CommonMinutes(0)
	}
	minutes := ms / 60000
	days := minutes / (24 * 60)
	hours := (minutes % (24 * 60)) / 60
	rest := minutes % 60

	parts := make([]string, 0, 2)
	if days > 0 {
		parts = append(parts, locales.CommonDays(int(days)))
	}
	if hours > 0 {
		parts = append(parts, locales.CommonHours(int(hours)))
	}
	if len(parts) == 0 {
		parts = append(parts, locales.CommonMinutes(int(rest)))
	}
	return strings.Join(parts, " ")
}

// formatPercent 把 0..1 的比例格式化成百分比。
func formatPercent(v float64) string {
	if v <= 0 {
		return "0%"
	}
	if v >= 1 {
		return "100%"
	}
	if v < 0.01 {
		return "<1%"
	}
	return fmt.Sprintf("%d%%", int(v*100))
}
