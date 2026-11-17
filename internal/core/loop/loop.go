package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	corecontext "zcode-go/internal/core/context"
	"zcode-go/internal/core/machine"
	"zcode-go/internal/core/permission"
	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
	"zcode-go/internal/tools/scheduler"
)

// ModelStepResponse 模型单步推理输出
type ModelStepResponse struct {
	Reasoning string
	Text      string
	ToolCalls []types.ModelToolCall
	// Usage 是本次模型调用的 token 用量；供应商未返回时为空。
	Usage *types.TokenUsage
}

// ModelClient 模型提供商统一接口
type ModelClient interface {
	Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error)
}

// MemoryRetriever 记忆检索器解耦接口
type MemoryRetriever interface {
	Recall(ctx context.Context, query string) (string, []string, error)
}

// MemoryExtractor 记忆异步提取器解耦接口
type MemoryExtractor interface {
	TriggerAsync(history []types.ModelMessage)
}

// ToolEvent 一次工具调用的生命周期事件，供 UI 实时渲染工具卡状态。
// 只在调度器前后各发一次（start / end），不改变执行顺序与并发语义。
type ToolEvent struct {
	Step       int
	CallID     string
	Name       string
	Input      string
	Output     string
	Err        error
	DurationMs int64
}

// TurnLoopOptions 执行循环配置
type TurnLoopOptions struct {
	MaxSteps      int
	BudgetOpts    corecontext.BudgetOptions
	Retriever     MemoryRetriever
	Extractor     MemoryExtractor
	SystemPrompt  string
	WorkspacePath string
	SkillsPrompt  string
	OnStepFinish  func(step int, resp *ModelStepResponse)
	// OnToolStart / OnToolEnd 在工具真正执行前后触发（只读批次会在同一时刻连续触发多条 start）。
	// 回调来自执行协程，订阅方需自行处理线程安全。
	OnToolStart func(ev ToolEvent)
	OnToolEnd   func(ev ToolEvent)
	// Permission 为 nil 时不做权限判定（测试/兼容旧调用路径）。
	// 非 nil 时每个 ToolCall 在执行前都必须拿到 Allow；Ask 交给 PermissionBroker 阻塞审批。
	Permission       permission.Checker
	PermissionBroker permission.Broker
}

// TurnLoop 协调单次用户请求的完整 Agent 自主执行循环。
//
// 锁模型：
//   - turnMu 串行化轮次，避免两个 ExecuteTurn 同时推进状态机；
//   - stateMu 只保护 model/opts 快照，Chat 与工具执行期间不持有，
//     因此流式中切换模型/工作区不会阻塞 UI；
//   - usageMu 只保护用量统计，轮次结束后由 UI 读取。
type TurnLoop struct {
	turnMu    sync.Mutex
	stateMu   sync.RWMutex
	machine   *machine.TurnMachine
	registry  *tools.Registry
	scheduler *scheduler.Scheduler
	model     ModelClient
	opts      TurnLoopOptions
	loopGuard *corecontext.LoopGuard

	usageMu          sync.Mutex
	lastUsage        types.TokenUsage
	lastPromptTokens int
	lastBreakdown    ContextBreakdown
}

// ContextBreakdown 最近一轮输入 token 的分类估算。
// 分类用于 UI 的上下文容量弹层；Total 优先取供应商返回的 prompt tokens。
type ContextBreakdown struct {
	Messages     int
	SystemTools  int
	MCPTools     int
	Skills       int
	SystemPrompt int
	Other        int
	Total        int
}

// Sum 返回各类别之和，作为百分比分母。
func (b ContextBreakdown) Sum() int {
	return b.Messages + b.SystemTools + b.MCPTools + b.Skills + b.SystemPrompt + b.Other
}

