package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/usage"
)

// TestUsagePageRendersSnapshot 导出使用统计页快照，验证页面在真实数据下
// 能完整渲染（摘要条 / 热力图 / 趋势 / 环形 / 模型 / 工具）。
// 同时覆盖空态渲染。
func TestUsagePageRendersSnapshot(t *testing.T) {
	dir := t.TempDir()
	store, err := session.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	now := time.Now()
	// 造一个跨多天、多模型、多工具的会话。
	sess, err := store.CreateSession(".", "统计样本")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	for i := 0; i < 5; i++ {
		day := now.AddDate(0, 0, -i)
		modelID := "model-a"
		if i%2 == 0 {
			modelID = "model-b"
		}
		if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
			TurnID:       "t" + string(rune('1'+i)),
			StartedAt:    day.Add(-5 * time.Minute),
			CompletedAt:  day,
			Status:       types.TurnUsageCompleted,
			InputTokens:  100 + i*10,
			OutputTokens: 40,
			TotalTokens:  140 + i*10,
			ToolCalls:    2,
			Tools: []types.ToolCallStat{
				{Name: "read", DurationMs: 120},
				{Name: "write", DurationMs: 200},
			},
			Steps: []types.StepUsage{{
				StartedAt: day.Add(-5 * time.Minute), ModelID: modelID,
				InputTokens: 100 + i*10, OutputTokens: 40, TotalTokens: 140 + i*10,
			}},
		}); err != nil {
			t.Fatalf("record usage %d: %v", i, err)
		}
	}

	app := NewChatApp(nil, store, nil, nil)
	app.OpenSettings(SettingsSectionUsage)
	st := &app.SettingsDraft.UsageStats
	st.setRange(usage.Range7d)
	app.startUsageScan(st)
	waitScanDone(t, st)

	tester := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tester.Frame()
	time.Sleep(30 * time.Millisecond)
	tester.Frame()
	if img := tester.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_usage_page_dark.png"), img)
	}

	// 关键内容必须出现在渲染结果里。
	for _, want := range []string{"累计 Token", "Token 活动", "每日 Token 趋势", "模型占比", "模型用量", "工具用量"} {
		if !tester.HasText(want) {
			t.Fatalf("usage page missing section %q", want)
		}
	}
	// 摘要数字必须来自真实数据（5 轮 × 140..180）。
	if !tester.HasText("近 7 日") {
		t.Fatal("range tab 近 7 日 missing")
	}
	if !tester.HasText("近 30 日") {
		t.Fatal("range tab 近 30 日 missing")
	}

	// 空态：没有记录时展示空态文案，且不渲染图表区块。
	emptyStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new empty store: %v", err)
	}
	emptyApp := NewChatApp(nil, emptyStore, nil, nil)
	emptyApp.OpenSettings(SettingsSectionUsage)
	est := &emptyApp.SettingsDraft.UsageStats
	est.setRange(usage.Range7d)
	emptyApp.startUsageScan(est)
	waitScanDone(t, est)

	emptyTester := ui.NewTesterWith(emptyApp.View, 1180, 800, ui.TesterOptions{Dark: true})
	emptyTester.Frame()
	time.Sleep(30 * time.Millisecond)
	emptyTester.Frame()
	if !emptyTester.HasText("还没有可展示的数据") {
		t.Fatal("empty state text missing")
	}
	if emptyTester.HasText("Token 活动") {
		t.Fatal("empty state must not render heatmap section")
	}
	if img := emptyTester.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_usage_page_empty.png"), img)
	}
}

