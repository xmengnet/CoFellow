package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// ExecutionResult 单个工具执行结算结果
type ExecutionResult struct {
	ToolCallID string
	ToolName   string
	Output     string
	// Artifacts 是本次调用登记的可见产物（截图/文件）；不参与模型请求，
	// 随 tool.end 事件与 ToolPart 落到会话里供 UI/Web 展示。
	Artifacts  []types.ToolArtifact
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
	hooks       *hooks.Runner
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

// SetHooks 配置工具执行钩子执行器
func (s *Scheduler) SetHooks(h *hooks.Runner) {
	s.hooks = h
}

// executionTask 内部调度任务单元
type executionTask struct {
	index int
	call  types.ModelToolCall
	tool  tools.Tool
	meta  tools.ToolMetadata
	// readOnly / concurrentSafe 是本**次调用**的并发语义：
	// 优先取工具实现的 CallClassifier（按入参判定），否则退化为 Metadata。
	// 两者分开存是因为元数据只能描述静态性质，Agent 工具是否可并发取决于
	// subagent_type / run_in_background（parity spec P1-5）。
	readOnly       bool
	concurrentSafe bool
}

// classify 决定一次调用的并发语义。
//
// 工具实现 CallClassifier 时以它的判定为准：Agent 工具的 explore/code-search
// 与后台启动都是并发安全的，而静态元数据只能是 ReadOnly=false（通用代理会写文件）。
// 未实现该接口的工具沿用元数据。
func classify(tool tools.Tool, meta tools.ToolMetadata, input json.RawMessage) (readOnly, concurrentSafe bool) {
	if tool == nil {
		return false, false
	}
	if classifier, ok := tool.(tools.CallClassifier); ok {
		ro, cs := classifier.ClassifyCall(input)
		return ro, cs
	}
	return meta.ReadOnly, meta.ConcurrentSafe
}

// ExecuteCalls 将模型返回的多个工具调用进行拓扑分组，实施「只读并发批次 + 串行写隔离」，保证性能与一致性。
//
// 中断语义（parity spec P1-4）：ctx 取消时**不能只返回已跑完的零值结果**——
// 旧实现直接 `return results, ctx.Err()`，剩余调用保持零值，调用方无法区分
// 「没跑过」与「跑了但失败」，历史里会留下悬空 ToolCall（ToolCall 数量 ≠ ToolResult 数量）。
// 现在无论从哪一步中断，都为剩余调用补齐带原因的 ExecutionResult，保证数量闭合。
func (s *Scheduler) ExecuteCalls(ctx context.Context, calls []types.ModelToolCall) ([]ExecutionResult, error) {
	return s.ExecuteCallsWith(ctx, nil, calls)
}

// ExecuteCallsWith 与 ExecuteCalls 相同，但用调用方给的注册表快照解析工具。
//
// 为什么需要：文件/检索/命令工具的根是绑定在实例上的可变字段。
// 多会话并行且分属不同工作区时，必须用「本轮的只读快照」（tools.Registry.For(root)），
// 否则两个会话会互相改对方的根。registry 为 nil 时退化为构造时注入的那份
// （单会话路径与既有测试的行为不变）。
func (s *Scheduler) ExecuteCallsWith(ctx context.Context, registry *tools.Registry, calls []types.ModelToolCall) ([]ExecutionResult, error) {
	if len(calls) == 0 {
		return nil, nil
	}
	if registry == nil {
		registry = s.registry
	}

	results := make([]ExecutionResult, len(calls))
	// interrupted 为所有尚未结算的调用补齐中断结果：已结算的保留原值，
	// 保证「已成功的调用不会被后来的取消覆盖成失败」。
	interrupted := func(err error) ([]ExecutionResult, error) {
		reason := InterruptReason(ctx)
		for i := range results {
			if results[i].ToolCallID != "" || results[i].Error != nil {
				continue
			}
			results[i] = interruptedResult(calls[i], err, reason)
		}
		return results, err
	}

	// 1. 将 calls 转换为带有元数据的任务切片
	tasks := make([]executionTask, len(calls))
	for i, c := range calls {
		tool, exists := registry.Get(c.Name)
		var meta tools.ToolMetadata
		if exists {
			meta = tool.Metadata()
		}
		readOnly, concurrentSafe := classify(tool, meta, c.Input)
		tasks[i] = executionTask{
			index:          i,
			call:           c,
			tool:           tool,
			meta:           meta,
			readOnly:       readOnly,
			concurrentSafe: concurrentSafe,
		}
	}

	// 2. 拓扑分批：连续只读的划为一组并发，副作用的划为单独一组串行
	var batches [][]executionTask
	var currentBatch []executionTask

	for _, t := range tasks {
		isReadOnly := t.tool != nil && t.readOnly && t.concurrentSafe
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
			return interrupted(ctx.Err())
		default:
		}

		if len(batch) == 1 && (!batch[0].readOnly || !batch[0].concurrentSafe) {
			// 串行副作用执行
			t := batch[0]
			res := s.runSingleTask(ctx, t)
			results[t.index] = res
		} else {
			// 并发只读批次执行
			s.runConcurrentBatch(ctx, batch, results)
		}

		// 批次跑完后再次检查取消：并发批次里的任务可能各自被 ctx 打断，
		// 但 runConcurrentBatch 只是把结果写进 results 就返回 nil。
		// 不在这里把错误抛出去，调用方会把「中断」当成「正常结束」，
		// 进而带着一批 [interrupted] 结果继续下一步请求。
		if ctxErr := ctx.Err(); ctxErr != nil {
			return interrupted(ctxErr)
		}
	}

	return results, nil
}