// NewTurnLoop 创建 Agent 执行循环 (集成 DAG 调度器、记忆全链路与微压缩)
func NewTurnLoop(reg *tools.Registry, model ModelClient, opts TurnLoopOptions) *TurnLoop {
	opts = normalizeTurnOptions(opts)

	tracker := scheduler.NewSessionFileTracker()
	sched := scheduler.NewScheduler(reg, tracker)

	return &TurnLoop{
		machine:   machine.NewTurnMachine(),
		registry:  reg,
		scheduler: sched,
		model:     model,
		opts:      opts,
		loopGuard: corecontext.NewLoopGuard(3),
	}
}

func normalizeTurnOptions(opts TurnLoopOptions) TurnLoopOptions {
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = 15
	}
	if opts.BudgetOpts.MaxTokens <= 0 {
		opts.BudgetOpts = corecontext.DefaultBudgetOptions()
	}
	if opts.WorkspacePath == "" {
		opts.WorkspacePath = "."
	}
	return opts
}

// Machine 获取底层状态机
func (l *TurnLoop) Machine() *machine.TurnMachine {
	return l.machine
}

// Scheduler 获取底层 DAG 调度器
func (l *TurnLoop) Scheduler() *scheduler.Scheduler {
	return l.scheduler
}

// SetWorkspace 切换系统提示词里的工作目录（绝对路径）。
// 工具根目录由 Runtime 同步重绑，二者必须一起变更，否则模型看到的目录与实际写入位置不一致。
func (l *TurnLoop) SetWorkspace(path string) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.opts.WorkspacePath = path
}

// SetMemory 热替换记忆召回与提炼器（切换项目后要换成新项目的记忆库）。
func (l *TurnLoop) SetMemory(retriever MemoryRetriever, extractor MemoryExtractor) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.opts.Retriever = retriever
	l.opts.Extractor = extractor
}

// SetOptions 动态更新循环配置 (如技能更新或工作目录变更)。
// 未显式给出的 MaxSteps/Budget 沿用旧值，避免部分更新把预算清零。
func (l *TurnLoop) SetOptions(opts TurnLoopOptions) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = l.opts.MaxSteps
	}
	if opts.BudgetOpts.MaxTokens <= 0 {
		opts.BudgetOpts = l.opts.BudgetOpts
	}
	l.opts = opts
}

// UpdateOptions 在保持其它字段不变的前提下增量更新配置，供 Runtime 热更新预算与步数。
func (l *TurnLoop) UpdateOptions(fn func(*TurnLoopOptions)) {
	if fn == nil {
		return
	}
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	fn(&l.opts)
}

// SetSkillsPrompt 单独更新系统提示词里的技能清单。
// 插件安装/启停后需要立刻刷新，避免用 SetOptions 整包覆盖丢掉其它配置。
func (l *TurnLoop) SetSkillsPrompt(prompt string) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.opts.SkillsPrompt = prompt
}

// SetModel 动态热插拔大模型推理客户端。
// 不持有 turnMu：流式中调用会立即返回，新模型从下一步请求开始生效。
func (l *TurnLoop) SetModel(m ModelClient) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.model = m
}

// GetModel 获取当前配置的模型客户端
func (l *TurnLoop) GetModel() ModelClient {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.model
}

// LastTurnUsage 返回最近一轮累计 token 用量。
func (l *TurnLoop) LastTurnUsage() types.TokenUsage {
	l.usageMu.Lock()
	defer l.usageMu.Unlock()
	return l.lastUsage
}

// LastPromptTokens 返回最近一轮最后一个模型步骤的输入 token 数，
// 用作上下文占用估算；没有用量数据时返回 0。
func (l *TurnLoop) LastPromptTokens() int {
	l.usageMu.Lock()
	defer l.usageMu.Unlock()
	return l.lastPromptTokens
}

// LastContextBreakdown 返回最近一轮输入的分类占用。
func (l *TurnLoop) LastContextBreakdown() ContextBreakdown {
	l.usageMu.Lock()
	defer l.usageMu.Unlock()
	return l.lastBreakdown
}

