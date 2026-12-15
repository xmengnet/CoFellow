package knowledge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxSearchTopK = 100

// Service 是知识库的编排层：只依赖 store，不感知 HTTP、窗口或 Agent。
type Service struct {
	store *store
	// embedder 是创建知识库时用户在界面选定的嵌入模型；空表示纯 BM25。
	// 导入时按它生成向量，检索时按它计算查询向量并走混合排序。
	embedderMu sync.RWMutex
	embedder   Embedder
	// reranker 是可选的重排器；nil 表示不重排（规范 §6.6）。
	reranker Reranker
	// progress 是索引进度回调（可选）：条目向量按批推进时调用，
	// 宿主用它把百分比推给界面。参数是 itemID 与 0~100 的进度。
	progress func(itemID string, percent int)
	// createDefaults 是「新建知识库」的默认分块与检索参数，由宿主从配置注入。
	// 零值（未注入）时 CreateBase 回落到包级默认常量。
	// 用 RWMutex 保护：配置热更可能来自后台协程，建库调用来自 UI/工具协程。
	createDefaultsMu sync.RWMutex
	createDefaults   CreateDefaults
	// queue 串行执行异步导入任务（见 jobs.go）。
	queue *importQueue
}

// Open 打开（必要时创建）指定路径的知识库数据库。
func Open(path string) (*Service, error) {
	if path == "" {
		return nil, fmt.Errorf("knowledge db path is empty")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create knowledge dir: %w", err)
		}
	}
	st, err := newStore(path)
	if err != nil {
		return nil, err
	}
	return &Service{store: st, queue: newImportQueue()}, nil
}

// Close 关闭知识库服务。
//
// 先取消并等待运行中的导入任务：后台协程会持续写 SQLite，
// 直接关库会让它拿到「database is closed」并丢掉任务终态。
func (s *Service) Close() error {
	if s == nil || s.store == nil {
		return nil
	}
	s.waitRunning()
	return s.store.Close()
}

// SetCreateDefaults 注入「新建知识库」的默认分块与检索参数。
// 宿主在启动与配置热更时调用；零值字段仍回落到包级默认常量。
func (s *Service) SetCreateDefaults(d CreateDefaults) {
	if s == nil {
		return
	}
	s.createDefaultsMu.Lock()
	s.createDefaults = d
	s.createDefaultsMu.Unlock()
}

// effectiveCreateDefaults 返回实际生效的建库默认值：注入值优先，零值回落常量。
func (s *Service) effectiveCreateDefaults() CreateDefaults {
	s.createDefaultsMu.RLock()
	d := s.createDefaults
	s.createDefaultsMu.RUnlock()

	if d.ChunkSize <= 0 {
		d.ChunkSize = DefaultChunkSize
	}
	if d.ChunkOverlap < 0 {
		d.ChunkOverlap = DefaultChunkOverlap
	}
	// 未注入重叠（0）视为使用默认；注入了但与分块不匹配也回落到默认，避免建出非法库。
	if d.ChunkOverlap == 0 {
		d.ChunkOverlap = DefaultChunkOverlap
	}
	if d.ChunkOverlap >= d.ChunkSize {
		d.ChunkOverlap = DefaultChunkOverlap
		if d.ChunkOverlap >= d.ChunkSize {
			d.ChunkOverlap = 0
		}
	}
	if d.TopK <= 0 {
		d.TopK = DefaultTopK
	}
	if strings.TrimSpace(d.Strategy) == "" {
		d.Strategy = DefaultChunkStrategy
	}
	if d.Separator == "" {
		d.Separator = "\n\n"
	}
	return d
}

