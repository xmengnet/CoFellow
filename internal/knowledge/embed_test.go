package knowledge

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

// fakeEmbedder 是测试用的确定性嵌入器：把字符散列到 n 维桶里并归一化。
// 相同文本得到相同向量，语义相近（共享字符）的文本向量方向接近，
// 足以验证「存储 → 余弦 → RRF」整条链路，而不依赖外部服务。
type fakeEmbedder struct {
	mu     sync.Mutex
	model  string
	dims   int
	calls  int
	failOn string
}

func newFakeEmbedder(model string, dims int) *fakeEmbedder {
	return &fakeEmbedder{model: model, dims: dims}
}

func (f *fakeEmbedder) ModelID() string { return f.model }
func (f *fakeEmbedder) Dims() int       { return f.dims }

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.failOn != "" {
		return nil, fmt.Errorf("fake embedder failure: %s", f.failOn)
	}
	out := make([][]float32, len(texts))
	for i, text := range texts {
		vec := make([]float32, f.dims)
		for _, r := range text {
			vec[int(r)%f.dims] += 1
		}
		out[i] = normalizeVector(vec)
	}
	return out, nil
}

func (f *fakeEmbedder) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestCosineSimilarity(t *testing.T) {
	a := []float32{1, 0, 0}
	if got := CosineSimilarity(a, a); got < 0.999 {
		t.Errorf("identical vectors should be ~1, got %v", got)
	}
	if got := CosineSimilarity(a, []float32{0, 1, 0}); got != 0 {
		t.Errorf("orthogonal vectors should be 0, got %v", got)
	}
	if got := CosineSimilarity(a, []float32{1, 0}); got != 0 {
		t.Errorf("mismatched dims should be 0, got %v", got)
	}
	if got := CosineSimilarity([]float32{0, 0, 0}, a); got != 0 {
		t.Errorf("zero vector should be 0, got %v", got)
	}
}

func TestVectorEncodeDecode(t *testing.T) {
	in := []float32{0.5, -1.25, 3, 0}
	buf := EncodeVector(in)
	out, err := DecodeVector(buf)
	if err != nil {
		t.Fatalf("DecodeVector: %v", err)
	}
	if len(out) != len(in) {
		t.Fatalf("len = %d, want %d", len(out), len(in))
	}
	for i := range in {
		if out[i] != in[i] {
			t.Errorf("index %d = %v, want %v", i, out[i], in[i])
		}
	}
	if _, err := DecodeVector([]byte{1, 2, 3}); err == nil {
		t.Error("expected error for a blob that is not a multiple of 4")
	}
}

func TestRRFFuse_PrefersAgreement(t *testing.T) {
	bm25 := []scoredChunk{{ChunkID: "a", Score: 9}, {ChunkID: "b", Score: 5}, {ChunkID: "c", Score: 1}}
	vector := []scoredChunk{{ChunkID: "c", Score: 0.9}, {ChunkID: "b", Score: 0.8}}

	fused := rrfFuse(bm25, vector, RRFK, 0.5)
	if len(fused) != 3 {
		t.Fatalf("fused len = %d, want 3", len(fused))
	}
	// b 在两路都排第二，c 一路第一一路第三：两者分数接近，但 b 的两路一致性更高。
	if fused[0].ChunkID != "b" && fused[0].ChunkID != "c" {
		t.Errorf("top fused = %q, want b or c", fused[0].ChunkID)
	}
	// a 只在 BM25 出现且排第一，由于 α=0.5，单路第一应弱于两路都命中的项。
	byID := map[string]float64{}
	for _, item := range fused {
		byID[item.ChunkID] = item.Score
	}
	if byID["b"] <= byID["a"] {
		t.Errorf("b appears in both lists and should outrank a: b=%v a=%v", byID["b"], byID["a"])
	}
}

