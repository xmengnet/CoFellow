package loop

// recall_state.go：会话级记忆召回状态。
//
// 为什么需要它：记忆召回原本每轮都重新扫描、重新让 Selector 选、重新拼进系统
// 提示词，导致两个可观测的坏现象：
//
//  1. 同一会话里同一批记忆被反复注入。Selector 每轮都看到完整清单，
//     于是每轮都选中同一批「明显相关」的文件——用户侧表现为「每轮都提示
//     正在获取记忆」，而实际上大多是重复内容。
//  2. 系统提示词每轮都变。召回块拼在 system message 里，而 system message
//     不落盘、每轮重新装配，于是不同 query 选中不同记忆 → 提示词前缀变化
//     → 整条对话的前缀缓存每轮失效（缓存命中率断崖式下跌）。
//
// 修法（对齐原版 ZCode 的 MemoryRecallState）：把「本会话已召回哪些文件」
// 与「已累积的召回正文」记在 TurnLoop 上（每会话 runner 一个实例，天然按
// 会话隔离）。每轮只召回尚未召回过的新文件，并把新命中追加到累积块里：
//
//   - 没有新命中时，累积块不变 → 系统提示词逐字不变 → 前缀缓存持续命中；
//   - 有新命中时才增长，且只增长一次（内容不重复）；
//   - 已达字符预算上限后不再召回，避免长会话把记忆无限堆进上下文。
//
// 不复用 Transcript 的原因：召回块对 UI 是「已参考 N 条记忆」的过程提示，
// 不是一条用户消息。写成用户消息会被渲染成气泡，还要额外做隐藏规则。
// 留在系统提示词里、由本状态维持其稳定性，改动面最小且语义正确。

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// MemoryRecallSessionCharLimit 是单会话召回正文的累积上限。
//
// 取 61440（60 KiB）与原版 ZCode 的 MEMORY_RECALL_SESSION_CHARACTER_LIMIT 一致：
// 记忆是辅助上下文，不该挤占主对话预算；到顶后停止召回而不是丢弃旧的
// （已注入的内容仍在提示词里，丢掉会造成前后不一致）。
const MemoryRecallSessionCharLimit = 61_440

// recallState 是单会话的召回累积状态（由 turnMu 串行保护）。
type recallState struct {
	// files 是本会话已注入过的记忆文件名（去重集合）。
	files map[string]bool
	// block 是累积的 <system-reminder> 召回正文，逐轮拼接。
	// 它每轮原样进入系统提示词，是前缀缓存稳定的前提。
	block string
	// chars 是 block 的字符数，用于对抗字符预算上限。
	chars int
	// index 是记忆索引（MEMORY.md）的格式化正文，**会话内冻结**。
	//
	// 为什么冻结：索引拼在 system 提示词里，而 system 是整条请求的前缀。
	// Extraction 在每轮结束后都可能重写 MEMORY.md；若下一轮把新索引重新拼进
	// system，前缀从索引处开始全部变化，整段对话的缓存都会失效（实测同一会话
	// 首请求 cache_read 从 5 万级跌到几百）。原版 ZCode 同样只在会话初始化与
	// compaction 后重读索引，中途变化用尾部提醒公告。
	index string
	// indexLoaded 区分「没读过」与「读过但为空」。
	indexLoaded bool
	// announcedIndex 是已经告知模型的索引内容（初始化时等于 index）。
	// 索引变化时只把差异作为本轮尾部的 synthetic 提醒追加，不再改 system。
	announcedIndex string
	// announcedLoaded 区分「还没做过首次对齐」。
	announcedLoaded bool
	// announcedRevision 是最近一次对齐时的版本号（0 表示实现方不提供），
	// 版本未变时连磁盘都不读。
	announcedRevision int64
}

// excludeSet 返回 Selector 应跳过的文件名集合（可为 nil）。
//
// 返回内部 map 而不是副本：调用方只读它，且调用发生在 turnMu 之内。
func (s *recallState) excludeSet() map[string]bool {
	if s == nil || len(s.files) == 0 {
		return nil
	}
	return s.files
}

