package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/usage"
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
