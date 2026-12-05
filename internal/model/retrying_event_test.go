package model

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// retrySink 收集事件，供断言「重试提示是否上报界面」。
type retrySink struct {
	mu  sync.Mutex
	evs []types.TurnEvent
	_   struct{}
}

func (s *retrySink) Emit(ev types.TurnEvent) {
	s.mu.Lock()
	s.evs = append(s.evs, ev)
	s.mu.Unlock()
}

func (s *retrySink) retryingPayloads(t *testing.T) []types.RetryingPayload {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []types.RetryingPayload
	for _, ev := range s.evs {
		if ev.Kind != types.EventRetrying {
			continue
		}
		var p types.RetryingPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			t.Fatalf("解析 RetryingPayload 失败: %v", err)
		}
		out = append(out, p)
	}
	return out
}

// TestPostStream_EmitsRetryingOn429 验证 429 重试会上报界面。
//
// 这是用户可见性要求：429 退避最长可等 60 秒，界面若只显示「思考中」，
// 用户会以为卡死。原版对此有专门的「正在重试模型流...」状态
// （i18n/locales/zh-CN.ts:283）。
func TestPostStream_EmitsRetryingOn429(t *testing.T) {
	oldBase := streamRetryBase
	streamRetryBase = time.Millisecond
	t.Cleanup(func() { streamRetryBase = oldBase })

	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n < 2 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	sink := &retrySink{}
	ctx := types.WithTurnSink(context.Background(), sink)
	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	if _, err := client.Chat(ctx, []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("应重试后成功: %v", err)
	}

	got := sink.retryingPayloads(t)
	if len(got) == 0 {
		t.Fatal("429 重试未上报任何事件，界面看不到「正在重试」")
	}
	p := got[0]
	if p.Kind != "adapter_retry" {
		t.Errorf("Kind = %q, want adapter_retry", p.Kind)
	}
	if p.StatusCode != http.StatusTooManyRequests {
		t.Errorf("StatusCode = %d, want 429", p.StatusCode)
	}
	if p.Attempt != 1 {
		t.Errorf("Attempt = %d, want 1", p.Attempt)
	}
	if p.Reason != "http_429_rate_limited" {
		t.Errorf("Reason = %q", p.Reason)
	}
}

// TestPostStream_NoRetryingForSubagent 验证子代理的重试不污染父会话界面。
//
// 子代理与父轮共用同一个 client 与 ctx 链，无条件发事件会让「子代理在重试」
// 显示成「父会话卡住了」。
func TestPostStream_NoRetryingForSubagent(t *testing.T) {
	oldBase := streamRetryBase
	streamRetryBase = time.Millisecond
	t.Cleanup(func() { streamRetryBase = oldBase })

	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n < 2 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	sink := &retrySink{}
	ctx := types.WithTurnSink(context.Background(), sink)
	ctx = types.WithStreamScope(ctx, "agent-1")
	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	if _, err := client.Chat(ctx, []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("应重试后成功: %v", err)
	}
	if got := sink.retryingPayloads(t); len(got) != 0 {
		t.Fatalf("子代理不应上报重试事件, got %d", len(got))
	}
}