// exhausted 报告是否已到字符预算上限（不再召回）。
func (s *recallState) exhausted() bool {
	return s != nil && s.chars >= MemoryRecallSessionCharLimit
}

// add 把一轮新命中的召回块并入累积状态。
//
// 只接受「本轮确实召回到了条目」的块：空块并入会让系统提示词多出
// 空行，破坏逐字稳定。
func (s *recallState) add(block string, items []types.RecalledMemoryItem) {
	if s == nil || block == "" || len(items) == 0 {
		return
	}
	if s.files == nil {
		s.files = make(map[string]bool, len(items))
	}
	for _, item := range items {
		if item.Filename != "" {
			s.files[item.Filename] = true
		}
	}
	if s.block != "" {
		s.block += "\n\n"
		s.chars += 2
	}
	s.block += block
	s.chars += len(block)
}

// filterNew 过滤掉本会话已召回过的条目，返回仍未召回的部分。
//
// 用于「Retriever 自己不做去重」的兼容路径：它每轮返回同一批文件名，
// 若原样并入累积块，同一份记忆正文会在提示词里出现多遍。
func (s *recallState) filterNew(items []types.RecalledMemoryItem) []types.RecalledMemoryItem {
	if s == nil || len(s.files) == 0 {
		return items
	}
	out := make([]types.RecalledMemoryItem, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if item.Filename == "" {
			out = append(out, item)
			continue
		}
		// 同一批里重复出现的也去掉。
		if s.files[item.Filename] || seen[item.Filename] {
			continue
		}
		seen[item.Filename] = true
		out = append(out, item)
	}
	return out
}

// reset 清空状态（切换记忆库 / 关闭记忆时调用）。
//
// 必须清：换到另一个项目的记忆库后，旧的已召回集合、正文与索引都不再适用，
// 继续累积会把项目 A 的记忆永久留在项目 B 的提示词里。
func (s *recallState) reset() {
	if s == nil {
		return
	}
	s.files = nil
	s.block = ""
	s.chars = 0
	s.index = ""
	s.indexLoaded = false
	s.announcedIndex = ""
	s.announcedLoaded = false
	s.announcedRevision = 0
}

// resetAnnounced 丢弃「已公告的索引」进度，回到 system 里的冻结快照。
//
// Retry 截断历史后，被截掉的那一轮可能包含索引增量公告；下一次请求必须
// 重新比较磁盘索引与 system 里的快照，把丢失的变化再公告一次。
func (s *recallState) resetAnnounced() {
	if s == nil {
		return
	}
	s.announcedIndex = s.index
	s.announcedLoaded = s.indexLoaded
	// -1 保证下一轮即使 mtime 没变也会重新读盘比对。
	s.announcedRevision = -1
}

// memoryIndex 返回本会话要注入的记忆索引正文。
//
// provider 为 nil 时不注入。只读一次并冻结：system 提示词在会话内必须逐字
// 不变，否则整段前缀缓存失效。会话中途新增的记忆由 indexDelta 以尾部提醒
// 告知模型，不再改写这里返回的内容。
func (s *recallState) memoryIndex(provider MemoryIndexProvider) string {
	if s == nil || provider == nil {
		return ""
	}
	if !s.indexLoaded {
		// 先取版本号再读正文：两次读取之间若发生写入，正文比版本新，
		// 下一轮比对时版本已经变化，不会漏掉这次更新。
		revision := int64(0)
		if rp, ok := provider.(MemoryIndexRevisionProvider); ok {
			revision = rp.MemoryIndexRevision()
		}
		s.index = provider.MemoryIndex()
		s.indexLoaded = true
		if !s.announcedLoaded {
			s.announcedIndex = s.index
			s.announcedLoaded = true
			s.announcedRevision = revision
		}
	}
	return s.index
}

