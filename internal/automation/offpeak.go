package automation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"zcode-go/internal/tools"
)

// OffPeakStatus 闲时任务状态
type OffPeakStatus string

const (
	OffPeakQueued    OffPeakStatus = "queued"
	OffPeakRunning   OffPeakStatus = "running"
	OffPeakCompleted OffPeakStatus = "completed"
	OffPeakFailed    OffPeakStatus = "failed"
)

// OffPeakTask 闲时排队任务
type OffPeakTask struct {
	ID             string        `json:"id"`
	Title          string        `json:"title"`
	Prompt         string        `json:"prompt"`
	PermissionMode string        `json:"permission_mode,omitempty"`
	Status         OffPeakStatus `json:"status"`
	Output         string        `json:"output,omitempty"`
	Error          string        `json:"error,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	FinishedAt     *time.Time    `json:"finished_at,omitempty"`
}

// OffPeakQueue 闲时任务队列管理器
type OffPeakQueue struct {
	mu    sync.RWMutex
	tasks []*OffPeakTask
}

// NewOffPeakQueue 创建闲时队列
func NewOffPeakQueue() *OffPeakQueue {
	return &OffPeakQueue{
		tasks: make([]*OffPeakTask, 0),
	}
}

// Enqueue 加入闲时队列
func (q *OffPeakQueue) Enqueue(title, prompt, permMode string) (*OffPeakTask, int) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if permMode == "" {
		permMode = "yolo"
	}

	task := &OffPeakTask{
		ID:             generateOffPeakID(),
		Title:          title,
		Prompt:         prompt,
		PermissionMode: permMode,
		Status:         OffPeakQueued,
		CreatedAt:      time.Now(),
	}
	q.tasks = append(q.tasks, task)

	pos := 0
	for _, t := range q.tasks {
		if t.Status == OffPeakQueued {
			pos++
		}
	}

	return task, pos
}

// List 列出所有闲时任务
func (q *OffPeakQueue) List() []*OffPeakTask {
	q.mu.RLock()
	defer q.mu.RUnlock()

	res := make([]*OffPeakTask, len(q.tasks))
	copy(res, q.tasks)
	return res
}

// Cancel 从闲时队列中移除指定任务（仅允许取消仍在排队的任务）。
func (q *OffPeakQueue) Cancel(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	for i, t := range q.tasks {
		if t.ID != id {
			continue
		}
		if t.Status != OffPeakQueued {
			return false
		}
		q.tasks = append(q.tasks[:i], q.tasks[i+1:]...)
		return true
	}
	return false
}

// RunNext 执行队首就绪的闲时任务
func (q *OffPeakQueue) RunNext(ctx context.Context, runner func(ctx context.Context, prompt string) (string, error)) (*OffPeakTask, error) {
	q.mu.Lock()
	var target *OffPeakTask
	for _, t := range q.tasks {
		if t.Status == OffPeakQueued {
			target = t
			break
		}
	}
	if target == nil {
		q.mu.Unlock()
		return nil, nil // 队列为空
	}
	target.Status = OffPeakRunning
	q.mu.Unlock()

	out, err := runner(ctx, target.Prompt)

	q.mu.Lock()
	defer q.mu.Unlock()

	now := time.Now()
	target.FinishedAt = &now
	if err != nil {
		target.Status = OffPeakFailed
		target.Error = err.Error()
	} else {
		target.Status = OffPeakCompleted
		target.Output = out
	}

	return target, err
}

func generateOffPeakID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("offpeak_%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("offpeak_%s", hex.EncodeToString(b))
}

// OffPeakCreateTool 闲时任务创建工具
type OffPeakCreateTool struct {
	queue *OffPeakQueue
}

func NewOffPeakCreateTool(queue *OffPeakQueue) *OffPeakCreateTool {
	return &OffPeakCreateTool{queue: queue}
}

func (t *OffPeakCreateTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "OffPeakCreate",
		Category:     "计划自动化",
		DisplayTitle: "OffPeakCreate",
		Icon:         "moon",
		Description:  "创建一键闲时/低峰计算任务。在后台系统算力空闲时自动排队异步执行，适合消耗较大但无需立即交付的重构、测试或分析工作。",
		ReadOnly:     false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"title": map[string]interface{}{
					"type":        "string",
					"description": "简短的任务标题 (如 '重构 utils 目录')",
				},
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "闲时执行时需要的完整详细指令",
				},
				"permission_mode": map[string]interface{}{
					"type":        "string",
					"description": "执行权限模式: 'yolo' (全自动), 'guarded' (防危险指令), 'plan' (只读设计)",
				},
			},
			"required": []string{"title", "prompt"},
		},
	}
}

type OffPeakCreateInput struct {
	Title          string `json:"title"`
	Prompt         string `json:"prompt"`
	PermissionMode string `json:"permission_mode,omitempty"`
}

func (t *OffPeakCreateTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input OffPeakCreateInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid OffPeakCreate input: %w", err)
	}

	if input.Prompt == "" {
		return "", fmt.Errorf("prompt cannot be empty")
	}

	task, pos := t.queue.Enqueue(input.Title, input.Prompt, input.PermissionMode)
	return fmt.Sprintf("OffPeak task [%s] %q successfully queued (Queue Position: #%d).\nWill run unattended when compute is idle.",
		task.ID, task.Title, pos), nil
}

// OffPeakListTool 闲时任务查看工具
type OffPeakListTool struct {
	queue *OffPeakQueue
}

func NewOffPeakListTool(queue *OffPeakQueue) *OffPeakListTool {
	return &OffPeakListTool{queue: queue}
}

func (t *OffPeakListTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "OffPeakList",
		Category:       "计划自动化",
		DisplayTitle:   "OffPeakList",
		Icon:           "list-ordered",
		Description:    "查看当前工作空间所有已排队、正在执行或已完成的闲时计算任务。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
	}
}

func (t *OffPeakListTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	list := t.queue.List()
	if len(list) == 0 {
		return "No off-peak tasks in queue.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Off-Peak Tasks (%d):\n", len(list)))
	for idx, item := range list {
		sb.WriteString(fmt.Sprintf("#%d [%s] %q | Mode: %s | Status: %s\n",
			idx+1, item.ID, item.Title, item.PermissionMode, item.Status))
	}

	return strings.TrimRight(sb.String(), "\n"), nil
}
