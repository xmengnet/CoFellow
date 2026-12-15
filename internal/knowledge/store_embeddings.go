package knowledge

import (
	"container/heap"
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

// embeddingRow 是向量表读取时的一行。
type embeddingRow struct {
	ChunkID string
	ItemID  string
	KBID    string
	ModelID string
	// TextHash 是分块文本的哈希，用于跨条目/跨库复用同一段文本的向量。
	// 它必须是文本哈希而不是向量哈希：后者每次嵌入都不同，去重永远不命中。
	TextHash string
	Vec      []float32
}

// chunkHitBase 是向量与 BM25 两路共用的正文/来源字段。
type chunkHitBase struct {
	ChunkID   string
	ItemID    string
	KBID      string
	Index     int
	Title     string
	Text      string
	CharStart int
	CharEnd   int
}

// embeddingStat 是某知识库的向量索引统计。
type embeddingStat struct {
	ModelID string
	Dims    int
	Indexed int
}

// topVectorCandidates 流式扫描向量表，只保留分数最高的 limit 个候选。
//
// 不把全部向量读进内存：几万块 × 1536 维就是数百 MB，而检索只需要前 limit 个。
// 内存占用从 O(N×D) 降到 O(K×D)；分数直接在 BLOB 上点积（见 dotFromBlob）。
// 按 modelID 过滤：换模型后旧向量不参与检索（约定「换模型必须重建」）。
//
// 可见性口径与 BM25 路一致：只返回 status=ready 条目的分块。
// 索引中断/失败条目可能留下已写入的部分向量，它们必须从检索结果里消失。
func (s *store) topVectorCandidates(ctx context.Context, query []float32, baseIDs []string, modelID string, limit int) ([]scoredChunk, error) {
	if limit <= 0 || len(query) == 0 || modelID == "" {
		return nil, nil
	}
	q := `SELECT e.chunk_id, e.embedding
FROM knowledge_embeddings e
JOIN knowledge_chunks c ON c.id = e.chunk_id
JOIN knowledge_items i ON i.id = c.item_id
WHERE e.model_id = ? AND i.status = ?`
	args := []any{modelID, StatusReady}
	if len(baseIDs) > 0 {
		q += ` AND e.kb_id IN (` + placeholders(len(baseIDs)) + `)`
		for _, id := range baseIDs {
			args = append(args, id)
		}
	}

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("scan embeddings: %w", err)
	}
	defer rows.Close()

	h := &candidateHeap{}
	heap.Init(h)
	for rows.Next() {
		var chunkID string
		var blob []byte
		if err := rows.Scan(&chunkID, &blob); err != nil {
			return nil, fmt.Errorf("scan embedding: %w", err)
		}
		// 查询向量与落库向量都已归一化，这里直接按 BLOB 点积等价于余弦，
		// 不解码整行也不重复算范数；坏向量/维度不符/零向量得 0 分，被过滤掉。
		score := dotFromBlob(query, blob)
		if score <= 0 {
			continue
		}
		if h.Len() < limit {
			heap.Push(h, scoredChunk{ChunkID: chunkID, Score: score})
			continue
		}
		if score <= (*h)[0].Score {
			continue
		}
		(*h)[0] = scoredChunk{ChunkID: chunkID, Score: score}
		heap.Fix(h, 0)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]scoredChunk, h.Len())
	copy(out, *h)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score == out[j].Score {
			return out[i].ChunkID < out[j].ChunkID
		}
		return out[i].Score > out[j].Score
	})
	return out, nil
}

// candidateHeap 是「保留分数最高的 limit 个」的最小堆：
// 堆顶是当前入选者里分数最低的那个，新候选只需与堆顶比较。
type candidateHeap []scoredChunk

func (h candidateHeap) Len() int           { return len(h) }
func (h candidateHeap) Less(i, j int) bool { return h[i].Score < h[j].Score }
func (h candidateHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *candidateHeap) Push(x any) { *h = append(*h, x.(scoredChunk)) }

func (h *candidateHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

// loadChunkBases 批量读取分块正文与条目标题，供融合后补全结果。
func (s *store) loadChunkBases(ctx context.Context, chunkIDs []string) (map[string]chunkHitBase, error) {
	if len(chunkIDs) == 0 {
		return map[string]chunkHitBase{}, nil
	}
	q := `SELECT c.id, c.item_id, c.kb_id, c.idx, i.title, c.text, c.char_start, c.char_end
FROM knowledge_chunks c JOIN knowledge_items i ON i.id = c.item_id
WHERE c.id IN (` + placeholders(len(chunkIDs)) + `)`
	args := make([]any, len(chunkIDs))
	for i, id := range chunkIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("load chunks: %w", err)
	}
	defer rows.Close()

	out := make(map[string]chunkHitBase, len(chunkIDs))
	for rows.Next() {
		var b chunkHitBase
		if err := rows.Scan(&b.ChunkID, &b.ItemID, &b.KBID, &b.Index, &b.Title,
			&b.Text, &b.CharStart, &b.CharEnd); err != nil {
			return nil, fmt.Errorf("scan chunk: %w", err)
		}
		out[b.ChunkID] = b
	}
	return out, rows.Err()
}

