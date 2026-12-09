package extraction

import (
	"context"
	"errors"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

// failingActionModel 模拟提炼模型失败（超时 / 上游拒绝 / 坏 JSON 的公共形态）。
type failingActionModel struct {
	calls int
}

func (m *failingActionModel) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.calls++
	return nil, errors.New("context deadline exceeded")
}

// failingActionExtractor 是实现了 ActionExtractor 的失败桩：显式走「带动作」
// 分支，确保测试覆盖的是真实路径而不是纯追加的降级分支。
func newFailingExtractor() ExtractorClient {
	return &actionAwareFailing{model: &failingActionModel{}}
}

type actionAwareFailing struct {
	model *failingActionModel
}

func (a *actionAwareFailing) Extract(ctx context.Context, transcript string, manifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error) {
	return nil, errors.New("context deadline exceeded")
}

func (a *actionAwareFailing) ExtractActions(ctx context.Context, transcript string, manifest []store.MemoryManifestItem) (*extractionResult, error) {
	a.model.calls++
	return nil, errors.New("context deadline exceeded")
}

// TestMemoryExtractor_ModelFailureFallsBackToHeuristic 锁定兜底：
// 模型失败时「请记住…」这类显式声明仍要落盘，否则一次超时就让整轮丢失。
func TestMemoryExtractor_ModelFailureFallsBackToHeuristic(t *testing.T) {
	memStore, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := newFailingExtractor()
	extractor := NewMemoryExtractor(memStore, client)

	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("请记住以后都使用纯 Go 编写工具，不要引入 cgo 依赖")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("好的，已记录。")},
	}
	// 用「已超时」的 ctx 复现真实失败形态：调度器给的预算已经烧完，
	// 兜底结果仍必须落盘（否则超时后兜底永远等于白做）。
	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-expired.Done()
	if err := extractor.Extract(expired, history); err != nil {
		t.Fatalf("Extract must not fail when fallback can still run: %v", err)
	}

	manifest, err := memStore.ListManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) == 0 {
		t.Fatal("model failure must fall back to heuristic extraction, got 0 entries")
	}
}

// TestMemoryExtractor_TranscriptWindow 锁定限窗：游标为 0 时不得把整段历史
// （尤其是不带用户散文的旧工具输出）原样发送给提炼模型。
func TestMemoryExtractor_TranscriptWindow(t *testing.T) {
	memStore, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var captured string
	client := &capturingClient{capture: func(s string) { captured = s }}
	extractor := NewMemoryExtractor(memStore, client)

	history := make([]types.ModelMessage, 0, 200)
	for i := 0; i < 150; i++ {
		history = append(history, types.ModelMessage{
			Role:    types.RoleTool,
			Content: types.NewTextContent(strings.Repeat("x", 4000)),
		})
	}
	history = append(history,
		types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent("以后记忆提炼不要发送完整工具输出，只保留最近的消息窗口")},
		types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("明白。")},
	)

	if err := extractor.Extract(context.Background(), history); err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if captured == "" {
		t.Fatal("model was never called")
	}
	if len(captured) > extractionWindowChars+1024 {
		t.Fatalf("transcript = %d chars, want <= window %d", len(captured), extractionWindowChars)
	}
	// 最新的用户消息必须保留（窗口从最新往回取）。
	if !strings.Contains(captured, "以后记忆提炼不要发送完整工具输出") {
		t.Fatal("newest user message was dropped by the window")
	}
}

// TestMemoryExtractor_ToolOutputTruncated 单条工具输出超长时必须截断并标注。
func TestMemoryExtractor_ToolOutputTruncated(t *testing.T) {
	memStore, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var captured string
	client := &capturingClient{capture: func(s string) { captured = s }}
	extractor := NewMemoryExtractor(memStore, client)

	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("这条消息足够触发提炼门槛，用来验证工具输出截断")},
		{Role: types.RoleTool, Content: types.NewTextContent(strings.Repeat("y", toolOutputMaxChars*3))},
		{Role: types.RoleAssistant, Content: types.NewTextContent("好。")},
	}
	if err := extractor.Extract(context.Background(), history); err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(captured, "工具输出已截断") {
		t.Fatalf("oversized tool output was not truncated:\n%.200s", captured)
	}
}

// capturingClient 记录发给模型的 transcript。
type capturingClient struct {
	capture func(string)
}

func (c *capturingClient) Extract(ctx context.Context, transcript string, manifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error) {
	c.capture(transcript)
	return nil, nil
}