// CreateBase 创建一个知识库，分块与检索参数使用（可配置的）默认值。
func (s *Service) CreateBase(ctx context.Context, name, description string) (*Base, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("knowledge base name is required")
	}
	def := s.effectiveCreateDefaults()
	now := time.Now()
	base := &Base{
		ID:             newID("kb"),
		Name:           name,
		Description:    description,
		ChunkSize:      def.ChunkSize,
		ChunkOverlap:   def.ChunkOverlap,
		ChunkStrategy:  def.Strategy,
		ChunkSeparator: def.Separator,
		TopK:           def.TopK,
		Threshold:      def.Threshold,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.store.createBase(ctx, base); err != nil {
		return nil, err
	}
	return base, nil
}

func (s *Service) GetBase(ctx context.Context, id string) (*Base, error) {
	if strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("knowledge base id is required")
	}
	return s.store.getBase(ctx, id)
}

func (s *Service) ListBases(ctx context.Context) ([]Base, error) {
	return s.store.listBases(ctx)
}

// ImportText 把一段纯文本导入知识库：写入条目、分块并同步建 FTS 索引。
func (s *Service) ImportText(ctx context.Context, kbID, title, content string) (*Item, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, fmt.Errorf("knowledge item title is required")
	}
	return s.importContent(ctx, kbID, title, ItemTypeText, "", title, content)
}

func (s *Service) importContent(ctx context.Context, kbID, title, itemType, sourcePath, relativePath, content string) (*Item, error) {
	base, err := s.store.getBase(ctx, kbID)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	// 条目落库即为 ready：分块与 FTS 在同一事务里写入，BM25 立刻可检索；
	// 进度由向量索引单独推进（progress < 100 表示嵌入未完成）。
	item := &Item{
		ID:           newID("ki"),
		KBID:         kbID,
		Title:        title,
		ItemType:     itemType,
		SourcePath:   sourcePath,
		RelativePath: relativePath,
		Content:      content,
		ContentHash:  contentHash(content),
		SizeBytes:    len(content),
		Progress:     0,
		Status:       StatusReady,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	parts := SplitText(content, SplitOptions{
		ChunkSize:    base.ChunkSize,
		ChunkOverlap: base.ChunkOverlap,
		Separator:    base.ChunkSeparator,
		Strategy:     base.ChunkStrategy,
	})
	chunks := make([]Chunk, 0, len(parts))
	for i, part := range parts {
		chunks = append(chunks, Chunk{
			ID:        newID("kc"),
			KBID:      kbID,
			ItemID:    item.ID,
			Index:     i,
			Text:      part.Text,
			CharStart: part.Start,
			CharEnd:   part.End,
			CreatedAt: now,
		})
	}
	// 空文档（或只有空白）切不出任何分块：记为失败并保留条目，
	// 让用户看到「为什么这条资料搜不到」，而不是一个永远 0% 的「就绪」。
	if len(chunks) == 0 {
		item.Status = StatusFailed
		item.Error = "文档没有可索引的文字（可能只有空白或图片）"
	}

	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin import text: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.store.insertItem(ctx, tx, item); err != nil {
		return nil, err
	}
	if err := s.store.insertChunks(ctx, tx, chunks); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit import text: %w", err)
	}
	// 空文档没有分块可嵌入：直接返回失败条目，不调用嵌入服务。
	if len(chunks) == 0 {
		return item, nil
	}
	// 向量索引在事务提交后单独写入：嵌入是外部网络调用，不能占着写事务。
	// 失败不回滚条目——BM25 仍然可检索，用户可在界面点「重建索引」补齐。
	// 注意：这里不返回错误，否则调用方会把「导入成功但未建索引」误判为失败，
	// 触发重复导入；失败原因由 embedItem 落 embedding_error，界面据此展示。
	if err := s.embedItem(ctx, base, item.ID, chunks, false); err != nil {
		// 嵌入失败不回滚条目：BM25 仍可检索。进度与失败原因都已在
		// embedItem 里落盘，这里只把内存值回填给调用方。
		item.Progress = itemProgressFromStore(ctx, s, item.ID)
		item.EmbeddingError = err.Error()
		return item, nil
	}
	item.Progress = 100
	if s.progress != nil {
		s.progress(item.ID, 100)
	}
	return item, nil
}

