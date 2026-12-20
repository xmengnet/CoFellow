package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// preview.* 是 2026-12-19 新增的预览后端偏好。
// 缺失字段必须按「WebView 可用时 webview，否则 source/native」回落；
// 显式 webview 在不可用时也必须回退，不能把不可用的选项当成有效值。

func TestPreviewConfigHTMLBackendDefaults(t *testing.T) {
	var p PreviewConfig
	if got := p.HTMLBackendValue(true); got != PreviewBackendWebView {
		t.Fatalf("HTML default with webview = %q, want %q", got, PreviewBackendWebView)
	}
	if got := p.HTMLBackendValue(false); got != PreviewBackendSource {
		t.Fatalf("HTML default without webview = %q, want %q", got, PreviewBackendSource)
	}
}

func TestPreviewConfigHTMLBackendExplicit(t *testing.T) {
	cases := []struct {
		value     string
		available bool
		want      string
	}{
		{PreviewBackendSource, true, PreviewBackendSource},
		{PreviewBackendSource, false, PreviewBackendSource},
		{PreviewBackendWebView, true, PreviewBackendWebView},
		{PreviewBackendWebView, false, PreviewBackendSource},
		{"bogus", true, PreviewBackendWebView},
		{"bogus", false, PreviewBackendSource},
	}
	for _, tc := range cases {
		p := PreviewConfig{HTMLBackend: tc.value}
		if got := p.HTMLBackendValue(tc.available); got != tc.want {
			t.Errorf("HTMLBackendValue(%q, %v) = %q, want %q", tc.value, tc.available, got, tc.want)
		}
	}
}

func TestPreviewConfigSVGBackendDefaults(t *testing.T) {
	var p PreviewConfig
	if got := p.SVGBackendValue(true); got != PreviewBackendWebView {
		t.Fatalf("SVG default with webview = %q, want %q", got, PreviewBackendWebView)
	}
	if got := p.SVGBackendValue(false); got != PreviewBackendNative {
		t.Fatalf("SVG default without webview = %q, want %q", got, PreviewBackendNative)
	}
}

func TestPreviewConfigSVGBackendExplicit(t *testing.T) {
	cases := []struct {
		value     string
		available bool
		want      string
	}{
		{PreviewBackendNative, true, PreviewBackendNative},
		{PreviewBackendNative, false, PreviewBackendNative},
		{PreviewBackendWebView, true, PreviewBackendWebView},
		{PreviewBackendWebView, false, PreviewBackendNative},
		{"bogus", true, PreviewBackendWebView},
		{"bogus", false, PreviewBackendNative},
	}
	for _, tc := range cases {
		p := PreviewConfig{SVGBackend: tc.value}
		if got := p.SVGBackendValue(tc.available); got != tc.want {
			t.Errorf("SVGBackendValue(%q, %v) = %q, want %q", tc.value, tc.available, got, tc.want)
		}
	}
}

func TestPreviewConfigRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = PreviewConfig{HTMLBackend: PreviewBackendSource, SVGBackend: PreviewBackendNative}

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"htmlBackend":"source"`) {
		t.Fatalf("preview.htmlBackend not serialized: %s", data)
	}
	if !strings.Contains(string(data), `"svgBackend":"native"`) {
		t.Fatalf("preview.svgBackend not serialized: %s", data)
	}

	var back AppConfig
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Preview.HTMLBackend != PreviewBackendSource || back.Preview.SVGBackend != PreviewBackendNative {
		t.Fatalf("preview round trip = %+v", back.Preview)
	}
}

func TestPreviewConfigLegacyJSONDefaults(t *testing.T) {
	var cfg AppConfig
	if err := json.Unmarshal([]byte(`{}`), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := cfg.Preview.HTMLBackendValue(true); got != PreviewBackendWebView {
		t.Fatalf("legacy HTML default = %q", got)
	}
	if got := cfg.Preview.SVGBackendValue(false); got != PreviewBackendNative {
		t.Fatalf("legacy SVG default = %q", got)
	}
}

func TestBrowserConfigBackendDefaults(t *testing.T) {
	var b BrowserConfig
	if got := b.BackendValue(); got != BrowserBackendChromedp {
		t.Fatalf("default browser backend = %q, want %q", got, BrowserBackendChromedp)
	}
	b.Backend = BrowserBackendWebView
	if got := b.BackendValue(); got != BrowserBackendWebView {
		t.Fatalf("webview backend = %q", got)
	}
	b.Backend = "bogus"
	if got := b.BackendValue(); got != BrowserBackendChromedp {
		t.Fatalf("unknown backend = %q, want chromedp", got)
	}
}

func TestBrowserConfigBackendRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Browser.Backend = BrowserBackendWebView

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"backend":"webview"`) {
		t.Fatalf("browser.backend not serialized: %s", data)
	}

	var back AppConfig
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Browser.BackendValue() != BrowserBackendWebView {
		t.Fatalf("browser backend round trip = %q", back.Browser.BackendValue())
	}
}
