package ui

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/usage"
)

// TestSettingsUsageSnapshotDoesNotRescanOnRender 使用统计页的快照只在
// 首次进入 / 显式失效时重算，普通渲染帧不得再读盘。
//
// 缺陷背景：旧实现 renderSettingsUsage 每帧 ListSessions + 逐会话 LoadSession
// 数消息，紧接着 sessionUsageTotals 又重复同一整套扫描 —— 每帧两次全量读盘，
// 会话一多设置页明显掉帧。现在渲染只读 SettingsDraft.UsageStats.Snapshot。
//
// 验证是黑盒的：首帧后往磁盘新增一条带用量的会话，再渲染多帧，
// 快照数字必须保持不变（说明没有重扫）；显式失效后才反映新增数据。
func TestSettingsUsageSnapshotDoesNotRescanOnRender(t *testing.T) {
	dir := t.TempDir()
	store, err := session.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	// 一个带一轮用量的会话。
	sess, err := store.CreateSession(".", "带用量")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now()
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
		TurnID:       "t1",
		StartedAt:    now.Add(-time.Minute),
		CompletedAt:  now,
		Status:       types.TurnUsageCompleted,
		InputTokens:  100,
		OutputTokens: 60,
		TotalTokens:  160,
		Steps: []types.StepUsage{{
			StartedAt: now.Add(-time.Minute), ModelID: "model-a",
			InputTokens: 100, OutputTokens: 60, TotalTokens: 160,
		}},
	}); err != nil {
		t.Fatalf("record usage: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.OpenSettings(SettingsSectionUsage)
	// OpenSettings 会重建 SettingsDraft，所以必须在它之后取 st 并触发扫描。
	st := &app.SettingsDraft.UsageStats
	st.Range = usage.Range7d
	app.startUsageScan(st)
	waitScanDone(t, st)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	snap := app.SettingsDraft.UsageStats.Snapshot
	if snap.Summary.TotalTokens != 160 {
		t.Fatalf("total tokens = %d, want 160", snap.Summary.TotalTokens)
	}
	if snap.Summary.TotalTurns != 1 || snap.Summary.TotalSessions != 1 {
		t.Fatalf("turns/sessions = %d/%d, want 1/1", snap.Summary.TotalTurns, snap.Summary.TotalSessions)
	}

	// 首帧后再记录一轮：若渲染会重扫，turns 会变成 2。
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
		TurnID:      "t2",
		StartedAt:   now,
		CompletedAt: now.Add(time.Minute),
		TotalTokens: 40,
		InputTokens: 40,
	}); err != nil {
		t.Fatalf("record second usage: %v", err)
	}
	for frame := 0; frame < 3; frame++ {
		tt.Frame()
	}
	if got := app.SettingsDraft.UsageStats.Snapshot.Summary.TotalTurns; got != 1 {
		t.Fatalf("render re-scanned disk: turns = %d, want cached 1", got)
	}

	// 显式失效（对应点刷新 / 轮次结束 / 删除会话）后才重算。
	// 失效只置 Loaded=false，真正重算发生在下一次渲染进入页面时。
	app.invalidateUsageStats()
	tt.Frame()
	if st := &app.SettingsDraft.UsageStats; st.Scanning {
		waitScanDone(t, st)
	}
	tt.Frame()
	if got := app.SettingsDraft.UsageStats.Snapshot.Summary.TotalTurns; got != 2 {
		t.Fatalf("after invalidation turns = %d, want 2", got)
	}
}

// waitUsageLoaded 等待后台扫描完成（扫描在 goroutine 里跑，测试需轮询）。
func waitUsageLoaded(t *testing.T, app *ChatApp) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		st := &app.SettingsDraft.UsageStats
		loaded, scanning := st.Loaded, st.Scanning
		app.mu.Unlock()
		if loaded && !scanning {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("usage stats scan did not finish within 5s")
}

// TestUsageScanErrorKeepsSnapshotUnloaded 扫描失败时不置 Loaded：
// 否则空结果会被当成「已加载」缓存住，用户再也看不到真实数字。
func TestUsageScanErrorKeepsSnapshotUnloaded(t *testing.T) {
	dir := t.TempDir()
	store, err := session.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	// 把会话目录删掉，让 ListSessions 读盘失败。
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove sessions dir: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	st := &usageStatsState{Range: usage.Range7d}
	app.startUsageScan(st)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && st.Scanning {
		time.Sleep(5 * time.Millisecond)
	}
	if st.ScanErr == "" {
		t.Fatal("expected scan error for missing directory")
	}
	if st.Loaded {
		t.Fatal("scan failure must not mark snapshot loaded")
	}
}

// TestUsageScanSkipsCorruptSession 单个会话 JSON 损坏时跳过，
// 其余会话照常统计，不让整页失败。
func TestUsageScanSkipsCorruptSession(t *testing.T) {
	dir := t.TempDir()
	store, err := session.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	sess, err := store.CreateSession(".", "正常会话")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now()
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
		TurnID:      "t1",
		StartedAt:   now.Add(-time.Minute),
		CompletedAt: now,
		TotalTokens: 15,
		InputTokens: 15,
	}); err != nil {
		t.Fatalf("record usage: %v", err)
	}
	// 写一个无法解析的同后缀文件。
	if err := os.WriteFile(dir+"/sess_corrupt.json", []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write corrupt session: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	st := &usageStatsState{Range: usage.Range7d}
	app.startUsageScan(st)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && st.Scanning {
		time.Sleep(5 * time.Millisecond)
	}
	if !st.Loaded || st.ScanErr != "" {
		t.Fatalf("corrupt session should not fail scan: loaded=%v err=%q", st.Loaded, st.ScanErr)
	}
	if st.Snapshot.Summary.TotalTokens != 15 {
		t.Fatalf("total = %d, want 15 from healthy session", st.Snapshot.Summary.TotalTokens)
	}
}

// TestUsageRangeSwitchRecomputes 切范围会重算快照，且快照 Range 跟随。
func TestUsageRangeSwitchRecomputes(t *testing.T) {
	dir := t.TempDir()
	store, err := session.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	sess, err := store.CreateSession(".", "范围")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now()
	// 20 天前的一轮：7d 不含、30d 含。
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{
		TurnID:      "old",
		StartedAt:   now.AddDate(0, 0, -20),
		CompletedAt: now.AddDate(0, 0, -20).Add(time.Minute),
		TotalTokens: 500,
		InputTokens: 500,
	}); err != nil {
		t.Fatalf("record usage: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	st := &app.SettingsDraft.UsageStats
	st.Range = usage.Range7d
	app.startUsageScan(st)
	waitScanDone(t, st)
	if st.Snapshot.Summary.TotalTokens != 0 {
		t.Fatalf("7d should exclude 20-day-old turn, got %d", st.Snapshot.Summary.TotalTokens)
	}

	// 切到 30d：快照必须包含那轮。
	st.Range = usage.Range30d
	app.invalidateUsageStats()
	app.startUsageScan(st)
	waitScanDone(t, st)
	if st.Snapshot.Summary.TotalTokens != 500 {
		t.Fatalf("30d total = %d, want 500", st.Snapshot.Summary.TotalTokens)
	}
	if st.Snapshot.Range != usage.Range30d {
		t.Fatalf("snapshot range = %q, want 30d", st.Snapshot.Range)
	}
}

// waitScanDone 等待 st.Scanning 归位。
func waitScanDone(t *testing.T, st *usageStatsState) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !st.Scanning {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("scan did not finish within 5s")
}
