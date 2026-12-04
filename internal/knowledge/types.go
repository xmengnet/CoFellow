package knowledge

import "time"

// ItemStatus 是知识条目的生命周期状态。
// P0 的文本导入同步完成，只会产生 StatusReady 或 StatusFailed；
// P1 引入异步流水线后再补 parsing/chunking/embedding。
const (
	StatusPending   = "pending"
	StatusReady     = "ready"
	StatusFailed    = "failed"
	StatusParsing   = "parsing"
	StatusChunking  = "chunking"
	StatusEmbedding = "embedding"
	// StatusInterrupted 表示应用退出时索引未完成：重启后置为该状态，
	// 界面提示「索引中断」并提供重建，而不是假装它还在跑。
	StatusInterrupted = "interrupted"
)

const (
	ItemTypeText = "text"
	ItemTypeFile = "file"
	ItemTypeURL  = "url"
	ItemTypeNote = "note"
)

const (
	DefaultChunkSize     = 1024
	DefaultChunkOverlap  = 200
	DefaultTopK          = 6
	DefaultChunkStrategy = "structured"

	// 混合检索的 RRF 常数与向量候选放大倍数。
	// 与 Cherry Studio / 常见 RAG 实现一致：k=60 抑制单路极端排名的影响，
	// 候选先取 topK*5 再融合，避免两路各取 topK 导致交集过小。
	RRFK                = 60
	VectorOverfetch     = 5
	MaxVectorCandidates = 200

	// 默认嵌入批大小：OpenAI 限制单请求 2048 个输入，16 是延迟与吞吐的平衡点。
	DefaultEmbedBatchSize = 16
)

// Base 是一个知识库（资料集合）。
type Base struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	ChunkSize      int       `json:"chunk_size"`
	ChunkOverlap   int       `json:"chunk_overlap"`
	ChunkStrategy  string    `json:"chunk_strategy"`
	ChunkSeparator string    `json:"chunk_separator"`
	EmbeddingModel string    `json:"embedding_model"`
	EmbeddingDims  int       `json:"embedding_dims"`
	RerankModel    string    `json:"rerank_model"`
	TopK           int       `json:"top_k"`
	Threshold      float64   `json:"threshold"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Item 是知识库中的一条资料。
type Item struct {
	ID           string `json:"id"`
	KBID         string `json:"kb_id"`
	Title        string `json:"title"`
	ItemType     string `json:"item_type"`
	SourcePath   string `json:"source_path"`
	RelativePath string `json:"relative_path"`
	Content      string `json:"content"`
	ContentHash  string `json:"content_hash"`
	// SizeBytes 是全文的字节数。列表查询不加载全文（可能很大），
	// 用 length(content) 单独取长度供 UI 展示。
	SizeBytes int `json:"size_bytes"`
	// Progress 是向量索引进度（0~100）。100 表示已完成；纯 BM25 库没有嵌入
	// 模型时也记 100，避免界面停在一个永远不动的百分比上。
	Progress  int       `json:"progress"`
	Status    string    `json:"status"`
	Error     string    `json:"error"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Chunk 是资料按结构切分后的检索单元。
// CharStart/CharEnd 是 UTF-8 字节偏移，满足 source[CharStart:CharEnd] == Text。
type Chunk struct {
	ID        string    `json:"id"`
	KBID      string    `json:"kb_id"`
	ItemID    string    `json:"item_id"`
	Index     int       `json:"index"`
	Text      string    `json:"text"`
	CharStart int       `json:"char_start"`
	CharEnd   int       `json:"char_end"`
	CreatedAt time.Time `json:"created_at"`
}

// Hit 是一次检索的命中结果。
type Hit struct {
	ChunkID   string  `json:"chunk_id"`
	ItemID    string  `json:"item_id"`
	KBID      string  `json:"kb_id"`
	Title     string  `json:"title"`
	Index     int     `json:"index"`
	CharStart int     `json:"char_start"`
	CharEnd   int     `json:"char_end"`
	Text      string  `json:"text"`
	Score     float64 `json:"score"`
	// Source 标记该命中来自哪一路：bm25 / vector / hybrid，便于召回测试面板调参。
	Source string `json:"source,omitempty"`
}

// SearchOptions 控制一次检索的范围与数量。
type SearchOptions struct {
	BaseIDs []string
	TopK    int
	// Embedder 非空时覆盖服务当前的嵌入器（测试/召回对比用）。
	// 为空时用 Service 上配置的嵌入器。
	Embedder Embedder
	// DisableVector 强制纯 BM25。用于召回测试里做对照，
	// 以及向量服务异常时手动降级；它优先于 Embedder 与服务配置。
	DisableVector bool
}

// EmbeddingState 描述一个知识库的向量索引状态。
type EmbeddingState struct {
	// Model 是建立索引时使用的嵌入模型 ID；空表示纯 BM25。
	Model string
	// Dims 是向量维度；0 表示没有建立。
	Dims int
	// Indexed / Total 是已建向量与总分块数；用于 UI 展示进度与判断是否需要重建。
	Indexed int
	Total   int
}

// SplitOptions 是分块参数，零值使用知识库默认值。
type SplitOptions struct {
	ChunkSize    int
	ChunkOverlap int
	Separator    string
	Strategy     string
}

// TextChunk 是分块器的输出，Start/End 为字节偏移。
type TextChunk struct {
	Text  string
	Start int
	End   int
}
