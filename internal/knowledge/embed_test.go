package knowledge

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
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
	// 并发观测（可选）：delay 模拟网络耗时，inFlight/maxInFlight 统计同时在途调用数。
	delay       time.Duration
	inFlight    int
	maxInFlight int
}

func newFakeEmbedder(model string, dims int) *fakeEmbedder {
	return &fakeEmbedder{model: model, dims: dims}
}

func (f *fakeEmbedder) ModelID() string { return f.model }
func (f *fakeEmbedder) Dims() int       { return f.dims }

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.mu.Lock()
	f.calls++
	failOn := f.failOn
	delay := f.delay
	f.inFlight++
	if f.inFlight > f.maxInFlight {
		f.maxInFlight = f.inFlight
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	if delay > 0 {
		time.Sleep(delay)
	}
	if failOn != "" {
		return nil, fmt.Errorf("fake embedder failure: %s", failOn)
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

func (f *fakeEmbedder) maxConcurrentCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maxInFlight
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

// TestService_EmbeddingStateTracksCurrentModel 换模型后旧向量不能算作已索引。
//
// 回归：embeddingStats 原先只按 kb_id 统计，换模型后界面仍显示「已索引 N/N」，
// 实际检索已退化为纯 BM25，且「重建索引」按钮不出现。
func TestService_EmbeddingStateTracksCurrentModel(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	svc.SetEmbedder(newFakeEmbedder("fake-a", 8))

	base, err := svc.CreateBase(ctx, "换模型", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "a.md", "内容：蓝鲸计划。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	state, err := svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState: %v", err)
	}
	if state.Model != "fake-a" || state.Indexed != state.Total || state.Total == 0 {
		t.Fatalf("state after import = %+v, want fake-a fully indexed", state)
	}
	if state.Stale != 0 {
		t.Errorf("stale = %d, want 0", state.Stale)
	}

	// 换模型但不重建：当前模型一条向量都没有，旧向量应计入 Stale。
	svc.SetEmbedder(newFakeEmbedder("fake-b", 8))
	state, err = svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState after switch: %v", err)
	}
	if state.Model != "fake-b" {
		t.Errorf("model = %q, want fake-b", state.Model)
	}
	if state.Indexed != 0 {
		t.Errorf("indexed = %d, want 0 for the new model", state.Indexed)
	}
	if state.Stale != state.Total || state.Total == 0 {
		t.Errorf("stale = %d, total = %d, want stale == total", state.Stale, state.Total)
	}

	// 重建后当前模型补齐，Stale 归零。
	if err := svc.RebuildEmbeddings(ctx, base.ID); err != nil {
		t.Fatalf("RebuildEmbeddings: %v", err)
	}
	state, err = svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState after rebuild: %v", err)
	}
	if state.Indexed != state.Total || state.Stale != 0 {
		t.Errorf("state after rebuild = %+v, want fully indexed with no stale", state)
	}
}

// TestService_EmbeddingFailureIsRecorded 嵌入失败必须落盘可见。
//
// 回归：失败分支原先只回填内存里的 Progress，不写 status/error，
// 条目会永远停在「嵌入中 N%」，重启后也查不到原因。
func TestService_EmbeddingFailureIsRecorded(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	emb.failOn = "network down"
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "失败可见", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "a.md", "内容：青鸟计划。")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if item.EmbeddingError == "" {
		t.Error("returned item should carry the embedding error")
	}

	stored, err := svc.store.getItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("getItem: %v", err)
	}
	if stored.EmbeddingError == "" {
		t.Error("embedding_error should be persisted")
	}
	// 全文仍可检索，所以 status 必须保持 ready。
	if stored.Status != StatusReady {
		t.Errorf("status = %q, want ready (BM25 still works)", stored.Status)
	}

	// 统计口径：嵌入失败算「失败」，不能永远算「索引中」。
	stats, err := svc.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	st := stats[base.ID]
	if st.Failed != 1 || st.Indexing != 0 {
		t.Errorf("stats = %+v, want failed=1 indexing=0", st)
	}

	// 修好嵌入后重建，失败原因应被清掉。
	emb.mu.Lock()
	emb.failOn = ""
	emb.mu.Unlock()
	if err := svc.RebuildEmbeddingsForItem(ctx, item.ID); err != nil {
		t.Fatalf("RebuildEmbeddingsForItem: %v", err)
	}
	stored, err = svc.store.getItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("getItem after rebuild: %v", err)
	}
	if stored.EmbeddingError != "" {
		t.Errorf("embedding_error = %q after successful rebuild, want empty", stored.EmbeddingError)
	}
	if stored.Progress != 100 {
		t.Errorf("progress = %d after rebuild, want 100", stored.Progress)
	}
}

