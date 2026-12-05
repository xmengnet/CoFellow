package agent

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/knowledge"
)

// knowledgeCreateDefaults 应把配置里的建库默认参数原样映射到 knowledge.CreateDefaults。
func TestKnowledgeCreateDefaults_MapsConfig(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Knowledge.DefaultChunkSize = 512
	cfg.Knowledge.DefaultChunkOverlap = 64
	cfg.Knowledge.DefaultTopK = 9
	cfg.Knowledge.DefaultThreshold = 0.25
	cfg.Knowledge.ChunkStrategy = "delimiter"
	cfg.Knowledge.ChunkSeparator = "---"

	d := knowledgeCreateDefaults(cfg)
	if d.ChunkSize != 512 || d.ChunkOverlap != 64 || d.TopK != 9 {
		t.Errorf("mapping mismatch: %+v", d)
	}
	if d.Threshold != 0.25 || d.Strategy != "delimiter" || d.Separator != "---" {
		t.Errorf("mapping mismatch: %+v", d)
	}
}

// 未配置重排模型时返回 nil；配置后返回非 nil。
func TestKnowledgeRerankerFromConfig(t *testing.T) {
	cfg := config.DefaultConfig()
	if knowledgeRerankerFromConfig(cfg) != nil {
		t.Error("expected nil reranker when no model configured")
	}
	cfg.Knowledge.RerankModel = "bge-reranker-v2-m3"
	cfg.Knowledge.BaseURL = "http://127.0.0.1:9/v1"
	r := knowledgeRerankerFromConfig(cfg)
	if r == nil {
		t.Fatal("expected non-nil reranker when model configured")
	}
	if r.ModelID() != "bge-reranker-v2-m3" {
		t.Errorf("ModelID = %q", r.ModelID())
	}
	_ = knowledge.Reranker(r)
}