func (l *TurnLoop) resetUsage() {
	l.usageMu.Lock()
	l.lastUsage = types.TokenUsage{}
	l.lastPromptTokens = 0
	l.lastBreakdown = ContextBreakdown{}
	l.usageMu.Unlock()
}

func (l *TurnLoop) setBreakdown(b ContextBreakdown) {
	l.usageMu.Lock()
	l.lastBreakdown = b
	l.usageMu.Unlock()
}

func (l *TurnLoop) recordUsage(u *types.TokenUsage) {
	if u == nil {
		return
	}
	normalized := u.Normalize()
	l.usageMu.Lock()
	l.lastUsage.Add(normalized)
	if normalized.PromptTokens > 0 {
		l.lastPromptTokens = normalized.PromptTokens
	}
	l.usageMu.Unlock()
}

// ExecuteTurn 启动并完成一轮完整的自主执行循环（纯文本入口，保持既有调用方兼容）。
func (l *TurnLoop) ExecuteTurn(ctx context.Context, userPrompt string, history []types.ModelMessage) ([]types.ModelMessage, error) {
	return l.ExecuteTurnWithContent(ctx, types.NewTextContent(userPrompt), history)
}

// ExecuteTurnWithContent 与 ExecuteTurn 相同，但用户输入可以携带内容块（图片/文件）。
func (l *TurnLoop) ExecuteTurnWithContent(ctx context.Context, userContent types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	l.turnMu.Lock()
	defer l.turnMu.Unlock()

	// 修复：上一轮在模型错误 / ctx 取消 / LoopGuard 熔断后停在 PhaseError，
	// 而 PhaseError 只允许回到 Idle；UI 的 submitContent 不会主动 Reset，
	// 用户直接发下一条消息会在第一步 Transition 失败，表现为「一次错误后整个会话再也发不出去」。
	// 状态机由 TurnLoop 独占，轮次入口统一自愈，不依赖调用方记得复位。
	if phase := l.machine.Phase(); phase == machine.PhaseError || phase == machine.PhaseCompleting {
		l.machine.Reset()
	}

	l.resetUsage()
	opts := l.optionsSnapshot()

	// 1. 状态机推进：Idle -> ProcessingInput
	if err := l.machine.Transition(machine.PhaseProcessingInput); err != nil {
		return history, err
	}

	userPrompt := userContent.PlainText()

	// 2. 记忆两阶段检索 (Pre-turn Memory Recall)
	var recalledBlock string
	if opts.Retriever != nil {
		recalled, _, _ := opts.Retriever.Recall(ctx, userPrompt)
		recalledBlock = recalled
	}

	// 3. 系统提示词自动装配与动态记忆挂载 (当显式配置 SystemPrompt、技能或检索到记忆时注入)
	hasSystem := len(history) > 0 && history[0].Role == types.RoleSystem
	if !hasSystem && (opts.SystemPrompt != "" || recalledBlock != "" || opts.SkillsPrompt != "") {
		sysMsg := corecontext.AssembleSystemPromptWithSkills(
			opts.SystemPrompt,
			opts.WorkspacePath,
			recalledBlock,
			opts.SkillsPrompt,
		)
		history = append([]types.ModelMessage{sysMsg}, history...)
	} else if hasSystem && recalledBlock != "" {
		existingSys := history[0].Content.Text
		if !strings.Contains(existingSys, recalledBlock) {
			history[0].Content.Text = existingSys + "\n\n" + recalledBlock
		}
	}

	// 4. 幂等追加用户消息 (防止外部重复追加；按内容比较以支持附件块)
	needAppend := true
	if len(history) > 0 {
		last := history[len(history)-1]
		if last.Role == types.RoleUser && types.EqualContent(last.Content, userContent) {
			needAppend = false
		}
	}
	if needAppend {
		history = append(history, types.ModelMessage{
			Role:    types.RoleUser,
			Content: userContent,
		})
	}

	stepCount := 0
	toolDefs := l.registry.List()

	for {
		select {
		case <-ctx.Done():
			_ = l.machine.Transition(machine.PhaseError)
			return history, ctx.Err()
		default:
		}

		stepCount++
		if stepCount > opts.MaxSteps {
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("exceeded maximum turn steps (%d), possible loop", opts.MaxSteps)
		}

		// 触发 Microcompact 微压缩与全局 Token 预算熔断裁剪
		history, _ = corecontext.EnforceBudget(history, opts.BudgetOpts)

		// 状态机：进入 AwaitingModelResponse
		if err := l.machine.Transition(machine.PhaseAwaitingModelResponse); err != nil {
			return history, err
		}

		// 每个步骤重新读取 model：流式中切换模型从下一步生效，且读取不阻塞 setter。
		client := l.GetModel()
		if client == nil {
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("no model client configured")
		}

		// 调用模型发起流式推理
		resp, err := client.Chat(ctx, history, toolDefs)
		if err != nil {
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("model chat failed: %w", err)
		}
		l.recordUsage(resp.Usage)
		l.setBreakdown(computeContextBreakdown(history, toolDefs, opts, resp.Usage))

		// 检查死循环熔断保护 (防止模型对同一工具执行相同参数反复重试)
		if len(resp.ToolCalls) > 0 {
			if tripped, reason := l.loopGuard.RecordAndCheck(resp.ToolCalls); tripped {
				_ = l.machine.Transition(machine.PhaseError)
				return history, fmt.Errorf("%s", reason)
			}
		} else {
			l.loopGuard.Reset()
		}

		// 状态机：进入 Streaming
		if err := l.machine.Transition(machine.PhaseStreaming); err != nil {
			return history, err
		}

		if opts.OnStepFinish != nil {
			opts.OnStepFinish(stepCount, resp)
		}

		// 没有工具调用 -> 轮次终结
		if len(resp.ToolCalls) == 0 {
			assistantMsg := types.ModelMessage{
				Role: types.RoleAssistant,
				Content: types.ModelMessageContent{
					IsText: true,
					Text:   resp.Text,
				},
			}
			history = append(history, assistantMsg)

			if err := l.machine.Transition(machine.PhaseCompleting); err != nil {
				return history, err
			}
			_ = l.machine.Transition(machine.PhaseIdle)

			// 触发异步记忆提炼沉淀 (Post-turn Memory Distillation)
			if opts.Extractor != nil {
				opts.Extractor.TriggerAsync(history)
			}

			return history, nil
		}

		// 有工具调用 -> 组装 Assistant ToolCalls 消息先进入历史
		assistantMsg := types.ModelMessage{
			Role: types.RoleAssistant,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   resp.Text,
			},
			ToolCalls: resp.ToolCalls,
		}
		history = append(history, assistantMsg)

		// 状态机：调度与执行工具
		if err := l.machine.Transition(machine.PhaseSchedulingTools); err != nil {
			return history, err
		}

		// 权限预检：Allow 才执行；Ask 阻塞等待用户；Deny / 无审批器直接生成拒绝结果。
		// 这一步可能把状态机推进到 AwaitingPermission，因此后面的 ExecutingTools 对两条路径都合法。
		decisions, permErr := l.checkPermissions(ctx, opts, resp.ToolCalls)
		if permErr != nil {
			results := interruptedResults(resp.ToolCalls, permErr)
			l.appendToolBatch(&history, opts, stepCount, resp.ToolCalls, results)
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("permission check failed: %w", permErr)
		}
		if err := l.machine.Transition(machine.PhaseExecutingTools); err != nil {
			return history, err
		}

		// 广播 start：UI 在模型思考结束时就画出工具卡（包含被权限拒绝的调用，让用户看到原因）。
		if opts.OnToolStart != nil {
			for _, c := range resp.ToolCalls {
				opts.OnToolStart(ToolEvent{
					Step:   stepCount,
					CallID: c.ID,
					Name:   c.Name,
					Input:  string(c.Input),
				})
			}
		}

		// 只把 Allow 的调用交给调度器；被拒绝的调用直接生成失败结果，
		// 保持 ToolCall/ToolResult 的顺序与数量闭合（铁律 2）。
		allowedCalls := make([]types.ModelToolCall, 0, len(resp.ToolCalls))
		allowedIndex := make([]int, 0, len(resp.ToolCalls))
		results := make([]scheduler.ExecutionResult, len(resp.ToolCalls))
		for i, c := range resp.ToolCalls {
			if decisions[i].Kind == permission.Allow {
				allowedCalls = append(allowedCalls, c)
				allowedIndex = append(allowedIndex, i)
				continue
			}
			reason := decisions[i].Reason
			if reason == "" {
				reason = "permission denied"
			}
			results[i] = scheduler.ExecutionResult{
				ToolCallID: c.ID,
				ToolName:   c.Name,
				Output:     reason,
				Error:      fmt.Errorf("permission denied: %s", reason),
			}
		}

		// 使用 DAG 并发调度器执行已授权的工具调用批次（只读并发，写串行，前置读校验）。
		execResults, schedErr := l.scheduler.ExecuteCalls(ctx, allowedCalls)
		if schedErr != nil {
			execResults = fillInterruptedResults(allowedCalls, execResults, schedErr)
		}
		for j, res := range execResults {
			results[allowedIndex[j]] = res
		}
		l.appendToolBatch(&history, opts, stepCount, resp.ToolCalls, results)
		if schedErr != nil {
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("tool scheduler execution failed: %w", schedErr)
		}

		// 状态机流转到聚合结果，随后进入下一轮输入处理
		if err := l.machine.Transition(machine.PhaseAggregatingResults); err != nil {
			return history, err
		}
		if err := l.machine.Transition(machine.PhaseProcessingInput); err != nil {
			return history, err
		}
	}
}

