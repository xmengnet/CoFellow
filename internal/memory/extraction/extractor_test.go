package extraction

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

type mockExtractorClient struct {
	toReturn []*store.MemoryEntry
	// calls 记录模型被调用次数，用于断言门槛是否生效。
	calls int
}

func (m *mockExtractorClient) Extract(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error) {
	m.calls++
	if strings.Contains(transcript, "喜欢用 Go 语言") {
		return m.toReturn, nil
	}
	return nil, nil
}

func TestMemoryExtractor_Extract(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-extractor-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	memStore, _ := store.NewMemoryStore(tmpDir)

	mockClient := &mockExtractorClient{
		toReturn: []*store.MemoryEntry{
			{
				Name:        "prefer-go",
				Title:       "偏好 Go 语言",
				Description: "优先选择纯 Go 构建系统",
				Type:        store.TypeFeedback,
				Content:     "用户明确表示喜欢用 Go 语言重写核心系统。\n**Why:** 高性能。\n**How to apply:** 默认使用 Go。",
			},
		},
	}

	extractor := NewMemoryExtractor(memStore, mockClient)
	ctx := context.Background()

	history := []types.ModelMessage{
		{
			Role: types.RoleUser,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   "你好，我很喜欢用 Go 语言开发微内核系统，后续请默认用 Go。",
			},
		},
		{
			Role: types.RoleAssistant,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   "明白！后续所有核心模块将优先采用纯 Go 实现。",
			},
		},
	}

	if err := extractor.Extract(ctx, history); err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	// 验证抽取结果是否落盘并更新索引
	loaded, err := memStore.LoadMemory("prefer-go.md")
	if err != nil {
		t.Fatalf("failed to load extracted memory: %v", err)
	}
	if loaded.Name != "prefer-go" || loaded.Type != store.TypeFeedback {
		t.Fatalf("extracted memory mismatch: %+v", loaded)
	}

	index, _ := memStore.LoadIndexContent()
	if !strings.Contains(index, "prefer-go.md") {
		t.Fatalf("MEMORY.md index was not updated with extracted entry: %s", index)
	}
}

func TestMemoryExtractor_SkipsWithoutUserProse(t *testing.T) {
	tmpDir := t.TempDir()
	memStore, _ := store.NewMemoryStore(tmpDir)
	client := &mockExtractorClient{}
	extractor := NewMemoryExtractor(memStore, client)

	history := []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "system"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "done"}},
		{Role: types.RoleTool, Content: types.ModelMessageContent{IsText: true, Text: "tool output"}, ToolCallID: "call_1"},
	}
	if err := extractor.Extract(context.Background(), history); err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if client.calls != 0 {
		t.Fatalf("extraction model must not run without user prose, got %d calls", client.calls)
	}
}

// TestMemoryExtractor_SkipsSyntheticUserNotes 宿主注入的 synthetic 提示不是用户事实。
func TestMemoryExtractor_SkipsSyntheticUserNotes(t *testing.T) {
	tmpDir := t.TempDir()
	memStore, _ := store.NewMemoryStore(tmpDir)
	client := &mockExtractorClient{}
	extractor := NewMemoryExtractor(memStore, client)

	history := []types.ModelMessage{
		{
			Role:      types.RoleUser,
			Synthetic: true,
			Content:   types.ModelMessageContent{IsText: true, Text: "[System Note: MEMORY.md changed during this session. New or updated entries: x]"},
		},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "done"}},
	}
	if err := extractor.Extract(context.Background(), history); err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if client.calls != 0 {
		t.Fatalf("synthetic host notes must not trigger extraction, got %d calls", client.calls)
	}
}

func TestMemoryExtractor_SkipsAfterDirectMemoryWrite(t *testing.T) {
	tmpDir := t.TempDir()
	memStore, _ := store.NewMemoryStore(tmpDir)
	client := &mockExtractorClient{}
	extractor := NewMemoryExtractor(memStore, client)

	inputs, _ := json.Marshal(map[string]string{
		"file_path": filepath.Join(memStore.BaseDir(), "note.md"),
	})
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "请记住：这个项目只用纯 Go 实现，不要引入 CGO 依赖。"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "已写入记忆。"},
			ToolCalls: []types.ModelToolCall{
				{ID: "call_1", Name: "write", Input: inputs},
			},
		},
	}
	if err := extractor.Extract(context.Background(), history); err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if client.calls != 0 {
		t.Fatalf("extraction model must not run after a direct memory write, got %d calls", client.calls)
	}
}

// recordingModelClient 记录提炼调用次数；返回空数组让提取器不落任何记忆。
type recordingModelClient struct {
	mu    sync.Mutex
	calls int
}

func (m *recordingModelClient) Chat(_ context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	return &loop.ModelStepResponse{Text: "[]"}, nil
}

func (m *recordingModelClient) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// TestMemoryExtractor_TriggerAsyncWithModelUsesPassedClient 锁定「会话模型」路径：
// 传进来的客户端必须被使用，构造期绑定的全局客户端一次都不能调。
func TestMemoryExtractor_TriggerAsyncWithModelUsesPassedClient(t *testing.T) {
	memStore, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("memory store: %v", err)
	}
	boundClient := &mockExtractorClient{}
	extractor := NewMemoryExtractor(memStore, boundClient)
	sessionModel := &recordingModelClient{}

	history := []types.ModelMessage{
		{
			Role:    types.RoleUser,
			Content: types.ModelMessageContent{IsText: true, Text: "以后请默认用 Go 写核心模块，别再用别的语言了。"},
		},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "明白，后续核心模块默认纯 Go。"},
		},
	}
	extractor.TriggerAsyncWithModel(history, sessionModel)

	deadline := time.Now().Add(2 * time.Second)
	for sessionModel.callCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("session model client was not called")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if boundClient.calls != 0 {
		t.Fatalf("constructor-bound client must not be used, got %d calls", boundClient.calls)
	}
}
