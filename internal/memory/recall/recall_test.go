package recall

import (
	"context"
	"os"
	"strings"
	"testing"
	"zcode-go/internal/memory/store"
)

type mockSelectorClient struct {
	selected []string
}

func (m *mockSelectorClient) Select(ctx context.Context, query string, manifest []store.MemoryManifestItem) ([]string, error) {
	return m.selected, nil
}

func TestMemoryRetriever_Recall(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-recall-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	memStore, _ := store.NewMemoryStore(tmpDir)
	_ = memStore.SaveMemory(&store.MemoryEntry{
		Name:        "prefer-pure-go",
		Title:       "纯 Go 无 CGO 约束",
		Description: "强调必须使用纯 Go 实现，杜绝引入任何 CGO 依赖",
		Type:        store.TypeFeedback,
		Content:     "所有功能必须保持 CGO_ENABLED=0 编译。\n**Why:** 便携构建。",
	})
	_ = memStore.SaveMemory(&store.MemoryEntry{
		Name:        "project-name",
		Title:       "项目名称",
		Description: "ZCode Go 重构工程",
		Type:        store.TypeProject,
		Content:     "当前项目代号 ZCode-Go。",
	})

	mockSel := &mockSelectorClient{
		selected: []string{"prefer-pure-go.md"},
	}

	retriever := NewMemoryRetriever(memStore, mockSel)
	ctx := context.Background()

	// 1. 测试短查询不触发
	block, files, err := retriever.Recall(ctx, "hi")
	if err != nil || block != "" || len(files) != 0 {
		t.Fatalf("expected no recall on short query, got block=%q, err=%v", block, err)
	}

	// 2. 正常查询触发
	block, files, err = retriever.Recall(ctx, "我们这个项目在编译上有何要求？")
	if err != nil {
		t.Fatalf("Recall failed: %v", err)
	}
	if len(files) != 1 || files[0] != "prefer-pure-go.md" {
		t.Fatalf("unexpected selected files: %v", files)
	}
	if !strings.Contains(block, "<system-reminder>") || !strings.Contains(block, "CGO_ENABLED=0") {
		t.Fatalf("recalled block missing expected content: %s", block)
	}

	block, items, err := retriever.RecallDetails(ctx, "我们这个项目在编译上有何要求？")
	if err != nil {
		t.Fatalf("RecallDetails failed: %v", err)
	}
	if block == "" || len(items) != 1 {
		t.Fatalf("expected 1 detailed item, got len=%d block=%q", len(items), block)
	}
	if items[0].Filename != "prefer-pure-go.md" || items[0].Type != string(store.TypeFeedback) || !strings.Contains(items[0].Description, "纯 Go") {
		t.Fatalf("unexpected detailed item: %+v", items[0])
	}
}
