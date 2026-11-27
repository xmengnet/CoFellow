package types

import (
	"fmt"
	"sort"
	"time"
)

// ToolMetricRow 单个工具调用的执行统计与画像。
type ToolMetricRow struct {
	Name       string  `json:"name"`       // 工具名称，如 "bash", "read"
	Count      int     `json:"count"`      // 调用次数
	Errors     int     `json:"errors"`     // 失败次数
	DurationMs int64   `json:"durationMs"` // 该工具累计耗时 (毫秒)
	CountRatio float64 `json:"countRatio"` // 占本轮工具总调用次数比例 (0.0 ~ 1.0)
	TimeRatio  float64 `json:"timeRatio"`  // 占本轮工具总耗时比例 (0.0 ~ 1.0)
}

// TurnMetrics 轮次运行质量、速度与消耗的面向呈现指标（由内核层统一计算，三端直接消费）。
type TurnMetrics struct {
	// 1. 真实工时与耗时
	DurationMs   int64  `json:"durationMs"`
	DurationText string `json:"durationText"` // "12 秒" 或 "1 分 12 秒"
	IsStreaming  bool   `json:"isStreaming"`

	// 2. 吞吐速率（TPS: Tokens Per Second）
	TPS     float64 `json:"tps"`     // OutputTokens / ModelDurationSec
	TPSText string  `json:"tpsText"` // "38.5 tok/s"

	// 2.1 首字时间（TTFT：本轮第一次模型请求 → 第一个正文/思考增量）
	TTFTMs   int64  `json:"ttftMs"`
	TTFTText string `json:"ttftText"` // "1.2s"；未采集到时为空

	// 3. 提示词缓存与 Token 消耗
	InputTokens   int     `json:"inputTokens"`
	OutputTokens  int     `json:"outputTokens"`
	CachedTokens  int     `json:"cachedTokens"`
	TotalTokens   int     `json:"totalTokens"`
	CacheRate     float64 `json:"cacheRate"`     // CachedTokens / TotalInputTokens (0.0 ~ 1.0)
	CacheRateText string  `json:"cacheRateText"` // "84.2%"
	// CacheWriteTokens 是写入缓存的输入（Anthropic cache_creation）。
	//
	// 必须单独暴露：命中率把「写入」计入分母却不计入分子，只看百分比
	// 无法判断「缓存到底在不在工作」——刚写完缓存的那一轮命中率天然很低，
	// 看「读:写」比值才知道缓存是否稳定复用（Claude Code 的 /usage 同样拆这两项）。
	CacheWriteTokens int `json:"cacheWriteTokens"`

	// 4. 工具调用统计与分布
	TotalToolCalls  int             `json:"totalToolCalls"`
	TotalToolErrors int             `json:"totalToolErrors"`
	ToolStats       []ToolMetricRow `json:"toolStats"` // 按调用频次与耗时降序

	// 5. 模型上下文窗口水位
	ContextTokens int     `json:"contextTokens"`
	ContextWindow int     `json:"contextWindow"` // 模型最大上下文窗口（如 128000, 200000, 1000000）
	ContextRatio  float64 `json:"contextRatio"`  // 占用比例 (0.0 ~ 1.0)
	ContextText   string  `json:"contextText"`   // "15.2%"
}

// FormatDuration 格式化工时耗时为可读文案（对齐原版规范）。
func FormatDuration(d time.Duration) string {
	if d < time.Second {
		return "不到 1 秒"
	}
	total := int(d.Seconds())
	if total < 60 {
		return fmt.Sprintf("%d 秒", total)
	}
	return fmt.Sprintf("%d 分 %d 秒", total/60, total%60)
}

// FormatTPS 格式化 TPS 吞吐速率。
func FormatTPS(tps float64) string {
	if tps <= 0 {
		return "0.0 tok/s"
	}
	return fmt.Sprintf("%.1f tok/s", tps)
}

// FormatTTFT 格式化首字时间。
// 十秒内保留一位小数（0.4s / 1.2s / 9.5s），再长按整秒显示（14s）。
// 未采集到（<=0）返回空串，由调用方隐藏该字段，避免显示成 0s 误导用户。
func FormatTTFT(ms int64) string {
	if ms <= 0 {
		return ""
	}
	d := time.Duration(ms) * time.Millisecond
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%.0fs", d.Seconds())
}

// FormatPercent 格式化百分比（保留一位小数）。
func FormatPercent(ratio float64) string {
	if ratio <= 0 {
		return "0%"
	}
	if ratio >= 1.0 {
		return "100%"
	}
	return fmt.Sprintf("%.1f%%", ratio*100)
}

