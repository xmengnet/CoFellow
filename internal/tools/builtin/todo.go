package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"liyp.cc/cofellow/internal/tools"
)

// 本文件补齐 parity spec P2-1 中的待办工具（TodoWrite / TodoRead）。
//
// 背景：UI 早就有待办卡渲染分支（`internal/ui/tool_cards.go` 的 renderTodoCard），
// 权限层的 plan 闸门白名单里也写了 TodoWrite/TodoRead，但宿主从未注册这两个工具——
// 模型调用会得到 "tool not registered"，卡片分支成了死代码。
//
// 语义对齐原版：
//   - TodoWrite 是**全量覆盖**：模型每次提交完整的待办列表，而不是增量补丁。
//     这样列表状态只有一个所有者（TodoStore），不会出现「同一项既有 pending 又有 completed」。
//   - TodoRead 返回当前列表；模型在长任务里用它确认进度，避免凭空回忆。
//   - 状态只存在于本次进程的会话级内存，不落盘（原版同样不持久化待办）。

// TodoStatus 待办项状态。
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoCompleted  TodoStatus = "completed"
)

// TodoItem 单条待办。
type TodoItem struct {
	Content  string     `json:"content"`
	Status   TodoStatus `json:"status"`
	Priority string     `json:"priority,omitempty"` // high / medium / low
}

// TodoStore 按会话保存待办列表。
//
// 对齐原版：TodoRead/TodoWrite 用当前 sessionID 读写（原版
// sessionStore.readTodos/updateTodos({sessionID})）。放在进程级单例上会让
// A 会话的待办出现在 B、B 再写会覆盖 A——这正是「会话串」的典型表现。
//
// 线程模型：TurnLoop 内工具串行执行（TodoWrite 不是只读/并发安全），
// 但 UI 可能同时读取，因此用 RWMutex 保护；返回值一律复制，调用方不得持有内部切片。
type TodoStore struct {
	mu    sync.RWMutex
	items map[string][]TodoItem
}

// NewTodoStore 创建空的待办存储。
func NewTodoStore() *TodoStore { return &TodoStore{} }

// Set 全量覆盖默认会话的待办列表（无会话上下文的测试/单会话路径）。
func (s *TodoStore) Set(items []TodoItem) []TodoItem {
	return s.SetFor("", items)
}

// SetFor 全量覆盖指定会话的待办列表，返回保存后的副本。
func (s *TodoStore) SetFor(sessionID string, items []TodoItem) []TodoItem {
	normalized := normalizeTodos(items)
	s.mu.Lock()
	if s.items == nil {
		s.items = make(map[string][]TodoItem)
	}
	s.items[sessionID] = normalized
	s.mu.Unlock()
	return append([]TodoItem(nil), normalized...)
}

// List 返回默认会话的待办列表副本。
func (s *TodoStore) List() []TodoItem { return s.ListFor("") }

// ListFor 返回指定会话的待办列表副本。
func (s *TodoStore) ListFor(sessionID string) []TodoItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]TodoItem(nil), s.items[sessionID]...)
}

// RemoveSession 释放会话的待办状态（会话删除/runner 释放时调用）。
func (s *TodoStore) RemoveSession(sessionID string) {
	if s == nil || sessionID == "" {
		return
	}
	s.mu.Lock()
	delete(s.items, sessionID)
	s.mu.Unlock()
}

// normalizeTodos 收敛状态取值并丢弃空内容项。
// 状态非法时按 pending 处理：宁可让模型看到「还没做」，也不要把非法状态当成已完成。
func normalizeTodos(items []TodoItem) []TodoItem {
	out := make([]TodoItem, 0, len(items))
	for _, item := range items {
		content := strings.TrimSpace(item.Content)
		if content == "" {
			continue
		}
		status := item.Status
		switch status {
		case TodoPending, TodoInProgress, TodoCompleted:
		default:
			status = TodoPending
		}
		out = append(out, TodoItem{
			Content:  content,
			Status:   status,
			Priority: strings.ToLower(strings.TrimSpace(item.Priority)),
		})
	}
	return out
}

// TodoWriteTool 提交完整待办列表。
type TodoWriteTool struct {
	store *TodoStore
}

// NewTodoWriteTool 创建 TodoWrite 工具。
func NewTodoWriteTool(store *TodoStore) *TodoWriteTool {
	if store == nil {
		store = NewTodoStore()
	}
	return &TodoWriteTool{store: store}
}

// Metadata 声明元数据。
// 待办只是会话内状态，不碰文件，因此标记为只读并允许并发；
// 但它带有语义副作用（覆盖列表），所以不标 Destructive。
func (t *TodoWriteTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "TodoWrite",
		Category:     "任务待办",
		DisplayTitle: "TodoWrite",
		Icon:         "list-todo",
		Description:  "提交并覆盖当前的待办任务列表。每次都必须传完整列表，不是增量修改。只用于跟踪多步任务的进度。",
		ReadOnly:     true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"todos": map[string]interface{}{
					"type":        "array",
					"description": "完整的待办列表",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"content":  map[string]interface{}{"type": "string", "description": "任务内容"},
							"status":   map[string]interface{}{"type": "string", "description": "pending | in_progress | completed"},
							"priority": map[string]interface{}{"type": "string", "description": "high | medium | low"},
						},
						"required": []string{"content", "status"},
					},
				},
			},
			"required": []string{"todos"},
		},
	}
}

// Execute 全量保存待办列表并返回可读摘要。
func (t *TodoWriteTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input struct {
		Todos []TodoItem `json:"todos"`
	}
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid TodoWrite input: %w", err)
	}
	if len(input.Todos) == 0 {
		return "", fmt.Errorf("todos cannot be empty; pass the full list each time")
	}

	items := t.store.SetFor(tools.SessionFromContext(ctx), input.Todos)
	return formatTodoSummary(items), nil
}

// TodoReadTool 读取当前待办列表。
type TodoReadTool struct {
	store *TodoStore
}

// NewTodoReadTool 创建 TodoRead 工具。
func NewTodoReadTool(store *TodoStore) *TodoReadTool {
	if store == nil {
		store = NewTodoStore()
	}
	return &TodoReadTool{store: store}
}

// Metadata 声明元数据。
func (t *TodoReadTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "TodoRead",
		Category:       "任务待办",
		DisplayTitle:   "TodoRead",
		Icon:           "list-ordered",
		Description:    "读取当前待办任务列表，用于确认多步任务的进度。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		},
	}
}

// Execute 返回当前会话的列表摘要。
func (t *TodoReadTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	items := t.store.ListFor(tools.SessionFromContext(ctx))
	if len(items) == 0 {
		return "No todos yet. Use TodoWrite to create the task list.", nil
	}
	return formatTodoSummary(items), nil
}

// formatTodoSummary 把列表渲染成模型可读的文本。
// 带上状态标记与进度计数，让模型能用一次工具结果判断还剩多少工作。
func formatTodoSummary(items []TodoItem) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Todo list (%d items, %d completed):\n", len(items), countCompleted(items)))
	for _, item := range items {
		marker := "[ ]"
		switch item.Status {
		case TodoCompleted:
			marker = "[x]"
		case TodoInProgress:
			marker = "[>]"
		}
		sb.WriteString(fmt.Sprintf("%s %s", marker, item.Content))
		if item.Priority != "" {
			sb.WriteString(" (" + item.Priority + ")")
		}
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func countCompleted(items []TodoItem) int {
	done := 0
	for _, item := range items {
		if item.Status == TodoCompleted {
			done++
		}
	}
	return done
}
