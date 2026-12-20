package ui

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

func TestIsHTMLPath(t *testing.T) {
	cases := map[string]bool{
		"index.html":      true,
		"INDEX.HTM":       true,
		"a/b/report.html": true,
		"a/b/report.htm":  true,
		"a/b/report.md":   false,
		"a/b/report.svg":  false,
		"html":            false,
	}
	for path, want := range cases {
		if got := isHTMLPath(path); got != want {
			t.Errorf("isHTMLPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestHTMLPreviewEnabledGating(t *testing.T) {
	app := &ChatApp{}
	if app.htmlPreviewEnabled() {
		t.Fatal("zero ChatApp must not enable HTML preview")
	}

	app.WebViewAvailable = true
	app.PreviewHTMLBackend = config.PreviewBackendSource
	if app.htmlPreviewEnabled() {
		t.Fatal("source backend must not enable HTML preview")
	}

	app.PreviewHTMLBackend = config.PreviewBackendWebView
	if !app.htmlPreviewEnabled() {
		t.Fatal("webview backend with WebView available must enable HTML preview")
	}

	app.WebViewAvailable = false
	if app.htmlPreviewEnabled() {
		t.Fatal("WebView unavailable must disable HTML preview")
	}
}

func TestSVGWebViewEnabledGating(t *testing.T) {
	app := &ChatApp{}
	if app.svgWebViewEnabled() {
		t.Fatal("zero ChatApp must not enable SVG WebView")
	}
	app.WebViewAvailable = true
	app.PreviewSVGBackend = config.PreviewBackendNative
	if app.svgWebViewEnabled() {
		t.Fatal("native backend must not enable SVG WebView")
	}
	app.PreviewSVGBackend = config.PreviewBackendWebView
	if !app.svgWebViewEnabled() {
		t.Fatal("webview backend with WebView available must enable SVG WebView")
	}
	app.WebViewAvailable = false
	if app.svgWebViewEnabled() {
		t.Fatal("WebView unavailable must disable SVG WebView")
	}
}

func TestOpenFileTabHTMLPreviewDecision(t *testing.T) {
	// WebView 可用 + 设置开启：默认预览。
	app := &ChatApp{
		WebViewAvailable:   true,
		PreviewHTMLBackend: config.PreviewBackendWebView,
	}
	app.OpenFileTab("report.html", "<html><body>hi</body></html>")
	if len(app.SidePaneTabs) != 1 {
		t.Fatalf("tabs = %d", len(app.SidePaneTabs))
	}
	data, ok := app.SidePaneTabs[0].Data.(*FileTabData)
	if !ok || data == nil {
		t.Fatalf("data = %#v", app.SidePaneTabs[0].Data)
	}
	if !data.HTMLPreview {
		t.Fatal("HTML tab must default to preview when WebView is available and enabled")
	}

	// 设置关闭：默认源码。
	app2 := &ChatApp{
		WebViewAvailable:   true,
		PreviewHTMLBackend: config.PreviewBackendSource,
	}
	app2.OpenFileTab("report.html", "<html></html>")
	data2 := app2.SidePaneTabs[0].Data.(*FileTabData)
	if data2.HTMLPreview {
		t.Fatal("HTML tab must default to source when preview is disabled")
	}

	// WebView 不可用：默认源码。
	app3 := &ChatApp{}
	app3.OpenFileTab("report.html", "<html></html>")
	data3 := app3.SidePaneTabs[0].Data.(*FileTabData)
	if data3.HTMLPreview {
		t.Fatal("HTML tab must default to source when WebView is unavailable")
	}
}

func TestInjectHTMLCSP(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "head",
			in:   "<!doctype html><html><head><title>x</title></head><body></body></html>",
			want: "<!doctype html><html><head><meta http-equiv=\"Content-Security-Policy\"",
		},
		{
			name: "no head",
			in:   "<html><body>x</body></html>",
			want: "<html><meta http-equiv=\"Content-Security-Policy\"",
		},
		{
			name: "fragment",
			in:   "<div>x</div>",
			want: "<meta http-equiv=\"Content-Security-Policy\"",
		},
	}
	for _, tc := range cases {
		got := injectHTMLCSP(tc.in, artifactCSP)
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: got %q, want prefix %q", tc.name, got, tc.want)
		}
		if !strings.Contains(got, "color-scheme") {
			t.Errorf("%s: missing color-scheme meta: %q", tc.name, got)
		}
	}
}
