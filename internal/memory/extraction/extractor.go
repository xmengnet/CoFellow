package extraction

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
)

// ExtractorClient 专用于提取事实的轻量模型接口
type ExtractorClient interface {
	Extract(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error)
}

// MemoryExtractor 负责在后台异步提取并沉淀对话中的关键记忆
type MemoryExtractor struct {
	mu           sync.Mutex
	store        *store.MemoryStore
	client       ExtractorClient
	lastMsgCount int
}

// NewMemoryExtractor 创建异步提取器
func NewMemoryExtractor(store *store.MemoryStore, client ExtractorClient) *MemoryExtractor {
	return &MemoryExtractor{
		store:  store,
		client: client,
	}
}

// TriggerAsync 在独立的后台 Goroutine 中触发异步提取，不阻塞主会话响应
func (e *MemoryExtractor) TriggerAsync(history []types.ModelMessage) {
	// 浅拷贝当前切片，防止切片底层数组并发竞争
	copied := make([]types.ModelMessage, len(history))
	copy(copied, history)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = e.Extract(ctx, copied)
	}()
}

// Extract 同步执行提取逻辑
func (e *MemoryExtractor) Extract(ctx context.Context, history []types.ModelMessage) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	// 检查是否有新消息
	if len(history) <= e.lastMsgCount || len(history) < 2 {
		return nil
	}

	// 过滤并格式化近期的对话文本
	var sb strings.Builder
	for _, msg := range history[e.lastMsgCount:] {
		if msg.Role == types.RoleSystem {
			continue
		}
		sb.WriteString(fmt.Sprintf("[%s]: %s\n", msg.Role, msg.Content.Text))
	}
	recentText := sb.String()
	if strings.TrimSpace(recentText) == "" {
		return nil
	}

	manifest, err := e.store.ListManifest()
	if err != nil {
		return fmt.Errorf("failed to list manifest for extraction: %w", err)
	}

	// 调用提取模型
	entries, err := e.client.Extract(ctx, recentText, manifest)
	if err != nil {
		return fmt.Errorf("extraction model call failed: %w", err)
	}

	for _, entry := range entries {
		if entry.Name == "" || entry.Content == "" {
			continue
		}
		if err := e.store.SaveMemory(entry); err != nil {
			return fmt.Errorf("failed to save extracted memory %s: %w", entry.Name, err)
		}
	}

	e.lastMsgCount = len(history)
	return nil
}
