package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// useTempAppHome 把 AppHome 指向临时目录，避免测试碰到真实 ~/.cofellow。
func useTempAppHome(t *testing.T) string {
	t.Helper()
	prev := AppHome()
	dir := t.TempDir()
	SetCustomAppHome(dir)
	t.Cleanup(func() { SetCustomAppHome(prev) })
	return dir
}

// writeConfigFile 直接写 config.json（模拟外部工具改写）。
func writeConfigFile(t *testing.T, dir, model string) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID: "watch", Name: "Watch", Protocol: "openai",
		BaseURL: "https://example.invalid/v1", APIKey: "k1",
		Models: []ModelSpec{{ID: model, ContextWindow: 64000}},
	}}
	cfg.Selection = Selection{ProviderID: "watch", ModelID: model}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
}

// TestWatcherFiresOnExternalChange 外部改写配置文件后必须触发一次回调。
func TestWatcherFiresOnExternalChange(t *testing.T) {
	dir := useTempAppHome(t)
	writeConfigFile(t, dir, "model-a")

	w := NewConfigWatcher(20 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var seen []string
	go w.Run(ctx, func(cfg *AppConfig) {
		mu.Lock()
		seen = append(seen, cfg.Model.ModelName)
		mu.Unlock()
	})

	// 等基线对齐（Run 启动时会读一次磁盘）。
	time.Sleep(80 * time.Millisecond)

	writeConfigFile(t, dir, "model-b")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := len(seen)
		mu.Unlock()
		if got > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("expected exactly 1 change callback, got %d (%v)", len(seen), seen)
	}
	if seen[0] != "model-b" {
		t.Fatalf("callback model = %q, want model-b", seen[0])
	}
}

// TestWatcherIgnoresMarkApplied 进程内写盘后调用 MarkApplied，监听器不得再回调。
// 这是「设置页保存 → Runtime 自己已热更新 → 监听器不应重复重建」的回归。
func TestWatcherIgnoresMarkApplied(t *testing.T) {
	dir := useTempAppHome(t)
	writeConfigFile(t, dir, "model-a")

	sawSelf := make(chan struct{}, 1)
	release := make(chan struct{})
	w := NewConfigWatcher(20 * time.Millisecond)
	w.readFile = func(path string) ([]byte, error) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), "model-self") {
			// 轮询已经读到自写内容：卡住它，等测试完成 MarkApplied。
			// 这样「写盘 → 轮询读到 → 标记已应用」与 20ms 周期无关，
			// 断言的是抑制语义而不是抢跑时机。
			select {
			case sawSelf <- struct{}{}:
			default:
			}
			<-release
		}
		return data, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	calls := 0
	go w.Run(ctx, func(cfg *AppConfig) {
		mu.Lock()
		calls++
		mu.Unlock()
	})
	time.Sleep(80 * time.Millisecond)

	// 模拟进程内热更新：先写盘，再把这份配置标记为「已应用」。
	// 生产路径就是这个顺序（markConfigApplied 在落盘之后），这里用
	// readFile 闸门保证标记发生在轮询判定回调之前。
	writeConfigFile(t, dir, "model-self")
	select {
	case <-sawSelf:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher never observed the self-written config")
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	w.MarkApplied(cfg)
	close(release)

	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls != 0 {
		t.Fatalf("MarkApplied must suppress the self-write callback, got %d calls", calls)
	}
}

// TestWatcherSkipsIrrelevantChanges 只改外观等无关字段时不应触发回调，
// 否则「改个主题」都会重建模型客户端。
func TestWatcherSkipsIrrelevantChanges(t *testing.T) {
	dir := useTempAppHome(t)
	writeConfigFile(t, dir, "model-a")

	w := NewConfigWatcher(20 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	calls := 0
	go w.Run(ctx, func(cfg *AppConfig) {
		mu.Lock()
		calls++
		mu.Unlock()
	})
	time.Sleep(80 * time.Millisecond)

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.Appearance.ChatFontSize = 18 // 与运行时无关
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls != 0 {
		t.Fatalf("appearance-only change must not trigger reload, got %d calls", calls)
	}
}

// TestWatcherIgnoresHalfWrittenConfig 写入半截 JSON 时不得触发回调，
// 且下一次完整写入仍能正常触发（不能因为一次解析失败就永久卡住）。
func TestWatcherIgnoresHalfWrittenConfig(t *testing.T) {
	dir := useTempAppHome(t)
	writeConfigFile(t, dir, "model-a")

	w := NewConfigWatcher(20 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var seen []string
	go w.Run(ctx, func(cfg *AppConfig) {
		mu.Lock()
		seen = append(seen, cfg.Model.ModelName)
		mu.Unlock()
	})
	time.Sleep(80 * time.Millisecond)

	// 半截内容：解析必然失败。
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"providers":[{"id":"x"`), 0o600); err != nil {
		t.Fatalf("write partial: %v", err)
	}
	time.Sleep(120 * time.Millisecond)

	mu.Lock()
	if len(seen) != 0 {
		mu.Unlock()
		t.Fatalf("half-written config must not fire callback, got %v", seen)
	}
	mu.Unlock()

	// 补全后再写一次：必须能恢复。
	writeConfigFile(t, dir, "model-c")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := len(seen)
		mu.Unlock()
		if got > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != "model-c" {
		t.Fatalf("expected single model-c callback after recovery, got %v", seen)
	}
}

// TestIntentSourceIncludesMCPServers MCP 配置必须计入「运行时意图」：
// 否则外部改写 config.json 的 mcpServers 时监听器不会触发 ApplyConfig，
// 表现为改完配置必须重启（2026-11-29 修复的正是这条）。
func TestIntentSourceIncludesMCPServers(t *testing.T) {
	cfg := DefaultConfig()
	base := intentHash(cfg)

	cfg.MCPServers = map[string]MCPServerConfig{
		"demo": {
			Type:    "http",
			URL:     "https://example.invalid/mcp",
			Headers: map[string]string{"Authorization": "Bearer one"},
		},
	}
	added := intentHash(cfg)
	if base == added {
		t.Fatal("adding an MCP server must change the intent hash")
	}

	cfg.MCPServers["demo"] = MCPServerConfig{
		Type:    "http",
		URL:     "https://example.invalid/mcp",
		Headers: map[string]string{"Authorization": "Bearer two"},
	}
	changedHeader := intentHash(cfg)
	if added == changedHeader {
		t.Fatal("changing an MCP credential must change the intent hash")
	}
}

// TestWatcherSkipsReadWhenStatUnchanged 确认文件没变时不再每 800ms 整份读盘。
//
// 背景：config.json 约 83KB，旧实现每次轮询都 os.ReadFile，pprof 实测
// 120s 分配约 15MB；改成 stat 先行后常态路径只读一次。
func TestWatcherSkipsReadWhenStatUnchanged(t *testing.T) {
	dir := useTempAppHome(t)
	writeConfigFile(t, dir, "model-a")

	w := NewConfigWatcher(50 * time.Millisecond)
	var reads int32
	w.readFile = func(path string) ([]byte, error) {
		atomic.AddInt32(&reads, 1)
		return os.ReadFile(path)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx, func(*AppConfig) {})

	// 等基线读 + 几轮 stat 检查；50ms × 2 轮，离 fullCheckEvery=10 还很远。
	time.Sleep(120 * time.Millisecond)
	cancel()

	if got := atomic.LoadInt32(&reads); got != 1 {
		t.Fatalf("readFile calls = %d, want 1 (only the baseline read)", got)
	}
}