// upsertEmbeddings 在一个事务里写入分块向量；已存在的 chunk 覆盖，保证重建幂等。
func (s *store) upsertEmbeddings(ctx context.Context, tx *sql.Tx, rows []embeddingRow) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO knowledge_embeddings (chunk_id, kb_id, item_id, model_id, dims, text_hash, embedding, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, unixepoch())
ON CONFLICT(chunk_id) DO UPDATE SET
  model_id=excluded.model_id, dims=excluded.dims, text_hash=excluded.text_hash,
  embedding=excluded.embedding, created_at=excluded.created_at`)
	if err != nil {
		return fmt.Errorf("prepare embedding upsert: %w", err)
	}
	defer stmt.Close()

	for _, row := range rows {
		if len(row.Vec) == 0 {
			continue
		}
		blob := make([]byte, len(row.Vec)*4)
		for i, f := range row.Vec {
			binary.LittleEndian.PutUint32(blob[i*4:], math.Float32bits(f))
		}
		if _, err := stmt.ExecContext(ctx, row.ChunkID, row.KBID, row.ItemID, row.ModelID,
			len(row.Vec), row.TextHash, blob); err != nil {
			return fmt.Errorf("upsert embedding %s: %w", row.ChunkID, err)
		}
	}
	return nil
}

// loadEmbeddingsByTextHash 按「模型 + 文本哈希」查已有向量，供导入去重复用。
//
// 不按 kb_id 过滤：同一模型下相同文本的向量必然相同，跨库复用是安全的，
// 也是重复导入同一份资料时省下嵌入费用的关键。
func (s *store) loadEmbeddingsByTextHash(ctx context.Context, modelID string, hashes []string) (map[string][]float32, error) {
	out := make(map[string][]float32, len(hashes))
	if len(hashes) == 0 || modelID == "" {
		return out, nil
	}
	q := `SELECT text_hash, embedding FROM knowledge_embeddings
WHERE model_id = ? AND text_hash IN (` + placeholders(len(hashes)) + `)`
	args := make([]any, 0, len(hashes)+1)
	args = append(args, modelID)
	for _, h := range hashes {
		args = append(args, h)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("load embeddings by text hash: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var hash string
		var blob []byte
		if err := rows.Scan(&hash, &blob); err != nil {
			return nil, fmt.Errorf("scan embedding by hash: %w", err)
		}
		vec, err := DecodeVector(blob)
		if err != nil {
			// 单条坏向量不应让整次导入失败：跳过它，让该文本重新嵌入。
			continue
		}
		out[hash] = vec
	}
	return out, rows.Err()
}

// deleteEmbeddingsForItem 删除某条目的全部向量（删除或重建前调用）。
func (s *store) deleteEmbeddingsForItem(ctx context.Context, tx *sql.Tx, itemID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_embeddings WHERE item_id = ?`, itemID); err != nil {
		return fmt.Errorf("delete embeddings for item: %w", err)
	}
	return nil
}

// deleteEmbeddingsForBase 清空知识库向量（重建入口使用）。
func (s *store) deleteEmbeddingsForBase(ctx context.Context, baseID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM knowledge_embeddings WHERE kb_id = ?`, baseID); err != nil {
		return fmt.Errorf("delete embeddings for base: %w", err)
	}
	return nil
}

// embeddingStats 返回知识库的向量统计；modelID 非空时只统计该模型。
// 没有任何向量时 ModelID 为空。
func (s *store) embeddingStats(ctx context.Context, baseID, modelID string) (embeddingStat, error) {
	q := `SELECT COALESCE(MAX(model_id), ''), COALESCE(MAX(dims), 0), COUNT(*)
FROM knowledge_embeddings WHERE kb_id = ?`
	args := []any{baseID}
	if modelID != "" {
		q += ` AND model_id = ?`
		args = append(args, modelID)
	}
	row := s.db.QueryRowContext(ctx, q, args...)
	var stat embeddingStat
	if err := row.Scan(&stat.ModelID, &stat.Dims, &stat.Indexed); err != nil {
		return stat, fmt.Errorf("embedding stats: %w", err)
	}
	return stat, nil
}

// countStaleEmbeddings 统计不属于当前模型的遗留向量数。
// 换模型后这些向量不参与检索，界面需要把它们与「已索引」区分开。
func (s *store) countStaleEmbeddings(ctx context.Context, baseID, modelID string) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM knowledge_embeddings WHERE kb_id = ? AND model_id != ?`,
		baseID, modelID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count stale embeddings: %w", err)
	}
	return n, nil
}

