package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	corecontext "zcode-go/internal/core/context"
	"zcode-go/internal/core/hooks"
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

// ErrInterrupted 表示本轮是被用户主动停止的（ctx 取消），而不是模型或工具失败。
//
// 单独区分的原因（parity spec P1-4）：取消时已经产生的部分历史仍然有效，
// 调用方需要落盘并在末尾补一条中断标记；把它当成普通失败会丢掉半轮输出，
// 也会让 UI 显示「执行失败」而不是「已停止」。
var ErrInterrupted = errors.New("turn interrupted by user")

// interruptErr 把 ctx 取消包装成 ErrInterrupted；非取消错误保持原样。
//
// 同时用两个 %w 保留 context.Canceled：调用方既可以用 ErrInterrupted 判断
// 「是用户停止」并落盘，也可以继续用 errors.Is(err, context.Canceled) 判断取消来源，
// 不会因为新增标记而破坏既有判断。
func interruptErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	return err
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
	// ErrorClassifier 把执行错误翻译成可展示的分类（标题/详情/可重试），
	// 随 turn.finished 事件广播给所有订阅者。core 层不依赖 model 错误类型，
	// 由上层注入（agent/session.ClassifyTurnError）；未注入时只带原始 ErrMessage。
	ErrorClassifier func(error) (title, detail string, retryable bool)
	// Hooks 工具生命周期事件执行器（PreToolUse / PostToolUse 等）
	Hooks *hooks.Runner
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

	// providerID / modelID 是当前模型身份，用于统计的模型归属。
	// 与 model 同属 stateMu：每一步读取时取同一份快照，保证「流式中切模型从下一步生效」
	// 时，用量也归到下一步实际生效的模型。
	providerID string
	modelID    string

	usageMu          sync.Mutex
	lastUsage        types.TokenUsage
	lastPromptTokens int
	lastBreakdown    ContextBreakdown
	// turnStartedAt 是本轮开始时刻；turnSteps / turnTools 是本轮明细，
	// 轮次结束后由 LastTurnDetail() 取走并落盘（见 internal/session.RecordTurnUsage）。
	turnStartedAt time.Time
	turnSteps     []types.StepUsage
	turnTools     []types.ToolCallStat
	turnID        string

	steerMu   sync.Mutex
	steerMsgs []types.ModelMessageContent
}

// ContextBreakdown 是 types.ContextBreakdown 的别名：分类占用的唯一事实来源
// 在 types 包（它要随会话 JSON 落盘），这里保留旧名以便既有调用方与测试无需改动。
type ContextBreakdown = types.ContextBreakdown

// NewTurnLoop 创建 Agent 执行循环 (集成 DAG 调度器、记忆全链路与微压缩)
func NewTurnLoop(reg *tools.Registry, model ModelClient, opts TurnLoopOptions) *TurnLoop {
	opts = normalizeTurnOptions(opts)

	tracker := scheduler.NewSessionFileTracker()
	sched := scheduler.NewScheduler(reg, tracker)
	if opts.Hooks != nil {
		sched.SetHooks(opts.Hooks)
	}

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

// ResetMachine 把状态机复位到 Idle。
//
// 供 adapter 在切换会话后显式调用：上一轮可能停在 Error/Completing，
// 而 PhaseError 只允许回到 Idle。轮次入口（ExecuteTurnWithContent）已做同样
// 的自愈，但切换会话时需要立即复位，不能等到下一次提交。
// 执行中调用无效——由调用方用「当前是否在跑」判断，这里不加锁兜底，
// 避免和 turnMu 形成难以推理的嵌套。
func (l *TurnLoop) ResetMachine() {
	l.machine.Reset()
}

// Scheduler 获取底层 DAG 调度器
func (l *TurnLoop) Scheduler() *scheduler.Scheduler {
	return l.scheduler
}

// SystemPrompt 返回当前系统提示词（含用户级默认指令）。
// 供设置页保存后的热更新诊断与测试读取，不参与执行路径。
func (l *TurnLoop) SystemPrompt() string {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.opts.SystemPrompt
}

// SetWorkspace 切换系统提示词里的工作目录（绝对路径）。
// 工具根目录由 Runtime 同步重绑，二者必须一起变更，否则模型看到的目录与实际写入位置不一致。
func (l *TurnLoop) SetWorkspace(path string) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.opts.WorkspacePath = path
}

