package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/browser"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件是 browser 工具的应用内 WebView 后端。
//
// 与 chromedp 后端的分工：
//   - chromedp：无窗口/独立窗口、完整 CDP 自动化、整页截图、CLI/Web 可用；
//   - WebView：右侧 Side Pane 可见、用户可接管、输入/整页截图能力有限、仅桌面。
//
// 动作映射与 chromedp 后端保持一致：open/snapshot/click/type/scroll/
// screenshot/back/close；snapshot 复用同一份 browser.SnapshotJS 与格式化函数。

// errWebViewBackendUnavailable 表示宿主缺失或创建失败，调用方应回退 chromedp。
var errWebViewBackendUnavailable = errors.New("应用内 WebView 不可用")

type webviewBackend struct {
	host   tools.BrowserViewHost
	handle tools.BrowserViewHandle
}

func newWebViewBackend(host tools.BrowserViewHost) *webviewBackend {
	return &webviewBackend{host: host}
}

// ensureHandle 返回可用的页面句柄；用户关闭面板/进程崩溃后自动重建。
func (b *webviewBackend) ensureHandle(ctx context.Context) (tools.BrowserViewHandle, error) {
	if b == nil || b.host == nil {
		return nil, errWebViewBackendUnavailable
	}
	if b.handle != nil && b.handle.Alive() {
		return b.handle, nil
	}
	b.handle = nil
	h, err := b.host.EnsureBrowserView(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errWebViewBackendUnavailable, err)
	}
	if h == nil {
		return nil, errWebViewBackendUnavailable
	}
	b.handle = h
	return h, nil
}

func (b *webviewBackend) open(ctx context.Context, rawURL string) (string, error) {
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return "", fmt.Errorf("action=open 需要 url")
	}
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return "", fmt.Errorf("只支持 http/https 地址（拒绝 %q）", target)
	}
	h, err := b.ensureHandle(ctx)
	if err != nil {
		return "", err
	}
	if err := h.LoadURL(target); err != nil {
		return "", fmt.Errorf("打开页面失败：%w", err)
	}
	if err := b.waitForLoad(ctx, h, browser.NavigateTimeout); err != nil {
		return "", fmt.Errorf("打开页面失败：%w", err)
	}
	// 与 chromedp 后端的 WaitReady("body") + 200ms 对齐：等首屏 JS 渲染。
	settle(ctx, 200*time.Millisecond)
	return b.snapshot(ctx)
}

func (b *webviewBackend) snapshot(ctx context.Context) (string, error) {
	h, err := b.ensureHandle(ctx)
	if err != nil {
		return "", err
	}
	raw, err := h.Eval(browser.SnapshotJS)
	if err != nil {
		return "", fmt.Errorf("读取页面失败：%w", err)
	}
	return browser.FormatSnapshot(fmt.Sprint(raw))
}

func (b *webviewBackend) click(ctx context.Context, ref int) (string, error) {
	if ref <= 0 {
		return "", fmt.Errorf("action=click 需要 snapshot 返回的 ref")
	}
	h, err := b.ensureHandle(ctx)
	if err != nil {
		return "", err
	}
	res, err := h.Eval(browserClickJS(ref))
	if err != nil {
		return "", fmt.Errorf("点击 ref=%d 失败（页面可能已变化，请重新 snapshot）：%w", ref, err)
	}
	if fmt.Sprint(res) != "ok" {
		return "", fmt.Errorf("点击 ref=%d 失败：元素不存在（页面可能已变化，请重新 snapshot）", ref)
	}
	// 与 chromedp 后端的 300ms 对齐：等点击触发的 DOM/导航更新。
	settle(ctx, 300*time.Millisecond)
	return b.snapshot(ctx)
}

func (b *webviewBackend) typeText(ctx context.Context, ref int, text string, submit bool) (string, error) {
	if ref <= 0 {
		return "", fmt.Errorf("action=type 需要 snapshot 返回的 ref")
	}
	h, err := b.ensureHandle(ctx)
	if err != nil {
		return "", err
	}
	res, err := h.Eval(browserTypeJS(ref, text, submit))
	if err != nil {
		return "", fmt.Errorf("输入 ref=%d 失败（页面可能已变化，请重新 snapshot）：%w", ref, err)
	}
	if fmt.Sprint(res) != "ok" {
		return "", fmt.Errorf("输入 ref=%d 失败：元素不存在（页面可能已变化，请重新 snapshot）", ref)
	}
	// 与 chromedp 后端对齐：提交后多等一会儿，普通输入短等。
	if submit {
		settle(ctx, 400*time.Millisecond)
	} else {
		settle(ctx, 100*time.Millisecond)
	}
	return b.snapshot(ctx)
}

