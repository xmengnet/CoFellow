package knowledge

import (
	"context"
	"fmt"
	"sort"
)

// SetEmbedder 设置当前使用的嵌入模型。nil 表示纯 BM25。
// 宿主在配置热更新或用户切换嵌入模型后调用；已建立的向量按 model_id 隔离，
// 换模型后旧向量自然不参与检索，需要用户显式「重建索引」。
func (s *Service) SetEmbedder(e Embedder) {
	s.embedderMu.Lock()
	s.embedder = e
	s.embedderMu.Unlock()
}

// Embedder 返回当前嵌入模型（可能为 nil）。
func (s *Service) Embedder() Embedder {
	s.embedderMu.RLock()
	defer s.embedderMu.RUnlock()
	return s.embedder
}

// embedItem 为条目的全部分块生成向量。
//
// 去重：同一段文本只嵌入一次（按 text hash 去重），写入 embedding 表。
// 维度必须先确定：库内已有向量时要求维度一致，否则拒绝写入并提示重建。
//
// 失败原因落 embedding_error 而不是 status：分块与 FTS 已写入，
// BM25 仍可检索，把整条资料标成 failed 会让它从检索结果里消失。
func (s *Service) embedItem(ctx context.Context, base *Base, itemID string, chunks []Chunk, force bool) (err error) {
	// 记账用不随取消失效的 ctx：用户取消或退出时也要把失败原因写下去，
	// 否则条目会永远停在「嵌入中 N%」且没有原因。
	bookkeeping := context.WithoutCancel(ctx)
	defer func() {
		if err != nil {
			_ = s.store.markItemEmbeddingFailed(bookkeeping, itemID, err.Error())
			return
		}
		_ = s.store.clearItemEmbeddingError(bookkeeping, itemID)
	}()

	e := s.Embedder()
	if e == nil || len(chunks) == 0 {
		// 没有嵌入模型（或没有分块）时这里是终点：置 100，避免界面停在 0%。
		_ = s.store.setItemProgress(ctx, itemID, 100, StatusReady)
		return nil
	}
	if !force && base.EmbeddingModel != "" && base.EmbeddingModel != e.ModelID() {
		return fmt.Errorf("knowledge base uses embedding model %q, current is %q", base.EmbeddingModel, e.ModelID())
	}

	if e.Dims() > 0 && !force && base.EmbeddingDims > 0 && e.Dims() != base.EmbeddingDims {
		return fmt.Errorf("embedding dims changed from %d to %d; rebuild the base", base.EmbeddingDims, e.Dims())
	}

	// 分小批嵌入并逐批落盘：进度是真实比例，不是估算。
	// 批量也给了取消点——用户删除/关闭页面时 ctx 取消，不必等全部批次跑完。
	batchSize := DefaultEmbedBatchSize
	total := len(chunks)

	for start := 0; start < total; start += batchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + batchSize
		if end > total {
			end = total
		}
		batch := chunks[start:end]

		// 去重：同一段文本只嵌入一次。
		// 先按「模型 + 文本哈希」查库内已有向量（跨条目、跨库都复用），
		// 批内重复文本也只送一次——重复导入同一份资料时这是主要的省钱点。
		hashes := make([]string, len(batch))
		for i, c := range batch {
			hashes[i] = textHash(c.Text)
		}
		reusable, err := s.store.loadEmbeddingsByTextHash(ctx, e.ModelID(), hashes)
		if err != nil {
			return err
		}

		var needTexts []string
		needIndex := make(map[string]int, len(batch))
		for i, c := range batch {
			h := hashes[i]
			if _, ok := reusable[h]; ok {
				continue
			}
			if _, ok := needIndex[h]; ok {
				continue
			}
			needIndex[h] = len(needTexts)
			needTexts = append(needTexts, c.Text)
		}

		var freshVecs [][]float32
		if len(needTexts) > 0 {
			freshVecs, err = e.Embed(ctx, needTexts)
			if err != nil {
				return err
			}
			if len(freshVecs) != len(needTexts) {
				return fmt.Errorf("embedder returned %d vectors for %d chunks", len(freshVecs), len(needTexts))
			}
		}

		rows := make([]embeddingRow, 0, len(batch))
		for i, c := range batch {
			h := hashes[i]
			vec, ok := reusable[h]
			if !ok {
				idx := needIndex[h]
				vec = freshVecs[idx]
			}
			if len(vec) == 0 {
				return fmt.Errorf("embedder returned an empty vector for chunk %s", c.ID)
			}
			rows = append(rows, embeddingRow{
				ChunkID:  c.ID,
				ItemID:   itemID,
				KBID:     base.ID,
				ModelID:  e.ModelID(),
				TextHash: h,
				Vec:      normalizeVector(vec),
			})
		}

		tx, err := s.store.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin embedding write: %w", err)
		}
		if err := s.store.upsertEmbeddings(ctx, tx, rows); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit embeddings: %w", err)
		}
		// 只写 progress，不改 status：条目在向量建好前也必须能被 BM25 检索
		// （searchMatch 按 status='ready' 过滤）。
		if err := s.store.setItemProgress(ctx, itemID, end*100/total, StatusReady); err != nil {
			return err
		}
		if s.progress != nil {
			s.progress(itemID, end*100/total)
		}
	}

	_ = s.store.setItemProgress(ctx, itemID, 100, StatusReady)

	// 首次建向量时把模型与维度固化到知识库；重建路径由调用方在最后统一写。
	// 维度取嵌入器声明的值：批量写入后 rows 是局部的，不能再从这里推。
	if base.EmbeddingModel == "" {
		dims := e.Dims()
		if dims == 0 && len(chunks) > 0 {
			dims = 0 // 由 EmbeddingState 从存储的向量反推
		}
		if err := s.store.setBaseEmbedding(ctx, base.ID, e.ModelID(), dims); err != nil {
			return err
		}
		base.EmbeddingModel = e.ModelID()
		base.EmbeddingDims = dims
	}
	return nil
}

