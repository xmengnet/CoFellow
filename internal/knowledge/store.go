package knowledge

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/sqliteutil"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS knowledge_bases (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  description     TEXT NOT NULL DEFAULT '',
  chunk_size      INTEGER NOT NULL DEFAULT 1024,
  chunk_overlap   INTEGER NOT NULL DEFAULT 200,
  chunk_strategy  TEXT NOT NULL DEFAULT 'structured',
  chunk_separator TEXT NOT NULL DEFAULT '\n\n',
  embedding_model TEXT NOT NULL DEFAULT '',
  embedding_dims  INTEGER NOT NULL DEFAULT 0,
  rerank_model    TEXT NOT NULL DEFAULT '',
  top_k           INTEGER NOT NULL DEFAULT 6,
  threshold       REAL NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_items (
  id            TEXT PRIMARY KEY,
  kb_id         TEXT NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
  title         TEXT NOT NULL,
  item_type     TEXT NOT NULL,
  source_path   TEXT NOT NULL DEFAULT '',
  relative_path TEXT NOT NULL DEFAULT '',
  content       TEXT NOT NULL,
  content_hash  TEXT NOT NULL,
  progress      INTEGER NOT NULL DEFAULT 0,
  status        TEXT NOT NULL,
  error         TEXT NOT NULL DEFAULT '',
  embedding_error TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS knowledge_items_kb_idx ON knowledge_items(kb_id, status);

CREATE TABLE IF NOT EXISTS knowledge_chunks (
  id         TEXT PRIMARY KEY,
  kb_id      TEXT NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
  item_id    TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
  idx        INTEGER NOT NULL,
  text       TEXT NOT NULL,
  char_start INTEGER NOT NULL,
  char_end   INTEGER NOT NULL,
  fts_rowid  INTEGER,
  created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS knowledge_chunks_item_idx
  ON knowledge_chunks(item_id, idx);
CREATE UNIQUE INDEX IF NOT EXISTS knowledge_chunks_fts_rowid_uniq
  ON knowledge_chunks(fts_rowid);

CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_chunks_fts USING fts5(
  text,
  content='knowledge_chunks',
  content_rowid='fts_rowid',
  tokenize='trigram'
);

-- 向量索引：每条分块一行，blob 为 little-endian float32。
-- 不建 ANN：桌面规模下 Go 内余弦扫描足够，且 sqlite-vec 是 CGO 扩展。
CREATE TABLE IF NOT EXISTS knowledge_embeddings (
  chunk_id   TEXT PRIMARY KEY REFERENCES knowledge_chunks(id) ON DELETE CASCADE,
  kb_id      TEXT NOT NULL,
  item_id    TEXT NOT NULL,
  model_id   TEXT NOT NULL,
  dims       INTEGER NOT NULL,
  text_hash  TEXT NOT NULL,
  embedding  BLOB NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS knowledge_embeddings_kb_idx ON knowledge_embeddings(kb_id);

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_ai AFTER INSERT ON knowledge_chunks BEGIN
  UPDATE knowledge_chunks
    SET fts_rowid = (SELECT COALESCE(MAX(fts_rowid), 0) + 1 FROM knowledge_chunks)
    WHERE id = NEW.id;
  INSERT INTO knowledge_chunks_fts(rowid, text)
    SELECT fts_rowid, text FROM knowledge_chunks WHERE id = NEW.id;
END;

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_ad AFTER DELETE ON knowledge_chunks BEGIN
  INSERT INTO knowledge_chunks_fts(knowledge_chunks_fts, rowid, text)
    VALUES ('delete', OLD.fts_rowid, OLD.text);
END;

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_au AFTER UPDATE OF text ON knowledge_chunks BEGIN
  INSERT INTO knowledge_chunks_fts(knowledge_chunks_fts, rowid, text)
    VALUES ('delete', OLD.fts_rowid, OLD.text);
  INSERT INTO knowledge_chunks_fts(rowid, text) VALUES (NEW.fts_rowid, NEW.text);
END;
`

type store struct {
	db *sql.DB
}

func newStore(path string) (*store, error) {
	db, err := sql.Open("sqlite", sqliteutil.DSN(path))
	if err != nil {
		return nil, fmt.Errorf("open knowledge db: %w", err)
	}
	// modernc SQLite 单写者；串行化连接避免测试与后台导入争锁。
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init knowledge schema: %w", err)
	}
	// 旧库没有 progress 列（P0 只写 ready/failed）；补列并给已完成条目置 100。
	if err := ensureItemProgressColumn(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	// 旧库没有 embedding_error 列：补列后历史条目视为「没有嵌入失败」。
	if err := ensureItemEmbeddingErrorColumn(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

func (s *store) Close() error { return s.db.Close() }

func (s *store) createBase(ctx context.Context, b *Base) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO knowledge_bases
  (id, name, description, chunk_size, chunk_overlap, chunk_strategy, chunk_separator,
   embedding_model, embedding_dims, rerank_model, top_k, threshold, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.Name, b.Description, b.ChunkSize, b.ChunkOverlap, b.ChunkStrategy, b.ChunkSeparator,
		b.EmbeddingModel, b.EmbeddingDims, b.RerankModel, b.TopK, b.Threshold,
		b.CreatedAt.Unix(), b.UpdatedAt.Unix(),
	)
	if err != nil {
		return fmt.Errorf("create knowledge base: %w", err)
	}
	return nil
}

func (s *store) getBase(ctx context.Context, id string) (*Base, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, name, description, chunk_size, chunk_overlap, chunk_strategy, chunk_separator,
       embedding_model, embedding_dims, rerank_model, top_k, threshold, created_at, updated_at
FROM knowledge_bases WHERE id = ?`, id)
	var b Base
	var created, updated int64
	if err := row.Scan(&b.ID, &b.Name, &b.Description, &b.ChunkSize, &b.ChunkOverlap,
		&b.ChunkStrategy, &b.ChunkSeparator, &b.EmbeddingModel, &b.EmbeddingDims,
		&b.RerankModel, &b.TopK, &b.Threshold, &created, &updated); err != nil {
		return nil, fmt.Errorf("get knowledge base %s: %w", id, err)
	}
	b.CreatedAt = time.Unix(created, 0)
	b.UpdatedAt = time.Unix(updated, 0)
	return &b, nil
}

func (s *store) listBases(ctx context.Context) ([]Base, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, description, chunk_size, chunk_overlap, chunk_strategy, chunk_separator,
       embedding_model, embedding_dims, rerank_model, top_k, threshold, created_at, updated_at
FROM knowledge_bases ORDER BY created_at ASC`)
	if err != nil {
		return nil, fmt.Errorf("list knowledge bases: %w", err)
	}
	defer rows.Close()

	var out []Base
	for rows.Next() {
		var b Base
		var created, updated int64
		if err := rows.Scan(&b.ID, &b.Name, &b.Description, &b.ChunkSize, &b.ChunkOverlap,
			&b.ChunkStrategy, &b.ChunkSeparator, &b.EmbeddingModel, &b.EmbeddingDims,
			&b.RerankModel, &b.TopK, &b.Threshold, &created, &updated); err != nil {
			return nil, fmt.Errorf("scan knowledge base: %w", err)
		}
		b.CreatedAt = time.Unix(created, 0)
		b.UpdatedAt = time.Unix(updated, 0)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *store) insertItem(ctx context.Context, tx *sql.Tx, item *Item) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO knowledge_items
  (id, kb_id, title, item_type, source_path, relative_path, content, content_hash,
   progress, status, error, embedding_error, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.KBID, item.Title, item.ItemType, item.SourcePath, item.RelativePath,
		item.Content, item.ContentHash, item.Progress, item.Status, item.Error, item.EmbeddingError,
		item.CreatedAt.Unix(), item.UpdatedAt.Unix(),
	)
	if err != nil {
		return fmt.Errorf("insert knowledge item: %w", err)
	}
	return nil
}

func (s *store) insertChunks(ctx context.Context, tx *sql.Tx, chunks []Chunk) error {
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO knowledge_chunks (id, kb_id, item_id, idx, text, char_start, char_end, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare chunk insert: %w", err)
	}
	defer stmt.Close()

	for _, c := range chunks {
		if _, err := stmt.ExecContext(ctx, c.ID, c.KBID, c.ItemID, c.Index, c.Text,
			c.CharStart, c.CharEnd, c.CreatedAt.Unix()); err != nil {
			return fmt.Errorf("insert chunk %s: %w", c.ID, err)
		}
	}
	return nil
}

func (s *store) getItem(ctx context.Context, id string) (*Item, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, kb_id, title, item_type, source_path, relative_path, content, content_hash,
       progress, status, error, embedding_error, created_at, updated_at
FROM knowledge_items WHERE id = ?`, id)
	var item Item
	var created, updated int64
	if err := row.Scan(&item.ID, &item.KBID, &item.Title, &item.ItemType, &item.SourcePath,
		&item.RelativePath, &item.Content, &item.ContentHash, &item.Progress, &item.Status, &item.Error,
		&item.EmbeddingError, &created, &updated); err != nil {
		return nil, fmt.Errorf("get knowledge item %s: %w", id, err)
	}
	item.CreatedAt = time.Unix(created, 0)
	item.UpdatedAt = time.Unix(updated, 0)
	item.SizeBytes = len(item.Content)
	return &item, nil
}