// indexDelta 返回本轮需要告知模型的索引变化（空串表示没有变化）。
//
// 首次对齐以当前索引为基线、不返回任何内容（system 里已经有它）；之后每次
// 变化把新增/变更的条目与删除的文件名拼成一段提醒，由调用方以 synthetic
// user 消息追加到本轮历史末尾并落盘。这样 system 前缀在整个会话内保持稳定，
// 新记忆又不会对模型隐身。
func (s *recallState) indexDelta(provider MemoryIndexProvider) string {
	if s == nil || provider == nil {
		return ""
	}
	if !s.indexLoaded {
		s.memoryIndex(provider)
	}
	revision := int64(0)
	tracked := false
	if rp, ok := provider.(MemoryIndexRevisionProvider); ok {
		revision = rp.MemoryIndexRevision()
		tracked = true
	}
	if s.announcedLoaded && tracked && revision == s.announcedRevision {
		return ""
	}
	current := provider.MemoryIndex()
	if !s.announcedLoaded {
		s.announcedIndex = current
		s.announcedLoaded = true
		s.announcedRevision = revision
		return ""
	}
	s.announcedRevision = revision
	delta := memoryIndexDelta(s.announcedIndex, current)
	s.announcedIndex = current
	return delta
}

const (
	// maxMemoryIndexDeltaLines 是一次尾部提醒最多列出多少条新增/变更条目。
	// 超过说明索引整体重写，逐条列出只会把提醒本身变成上下文噪声。
	maxMemoryIndexDeltaLines = 20
	// maxMemoryIndexDeltaChars 是同一条提醒的字符上限。
	maxMemoryIndexDeltaChars = 4000
)

// memoryIndexDelta 比较两份索引正文，生成给模型看的增量提醒。
//
// 索引是 Markdown 列表，按整行比较即可：条目改动表现为「旧行消失、新行出现」，
// 同一文件名同时出现在两侧时视为更新而不是删除。输出为空表示只改了空白或顺序。
func memoryIndexDelta(before, after string) string {
	before = strings.TrimSpace(before)
	after = strings.TrimSpace(after)
	if before == after {
		return ""
	}

	beforeLines := splitMemoryIndexLines(before)
	afterLines := splitMemoryIndexLines(after)
	beforeSet := make(map[string]bool, len(beforeLines))
	for _, line := range beforeLines {
		beforeSet[line] = true
	}
	afterSet := make(map[string]bool, len(afterLines))
	for _, line := range afterLines {
		afterSet[line] = true
	}

	var added []string
	addedFiles := make(map[string]bool)
	for _, line := range afterLines {
		if beforeSet[line] {
			continue
		}
		added = append(added, line)
		if file := memoryIndexLineFile(line); file != "" {
			addedFiles[file] = true
		}
	}

	var removed []string
	for _, line := range beforeLines {
		if afterSet[line] {
			continue
		}
		file := memoryIndexLineFile(line)
		// 同一文件的新行已经出现在新增里，说明是改写而不是删除。
		if file != "" && !addedFiles[file] {
			removed = append(removed, file)
		}
	}

	if len(added) == 0 && len(removed) == 0 {
		return ""
	}

	totalChars := 0
	for _, line := range added {
		totalChars += len(line)
	}
	if len(added) > maxMemoryIndexDeltaLines || totalChars > maxMemoryIndexDeltaChars {
		return "[System Note: MEMORY.md changed during this session (many entries). " +
			"Read the memory index file again if you need the current list.]"
	}

	var sb strings.Builder
	sb.WriteString("[System Note: MEMORY.md changed during this session.")
	if len(added) > 0 {
		sb.WriteString(" New or updated entries:\n")
		sb.WriteString(strings.Join(added, "\n"))
	}
	if len(removed) > 0 {
		sb.WriteString("\nRemoved entries: ")
		sb.WriteString(strings.Join(removed, ", "))
	}
	sb.WriteString("\nRead the memory index file if you need the full current index.]")
	return sb.String()
}

// splitMemoryIndexLines 拆出索引里非空、去掉首尾空白的行。
func splitMemoryIndexLines(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// memoryIndexLineFile 从 `- [Title](file.md) — hook` 里取出文件名；非条目行返回空。
func memoryIndexLineFile(line string) string {
	start := strings.Index(line, "](")
	if start < 0 {
		return ""
	}
	rest := line[start+2:]
	end := strings.Index(rest, ")")
	if end <= 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}
