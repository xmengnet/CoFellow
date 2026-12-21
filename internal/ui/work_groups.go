package ui

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

// 本文件是「过程分组」的纯函数层：把一轮里的有序片段折成
// 「单条 / 分组」渲染项，对齐原版 ZCode 4.0 的三级结构
// （docs/ui/conversation-work-hierarchy-spec.md）：
//
//	轮级「已工作 N」→ 分组级「已执行 N 命令」→ 单条「已执行 <标题>」
//
// 分组规则与原版 groupConsecutiveAssistantSummaries 同构：
//   - 思考与可归类工具（explore / run / change / session）参与合并；
//   - 正文、子智能体、未归类工具是硬边界，遇到立即断开；
//   - 连续可合并项少于 2 条时退化为单条，不画组头。
//
// 纯函数：不碰 ui.Context、不碰窗口，分组与统计都能用单测钉住。

// WorkCategory 是过程分组的类别。
type WorkCategory string

const (
	WorkCategoryExplore WorkCategory = "explore"
	WorkCategoryRun     WorkCategory = "run"
	WorkCategoryChange  WorkCategory = "change"
	WorkCategorySession WorkCategory = "session"
)

// WorkEntry 是分组内的一个片段及其在原始 parts 里的下标。
type WorkEntry struct {
	Part  MessagePart
	Index int
}

// WorkRenderItem 是折叠区的一个渲染项：单条或分组。
//
// Key 用组首片段下标而不是内容：流式增量会不断改写最后一条片段，
// 下标在整轮内稳定，展开态不会因为文本变化而丢失。
type WorkRenderItem struct {
	Group   bool
	Key     int
	Entries []WorkEntry
}

// normalizeToolName 归一化工具名：大小写、下划线、连字符都不参与分类。
func normalizeToolName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// toolWorkCategory 返回工具的分组类别；空串表示边界（不参与合并）。
//
// 子智能体（Agent/Task）、计划模式切换、提问、Workflow 工具都返回空：
// 它们不是「过程命令」，塞进「已执行 N 命令」会让用户误以为只是普通命令。
func toolWorkCategory(name string) WorkCategory {
	switch normalizeToolName(name) {
	case "read", "readfile", "readsessioncontext", "glob", "grep", "search",
		"listfiles", "listdir", "webfetch", "websearch":
		return WorkCategoryExplore
	case "bash", "terminal", "shell", "execute", "noderepl":
		return WorkCategoryRun
	case "write", "writefile", "createfile", "edit", "editfile",
		"applypatch", "patch", "diff", "multiedit":
		return WorkCategoryChange
	case "todowrite", "todoread", "todo":
		return WorkCategorySession
	default:
		return ""
	}
}

// isMergeableWorkPart 判断片段能否进入分组。
func isMergeableWorkPart(p MessagePart) bool {
	switch p.Kind {
	case PartReasoning:
		return true
	case PartTool:
		return p.Tool != nil && toolWorkCategory(p.Tool.ToolName) != ""
	default:
		return false
	}
}

// groupWorkParts 把有序片段折成渲染项。
func groupWorkParts(parts []MessagePart) []WorkRenderItem {
	items := make([]WorkRenderItem, 0, len(parts))
	current := make([]WorkEntry, 0, 4)

	flush := func() {
		if len(current) == 0 {
			return
		}
		// 必须复制：current 会被后续 append 复用底层数组，
		// 直接存进 items 会让前一个组的 entries 被后一个组覆盖。
		entries := make([]WorkEntry, len(current))
		copy(entries, current)
		if len(entries) == 1 {
			items = append(items, WorkRenderItem{Key: entries[0].Index, Entries: entries})
		} else {
			items = append(items, WorkRenderItem{Group: true, Key: entries[0].Index, Entries: entries})
		}
		current = current[:0]
	}

	for index, part := range parts {
		if isMergeableWorkPart(part) {
			current = append(current, WorkEntry{Part: part, Index: index})
			continue
		}
		flush()
		items = append(items, WorkRenderItem{Key: index, Entries: []WorkEntry{{Part: part, Index: index}}})
	}
	flush()
	return items
}