// countChunks 统计知识库的分块总数（用于「已索引 / 总数」）。
func (s *store) countChunks(ctx context.Context, baseID string) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM knowledge_chunks WHERE kb_id = ?`, baseID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count chunks: %w", err)
	}
	return n, nil
}

// listChunkIDsForItem 取某条目的分块 ID（导入后生成向量用）。
func (s *store) listChunksForItem(ctx context.Context, itemID string) ([]Chunk, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, kb_id, item_id, idx, text, char_start, char_end, created_at
FROM knowledge_chunks WHERE item_id = ? ORDER BY idx`, itemID)
	if err != nil {
		return nil, fmt.Errorf("list item chunks: %w", err)
	}
	defer rows.Close()

	var out []Chunk
	for rows.Next() {
		var c Chunk
		var created int64
		if err := rows.Scan(&c.ID, &c.KBID, &c.ItemID, &c.Index, &c.Text,
			&c.CharStart, &c.CharEnd, &created); err != nil {
			return nil, fmt.Errorf("scan item chunk: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// updateItemEmbeddingState 记录条目向量索引状态（库级元数据用）。
// 目前条目状态只有 ready/failed；向量失败不回滚条目，只把库级 embedding 状态置为未完成，
// 用户可点「重建索引」补齐。

// scoredChunk 是融合前的中间结果。
type scoredChunk struct {
	ChunkID string
	Score   float64
}

// rrfFuse 按 Reciprocal Rank Fusion 合并两路排名。
//
// score = Σ 1/(k + rank)，rank 从 1 开始；同一 chunk 在两路都出现会累加。
// 不依赖原始分数的量纲，因此 BM25 与余弦可以直接融合。
func rrfFuse(bm25, vector []scoredChunk, k int, alpha float64) []scoredChunk {
	if k <= 0 {
		k = RRFK
	}
	if alpha <= 0 || alpha >= 1 {
		alpha = 0.5
	}
	fused := make(map[string]float64, len(bm25)+len(vector))
	for i, item := range bm25 {
		fused[item.ChunkID] += (1 - alpha) / float64(k+i+1)
	}
	for i, item := range vector {
		fused[item.ChunkID] += alpha / float64(k+i+1)
	}

	out := make([]scoredChunk, 0, len(fused))
	for id, score := range fused {
		out = append(out, scoredChunk{ChunkID: id, Score: score})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score == out[j].Score {
			return out[i].ChunkID < out[j].ChunkID
		}
		return out[i].Score > out[j].Score
	})
	return out
}

// setBaseEmbedding 把嵌入模型与维度固化到知识库。
// 换模型时必须配合 RebuildEmbeddings：这里只改元数据，不触碰旧向量。
func (s *store) setBaseEmbedding(ctx context.Context, baseID, modelID string, dims int) error {
	if _, err := s.db.ExecContext(ctx, `
UPDATE knowledge_bases SET embedding_model = ?, embedding_dims = ?, updated_at = unixepoch()
WHERE id = ?`, modelID, dims, baseID); err != nil {
		return fmt.Errorf("set base embedding metadata: %w", err)
	}
	return nil
}

// countEmbeddings 统计目标范围内可用于检索的向量数（用于判断能否走混合检索）。
// 口径与 topVectorCandidates 一致：只算 status=ready 条目的向量，
// 否则只有中断条目残留向量的库仍会走混合检索并多付一次查询嵌入调用。
func (s *store) countEmbeddings(ctx context.Context, baseIDs []string, modelID string) (int, error) {
	q := `SELECT COUNT(*)
FROM knowledge_embeddings e
JOIN knowledge_chunks c ON c.id = e.chunk_id
JOIN knowledge_items i ON i.id = c.item_id
WHERE e.model_id = ? AND i.status = ?`
	args := []any{modelID, StatusReady}
	if len(baseIDs) > 0 {
		q += ` AND e.kb_id IN (` + placeholders(len(baseIDs)) + `)`
		for _, id := range baseIDs {
			args = append(args, id)
		}
	}
	var n int
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count embeddings: %w", err)
	}
	return n, nil
}
