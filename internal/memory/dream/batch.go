package dream

// batch.go：把整理拆成多批。
//
// 一次整理要读入全部记忆正文。实测本项目 191 条、234KB，约 8 万 tokens：
// 多数模型窗口装不下，装得下也会因为单次请求过大而超时——这正是「整理
// 跑过但失败、而用户毫无察觉」的根因。
//
// 分批的代价是失去了「跨主题全局合并」的能力，但换来的是整理真的能跑完。
// 配合写时消解（新增记忆时就判断是否并入旧条目），长期收敛仍然成立。

import (
	"liyp.cc/cofellow/internal/memory/store"
)

const (
	// batchMaxBytes 是单批正文的字节上限。
	//
	// 取 48KB ≈ 16K tokens（中文按 3 字节/字粗算）：留足空间给系统提示词、
	// 已有的 JSON 结构与模型输出，常见 32K/128K 窗口都能装下。
	batchMaxBytes = 48 << 10

	// batchMaxEntries 是单批条目数上限，防止大量短条目把请求条数撑爆。
	batchMaxEntries = 40
)

// batchEntries 按体积与条数把条目切成多批。
//
// 单条超限时仍自成一批：宁可在模型侧被截断，也不能悄悄丢弃——丢掉的
// 记忆是静默损失，而超限只是这一次整理不完整，下次还会再来。
func batchEntries(entries []*store.MemoryEntry, maxBytes int) [][]*store.MemoryEntry {
	if len(entries) == 0 {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = batchMaxBytes
	}

	batches := make([][]*store.MemoryEntry, 0, 1+len(entries)/batchMaxEntries)
	current := make([]*store.MemoryEntry, 0, batchMaxEntries)
	currentBytes := 0

	flush := func() {
		if len(current) > 0 {
			batches = append(batches, current)
			current = make([]*store.MemoryEntry, 0, batchMaxEntries)
			currentBytes = 0
		}
	}

	for _, e := range entries {
		if e == nil {
			continue
		}
		size := len(e.Content)
		// 当前批已有内容，再加这条会超限 → 先结算。
		if len(current) > 0 && (currentBytes+size > maxBytes || len(current) >= batchMaxEntries) {
			flush()
		}
		current = append(current, e)
		currentBytes += size
	}
	flush()
	return batches
}