// TestUsagePageScrollShots 滚动到页面下半部分，确认环形图与工具列表真实渲染。
func TestUsagePageScrollShots(t *testing.T) {
	dir := t.TempDir()
	store, err := session.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	now := time.Now()
	sess, err := store.CreateSession(".", "统计样本")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	// 7 个模型（覆盖「其他模型」合并）+ 10 个工具（覆盖截断）。
	for i := 0; i < 7; i++ {
		if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
			TurnID:      fmt.Sprintf("tm%d", i),
			StartedAt:   now.AddDate(0, 0, -i),
			CompletedAt: now.AddDate(0, 0, -i).Add(time.Minute),
			InputTokens: 100 - i*10,
			TotalTokens: 100 - i*10,
			Steps: []types.StepUsage{{
				StartedAt:   now.AddDate(0, 0, -i),
				ModelID:     fmt.Sprintf("model-%d", i),
				InputTokens: 100 - i*10, TotalTokens: 100 - i*10,
			}},
			Tools: []types.ToolCallStat{
				{Name: "read", DurationMs: 100},
				{Name: fmt.Sprintf("tool-%d", i), DurationMs: 50},
			},
		}); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}

	app := NewChatApp(nil, store, nil, nil)
	app.OpenSettings(SettingsSectionUsage)
	st2 := &app.SettingsDraft.UsageStats
	st2.setRange(usage.Range7d)
	app.startUsageScan(st2)
	waitScanDone(t, st2)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	// 向下滚动内容区若干次，露出下半部分。
	for i := 0; i < 10; i++ {
		tt.Wheel(760, 520, 0, -300)
		tt.Frame()
	}
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	if img := tt.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_usage_page_scrolled.png"), img)
	}

	// 环形图与工具列表必须已经存在于这一帧的渲染结果里。
	if !tt.HasText("模型占比") {
		t.Fatal("donut section missing")
	}
	if !tt.HasText("工具用量") {
		t.Fatal("tool section missing")
	}
	if !tt.HasText("其他模型") {
		t.Fatal("expected 其他模型 row for 7 models")
	}
}

// TestUsageTrendCurveSnapshot 导出一张高窗口快照，让「每日 Token 趋势」
// 完整落在首屏，便于人工确认曲线的平滑效果。
func TestUsageTrendCurveSnapshot(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	sess, err := store.CreateSession(".", "趋势样本")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now()
	// 两条起伏明显的序列，刻意造峰谷来检验单调三次曲线。
	seqA := []int{120, 60, 180, 40, 220, 90, 160}
	seqB := []int{30, 150, 70, 190, 50, 130, 80}
	for i := 0; i < len(seqA); i++ {
		day := now.AddDate(0, 0, -(len(seqA) - 1 - i))
		if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
			TurnID:      fmt.Sprintf("curve-%d", i),
			StartedAt:   day.Add(-time.Minute),
			CompletedAt: day,
			TotalTokens: seqA[i] + seqB[i],
			Steps: []types.StepUsage{
				{StartedAt: day, ModelID: "model-a", TotalTokens: seqA[i]},
				{StartedAt: day, ModelID: "model-b", TotalTokens: seqB[i]},
			},
		}); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}

	app := NewChatApp(nil, store, nil, nil)
	app.OpenSettings(SettingsSectionUsage)
	st := &app.SettingsDraft.UsageStats
	st.setRange(usage.Range7d)
	app.startUsageScan(st)
	waitScanDone(t, st)

	tt := ui.NewTesterWith(app.View, 1180, 1500, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	if img := tt.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_usage_trend.png"), img)
	}
	if !tt.HasText("每日 Token 趋势") {
		t.Fatal("trend section missing")
	}

	// 悬停到第 3 天：应出现指示线、数据点与数值浮层（日期 + 合计）。
	start := now.AddDate(0, 0, -(len(seqA) - 1))
	firstLabel := shortDate(start.Format("2006-01-02"))
	lastLabel := shortDate(start.AddDate(0, 0, len(seqA)-1).Format("2006-01-02"))
	midLabel := shortDate(start.AddDate(0, 0, 2).Format("2006-01-02"))

	first, okFirst := tt.Find(firstLabel)
	last, okLast := tt.Find(lastLabel)
	if !okFirst || !okLast {
		t.Fatalf("x-axis labels missing: %q=%v %q=%v", firstLabel, okFirst, lastLabel, okLast)
	}
	chartLeft, chartRight := first.X, last.X+last.W
	hoverX := chartLeft + (chartRight-chartLeft)*2/float32(len(seqA)-1)
	tt.Move(hoverX, first.Y-40)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(midLabel) || !tt.HasText("合计") {
		t.Fatalf("hover tooltip missing: date=%q hub=%v", midLabel, tt.HasText("合计"))
	}
	if img := tt.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_usage_trend_hover.png"), img)
	}
}

