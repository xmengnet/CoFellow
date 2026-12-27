package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/browser"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

type fakeBrowserView struct {
	loadedURL string
	evals     []string
	backed    bool
	destroyed bool
}

func (f *fakeBrowserView) LoadURL(url string) error {
	f.loadedURL = url
	return nil
}

func (f *fakeBrowserView) Eval(js string) (any, error) {
	f.evals = append(f.evals, js)
	switch {
	case js == "document.readyState":
		return "complete", nil
	case js == "document.title":
		return "Test Page", nil
	case js == browser.SnapshotJS:
		raw, _ := json.Marshal(map[string]string{
			"title":   "Test Page",
			"url":     "https://example.com/",
			"outline": "[1] <a> Docs",
			"text":    "hello",
		})
		return string(raw), nil
	case strings.HasPrefix(js, "window.scrollBy"):
		return true, nil
	default:
		return "ok", nil
	}
}

func (f *fakeBrowserView) CapturePage() ([]byte, error) {
	return []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, nil
}

func (f *fakeBrowserView) GoBack() { f.backed = true }

func (f *fakeBrowserView) Destroy() { f.destroyed = true }

func (f *fakeBrowserView) Alive() bool { return !f.destroyed }

type fakeBrowserViewHost struct {
	view *fakeBrowserView
}

func (h *fakeBrowserViewHost) EnsureBrowserView(ctx context.Context) (tools.BrowserViewHandle, error) {
	return h.view, nil
}

func TestWebViewBackendOpenSnapshot(t *testing.T) {
	view := &fakeBrowserView{}
	backend := newWebViewBackend(&fakeBrowserViewHost{view: view})
	out, err := backend.open(context.Background(), "https://example.com/")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if view.loadedURL != "https://example.com/" {
		t.Fatalf("loadedURL = %q", view.loadedURL)
	}
	if !strings.Contains(out, "URL: https://example.com/") || !strings.Contains(out, "hello") {
		t.Fatalf("snapshot = %q", out)
	}
}

func TestWebViewBackendActions(t *testing.T) {
	view := &fakeBrowserView{}
	backend := newWebViewBackend(&fakeBrowserViewHost{view: view})
	ctx := context.Background()

	if _, err := backend.click(ctx, 1); err != nil {
		t.Fatalf("click: %v", err)
	}
	if _, err := backend.typeText(ctx, 2, "hello", true); err != nil {
		t.Fatalf("type: %v", err)
	}
	if _, err := backend.scroll(ctx, 300); err != nil {
		t.Fatalf("scroll: %v", err)
	}
	if _, err := backend.back(ctx); err != nil {
		t.Fatalf("back: %v", err)
	}
	if !view.backed {
		t.Fatal("GoBack not called")
	}
	joined := strings.Join(view.evals, "\n")
	if !strings.Contains(joined, `data-cofellow-ref="1"`) {
		t.Fatalf("click JS missing ref: %s", joined)
	}
	if !strings.Contains(joined, `data-cofellow-ref="2"`) || !strings.Contains(joined, "requestSubmit") {
		t.Fatalf("type JS missing ref/submit: %s", joined)
	}
	if !strings.Contains(joined, "window.scrollBy(0, 300)") {
		t.Fatalf("scroll JS missing: %s", joined)
	}
}

func TestWebViewBackendScreenshotFullPageUnsupported(t *testing.T) {
	view := &fakeBrowserView{}
	backend := newWebViewBackend(&fakeBrowserViewHost{view: view})
	if _, err := backend.screenshot(context.Background(), true); err == nil {
		t.Fatal("full page screenshot must return an explicit error")
	}
}

func TestWebViewBackendClose(t *testing.T) {
	view := &fakeBrowserView{}
	backend := newWebViewBackend(&fakeBrowserViewHost{view: view})
	if _, err := backend.snapshot(context.Background()); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if err := backend.close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !view.destroyed {
		t.Fatal("Destroy not called")
	}
}

func TestBrowserToolUsesWebViewBackend(t *testing.T) {
	view := &fakeBrowserView{}
	tool := NewBrowserTool(context.Background())
	tool.SetBrowserViewHost(&fakeBrowserViewHost{view: view})
	tool.SetBackendProvider(func() string { return config.BrowserBackendWebView })

	raw, _ := json.Marshal(map[string]any{"action": "open", "url": "https://example.com/"})
	out, err := tool.Execute(context.Background(), raw)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if view.loadedURL != "https://example.com/" {
		t.Fatalf("WebView backend not used, loadedURL = %q", view.loadedURL)
	}
	if !strings.Contains(out, "URL: https://example.com/") {
		t.Fatalf("out = %q", out)
	}
}

func TestBrowserTypeJSEscapesText(t *testing.T) {
	js := browserTypeJS(3, `a"b`, true)
	if !strings.Contains(js, `a\"b`) {
		t.Fatalf("text not JSON-escaped: %s", js)
	}
	if !strings.Contains(js, "requestSubmit") {
		t.Fatalf("submit missing: %s", js)
	}
}

func TestFormatBrowserSnapshot(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{
		"title":   "T",
		"url":     "https://example.com/",
		"outline": "[1] <a> Docs",
		"text":    "body",
	})
	out, err := browser.FormatSnapshot(string(raw))
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	for _, want := range []string{"URL: https://example.com/", "Title: T", "[1] <a> Docs", "body"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}