// Search 检索知识库。BaseIDs 为空表示搜索全部知识库。
// 默认先走 FTS5 trigram，短词（1~2 字）追加 LIKE 过滤；
// 查询完全没有可索引词时退化为纯 LIKE 扫描。
// 未显式指定 TopK 时取目标库配置的 top_k（多库取最大值）。
func (s *Service) Search(ctx context.Context, query string, opts SearchOptions) ([]Hit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	baseIDs := cleanBaseIDs(opts.BaseIDs)
	topK := s.topKFor(ctx, baseIDs, opts.TopK)

	e := opts.Embedder
	if e == nil && !opts.DisableVector {
		e = s.Embedder()
	}
	if opts.DisableVector {
		e = nil
	}
	threshold := s.thresholdFor(ctx, baseIDs)

	// 库内有向量且当前有可用嵌入模型时才走混合检索；否则保持纯 BM25 行为。
	if e != nil && s.hasVectors(ctx, baseIDs, e.ModelID()) {
		hits, err := s.searchHybrid(ctx, query, e, baseIDs, topK)
		if err != nil {
			return nil, err
		}
		return s.rerankHits(ctx, query, hits, threshold), nil
	}

	hits, err := s.bm25Hits(ctx, query, baseIDs, topK)
	if err != nil {
		return nil, err
	}
	for i := range hits {
		hits[i].Source = "bm25"
	}
	return s.rerankHits(ctx, query, hits, threshold), nil
}

// topKFor 解析本轮检索返回的条数：显式 TopK 优先，否则用目标库的 top_k。
//
// 多库或「检索全部库」时取最大值，避免某个库的小配置静默收窄其它库的结果；
// 上限与显式 TopK 一样卡在 maxSearchTopK。
func (s *Service) topKFor(ctx context.Context, baseIDs []string, requested int) int {
	if requested > 0 {
		if requested > maxSearchTopK {
			return maxSearchTopK
		}
		return requested
	}
	var topK int
	if len(baseIDs) == 0 {
		bases, err := s.store.listBases(ctx)
		if err != nil {
			return DefaultTopK
		}
		for _, base := range bases {
			if base.TopK > topK {
				topK = base.TopK
			}
		}
	} else {
		for _, id := range baseIDs {
			base, err := s.store.getBase(ctx, id)
			if err != nil {
				continue
			}
			if base.TopK > topK {
				topK = base.TopK
			}
		}
	}
	if topK <= 0 {
		topK = DefaultTopK
	}
	if topK > maxSearchTopK {
		topK = maxSearchTopK
	}
	return topK
}

// thresholdFor 取本轮检索的阈值。多库检索时取最大值：
// 阈值是「低于它就不展示」的下限，取最大才是保守选择（不会放宽任何一个库）。
//
// baseIDs 为空表示「检索全部库」：此时同样取所有库的最大阈值，
// 否则「不指定库」会静默绕过用户配置的过滤条件。
func (s *Service) thresholdFor(ctx context.Context, baseIDs []string) float64 {
	if len(baseIDs) == 0 {
		bases, err := s.store.listBases(ctx)
		if err != nil {
			return 0
		}
		var threshold float64
		for _, base := range bases {
			if base.Threshold > threshold {
				threshold = base.Threshold
			}
		}
		return threshold
	}
	var threshold float64
	for _, id := range baseIDs {
		base, err := s.store.getBase(ctx, id)
		if err != nil {
			continue
		}
		if base.Threshold > threshold {
			threshold = base.Threshold
		}
	}
	return threshold
}

// hasVectors 报告目标范围内是否已有该模型的向量。
// 每次检索只查一次 COUNT；空库/未建向量时直接走 BM25，不付加载成本。
func (s *Service) hasVectors(ctx context.Context, baseIDs []string, modelID string) bool {
	if modelID == "" {
		return false
	}
	n, err := s.store.countEmbeddings(ctx, baseIDs, modelID)
	return err == nil && n > 0
}

