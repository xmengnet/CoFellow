package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// 本文件回归协议探测：命中判定与「不误报」的边界。
//
// 探测的难点全在状态码语义：
//   - 404/405/501 才是「这个协议不存在」；
//   - 400/422 是「端点存在但请求参数不对」，算命中；
//   - 401/403 是「端点存在但 Key 不对」，既不能算命中也不能算不存在。
//
// 判错会直接让用户改错协议，所以每种状态码都要有断言。

// TestProbeProtocolHitsChatCompletions 断言 Chat Completions 优先命中。
func TestProbeProtocolHitsChatCompletions(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/v1/chat/completions" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	result := ProbeProtocol(context.Background(), server.URL+"/v1", "sk-test", "gpt-4o")
	if result.Protocol != config.ProtocolOpenAI {
		t.Fatalf("protocol = %q, want openai; detail=%v", result.Protocol, result.Detail)
	}
	if len(paths) == 0 || paths[0] != "/v1/chat/completions" {
		t.Errorf("首个探测应打 /v1/chat/completions，实得 %v", paths)
	}
}

// TestProbeProtocolHitsResponses 断言 Chat 404 后落到 Responses。
func TestProbeProtocolHitsResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/responses", "/v1/responses":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	result := ProbeProtocol(context.Background(), server.URL, "sk-test", "gpt-5.1")
	if result.Protocol != config.ProtocolResponses {
		t.Fatalf("protocol = %q, want responses; detail=%v", result.Protocol, result.Detail)
	}
}

// TestProbeProtocolHitsAnthropic 断言前两者 404 后落到 Anthropic（含 /v1 补齐）。
func TestProbeProtocolHitsAnthropic(t *testing.T) {
	var anthropicPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/messages") {
			anthropicPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	result := ProbeProtocol(context.Background(), server.URL, "sk-test", "claude-3-5-sonnet-20241022")
	if result.Protocol != config.ProtocolAnthropic {
		t.Fatalf("protocol = %q, want anthropic; detail=%v", result.Protocol, result.Detail)
	}
	if anthropicPath != "/v1/messages" {
		t.Errorf("Anthropic 探测路径 = %q, want /v1/messages", anthropicPath)
	}
}

// TestProbeProtocolBadRequestCountsAsHit 断言 400/422 算命中。
//
// 这类响应的含义是「端点认了路径，只是模型名或参数不对」——
// 正是「协议对但配置没填好」的典型场景，报不命中会把用户引到错误方向。
func TestProbeProtocolBadRequestCountsAsHit(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/chat/completions") {
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"error":{"message":"model not found"}}`))
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer server.Close()

			result := ProbeProtocol(context.Background(), server.URL, "sk", "unknown-model")
			if result.Protocol != config.ProtocolOpenAI {
				t.Fatalf("HTTP %d 应算命中，实得 %q; detail=%v", status, result.Protocol, result.Detail)
			}
		})
	}
}

// TestProbeProtocolAuthFailureIsNotHit 断言 401 不算命中但保留说明。
func TestProbeProtocolAuthFailureIsNotHit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer server.Close()

	result := ProbeProtocol(context.Background(), server.URL, "bad-key", "gpt-4o")
	if result.Protocol != "" {
		t.Fatalf("401 不应算命中，实得 %q", result.Protocol)
	}
	// 说明里必须点出「鉴权失败」，否则用户看到「三种协议都不通」会以为地址错了。
	all := result.ProbeSummary()
	if !strings.Contains(all, "鉴权") {
		t.Errorf("摘要未说明鉴权失败: %s", all)
	}
	if !strings.Contains(all, "三种协议均未通过") {
		t.Errorf("摘要缺少总结句: %s", all)
	}
}

// TestProbeProtocolAllNotFound 断言全 404 时返回空协议与逐项原因。
func TestProbeProtocolAllNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	result := ProbeProtocol(context.Background(), server.URL, "sk", "x")
	if result.Protocol != "" {
		t.Fatalf("protocol = %q, want empty", result.Protocol)
	}
	for _, protocol := range []string{
		config.ProtocolOpenAI, config.ProtocolResponses, config.ProtocolAnthropic,
	} {
		if result.Detail[protocol] == "" {
			t.Errorf("缺少 %s 的失败原因", protocol)
		}
	}
}

// TestProbeProtocolEmptyBaseURL 断言空地址不发请求。
func TestProbeProtocolEmptyBaseURL(t *testing.T) {
	result := ProbeProtocol(context.Background(), "  ", "sk", "x")
	if result.Protocol != "" {
		t.Fatalf("protocol = %q, want empty", result.Protocol)
	}
	if result.Detail["all"] == "" {
		t.Error("空地址应给出说明")
	}
}

// TestProbeProtocolSendsAnthropicHeaders 断言 Anthropic 探测用 x-api-key 而不是 Bearer。
func TestProbeProtocolSendsAnthropicHeaders(t *testing.T) {
	var gotKey, gotVersion, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/messages") {
			gotKey = r.Header.Get("x-api-key")
			gotVersion = r.Header.Get("anthropic-version")
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	_ = ProbeProtocol(context.Background(), server.URL, "sk-ant", "claude-3-5-sonnet-20241022")
	if gotKey != "sk-ant" {
		t.Errorf("x-api-key = %q", gotKey)
	}
	if gotVersion == "" {
		t.Error("缺少 anthropic-version 头")
	}
	if gotAuth != "" {
		t.Errorf("Anthropic 探测不应发 Authorization，实得 %q", gotAuth)
	}
}
