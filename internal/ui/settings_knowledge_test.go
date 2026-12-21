package ui

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/knowledge"
)

// withTempConfigHome 把 AppHome 指向临时目录，隔离配置文件读写。
func withTempConfigHome(t *testing.T) {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
}

// 「知识库」必须作为独立分区出现在导航里，并归属于 Agent 能力组。
func TestKnowledgeSettings_SectionRegistered(t *testing.T) {
	found := false
	for _, g := range settingsNavGroups() {
		for _, s := range g.Sections {
			if s.ID == SettingsSectionKnowledge {
				found = true
				if s.Label() != "知识库" {
					t.Errorf("label = %q, want 知识库", s.Label())
				}
			}
		}
	}
	if !found {
		t.Fatal("SettingsSectionKnowledge must be registered in the nav")
	}
}

// 草稿应按实际生效值预填：缺省回落到内置默认，不留给用户空框。
func TestKnowledgeSettings_UIStatePrefillsDefaults(t *testing.T) {
	withTempConfigHome(t)
	cfg := config.DefaultConfig()
	st := newKnowledgeSettingsUIState(cfg)

	if st.ChunkSize != strconv.Itoa(knowledge.DefaultChunkSize) {
		t.Errorf("ChunkSize = %q, want %d", st.ChunkSize, knowledge.DefaultChunkSize)
	}
	if st.TopK != strconv.Itoa(knowledge.DefaultTopK) {
		t.Errorf("TopK = %q, want %d", st.TopK, knowledge.DefaultTopK)
	}
	if st.ChunkStrategy != knowledge.DefaultChunkStrategy {
		t.Errorf("ChunkStrategy = %q, want %q", st.ChunkStrategy, knowledge.DefaultChunkStrategy)
	}
	if st.RerankPath != "/rerank" {
		t.Errorf("RerankPath = %q, want /rerank", st.RerankPath)
	}
}

// 非法参数必须留在页内提示且不写盘。
func TestKnowledgeSettings_SaveRejectsInvalid(t *testing.T) {
	withTempConfigHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionKnowledge)
	d := &app.SettingsDraft.KnowledgeUI
	d.ChunkSize = "10" // < 64
	app.SaveKnowledgeGlobalSettings()

	if !d.SaveIsError || !strings.Contains(d.SaveMessage, "分块") {
		t.Fatalf("expected chunk validation error, got %q (err=%v)", d.SaveMessage, d.SaveIsError)
	}
	cfg, _ := config.LoadConfig()
	if cfg != nil && cfg.Knowledge.DefaultChunkSize == 10 {
		t.Fatal("invalid value must not be persisted")
	}
}

// 合法参数保存后：写盘 + 热应用到服务（建库默认值、重排器）。
func TestKnowledgeSettings_SavePersistsAndHotApplies(t *testing.T) {
	withTempConfigHome(t)
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	app.OpenSettings(SettingsSectionKnowledge)
	d := &app.SettingsDraft.KnowledgeUI
	d.ChunkSize = "512"
	d.ChunkOverlap = "64"
	d.TopK = "9"
	d.Threshold = "0.3"
	d.ChunkStrategy = "delimiter"
	d.RerankModel = "bge-reranker-v2-m3"

	app.SaveKnowledgeGlobalSettings()
	if d.SaveIsError {
		t.Fatalf("unexpected save error: %s", d.SaveMessage)
	}

	cfg, _ := config.LoadConfig()
	if cfg.Knowledge.DefaultChunkSize != 512 || cfg.Knowledge.DefaultTopK != 9 || cfg.Knowledge.RerankModel != "bge-reranker-v2-m3" {
		t.Fatalf("config not persisted: %+v", cfg.Knowledge)
	}
	// 热应用：建库默认值生效于服务。
	base, err := svc.CreateBase(context.Background(), "新库", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if base.ChunkSize != 512 || base.TopK != 9 || base.ChunkOverlap != 64 {
		t.Errorf("new base should adopt saved defaults, got chunk=%d topk=%d overlap=%d",
			base.ChunkSize, base.TopK, base.ChunkOverlap)
	}
	if svc.Reranker() == nil {
		t.Error("reranker should be hot-applied after saving rerank model")
	}
}

// 关闭嵌入只清空嵌入相关字段，不能连累重排模型与默认参数。
func TestKnowledgeSettings_ClearEmbeddingPreservesOthers(t *testing.T) {
	withTempConfigHome(t)
	cfg := config.DefaultConfig()
	cfg.Knowledge.Model = "text-embedding-3-small"
	cfg.Knowledge.ProviderID = "p1"
	cfg.Knowledge.RerankModel = "bge-reranker"
	cfg.Knowledge.DefaultChunkSize = 700
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionKnowledge)
	app.ClearKnowledgeEmbeddingSettings()

	got, _ := config.LoadConfig()
	if got.Knowledge.Model != "" || got.Knowledge.ProviderID != "" {
		t.Errorf("embedding fields should be cleared: %+v", got.Knowledge)
	}
	if got.Knowledge.RerankModel != "bge-reranker" || got.Knowledge.DefaultChunkSize != 700 {
		t.Errorf("rerank/defaults must be preserved: %+v", got.Knowledge)
	}
}

// 分区能渲染出关键分组，不 panic。
func TestKnowledgeSettings_RendersGroups(t *testing.T) {
	withTempConfigHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionKnowledge)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	for _, want := range []string{"知识库", "嵌入模型", "重排模型", "默认分块参数", "存储与索引"} {
		if !strings.Contains(joined, want) {
			t.Errorf("settings knowledge page missing %q; got: %s", want, joined)
		}
	}
}