func (b *webviewBackend) scroll(ctx context.Context, dy int) (string, error) {
	if dy == 0 {
		dy = 600
	}
	h, err := b.ensureHandle(ctx)
	if err != nil {
		return "", err
	}
	if _, err := h.Eval(fmt.Sprintf("window.scrollBy(0, %d); true", dy)); err != nil {
		return "", fmt.Errorf("滚动失败：%w", err)
	}
	return b.snapshot(ctx)
}

func (b *webviewBackend) screenshot(ctx context.Context, fullPage bool) (string, error) {
	if fullPage {
		return "", fmt.Errorf("WebView 后端暂不支持整页截图；请切换 chromedp 后端或使用视口截图")
	}
	h, err := b.ensureHandle(ctx)
	if err != nil {
		return "", err
	}
	data, err := h.CapturePage()
	if err != nil {
		return "", fmt.Errorf("截图失败：%w", err)
	}

	sessionID := tools.SessionFromContext(ctx)
	dir := config.ArtifactsDir(sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建产物目录失败：%w", err)
	}
	name := fmt.Sprintf("browser-%s.png", time.Now().Format("20060102-150405.000"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("保存截图失败：%w", err)
	}

	label := "浏览器截图"
	if title, err := h.Eval("document.title"); err == nil {
		if t := strings.TrimSpace(fmt.Sprint(title)); t != "" {
			label = "浏览器截图 · " + browser.ClampOneLine(t, 80)
		}
	}
	if artifact, err := tools.NewFileArtifact(path, label); err == nil {
		tools.AddArtifact(ctx, artifact)
	}
	return fmt.Sprintf("截图已保存：%s（%d KB）\n页面：%s", path, len(data)/1024, label), nil
}

func (b *webviewBackend) back(ctx context.Context) (string, error) {
	h, err := b.ensureHandle(ctx)
	if err != nil {
		return "", err
	}
	h.GoBack()
	if err := b.waitForLoad(ctx, h, browser.ActionTimeout); err != nil {
		return "", fmt.Errorf("后退失败：%w", err)
	}
	return b.snapshot(ctx)
}

func (b *webviewBackend) close(ctx context.Context) error {
	if b == nil {
		return nil
	}
	if b.handle != nil {
		b.handle.Destroy()
		b.handle = nil
	}
	return nil
}

// waitForLoad 轮询 document.readyState，直到 complete 或超时。
// WebView 的 LoadURL 是异步的，没有同步的加载完成返回值。
func (b *webviewBackend) waitForLoad(ctx context.Context, h tools.BrowserViewHandle, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("页面加载超时")
		}
		raw, err := h.Eval("document.readyState")
		if err == nil && fmt.Sprint(raw) == "complete" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// settle 等一小段让页面处理点击/输入后的 DOM 更新；ctx 取消时立即返回。
func settle(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// browserClickJS 按 snapshot 的 data-cofellow-ref 编号点击元素。
func browserClickJS(ref int) string {
	return fmt.Sprintf(`(() => {
  const el = document.querySelector('[data-cofellow-ref="%d"]');
  if (!el) return 'missing';
  el.scrollIntoView({block:'center'});
  el.click();
  return 'ok';
})()`, ref)
}

// browserTypeJS 按编号输入文本。
//
// 用原生 value setter + input/change 事件，覆盖 React 受控输入；
// contenteditable 用 execCommand('insertText')；submit 优先 requestSubmit。
func browserTypeJS(ref int, text string, submit bool) string {
	encoded, _ := json.Marshal(text)
	submitJS := ""
	if submit {
		submitJS = `if (el.form) { el.form.requestSubmit(); } else { el.dispatchEvent(new KeyboardEvent('keydown', {key:'Enter', bubbles:true})); }`
	}
	return fmt.Sprintf(`(() => {
  const el = document.querySelector('[data-cofellow-ref="%d"]');
  if (!el) return 'missing';
  el.focus();
  if (el.isContentEditable) {
    document.execCommand('selectAll', false, null);
    document.execCommand('insertText', false, %s);
  } else {
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype
      : el instanceof HTMLSelectElement ? HTMLSelectElement.prototype
      : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
    if (setter) setter.call(el, %s); else el.value = %s;
    el.dispatchEvent(new Event('input', {bubbles:true}));
    el.dispatchEvent(new Event('change', {bubbles:true}));
  }
  %s
  return 'ok';
})()`, ref, encoded, encoded, encoded, submitJS)
}