func (s *store) listItems(ctx context.Context, kbID string) ([]Item, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, kb_id, title, item_type, source_path, relative_path, content_hash,
       length(content), progress, status, error, embedding_error, created_at, updated_at
FROM knowledge_items WHERE kb_id = ? ORDER BY created_at ASC`, kbID)
	if err != nil {
		return nil, fmt.Errorf("list knowledge items: %w", err)
	}
	defer rows.Close()

	var out []Item
	for rows.Next() {
		var item Item
		var created, updated int64
		if err := rows.Scan(&item.ID, &item.KBID, &item.Title, &item.ItemType, &item.SourcePath,
			&item.RelativePath, &item.ContentHash, &item.SizeBytes, &item.Progress, &item.Status, &item.Error,
			&item.EmbeddingError, &created, &updated); err != nil {
			return nil, fmt.Errorf("scan knowledge item: %w", err)
		}
		item.CreatedAt = time.Unix(created, 0)
		item.UpdatedAt = time.Unix(updated, 0)
		out = append(out, item)
	}
	return out, rows.Err()
}

// deleteItem 显式删除分块再删条目：SQLite 的外键级联不会触发 AFTER DELETE 触发器
// （除非开启 recursive_triggers），FTS 索引会残留。
func (s *store) deleteItem(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete item: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_chunks WHERE item_id = ?`, id); err != nil {
		return fmt.Errorf("delete item chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_items WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete item: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete item: %w", err)
	}
	// 删除成功后按门槛回收空间；回收失败不影响删除结果（下次删除/重建会再试）。
	_ = s.reclaimSpace(ctx)
	return nil
}

