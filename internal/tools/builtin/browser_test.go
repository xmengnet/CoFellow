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
	"time"

	"liyp.cc/cofellow/internal/browser"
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
	if !browserHeadless(true) {
		t.Fatal("headless env must win")
	}
	t.Setenv("COFELLOW_BROWSER_HEADLESS", "false")
	if browserHeadless(false) {
		t.Fatal("headless=false must request a visible window")
	}
}

// 默认不弹窗：showWindow 未设置时即使有图形环境也必须 headless。
// 这是 2026-12-07 的默认行为，防止回退成「每次调用弹一个最大化窗口」。
func TestBrowserHeadless_DefaultHidesWindow(t *testing.T) {
	t.Setenv("COFELLOW_BROWSER_HEADLESS", "")
	if !browserHeadless(false) {
		t.Fatal("showWindow=false must be headless even with a display")
	}
	// showWindow=true 且无图形环境时仍 headless（开窗必然失败）。
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if !browserHeadless(true) {
		t.Fatal("no display must force headless even when showWindow=true")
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
	// 只保留「看 PATH」的候选：把宿主机真实安装的浏览器（CI runner 自带
	// Google Chrome）摘掉，否则「删掉 PATH 里的 chrome 后应选 chromium」
	// 会被绝对路径探测抢先命中，测的就不是优先级了。
	restore := browserBrands
	t.Cleanup(func() { browserBrands = restore })
	browserBrands = func() []browser.BrowserBrand {
		return []browser.BrowserBrand{
			{Names: []string{"google-chrome", "google-chrome-stable"}},
			{Names: []string{"chromium", "chromium-browser"}},
			{Names: []string{"microsoft-edge", "microsoft-edge-stable"}},
		}
	}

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

// TestActionContext_CallerCancelStopsAction 验证调用方 ctx 取消会立刻中断动作上下文。
//
// 回归背景：浏览器动作曾直接跑在长期存活的 tab 上下文上，完全不看调用方 ctx。
// 一次点错 ref 的 click（目标元素永不出现）会无限轮询，用户点「停止」只取消了
// 轮次 ctx，对动作毫无作用——主对话与辅助对话共用同一浏览器实例，两边都卡死。
func TestActionContext_CallerCancelStopsAction(t *testing.T) {
	tab := context.Background() // 用 Background 模拟长期存活的 tab 上下文
	caller, cancelCaller := context.WithCancel(context.Background())

	actCtx, cancel := browser.ActionContext(caller, tab, time.Minute)
	defer cancel()

	select {
	case <-actCtx.Done():
		t.Fatal("action context must not be done before the caller cancels")
	case <-time.After(30 * time.Millisecond):
	}

	cancelCaller()
	select {
	case <-actCtx.Done():
		// 期望：调用方一取消，动作上下文立即结束。
	case <-time.After(2 * time.Second):
		t.Fatal("caller cancel must stop the action context promptly")
	}
}

// TestActionContext_BudgetExpires 验证单次预算到期会结束动作上下文（元素永不出现时的兜底）。
func TestActionContext_BudgetExpires(t *testing.T) {
	actCtx, cancel := browser.ActionContext(context.Background(), context.Background(), 30*time.Millisecond)
	defer cancel()

	select {
	case <-actCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("action context must expire when its budget elapses")
	}
}

// TestActionErrReason_DistinguishesCancelFromTimeout 验证取消与超时给出不同文案。
func TestActionErrReason_DistinguishesCancelFromTimeout(t *testing.T) {
	raw := context.Canceled

	callerCanceled, cancel := context.WithCancel(context.Background())
	cancel()
	msg := browser.ActionErrReason(callerCanceled, raw).Error()
	if !strings.Contains(msg, "已停止") {
		t.Fatalf("caller-cancel error should mention 已停止, got %q", msg)
	}

	timeoutMsg := browser.ActionErrReason(context.Background(), context.DeadlineExceeded).Error()
	if !strings.Contains(timeoutMsg, "时间预算") {
		t.Fatalf("timeout error should mention 时间预算, got %q", timeoutMsg)
	}
}

// TestBrowserAct_CancelInterruptsWait 验证用户停止能立刻打断「等待永不出现的元素」的点击。
//
// 这是上面三个纯逻辑用例的端到端版本：动作必须真的被调用方 ctx 打断，而不是
// 无限轮询到天荒地老（历史表现：主/辅对话点停止都没反应，卡十分钟以上）。
func TestBrowserAct_CancelInterruptsWait(t *testing.T) {
	if _, err := findBrowserExecutable(""); err != nil {
		t.Skip("no Chromium-family browser installed")
	}
	t.Setenv("COFELLOW_BROWSER_HEADLESS", "true")
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body><p>no target</p></body></html>`))
	}))
	defer server.Close()

	lifecycle, cancel := context.WithCancel(context.Background())
	defer cancel()
	tool := NewBrowserTool(lifecycle)
	defer tool.Mgr.Close()
	act := NewBrowserActTool(tool.Mgr)

	if _, err := tool.Execute(context.Background(), mustBrowserJSON(t, map[string]any{"action": "open", "url": server.URL})); err != nil {
		t.Fatalf("open: %v", err)
	}

	// 对不存在的 ref 点击 → chromedp 会一直等元素出现。
	ctx, cancelCaller := context.WithCancel(context.Background())
	defer cancelCaller()
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := act.Execute(ctx, mustBrowserJSON(t, map[string]any{"action": "click", "ref": 999}))
		done <- err
	}()

	time.Sleep(400 * time.Millisecond) // 让 click 真的进入等待
	cancelCaller()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected the click to fail after cancellation")
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("cancel took too long to interrupt the click: %v", elapsed)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("click did not return after the caller was canceled (stop button would look dead)")
	}
}
