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
	browserBrands = func() []browserBrand {
		return []browserBrand{
			{names: []string{"google-chrome", "google-chrome-stable"}},
			{names: []string{"chromium", "chromium-browser"}},
			{names: []string{"microsoft-edge", "microsoft-edge-stable"}},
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

// fakeIdleManager 构造一个没有真实浏览器的 manager：只放一个可取消的
// tab context，用来验证空闲回收的计时与判定，不需要安装 Chromium。
func fakeIdleManager(t *testing.T, headless bool) (*browserManager, context.Context) {
	t.Helper()
	m := newBrowserManager(context.Background())
	m.idleTimeout = 20 * time.Millisecond
	tabCtx, tabCancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.tabCtx = tabCtx
	m.tabCancel = tabCancel
	m.headless = headless
	m.mu.Unlock()
	return m, tabCtx
}

// headless 浏览器在最后一次调用之后空闲超时必须自动关闭：
// 否则每次用过浏览器都会常驻约 90MB，直到应用退出。
func TestBrowserManager_IdleReclaimsHeadless(t *testing.T) {
	m, tabCtx := fakeIdleManager(t, true)

	m.beginCall()
	m.endCall() // 调用结束 → 开始计时

	deadline := time.Now().Add(2 * time.Second)
	for tabCtx.Err() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if tabCtx.Err() == nil {
		t.Fatal("headless browser must be closed after the idle timeout")
	}
}

// 可见窗口不自动关闭：用户可能正在看，窗口凭空消失比多占内存更糟。
func TestBrowserManager_IdleKeepsVisibleWindow(t *testing.T) {
	m, tabCtx := fakeIdleManager(t, false)

	m.beginCall()
	m.endCall()

	time.Sleep(80 * time.Millisecond) // 4 倍于 idleTimeout
	if tabCtx.Err() != nil {
		t.Fatal("visible browser window must not be closed by the idle timer")
	}
}

// 调用进行中即使超过空闲超时也绝不能回收，否则会打断正在查页面的调用。
func TestBrowserManager_IdleSkipsWhileInflight(t *testing.T) {
	m, tabCtx := fakeIdleManager(t, true)

	m.beginCall()
	time.Sleep(80 * time.Millisecond) // 超过 idleTimeout，但仍在调用中
	if tabCtx.Err() != nil {
		t.Fatal("browser must stay alive while a call is in flight")
	}

	m.endCall() // 真正空闲后才开始回收
	deadline := time.Now().Add(2 * time.Second)
	for tabCtx.Err() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if tabCtx.Err() == nil {
		t.Fatal("browser must be reclaimed once the call finishes and idles out")
	}
}

// 回收之后下一次调用必须能重新启动（ensure 不复用已取消的句柄）。
// 这里只验证「回收→ensure→重新排程」的状态机，不启动真实浏览器。
func TestBrowserManager_EndCallResetsIdleTimer(t *testing.T) {
	m, tabCtx := fakeIdleManager(t, true)

	m.beginCall()
	m.endCall()
	m.beginCall() // 计时器应被停掉，新的调用不会被打断
	time.Sleep(80 * time.Millisecond)
	if tabCtx.Err() != nil {
		t.Fatal("a new call must cancel the pending idle timer")
	}
	m.endCall()
	m.Close()
}

// TestActionContext_CallerCancelStopsAction 验证调用方 ctx 取消会立刻中断动作上下文。
//
// 回归背景：浏览器动作曾直接跑在长期存活的 tab 上下文上，完全不看调用方 ctx。
// 一次点错 ref 的 click（目标元素永不出现）会无限轮询，用户点「停止」只取消了
// 轮次 ctx，对动作毫无作用——主对话与辅助对话共用同一浏览器实例，两边都卡死。
func TestActionContext_CallerCancelStopsAction(t *testing.T) {
	tab := context.Background() // 用 Background 模拟长期存活的 tab 上下文
	caller, cancelCaller := context.WithCancel(context.Background())

	actCtx, cancel := actionContext(caller, tab, time.Minute)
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
	actCtx, cancel := actionContext(context.Background(), context.Background(), 30*time.Millisecond)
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
	msg := actionErrReason(callerCanceled, raw).Error()
	if !strings.Contains(msg, "已停止") {
		t.Fatalf("caller-cancel error should mention 已停止, got %q", msg)
	}

	timeoutMsg := actionErrReason(context.Background(), context.DeadlineExceeded).Error()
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