// HasMemory 报告当前是否接入了记忆召回（诊断/热更新验证用）。
func (l *TurnLoop) HasMemory() bool {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.opts.Retriever != nil
}

// ModelIdentity 返回当前模型身份（诊断/热切换验证用）。
func (l *TurnLoop) ModelIdentity() (string, string) {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.providerID, l.modelID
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
	if l.opts.Hooks != nil {
		l.scheduler.SetHooks(l.opts.Hooks)
	}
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

// SetModelInfo 设置当前模型身份（供应商 + 模型 ID），只用于使用统计的模型归属。
// ModelClient 接口不携带身份，因此必须与 SetModel 成对调用；
// 身份不参与网络请求，也不影响任何执行语义。
func (l *TurnLoop) SetModelInfo(providerID, modelID string) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.providerID = providerID
	l.modelID = modelID
}

// modelSnapshot 一次模型步骤开始时取「客户端 + 身份」的同一份快照，
// 避免逐步读取时身份与客户端来自不同版本。
func (l *TurnLoop) modelSnapshot() (ModelClient, string, string) {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.model, l.providerID, l.modelID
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
	// 新轮次开始：清空明细并记录起点，供轮次结束后组装 TurnUsageRecord。
	l.turnStartedAt = time.Now()
	l.turnSteps = nil
	l.turnTools = nil
	l.turnID = fmt.Sprintf("turn_%d", l.turnStartedAt.UnixNano())
	l.usageMu.Unlock()
}

// turnIDSnapshot 读取本轮 ID。turnID 由 resetUsage 生成（受 usageMu 保护），
// 轮次入口需要它来给事件盖章，因此提供一个只读访问器而不是放宽锁。
func (l *TurnLoop) turnIDSnapshot() string {
	l.usageMu.Lock()
	defer l.usageMu.Unlock()
	return l.turnID
}

// emitTurnFinished 发轮次终态事件。
//
// 用 LastTurnDetail 而不是 LastTurnUsage：adapter 需要完整的一轮事实
// （步数、工具调用、是否含估算值），重连后的快照与本地渲染用的是同一份。
// 该调用会读 usageMu，因此必须在 turnMu 内、且不与其它 usageMu 段嵌套。
func (l *TurnLoop) emitTurnFinished(ctx context.Context, turnID string, status types.TurnUsageStatus, turnErr error) {
	rec := l.LastTurnDetail(status)
	payload := types.TurnFinishedPayload{
		Status:    string(status),
		Usage:     rec.Totals(),
		Breakdown: l.LastContextBreakdown(),
	}
	if turnErr != nil {
		payload.ErrMessage = turnErr.Error()
		// 分类信息随事件走：远端 adapter（Bot/手机）没有错误对象，
		// 不能要求它们各自再实现一套文案分类（§10.1 A 表 #3）。
		if classify := l.optionsSnapshot().ErrorClassifier; classify != nil {
			payload.ErrTitle, payload.ErrDetail, payload.Retryable = classify(turnErr)
		}
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, payload)
}

// recordStep 记录一次模型步骤的用量与归属。
//
// 供应商未返回 usage 时按历史估算补齐并标记 Estimated：统计页据此区分
// 「真实账单数据」与「估算值」，不允许两者混为一档而不标注。
func (l *TurnLoop) recordStep(start time.Time, dur time.Duration, providerID, modelID string, resp *ModelStepResponse, history []types.ModelMessage) {
	if resp == nil {
		return
	}
	step := types.StepUsage{
		StartedAt:     start,
		DurationMs:    dur.Milliseconds(),
		ProviderID:    providerID,
		ModelID:       modelID,
		ToolCallCount: len(resp.ToolCalls),
	}
	if usage := resp.Usage; usage != nil && !usage.IsZero() {
		n := usage.Normalize()
		step.InputTokens = n.PromptTokens
		step.OutputTokens = n.CompletionTokens
		step.CachedTokens = n.CachedTokens
		step.TotalTokens = n.TotalTokens
	} else {
		// 无真实 usage：用字符启发式估算，并显式标记。
		estimated := corecontext.EstimateTokens(history)
		step.InputTokens = estimated
		step.TotalTokens = estimated
		step.Estimated = true
	}

	l.usageMu.Lock()
	l.turnSteps = append(l.turnSteps, step)
	l.usageMu.Unlock()
}