// 空间回收门槛（与 Cherry Studio 一致）：空闲页占比 ≥20% 且 ≥8MB 才 VACUUM。
// 低于任一门槛直接返回，避免为少量删除重写整个库文件；空闲页后续写入也会复用。
var (
	vacuumMinFreelistRatio       = 0.2
	vacuumMinFreedBytes    int64 = 8 << 20
)

// reclaimSpace 回收删除后留下的空间：先让 FTS5 合并并丢弃已删段的残留，
// 再在空闲页超过门槛时 VACUUM 把空间还给操作系统。
//
// FTS 的 optimize 与 VACUUM 共用门槛：外部内容 FTS 的删除只是把段标记为已删，
// VACUUM 本身回收不到那些残留，所以只在确实要重写整个库文件时才付这份代价。
func (s *store) reclaimSpace(ctx context.Context) error {
	// 先把 WAL 合回主库，否则刚删除的空闲页还在 WAL 里，freelist_count 看不到。
	var busy, logFrames, checkpointed int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("checkpoint knowledge db: %w", err)
	}

	pageSize, err := s.pragmaInt(ctx, "page_size")
	if err != nil {
		return err
	}
	pageCount, err := s.pragmaInt(ctx, "page_count")
	if err != nil {
		return err
	}
	freelist, err := s.pragmaInt(ctx, "freelist_count")
	if err != nil {
		return err
	}
	ratio := 0.0
	if pageCount > 0 {
		ratio = float64(freelist) / float64(pageCount)
	}
	if ratio < vacuumMinFreelistRatio || freelist*pageSize < vacuumMinFreedBytes {
		return nil
	}

	if _, err := s.db.ExecContext(ctx, `INSERT INTO knowledge_chunks_fts(knowledge_chunks_fts) VALUES('optimize')`); err != nil {
		return fmt.Errorf("optimize knowledge fts: %w", err)
	}
	// VACUUM 不能在事务里跑（这里是 autocommit）；它会重写库文件并写进 WAL，
	// 完成后再 checkpoint 一次把 WAL 截断，空间才真正还给操作系统。
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("vacuum knowledge db: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("checkpoint knowledge db after vacuum: %w", err)
	}
	return nil
}

