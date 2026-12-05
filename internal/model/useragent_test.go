package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// 所有对外请求都必须带自己的 UA，不能落到 net/http 默认的 Go-http-client。
//
// 背景（用户报障「请求会话的 UA 是 go 默认的，需要改成我们自己的」）：
// 修复前只有插件图标下载设了 UA，模型请求与模型列表拉取都是 Go 默认值。
func TestUserAgentOnModelRequests(t *testing.T) {
	want := config.AppName + "/" + config.AppVersion

	t.Run("list remote models (openai)", func(t *testing.T) {
		var gotUA string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUA = r.Header.Get("User-Agent")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		}))
		defer srv.Close()

		if _, err := ListRemoteModels(context.Background(), config.ModelConfig{
			BaseURL: srv.URL, APIKey: "k", Protocol: "openai",
		}); err != nil {
			t.Fatalf("ListRemoteModels: %v", err)
		}
		if gotUA != want {
			t.Fatalf("openai models UA = %q, want %q", gotUA, want)
		}
	})

	t.Run("list remote models (anthropic)", func(t *testing.T) {
		var gotUA string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUA = r.Header.Get("User-Agent")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		}))
		defer srv.Close()

		if _, err := ListRemoteModels(context.Background(), config.ModelConfig{
			BaseURL: srv.URL, APIKey: "k", Protocol: "anthropic",
		}); err != nil {
			t.Fatalf("ListRemoteModels: %v", err)
		}
		if gotUA != want {
			t.Fatalf("anthropic models UA = %q, want %q", gotUA, want)
		}
	})
}

// TestUserAgentIsNotGoDefault 守住最容易回归的点：UA 里不能出现 Go 默认值。
func TestUserAgentIsNotGoDefault(t *testing.T) {
	ua := config.UserAgent()
	if ua == "" {
		t.Fatal("UserAgent() 不能为空")
	}
	if strings.Contains(strings.ToLower(ua), "go-http-client") {
		t.Fatalf("UA 退回了 net/http 默认值: %q", ua)
	}
	if !strings.HasPrefix(ua, config.AppName+"/") {
		t.Fatalf("UA 必须以产品名开头: %q", ua)
	}
}
