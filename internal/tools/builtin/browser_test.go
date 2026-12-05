package builtin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

func TestFindBrowserExecutable_HonorsEnv(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "my-chrome")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake browser: %v", err)
	}
	t.Setenv("COFELLOW_BROWSER_EXECUTABLE", fake)

	got, err := findBrowserExecutable("")
	if err != nil {
		t.Fatalf("findBrowserExecutable: %v", err)
	}
	if got != fake {
		t.Fatalf("got %q, want %q", got, fake)
	}

	t.Setenv("COFELLOW_BROWSER_EXECUTABLE", filepath.Join(dir, "missing"))
	if _, err := findBrowserExecutable(""); err == nil {
		t.Fatal("missing explicit executable must return an error")
	}
}

func TestFindBrowserExecutable_ConfigPathAndEnvPrecedence(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "configured-chrome")
	fromEnv := filepath.Join(dir, "env-chrome")
	for _, path := range []string{configured, fromEnv} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	t.Setenv("COFELLOW_BROWSER_EXECUTABLE", "")
	got, err := findBrowserExecutable(configured)
	if err != nil {
		t.Fatalf("configured path: %v", err)
	}
	if got != configured {
		t.Fatalf("got %q, want configured %q", got, configured)
	}

	// 环境变量用于临时排障，优先级高于 config.json。
	t.Setenv("COFELLOW_BROWSER_EXECUTABLE", fromEnv)
	got, err = findBrowserExecutable(configured)
	if err != nil {
		t.Fatalf("env override: %v", err)
	}
	if got != fromEnv {
		t.Fatalf("got %q, want env %q", got, fromEnv)
	}
}

func TestBrowserHeadless_EnvOverride(t *testing.T) {
	t.Setenv("COFELLOW_BROWSER_HEADLESS", "true")
	if !browserHeadless() {
		t.Fatal("headless env must win")
	}
	t.Setenv("COFELLOW_BROWSER_HEADLESS", "false")
	if browserHeadless() {
		t.Fatal("headless=false must request a visible window")
	}
}

