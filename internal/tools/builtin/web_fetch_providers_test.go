package builtin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

func deepSeekFetchConfig(source string) config.WebFetchConfig {
	return config.WebFetchConfig{
		Source: source,
		Providers: []config.WebFetchProviderConfig{
			{ID: config.WebFetchProviderDeepSeek, Enabled: true},
		},
	}
}

func deepSeekKeyConfig(key string) config.WebSearchConfig {
	return config.WebSearchConfig{
		Providers: []config.WebSearchProviderConfig{
			{ID: config.WebSearchProviderDeepSeek, APIKey: key},
		},
	}
}

func TestWebFetchTool_DeepSeekFetchFallback(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("TAVILY_API_KEY", "")

	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer deepseek-key" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"title":"Example","content":"# Example\n\nbody"}`))
	}))
	defer server.Close()

	directCalls := 0
	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	tool.directHTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		directCalls++
		return nil, io.ErrUnexpectedEOF
	})}
	tool.HTTPClient = server.Client()
	tool.WebFetchConfigProvider = func() config.WebFetchConfig {
		return deepSeekFetchConfig(config.WebFetchSourceAuto)
	}
	tool.WebSearchConfigProvider = func() config.WebSearchConfig {
		return deepSeekKeyConfig("deepseek-key")
	}
	tool.deepSeekFetchEndpoint = server.URL

	input, _ := json.Marshal(map[string]any{"url": "https://example.com/page"})
	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("DeepSeek fallback failed: %v", err)
	}
	if directCalls != 1 {
		t.Fatalf("direct calls = %d, want 1", directCalls)
	}
	if gotBody["url"] != "https://example.com/page" {
		t.Fatalf("request body url = %v", gotBody["url"])
	}
	for _, want := range []string{"DeepSeek Fetch fallback", "# Example"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q: %s", want, out)
		}
	}
}

func TestWebFetchTool_ProviderModeSkipsDirect(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("TAVILY_API_KEY", "")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"title":"Example","content":"# Example\n\nbody"}`))
	}))
	defer server.Close()

	directCalls := 0
	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	tool.directHTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		directCalls++
		return nil, io.ErrUnexpectedEOF
	})}
	tool.HTTPClient = server.Client()
	tool.WebFetchConfigProvider = func() config.WebFetchConfig {
		return deepSeekFetchConfig(config.WebFetchSourceProvider)
	}
	tool.WebSearchConfigProvider = func() config.WebSearchConfig {
		return deepSeekKeyConfig("deepseek-key")
	}
	tool.deepSeekFetchEndpoint = server.URL

	input, _ := json.Marshal(map[string]any{"url": "https://example.com/page"})
	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("provider-only fetch failed: %v", err)
	}
	if directCalls != 0 {
		t.Fatalf("direct calls = %d, want 0 in provider mode", directCalls)
	}
	if !strings.Contains(out, "DeepSeek Fetch") || strings.Contains(out, "fallback") {
		t.Fatalf("unexpected provider-only output: %s", out)
	}
}

func TestWebFetchTool_DirectModeDoesNotUseProvider(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("TAVILY_API_KEY", "")

	providerCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls++
		_, _ = w.Write([]byte(`{"content":"should not be used"}`))
	}))
	defer server.Close()

	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	tool.directHTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	})}
	tool.HTTPClient = server.Client()
	tool.WebFetchConfigProvider = func() config.WebFetchConfig {
		return deepSeekFetchConfig(config.WebFetchSourceDirect)
	}
	tool.WebSearchConfigProvider = func() config.WebSearchConfig {
		return deepSeekKeyConfig("deepseek-key")
	}
	tool.deepSeekFetchEndpoint = server.URL

	input, _ := json.Marshal(map[string]any{"url": "https://example.com/page"})
	_, err := tool.Execute(context.Background(), input)
	if err == nil || !strings.Contains(err.Error(), "unexpected EOF") {
		t.Fatalf("expected direct error, got %v", err)
	}
	if providerCalls != 0 {
		t.Fatalf("provider calls = %d, want 0 in direct mode", providerCalls)
	}
}

func TestWebFetchTool_ProviderModeRequiresKey(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("TAVILY_API_KEY", "")

	directCalls := 0
	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	tool.directHTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		directCalls++
		return nil, io.ErrUnexpectedEOF
	})}
	tool.WebFetchConfigProvider = func() config.WebFetchConfig {
		return deepSeekFetchConfig(config.WebFetchSourceProvider)
	}
	tool.WebSearchConfigProvider = func() config.WebSearchConfig {
		return config.WebSearchConfig{}
	}

	input, _ := json.Marshal(map[string]any{"url": "https://example.com/page"})
	_, err := tool.Execute(context.Background(), input)
	if err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("expected missing key error, got %v", err)
	}
	if directCalls != 0 {
		t.Fatalf("direct calls = %d, want 0", directCalls)
	}
}
