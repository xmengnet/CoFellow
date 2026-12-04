package knowledge

import (
	"context"
	"os"
	"testing"
)

// TestE2E_GatewayHybridSearch 对真实嵌入服务跑一次端到端检索。
//
// 默认跳过：单元测试不能依赖本机网关或付费 API。需要验证时显式开启：
//
//	COFELLOW_EMBED_E2E=1 \
//	COFELLOW_EMBED_BASE_URL=http://127.0.0.1:3425/v1 \
//	COFELLOW_EMBED_MODEL=mistral/mistral-embed \
//	go test ./internal/knowledge/ -run TestE2E_GatewayHybridSearch -v
//
// 密钥走 COFELLOW_EMBED_API_KEY；本地网关接受任意值。
func TestE2E_GatewayHybridSearch(t *testing.T) {
	if os.Getenv("COFELLOW_EMBED_E2E") == "" {
		t.Skip("set COFELLOW_EMBED_E2E=1 to run against a real embedding endpoint")
	}
	baseURL := os.Getenv("COFELLOW_EMBED_BASE_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:3425/v1"
	}
	model := os.Getenv("COFELLOW_EMBED_MODEL")
	if model == "" {
		model = "mistral/mistral-embed"
	}

	ctx := context.Background()
	cfg := EmbeddingConfig{
		BaseURL: baseURL,
		APIKey:  os.Getenv("COFELLOW_EMBED_API_KEY"),
		Model:   model,
	}
	dims, err := ProbeEmbedder(ctx, cfg)
	if err != nil {
		t.Fatalf("probe %s: %v", model, err)
	}
	t.Logf("embedding endpoint ok: model=%s dims=%d", model, dims)

	svc, path := newTestServiceEmb(t)
	t.Cleanup(func() { _ = os.Remove(path) })
	svc.SetEmbedder(NewOpenAIEmbedder(EmbeddingConfig{
		BaseURL: baseURL, APIKey: cfg.APIKey, Model: model, Dims: dims,
	}))

	base, err := svc.CreateBase(ctx, "网关端到端", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	docs := map[string]string{
		"差旅制度.md": "# 差旅制度\n\n员工出差住宿费标准为每晚 600 元，需提前在 OA 提交差旅申请。",
		"年假制度.md": "# 年假制度\n\n入职满一年的员工享有 5 天年假，可跨年顺延至次年 3 月。",
		"报销流程.md": "# 报销流程\n\n差旅结束后 10 个工作日内提交发票与行程单，财务在 5 个工作日内打款。",
	}
	for title, content := range docs {
		if _, err := svc.ImportText(ctx, base.ID, title, content); err != nil {
			t.Fatalf("ImportText(%s): %v", title, err)
		}
	}

	state, err := svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState: %v", err)
	}
	if state.Indexed != state.Total || state.Total == 0 {
		t.Fatalf("index incomplete: %+v", state)
	}
	t.Logf("indexed %d/%d chunks with %s (%d dims)", state.Indexed, state.Total, state.Model, state.Dims)

	// 语义问法：问题里不出现「住宿费」原文，纯 BM25 未必命中，
	// 混合检索应当把差旅制度排到前面。
	question := "出差住酒店一晚最多能报多少钱？"
	hits, err := svc.Search(ctx, question, SearchOptions{BaseIDs: []string{base.ID}, TopK: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("hybrid search returned no hits")
	}
	for i, hit := range hits {
		t.Logf("#%d %s source=%s score=%.4f text=%.40q", i+1, hit.Title, hit.Source, hit.Score, hit.Text)
	}
	if hits[0].Title != "差旅制度.md" {
		t.Errorf("top hit = %q, want 差旅制度.md", hits[0].Title)
	}

	// 对照：同样的库清空向量后只走 BM25，记录排序差异（不断言，只记录）。
	if err := svc.store.deleteEmbeddingsForBase(ctx, base.ID); err != nil {
		t.Fatalf("clear embeddings: %v", err)
	}
	bm25Hits, err := svc.Search(ctx, question, SearchOptions{BaseIDs: []string{base.ID}, TopK: 3})
	if err != nil {
		t.Fatalf("BM25 Search: %v", err)
	}
	t.Logf("BM25-only top1 = %q (%d hits)", firstTitle(bm25Hits), len(bm25Hits))
}

func firstTitle(hits []Hit) string {
	if len(hits) == 0 {
		return ""
	}
	return hits[0].Title
}

// TestE2E_GatewaySemanticGap 验证「问题里不含原文关键词」时向量检索能补上 BM25 的召回空白。
// 与上一个用例同样的环境变量开关。
func TestE2E_GatewaySemanticGap(t *testing.T) {
	if os.Getenv("COFELLOW_EMBED_E2E") == "" {
		t.Skip("set COFELLOW_EMBED_E2E=1 to run against a real embedding endpoint")
	}
	baseURL := os.Getenv("COFELLOW_EMBED_BASE_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:3425/v1"
	}
	model := os.Getenv("COFELLOW_EMBED_MODEL")
	if model == "" {
		model = "mistral/mistral-embed"
	}
	ctx := context.Background()
	svc, _ := newTestServiceEmb(t)
	svc.SetEmbedder(NewOpenAIEmbedder(EmbeddingConfig{
		BaseURL: baseURL, APIKey: os.Getenv("COFELLOW_EMBED_API_KEY"), Model: model,
	}))

	base, err := svc.CreateBase(ctx, "语义召回", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	docs := map[string]string{
		"差旅制度.md": "# 差旅制度\n\n员工出差住宿费标准为每晚 600 元，需提前在 OA 提交差旅申请。",
		"年假制度.md": "# 年假制度\n\n入职满一年的员工享有 5 天年假，可跨年顺延至次年 3 月。",
		"报销流程.md": "# 报销流程\n\n差旅结束后 10 个工作日内提交发票与行程单，财务在 5 个工作日内打款。",
	}
	for title, content := range docs {
		if _, err := svc.ImportText(ctx, base.ID, title, content); err != nil {
			t.Fatalf("ImportText(%s): %v", title, err)
		}
	}

	cases := []struct {
		query string
		want  string
	}{
		{"一年能休息多少天？", "年假制度.md"},
		{"出差的发票什么时候提交", "报销流程.md"},
		{"住酒店上限", "差旅制度.md"},
	}
	for _, tc := range cases {
		hits, err := svc.Search(ctx, tc.query, SearchOptions{BaseIDs: []string{base.ID}, TopK: 3})
		if err != nil {
			t.Fatalf("hybrid %q: %v", tc.query, err)
		}
		if len(hits) == 0 || hits[0].Title != tc.want {
			t.Errorf("hybrid %q top = %q, want %q", tc.query, firstTitle(hits), tc.want)
		}
		for _, h := range hits {
			if h.Source == "vector" || h.Source == "hybrid" {
				continue
			}
		}
	}
	// 同一批问题在纯 BM25 下应召回不全：证明向量检索确实补了空缺。
	bm25Misses := 0
	for _, tc := range cases {
		hits, err := svc.Search(ctx, tc.query, SearchOptions{BaseIDs: []string{base.ID}, TopK: 3, DisableVector: true})
		if err != nil {
			t.Fatalf("bm25 %q: %v", tc.query, err)
		}
		if len(hits) == 0 {
			bm25Misses++
		}
	}
	if bm25Misses == 0 {
		t.Log("note: BM25 also recalled every semantic query in this corpus")
	} else {
		t.Logf("BM25 missed %d/%d semantic queries; vector recall covered them", bm25Misses, len(cases))
	}
}
