package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

// ExecutionResult 单个工具执行结算结果
type ExecutionResult struct {
	ToolCallID string
	ToolName   string
	Output     string
	Error      error
	DurationMs int64
}

// SessionFileTracker 跟踪会话内已读取的文件集合，用于前置校验
type SessionFileTracker struct {
	mu        sync.RWMutex
	readFiles map[string]bool
}

// NewSessionFileTracker 创建文件读状态跟踪器
func NewSessionFileTracker() *SessionFileTracker {
	return &SessionFileTracker{
		readFiles: make(map[string]bool),
	}
}

// MarkRead 标记某路径已被安全读取
func (t *SessionFileTracker) MarkRead(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	clean := filepath.Clean(path)
	t.readFiles[clean] = true
}

// HasRead 判断某路径是否已在此会话中读取过
func (t *SessionFileTracker) HasRead(path string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	clean := filepath.Clean(path)
	return t.readFiles[clean]
}

// Scheduler DAG 并发工具调度器
type Scheduler struct {
	registry    *tools.Registry
	tracker     *SessionFileTracker
	maxParallel int
}

// NewScheduler 创建调度器
func NewScheduler(registry *tools.Registry, tracker *SessionFileTracker) *Scheduler {
	if tracker == nil {
		tracker = NewSessionFileTracker()
	}
	return &Scheduler{
		registry:    registry,
		tracker:     tracker,
		maxParallel: 8,
	}
}

// executionTask 内部调度任务单元
type executionTask struct {
	index int
	call  types.ModelToolCall
	tool  tools.Tool
	meta  tools.ToolMetadata
}

// ExecuteCalls 将模型返回的多个工具调用进行拓扑分组，实施「只读并发批次 + 串行写隔离」，保证性能与一致性
func (s *Scheduler) ExecuteCalls(ctx context.Context, calls []types.ModelToolCall) ([]ExecutionResult, error) {
	if len(calls) == 0 {
		return nil, nil
	}

	results := make([]ExecutionResult, len(calls))

	// 1. 将 calls 转换为带有元数据的任务切片
	tasks := make([]executionTask, len(calls))
	for i, c := range calls {
		tool, exists := s.registry.Get(c.Name)
		var meta tools.ToolMetadata
		if exists {
			meta = tool.Metadata()
		}
		tasks[i] = executionTask{
			index: i,
			call:  c,
			tool:  tool,
			meta:  meta,
		}
	}

	// 2. 拓扑分批：连续只读的划为一组并发，副作用的划为单独一组串行
	var batches [][]executionTask
	var currentBatch []executionTask

	for _, t := range tasks {
		isReadOnly := t.tool != nil && t.meta.ReadOnly && t.meta.ConcurrentSafe
		if isReadOnly {
			currentBatch = append(currentBatch, t)
		} else {
			if len(currentBatch) > 0 {
				batches = append(batches, currentBatch)
				currentBatch = nil
			}
			batches = append(batches, []executionTask{t})
		}
	}
	if len(currentBatch) > 0 {
		batches = append(batches, currentBatch)
	}

	// 3. 按批次执行
	for _, batch := range batches {
		select {
		case <-ctx.Done():
			return results, ctx.Err()
		default:
		}

		if len(batch) == 1 && (!batch[0].meta.ReadOnly || !batch[0].meta.ConcurrentSafe) {
			// 串行副作用执行
			t := batch[0]
			res := s.runSingleTask(ctx, t)
			results[t.index] = res
		} else {
			// 并发只读批次执行
			s.runConcurrentBatch(ctx, batch, results)
		}
	}

	return results, nil
}

func (s *Scheduler) runConcurrentBatch(ctx context.Context, batch []executionTask, results []ExecutionResult) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, s.maxParallel)

	for _, t := range batch {
		wg.Add(1)
		task := t
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[task.index] = ExecutionResult{
					ToolCallID: task.call.ID,
					ToolName:   task.call.Name,
					Error:      ctx.Err(),
				}
				return
			}

			res := s.runSingleTask(ctx, task)
			results[task.index] = res
		}()
	}

	wg.Wait()
}

func (s *Scheduler) runSingleTask(ctx context.Context, t executionTask) ExecutionResult {
	start := time.Now()
	res := ExecutionResult{
		ToolCallID: t.call.ID,
		ToolName:   t.call.Name,
	}

	if t.tool == nil {
		res.Error = fmt.Errorf("tool %q not registered", t.call.Name)
		res.Output = res.Error.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}

	// 前置读强校验：Edit 操作必须在此前已读过目标文件 (ZCode 红线)
	if t.call.Name == "edit" {
		var editPayload struct {
			FilePath string `json:"file_path"`
		}
		_ = json.Unmarshal(t.call.Input, &editPayload)
		if editPayload.FilePath != "" && !s.tracker.HasRead(editPayload.FilePath) {
			res.Error = fmt.Errorf("pre-read violation: you must Read %q before editing it", editPayload.FilePath)
			res.Output = res.Error.Error()
			res.DurationMs = time.Since(start).Milliseconds()
			return res
		}
	}

	output, err := t.tool.Execute(ctx, t.call.Input)
	res.DurationMs = time.Since(start).Milliseconds()
	res.Output = output
	res.Error = err

	// 若是 read 工具且执行成功，在会话中标记该路径已读
	if t.call.Name == "read" && err == nil {
		var readPayload struct {
			FilePath string `json:"file_path"`
		}
		_ = json.Unmarshal(t.call.Input, &readPayload)
		if readPayload.FilePath != "" {
			s.tracker.MarkRead(readPayload.FilePath)
		}
	}

	return res
}