// EmbeddingState 返回某知识库的向量索引状态。
//
// Indexed 只统计「当前嵌入模型」的向量：换模型后旧向量仍在库里，
// 但它们不参与检索，不能算作已索引——否则界面会显示 100% 且不提供重建入口。
func (s *Service) EmbeddingState(ctx context.Context, baseID string) (EmbeddingState, error) {
	base, err := s.store.getBase(ctx, baseID)
	if err != nil {
		return EmbeddingState{}, err
	}
	total, err := s.store.countChunks(ctx, baseID)
	if err != nil {
		return EmbeddingState{}, err
	}

	current := ""
	if e := s.Embedder(); e != nil {
		current = e.ModelID()
	}
	if current == "" {
		// 未配置嵌入模型：展示历史向量（任意模型），界面据此提示「已停用」。
		stat, err := s.store.embeddingStats(ctx, baseID, "")
		if err != nil {
			return EmbeddingState{}, err
		}
		model := stat.ModelID
		if model == "" {
			model = base.EmbeddingModel
		}
		dims := stat.Dims
		if dims == 0 {
			dims = base.EmbeddingDims
		}
		return EmbeddingState{Model: model, Dims: dims, Indexed: stat.Indexed, Total: total}, nil
	}

	stat, err := s.store.embeddingStats(ctx, baseID, current)
	if err != nil {
		return EmbeddingState{}, err
	}
	stale, err := s.store.countStaleEmbeddings(ctx, baseID, current)
	if err != nil {
		return EmbeddingState{}, err
	}
	dims := stat.Dims
	if dims == 0 && base.EmbeddingModel == current {
		// 库级维度只在模型一致时可信；换模型后旧维度不代表当前模型。
		dims = base.EmbeddingDims
	}
	return EmbeddingState{Model: current, Dims: dims, Indexed: stat.Indexed, Total: total, Stale: stale}, nil
}

// RebuildEmbeddings 删除知识库全部旧向量并重建。
//
// 为什么先删：换模型后旧向量维度/语义都不同，保留会让检索结果不可解释。
// 失败时旧索引已经清空，返回错误提示用户重试（界面据此显示未完成状态）。
func (s *Service) RebuildEmbeddings(ctx context.Context, baseID string) error {
	e := s.Embedder()
	if e == nil {
		return fmt.Errorf("no embedding model configured")
	}
	base, err := s.store.getBase(ctx, baseID)
	if err != nil {
		return err
	}
	if err := s.store.deleteEmbeddingsForBase(ctx, baseID); err != nil {
		return err
	}

	items, err := s.store.listItems(ctx, baseID)
	if err != nil {
		return err
	}
	for _, item := range items {
		chunks, err := s.store.listChunksForItem(ctx, item.ID)
		if err != nil {
			return err
		}
		if len(chunks) == 0 {
			continue
		}
		if err := s.embedItem(ctx, base, item.ID, chunks, true); err != nil {
			return fmt.Errorf("rebuild item %q: %w", item.Title, err)
		}
	}
	// 固化库级模型与维度，即使该库当前没有分块也要记住用户的选择。
	return s.store.setBaseEmbedding(ctx, baseID, e.ModelID(), e.Dims())
}