// InterruptedOutput 是被中断调用写入 ToolResult 的正文。
// 用显式标记而不是空串：模型读到它才知道调用没执行过，避免自行脑补结果。
const InterruptedOutput = "[interrupted by user]"

// InterruptedOutputWithReason 返回带取消来源的中断正文。
//
// reason 来自 context.Cause（如 "mobile-stop"、"session-dropped"）；
// 空串或 context.Canceled 时退回固定文案，不伪造来源。
// 为什么需要：所有取消路径最终都表现为 ctx 被取消，固定写「by user」会让
// 「没打断却被中断」类问题无法从工具结果里直接看出是谁触发的。
func InterruptedOutputWithReason(reason string) string {
	if reason == "" || reason == context.Canceled.Error() {
		return InterruptedOutput
	}
	return "[interrupted: " + reason + "]"
}

// InterruptReason 从 ctx 提取取消来源；无显式标记时返回空串。
//
// 与 executor.go 的落盘口径一致：context.Cause 在无标记取消时返回
// context.Canceled 本身，排除它，不把「context canceled」伪造成来源。
func InterruptReason(ctx context.Context) string {
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(cause, context.Canceled) {
		return ""
	}
	return cause.Error()
}

// interruptedResult 为未执行的调用构造一条可读的中断结果。
func interruptedResult(call types.ModelToolCall, err error, reason string) ExecutionResult {
	return ExecutionResult{
		ToolCallID: call.ID,
		ToolName:   call.Name,
		Output:     InterruptedOutputWithReason(reason),
		Error:      err,
	}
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
				// 并发批次里也可能是半路被打断：与串行路径保持一致，
				// 写入可读的中断标记，而不是一条空 Output 的错误结果。
				results[task.index] = interruptedResult(task.call, ctx.Err(), InterruptReason(ctx))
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
	// 每次调用独立的产物收集器：并发只读批次各写各的，互不干扰。
	sink := tools.NewArtifactSink()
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

	sessionID := tools.SessionFromContext(ctx)
	cwd := tools.WorkspaceFromContext(ctx)

	// 触发 PreToolUse 钩子拦截
	if s.hooks != nil {
		dec, err := s.hooks.Run(ctx, hooks.EventPreToolUse, hooks.HookPayload{
			SessionID: sessionID,
			CWD:       cwd,
			ToolName:  t.call.Name,
			ToolInput: string(t.call.Input),
		})
		if err == nil && dec != nil {
			if dec.Decision == "deny" {
				res.Error = fmt.Errorf("blocked by hook: %s", dec.Reason)
				res.Output = fmt.Sprintf("[Blocked by pre-tool hook: %s]", dec.Reason)
				res.DurationMs = time.Since(start).Milliseconds()
				return res
			}
			if dec.UpdatedInput != nil {
				if b, err := json.Marshal(dec.UpdatedInput); err == nil {
					t.call.Input = json.RawMessage(b)
				}
			}
		}
	}

	output, err := t.tool.Execute(tools.WithArtifactSink(tools.ContextWithCallID(ctx, t.call.ID), sink), t.call.Input)
	res.DurationMs = time.Since(start).Milliseconds()
	res.Output = output
	res.Error = err
	res.Artifacts = sink.Items()

	// 触发 PostToolUse / PostToolUseFailure 钩子
	if s.hooks != nil {
		if err == nil {
			dec, _ := s.hooks.Run(ctx, hooks.EventPostToolUse, hooks.HookPayload{
				SessionID:  sessionID,
				CWD:        cwd,
				ToolName:   t.call.Name,
				ToolInput:  string(t.call.Input),
				ToolOutput: output,
			})
			if dec != nil && dec.AdditionalContext != "" {
				res.Output += "\n" + dec.AdditionalContext
			}
		} else {
			dec, _ := s.hooks.Run(ctx, hooks.EventPostToolUseFailure, hooks.HookPayload{
				SessionID:  sessionID,
				CWD:        cwd,
				ToolName:   t.call.Name,
				ToolInput:  string(t.call.Input),
				ToolOutput: err.Error(),
			})
			if dec != nil && dec.AdditionalContext != "" {
				res.Output += "\n" + dec.AdditionalContext
			}
		}
	}

	// 单条输出上限：上钩子之后统一裁剪。
	//
	// 放在钩子之后而不是工具内部：PostToolUse 需要看到**完整**输出才能做
	// 正确的判断（例如 grep 某个报错是否出现），裁剪是给模型的上下文减负，
	// 不应该影响钩子的语义。
	//
	// 只裁剪 Output（会进历史的正文），Artifacts 与 Error 不动：
	// 前者是附件引用、后者是错误分类，都不占对话上下文。
	res.Output = capToolOutput(res.Output)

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