// optionsSnapshot 在一次轮次开始时复制配置，避免执行中途被 setter 改写。
func (l *TurnLoop) optionsSnapshot() TurnLoopOptions {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.opts
}

// checkPermissions 按模型返回顺序做权限预检；Ask 会阻塞到用户决策或 ctx 取消。
// 任一调用被拒绝不会中断整批：拒绝结果与授权调用一起按原顺序回填，模型能继续处理。
func (l *TurnLoop) checkPermissions(ctx context.Context, opts TurnLoopOptions, calls []types.ModelToolCall) ([]permission.Decision, error) {
	decisions := make([]permission.Decision, len(calls))
	for i := range decisions {
		decisions[i] = permission.Decision{Kind: permission.Allow}
	}
	if opts.Permission == nil {
		return decisions, nil
	}

	asked := false
	for i, c := range calls {
		var meta tools.ToolMetadata
		if tool, ok := l.registry.Get(c.Name); ok {
			meta = tool.Metadata()
		}
		req := permission.Request{ToolName: c.Name, Input: c.Input, Meta: meta}
		d, err := opts.Permission.Check(ctx, req)
		if err != nil {
			return decisions, err
		}
		if d.Kind == permission.Ask {
			if !asked {
				if err := l.machine.Transition(machine.PhaseAwaitingPermission); err != nil {
					return decisions, err
				}
				asked = true
			}
			if opts.PermissionBroker == nil {
				// 无头/未接线场景不能静默放行，统一降级为拒绝。
				d = permission.Decision{Kind: permission.Deny, Reason: "no interactive approver available"}
			} else {
				d, err = opts.PermissionBroker.AskPermission(ctx, req)
				if err != nil {
					return decisions, err
				}
				if d.Kind == permission.Ask {
					d = permission.Decision{Kind: permission.Deny, Reason: "approver returned no decision"}
				}
				opts.Permission.Remember(req, d)
			}
		}
		decisions[i] = d
	}
	return decisions, nil
}