// searchHybrid 走「BM25 + 向量 + RRF」。
// 两路各取 topK*5（上限 200）候选，融合后取 topK，并回填来源字段。
func (s *Service) searchHybrid(ctx context.Context, query string, e Embedder, baseIDs []string, topK int) ([]Hit, error) {
	prefetch := topK * VectorOverfetch
	if prefetch > MaxVectorCandidates {
		prefetch = MaxVectorCandidates
	}

	bm25Hits, err := s.bm25Hits(ctx, query, baseIDs, prefetch)
	if err != nil {
		return nil, err
	}

	queryVecs, err := e.Embed(ctx, []string{query})
	if err != nil {
		// 向量不可用时不阻断：BM25 仍能给出结果。
		for i := range bm25Hits {
			bm25Hits[i].Source = "bm25"
		}
		return truncateHits(bm25Hits, topK), nil
	}
	if len(queryVecs) != 1 || len(queryVecs[0]) == 0 {
		return nil, fmt.Errorf("embedder returned no query vector")
	}

	// 流式扫描 + 有界堆：只保留前 prefetch 个候选，不把整库向量读进内存。
	vecCandidates, err := s.store.topVectorCandidates(
		ctx, normalizeVector(queryVecs[0]), baseIDs, e.ModelID(), prefetch)
	if err != nil {
		return nil, err
	}

	bm25Scored := make([]scoredChunk, len(bm25Hits))
	for i, hit := range bm25Hits {
		bm25Scored[i] = scoredChunk{ChunkID: hit.ChunkID, Score: hit.Score}
	}
	fused := rrfFuse(bm25Scored, vecCandidates, RRFK, 0.5)
	if len(fused) > topK {
		fused = fused[:topK]
	}

	ids := make([]string, len(fused))
	for i, item := range fused {
		ids[i] = item.ChunkID
	}
	bases, err := s.store.loadChunkBases(ctx, ids)
	if err != nil {
		return nil, err
	}
	sourceByID := make(map[string]string, len(ids))
	for _, hit := range bm25Hits {
		sourceByID[hit.ChunkID] = "bm25"
	}
	for _, c := range vecCandidates {
		if sourceByID[c.ChunkID] == "bm25" {
			sourceByID[c.ChunkID] = "hybrid"
		} else {
			sourceByID[c.ChunkID] = "vector"
		}
	}

	out := make([]Hit, 0, len(fused))
	for _, item := range fused {
		base, ok := bases[item.ChunkID]
		if !ok {
			continue
		}
		out = append(out, Hit{
			ChunkID:   base.ChunkID,
			ItemID:    base.ItemID,
			KBID:      base.KBID,
			Title:     base.Title,
			Index:     base.Index,
			CharStart: base.CharStart,
			CharEnd:   base.CharEnd,
			Text:      base.Text,
			Score:     item.Score,
			Source:    sourceByID[item.ChunkID],
		})
	}
	return out, nil
}

// bm25Hits 是纯 BM25 检索的复用入口（含短词回退与 LIKE 兜底）。
func (s *Service) bm25Hits(ctx context.Context, query string, baseIDs []string, topK int) ([]Hit, error) {
	match, short, fallback := BuildMatchQuery(query)
	if fallback {
		terms := short
		if len(terms) == 0 {
			terms = []string{query}
		}
		return s.store.searchLike(ctx, terms, baseIDs, topK)
	}
	hits, err := s.store.searchMatch(ctx, match, short, baseIDs, topK)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 && len(short) > 0 {
		return s.store.searchMatch(ctx, match, nil, baseIDs, topK)
	}
	return hits, nil
}

func truncateHits(hits []Hit, topK int) []Hit {
	if len(hits) <= topK {
		return hits
	}
	return hits[:topK]
}

// sortHitsByScore 是测试与调试用的稳定排序，避免同分时结果随 map 遍历抖动。
func sortHitsByScore(hits []Hit) {
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
}

// SetProgressCallback 注册索引进度回调。传 nil 取消。
//
// 回调在嵌入协程上执行，宿主必须先切回 UI 线程再改界面状态（铁律 5）。
func (s *Service) SetProgressCallback(fn func(itemID string, percent int)) {
	s.embedderMu.Lock()
	s.progress = fn
	s.embedderMu.Unlock()
}

// ListItemChunks 返回单条资料的分块（按序号）。
func (s *Service) ListItemChunks(ctx context.Context, itemID string) ([]Chunk, error) {
	if err := s.store.ensureItem(ctx, itemID); err != nil {
		return nil, err
	}
	return s.store.listChunksForItem(ctx, itemID)
}

// DeleteEmbeddingsForItem 删除单条资料的向量（重新索引前调用）。
func (s *Service) DeleteEmbeddingsForItem(ctx context.Context, itemID string) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete embeddings: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.store.deleteEmbeddingsForItem(ctx, tx, itemID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete embeddings: %w", err)
	}
	return nil
}

// RebuildEmbeddingsForItem 重新计算单条资料的向量。
//
// 与库级重建的区别：不动其他条目，失败也只影响这一条。
func (s *Service) RebuildEmbeddingsForItem(ctx context.Context, itemID string) error {
	item, err := s.store.getItem(ctx, itemID)
	if err != nil {
		return err
	}
	base, err := s.store.getBase(ctx, item.KBID)
	if err != nil {
		return err
	}
	chunks, err := s.store.listChunksForItem(ctx, itemID)
	if err != nil {
		return err
	}
	if err := s.embedItem(ctx, base, itemID, chunks, true); err != nil {
		// 不改 status：分块与 FTS 仍在，BM25 可检索；失败原因由 embedItem
		// 落 embedding_error，界面据此显示「嵌入失败」并提供重试。
		return err
	}
	return nil
}