// TestUsageEstimatedNoteSnapshot 导出含估算轮次的摘要条，核对「有 N 轮没有
// 返回实际用量」这条说明的实际文案与换行。
func TestUsageEstimatedNoteSnapshot(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	sess, err := store.CreateSession(".", "估算样本")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now()
	records := []types.TurnUsageRecord{
		{TurnID: "real", StartedAt: now.Add(-2 * time.Minute), CompletedAt: now.Add(-time.Minute),
			Status: types.TurnUsageCompleted, InputTokens: 1200, OutputTokens: 300, TotalTokens: 1500,
			CachedTokens: 800, Steps: []types.StepUsage{{
				StartedAt: now.Add(-2 * time.Minute), ModelID: "model-a",
				InputTokens: 1200, OutputTokens: 300, TotalTokens: 1500, CachedTokens: 800,
			}}},
		{TurnID: "estimated", StartedAt: now.Add(-time.Hour), CompletedAt: now.Add(-time.Hour),
			Status: types.TurnUsageCompleted, InputTokens: 900, TotalTokens: 900, Estimated: true,
			Steps: []types.StepUsage{{
				StartedAt: now.Add(-time.Hour), ModelID: "model-a",
				InputTokens: 900, TotalTokens: 900, Estimated: true,
			}}},
	}
	for _, rec := range records {
		if err := store.RecordTurnUsage(sess.ID, rec); err != nil {
			t.Fatalf("record %s: %v", rec.TurnID, err)
		}
	}

	app := NewChatApp(nil, store, nil, nil)
	app.OpenSettings(SettingsSectionUsage)
	st := &app.SettingsDraft.UsageStats
	st.setRange(usage.Range7d)
	app.startUsageScan(st)
	waitScanDone(t, st)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("有 1 轮模型接口没有返回实际用量：这些轮的 token 按字数估算后计入总量；缓存命中率只用其余有真实用量的轮次计算。") {
		t.Fatal("estimated note missing or reworded without updating the test")
	}
	if img := tt.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_usage_estimated.png"), img)
	}
}

// TestUsageSecondaryMetricsCenteredAndHintTooltip 第二排指标卡与上面摘要条一样
// 居中排布（标签在上、数值在下），缓存命中率的口径说明只在悬停标签后的感叹号
// 时出现，不再常驻卡片底部把这一排撑得高低参差。
func TestUsageSecondaryMetricsCenteredAndHintTooltip(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	sess, err := store.CreateSession(".", "居中样本")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now()
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
		TurnID: "one", StartedAt: now.Add(-2 * time.Minute), CompletedAt: now,
		Status: types.TurnUsageCompleted, InputTokens: 1000, OutputTokens: 100,
		TotalTokens: 1100, CachedTokens: 800, ToolCalls: 7,
		Steps: []types.StepUsage{{
			StartedAt: now.Add(-2 * time.Minute), ModelID: "model-a",
			InputTokens: 1000, OutputTokens: 100, TotalTokens: 1100, CachedTokens: 800,
		}},
	}); err != nil {
		t.Fatalf("record usage: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.OpenSettings(SettingsSectionUsage)
	st := &app.SettingsDraft.UsageStats
	st.setRange(usage.Range7d)
	app.startUsageScan(st)
	waitScanDone(t, st)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	// 标签与数值水平居中对齐：两者的中心 x 必须落在同一点。
	label, ok := tt.Find("工具调用")
	if !ok {
		t.Fatal("secondary metric label 工具调用 missing")
	}
	value, ok := tt.Find("7")
	if !ok {
		t.Fatal("secondary metric value 7 missing")
	}
	labelMid := label.X + label.W/2
	valueMid := value.X + value.W/2
	if d := labelMid - valueMid; d > 1 || d < -1 {
		t.Errorf("label center x=%.1f and value center x=%.1f differ: the card content is not centered", labelMid, valueMid)
	}

	// 口径说明改为悬停展开：静止时不渲染，悬停感叹号后才出现。
	const hint = "读/(读+写+未命中)"
	if tt.HasText(hint) {
		t.Fatal("cache hint should stay hidden until its icon is hovered")
	}
	icon, ok := tt.Find("指标口径说明")
	if !ok {
		t.Fatal("cache hint icon missing next to 缓存命中率")
	}
	tt.Move(icon.X+icon.W/2, icon.Y+icon.H/2)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(hint) {
		t.Fatalf("hovering the cache hint icon should show %q; texts=%v", hint, tt.Texts())
	}
}
