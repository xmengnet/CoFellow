package agent

// summarizer_test.go：压缩摘要必须跟随会话「此刻」的模型。

import (
	"context"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

type recordingModelClient struct {
	mu    sync.Mutex
	calls int
	text  string
}

func (m *recordingModelClient) Chat(_ context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	return &loop.ModelStepResponse{Text: m.text}, nil
}

func (m *recordingModelClient) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func TestModelSummarizer_FollowsProviderClient(t *testing.T) {
	first := &recordingModelClient{text: "first summary"}
	second := &recordingModelClient{text: "second summary"}
	current := loop.ModelClient(first)
	summarizer := newModelSummarizerFor(func() loop.ModelClient { return current })

	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a")},
	}
	got, err := summarizer.Summarize(context.Background(), history, "")
	if err != nil {
		t.Fatalf("first summarize: %v", err)
	}
	if !strings.Contains(got, "first summary") || first.callCount() != 1 {
		t.Fatalf("first client not used: %q calls=%d", got, first.callCount())
	}

	// 模拟 SetModel 热切换：同一个摘要器下一次必须用新客户端。
	current = second
	got, err = summarizer.Summarize(context.Background(), history, "")
	if err != nil {
		t.Fatalf("second summarize: %v", err)
	}
	if !strings.Contains(got, "second summary") || second.callCount() != 1 {
		t.Fatalf("provider client not followed: %q calls=%d", got, second.callCount())
	}
	if first.callCount() != 1 {
		t.Fatalf("old client called again: %d", first.callCount())
	}
}
