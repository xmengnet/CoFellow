package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/usage"
)

// TestUsagePageLoadingShowsSkeleton 首次扫描未完成时渲染骨架屏，而不是一行
// 「读取中」下面大片空白。
//
// 用 beginScan 把状态标成「扫描中」但不真正起协程：Loaded 保持 false，
// 渲染走骨架分支，且 ensureUsageStats 不会另起一次扫描。
func TestUsagePageLoadingShowsSkeleton(t *testing.T) {
	dir := t.TempDir()
	store, err := session.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.OpenSettings(SettingsSectionUsage)
	st := &app.SettingsDraft.UsageStats
	st.setRange(usage.Range7d)
	st.beginScan(usage.Range7d) // 标记扫描中，Loaded 仍为 false

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	// 已加载内容不应出现。
	for _, absent := range []string{"累计 Token", "Token 活动", "每日 Token 趋势"} {
		if tt.HasText(absent) {
			t.Errorf("loading state should not render loaded section %q", absent)
		}
	}
	// 旧的占位文案已移除。
	if tt.HasText("读取中") {
		t.Errorf("loading state should not show the old placeholder text")
	}
	// 骨架屏会铺出大量占位块：内容区应有明显非背景像素，而不是一片空白。
	img := tt.Image()
	if img == nil {
		t.Fatalf("loading state rendered no image")
	}
	if distinct := countDistinctColors(img); distinct < 8 {
		t.Errorf("skeleton should paint several tones, got %d distinct colors", distinct)
	}
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_usage_skeleton_dark.png"), img)
}

// countDistinctColors 统计图像里出现的不同颜色数，用来粗判「页面不是一片空白」。
func countDistinctColors(img image.Image) int {
	b := img.Bounds()
	seen := make(map[uint32]struct{}, 64)
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			r, g, bl, a := img.At(x, y).RGBA()
			seen[uint32(r>>8)<<24|uint32(g>>8)<<16|uint32(bl>>8)<<8|uint32(a>>8)] = struct{}{}
		}
	}
	return len(seen)
}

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
	st.setRange(usage.Range7d)
	app.startUsageScan(st)
	waitScanDone(t, st)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	snap := app.SettingsDraft.UsageStats.view().Snapshot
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
	if got := app.SettingsDraft.UsageStats.view().Snapshot.Summary.TotalTurns; got != 1 {
		t.Fatalf("render re-scanned disk: turns = %d, want cached 1", got)
	}

	// 显式失效（对应点刷新 / 轮次结束 / 删除会话）后才重算。
	// 失效只置 loaded=false，真正重算发生在下一次渲染进入页面时。
	app.invalidateUsageStats()
	tt.Frame()
	if st := &app.SettingsDraft.UsageStats; st.view().Scanning {
		waitScanDone(t, st)
	}
	tt.Frame()
	if got := app.SettingsDraft.UsageStats.view().Snapshot.Summary.TotalTurns; got != 2 {
		t.Fatalf("after invalidation turns = %d, want 2", got)
	}
}

// waitUsageLoaded 等待后台扫描完成（扫描在 goroutine 里跑，测试需轮询）。
func waitUsageLoaded(t *testing.T, app *ChatApp) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v := app.SettingsDraft.UsageStats.view()
		if v.Loaded && !v.Scanning {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("usage stats scan did not finish within 5s")
}