// ComputeTurnMetrics 从底层已结算的 TurnUsageRecord 计算面向呈现的标准化指标。
func ComputeTurnMetrics(r TurnUsageRecord, maxContextWindow int) TurnMetrics {
	dur := time.Duration(r.DurationMs) * time.Millisecond
	// 上下文水位优先取记录级 ContextTokens；旧记录没有时取最后一步输入，
	// 绝不能回落到整轮 InputTokens（那是多次请求的累加）。
	contextTokens := r.ContextTokens
	if contextTokens <= 0 && len(r.Steps) > 0 {
		contextTokens = r.Steps[len(r.Steps)-1].ContextTokens
		if contextTokens <= 0 {
			contextTokens = r.Steps[len(r.Steps)-1].InputTokens
		}
	}
	if contextTokens <= 0 {
		contextTokens = r.InputTokens
	}

	m := TurnMetrics{
		DurationMs:   r.DurationMs,
		DurationText: FormatDuration(dur),
		TTFTMs:       r.TTFTMs,
		TTFTText:     FormatTTFT(r.TTFTMs),
		// 轮尾展示的「输入」是最后一次请求的上下文占用，而不是整轮各步累加。
		InputTokens:      contextTokens,
		OutputTokens:     r.OutputTokens,
		CachedTokens:     r.CachedTokens,
		CacheWriteTokens: r.CacheWriteTokens,
		TotalTokens:      r.TotalTokens,
		TotalToolCalls:   r.ToolCalls,
		TotalToolErrors:  r.ToolErrors,
		ContextTokens:    contextTokens,
		ContextWindow:    maxContextWindow,
	}

	// 1. 缓存命中百分比
	// 估算轮没有供应商返回的 cache 字段，不能把它展示成真实的 0% 命中。
	if r.Estimated {
		m.CacheRateText = ""
	} else if r.InputTokens > 0 && r.CachedTokens > 0 {
		rate := float64(r.CachedTokens) / float64(r.InputTokens)
		if rate > 1.0 {
			rate = 1.0
		}
		m.CacheRate = rate
		m.CacheRateText = FormatPercent(rate)
	} else {
		m.CacheRateText = "0%"
	}

	// 2. TPS 计算：优先累加模型步骤耗时；若未细分则用 (总耗时 - 工具耗时)
	var modelDurationMs int64
	for _, s := range r.Steps {
		modelDurationMs += s.DurationMs
	}
	var totalToolDurationMs int64
	for _, t := range r.Tools {
		totalToolDurationMs += t.DurationMs
	}

	if modelDurationMs <= 0 && r.DurationMs > 0 {
		modelDurationMs = r.DurationMs - totalToolDurationMs
		if modelDurationMs <= 0 {
			modelDurationMs = r.DurationMs
		}
	}

	if modelDurationMs > 50 && r.OutputTokens > 0 {
		sec := float64(modelDurationMs) / 1000.0
		m.TPS = float64(r.OutputTokens) / sec
		m.TPSText = FormatTPS(m.TPS)
	} else {
		m.TPSText = "0.0 tok/s"
	}

	// 3. 上下文窗口占用率
	if maxContextWindow > 0 && m.ContextTokens > 0 {
		m.ContextRatio = float64(m.ContextTokens) / float64(maxContextWindow)
		if m.ContextRatio > 1.0 {
			m.ContextRatio = 1.0
		}
		m.ContextText = FormatPercent(m.ContextRatio)
	}

	// 4. 工具分布与耗时画像
	if len(r.Tools) > 0 {
		toolMap := make(map[string]*ToolMetricRow)
		var toolNames []string
		for _, t := range r.Tools {
			row, exists := toolMap[t.Name]
			if !exists {
				row = &ToolMetricRow{Name: t.Name}
				toolMap[t.Name] = row
				toolNames = append(toolNames, t.Name)
			}
			row.Count++
			if t.Failed {
				row.Errors++
			}
			row.DurationMs += t.DurationMs
		}

		totalCalls := len(r.Tools)
		stats := make([]ToolMetricRow, 0, len(toolMap))
		for _, name := range toolNames {
			row := toolMap[name]
			if totalCalls > 0 {
				row.CountRatio = float64(row.Count) / float64(totalCalls)
			}
			if totalToolDurationMs > 0 {
				row.TimeRatio = float64(row.DurationMs) / float64(totalToolDurationMs)
			}
			stats = append(stats, *row)
		}

		// 按调用次数降序排列，次数相同按耗时降序
		sort.Slice(stats, func(i, j int) bool {
			if stats[i].Count != stats[j].Count {
				return stats[i].Count > stats[j].Count
			}
			return stats[i].DurationMs > stats[j].DurationMs
		})
		m.ToolStats = stats
	}

	return m
}
