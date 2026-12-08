// 整合（Dream）的触发策略：
//
// 历史上这里写的是「产品链路不自动触发 Dream」，与原版一致。但注入侧一旦
// 超过 MEMORY.md 的容量上限，唯一的收敛手段就是合并条目 —— 只截断会静默
// 丢掉指针，被丢的那部分记忆模型完全看不见（实测 184 条规模丢 15%）。
//
// 因此现在改为：由调用方（轮次收尾）在「索引超限」时才触发，
// 并受 MinInterval / debounceInterval 节流（见 schedule.go）。
package dream

import (
	"context"
	"fmt"
	"sync"

	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/memory/store"
)

// log 记录整理过程。记忆整理是后台动作，没有日志用户就只能看到「记忆
// 越来越乱」而不知道为什么 —— 实测有过一次整理静默失败、无人察觉。
var log = logging.New("memory.dream")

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

// ConsolidateIfNeeded 只在索引超限且节流窗口已过时执行一次整合。
//
// 返回值表示是否真的跑了整合，供调用方决定要不要记日志/发事件。
//
// 为什么以「索引超限」而不是「距上次 N 天」为主判据：整理本身不是目的，
// 目的是让索引重新装得下。记忆少的时候索引不会超限，也就没有整理的必要，
// 不必按时间空转模型调用。
func (c *MemoryConsolidator) ConsolidateIfNeeded(ctx context.Context) (bool, error) {
	if c == nil || c.store == nil {
		return false, nil
	}

	status, err := c.store.IndexStatus()
	if err != nil {
		return false, nil // 读不到索引不构成整理理由
	}
	if !status.OverLimit {
		return false, nil
	}
	if !shouldAutoConsolidate(c.store.BaseDir(), nowFunc()) {
		return false, nil
	}

	log.Info("memory.consolidate.start", "索引超限，开始整理记忆", logging.Fields{
		Context: map[string]any{
			"dir":           c.store.BaseDir(),
			"indexLines":    status.Lines,
			"indexChars":    status.Chars,
			"omittedLines":  status.OmittedLines,
		},
	})

	err = c.Consolidate(ctx)
	markAutoConsolidate(c.store.BaseDir(), err == nil, nowFunc())
	if err != nil {
		log.Error("memory.consolidate.failed", "记忆整理失败", err, logging.Fields{
			Context: map[string]any{"dir": c.store.BaseDir()},
		})
		return true, err
	}
	log.Info("memory.consolidate.done", "记忆整理完成", logging.Fields{
		Context: map[string]any{"dir": c.store.BaseDir()},
	})
	return true, nil
}

// nowFunc 便于测试注入固定时间。
var nowFunc = timeNow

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

	// 3. 分批调用 Dream 模型分析合并与剔除。
	//
	// 分批而不是一次全量：全部正文可能有 8 万 tokens，单次请求既装不下
	// 也容易超时。单批失败不中断其余批 —— 失败的那批下次整理还会再来，
	// 而已经成功合并的批次没必要重做。
	batches := batchEntries(allEntries, batchMaxBytes)
	log.Info("memory.consolidate.batches", "整理分批", logging.Fields{
		Context: map[string]any{"entries": len(allEntries), "batches": len(batches)},
	})

	var merged []*store.MemoryEntry
	var toDelete []string
	failedBatches := 0
	for i, batch := range batches {
		m, d, batchErr := c.client.Consolidate(ctx, batch)
		if batchErr != nil {
			failedBatches++
			log.Warn("memory.consolidate.batch_failed", "单批整理失败，继续其余批", logging.Fields{
				Context: map[string]any{"batch": i, "size": len(batch)},
			})
			continue
		}
		merged = append(merged, m...)
		toDelete = append(toDelete, d...)
	}
	if failedBatches == len(batches) && len(batches) > 0 {
		return fmt.Errorf("dream: all %d batches failed", failedBatches)
	}

	// 4. 先写合并结果，再删旧文件。
	//
	// 顺序不能反：先删后写时，一旦 SaveMemory 中途失败（磁盘满、权限、
	// 条目校验），被合并掉的旧内容已经没了，新内容又没落盘 —— 等于静默
	// 丢记忆。先写则最坏情况只是留下重复条目，可由下一次整合收敛。
	for _, entry := range merged {
		if err := c.store.SaveMemory(entry); err != nil {
			return fmt.Errorf("save merged memory %q: %w", entry.Name, err)
		}
	}

	// 5. 清理已被合并或失效的旧文件，并同步从 MEMORY.md 索引中剔除
	for _, fn := range toDelete {
		// 不要删掉这一轮刚写进去的合并结果（同名覆盖场景）。
		if containsFilename(merged, fn) {
			continue
		}
		if err := c.store.DeleteMemory(fn); err != nil {
			return fmt.Errorf("delete consolidated memory %q: %w", fn, err)
		}
	}

	return nil
}

// containsFilename 报告 fn 是否对应某个刚保存的合并条目。
func containsFilename(entries []*store.MemoryEntry, fn string) bool {
	for _, e := range entries {
		if e == nil {
			continue
		}
		if e.Filename == fn || e.Name == fn || e.Name+".md" == fn {
			return true
		}
	}
	return false
}