func (s *Service) ReadItem(ctx context.Context, itemID string) (*Item, error) {
	if strings.TrimSpace(itemID) == "" {
		return nil, fmt.Errorf("knowledge item id is required")
	}
	return s.store.getItem(ctx, itemID)
}

func (s *Service) ListItems(ctx context.Context, kbID string) ([]Item, error) {
	return s.store.listItems(ctx, kbID)
}

func (s *Service) ListChunks(ctx context.Context, kbID string) ([]Chunk, error) {
	return s.store.listChunks(ctx, kbID)
}

func (s *Service) DeleteItem(ctx context.Context, itemID string) error {
	if strings.TrimSpace(itemID) == "" {
		return fmt.Errorf("knowledge item id is required")
	}
	return s.store.deleteItem(ctx, itemID)
}

func cleanBaseIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func contentHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func newID(prefix string) string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// crypto/rand 失败时退化为纳秒时间戳，仍保证进程内唯一。
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(buf[:])
}

// itemProgressFromStore 读回条目当前进度（嵌入失败时用于回填返回值）。
func itemProgressFromStore(ctx context.Context, s *Service, itemID string) int {
	item, err := s.store.getItem(ctx, itemID)
	if err != nil {
		return 0
	}
	return item.Progress
}

// UpdateBase 修改知识库的可调参数（名称、描述、分块、TopK 等）。
//
// 只允许改「检索口径」，不允许改 ID 与嵌入模型：改模型必须走重建，
// 否则旧向量会与新模型混用。传 nil 表示该项不变。
func (s *Service) UpdateBase(ctx context.Context, baseID string, patch BasePatch) (*Base, error) {
	base, err := s.store.getBase(ctx, baseID)
	if err != nil {
		return nil, err
	}
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" {
			return nil, fmt.Errorf("knowledge base name cannot be empty")
		}
		base.Name = name
	}
	if patch.Description != nil {
		base.Description = strings.TrimSpace(*patch.Description)
	}
	if patch.ChunkSize != nil {
		if *patch.ChunkSize < 64 {
			return nil, fmt.Errorf("chunk_size must be at least 64 tokens")
		}
		base.ChunkSize = *patch.ChunkSize
	}
	if patch.ChunkOverlap != nil {
		if *patch.ChunkOverlap < 0 || *patch.ChunkOverlap >= base.ChunkSize {
			return nil, fmt.Errorf("chunk_overlap must be non-negative and smaller than chunk_size")
		}
		base.ChunkOverlap = *patch.ChunkOverlap
	}
	if patch.TopK != nil {
		if *patch.TopK <= 0 || *patch.TopK > 50 {
			return nil, fmt.Errorf("top_k must be between 1 and 50")
		}
		base.TopK = *patch.TopK
	}
	if patch.Threshold != nil {
		if *patch.Threshold < 0 || *patch.Threshold > 1 {
			return nil, fmt.Errorf("threshold must be between 0 and 1")
		}
		base.Threshold = *patch.Threshold
	}
	base.UpdatedAt = time.Now()
	if err := s.store.updateBase(ctx, base); err != nil {
		return nil, err
	}
	return base, nil
}

// BasePatch 是 UpdateBase 的可选字段；nil 表示不改。
type BasePatch struct {
	Name         *string
	Description  *string
	ChunkSize    *int
	ChunkOverlap *int
	TopK         *int
	// Threshold 是重排后的相关性下限（0 = 不过滤）；未配置重排模型时不生效。
	Threshold *float64
}

