package knowledge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeReranker struct {
	scores  []float64
	err     error
	calls   int
	lastQry string
}

func (f *fakeReranker) ModelID() string { return "fake-rerank" }
func (f *fakeReranker) Rerank(ctx context.Context, query string, docs []string) ([]float64, error) {
	f.calls++
	f.lastQry = query
	if f.err != nil {
		return nil, f.err
	}
	out := make([]float64, len(docs))
	for i := range out {
		if i < len(f.scores) {
			out[i] = f.scores[i]
		}
	}
	return out, nil
}

// 重排按新分数排序，但保留召回来源、只标记 Reranked。
func TestRerankHits_Reorders(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "rerank", "")
	if _, err := svc.ImportText(ctx, base.ID, "a.md", "第一段：住宿费。"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "b.md", "第二段：住宿费与差旅。"); err != nil {
		t.Fatal(err)
	}

	rr := &fakeReranker{scores: []float64{0.1, 0.9}}
	svc.SetReranker(rr)
	hits, err := svc.Search(ctx, "住宿费", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if rr.calls == 0 {
		t.Fatal("reranker should be called")
	}
	if len(hits) == 0 || !hits[0].Reranked {
		t.Fatalf("hits = %+v, want reranked flag", hits)
	}
	// 来源必须保留：召回测试靠它判断命中来自 BM25 还是向量。
	if hits[0].Source != "bm25" {
		t.Errorf("source = %q, want bm25 preserved after rerank", hits[0].Source)
	}
	if hits[0].Score < hits[len(hits)-1].Score {
		t.Errorf("hits not sorted by rerank score: %+v", hits)
	}
}

// 重排失败时降级为原顺序，不阻断检索。
func TestRerankHits_FailureDegrades(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "rerank", "")
	if _, err := svc.ImportText(ctx, base.ID, "a.md", "内容：翠鸟。"); err != nil {
		t.Fatal(err)
	}
	svc.SetReranker(&fakeReranker{err: context.DeadlineExceeded})
	hits, err := svc.Search(ctx, "翠鸟", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search should not fail when rerank fails: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected fallback hits")
	}
	if hits[0].Source == "rerank" {
		t.Error("failed rerank must not relabel results")
	}
}

// 阈值只在重排成功后生效。
func TestRerankHits_Threshold(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "threshold", "")
	svc.ImportText(ctx, base.ID, "a.md", "内容：住宿费。")
	svc.ImportText(ctx, base.ID, "b.md", "内容：住宿费标准。")

	threshold := 0.5
	if _, err := svc.UpdateBase(ctx, base.ID, BasePatch{Threshold: &threshold}); err != nil {
		t.Fatalf("UpdateBase: %v", err)
	}
	svc.SetReranker(&fakeReranker{scores: []float64{0.2, 0.8}})
	hits, err := svc.Search(ctx, "住宿费", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	for _, hit := range hits {
		if hit.Score < 0.5 {
			t.Errorf("hit below threshold survived: %+v", hit)
		}
	}
}

// 重排 HTTP 客户端：解析两种响应形状并校验索引。
func TestOpenAIReranker_ParsesBothShapes(t *testing.T) {
	for name, body := range map[string]string{
		"results": `{"results":[{"index":1,"relevance_score":0.9},{"index":0,"relevance_score":0.1}]}`,
		"data":    `{"data":[{"index":1,"relevance_score":0.9},{"index":0,"relevance_score":0.1}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req map[string]any
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatalf("decode: %v", err)
				}
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()

			rr := NewOpenAIReranker(RerankConfig{BaseURL: srv.URL, Model: "m"})
			scores, err := rr.Rerank(context.Background(), "q", []string{"a", "b"})
			if err != nil {
				t.Fatalf("Rerank: %v", err)
			}
			if len(scores) != 2 || scores[0] != 0.1 || scores[1] != 0.9 {
				t.Fatalf("scores = %v", scores)
			}
		})
	}
}

// 未配置重排模型时阈值不生效：BM25/RRF 分数与 0~1 相关度不可比。
func TestRerankHits_ThresholdIgnoredWithoutReranker(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "threshold-no-rerank", "")
	if _, err := svc.ImportText(ctx, base.ID, "a.md", "内容：住宿费。"); err != nil {
		t.Fatal(err)
	}
	threshold := 0.9
	if _, err := svc.UpdateBase(ctx, base.ID, BasePatch{Threshold: &threshold}); err != nil {
		t.Fatalf("UpdateBase: %v", err)
	}
	hits, err := svc.Search(ctx, "住宿费", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("threshold must not filter BM25/RRF scores when no reranker is configured")
	}
}