// recordToolResult 记录一次工具结算。
func (l *TurnLoop) recordToolResult(name string, failed bool, durationMs int64) {
	l.usageMu.Lock()
	l.turnTools = append(l.turnTools, types.ToolCallStat{
		Name:       name,
		Failed:     failed,
		DurationMs: durationMs,
	})
	l.usageMu.Unlock()
}

// LastTurnDetail 返回最近一轮的完整用量明细，供调用方落盘。
// status 由调用方按执行结果给出（completed / error / cancelled）。
func (l *TurnLoop) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	l.usageMu.Lock()
	defer l.usageMu.Unlock()

	rec := types.TurnUsageRecord{
		TurnID:      l.turnID,
		StartedAt:   l.turnStartedAt,
		CompletedAt: time.Now(),
		Status:      status,
		Steps:       append([]types.StepUsage(nil), l.turnSteps...),
		Tools:       append([]types.ToolCallStat(nil), l.turnTools...),
	}
	rec.DurationMs = rec.CompletedAt.Sub(rec.StartedAt).Milliseconds()

	for _, step := range rec.Steps {
		rec.InputTokens += step.InputTokens
		rec.OutputTokens += step.OutputTokens
		rec.CachedTokens += step.CachedTokens
		rec.TotalTokens += step.TotalTokens
		rec.Estimated = rec.Estimated || step.Estimated
	}
	for _, tool := range rec.Tools {
		rec.ToolCalls++
		if tool.Failed {
			rec.ToolErrors++
		}
	}
	rec.TotalTokens = rec.Totals().TotalTokens
	return rec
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
//
// 返回值用命名参数，是为了让 defer 里的 turn.finished 能读到最终错误：
// 轮次有十几处 return，逐处写终态事件必然会漏，且漏掉的那条正好是异常路径。
func (l *TurnLoop) ExecuteTurnWithContent(ctx context.Context, userContent types.ModelMessageContent, history []types.ModelMessage) (out []types.ModelMessage, err error) {
	l.turnMu.Lock()
	defer l.turnMu.Unlock()

	// 修复：上一轮在模型错误 / ctx 取消 / LoopGuard 熔断后停在 PhaseError，
	// 而 PhaseError 只允许回到 Idle；UI 的 submitContent 不会主动 Reset，
	// 用户直接发下一条消息会在第一步 Transition 失败，表现为「一次错误后整个会话再也发不出去」。
	// 状态机由 TurnLoop 独占，轮次入口统一自愈，不依赖调用方记得复位。
	if phase := l.machine.Phase(); phase == machine.PhaseError || phase == machine.PhaseCompleting {
		l.machine.Reset()
	}

	l.steerMu.Lock()
	l.steerMsgs = nil
	l.steerMu.Unlock()

	l.resetUsage()
	opts := l.optionsSnapshot()
	turnStart := time.Now()

	// 轮次身份在 resetUsage 里刚生成；事件需要它来给 Seq 分轮。
	// 只有轮次生命周期事件带 TurnID，正文增量不带（它属于当前轮）。
	turnID := l.turnIDSnapshot()
	defer func() {
		status := types.TurnUsageCompleted
		if err != nil {
			status = types.TurnUsageError
			if errors.Is(err, context.Canceled) {
				status = types.TurnUsageCancelled
			}
		}
		l.emitTurnFinished(ctx, turnID, status, err)
	}()
	// 一轮只发一次 started。模型身份用于 adapter 渲染模型胶囊。
	_, providerID, modelID := l.modelSnapshot()
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{
		ModelID:    modelID,
		ProviderID: providerID,
	})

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
	// 本轮工具快照：文件/检索/命令工具的根绑定在实例上，并行会话必须各自一份
	// （kernel-ui-decoupling-spec.md §5 方案 A）。工作区相同与否都取快照——
	// 判定「是否同工作区」会让两条路径的语义分叉，而拷贝 20 余项可以忽略。
	turnRegistry := l.registry.For(opts.WorkspacePath)
	toolDefs := turnRegistry.List()

	for {
		select {
		case <-ctx.Done():
			_ = l.machine.Transition(machine.PhaseError)
			// 已产生的历史仍然有效，返回给调用方落盘；错误标记为「用户中断」。
			return history, interruptErr(ctx.Err())
		default:
		}

		// 检查并消费当前步积累的 Steer 引导消息
		l.steerMu.Lock()
		if len(l.steerMsgs) > 0 {
			for _, sMsg := range l.steerMsgs {
				history = append(history, types.ModelMessage{
					Role:    types.RoleUser,
					Content: sMsg,
				})
			}
			l.steerMsgs = nil
		}
		l.steerMu.Unlock()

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
		client, providerID, modelID := l.modelSnapshot()
		if client == nil {
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("no model client configured")
		}

		// 调用模型发起流式推理
		stepStart := time.Now()
		// 正文归属由 ctx 里的 TurnSink 决定，不再打父轮标记：
		// adapter 装了 sink 才能收到增量，召回选择器/记忆提炼器/定时任务的 ctx
		// 都没有 sink，它们的输出因此天然静默。
		// 子代理的 ctx 从本 ctx 派生，但 emitText 先判 agent scope，所以不会被误判成父轮。
		resp, err := client.Chat(ctx, history, toolDefs)
		stepDuration := time.Since(stepStart)
		if err != nil {
			_ = l.machine.Transition(machine.PhaseError)
				// 流式中异常停止或被用户中断：已收到的文本与工具调用仍追加至历史，
				// 避免丢弃半轮输出导致退出后历史丢失。
				if resp != nil && (resp.Text != "" || resp.Reasoning != "" || len(resp.ToolCalls) > 0) {
					assistantMsg := types.ModelMessage{
						Role:       types.RoleAssistant,
						Content:    types.NewTextContent(resp.Text),
						ToolCalls:  resp.ToolCalls,
						Reasoning:  resp.Reasoning,
						DurationMs: time.Since(turnStart).Milliseconds(),
					}
					history = append(history, assistantMsg)
				}
				return history, fmt.Errorf("model chat failed: %w", interruptErr(err))
			}
			l.recordUsage(resp.Usage)
			l.setBreakdown(computeContextBreakdown(history, toolDefs, opts, resp.Usage))
			l.recordStep(stepStart, stepDuration, providerID, modelID, resp, history)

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
					Reasoning:  resp.Reasoning,
					DurationMs: time.Since(turnStart).Milliseconds(),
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
				ToolCalls:  resp.ToolCalls,
				Reasoning:  resp.Reasoning,
				DurationMs: stepDuration.Milliseconds(),
			}
			history = append(history, assistantMsg)

		// 状态机：调度与执行工具
		if err := l.machine.Transition(machine.PhaseSchedulingTools); err != nil {
			return history, err
		}

		// 权限预检：Allow 才执行；Ask 阻塞等待用户；Deny / 无审批器直接生成拒绝结果。
		// 这一步可能把状态机推进到 AwaitingPermission，因此后面的 ExecutingTools 对两条路径都合法。
		decisions, permErr := l.checkPermissions(ctx, turnRegistry, opts, resp.ToolCalls)
		if permErr != nil {
			results := interruptedResults(resp.ToolCalls, permErr)
			l.appendToolBatch(ctx, turnID, &history, opts, stepCount, resp.ToolCalls, results)
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("permission check failed: %w", interruptErr(permErr))
		}
		if err := l.machine.Transition(machine.PhaseExecutingTools); err != nil {
			return history, err
		}

		// 广播 start：UI 在模型思考结束时就画出工具卡（包含被权限拒绝的调用，让用户看到原因）。
		//
		// 两条通道并存，不是过渡期妥协：
		//   - OnToolStart 回调属于「本 TurnLoop 实例的宿主」（子代理的 child loop 用它
		//     把进度镜像到子代理卡）；
		//   - TurnEvent 属于「这条流的目的地」，按 ctx 里的 sink 路由，因此多会话
		//     并行时不会串台（UI 用 SessionID 区分）。
		// 子代理的 child loop 没有 sink，所以不会重复上报到父会话。
		for _, c := range resp.ToolCalls {
			if opts.OnToolStart != nil {
				opts.OnToolStart(ToolEvent{
					Step:   stepCount,
					CallID: c.ID,
					Name:   c.Name,
					Input:  string(c.Input),
				})
			}
			types.EmitTurnEventFor(ctx, turnID, types.EventToolStart, types.ToolStartPayload{
				Step:   stepCount,
				CallID: c.ID,
				Name:   c.Name,
				Input:  string(c.Input),
			})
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
		//
		// 中断闭合（parity spec P1-4）：调度器现在保证任何中断路径上每个调用都有结果；
		// 这里额外兜底一次，确保「ToolCall 数量 == ToolResult 数量」这条铁律
		// 不会因为任何新的提前返回路径被打破。
		execResults, schedErr := l.scheduler.ExecuteCallsWith(ctx, turnRegistry, allowedCalls)
		if len(execResults) != len(allowedCalls) {
			execResults = fillInterruptedResults(allowedCalls, execResults, schedErr)
		}
		for j, res := range execResults {
			results[allowedIndex[j]] = res
		}
		// 先写 ToolResult 再返回错误：中断/失败也要让历史保持闭合，
		// 否则下一条用户消息会带着悬空 ToolCall 发给模型。
		l.appendToolBatch(ctx, turnID, &history, opts, stepCount, resp.ToolCalls, results)
		if schedErr != nil {
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("tool scheduler execution failed: %w", interruptErr(schedErr))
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

// Steer 向正在执行中的轮次注入实时引导（用户消息）。
// 若当前非运行阶段返回错误；若正在运行则加入 steer 队列，在下一步开始前追加到会话历史。
func (l *TurnLoop) Steer(content types.ModelMessageContent) error {
	l.stateMu.RLock()
	phase := l.machine.Phase()
	l.stateMu.RUnlock()

	if phase == machine.PhaseIdle || phase == machine.PhaseError || phase == machine.PhaseCompleting {
		return errors.New("cannot steer: turn loop is not running")
	}

	l.steerMu.Lock()
	l.steerMsgs = append(l.steerMsgs, content)
	l.steerMu.Unlock()
	return nil
}

// checkPermissions 按模型返回顺序做权限预检；Ask 会阻塞到用户决策或 ctx 取消。
// 任一调用被拒绝不会中断整批：拒绝结果与授权调用一起按原顺序回填，模型能继续处理。
func (l *TurnLoop) checkPermissions(ctx context.Context, registry *tools.Registry, opts TurnLoopOptions, calls []types.ModelToolCall) ([]permission.Decision, error) {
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
		if tool, ok := registry.Get(c.Name); ok {
			meta = tool.Metadata()
		}
		// SessionID 来自执行 ctx（由 seat 注入）：会话级授权必须按会话隔离，
		// 否则并行的两个会话会互相放行对方的「始终允许」与本会话授权。
		req := permission.Request{
			ToolName:  c.Name,
			Input:     c.Input,
			Meta:      meta,
			SessionID: tools.SessionFromContext(ctx),
		}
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
//
// 防御：results 可能短于 calls（例如中断路径只补齐了一部分），
// 此时为缺位调用补一条「无结果」记录，绝不让 ToolResult 数量少于 ToolCall。
func (l *TurnLoop) appendToolBatch(ctx context.Context, turnID string, history *[]types.ModelMessage, opts TurnLoopOptions, step int, calls []types.ModelToolCall, results []scheduler.ExecutionResult) {
	for i, c := range calls {
		var res scheduler.ExecutionResult
		if i < len(results) {
			res = results[i]
		}
		if res.ToolCallID == "" {
			res.ToolCallID = c.ID
		}
		if res.ToolName == "" {
			res.ToolName = c.Name
		}
		// 完全没有结算信息的调用（结果切片短于调用列表）按中断处理，
		// 不能让模型看到一条空正文的 ToolResult。
		if res.Output == "" && res.Error == nil {
			res.Output = scheduler.InterruptedOutput
			res.Error = ErrInterrupted
		}
		if res.Output == "" && res.Error != nil {
			res.Output = res.Error.Error()
		}
		errText := ""
		if res.Error != nil {
			errText = res.Error.Error()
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
		// 与 start 同一原则：回调给宿主（子代理卡），事件给这条流的目的地。
		// 这里必须放在 recordToolResult 之前——事件是旁路能力，不能影响统计。
		types.EmitTurnEventFor(ctx, turnID, types.EventToolEnd, types.ToolEndPayload{
			Step:       step,
			CallID:     res.ToolCallID,
			Name:       res.ToolName,
			Output:     res.Output,
			Err:        errText,
			DurationMs: res.DurationMs,
		})
		// 工具结算写入本轮明细：调用次数与失败率/耗时都从这里来，
		// 与 UI 的 OnToolEnd 回调分开记录（回调可缺失，统计不能因此丢数据）。
		l.recordToolResult(res.ToolName, res.Error != nil, res.DurationMs)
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