// TestBrowserTool_OpenSnapshotClickScreenshot 是真实 Chromium 的冒烟测试：
// 没有可用浏览器时跳过，避免 CI/无桌面环境失败。
func TestBrowserTool_OpenSnapshotClickScreenshot(t *testing.T) {
	if _, err := findBrowserExecutable(""); err != nil {
		t.Skip("no Chromium-family browser installed")
	}
	t.Setenv("COFELLOW_BROWSER_HEADLESS", "true")
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Browser Test</title></head><body>
			<button id="go" onclick="document.getElementById('out').textContent='clicked'">Submit</button>
			<input placeholder="your name" />
			<div id="out">idle</div>
		</body></html>`))
	}))
	defer server.Close()

	lifecycle, cancel := context.WithCancel(context.Background())
	defer cancel()
	tool := NewBrowserTool(lifecycle)
	defer tool.Mgr.Close()
	act := NewBrowserActTool(tool.Mgr)

	sink := tools.NewArtifactSink()
	ctx := tools.WithArtifactSink(tools.ContextWithSession(context.Background(), "sess_browser_test"), sink)

	openOut, err := tool.Execute(ctx, mustBrowserJSON(t, map[string]any{"action": "open", "url": server.URL}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !strings.Contains(openOut, "Browser Test") || !strings.Contains(openOut, "Submit") {
		t.Fatalf("snapshot missing page content:\n%s", openOut)
	}

	ref := buttonRefFromSnapshot(openOut)
	if ref == 0 {
		t.Fatalf("button ref not found in snapshot:\n%s", openOut)
	}
	clickOut, err := act.Execute(ctx, mustBrowserJSON(t, map[string]any{"action": "click", "ref": ref}))
	if err != nil {
		t.Fatalf("click: %v", err)
	}
	if !strings.Contains(clickOut, "clicked") {
		t.Fatalf("click did not update page:\n%s", clickOut)
	}

	shotOut, err := tool.Execute(ctx, mustBrowserJSON(t, map[string]any{"action": "screenshot"}))
	if err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	if !strings.Contains(shotOut, "截图已保存") {
		t.Fatalf("unexpected screenshot output: %s", shotOut)
	}
	items := sink.Items()
	if len(items) != 1 {
		t.Fatalf("artifacts = %+v, want 1 screenshot", items)
	}
	if items[0].Kind != "image" || items[0].Width == 0 {
		t.Fatalf("screenshot artifact = %+v", items[0])
	}
	if !strings.Contains(items[0].Path, "sess_browser_test") {
		t.Fatalf("artifact path must live under the session dir: %s", items[0].Path)
	}
}

func mustBrowserJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

// buttonRefFromSnapshot 从 "[12] <button ..." 行里取出编号 12。
func buttonRefFromSnapshot(snapshot string) int {
	for _, line := range strings.Split(snapshot, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "<button") || !strings.Contains(line, "Submit") {
			continue
		}
		end := strings.Index(line, "]")
		if !strings.HasPrefix(line, "[") || end < 0 {
			continue
		}
		if ref, err := strconv.Atoi(line[1:end]); err == nil {
			return ref
		}
	}
	return 0
}

// TestFindBrowserExecutable_PrefersChromeThenChromium 验证品牌优先级：
// Chrome > Chromium > Edge，即使 PATH 里同时存在也按这个顺序选。
func TestFindBrowserExecutable_PrefersChromeThenChromium(t *testing.T) {
	dir := t.TempDir()
	names := []string{"google-chrome", "chromium", "microsoft-edge"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	t.Setenv("COFELLOW_BROWSER_EXECUTABLE", "")
	t.Setenv("PATH", dir)

	got, err := findBrowserExecutable("")
	if err != nil {
		t.Fatalf("findBrowserExecutable: %v", err)
	}
	if filepath.Base(got) != "google-chrome" {
		t.Fatalf("got %q, want google-chrome (Chrome must win)", got)
	}

	// 去掉 Chrome 后应选 Chromium 而不是 Edge。
	if err := os.Remove(filepath.Join(dir, "google-chrome")); err != nil {
		t.Fatalf("remove chrome: %v", err)
	}
	got, err = findBrowserExecutable("")
	if err != nil {
		t.Fatalf("findBrowserExecutable: %v", err)
	}
	if filepath.Base(got) != "chromium" {
		t.Fatalf("got %q, want chromium", got)
	}
}

// TestBrowserTool_RelaunchesAfterTabCanceled 模拟用户手动关闭浏览器窗口：
// tab context 被取消但 manager 仍持有旧句柄，下一次调用必须自动重启，
// 而不是把已取消的 context 交给 chromedp 报 "browser process exited"。
func TestBrowserTool_RelaunchesAfterTabCanceled(t *testing.T) {
	if _, err := findBrowserExecutable(""); err != nil {
		t.Skip("no Chromium-family browser installed")
	}
	t.Setenv("COFELLOW_BROWSER_HEADLESS", "true")
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Relaunch Test</title></head><body>ok</body></html>`))
	}))
	defer server.Close()

	lifecycle, cancel := context.WithCancel(context.Background())
	defer cancel()
	tool := NewBrowserTool(lifecycle)
	defer tool.Mgr.Close()

	ctx := tools.WithArtifactSink(tools.ContextWithSession(context.Background(), "sess_relaunch"), tools.NewArtifactSink())
	if _, err := tool.Execute(ctx, mustBrowserJSON(t, map[string]any{"action": "open", "url": server.URL})); err != nil {
		t.Fatalf("first open: %v", err)
	}

	// 模拟窗口被用户关闭：只取消 tab context，不清 manager 的句柄。
	tool.Mgr.mu.Lock()
	tabCancel := tool.Mgr.tabCancel
	tool.Mgr.mu.Unlock()
	if tabCancel == nil {
		t.Fatal("tab cancel func is nil")
	}
	tabCancel()

	out, err := tool.Execute(ctx, mustBrowserJSON(t, map[string]any{"action": "open", "url": server.URL}))
	if err != nil {
		t.Fatalf("open after browser window closed: %v", err)
	}
	if !strings.Contains(out, "Relaunch Test") {
		t.Fatalf("relaunched snapshot missing page title:\n%s", out)
	}
}
