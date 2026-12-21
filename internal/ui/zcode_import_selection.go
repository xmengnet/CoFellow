package ui

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/importer/zcode"
	"liyp.cc/cofellow/locales"
)

// 本文件是 ZCode 导入「按项目 / 任务 / 记忆」勾选的纯逻辑层（无 mygo 渲染依赖）：
//   - 勾选状态以「集合」保存，不存三态值；三态由集合与探测结果实时推导，
//     避免出现「父项勾了但子项没勾」这类自相矛盾的状态；
//   - 所有写操作都只改集合，渲染层每帧重新计算外观。
//
// 规范：docs/status/zcode-import-onboarding-spec.md §2.7 / §4。

// importSelectionState 是导入分区的勾选状态。
//
// 键的取值：
//   - 会话：ZCode 侧会话 ID（不带 sess_imported_ 前缀）；
//   - 记忆：桶键（源记忆目录名），粒度是「整个项目的记忆」，不做单条记忆勾选。
//
// 为什么记忆不做到单条：源库有 186 条记忆、27 个项目，逐条勾选在设置页里
// 会变成一个几百行的列表，而实际使用中用户只关心「这个项目的记忆要不要」。
type importSelectionState struct {
	// Sessions 是勾选的会话 ID 集合。
	Sessions map[string]bool
	// MemoryBuckets 是勾选了「该项目全部记忆」的桶键集合。
	MemoryBuckets map[string]bool
}

// newImportSelection 创建一个空选择集。
func newImportSelection() importSelectionState {
	return importSelectionState{
		Sessions:      map[string]bool{},
		MemoryBuckets: map[string]bool{},
	}
}

// ready 判断集合是否已初始化（零值也可安全查询，但写入前必须先初始化）。
func (s *importSelectionState) ready() {
	if s.Sessions == nil {
		s.Sessions = map[string]bool{}
	}
	if s.MemoryBuckets == nil {
		s.MemoryBuckets = map[string]bool{}
	}
}

// reset 清空所有勾选。
func (s *importSelectionState) reset() {
	s.Sessions = map[string]bool{}
	s.MemoryBuckets = map[string]bool{}
}

// selectableSessions 返回某个桶里可选（未导入）的会话 ID。
func selectableSessions(b zcode.ProjectBucket) []string {
	ids := make([]string, 0, len(b.Sessions))
	for _, item := range b.Sessions {
		if item.Imported {
			continue
		}
		ids = append(ids, item.ID)
	}
	return ids
}

// bucketSessionState 计算某个项目下会话勾选的三态。
//
// 全部可选项都勾上 → On；一个都没勾 → Off；其余 → Mixed。
// 没有可选项（全部已导入）时返回 Off，界面上该项目不可勾。
func (s *importSelectionState) bucketSessionState(b zcode.ProjectBucket) ui.CheckState {
	ids := selectableSessions(b)
	if len(ids) == 0 {
		return ui.CheckOff
	}
	checked := 0
	for _, id := range ids {
		if s.Sessions[id] {
			checked++
		}
	}
	switch checked {
	case 0:
		return ui.CheckOff
	case len(ids):
		return ui.CheckOn
	default:
		return ui.CheckMixed
	}
}

// toggleBucketSessions 把一个项目的全部会话切到指定状态。
func (s *importSelectionState) toggleBucketSessions(b zcode.ProjectBucket, on bool) {
	s.ready()
	for _, id := range selectableSessions(b) {
		if on {
			s.Sessions[id] = true
		} else {
			delete(s.Sessions, id)
		}
	}
}

// memorySelectable 判断某个桶是否有可导入记忆。
func memorySelectable(b zcode.ProjectBucket) bool {
	return b.MemoryCount > 0
}

// memoryOn 判断某个桶的记忆是否被勾选。
func (s *importSelectionState) memoryOn(b zcode.ProjectBucket) bool {
	return s.MemoryBuckets[b.Key]
}

// setMemory 设置某个桶的记忆勾选。
func (s *importSelectionState) setMemory(b zcode.ProjectBucket, on bool) {
	s.ready()
	if on {
		s.MemoryBuckets[b.Key] = true
	} else {
		delete(s.MemoryBuckets, b.Key)
	}
}

// selectedSessionIDs 把勾选结果汇总成 importer 需要的白名单。
//
// 返回 (ids, all)：ids 为空且 all 为 true 表示「该类别全选」。
// 这里不做全选优化——勾选集合已经是用户意图的精确表达，始终传白名单更安全：
// 用户在勾选树上看不到的新增数据不应该被静默导入。
func (s *importSelectionState) selectedSessionIDs() []string {
	ids := make([]string, 0, len(s.Sessions))
	for id, on := range s.Sessions {
		if on {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// selectedMemoryKeys 把勾选的记忆桶展开成 "目录名/文件名" 白名单，
// 与 importer 侧 ImportSelection.MemoryKeys 的口径一致。
func (s *importSelectionState) selectedMemoryKeys(det zcode.Detection) []string {
	if len(s.MemoryBuckets) == 0 {
		return nil
	}
	var keys []string
	for _, b := range det.Projects {
		if !s.MemoryBuckets[b.Key] {
			continue
		}
		keys = append(keys, b.MemoryKeys...)
	}
	sort.Strings(keys)
	return keys
}

// toImportSelection 把界面勾选转换成 importer 的显式选择。
func (s *importSelectionState) toImportSelection(det zcode.Detection) zcode.ImportSelection {
	sessionIDs := s.selectedSessionIDs()
	memoryKeys := s.selectedMemoryKeys(det)
	return zcode.ImportSelection{
		Memories:   len(memoryKeys) > 0,
		Sessions:   len(sessionIDs) > 0,
		SessionIDs: sessionIDs,
		MemoryKeys: memoryKeys,
	}
}

// summary 返回「已选 N 个任务 / M 条记忆」，供按钮与状态栏展示。
func (s *importSelectionState) summary(det zcode.Detection) (sessions, memories int) {
	sessions = len(s.selectedSessionIDs())
	for _, b := range det.Projects {
		if s.MemoryBuckets[b.Key] {
			memories += b.MemoryCount
		}
	}
	return sessions, memories
}

// defaultImportSelection 按 spec §2.4 生成默认勾选：
// 记忆全勾（体积小、收益高），会话一律不勾（几百个历史任务会淹没当前工作）。
func defaultImportSelection(det zcode.Detection) importSelectionState {
	sel := newImportSelection()
	for _, b := range det.Projects {
		if memorySelectable(b) {
			sel.MemoryBuckets[b.Key] = true
		}
	}
	return sel
}

// importSelectionHint 生成「至少选择一项」的引导文案。
func importSelectionHint(det zcode.Detection) string {
	var parts []string
	if det.MemoryCount > 0 {
		parts = append(parts, locales.ZcodeImportHintMemory())
	}
	if det.SessionCount > 0 {
		parts = append(parts, locales.ZcodeImportHintTask())
	}
	if len(parts) == 0 {
		return locales.ZcodeImportNoData()
	}
	return locales.ZcodeImportHintPrefix() + strings.Join(parts, locales.ZcodeImportHintOr())
}