// DeleteBase 删除知识库及其全部条目、分块、向量与 FTS 索引。
//
// 外键级联不会触发 FTS 的 AFTER DELETE 触发器，所以先显式清空分块再删库，
// 否则 FTS 里会留下指向已删行的孤儿条目。
func (s *Service) DeleteBase(ctx context.Context, baseID string) error {
	if strings.TrimSpace(baseID) == "" {
		return fmt.Errorf("knowledge base id is required")
	}
	if _, err := s.store.getBase(ctx, baseID); err != nil {
		return err
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete base: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_chunks WHERE kb_id = ?`, baseID); err != nil {
		return fmt.Errorf("delete base chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_embeddings WHERE kb_id = ?`, baseID); err != nil {
		return fmt.Errorf("delete base embeddings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_items WHERE kb_id = ?`, baseID); err != nil {
		return fmt.Errorf("delete base items: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_bases WHERE id = ?`, baseID); err != nil {
		return fmt.Errorf("delete base: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete base: %w", err)
	}
	// 删除成功后按门槛回收空间；回收失败不影响删除结果。
	_ = s.store.reclaimSpace(ctx)
	return nil
}

// AddItemFromPath 按路径导入一条资料（文件或目录）。
// 目录会递归导入其中受支持的文本/DOCX 文件；单个文件失败不阻断其余文件。
func (s *Service) AddItemFromPath(ctx context.Context, baseID, path string) (added int, failed []string, err error) {
	if _, err := s.store.getBase(ctx, baseID); err != nil {
		return 0, nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, nil, fmt.Errorf("stat %q: %w", path, err)
	}
	if !info.IsDir() {
		if _, err := s.ImportFile(ctx, baseID, path); err != nil {
			return 0, []string{fmt.Sprintf("%s: %v", path, err)}, nil
		}
		return 1, nil, nil
	}

	var paths []string
	walkErr := filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			// 单个子目录不可读（权限等）不应让整次导入失败。
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && p != path {
				return filepath.SkipDir
			}
			return nil
		}
		if IsTextPath(p) {
			paths = append(paths, p)
		}
		return nil
	})
	if walkErr != nil {
		return 0, nil, fmt.Errorf("walk %q: %w", path, walkErr)
	}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return added, failed, err
		}
		if _, err := s.ImportFile(ctx, baseID, p); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		added++
	}
	return added, failed, nil
}

// ChunkByID 按片段 ID 读取单个分块（引用跳转用）。
func (s *Service) ChunkByID(ctx context.Context, chunkID string) (*Chunk, error) {
	if strings.TrimSpace(chunkID) == "" {
		return nil, fmt.Errorf("chunk id is required")
	}
	return s.store.getChunk(ctx, chunkID)
}

// BaseStats 是知识库的条目统计（列表页展示）。
type BaseStats struct {
	Total int
	// Ready / Indexing / Failed 是条目状态分布：列表页据此显示一句话状态。
	Ready    int
	Indexing int
	Failed   int
}

// Stats 返回各知识库的条目统计。返回 map 而不是切片：调用方按 ID 查，
// 一次查询比逐库 COUNT 省 N 次往返。
//
// 口径：embedding_error 非空的条目算「失败」而不是「索引中」——
// 它已经不会再推进，留在「索引中」会让列表页永远显示一个转圈的徽标。
func (s *Service) Stats(ctx context.Context) (map[string]BaseStats, error) {
	rows, err := s.store.db.QueryContext(ctx, `
SELECT kb_id, COUNT(*),
       SUM(CASE WHEN status = 'ready' AND progress = 100 AND embedding_error = '' THEN 1 ELSE 0 END),
       SUM(CASE WHEN status = 'ready' AND progress < 100 AND embedding_error = '' THEN 1 ELSE 0 END),
       SUM(CASE WHEN status != 'ready' OR embedding_error != '' THEN 1 ELSE 0 END)
FROM knowledge_items GROUP BY kb_id`)
	if err != nil {
		return nil, fmt.Errorf("knowledge stats: %w", err)
	}
	defer rows.Close()

	out := make(map[string]BaseStats)
	for rows.Next() {
		var kbID string
		var st BaseStats
		if err := rows.Scan(&kbID, &st.Total, &st.Ready, &st.Indexing, &st.Failed); err != nil {
			return nil, fmt.Errorf("scan knowledge stats: %w", err)
		}
		out[kbID] = st
	}
	return out, rows.Err()
}