// pragmaInt 读取单值整型 PRAGMA（如 page_count / freelist_count）。
func (s *store) pragmaInt(ctx context.Context, name string) (int64, error) {
	var v int64
	if err := s.db.QueryRowContext(ctx, "PRAGMA "+name).Scan(&v); err != nil {
		return 0, fmt.Errorf("inspect %s: %w", name, err)
	}
	return v, nil
}

func (s *store) listChunks(ctx context.Context, kbID string) ([]Chunk, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, kb_id, item_id, idx, text, char_start, char_end, created_at
FROM knowledge_chunks WHERE kb_id = ? ORDER BY item_id, idx`, kbID)
	if err != nil {
		return nil, fmt.Errorf("list chunks: %w", err)
	}
	defer rows.Close()

	var out []Chunk
	for rows.Next() {
		var c Chunk
		var created int64
		if err := rows.Scan(&c.ID, &c.KBID, &c.ItemID, &c.Index, &c.Text,
			&c.CharStart, &c.CharEnd, &created); err != nil {
			return nil, fmt.Errorf("scan chunk: %w", err)
		}
		c.CreatedAt = time.Unix(created, 0)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *store) searchMatch(ctx context.Context, match string, short []string, baseIDs []string, topK int) ([]Hit, error) {
	var q strings.Builder
	q.WriteString(`
SELECT c.id, c.item_id, c.kb_id, c.idx, i.title, c.text, c.char_start, c.char_end,
       bm25(knowledge_chunks_fts) AS score
FROM knowledge_chunks_fts
JOIN knowledge_chunks c ON c.fts_rowid = knowledge_chunks_fts.rowid
JOIN knowledge_items i ON i.id = c.item_id
WHERE knowledge_chunks_fts MATCH ? AND i.status = ?`)
	args := []any{match, StatusReady}

	if len(baseIDs) > 0 {
		q.WriteString(" AND c.kb_id IN (" + placeholders(len(baseIDs)) + ")")
		for _, id := range baseIDs {
			args = append(args, id)
		}
	}
	for _, term := range short {
		q.WriteString(` AND c.text LIKE ? ESCAPE '\'`)
		args = append(args, LikePattern(term))
	}
	q.WriteString(" ORDER BY score ASC LIMIT ?")
	args = append(args, topK)

	rows, err := s.db.QueryContext(ctx, q.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("search chunks: %w", err)
	}
	defer rows.Close()

	var hits []Hit
	for rows.Next() {
		var h Hit
		var raw float64
		if err := rows.Scan(&h.ChunkID, &h.ItemID, &h.KBID, &h.Index, &h.Title,
			&h.Text, &h.CharStart, &h.CharEnd, &raw); err != nil {
			return nil, fmt.Errorf("scan search hit: %w", err)
		}
		// bm25() 越小越相关，统一翻转为「越大越好」。
		h.Score = -raw
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func (s *store) searchLike(ctx context.Context, terms []string, baseIDs []string, topK int) ([]Hit, error) {
	if len(terms) == 0 {
		return nil, nil
	}
	var q strings.Builder
	q.WriteString(`
SELECT c.id, c.item_id, c.kb_id, c.idx, i.title, c.text, c.char_start, c.char_end
FROM knowledge_chunks c
JOIN knowledge_items i ON i.id = c.item_id
WHERE i.status = ?`)
	args := []any{StatusReady}

	if len(baseIDs) > 0 {
		q.WriteString(" AND c.kb_id IN (" + placeholders(len(baseIDs)) + ")")
		for _, id := range baseIDs {
			args = append(args, id)
		}
	}
	for _, term := range terms {
		q.WriteString(` AND c.text LIKE ? ESCAPE '\'`)
		args = append(args, LikePattern(term))
	}
	q.WriteString(" ORDER BY length(c.text) ASC LIMIT ?")
	args = append(args, topK)

	rows, err := s.db.QueryContext(ctx, q.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("search chunks by like: %w", err)
	}
	defer rows.Close()

	var hits []Hit
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.ChunkID, &h.ItemID, &h.KBID, &h.Index, &h.Title,
			&h.Text, &h.CharStart, &h.CharEnd); err != nil {
			return nil, fmt.Errorf("scan like hit: %w", err)
		}
		h.Score = 1
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// ensureItemProgressColumn 为旧库补 progress 列。
//
// P0 的条目只有 ready/failed 两态，引入进度后旧行默认 0，会被界面误读成
// 「嵌入卡在 0%」。已完成（ready）的旧条目直接置 100。
func ensureItemProgressColumn(db *sql.DB) error {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('knowledge_items') WHERE name = 'progress'`).Scan(&count); err != nil {
		return fmt.Errorf("inspect knowledge_items schema: %w", err)
	}
	if count > 0 {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE knowledge_items ADD COLUMN progress INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("add progress column: %w", err)
	}
	_, err := db.Exec(`UPDATE knowledge_items SET progress = 100 WHERE status = 'ready'`)
	return err
}

// ensureItemEmbeddingErrorColumn 为旧库补 embedding_error 列。
// 默认空串表示「没有嵌入失败」，历史条目不需要回填。
func ensureItemEmbeddingErrorColumn(db *sql.DB) error {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('knowledge_items') WHERE name = 'embedding_error'`).Scan(&count); err != nil {
		return fmt.Errorf("inspect knowledge_items schema: %w", err)
	}
	if count > 0 {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE knowledge_items ADD COLUMN embedding_error TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add embedding_error column: %w", err)
	}
	return nil
}