// appendToolBatch 按 ToolCall 顺序广播 OnToolEnd 并写入 ToolResult，保证数量与顺序闭合。
func (l *TurnLoop) appendToolBatch(history *[]types.ModelMessage, opts TurnLoopOptions, step int, calls []types.ModelToolCall, results []scheduler.ExecutionResult) {
	for i, c := range calls {
		res := results[i]
		if res.ToolCallID == "" {
			res.ToolCallID = c.ID
		}
		if res.ToolName == "" {
			res.ToolName = c.Name
		}
		if res.Output == "" && res.Error != nil {
			res.Output = res.Error.Error()
		}
		if opts.OnToolEnd != nil {
			opts.OnToolEnd(ToolEvent{
				Step:       step,
				CallID:     res.ToolCallID,
				Name:       res.ToolName,
				Output:     res.Output,
				Err:        res.Error,
				DurationMs: res.DurationMs,
			})
		}
		*history = append(*history, types.ModelMessage{
			Role:       types.RoleTool,
			ToolCallID: res.ToolCallID,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   res.Output,
			},
		})
	}
}

// interruptedResults 为整批调用生成统一的失败结果（权限检查被取消等）。
func interruptedResults(calls []types.ModelToolCall, err error) []scheduler.ExecutionResult {
	results := make([]scheduler.ExecutionResult, len(calls))
	for i, c := range calls {
		results[i] = scheduler.ExecutionResult{
			ToolCallID: c.ID,
			ToolName:   c.Name,
			Output:     err.Error(),
			Error:      err,
		}
	}
	return results
}