// TestService_EmbeddingDedupReusesVectors 同一段文本只嵌入一次。
//
// 回归：text_hash 原先存的是向量 blob 的哈希（每次嵌入都不同），
// 去重永远不命中；重复导入同一份资料会重复调用付费的嵌入服务。
func TestService_EmbeddingDedupReusesVectors(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "去重", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	content := "内容：重复导入的同一段文本，用于验证向量复用。"
	if _, err := svc.ImportText(ctx, base.ID, "a.md", content); err != nil {
		t.Fatalf("ImportText(a): %v", err)
	}
	first := emb.callCount()
	if first == 0 {
		t.Fatal("first import should call the embedder")
	}

	// 同一内容再导入一次：文本哈希命中，不应再调用嵌入服务。
	if _, err := svc.ImportText(ctx, base.ID, "b.md", content); err != nil {
		t.Fatalf("ImportText(b): %v", err)
	}
	if got := emb.callCount(); got != first {
		t.Errorf("second import made %d extra embed calls, want 0", got-first)
	}

	// 复用的向量必须真的写到新分块上：两个条目都应能走混合检索命中。
	state, err := svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState: %v", err)
	}
	if state.Indexed != state.Total || state.Total == 0 {
		t.Fatalf("state = %+v, want every chunk indexed", state)
	}
	hits, err := svc.Search(ctx, "重复导入", SearchOptions{BaseIDs: []string{base.ID}, TopK: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	titles := make(map[string]bool, len(hits))
	for _, hit := range hits {
		titles[hit.Title] = true
	}
	if !titles["a.md"] || !titles["b.md"] {
		t.Errorf("both items should be searchable, got %v", titles)
	}
}

// TestService_EmbeddingTextHashIsText 确认落库的是文本哈希而不是向量哈希。
func TestService_EmbeddingTextHashIsText(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	svc.SetEmbedder(newFakeEmbedder("fake-8", 8))

	base, err := svc.CreateBase(ctx, "哈希", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "a.md", "内容：哈希校验。")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	chunks, err := svc.ListItemChunks(ctx, item.ID)
	if err != nil {
		t.Fatalf("ListItemChunks: %v", err)
	}
	if len(chunks) == 0 {
		t.Fatal("no chunks")
	}
	var stored string
	if err := svc.store.db.QueryRowContext(ctx,
		`SELECT text_hash FROM knowledge_embeddings WHERE chunk_id = ?`, chunks[0].ID).Scan(&stored); err != nil {
		t.Fatalf("query text_hash: %v", err)
	}
	if want := textHash(chunks[0].Text); stored != want {
		t.Errorf("text_hash = %q, want text hash %q", stored, want)
	}
}

// TestStore_TopVectorCandidates 有界堆的结果必须与全量排序一致。
//
// 回归：loadEmbeddings 原先把整库向量读进内存再排序；改为流式扫描后
// 必须保证「只保留前 limit 个」不改变排序结果。
func TestStore_TopVectorCandidates(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "候选", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	docs := []string{
		"蓝鲸计划：深海观测。",
		"青鸟计划：空中侦察。",
		"白鹭计划：湿地保护。",
		"蓝鲸与青鸟的联合演练。",
		"完全无关的财务报销流程。",
	}
	for i, doc := range docs {
		if _, err := svc.ImportText(ctx, base.ID, fmt.Sprintf("d%d.md", i), doc); err != nil {
			t.Fatalf("ImportText(%d): %v", i, err)
		}
	}

	query := normalizeVector([]float32{1, 0, 0, 0, 0, 0, 0, 0})
	// 用查询文本「蓝鲸」生成一个真实查询向量，避免手写向量与语料无关。
	vecs, err := emb.Embed(ctx, []string{"蓝鲸计划"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	query = normalizeVector(vecs[0])

	got, err := svc.store.topVectorCandidates(ctx, query, []string{base.ID}, "fake-8", 3)
	if err != nil {
		t.Fatalf("topVectorCandidates: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("candidates = %d, want 3", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Score < got[i].Score {
			t.Errorf("candidates not sorted desc: %v", got)
		}
	}

	// 与全量扫描对照：前 3 名必须一致。
	rows, err := svc.store.db.QueryContext(ctx,
		`SELECT chunk_id, embedding FROM knowledge_embeddings WHERE kb_id = ?`, base.ID)
	if err != nil {
		t.Fatalf("query all: %v", err)
	}
	defer rows.Close()
	type pair struct {
		id    string
		score float64
	}
	var all []pair
	for rows.Next() {
		var id string
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			t.Fatalf("scan: %v", err)
		}
		vec, err := DecodeVector(blob)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		all = append(all, pair{id: id, score: CosineSimilarity(query, vec)})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].score > all[j].score })
	for i := 0; i < 3; i++ {
		if all[i].id != got[i].ChunkID {
			t.Errorf("rank %d = %s, want %s", i, got[i].ChunkID, all[i].id)
		}
	}
}

