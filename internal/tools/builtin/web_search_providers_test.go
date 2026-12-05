package builtin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

func newWebSearchToolWithConfig(cfg config.WebSearchConfig) *WebSearchTool {
	tool := NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		return config.ModelConfig{}, tools.NewRegistry()
	})
	tool.WebSearchConfigProvider = func() config.WebSearchConfig { return cfg }
	return tool
}

// TestWebSearchTool_ProviderFailover 复刻 LobeHub 的多来源回退：
// 前一个来源报错时继续下一个，并始终带上各来源要求的鉴权头。
func TestWebSearchTool_ProviderFailover(t *testing.T) {
	const tavilyTestKey = "tavily" + "-test-key"
	const braveTestKey = "brave" + "-test-key"
	tavilyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tavilyTestKey {
			t.Errorf("unexpected Tavily auth: %q", r.Header.Get("Authorization"))
		}
		http.Error(w, "quota exceeded", http.StatusTooManyRequests)
	}))
	defer tavilyServer.Close()

	var braveFreshness string
	braveServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Subscription-Token") != braveTestKey {
			t.Errorf("unexpected Brave token: %q", r.Header.Get("X-Subscription-Token"))
		}
		braveFreshness = r.URL.Query().Get("freshness")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"web": map[string]any{
				"results": []map[string]any{
					{"title": "Go 官方文档", "url": "https://go.dev/doc", "description": "The Go programming language"},
					{"title": "被排除结果", "url": "https://blocked.com/bad", "description": "should be filtered"},
				},
			},
		})
	}))
	defer braveServer.Close()

	tool := newWebSearchToolWithConfig(config.WebSearchConfig{
		Enabled:   true,
		Source:    config.WebSearchSourceProvider,
		TimeRange: "week",
		Providers: []config.WebSearchProviderConfig{
			{ID: config.WebSearchProviderTavily, Enabled: true, APIKey: tavilyTestKey, Endpoint: tavilyServer.URL},
			{ID: config.WebSearchProviderBrave, Enabled: true, APIKey: braveTestKey, Endpoint: braveServer.URL},
		},
	})

	out, err := tool.Execute(context.Background(), []byte(`{
		"query": "go language",
		"blocked_domains": ["blocked.com"]
	}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Go 官方文档") || !strings.Contains(out, "https://go.dev/doc") {
		t.Fatalf("expected Brave result, got: %s", out)
	}
	if strings.Contains(out, "blocked.com") {
		t.Fatalf("blocked domain must be filtered: %s", out)
	}
	if !strings.Contains(out, "Brave Search") {
		t.Fatalf("expected provider name in output, got: %s", out)
	}
	if braveFreshness != "pw" {
		t.Fatalf("Brave freshness = %q, want pw for week", braveFreshness)
	}
}

// TestWebSearchTool_ProviderAutoMode 验证 auto 模式在模型原生不可用时会落到直连服务。
func TestWebSearchTool_ProviderAutoMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "Tavily Result", "url": "https://example.com/tavily", "content": "summary"},
			},
		})
	}))
	defer server.Close()

	tool := newWebSearchToolWithConfig(config.WebSearchConfig{
		Enabled: true,
		Source:  config.WebSearchSourceAuto,
		Providers: []config.WebSearchProviderConfig{
			{ID: config.WebSearchProviderTavily, Enabled: true, APIKey: "key", Endpoint: server.URL},
		},
	})
	out, err := tool.Execute(context.Background(), []byte(`{"query": "hello"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Tavily Result") || !strings.Contains(out, "Tavily") {
		t.Fatalf("expected Tavily result in auto mode, got: %s", out)
	}
}

// TestWebSearchTool_TavilyDepth 验证 search_depth 只按配置解析，环境变量不参与。
func TestWebSearchTool_TavilyDepth(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		env        string
		want       string
	}{
		{name: "default basic", want: config.WebSearchDepthBasic},
		{name: "env ignored", env: "advanced", want: config.WebSearchDepthBasic},
		{name: "configured advanced", configured: "advanced", want: config.WebSearchDepthAdvanced},
		// Normalize 会把非法值收敛为 basic；这是设置页保存后的真实路径。
		{name: "invalid config falls back to basic", configured: "deep", env: "advanced", want: config.WebSearchDepthBasic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TAVILY_SEARCH_DEPTH", tc.env)
			var depth string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				depth, _ = body["search_depth"].(string)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{
						{"title": "Result", "url": "https://example.com/a", "content": "summary"},
					},
				})
			}))
			defer server.Close()

			tool := newWebSearchToolWithConfig(config.WebSearchConfig{
				Enabled:           true,
				Source:            config.WebSearchSourceProvider,
				TavilySearchDepth: tc.configured,
				Providers: []config.WebSearchProviderConfig{
					{ID: config.WebSearchProviderTavily, Enabled: true, APIKey: "key", Endpoint: server.URL},
				},
			})
			if _, err := tool.Execute(context.Background(), []byte(`{"query":"go"}`)); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if depth != tc.want {
				t.Fatalf("search_depth = %q, want %q", depth, tc.want)
			}
		})
	}
}