// TestUsageScanErrorKeepsSnapshotUnloaded 扫描失败时不置 loaded：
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
	st := &usageStatsState{}
	st.setRange(usage.Range7d)
	app.startUsageScan(st)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && st.view().Scanning {
		time.Sleep(5 * time.Millisecond)
	}
	v := st.view()
	if v.ScanErr == "" {
		t.Fatal("expected scan error for missing directory")
	}
	if v.Loaded {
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
	st := &usageStatsState{}
	st.setRange(usage.Range7d)
	app.startUsageScan(st)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && st.view().Scanning {
		time.Sleep(5 * time.Millisecond)
	}
	v := st.view()
	if !v.Loaded || v.ScanErr != "" {
		t.Fatalf("corrupt session should not fail scan: loaded=%v err=%q", v.Loaded, v.ScanErr)
	}
	if v.Snapshot.Summary.TotalTokens != 15 {
		t.Fatalf("total = %d, want 15 from healthy session", v.Snapshot.Summary.TotalTokens)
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
	st.setRange(usage.Range7d)
	app.startUsageScan(st)
	waitScanDone(t, st)
	if got := st.view().Snapshot.Summary.TotalTokens; got != 0 {
		t.Fatalf("7d should exclude 20-day-old turn, got %d", got)
	}

	// 切到 30d：快照必须包含那轮。
	st.setRange(usage.Range30d)
	app.invalidateUsageStats()
	app.startUsageScan(st)
	waitScanDone(t, st)
	v := st.view()
	if v.Snapshot.Summary.TotalTokens != 500 {
		t.Fatalf("30d total = %d, want 500", v.Snapshot.Summary.TotalTokens)
	}
	if v.Snapshot.Range != usage.Range30d {
		t.Fatalf("snapshot range = %q, want 30d", v.Snapshot.Range)
	}
}

// waitScanDone 等待扫描状态归位。
func waitScanDone(t *testing.T, st *usageStatsState) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !st.view().Scanning {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("scan did not finish within 5s")
}

// TestUsageStatsStateConcurrentAccessIsRaceFree 并发读写必须安全。
//
// 回归背景：usageStatsState 被三方访问——渲染路径（UI 线程）、后台扫描协程、
// 轮次收尾回调。Dispatcher 为 nil 时（无窗口模式、单测）扫描协程会直接改状态，
// 与渲染读取并发。改造前字段是裸的，`go test -race` 稳定报 DATA RACE。
//
// 本用例用 -race 跑时才有意义：无锁实现会在此被检测出来。
func TestUsageStatsStateConcurrentAccessIsRaceFree(t *testing.T) {
	st := &usageStatsState{}

	// 写方：模拟扫描协程反复回写 + 失效。
	go func() {
		for i := 0; i < 200; i++ {
			st.beginScan(usage.Range7d)
			st.finishScan(usage.Range7d, usage.Snapshot{HasData: true}, nil)
			st.invalidate()
		}
	}()
	// 写方：模拟用户切范围。
	go func() {
		for i := 0; i < 200; i++ {
			if i%2 == 0 {
				st.setRange(usage.Range30d)
			} else {
				st.setRange(usage.Range7d)
			}
		}
	}()
	// 读方：模拟渲染路径每帧取快照。
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			v := st.view()
			_ = v.Loaded
			_ = v.Scanning
			_ = v.ScanErr
			_ = v.Snapshot
			_ = v.Range
		}
	}()
	<-done
}

// TestUsageStatsBeginScanIsExclusive 同一时刻只允许一个扫描在跑：
// 重复进入统计页不能叠加协程重复读盘。
func TestUsageStatsBeginScanIsExclusive(t *testing.T) {
	st := &usageStatsState{}
	if _, ok := st.beginScan(usage.Range7d); !ok {
		t.Fatal("first beginScan should take over")
	}
	if _, ok := st.beginScan(usage.Range7d); ok {
		t.Fatal("second beginScan must be rejected while a scan is running")
	}
	st.finishScan(usage.Range7d, usage.Snapshot{HasData: true}, nil)
	if _, ok := st.beginScan(usage.Range7d); !ok {
		t.Fatal("after finishing, beginScan should take over again")
	}
}

// TestUsageStatsFinishScanDropsStaleRange 扫描期间用户切了范围时，
// 旧范围的结果必须丢弃，不能被当成新范围的快照。
func TestUsageStatsFinishScanDropsStaleRange(t *testing.T) {
	st := &usageStatsState{}
	rangeAtStart, _ := st.beginScan(usage.Range7d)

	// 用户切到 30d。
	st.setRange(usage.Range30d)
	st.finishScan(rangeAtStart, usage.Snapshot{HasData: true, Summary: usage.Summary{TotalTokens: 999}}, nil)

	v := st.view()
	if v.Loaded {
		t.Fatal("stale-range result must not mark the snapshot loaded")
	}
	if v.Snapshot.Summary.TotalTokens != 0 {
		t.Fatal("stale-range result must not overwrite the snapshot")
	}
	if v.Scanning {
		t.Fatal("scanning flag must be cleared even when the result is dropped")
	}
}

// TestFormatTokens_Units 统计页的 token 单位换算：万级用「万」、亿级用「亿」。
//
// 缺陷背景：旧实现只换算到「万」，累计用量到十亿量级时摘要条会显示
// 「112475.3万」——既长又难读，还会把卡片撑到溢出。
func TestFormatTokens_Units(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "0"},
		{-1, "0"},
		{9999, "9999"},
		{10_000, "1.0 万"},
		{12_345, "1.2 万"},
		{1_124_753, "112.5 万"},
		// 9995 万起进位到亿，避免出现「10000.0 万」。
		{99_949_999, "9995.0 万"},
		{99_950_000, "1.0 亿"},
		{1_124_753_000, "11.2 亿"},
	}
	for _, tc := range cases {
		if got := formatTokens(tc.in); got != tc.want {
			t.Errorf("formatTokens(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
