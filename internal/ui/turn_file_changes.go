package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools/diff"
)

// 本文件把一轮 transcript 中的文件写工具结算成「本轮改了什么」。
//
// 唯一事实仍是 Session.Messages：这里只做展示派生，不新增持久化字段。
// 这样历史会话切回、分支与重试都走同一条计算路径，不会出现两份互相漂移的文件列表。

// turnFileChangeDraft 是聚合中的单文件草稿；后出现的操作覆盖前面的快照，
// 因为摘要表达的是本轮结束时的最终结果，而不是每次工具调用。
type turnFileChangeDraft struct {
	change *TurnFileChange
	// sawDiff 记录该文件在本轮是否至少有过一份 unified diff；
	// 同一路径后来失败/无 diff 的调用不能把之前的真实变更覆盖掉。
	sawDiff bool
	// callIDs 记录本轮所有成功写入该文件的工具调用，供撤销定位写前镜像。
	callIDs []string
}

// buildTurnFileChanges 从 history 里 lastUserIndex 之后的本轮消息提炼文件变更。
//
// 只认成功的写文件工具结果（ToolStateCompleted）；失败调用不得计入，
// 否则用户会看到一份「文件改了」但磁盘并未变化的摘要。
func buildTurnFileChanges(app *ChatApp, history []types.ModelMessage, lastUserIndex int) []*TurnFileChange {
	if len(history) == 0 || lastUserIndex < 0 || lastUserIndex >= len(history) {
		return nil
	}
	// 必须截到下一条 user 之前：hydrate 会逐轮回放历史，
	// 若一直扫到 transcript 末尾，上一轮的摘要会把后续轮次的文件也算进来。
	turnEnd := nextUserMessageIndex(history, lastUserIndex)

	toolOutputs := make(map[string]string)
	for i := lastUserIndex + 1; i < turnEnd; i++ {
		m := history[i]
		if m.Role == types.RoleTool && m.ToolCallID != "" {
			toolOutputs[m.ToolCallID] = m.Content.Text
		}
	}

	byPath := make(map[string]*turnFileChangeDraft)
	for i := lastUserIndex + 1; i < turnEnd; i++ {
		m := history[i]
		if m.Role != types.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		for _, tc := range m.ToolCalls {
			if !isTurnFileChangeTool(tc.Name) {
				continue
			}
			output := toolOutputs[tc.ID]
			if !isSuccessfulTurnFileWrite(tc.Name, output) {
				continue
			}
			path := parseFilePath(tc.Name, string(tc.Input), output)
			if path == "" || path == tc.Name {
				continue
			}
			change := describeTurnFileChange(tc.Name, path, string(tc.Input), output, app.resolveCurrentWorkspaceRoot())
			if change == nil {
				continue
			}
			key := normalizedTurnChangePath(change.Path)
			if draft := byPath[key]; draft != nil {
				if isUnifiedDiff(output) || !draft.sawDiff {
					*draft.change = *change
				}
				if isUnifiedDiff(output) {
					draft.sawDiff = true
				}
				draft.callIDs = append(draft.callIDs, tc.ID)
				continue
			}
			byPath[key] = &turnFileChangeDraft{
				change:  change,
				sawDiff: isUnifiedDiff(output),
				callIDs: []string{tc.ID},
			}
		}
	}

	changes := make([]*TurnFileChange, 0, len(byPath))
	for _, draft := range byPath {
		draft.change.ToolCallIDs = draft.callIDs
		changes = append(changes, draft.change)
	}
	sort.SliceStable(changes, func(i, j int) bool {
		return changes[i].Path < changes[j].Path
	})
	return changes
}

// nextUserMessageIndex 返回 after 之后第一条真实用户输入的下标；
// 没有则返回 history 长度。中断标记虽然也是 user 角色，
// 但它属于本轮收尾，不能作为「下一轮」边界，否则中断前的文件改动会被漏掉。
func nextUserMessageIndex(history []types.ModelMessage, after int) int {
	for i := after + 1; i < len(history); i++ {
		if history[i].Role == types.RoleUser &&
			strings.TrimSpace(history[i].Content.PlainText()) != agentsession.InterruptNotice {
			return i
		}
	}
	return len(history)
}

// isTurnFileChangeTool 只认真正写文件的工具。
// diff 工具是只读的，不能因为输出像 unified diff 就进入本轮变更摘要。
func isTurnFileChangeTool(name string) bool {
	switch strings.ToLower(name) {
	case "write", "edit", "write_to_file", "create_file", "apply_patch", "patch":
		return true
	default:
		return false
	}
}

// isSuccessfulTurnFileWrite 从历史工具结果里判断写文件是否成功。
//
// transcript 只保存 tool 输出，不保存独立失败标记；失败的 write/edit 输出是错误文本。
// 这里按内置工具的成功前缀判定，未知 alias 仅在输出是 unified diff 时视为成功。
func isSuccessfulTurnFileWrite(name, output string) bool {
	lower := strings.ToLower(strings.TrimSpace(output))
	if lower == "" {
		return false
	}
	switch strings.ToLower(name) {
	case "write", "write_to_file", "create_file":
		return strings.Contains(lower, "file successfully written") ||
			strings.Contains(lower, "successfully wrote") ||
			strings.Contains(lower, "successfully created") ||
			isUnifiedDiff(output)
	case "edit":
		return strings.Contains(lower, "successfully edited") || isUnifiedDiff(output)
	case "apply_patch", "patch":
		return strings.Contains(lower, "success") || isUnifiedDiff(output)
	default:
		return false
	}
}

// describeTurnFileChange 把工具名/输入/输出归一成一个摘要项。
func describeTurnFileChange(toolName, path, rawInput, output, workspaceRoot string) *TurnFileChange {
	change := &TurnFileChange{
		Path:     path,
		FileName: filepath.Base(path),
		Diff:     output,
	}

	switch strings.ToLower(toolName) {
	case "write", "write_to_file", "create_file":
		change.Operation = "created"
	default:
		change.Operation = "edited"
	}

	// diff 输出是最高优先级的真实统计；没有 unified diff 时再按输入/磁盘内容估算。
	if isUnifiedDiff(output) {
		change.Added, change.Removed = calcDiffStats(output)
	} else {
		resolved := resolveTurnChangePath(workspaceRoot, path)
		var before, after string
		switch strings.ToLower(toolName) {
		case "write", "write_to_file", "create_file":
			after = extractFileContent(rawInput)
			if after == "" {
				if data, err := os.ReadFile(resolved); err == nil {
					after = string(data)
				}
			}
		default:
			before = extractFileContentField(rawInput, "old_string")
			after = extractFileContentField(rawInput, "new_string")
		}
		if strings.TrimSpace(before) != "" || strings.TrimSpace(after) != "" {
			diffText, stats := diff.ComputeUnified(path, path, before, after, 2)
			if stats != nil {
				change.Added, change.Removed = stats.Added, stats.Deleted
				if !isUnifiedDiff(change.Diff) {
					change.Diff = diffText
				}
			}
		}
	}

	if change.Added == 0 && change.Removed == 0 {
		// 极短的替换可能被 diff 统计为 0；仍保留文件行，避免「改了但看不见」。
		change.Added = 1
	}
	return change
}

func resolveTurnChangePath(root, path string) string {
	if filepath.IsAbs(path) || root == "" {
		return path
	}
	return filepath.Join(root, path)
}

func normalizedTurnChangePath(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

// extractFileContentField 读取编辑输入中的指定字符串字段。
func extractFileContentField(rawInput, key string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err != nil {
		return ""
	}
	value, _ := obj[key].(string)
	return value
}