// fillInterruptedResults 补齐调度器提前返回时缺失的结果，避免出现悬空 ToolCall。
func fillInterruptedResults(calls []types.ModelToolCall, results []scheduler.ExecutionResult, err error) []scheduler.ExecutionResult {
	if len(results) != len(calls) {
		results = make([]scheduler.ExecutionResult, len(calls))
	}
	for i := range results {
		if results[i].ToolCallID == "" {
			results[i] = scheduler.ExecutionResult{
				ToolCallID: calls[i].ID,
				ToolName:   calls[i].Name,
				Output:     err.Error(),
				Error:      err,
			}
		}
	}
	return results
}

// computeContextBreakdown 估算一次请求的输入分类。
// 消息与系统提示词按实际历史切分；工具按名称区分内置与 MCP；差值归入「其他」。
func computeContextBreakdown(history []types.ModelMessage, toolDefs []tools.ToolMetadata, opts TurnLoopOptions, usage *types.TokenUsage) ContextBreakdown {
	var b ContextBreakdown

	for _, m := range history {
		if m.Role == types.RoleSystem {
			continue
		}
		b.Messages += corecontext.EstimateTokens([]types.ModelMessage{m})
	}

	if len(history) > 0 && history[0].Role == types.RoleSystem {
		sysTokens := corecontext.EstimateStringTokens(history[0].Content.Text)
		skillTokens := corecontext.EstimateStringTokens(opts.SkillsPrompt)
		if skillTokens > sysTokens {
			skillTokens = sysTokens
		}
		b.Skills = skillTokens
		b.SystemPrompt = sysTokens - skillTokens
	} else {
		b.SystemPrompt = corecontext.EstimateStringTokens(opts.SystemPrompt)
		b.Skills = corecontext.EstimateStringTokens(opts.SkillsPrompt)
	}

	for _, t := range toolDefs {
		raw, _ := json.Marshal(t.Parameters)
		tokens := corecontext.EstimateStringTokens(t.Name + t.Description + string(raw))
		if strings.Contains(t.Name, "__") {
			b.MCPTools += tokens
		} else {
			b.SystemTools += tokens
		}
	}

	estimated := b.Messages + b.SystemPrompt + b.Skills + b.SystemTools + b.MCPTools
	if usage != nil && usage.PromptTokens > 0 {
		b.Total = usage.PromptTokens
		if b.Total > estimated {
			b.Other = b.Total - estimated
		}
	} else {
		b.Total = estimated
	}
	return b
}

// RawJSON 辅助构建 JSON 参数
func RawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