// formatWorkGroupStatistics 生成组头统计文案，顺序与原版一致：探索、执行、修改。
func formatWorkGroupStatistics(entries []WorkEntry) string {
	explore, run, reasoning := 0, 0, 0
	files := make(map[string]struct{})

	for _, entry := range entries {
		switch entry.Part.Kind {
		case PartReasoning:
			reasoning++
		case PartTool:
			tool := entry.Part.Tool
			if tool == nil {
				continue
			}
			switch toolWorkCategory(tool.ToolName) {
			case WorkCategoryExplore:
				explore++
			case WorkCategoryRun, WorkCategorySession:
				run++
			case WorkCategoryChange:
				if path := toolChangedPath(tool); path != "" {
					files[path] = struct{}{}
				} else {
					run++
				}
			}
		}
	}

	parts := make([]string, 0, 3)
	if explore > 0 {
		parts = append(parts, locales.WorkGroupsStatExplored(explore))
	}
	if run > 0 {
		parts = append(parts, locales.WorkGroupsStatRan(run))
	}
	if len(files) > 0 {
		parts = append(parts, locales.WorkGroupsStatChanged(len(files)))
	}
	if len(parts) == 0 {
		if reasoning > 0 {
			return locales.WorkGroupsThinking()
		}
		return locales.WorkGroupsProcess()
	}
	return strings.Join(parts, locales.WorkGroupsStatSeparator())
}

// workGroupIconCategory 选组头代表图标：修改 > 执行 > 探索 > 思考。
func workGroupIconCategory(entries []WorkEntry) WorkCategory {
	best := WorkCategory("")
	bestRank := 0
	rank := map[WorkCategory]int{
		WorkCategoryChange:  3,
		WorkCategoryRun:     2,
		WorkCategorySession: 2,
		WorkCategoryExplore: 1,
	}
	for _, entry := range entries {
		if entry.Part.Kind != PartTool || entry.Part.Tool == nil {
			continue
		}
		category := toolWorkCategory(entry.Part.Tool.ToolName)
		if rank[category] > bestRank {
			best = category
			bestRank = rank[category]
		}
	}
	return best
}

// toolSummaryTitle 提取单行摘要的主标题：description 优先，其次命令/路径/查询。
func toolSummaryTitle(tool *ToolDisplayItem) string {
	if tool == nil {
		return ""
	}
	input := parseToolInput(tool.Input)
	if description := readToolInputString(input, "description"); description != "" {
		return description
	}
	if command := readToolInputString(input, "command"); command != "" {
		return firstLineOfToolInput(command)
	}
	if path := readToolInputString(input, "file_path"); path != "" {
		return filepath.Base(path)
	}
	if path := readToolInputString(input, "path"); path != "" {
		return filepath.Base(path)
	}
	for _, key := range []string{"query", "pattern", "search_query", "url", "prompt"} {
		if value := readToolInputString(input, key); value != "" {
			return firstLineOfToolInput(value)
		}
	}
	return tool.ToolName
}

// toolActionLabel 是单行摘要左侧的动作词。
func toolActionLabel(tool *ToolDisplayItem) string {
	if tool == nil {
		return locales.WorkGroupsActionDone()
	}
	switch tool.State {
	case types.ToolStatePending, types.ToolStateRunning:
		return locales.WorkGroupsActionRunning()
	case types.ToolStateError:
		return locales.WorkGroupsActionFailed()
	}
	switch toolWorkCategory(tool.ToolName) {
	case WorkCategoryExplore:
		return locales.WorkGroupsActionExplored()
	case WorkCategoryChange:
		return locales.WorkGroupsActionChanged()
	default:
		return locales.WorkGroupsActionDone()
	}
}

// toolChangedPath 取修改类工具的目标路径，用于文件去重计数。
func toolChangedPath(tool *ToolDisplayItem) string {
	input := parseToolInput(tool.Input)
	if path := readToolInputString(input, "file_path"); path != "" {
		return path
	}
	return readToolInputString(input, "path")
}

func parseToolInput(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil
	}
	return value
}

func readToolInputString(input map[string]any, key string) string {
	if input == nil {
		return ""
	}
	value, ok := input[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(value)
}

func firstLineOfToolInput(text string) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if len([]rune(line)) > 80 {
		return string([]rune(line)[:79]) + "…"
	}
	return line
}
