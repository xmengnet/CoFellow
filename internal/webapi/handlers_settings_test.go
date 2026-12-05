package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// TestWebServer_MemorySettings 验证记忆偏好的读写与热应用：
//   - 默认值：记忆开启、自动语义召回关闭；
//   - PATCH 只改 memory 段并立即作用到运行时；
//   - 空补丁/坏 JSON 返回 400。
func TestWebServer_MemorySettings(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	read := func() (enabled, semanticRecall bool) {
		t.Helper()
		resp, err := client.Get(ts.URL + "/api/settings/memory")
		if err != nil {
			t.Fatalf("GET /api/settings/memory: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET status = %d, want 200", resp.StatusCode)
		}
		var view struct {
			Enabled        bool `json:"enabled"`
			SemanticRecall bool `json:"semanticRecall"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&view); err != nil {
			t.Fatalf("decode memory settings: %v", err)
		}
		return view.Enabled, view.SemanticRecall
	}

	enabled, semanticRecall := read()
	if !enabled || semanticRecall {
		t.Fatalf("defaults = enabled:%v semanticRecall:%v, want true/false", enabled, semanticRecall)
	}

	// 关闭记忆并打开自动召回。
	body, _ := json.Marshal(map[string]any{"enabled": false, "semanticRecall": true})
	resp, err := client.Do(mustRequest(t, http.MethodPatch, ts.URL+"/api/settings/memory", body))
	if err != nil {
		t.Fatalf("PATCH memory settings: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH status = %d, want 200", resp.StatusCode)
	}

	enabled, semanticRecall = read()
	if enabled || !semanticRecall {
		t.Fatalf("after patch = enabled:%v semanticRecall:%v, want false/true", enabled, semanticRecall)
	}

	// 落盘与运行时都必须是新值，不能只改响应。
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.MemoryEnabled() || !cfg.MemorySemanticRecallEnabled() {
		t.Fatalf("disk config = enabled:%v semanticRecall:%v, want false/true",
			cfg.MemoryEnabled(), cfg.MemorySemanticRecallEnabled())
	}
	if server.runtime == nil || server.runtime.MemoryEnabled() {
		t.Fatalf("runtime memoryEnabled should be false after patch")
	}

	// 空补丁与坏 JSON 都拒绝，避免无意义写盘。
	resp, err = client.Do(mustRequest(t, http.MethodPatch, ts.URL+"/api/settings/memory", []byte(`{}`)))
	if err != nil {
		t.Fatalf("PATCH empty: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty patch status = %d, want 400", resp.StatusCode)
	}

	resp, err = client.Do(mustRequest(t, http.MethodPatch, ts.URL+"/api/settings/memory", []byte(`{oops`)))
	if err != nil {
		t.Fatalf("PATCH bad json: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad json status = %d, want 400", resp.StatusCode)
	}
}

// TestWebServer_GlobalModelCanClearReasoning 验证全局模型接口能显式清空档位。
//
// 换到没有思考档位的模型时，客户端需要传空串把旧档位清掉；用指针解码，
// 空串不再被当成「未提供」。
func TestWebServer_GlobalModelCanClearReasoning(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	set := func(body string) {
		t.Helper()
		resp, err := client.Do(mustRequest(t, http.MethodPost, ts.URL+"/api/models", []byte(body)))
		if err != nil {
			t.Fatalf("POST /api/models: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST status = %d, want 200", resp.StatusCode)
		}
	}

	set(`{"providerId":"deepseek","modelId":"deepseek-chat","reasoningLevel":"high"}`)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Selection.ReasoningLevel != "high" {
		t.Fatalf("reasoning = %q, want high", cfg.Selection.ReasoningLevel)
	}

	set(`{"providerId":"deepseek","modelId":"deepseek-reasoner","reasoningLevel":""}`)
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Selection.ReasoningLevel != "" {
		t.Fatalf("reasoning = %q, want empty after explicit clear", cfg.Selection.ReasoningLevel)
	}
	if cfg.Selection.ModelID != "deepseek-reasoner" {
		t.Fatalf("model = %q, want deepseek-reasoner", cfg.Selection.ModelID)
	}
}