// setItemProgress 更新条目的索引进度与状态。
func (s *store) setItemProgress(ctx context.Context, itemID string, progress int, status string) error {
	if _, err := s.db.ExecContext(ctx, `
UPDATE knowledge_items SET progress = ?, status = ?, updated_at = unixepoch() WHERE id = ?`,
		progress, status, itemID); err != nil {
		return fmt.Errorf("update item progress: %w", err)
	}
	return nil
}

// ensureItem 确认条目存在，不存在时返回可读错误。
func (s *store) ensureItem(ctx context.Context, itemID string) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM knowledge_items WHERE id = ?`, itemID).Scan(&n); err != nil {
		return fmt.Errorf("inspect knowledge item: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("knowledge item %s not found", itemID)
	}
	return nil
}

// updateBase 写回知识库的可调参数。
func (s *store) updateBase(ctx context.Context, b *Base) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE knowledge_bases SET
  name = ?, description = ?, chunk_size = ?, chunk_overlap = ?,
  top_k = ?, threshold = ?, updated_at = ?
WHERE id = ?`,
		b.Name, b.Description, b.ChunkSize, b.ChunkOverlap, b.TopK, b.Threshold,
		b.UpdatedAt.Unix(), b.ID)
	if err != nil {
		return fmt.Errorf("update knowledge base: %w", err)
	}
	return nil
}

