package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// OpenAIEmbedder 调用 OpenAI 兼容的 /v1/embeddings 端点。
//
// Ollama 从 0.2 起也提供同形状接口（/v1/embeddings），因此不需要单独实现：
// 只要 BaseURL 指向 http://localhost:11434/v1 即可。
type OpenAIEmbedder struct {
	cfg        EmbeddingConfig
	httpClient *http.Client
	// dims 是首次成功调用后推断出的真实维度。
	// 用原子量而不是直接写 cfg.Dims：后台导入协程写、UI 线程读 Dims()，
	// 直接读写 cfg 是数据竞争（-race 可复现）。
	dims atomic.Int32
	// retryBaseDelay 是首次重试前的退避时长（后续指数翻倍）；0 用默认值。
	// 单独成字段是为了测试能调到毫秒级，不拖慢用例。
	retryBaseDelay time.Duration
}

// 嵌入请求的重试策略：只重试瞬态失败（网络错误、408、429、5xx）。
// 对齐 Cherry Studio：最多重试 2 次（共 3 次尝试），指数退避；
// 认证/参数/维度这类语义错误立即失败，不在错误配置上空耗重试。
const (
	embedMaxAttempts    = 3
	embedRetryBaseDelay = 500 * time.Millisecond
)

// NewOpenAIEmbedder 构造 OpenAI 兼容嵌入客户端。
// BaseURL 为空时退回 OpenAI 官方端点；Dims 为 0 时按首次返回推断。
func NewOpenAIEmbedder(cfg EmbeddingConfig) *OpenAIEmbedder {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.openai.com/v1"
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 16
	}
	e := &OpenAIEmbedder{
		cfg:            cfg,
		httpClient:     &http.Client{Timeout: 120 * time.Second},
		retryBaseDelay: embedRetryBaseDelay,
	}
	e.dims.Store(int32(cfg.Dims))
	return e
}

// ModelID 直接用模型名：它是向量的语义身份，也是界面展示的值。
// 同一模型换供应商理论上可能得到不同向量；换供应商后界面会提示重建，
// 重建会先清空旧向量，因此不会出现新旧混用。
func (e *OpenAIEmbedder) ModelID() string {
	return e.cfg.Model
}

func (e *OpenAIEmbedder) Dims() int { return int(e.dims.Load()) }

type embeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
	// EncodingFormat=float 是 OpenAI 官方默认；显式传出让中转实现也按 float 返回。
	EncodingFormat string `json:"encoding_format"`
}

type embeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Embed 分批调用嵌入端点，保持输入顺序返回。
func (e *OpenAIEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += e.cfg.BatchSize {
		end := start + e.cfg.BatchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch, err := e.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	return out, nil
}

// embedBatch 带重试地嵌入一批文本，保持输入顺序不变。
func (e *OpenAIEmbedder) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	delay := e.retryBaseDelay
	if delay <= 0 {
		delay = embedRetryBaseDelay
	}
	for attempt := 1; ; attempt++ {
		vecs, retryable, err := e.embedBatchOnce(ctx, texts)
		if err == nil {
			return vecs, nil
		}
		if !retryable || attempt >= embedMaxAttempts {
			return nil, err
		}
		if err := sleepCtx(ctx, delay); err != nil {
			return nil, err
		}
		delay *= 2
	}
}

// embedBatchOnce 发起一次嵌入请求；retryable 表示该失败适合重试。
func (e *OpenAIEmbedder) embedBatchOnce(ctx context.Context, texts []string) ([][]float32, bool, error) {
	body, err := json.Marshal(embeddingRequest{
		Model:          e.cfg.Model,
		Input:          texts,
		EncodingFormat: "float",
	})
	if err != nil {
		return nil, false, fmt.Errorf("encode embedding request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.cfg.BaseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, false, fmt.Errorf("create embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())
	if e.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.cfg.APIKey)
	}

	resp, err := e.httpClient.Do(req)
	if err != nil {
		// 调用方主动取消/超时不重试；其余网络错误按瞬态处理。
		return nil, ctx.Err() == nil, fmt.Errorf("embedding request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, ctx.Err() == nil, fmt.Errorf("read embedding response: %w", err)
	}

	var parsed embeddingResponse
	if jerr := json.Unmarshal(raw, &parsed); jerr != nil && resp.StatusCode != http.StatusOK {
		return nil, isRetryableEmbeddingStatus(resp.StatusCode), fmt.Errorf("embedding HTTP %d: %s", resp.StatusCode, briefText(raw))
	}
	if resp.StatusCode != http.StatusOK {
		msg := briefText(raw)
		if parsed.Error != nil && parsed.Error.Message != "" {
			msg = parsed.Error.Message
		}
		return nil, isRetryableEmbeddingStatus(resp.StatusCode), fmt.Errorf("embedding HTTP %d: %s", resp.StatusCode, msg)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, false, fmt.Errorf("embedding error: %s", parsed.Error.Message)
	}
	if len(parsed.Data) != len(texts) {
		return nil, false, fmt.Errorf("embedding returned %d vectors for %d inputs", len(parsed.Data), len(texts))
	}

	out := make([][]float32, len(texts))
	for _, item := range parsed.Data {
		if item.Index < 0 || item.Index >= len(out) {
			return nil, false, fmt.Errorf("embedding returned out-of-range index %d", item.Index)
		}
		if len(item.Embedding) == 0 {
			return nil, false, fmt.Errorf("embedding returned an empty vector at index %d", item.Index)
		}
		if want := int(e.dims.Load()); want > 0 && len(item.Embedding) != want {
			return nil, false, fmt.Errorf("embedding dimension %d does not match configured %d", len(item.Embedding), want)
		}
		out[item.Index] = normalizeVector(item.Embedding)
	}
	for i := range out {
		if out[i] == nil {
			return nil, false, fmt.Errorf("embedding returned no vector for input %d", i)
		}
	}
	// 首次成功调用后把真实维度记下来：知识库创建时可能还不知道维度。
	if e.dims.Load() == 0 {
		e.dims.Store(int32(len(out[0])))
	}
	return out, false, nil
}

// isRetryableEmbeddingStatus 判断 HTTP 状态码是否属于瞬态失败。
func isRetryableEmbeddingStatus(code int) bool {
	return code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500
}

// sleepCtx 等待退避时长；ctx 取消时立即返回，避免取消/关闭被重试拖住。
func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ProbeEmbedder 用一条短文本验证配置是否可用，并返回实际维度。
// 创建知识库前的「测试连接」与配置校验都走它，避免保存必失败的配置。
func ProbeEmbedder(ctx context.Context, cfg EmbeddingConfig) (int, error) {
	emb := NewOpenAIEmbedder(cfg)
	vecs, err := emb.Embed(ctx, []string{"ping"})
	if err != nil {
		return 0, err
	}
	if len(vecs) != 1 || len(vecs[0]) == 0 {
		return 0, fmt.Errorf("embedding probe returned no vector")
	}
	return len(vecs[0]), nil
}

// briefText 截断错误响应体，避免把整页 HTML 塞进错误信息。
func briefText(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}
