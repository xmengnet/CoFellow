// 注意：当前产品链路不自动触发 Dream。这与原版 ZCode 一致——原版代码里
// 也明确标注「当前产品链路不自动触发 Dream，保留可等待的 handler」。
// Consolidator 手工调用与后续接入仍然可用，不要因为暂时没有触发点就删除。
package dream

import (
	"context"
	"fmt"
	"liyp.cc/cofellow/internal/memory/store"
	"sync"
)

// DreamClient 闲时睡眠整合模型接口
type DreamClient interface {
	Consolidate(ctx context.Context, entries []*store.MemoryEntry) (mergedEntries []*store.MemoryEntry, toDeleteFilenames []string, err error)
}

// MemoryConsolidator 负责闲时执行记忆归纳、消除冗余与矛盾整合
type MemoryConsolidator struct {
	mu     sync.Mutex
	store  *store.MemoryStore
	client DreamClient
	lock   *ConsolidateLock
}

// NewMemoryConsolidator 创建整合器
func NewMemoryConsolidator(store *store.MemoryStore, client DreamClient) *MemoryConsolidator {
	return &MemoryConsolidator{
		store:  store,
		client: client,
		lock:   NewConsolidateLock(store.BaseDir()),
	}
}

// Consolidate 执行单次闲时睡眠整合闭环
func (c *MemoryConsolidator) Consolidate(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// 1. 尝试抢占跨进程文件锁
	locked, err := c.lock.TryLock()
	if err != nil {
		return fmt.Errorf("failed to acquire consolidate lock: %w", err)
	}
	if !locked {
		// 锁被占用，跳过本次整理
		return nil
	}
	defer func() {
		_ = c.lock.Unlock()
	}()

	// 2. 加载全部记忆实体
	manifest, err := c.store.ListManifest()
	if err != nil {
		return err
	}
	if len(manifest) <= 1 {
		// 记忆条目过少，无需整理
		return nil
	}

	var allEntries []*store.MemoryEntry
	for _, item := range manifest {
		entry, err := c.store.LoadMemory(item.Filename)
		if err == nil {
			allEntries = append(allEntries, entry)
		}
	}

	// 3. 调用 Dream 模型分析合并与剔除
	merged, toDelete, err := c.client.Consolidate(ctx, allEntries)
	if err != nil {
		return fmt.Errorf("dream consolidation model call failed: %w", err)
	}

	// 4. 清理已被合并或失效的文件，并同步从 MEMORY.md 索引中剔除
	for _, fn := range toDelete {
		_ = c.store.DeleteMemory(fn)
	}

	// 5. 保存合并后的新条目并重新生成索引
	for _, entry := range merged {
		if err := c.store.SaveMemory(entry); err != nil {
			return err
		}
	}

	return nil
}
