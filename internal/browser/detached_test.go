package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// 会话文件必须能保存、读取、列出、删除。
func TestDetachedSessionFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	config.SetCustomAppHome(dir)
	defer config.ResetAppHome()

	s := &DetachedSession{
		Name:     "work",
		Endpoint: "ws://127.0.0.1:9222/devtools/browser/abc",
		PID:      12345,
		URL:      "https://example.com",
		LastUsed: time.Now().Truncate(time.Second),
		Muted:    true,
	}
	if err := SaveSession(s); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	got, err := LoadSession("work")
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if got.Endpoint != s.Endpoint || got.PID != s.PID || got.URL != s.URL || !got.Muted {
		t.Fatalf("round trip 不一致：%+v", got)
	}

	list, err := ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(list) != 1 || list[0].Name != "work" {
		t.Fatalf("ListSessions = %+v", list)
	}

	if err := RemoveSession("work"); err != nil {
		t.Fatalf("RemoveSession: %v", err)
	}
	if _, err := LoadSession("work"); err == nil {
		t.Fatal("删除后 LoadSession 必须报错")
	}
}

// 会话文件必须落在 browser-sessions 目录下，且名字被 sanitize。
func TestDetachedSessionPath(t *testing.T) {
	dir := t.TempDir()
	config.SetCustomAppHome(dir)
	defer config.ResetAppHome()

	path := sessionFile("../evil")
	want := filepath.Join(dir, "browser-sessions", "evil.json")
	if path != want {
		t.Fatalf("sessionFile = %q, want %q", path, want)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("保存前目录不应存在：%v", err)
	}
}

// DevToolsActivePort 解析：第一行端口、第二行 websocket path。
func TestWaitForDevToolsEndpoint(t *testing.T) {
	dir := t.TempDir()
	portFile := filepath.Join(dir, "DevToolsActivePort")
	if err := os.WriteFile(portFile, []byte("9222\n/devtools/browser/abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := waitForDevToolsEndpoint(portFile, time.Second)
	if err != nil {
		t.Fatalf("waitForDevToolsEndpoint: %v", err)
	}
	want := "ws://127.0.0.1:9222/devtools/browser/abc"
	if got != want {
		t.Fatalf("endpoint = %q, want %q", got, want)
	}
}

// 文件缺失时必须超时报错，而不是永久等待。
func TestWaitForDevToolsEndpointTimeout(t *testing.T) {
	dir := t.TempDir()
	if _, err := waitForDevToolsEndpoint(filepath.Join(dir, "missing"), 50*time.Millisecond); err == nil {
		t.Fatal("缺失文件必须超时报错")
	}
}

// LaunchDetached → ConnectDetached → Open → Snapshot → CloseDetached 的端到端冒烟测试。
// 没有可用浏览器时跳过，避免 CI/无桌面环境失败。
func TestDetachedSession_EndToEnd(t *testing.T) {
	if _, err := FindExecutable(""); err != nil {
		t.Skip("no Chromium-family browser installed")
	}
	dir := t.TempDir()
	config.SetCustomAppHome(dir)
	defer config.ResetAppHome()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Detached Test</title></head><body><button>Go</button></body></html>`))
	}))
	defer server.Close()

	s, err := LaunchDetached(LaunchOptions{SessionName: "e2e", MuteAudio: true})
	if err != nil {
		t.Fatalf("LaunchDetached: %v", err)
	}
	defer CloseDetached(s)
	if s.Endpoint == "" || s.PID <= 0 {
		t.Fatalf("会话信息不完整：%+v", s)
	}

	session := ConnectDetached(s)
	defer session.Close()
	out, err := session.Open(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !strings.Contains(out, "Detached Test") || !strings.Contains(out, "Go") {
		t.Fatalf("snapshot 缺少页面内容：\n%s", out)
	}
	if session.TargetID() == "" {
		t.Fatal("Open 后必须记录 target ID")
	}

	// 模拟 CLI 后续命令：用保存的 target ID 接回同一 tab。
	s.TargetID = session.TargetID()
	session.Close()
	session2 := ConnectDetached(s)
	defer session2.Close()
	out2, err := session2.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot after reconnect: %v", err)
	}
	if !strings.Contains(out2, "Detached Test") {
		t.Fatalf("重连后 snapshot 丢失页面：\n%s", out2)
	}
}

// Watchdog 必须在空闲超时后关闭会话并删除会话文件。
func TestWatchdog_ClosesIdleSession(t *testing.T) {
	dir := t.TempDir()
	config.SetCustomAppHome(dir)
	defer config.ResetAppHome()

	s := &DetachedSession{
		Name:     "idle",
		Endpoint: "ws://127.0.0.1:1/devtools/browser/x",
		PID:      0, // 外部 Chrome：跳过进程存活检查
		LastUsed: time.Now().Add(-time.Second),
		Muted:    true,
	}
	if err := SaveSession(s); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	done := make(chan struct{})
	go func() {
		Watchdog("idle", 100*time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watchdog 未在空闲超时后退出")
	}
	if _, err := LoadSession("idle"); err == nil {
		t.Fatal("watchdog 必须删除空闲会话文件")
	}
}

// 会话文件消失（用户 close）时 watchdog 必须自行退出。
func TestWatchdog_ExitsWhenSessionRemoved(t *testing.T) {
	dir := t.TempDir()
	config.SetCustomAppHome(dir)
	defer config.ResetAppHome()

	done := make(chan struct{})
	go func() {
		Watchdog("missing", time.Minute)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("会话不存在时 watchdog 必须立即退出")
	}
}
