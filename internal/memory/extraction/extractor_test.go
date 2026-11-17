package extraction

import (
	"context"
	"os"
	"strings"
	"testing"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
)

type mockExtractorClient struct {
	toReturn []*store.MemoryEntry
}

func (m *mockExtractorClient) Extract(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error) {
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