// TestService_SearchExcludesVectorsFromNonReadyItems 向量路与 BM25 路必须同一可见性口径。
//
// 回归：topVectorCandidates 只扫 knowledge_embeddings 不过滤条目状态，
// 索引中断/失败条目留下的部分向量会出现在检索结果里，而 BM25 路会过滤掉它们。
func TestService_SearchExcludesVectorsFromNonReadyItems(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "可见性", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	content := "蓝鲸计划：深海观测，用于验证中断条目的残留向量不会被检索到。"
	ready, err := svc.ImportText(ctx, base.ID, "ready.md", content)
	if err != nil {
		t.Fatalf("ImportText(ready): %v", err)
	}
	interrupted, err := svc.ImportText(ctx, base.ID, "interrupted.md", content)
	if err != nil {
		t.Fatalf("ImportText(interrupted): %v", err)
	}
	// 模拟上次退出时索引未完成：条目停在 interrupted，但已写入的向量还在库里。
	if _, err := svc.store.db.ExecContext(ctx,
		`UPDATE knowledge_items SET status = ? WHERE id = ?`, StatusInterrupted, interrupted.ID); err != nil {
		t.Fatalf("mark interrupted: %v", err)
	}

	// 直接核对向量路候选：interrupted 条目的分块不能出现。
	vecs, err := emb.Embed(ctx, []string{"蓝鲸计划"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	candidates, err := svc.store.topVectorCandidates(ctx, normalizeVector(vecs[0]), []string{base.ID}, "fake-8", 10)
	if err != nil {
		t.Fatalf("topVectorCandidates: %v", err)
	}
	hiddenChunks, err := svc.ListItemChunks(ctx, interrupted.ID)
	if err != nil {
		t.Fatalf("ListItemChunks(interrupted): %v", err)
	}
	hidden := make(map[string]bool, len(hiddenChunks))
	for _, c := range hiddenChunks {
		hidden[c.ID] = true
	}
	if len(candidates) == 0 {
		t.Fatal("expected vector candidates from the ready item")
	}
	for _, c := range candidates {
		if hidden[c.ChunkID] {
			t.Errorf("non-ready item chunk %s leaked into vector candidates", c.ChunkID)
		}
	}

	// 检索结果同样不能出现 interrupted 条目（两路口径一致）。
	hits, err := svc.Search(ctx, "蓝鲸计划", SearchOptions{BaseIDs: []string{base.ID}, TopK: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("ready item should still be searchable")
	}
	for _, hit := range hits {
		if hit.ItemID == interrupted.ID {
			t.Errorf("non-ready item leaked into search hits: %+v", hit)
		}
	}
	if hits[0].ItemID != ready.ID {
		t.Errorf("top hit item = %s, want %s", hits[0].ItemID, ready.ID)
	}
}

// TestService_SearchSkipsVectorPathWhenOnlyNonReadyItemsHaveVectors
// 只剩非就绪条目的向量时，检索不应再走混合路径（避免多付一次查询嵌入调用）。
func TestService_SearchSkipsVectorPathWhenOnlyNonReadyItemsHaveVectors(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	svc.SetEmbedder(emb)

	base, err := svc.CreateBase(ctx, "仅中断条目", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "a.md", "内容：青鸟计划。")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if _, err := svc.store.db.ExecContext(ctx,
		`UPDATE knowledge_items SET status = ? WHERE id = ?`, StatusInterrupted, item.ID); err != nil {
		t.Fatalf("mark interrupted: %v", err)
	}

	before := emb.callCount()
	hits, err := svc.Search(ctx, "青鸟计划", SearchOptions{BaseIDs: []string{base.ID}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("hits = %+v, want none for non-ready items", hits)
	}
	if emb.callCount() != before {
		t.Errorf("query embedding should be skipped: calls %d -> %d", before, emb.callCount())
	}
}

// TestService_EmbedItemEmbedsBatchesConcurrently 一个条目的多个嵌入批应并发请求，
// 结果仍按批次顺序落盘（进度单调递增），并发度不超过上限。
func TestService_EmbedItemEmbedsBatchesConcurrently(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	emb.delay = 20 * time.Millisecond
	svc.SetEmbedder(emb)

	svc.SetCreateDefaults(CreateDefaults{ChunkSize: 64})
	base, err := svc.CreateBase(ctx, "并发嵌入", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}

	var b strings.Builder
	for i := 0; i < 160; i++ {
		fmt.Fprintf(&b, "## 第%d节\n\n这是第 %d 节的内容，用于验证多个嵌入批并发执行。\n\n", i, i)
	}
	var (
		progressMu sync.Mutex
		progress   []int
	)
	svc.SetProgressCallback(func(_ string, p int) {
		progressMu.Lock()
		progress = append(progress, p)
		progressMu.Unlock()
	})

	item, err := svc.ImportText(ctx, base.ID, "big.md", b.String())
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if item.EmbeddingError != "" {
		t.Fatalf("unexpected embedding error: %s", item.EmbeddingError)
	}
	chunks, err := svc.ListItemChunks(ctx, item.ID)
	if err != nil {
		t.Fatalf("ListItemChunks: %v", err)
	}
	if len(chunks) <= DefaultEmbedBatchSize {
		t.Fatalf("chunks = %d, need > %d to span multiple batches", len(chunks), DefaultEmbedBatchSize)
	}

	if got := emb.maxConcurrentCalls(); got < 2 {
		t.Errorf("max concurrent embed calls = %d, want >= 2 (batches should run concurrently)", got)
	}
	if got := emb.maxConcurrentCalls(); got > DefaultEmbedConcurrency {
		t.Errorf("max concurrent embed calls = %d, want <= %d", got, DefaultEmbedConcurrency)
	}

	state, err := svc.EmbeddingState(ctx, base.ID)
	if err != nil {
		t.Fatalf("EmbeddingState: %v", err)
	}
	if state.Indexed != state.Total || state.Total == 0 {
		t.Errorf("state = %+v, want every chunk indexed", state)
	}

	progressMu.Lock()
	defer progressMu.Unlock()
	if len(progress) < 2 {
		t.Fatalf("progress callbacks = %v, want at least one per batch", progress)
	}
	for i := 1; i < len(progress); i++ {
		if progress[i] < progress[i-1] {
			t.Errorf("progress went backwards: %v", progress)
		}
	}
	if progress[len(progress)-1] != 100 {
		t.Errorf("last progress = %d, want 100", progress[len(progress)-1])
	}
}

// TestService_EmbedItemBatchFailureReturnsError 并发批次失败时错误要冒出来并落 embedding_error。
func TestService_EmbedItemBatchFailureReturnsError(t *testing.T) {
	svc, _ := newTestServiceEmb(t)
	ctx := context.Background()
	emb := newFakeEmbedder("fake-8", 8)
	emb.failOn = "upstream 500"
	svc.SetEmbedder(emb)
	svc.SetCreateDefaults(CreateDefaults{ChunkSize: 64})
	base, err := svc.CreateBase(ctx, "并发失败", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	var b strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "## 节%d\n\n这是第 %d 节的内容，用于验证并发批次失败时错误会冒出来。\n\n", i, i)
	}
	item, err := svc.ImportText(ctx, base.ID, "big.md", b.String())
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if item.EmbeddingError == "" {
		t.Error("embedding error should be recorded when a batch fails")
	}
}

// TestDotFromBlob_MatchesCosine 归一化向量下 BLOB 直读点积必须等于余弦相似度。
func TestDotFromBlob_MatchesCosine(t *testing.T) {
	a := normalizeVector([]float32{1, 2, 3, 4})
	b := normalizeVector([]float32{4, 3, 2, 1})
	blob := EncodeVector(b)
	got := dotFromBlob(a, blob)
	want := CosineSimilarity(a, b)
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("dotFromBlob = %v, want cosine %v", got, want)
	}
	if dot := dotFromBlob(a, EncodeVector(b[:2])); dot != 0 {
		t.Errorf("dim mismatch dot = %v, want 0", dot)
	}
	if dot := dotFromBlob(a, []byte{1, 2, 3}); dot != 0 {
		t.Errorf("misaligned blob dot = %v, want 0", dot)
	}
	if dot := dotFromBlob(a, EncodeVector([]float32{0, 0, 0, 0})); dot != 0 {
		t.Errorf("zero vector dot = %v, want 0", dot)
	}
	if dot := dotFromBlob(nil, blob); dot != 0 {
		t.Errorf("empty query dot = %v, want 0", dot)
	}
}
