package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
)

// pngMagic 是最小 PNG 头，用于让 http.DetectContentType 判定为 image/png。
var pngMagic = []byte("\x89PNG\r\n\x1a\n")

func newImageTestServer(t *testing.T, handler func(body map[string]any) (status int, resp string)) (*httptest.Server, *map[string]any, *string) {
	t.Helper()
	var gotBody map[string]any
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		status, resp := handler(gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return srv, &gotBody, &gotPath
}

// TestImageClient_GenerateImages 验证独立图片端点的主路径：
// 请求打到 /images/generations，gpt-image 系列不带 response_format，
// 响应里的 b64_json 被转成可落盘的 data URL。
func TestImageClient_GenerateImages(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(append(pngMagic, []byte("payload")...))
	srv, gotBody, gotPath := newImageTestServer(t, func(body map[string]any) (int, string) {
		return http.StatusOK, `{"data":[{"b64_json":"` + b64 + `","revised_prompt":"a cat"}]}`
	})

	client := NewImageClient(Config{BaseURL: srv.URL + "/v1", APIKey: "test-key", Model: "gpt-image-1"})
	blocks, err := client.GenerateImages(context.Background(), "a cat")
	if err != nil {
		t.Fatalf("GenerateImages: %v", err)
	}
	if *gotPath != "/v1/images/generations" {
		t.Errorf("path = %q", *gotPath)
	}
	body := *gotBody
	if body["model"] != "gpt-image-1" || body["prompt"] != "a cat" {
		t.Errorf("body = %+v", body)
	}
	if _, ok := body["response_format"]; ok {
		t.Errorf("gpt-image 不应带 response_format: %+v", body)
	}
	if len(blocks) != 1 {
		t.Fatalf("blocks = %+v", blocks)
	}
	if !strings.HasPrefix(blocks[0].DataURL, "data:image/png;base64,") {
		t.Errorf("dataURL = %q", blocks[0].DataURL)
	}
}

// TestImageClient_DallEAsksForBase64 验证 DALL·E 系列显式要求 b64_json，
// 否则官方端点默认返回 url，MVP 无法落盘。
func TestImageClient_DallEAsksForBase64(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(append(pngMagic, []byte("x")...))
	srv, gotBody, _ := newImageTestServer(t, func(body map[string]any) (int, string) {
		return http.StatusOK, `{"data":[{"b64_json":"` + b64 + `"}]}`
	})
	client := NewImageClient(Config{BaseURL: srv.URL, APIKey: "test-key", Model: "dall-e-3"})
	if _, err := client.GenerateImages(context.Background(), "a dog"); err != nil {
		t.Fatalf("GenerateImages: %v", err)
	}
	if (*gotBody)["response_format"] != "b64_json" {
		t.Errorf("dall-e 应要求 b64_json: %+v", *gotBody)
	}
}

// TestImageClient_ErrorStatus 验证非 2xx 返回结构化 APIError，不吞状态码。
func TestImageClient_ErrorStatus(t *testing.T) {
	srv, _, _ := newImageTestServer(t, func(body map[string]any) (int, string) {
		return http.StatusBadRequest, `{"error":{"message":"bad prompt","type":"invalid_request_error"}}`
	})
	client := NewImageClient(Config{BaseURL: srv.URL, APIKey: "test-key", Model: "gpt-image-1"})
	_, err := client.GenerateImages(context.Background(), "x")
	if err == nil {
		t.Fatal("期望错误")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("err 类型 = %T", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest {
		t.Errorf("StatusCode = %d", apiErr.StatusCode)
	}
}

// TestImageClient_ChatRejected 验证纯图片模型拒绝作为对话模型使用。
func TestImageClient_ChatRejected(t *testing.T) {
	client := NewImageClient(Config{BaseURL: "https://example.com/v1", Model: "gpt-image-1"})
	if _, err := client.Chat(context.Background(), nil, nil); err == nil {
		t.Fatal("纯图片模型的 Chat 应报错")
	}
}

// TestNewProvider_ImageGenerationRouting 验证工厂把纯图片模型路由到 ImageClient：
// 显式勾选或家族规则命中都应如此；普通对话模型（即使能出图）保持 Chat 客户端。
func TestNewProvider_ImageGenerationRouting(t *testing.T) {
	base := config.ModelConfig{APIKey: "k", BaseURL: "https://api.example.com/v1", Protocol: config.ProtocolOpenAI}
	cases := []struct {
		name string
		cfg  config.ModelConfig
		want bool
	}{
		{"family rule", withModel(base, "gpt-image-1"), true},
		{"explicit flag", func() config.ModelConfig { c := withModel(base, "custom-image"); c.ImageGeneration = true; return c }(), true},
		{"chat model", withModel(base, "gpt-4o"), false},
		{"chat model with image output", func() config.ModelConfig {
			c := withModel(base, "gemini-2.5-flash-image")
			c.SupportsImageOutput = true
			return c
		}(), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := NewProvider(c.cfg, nil)
			_, isImage := client.(*ImageClient)
			if isImage != c.want {
				t.Fatalf("NewProvider 是否 ImageClient = %v, want %v (type %T)", isImage, c.want, client)
			}
			_, implements := client.(loop.ImageGenerator)
			if implements != c.want {
				t.Fatalf("是否实现 ImageGenerator = %v, want %v", implements, c.want)
			}
		})
	}
}

func withModel(cfg config.ModelConfig, model string) config.ModelConfig {
	cfg.ModelName = model
	return cfg
}
