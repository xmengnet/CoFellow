package types_test

import (
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{500 * time.Millisecond, "不到 1 秒"},
		{1 * time.Second, "1 秒"},
		{9 * time.Second, "9 秒"},
		{59 * time.Second, "59 秒"},
		{60 * time.Second, "1 分 0 秒"},
		{125 * time.Second, "2 分 5 秒"},
	}

	for _, tc := range cases {
		if got := types.FormatDuration(tc.d); got != tc.want {
			t.Errorf("FormatDuration(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestFormatTPS(t *testing.T) {
	if got := types.FormatTPS(0); got != "0.0 tok/s" {
		t.Errorf("got %q, want 0.0 tok/s", got)
	}
	if got := types.FormatTPS(42.54); got != "42.5 tok/s" {
		t.Errorf("got %q, want 42.5 tok/s", got)
	}
}

func TestComputeTurnMetrics(t *testing.T) {
	rec := types.TurnUsageRecord{
		TurnID:       "turn_1",
		DurationMs:   2500,
		InputTokens:  10000,
		OutputTokens: 200,
		CachedTokens: 8500,
		TotalTokens:  10200,
		ToolCalls:    4,
		ToolErrors:   1,
		Steps: []types.StepUsage{
			{DurationMs: 2000, OutputTokens: 200},
			{InputTokens: 5000, ContextTokens: 10000},
		},
		Tools: []types.ToolCallStat{
			{Name: "bash", DurationMs: 300, Failed: false},
			{Name: "bash", DurationMs: 200, Failed: true},
			{Name: "read", DurationMs: 100, Failed: false},
			{Name: "bash", DurationMs: 100, Failed: false},
		},
	}

	m := types.ComputeTurnMetrics(rec, 100000)

	// 1. 验证耗时
	if m.DurationMs != 2500 || m.DurationText != "2 秒" {
		t.Errorf("duration = %v (%s)", m.DurationMs, m.DurationText)
	}

	// 2. 验证缓存命中率: 8500 / 10000 = 85%
	if m.CacheRate < 0.849 || m.CacheRate > 0.851 {
		t.Errorf("cache rate = %f, want 0.85", m.CacheRate)
	}
	if m.CacheRateText != "85.0%" {
		t.Errorf("cache rate text = %s, want 85.0%%", m.CacheRateText)
	}

	// 3. 验证 TPS: 200 output tokens / 2.0s = 100 tok/s
	if m.TPS < 99.0 || m.TPS > 101.0 {
		t.Errorf("tps = %f, want 100.0", m.TPS)
	}
	if m.TPSText != "100.0 tok/s" {
		t.Errorf("tps text = %s, want 100.0 tok/s", m.TPSText)
	}

	// 4. 验证窗口占用：取最后一步 ContextTokens=10000 / 100000 = 10%，
	// 而不是整轮累加 InputTokens。
	if m.ContextRatio < 0.099 || m.ContextRatio > 0.101 {
		t.Errorf("context ratio = %f, want 0.10", m.ContextRatio)
	}
	if m.ContextText != "10.0%" {
		t.Errorf("context text = %s, want 10.0%%", m.ContextText)
	}

	// 5. 验证工具分布: bash(3次, 1次失败, 600ms, 占75%), read(1次, 0失败, 100ms, 占25%)
	if len(m.ToolStats) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(m.ToolStats))
	}
	bashStat := m.ToolStats[0]
	if bashStat.Name != "bash" || bashStat.Count != 3 || bashStat.Errors != 1 || bashStat.DurationMs != 600 {
		t.Errorf("bash stat unexpected: %+v", bashStat)
	}
	if bashStat.CountRatio != 0.75 {
		t.Errorf("bash count ratio = %f, want 0.75", bashStat.CountRatio)
	}

	readStat := m.ToolStats[1]
	if readStat.Name != "read" || readStat.Count != 1 || readStat.Errors != 0 || readStat.DurationMs != 100 {
		t.Errorf("read stat unexpected: %+v", readStat)
	}
	if readStat.CountRatio != 0.25 {
		t.Errorf("read count ratio = %f, want 0.25", readStat.CountRatio)
	}
}

// TestComputeTurnMetricsSuppressesCacheRateForEstimated 估算轮没有可信缓存字段，
// 不能显示成 0%；否则用户会把「供应商没返回 usage」误判为缓存失效。
func TestComputeTurnMetricsSuppressesCacheRateForEstimated(t *testing.T) {
	rec := types.TurnUsageRecord{
		InputTokens: 512839, TotalTokens: 512839, Estimated: true,
	}
	m := types.ComputeTurnMetrics(rec, 1048576)
	if m.CacheRateText != "" {
		t.Fatalf("estimated turn must not expose cache rate, got %q", m.CacheRateText)
	}
	if m.ContextRatio <= 0 {
		t.Fatalf("estimated turn should still expose context occupancy: %+v", m)
	}
}

// TestComputeTurnMetricsFirstTokenLatency 首字时间随轮次明细透出到呈现指标；
// 没有采集到（0 或旧记录缺字段）时不编造文案。
func TestComputeTurnMetricsFirstTokenLatency(t *testing.T) {
	m := types.ComputeTurnMetrics(types.TurnUsageRecord{DurationMs: 2000, TTFTMs: 1234}, 0)
	if m.TTFTMs != 1234 {
		t.Fatalf("ttft = %d, want 1234", m.TTFTMs)
	}
	if m.TTFTText != "1.2s" {
		t.Fatalf("ttft text = %q, want 1.2s", m.TTFTText)
	}

	old := types.ComputeTurnMetrics(types.TurnUsageRecord{DurationMs: 2000}, 0)
	if old.TTFTMs != 0 || old.TTFTText != "" {
		t.Fatalf("record without ttft must stay empty: %+v", old)
	}
}

func TestFormatTTFT(t *testing.T) {
	cases := []struct {
		ms   int64
		want string
	}{
		{0, ""},
		{420, "0.4s"},
		{1234, "1.2s"},
		{9500, "9.5s"},
		{13600, "14s"},
	}
	for _, tc := range cases {
		if got := types.FormatTTFT(tc.ms); got != tc.want {
			t.Errorf("FormatTTFT(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}
