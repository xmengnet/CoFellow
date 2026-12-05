package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// TestWatchConfigAppliesExternalRewrite 端到端验证用户需求：
// 外部工具直接改写 ~/.cofellow/config.json 后，运行中的 Runtime 自动换模型，
// 不需要重启进程。
func TestWatchConfigAppliesExternalRewrite(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "ext", Name: "Ext", Protocol: "openai",
		BaseURL: "https://old.invalid/v1", APIKey: "old-key",
		Models: []config.ModelSpec{{ID: "old-model", ContextWindow: 64000}},
	}}
	cfg.Selection = config.Selection{ProviderID: "ext", ModelID: "old-model"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	var mu sync.Mutex
	var applied []string
	rt.WatchConfig(ctx, 20*time.Millisecond, func(next *config.AppConfig) {
		mu.Lock()
		applied = append(applied, next.Model.ModelName)
		mu.Unlock()
	})

	// 等监听器基线对齐。
	time.Sleep(120 * time.Millisecond)

	// 像 Magpie 插件那样**直接改写**文件（不走任何进程内 API）。
	rewritten := config.DefaultConfig()
	rewritten.Providers = []config.ProviderConfig{{
		ID: "ext", Name: "Ext", Protocol: "openai",
		BaseURL: "https://old.invalid/v1", APIKey: "old-key",
		Models: []config.ModelSpec{
			{ID: "old-model", ContextWindow: 64000},
			{ID: "new-model", ContextWindow: 200000},
		},
	}}
	rewritten.Selection = config.Selection{ProviderID: "ext", ModelID: "new-model"}
	data, err := json.MarshalIndent(rewritten, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.json"), data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(applied)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(applied) == 0 {
		t.Fatal("external config rewrite was not picked up")
	}
	if applied[0] != "new-model" {
		t.Fatalf("applied model = %q, want new-model", applied[0])
	}

	// Runtime 内部状态也必须真的换了（不只是通知）。
	rt.TurnLoop.GetModel()
	if got := rt.Config.Model.ModelName; got != "new-model" {
		t.Fatalf("runtime model = %q, want new-model", got)
	}
	prov, mod := rt.TurnLoop.ModelIdentity()
	if prov != "ext" || !strings.Contains(mod, "new-model") {
		t.Fatalf("turn loop identity = %q/%q, want ext/new-model", prov, mod)
	}
}

// TestWatchConfigAppliesMagpieProviderWrite 模拟 Magpie agent 插件的真实写入：
// 只新增 provider.magpie 一条、改 selection 与 model 段，不碰用户已有的 provider。
// 验证：切换后运行时用 magpie 的模型；卸载（删掉该条并恢复 selection）后回到原模型。
func TestWatchConfigAppliesMagpieProviderWrite(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	path := filepath.Join(home, "config.json")
	base := `{
  "model": {
    "baseUrl": "https://old.invalid/v1", "apiKey": "old", "modelName": "old-model", "providerId": "ext"
  },
  "provider": {
    "ext": {
      "name": "Ext", "protocol": "openai", "baseUrl": "https://old.invalid/v1", "apiKey": "old",
      "enabled": true,
      "models": { "old-model": { "contextWindow": 64000 } }
    }
  },
  "selection": { "providerId": "ext", "modelId": "old-model" }
}`
	if err := os.WriteFile(path, []byte(base), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	var mu sync.Mutex
	var applied []string
	rt.WatchConfig(ctx, 20*time.Millisecond, func(next *config.AppConfig) {
		mu.Lock()
		applied = append(applied, next.Model.ModelName)
		mu.Unlock()
	})
	time.Sleep(120 * time.Millisecond)

	waitApplied := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			got := append([]string(nil), applied...)
			mu.Unlock()
			for _, m := range got {
				if m == want {
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("config change to %q was not applied; applied=%v", want, applied)
	}

	// Magpie 接管的写法：新增 provider.magpie，selection 指向它，model 段同步。
	wired := `{
  "model": {
    "baseUrl": "http://127.0.0.1:3499/v1", "apiKey": "mk", "modelName": "deepseek/deepseek-chat",
    "providerId": "magpie", "protocol": "openai", "contextWindow": 128000, "maxOutputTokens": 8192
  },
  "provider": {
    "ext": {
      "name": "Ext", "protocol": "openai", "baseUrl": "https://old.invalid/v1", "apiKey": "old",
      "enabled": true,
      "models": { "old-model": { "contextWindow": 64000 } }
    },
    "magpie": {
      "name": "magpie", "protocol": "openai", "baseUrl": "http://127.0.0.1:3499/v1", "apiKey": "mk",
      "enabled": true,
      "models": { "deepseek/deepseek-chat": { "name": "DeepSeek Chat", "contextWindow": 128000 } }
    }
  },
  "selection": { "providerId": "magpie", "modelId": "deepseek/deepseek-chat", "reasoningLevel": "high" }
}`
	if err := os.WriteFile(path, []byte(wired), 0o600); err != nil {
		t.Fatal(err)
	}
	waitApplied("deepseek/deepseek-chat")

	// 用户自己的 provider 必须还在（插件没有覆盖整个 provider 列表）。
	loaded, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig after wire: %v", err)
	}
	if _, ok := loaded.FindProvider("ext"); !ok {
		t.Fatal("user provider ext disappeared after magpie wire")
	}
	if loaded.Selection.ProviderID != "magpie" {
		t.Fatalf("selection = %+v, want magpie", loaded.Selection)
	}
	if prov, mod := rt.TurnLoop.ModelIdentity(); prov != "magpie" || mod != "deepseek/deepseek-chat" {
		t.Fatalf("turn loop identity = %q/%q", prov, mod)
	}

	// 卸载：删掉 provider.magpie，selection/model 恢复原值。
	if err := os.WriteFile(path, []byte(base), 0o600); err != nil {
		t.Fatal(err)
	}
	waitApplied("old-model")
	if prov := rt.Config.Model.ProviderID; prov != "ext" {
		t.Fatalf("runtime provider = %q, want ext after unwire", prov)
	}
}
