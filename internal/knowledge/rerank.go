package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// Reranker 对候选片段按与 query 的相关性重新打分。
//
// 与 Embedder 同为可选能力：未配置时不改变任何检索结果；调用失败时
// 降级返回原顺序（规范 §6.6：重排失败不阻断检索）。
type Reranker interface {
	Rerank(ctx context.Context, query string, documents []string) ([]float64, error)
	ModelID() string
}

// RerankConfig 是一次重排调用的连接参数。
type RerankConfig struct {
	BaseURL string
	APIKey  string
	Model   string
	// Path 是重排端点路径，默认 /rerank（Jina/Cohere/vLLM 的通用形状）。
	Path string
}

// OpenAIReranker 调用 OpenAI 兼容的重排端点。
//
// 请求：{"model": "...", "query": "...", "documents": [...]}
// 响应兼容两种常见形状：
//   - {"results":[{"index":0,"relevance_score":0.9}, ...]}
//   - {"data":[{"index":0,"relevance_score":0.9}, ...]}
type OpenAIReranker struct {
	cfg        RerankConfig
	httpClient *http.Client
}

func NewOpenAIReranker(cfg RerankConfig) *OpenAIReranker {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.Path == "" {
		cfg.Path = "/rerank"
	}
	if !strings.HasPrefix(cfg.Path, "/") {
		cfg.Path = "/" + cfg.Path
	}
	return &OpenAIReranker{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

func (r *OpenAIReranker) ModelID() string { return r.cfg.Model }

type rerankRequest struct {
	Model     string   `json:"model"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
}

type rerankResponse struct {
	Results []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	} `json:"results"`
	Data []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	} `json:"data"`
}

func (r *OpenAIReranker) Rerank(ctx context.Context, query string, documents []string) ([]float64, error) {
	if len(documents) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(rerankRequest{Model: r.cfg.Model, Query: query, Documents: documents})
	if err != nil {
		return nil, fmt.Errorf("encode rerank request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.cfg.BaseURL+r.cfg.Path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create rerank request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())
	if r.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.cfg.APIKey)
	}

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read rerank response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		return nil, fmt.Errorf("rerank HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed rerankResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parse rerank response: %w", err)
	}
	results := parsed.Results
	if len(results) == 0 {
		results = parsed.Data
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("rerank returned no results")
	}

	scores := make([]float64, len(documents))
	seen := make([]bool, len(documents))
	for _, item := range results {
		if item.Index < 0 || item.Index >= len(scores) {
			return nil, fmt.Errorf("rerank returned out-of-range index %d", item.Index)
		}
		scores[item.Index] = item.RelevanceScore
		seen[item.Index] = true
	}
	for i, ok := range seen {
		if !ok {
			return nil, fmt.Errorf("rerank returned no score for document %d", i)
		}
	}
	return scores, nil
}

// rerankHits 用重排器给命中重新打分并重排序。
//
// 失败时原样返回（规范 §6.6：重排是可选的增强，不能成为检索的单点故障）。
// 阈值只在重排成功后应用（对齐 Cherry Studio 的 scoreKind=relevance 口径）：
// 没有重排器时，命中分数是 BM25 或 RRF 融合分，与 0~1 的相关度不可比，
// 套用阈值只会得到无意义的结果，因此原样返回。
func (s *Service) rerankHits(ctx context.Context, query string, hits []Hit, threshold float64) []Hit {
	reranker := s.Reranker()
	if reranker == nil || len(hits) == 0 {
		return hits
	}
	docs := make([]string, len(hits))
	for i, hit := range hits {
		docs[i] = hit.Text
	}
	scores, err := reranker.Rerank(ctx, query, docs)
	if err != nil || len(scores) != len(hits) {
		return hits
	}

	reranked := make([]Hit, len(hits))
	copy(reranked, hits)
	for i := range reranked {
		reranked[i].Score = scores[i]
		// 保留原 Source（bm25/vector/hybrid）：召回测试靠它判断
		// 「同一问题为什么换了排序」，覆盖成 rerank 会让调参信息丢失。
		reranked[i].Reranked = true
	}
	sort.SliceStable(reranked, func(i, j int) bool { return reranked[i].Score > reranked[j].Score })

	if threshold <= 0 {
		return reranked
	}
	// 阈值只作用于 relevance 分数，且只在重排成功时才有可比性。
	filtered := make([]Hit, 0, len(reranked))
	for _, hit := range reranked {
		if hit.Score >= threshold {
			filtered = append(filtered, hit)
		}
	}
	return filtered
}

// SetReranker 设置重排器；nil 表示关闭。
func (s *Service) SetReranker(r Reranker) {
	s.embedderMu.Lock()
	s.reranker = r
	s.embedderMu.Unlock()
}

// Reranker 返回当前重排器（可能为 nil）。
func (s *Service) Reranker() Reranker {
	s.embedderMu.RLock()
	defer s.embedderMu.RUnlock()
	return s.reranker
}
