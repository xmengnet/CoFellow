package dream

import (
	"context"
	"liyp.cc/cofellow/internal/memory/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type mockDreamClient struct {
	merged   []*store.MemoryEntry
	toDelete []string
}

func (m *mockDreamClient) Consolidate(ctx context.Context, entries []*store.MemoryEntry) ([]*store.MemoryEntry, []string, error) {
	return m.merged, m.toDelete, nil
}

func TestConsolidateLock_AcquireAndRelease(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-lock-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	lock := NewConsolidateLock(tmpDir)

	// 1. 首次加锁应该成功
	acquired, err := lock.TryLock()
	if err != nil || !acquired {
		t.Fatalf("expected lock acquired, got acquired=%v, err=%v", acquired, err)
	}

	// 2. 再次尝试加锁应该返回 false (互斥)
	secondTry, err := lock.TryLock()
	if err != nil || secondTry {
		t.Fatalf("expected second lock to fail, got %v, err=%v", secondTry, err)
	}

	// 3. 释放锁
	if err := lock.Unlock(); err != nil {
		t.Fatalf("unlock failed: %v", err)
	}

	// 4. 释放后再加锁应该再次成功
	reAcquired, err := lock.TryLock()
	if err != nil || !reAcquired {
		t.Fatalf("expected re-acquire after unlock to succeed, got %v, err=%v", reAcquired, err)
	}
	_ = lock.Unlock()
}

func TestMemoryConsolidator_Consolidate(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-dream-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	memStore, _ := store.NewMemoryStore(tmpDir)

	// 保存两条琐碎相关的旧记忆
	_ = memStore.SaveMemory(&store.MemoryEntry{
		Name:        "prefer-go-cli",
		Title:       "CLI 使用 Go",
		Description: "CLI 用纯 Go 编写",
		Type:        store.TypeFeedback,
		Content:     "CLI 命令行工具使用纯 Go 构建。",
	})
	_ = memStore.SaveMemory(&store.MemoryEntry{
		Name:        "prefer-go-gui",
		Title:       "GUI 使用 MyGo",
		Description: "GUI 也使用纯 Go MyGo",
		Type:        store.TypeFeedback,
		Content:     "桌面 GUI 使用 MyGo package ui 构建。",
	})

	// 模拟 Dream 模型将上述两条合并为一条更全面的战略记忆
	mockClient := &mockDreamClient{
		toDelete: []string{"prefer-go-cli.md", "prefer-go-gui.md"},
		merged: []*store.MemoryEntry{
			{
				Name:        "unified-pure-go-architecture",
				Title:       "统一步伐：全链路纯 Go 架构",
				Description: "CLI 与桌面 GUI 全链路采用纯 Go 与 MyGo，零 CGO 编译",
				Type:        store.TypeFeedback,
				Content:     "全工程统一使用纯 Go 构建，前端采用 MyGo 原生自绘。\n**Why:** 便携与极低内存。\n**How to apply:** 拒绝 Electron 与 CGO。",
			},
		},
	}

	consolidator := NewMemoryConsolidator(memStore, mockClient)
	ctx := context.Background()

	if err := consolidator.Consolidate(ctx); err != nil {
		t.Fatalf("Consolidate failed: %v", err)
	}

	// 验证旧文件已被删除
	if _, err := os.Stat(filepath.Join(tmpDir, "prefer-go-cli.md")); !os.IsNotExist(err) {
		t.Fatalf("expected prefer-go-cli.md to be deleted")
	}

	// 验证合并后的新文件已建立
	loaded, err := memStore.LoadMemory("unified-pure-go-architecture.md")
	if err != nil {
		t.Fatalf("failed to load unified memory: %v", err)
	}
	if !strings.Contains(loaded.Content, "全工程统一使用纯 Go 构建") {
		t.Fatalf("unexpected content in unified memory: %s", loaded.Content)
	}

	// 验证 MEMORY.md 已刷新
	index, _ := memStore.LoadIndexContent()
	if strings.Contains(index, "prefer-go-cli.md") {
		t.Fatalf("old memory still referenced in MEMORY.md: %s", index)
	}
	if !strings.Contains(index, "unified-pure-go-architecture.md") {
		t.Fatalf("new memory not found in MEMORY.md: %s", index)
	}
}