// recordSkippedEmpty 把空文档记为失败，避免界面上出现一个永远 0% 的条目。
func (s *store) markItemFailed(ctx context.Context, itemID, reason string) error {
	if _, err := s.db.ExecContext(ctx, `
UPDATE knowledge_items SET status = ?, error = ?, updated_at = unixepoch() WHERE id = ?`,
		StatusFailed, reason, itemID); err != nil {
		return fmt.Errorf("mark item failed: %w", err)
	}
	return nil
}

// markItemEmbeddingFailed 记录向量索引失败原因，但保持 status=ready。
//
// 为什么不动 status：条目的分块与 FTS 已经写入，BM25 仍可检索；
// 把整条资料标成 failed 会让它从检索结果里消失，代价远大于收益。
func (s *store) markItemEmbeddingFailed(ctx context.Context, itemID, reason string) error {
	if _, err := s.db.ExecContext(ctx, `
UPDATE knowledge_items SET embedding_error = ?, updated_at = unixepoch() WHERE id = ?`,
		reason, itemID); err != nil {
		return fmt.Errorf("mark item embedding failed: %w", err)
	}
	return nil
}

// clearItemEmbeddingError 在向量索引成功后清掉历史失败原因。
func (s *store) clearItemEmbeddingError(ctx context.Context, itemID string) error {
	if _, err := s.db.ExecContext(ctx, `
UPDATE knowledge_items SET embedding_error = '', updated_at = unixepoch() WHERE id = ?`,
		itemID); err != nil {
		return fmt.Errorf("clear item embedding error: %w", err)
	}
	return nil
}

// RecoverInterruptedIndexing 把上次进程退出时仍在索引中的条目标记为可重试。
//
// 为什么不能自动续跑：嵌入是可能计费的外部调用，静默重跑会在用户不知情时
// 产生费用；规范 §9 明确要求「重启后置 failed，不自动重试」。
// progress < 100 且 status = ready 的条目就是「索引做了一半」的证据。
//
// 条件不能写成 progress > 0：第一批嵌入完成前退出时 progress 仍是 0，
// 这类条目会永远停在「就绪 0%」。纯 BM25 库在 embedItem 里已置 100，
// 不会被误伤。
func (s *store) recoverInterruptedIndexing(ctx context.Context) (int, error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE knowledge_items
SET status = ?, error = '索引被中断，可点「重新索引」继续', progress = 0, updated_at = unixepoch()
WHERE status = ? AND progress < 100`,
		StatusInterrupted, StatusReady)
	if err != nil {
		return 0, fmt.Errorf("recover interrupted indexing: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// getChunk 按 ID 读取单个分块。
func (s *store) getChunk(ctx context.Context, chunkID string) (*Chunk, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, kb_id, item_id, idx, text, char_start, char_end, created_at
FROM knowledge_chunks WHERE id = ?`, chunkID)
	var c Chunk
	var created int64
	if err := row.Scan(&c.ID, &c.KBID, &c.ItemID, &c.Index, &c.Text,
		&c.CharStart, &c.CharEnd, &created); err != nil {
		return nil, fmt.Errorf("get chunk %s: %w", chunkID, err)
	}
	c.CreatedAt = time.Unix(created, 0)
	return &c, nil
}
