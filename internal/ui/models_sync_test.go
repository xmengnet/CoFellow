package ui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// TestFetchProviderModelsAlignsWithRemote 验证「获取模型列表」以远端目录为准：
// 按远端顺序重排、保留下架前的本地元数据、移除上游已下架的模型。
func TestFetchProviderModelsAlignsWithRemote(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[
			{"id":"alpha","context_length":200000,"max_output_tokens":64000},
			{"id":"beta","context_length":100000,"max_output_tokens":32000},
			{"id":"gamma"}
		]}`))
	}))
	defer srv.Close()

	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(config.DefaultConfig(), "/tmp", "guarded")
	app.SettingsDraft.Providers = append(app.SettingsDraft.Providers, config.ProviderConfig{
		ID:       "custom-sync",
		Name:     "同步测试",
		Protocol: "openai",
		BaseURL:  srv.URL,
		Models: []config.ModelSpec{
			// 本地顺序与远端相反；alpha 的上下文是用户手改值。
			{ID: "gamma", Name: "本地 Gamma", ContextWindow: 12345},
			{ID: "alpha", ContextWindow: 999999},
			{ID: "removed-model", ContextWindow: 4096},
		},
	})
	app.SettingsDraft.SelectedProviderID = "custom-sync"
	app.SettingsDraft.Selection = config.Selection{
		ProviderID: "custom-sync",
		ModelID:    "removed-model",
	}

	app.FetchProviderModels("custom-sync")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		loading, success, message := app.SettingsFetchState()
		if loading {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if !success {
			t.Fatalf("fetch failed: %s", message)
		}
		break
	}

	app.mu.Lock()
	p := app.SettingsDraft.ProviderByID("custom-sync")
	models := append([]config.ModelSpec(nil), p.Models...)
	selected := app.SettingsDraft.Selection.ModelID
	app.mu.Unlock()

	wantIDs := []string{"alpha", "beta", "gamma"}
	if len(models) != len(wantIDs) {
		t.Fatalf("expected %d models, got %+v", len(wantIDs), models)
	}
	for i, id := range wantIDs {
		if models[i].ID != id {
			t.Fatalf("model[%d]: want %q, got %q (all=%+v)", i, id, models[i].ID, models)
		}
	}
	if models[1].ContextWindow != 100000 || models[1].MaxOutputTokens != 32000 {
		t.Fatalf("new model metadata not imported: %+v", models[1])
	}
	if models[2].Name != "本地 Gamma" || models[2].ContextWindow != 12345 {
		t.Fatalf("existing model metadata must be preserved: %+v", models[2])
	}
	if models[0].ContextWindow != 999999 {
		t.Fatalf("hand-edited context must not be overwritten: %+v", models[0])
	}
	if selected != "alpha" {
		t.Fatalf("selection must fall back to the first model, got %q", selected)
	}
}