func TestService_HybridSearchWithEmbedder(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "混合检索", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "差旅.md",
		"# 差旅制度\n\n住宿费标准为每晚 600 元，需提前申请。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "年假.md",
		"# 年假制度\n\n入职满一年享有 5 天年假。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	// 导入后库级元数据应固化模型与维度。
	base, err = svc.GetBase(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetBase: %v", err)
	}
	if base.EmbeddingModel != "fake-8" || base.EmbeddingDims != 8 {
		t.Errorf("base embedding metadata = %q/%d, want fake-8/8", base.EmbeddingModel, base.EmbeddingDims)
	}

	state, err := svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState: %v", err)
	}
	if state.Indexed == 0 || state.Indexed != state.Total {
		t.Errorf("embedding state = %+v, want indexed == total > 0", state)
	}

	hits, err := svc.Search(ctx, "住宿费", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected hybrid hits")
	}
	if hits[0].Source != "hybrid" && hits[0].Source != "bm25" {
		t.Errorf("hit source = %q", hits[0].Source)
	}
}

func TestService_EmbeddingFailureDoesNotBlockBM25(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	emb.failOn = "network down"
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "降级", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "降级.md", "这是一段仍然可被 BM25 检索的内容：青鸟计划。")
	if err != nil {
		t.Fatalf("ImportText should succeed without embeddings, got %v", err)
	}
	if item.Status != StatusReady {
		t.Errorf("item status = %q, want ready", item.Status)
	}

	hits, err := svc.Search(ctx, "青鸟计划", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("BM25 should still return the item when embeddings failed")
	}
	for _, hit := range hits {
		if hit.Source != "bm25" {
			t.Errorf("source = %q, want bm25 when no vectors exist", hit.Source)
		}
	}
}

func TestService_RebuildEmbeddingsSwitchesModel(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	first := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(first)

	base, err := svc.CreateBase(ctx, "重建", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "a.md", "第一版内容：白鹭。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	// 换模型：旧向量必须被清除，新模型重建后检索仍可用。
	second := newFakeEmbedder("fake-16", 16)
	svc.SetEmbedder(second)
	if err := svc.RebuildEmbeddings(ctx, base.ID); err != nil {
		t.Fatalf("RebuildEmbeddings: %v", err)
	}

	state, err := svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState: %v", err)
	}
	if state.Model != "fake-16" || state.Dims != 16 {
		t.Errorf("state after rebuild = %+v, want fake-16/16", state)
	}
	hits, err := svc.Search(ctx, "白鹭", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search after rebuild: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected hits after rebuild")
	}
}

func TestService_DeleteItemRemovesVectors(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "删除向量", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "a.md", "待删除内容：蓝鲸。")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if err := svc.DeleteItem(ctx, item.ID); err != nil {
		t.Fatalf("DeleteItem: %v", err)
	}
	state, err := svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState: %v", err)
	}
	if state.Indexed != 0 {
		t.Errorf("indexed = %d after delete, want 0", state.Indexed)
	}
}

// newTestServiceEmb 与 newTestService 相同，单独命名避免与 service_test 的 helper 冲突。
func newTestServiceEmb(t *testing.T) (*Service, string) {
	t.Helper()
	path := t.TempDir() + "/knowledge.db"
	svc, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc, path
}

// 导入期间条目必须立刻可被 BM25 检索，进度只走 progress 字段。
func TestService_ItemSearchableWhileEmbedding(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(emb)
	base, _ := svc.CreateBase(ctx, "进度", "")

	var seen []int
	svc.SetProgressCallback(func(_ string, p int) { seen = append(seen, p) })

	item, err := svc.ImportText(ctx, base.ID, "a.md", "内容：蓝鲸计划。")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if item.Progress != 100 {
		t.Errorf("progress = %d, want 100", item.Progress)
	}
	if len(seen) == 0 {
		t.Error("progress callback should fire during import")
	}
	stored, err := svc.store.getItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("getItem: %v", err)
	}
	if stored.Status != StatusReady || stored.Progress != 100 {
		t.Errorf("stored = status %q progress %d, want ready/100", stored.Status, stored.Progress)
	}
}