// TestWebSearchTool_SearXNGEndpointAndTimeRange 验证 SearXNG 实例地址自动补
// /search，并把时间范围映射为 time_range 参数。
func TestWebSearchTool_SearXNGEndpointAndTimeRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("format") != "json" {
			t.Errorf("expected format=json, got %q", r.URL.Query().Get("format"))
		}
		if r.URL.Query().Get("time_range") != "month" {
			t.Errorf("expected time_range=month, got %q", r.URL.Query().Get("time_range"))
		}
		if r.URL.Query().Get("engines") != "google,bing" {
			t.Errorf("expected engines=google,bing, got %q", r.URL.Query().Get("engines"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "SearXNG Result", "url": "https://example.org/searx", "content": "content"},
			},
		})
	}))
	defer server.Close()

	tool := newWebSearchToolWithConfig(config.WebSearchConfig{
		Enabled:   true,
		Source:    config.WebSearchSourceProvider,
		TimeRange: "month",
		Providers: []config.WebSearchProviderConfig{
			{ID: config.WebSearchProviderSearXNG, Enabled: true, Endpoint: server.URL},
		},
	})
	out, err := tool.Execute(context.Background(), []byte(`{"query": "searx", "search_engines": ["google", "bing"]}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "SearXNG Result") || !strings.Contains(out, "SearXNG") {
		t.Fatalf("expected SearXNG result, got: %s", out)
	}
}

// TestWebSearchTool_ProviderOnlyWithoutConfig 验证仅直连模式没有配置来源时
// 返回可操作的提示，而不是静默失败。
func TestWebSearchTool_ProviderOnlyWithoutConfig(t *testing.T) {
	tool := newWebSearchToolWithConfig(config.WebSearchConfig{
		Enabled: true,
		Source:  config.WebSearchSourceProvider,
	})
	out, err := tool.Execute(context.Background(), []byte(`{"query": "anything"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "No direct search provider configured") {
		t.Fatalf("expected actionable provider notice, got: %s", out)
	}
}

// TestBuildProviderParamAttempts 验证降参顺序与 LobeHub 一致：
// 全参数 → 去掉 searchEngines → 清空全部高级参数。
func TestBuildProviderParamAttempts(t *testing.T) {
	attempts := buildProviderParamAttempts([]string{"news"}, []string{"google"}, "week")
	if len(attempts) != 3 {
		t.Fatalf("expected 3 attempts, got %d: %+v", len(attempts), attempts)
	}
	if len(attempts[1].engines) != 0 || len(attempts[1].categories) != 1 || attempts[1].timeRange != "week" {
		t.Fatalf("second attempt must only drop engines: %+v", attempts[1])
	}
	if len(attempts[2].categories) != 0 || len(attempts[2].engines) != 0 || attempts[2].timeRange != "" {
		t.Fatalf("third attempt must drop all params: %+v", attempts[2])
	}
}

// TestWebSearchTool_ZeroResultParamFallback 复刻 LobeHub 的零结果降参顺序：
// 先带分类、引擎与时间范围；为空时去掉引擎；仍为空时清空全部高级参数后再取结果。
func TestWebSearchTool_ZeroResultParamFallback(t *testing.T) {
	call := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		_, hasTopic := body["topic"]
		_, hasTimeRange := body["time_range"]
		switch call {
		case 1:
			if body["topic"] != "news" || body["time_range"] != "week" {
				t.Errorf("initial attempt must keep category/time filters: %+v", body)
			}
		case 2:
			if body["topic"] != "news" {
				t.Errorf("second attempt should keep categories: %+v", body)
			}
			if body["time_range"] != "week" {
				t.Errorf("second attempt should keep time range: %+v", body)
			}
		case 3:
			if hasTopic || hasTimeRange {
				t.Errorf("third attempt must drop all optional params: %+v", body)
			}
		default:
			t.Errorf("unexpected extra request %d", call)
		}

		w.Header().Set("Content-Type", "application/json")
		if call < 3 {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "Fallback Result", "url": "https://example.com/fallback", "content": "found after dropping filters"},
			},
		})
	}))
	defer server.Close()

	tool := newWebSearchToolWithConfig(config.WebSearchConfig{
		Enabled: true,
		Source:  config.WebSearchSourceProvider,
		Providers: []config.WebSearchProviderConfig{
			{ID: config.WebSearchProviderTavily, Enabled: true, APIKey: "key", Endpoint: server.URL},
		},
	})
	out, err := tool.Execute(context.Background(), []byte(`{
		"query": "fallback",
		"categories": ["news"],
		"search_engines": ["google"],
		"time_range": "week"
	}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Fallback Result") {
		t.Fatalf("expected result after dropping optional params, got: %s", out)
	}
	if call != 3 {
		t.Fatalf("expected 3 attempts, got %d", call)
	}
}

// TestWebSearchTool_AllProvidersEmpty 验证所有来源成功但为空时返回空结果，
// 而不是误报为「全部来源失败」。
func TestWebSearchTool_AllProvidersEmpty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()

	tool := newWebSearchToolWithConfig(config.WebSearchConfig{
		Enabled: true,
		Source:  config.WebSearchSourceProvider,
		Providers: []config.WebSearchProviderConfig{
			{ID: config.WebSearchProviderTavily, Enabled: true, APIKey: "key", Endpoint: server.URL},
		},
	})
	out, err := tool.Execute(context.Background(), []byte(`{"query": "nothing"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "No relevant web search results found") {
		t.Fatalf("expected empty-result response, got: %s", out)
	}
	if strings.Contains(out, "Direct search failed") {
		t.Fatalf("empty results must not be reported as provider failure: %s", out)
	}
}

// TestWebSearchTool_AdditionalProviders 覆盖 LobeHub 对齐后新增的 5 个来源，
// 校验端点、鉴权方式、时间/分类参数与响应解析。
func TestWebSearchTool_AdditionalProviders(t *testing.T) {
	const apiKey = "provider" + "-test-key"

	tests := []struct {
		name      string
		provider  string
		timeRange string
		query     string
		response  string
		assert    func(t *testing.T, r *http.Request, body map[string]any)
		want      string
	}{
		{
			name:      "deepseek",
			provider:  config.WebSearchProviderDeepSeek,
			timeRange: "week",
			response: `{"results":[{"title":"DeepSeek Result","url":"https://example.com/ds",
				"snippet":"ds snippet","summary":"ds summary","site_name":"Example","date":"2026-11-01T00:00:00+00:00"}]}`,
			assert: func(t *testing.T, r *http.Request, body map[string]any) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+apiKey {
					t.Errorf("unexpected deepseek request: %s %q", r.Method, r.Header.Get("Authorization"))
				}
				// 官方契约：count 而不是 max_results，时间范围写进 query 的 after: 算子。
				if body["count"] == nil {
					t.Errorf("deepseek body missing count: %+v", body)
				}
				query, _ := body["query"].(string)
				if !strings.Contains(query, "hello") || !strings.Contains(query, "after:") {
					t.Errorf("week must append an after: operator, got %q", query)
				}
			},
			want: "DeepSeek Result",
		},
		{
			name:      "search1api",
			provider:  config.WebSearchProviderSearch1API,
			timeRange: "week",
			response: `{"results":[{"success":true,"data":{"results":[
				{"title":"Search1API Result","link":"https://example.com/s1","content":"s1 content"}]}}]}`,
			assert: func(t *testing.T, r *http.Request, body map[string]any) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+apiKey {
					t.Errorf("unexpected search1api request: %s %q", r.Method, r.Header.Get("Authorization"))
				}
				items, ok := body["__array"].([]any)
				if !ok || len(items) != 1 {
					t.Fatalf("search1api body must be a one-item array: %+v", body)
				}
				item, _ := items[0].(map[string]any)
				if item["time_range"] != "month" {
					t.Errorf("week must map to month for search1api, got %+v", item)
				}
			},
			want: "Search1API Result",
		},
		{
			name:     "jina",
			provider: config.WebSearchProviderJina,
			response: `{"data":[{"title":"Jina Result","url":"https://example.com/jina","description":"jina content"}]}`,
			assert: func(t *testing.T, r *http.Request, body map[string]any) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+apiKey {
					t.Errorf("unexpected jina request: %s %q", r.Method, r.Header.Get("Authorization"))
				}
				if r.Header.Get("X-Respond-With") != "no-content" {
					t.Errorf("jina must set X-Respond-With=no-content")
				}
				if body["q"] == "" {
					t.Errorf("jina body missing q: %+v", body)
				}
			},
			want: "Jina Result",
		},
		{
			name:      "firecrawl",
			provider:  config.WebSearchProviderFirecrawl,
			timeRange: "day",
			response:  `{"data":{"web":[{"title":"Firecrawl Result","url":"https://example.com/fc","description":"fc content"}],"news":[]}}`,
			assert: func(t *testing.T, r *http.Request, body map[string]any) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+apiKey {
					t.Errorf("unexpected firecrawl request: %s %q", r.Method, r.Header.Get("Authorization"))
				}
				if body["tbs"] != "qdr:d" {
					t.Errorf("day must map to qdr:d, got %+v", body["tbs"])
				}
			},
			want: "Firecrawl Result",
		},
		{
			name:     "kagi",
			provider: config.WebSearchProviderKagi,
			response: `{"data":[{"title":"Kagi Result","url":"https://example.com/kagi","snippet":"kagi content"}]}`,
			assert: func(t *testing.T, r *http.Request, body map[string]any) {
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bot "+apiKey {
					t.Errorf("unexpected kagi request: %s %q", r.Method, r.Header.Get("Authorization"))
				}
				if r.URL.Query().Get("limit") == "" || r.URL.Query().Get("q") == "" {
					t.Errorf("kagi query missing q/limit: %s", r.URL.RawQuery)
				}
			},
			want: "Kagi Result",
		},
		{
			name:      "anspire",
			provider:  config.WebSearchProviderAnspire,
			timeRange: "month",
			response:  `{"results":[{"title":"Anspire Result","url":"https://example.com/anspire","content":"anspire content"}]}`,
			assert: func(t *testing.T, r *http.Request, body map[string]any) {
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+apiKey {
					t.Errorf("unexpected anspire request: %s %q", r.Method, r.Header.Get("Authorization"))
				}
				query := r.URL.Query()
				if query.Get("mode") != "0" || query.Get("top_k") == "" {
					t.Errorf("anspire missing mode/top_k: %s", r.URL.RawQuery)
				}
				if query.Get("FromTime") == "" || query.Get("ToTime") == "" {
					t.Errorf("month must produce FromTime/ToTime: %s", r.URL.RawQuery)
				}
			},
			want: "Anspire Result",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := map[string]any{}
				if r.Method == http.MethodPost {
					var raw any
					if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
						t.Fatalf("decode body: %v", err)
					}
					if arr, ok := raw.([]any); ok {
						body["__array"] = arr
						if len(arr) > 0 {
							if first, ok := arr[0].(map[string]any); ok {
								for key, value := range first {
									body[key] = value
								}
							}
						}
					} else if obj, ok := raw.(map[string]any); ok {
						body = obj
					}
				}
				tc.assert(t, r, body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()

			tool := newWebSearchToolWithConfig(config.WebSearchConfig{
				Enabled:   true,
				Source:    config.WebSearchSourceProvider,
				TimeRange: tc.timeRange,
				Providers: []config.WebSearchProviderConfig{
					{ID: tc.provider, Enabled: true, APIKey: apiKey, Endpoint: server.URL},
				},
			})
			out, err := tool.Execute(context.Background(), []byte(`{"query": "hello", "max_results": 3}`))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("expected %q in output, got: %s", tc.want, out)
			}
		})
	}
}
