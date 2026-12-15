package knowledge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// httptest 桩：验证请求形状、批处理、顺序回填与错误处理。
func TestOpenAIEmbedder_SplitsBatchesAndKeepsOrder(t *testing.T) {
	var batches [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %q, want /v1/embeddings", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization = %q", got)
		}
		var req embeddingRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		batches = append(batches, req.Input)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			// 故意按倒序返回，验证实现按 index 回填而不是依赖响应顺序。
			data[len(req.Input)-1-i] = map[string]any{
				"index":     len(req.Input) - 1 - i,
				"embedding": []float32{float32(i + 1), 0, 0},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{
		BaseURL: srv.URL + "/v1", APIKey: "test-key", Model: "test-embed", BatchSize: 2,
	})
	vecs, err := emb.Embed(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(batches) != 2 || len(batches[0]) != 2 || len(batches[1]) != 1 {
		t.Fatalf("batches = %v, want [[a b] [c]]", batches)
	}
	if len(vecs) != 3 {
		t.Fatalf("vectors = %d, want 3", len(vecs))
	}
	// 每个向量都被归一化：x 分量为 1。
	for i, v := range vecs {
		if len(v) != 3 || v[0] != 1 {
			t.Errorf("vector %d = %v, want unit vector on x", i, v)
		}
	}
	if emb.Dims() != 3 {
		t.Errorf("dims = %d, want 3 (inferred)", emb.Dims())
	}
}

func TestOpenAIEmbedder_RejectsDimensionMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"index": 0, "embedding": []float32{1, 2}},
		}})
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{BaseURL: srv.URL, Model: "m", Dims: 3})
	if _, err := emb.Embed(context.Background(), []string{"x"}); err == nil {
		t.Fatal("expected dimension mismatch error")
	}
}

func TestOpenAIEmbedder_SurfacesAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "invalid key"}})
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{BaseURL: srv.URL, Model: "m"})
	_, err := emb.Embed(context.Background(), []string{"x"})
	if err == nil || err.Error() == "" {
		t.Fatal("expected an API error")
	}
	if !strings.Contains(err.Error(), "invalid key") {
		t.Errorf("error should carry the API message, got %v", err)
	}
}

func TestProbeEmbedder_ReturnsDims(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"index": 0, "embedding": []float32{1, 2, 3, 4}},
		}})
	}))
	defer srv.Close()

	dims, err := ProbeEmbedder(context.Background(), EmbeddingConfig{BaseURL: srv.URL, Model: "m"})
	if err != nil {
		t.Fatalf("ProbeEmbedder: %v", err)
	}
	if dims != 4 {
		t.Errorf("dims = %d, want 4", dims)
	}
}

// TestOpenAIEmbedder_DimsConcurrentAccess 维度推断必须并发安全。
//
// 回归：embedBatch 直接写 e.cfg.Dims，UI 线程同时读 Dims()，
// -race 下是数据竞争。改为原子量后并发读写不应报错。
func TestOpenAIEmbedder_DimsConcurrentAccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req embeddingRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float32{1, 0, 0, 0}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{BaseURL: srv.URL, Model: "m"})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = emb.Embed(context.Background(), []string{"ping"})
		}()
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = emb.Dims()
		}()
	}
	wg.Wait()
	if emb.Dims() != 4 {
		t.Errorf("dims = %d, want 4", emb.Dims())
	}
}

// 瞬态错误（5xx）最多重试 2 次后成功。
func TestOpenAIEmbedder_RetriesTransientErrors(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"overloaded"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"index": 0, "embedding": []float32{1, 0, 0}},
		}})
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{BaseURL: srv.URL, Model: "m"})
	emb.retryBaseDelay = time.Millisecond
	vecs, err := emb.Embed(context.Background(), []string{"x"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Errorf("attempts = %d, want 3 (1 + 2 retries)", got)
	}
	if len(vecs) != 1 || len(vecs[0]) != 3 {
		t.Fatalf("vecs = %v", vecs)
	}
}

// 429 也重试；重试耗尽后返回最后一次错误。
func TestOpenAIEmbedder_RetryExhaustedReturnsError(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{BaseURL: srv.URL, Model: "m"})
	emb.retryBaseDelay = time.Millisecond
	_, err := emb.Embed(context.Background(), []string{"x"})
	if err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("err = %v, want rate-limit error", err)
	}
	if got := attempts.Load(); got != embedMaxAttempts {
		t.Errorf("attempts = %d, want %d", got, embedMaxAttempts)
	}
}

// 语义错误（401）不重试，避免错误配置下空耗。
func TestOpenAIEmbedder_DoesNotRetryClientErrors(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{BaseURL: srv.URL, Model: "m"})
	emb.retryBaseDelay = time.Millisecond
	if _, err := emb.Embed(context.Background(), []string{"x"}); err == nil {
		t.Fatal("expected auth error")
	}
	if got := attempts.Load(); got != 1 {
		t.Errorf("attempts = %d, want 1 (no retry on 401)", got)
	}
}

// 取消后不再重试：关闭页面/退出不应被重试拖住。
func TestOpenAIEmbedder_RetryStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		cancel()
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"overloaded"}}`))
	}))
	defer srv.Close()

	emb := NewOpenAIEmbedder(EmbeddingConfig{BaseURL: srv.URL, Model: "m"})
	emb.retryBaseDelay = time.Millisecond
	start := time.Now()
	if _, err := emb.Embed(ctx, []string{"x"}); err == nil {
		t.Fatal("expected an error after cancellation")
	}
	if got := attempts.Load(); got != 1 {
		t.Errorf("attempts = %d, want 1 after cancellation", got)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Embed took %v after cancel; retry should stop promptly", elapsed)
	}
}
