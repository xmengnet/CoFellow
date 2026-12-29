package loop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/internal/core/machine"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/scheduler"
	"liyp.cc/cofellow/pkg/modelcatalog"
)

// loopLog 记录内核结算事实（轮次、模型请求、工具调用）。
// 只记元数据与耗时，不记 prompt 正文和工具输入输出——正文归会话库所有，
// 日志一旦落盘就难以撤回。轮次/模型/工具结算默认 info，逐条 started 为 debug。
var loopLog = logging.New("core.loop")

// ModelStepResponse 模型单步推理输出
type ModelStepResponse struct {
	Reasoning string
	Text      string
	ToolCalls []types.ModelToolCall
	// Images 是本次响应里模型直接产出的图片（data URL 或远程 URL）。
	// 它只在模型支持输出图片时非空；由执行循环落盘为产物，不进入 tool_result。
	Images []types.ContentBlock
	// Citations 是正文里的引用角标（服务端联网工具返回的 annotations）。
	// 区间相对本次响应的 Text；不参与后续请求，只用于展示与落盘。
	Citations []types.Citation
	// Usage 是本次模型调用的 token 用量；供应商未返回时为空。
	Usage *types.TokenUsage
	// FinishReason 是供应商的结束原因（如 stop/length/content_filter）。
	// 只在诊断空响应或异常终态时使用，不参与正常正文渲染。
	FinishReason string
}

// ErrInterrupted 表示本轮是被用户主动停止的（ctx 取消），而不是模型或工具失败。
//
// 单独区分的原因（parity spec P1-4）：取消时已经产生的部分历史仍然有效，
// 调用方需要落盘并在末尾补一条中断标记；把它当成普通失败会丢掉半轮输出，
// 也会让 UI 显示「执行失败」而不是「已停止」。
var ErrInterrupted = errors.New("turn interrupted by user")

// emptyToolOutput 是「工具成功执行但没有输出」时写进历史的占位正文。
//
// 为什么需要占位而不是留空：部分供应商会拒绝空正文的 tool 消息；
// 但也不能沿用中断文案——静默命令（`cat >> f <<EOF`、`mkdir`、无输出的
// `go build`、无匹配的 `grep | head`）是**成功**的，写成「被用户中断」
// 会让用户看到根本没发生的打断，并把成功调用记成失败。
const emptyToolOutput = "(no output)"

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

// RequestProjector 是模型客户端的可选能力：把完整历史投影成真正发给供应商的
// 请求序列——失败轮半截输出、跨模型 reasoning、悬空工具调用会被剥掉，
// 历史 reasoning 只按回放策略保留一部分（见 model 包的 history_projection）。
//
// 为什么需要它：上下文容量拆解必须基于「实际发出去的内容」。此前拆解直接对
// 未投影的历史做字符估算，于是 DeepSeek V4 回放的当前轮 reasoning（上限 64K
// 字符 ≈ 2 万 token）一个字都没被算进任何分类，全部落进「其他」，面板上
// 就成了一个无法解释的 20%。
type RequestProjector interface {
	ProjectRequest(messages []types.ModelMessage) []types.ModelMessage
}

// requestHistoryForBreakdown 返回 client 真正会发送的历史序列。
// 客户端不支持投影能力时原样返回（测试替身与纯图片客户端）。
func requestHistoryForBreakdown(client ModelClient, history []types.ModelMessage) []types.ModelMessage {
	if p, ok := client.(RequestProjector); ok {
		return p.ProjectRequest(history)
	}
	return history
}

// ImageGenerator 是纯图片模型客户端的可选能力：实现它的客户端没有可用的
// 对话接口，ExecuteTurn 会改走独立图片端点（/images/generations），
// 只产出图片、不进入工具循环。普通对话客户端不实现它，因此不受影响。
type ImageGenerator interface {
	GenerateImages(ctx context.Context, prompt string) ([]types.ContentBlock, error)
}

// AuxiliaryModelClient 是模型客户端的可选能力：产出一个「辅助调用」口径的
// 孪生客户端，用于记忆提炼 / 记忆整理 / 标题生成这类内部短任务。
//
// 为什么需要它：这些任务复用主对话的模型配置，于是也继承了主对话的思考档位
// 与输出上限。用户把思考档位调到 max 时，一次提炼要先思考几十秒，30s 预算
// 必然超时——记忆因此长期「不更新」。原版 ZCode 对这类调用统一走
// auxiliaryModelOptions：最低思考档 + 输出上限 5000
// （apps/zcode-cli/packages/core/src/model/auxiliary-model-options.ts）。
//
// 实现方按能力收敛档位（优先关闭档，其次最低声明档）并压低输出上限；
// 无法降档时返回自身，调用方仍拿到可用的 ModelClient。
type AuxiliaryModelClient interface {
	AuxiliaryClient() ModelClient
}

// AuxiliaryModel 返回 client 的辅助调用口径；客户端不支持时原样返回。
//
// 提炼器 / 整理器都通过它取模型：既避免各调用点重复做类型断言，也保证
// 「辅助任务一律降档」这条规则只有一个入口。
func AuxiliaryModel(client ModelClient) ModelClient {
	if client == nil {
		return nil
	}
	if aux, ok := client.(AuxiliaryModelClient); ok {
		if clone := aux.AuxiliaryClient(); clone != nil {
			return clone
		}
	}
	return client
}

// abnormalFinishReason 判断 finish_reason 是否表示「本轮输出不可用/不完整」。
//
// 只认明确的失败语义：各家中转还会自创取值（stop / end_turn / normal…），
// 未知词一律按正常收尾，免得把兼容端点误判成本轮失败。length/max_tokens
// 属于「被截断但有内容」，保持既有行为（正常收尾）。content_filter 只在
// 没有产出任何正文时才算失败——兼容层有时给出完整回答也带这个值。
func abnormalFinishReason(resp *ModelStepResponse) string {
	if resp == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(resp.FinishReason)) {
	case "error", "refusal":
		return resp.FinishReason
	case "content_filter":
		if strings.TrimSpace(resp.Text) == "" {
			return resp.FinishReason
		}
	}
	return ""
}

// MemoryRetriever 记忆检索器解耦接口
type MemoryRetriever interface {
	Recall(ctx context.Context, query string) (string, []string, error)
}

// DetailedMemoryRetriever 为可选扩展接口，返回带标题、描述与分类的完整记忆条目。
type DetailedMemoryRetriever interface {
	MemoryRetriever
	RecallDetails(ctx context.Context, query string) (string, []types.RecalledMemoryItem, error)
}

// MemoryIndexProvider 暴露记忆索引（MEMORY.md）正文，供系统提示词注入。
type MemoryIndexProvider interface {
	MemoryIndex() string
}

// MemoryIndexRevisionProvider 是 MemoryIndexProvider 的可选扩展：
// 返回索引文件的版本号（通常用 mtime）。TurnLoop 用它判断索引是否变化：
// 变化时不再改写 system 提示词（那会让整段前缀缓存失效），而是把差异作为
// synthetic 尾部提醒追加到本轮历史，让 Extraction 中途新增的记忆对模型可见。
//
// 不实现时每轮读一次索引做差异探测。
type MemoryIndexRevisionProvider interface {
	MemoryIndexRevision() int64
}

// SessionMemoryRetriever 是支持「排除已召回」的检索器（推荐实现）。
//
// exclude 里的文件名不会进入候选清单，因此不会被 Selector 选中、也不会被
// 读取正文。这与「先选后滤」有本质区别：后者每轮都会把同一批文件再选一遍，
// 过滤后得到空集，表现为「有记忆但永远召回不到新的」。
type SessionMemoryRetriever interface {
	MemoryRetriever
	RecallExcluding(ctx context.Context, query string, exclude map[string]bool) (string, []types.RecalledMemoryItem, error)
}

// ModelAwareSessionMemoryRetriever 是 SessionMemoryRetriever 的可选扩展：
// 用调用方传入的模型客户端做选择器，而不是构造期绑定的全局模型。
//
// 同一项目下不同会话可能各选各的模型；记忆客户端按项目共享，若不把当前
// 模型传进来，A 会话的召回会用到 B 会话（或全局）的模型。
type ModelAwareSessionMemoryRetriever interface {
	SessionMemoryRetriever
	RecallExcludingWithModel(ctx context.Context, query string, exclude map[string]bool, model ModelClient) (string, []types.RecalledMemoryItem, error)
}

// MemoryExtractor 记忆异步提取器解耦接口
type MemoryExtractor interface {
	TriggerAsync(history []types.ModelMessage)
}

// ModelAwareMemoryExtractor 是 MemoryExtractor 的可选扩展：
// 用本轮实际生效的模型客户端做提炼，而不是构造期绑定的全局模型。
//
// 会话级模型（例如 kiro）与全局模型不同时，旧实现会继续向全局模型发提炼
// 请求：既浪费调用，又会因主对话的思考档位而大量超时被取消，日志里表现为
// 一串莫名其妙的 20~30s 后被 499 的请求。loop 在触发提炼时优先走本接口。
type ModelAwareMemoryExtractor interface {
	TriggerAsyncWithModel(history []types.ModelMessage, model ModelClient)
}

// BackgroundTaskNotifier 提供后台命令的终态通知（短文本）。
//
// 实现方按会话 ID 路由：会话 A 拉起的后台命令，只应把完成通知交给
// 会话 A 的下一次模型请求。返回的每条文本已经格式化好
// （<task-notification> 包裹），loop 不再解析内容。
type BackgroundTaskNotifier interface {
	DrainBackgroundNotifications(sessionID, workspace string) []string

	// HasPendingBackgroundNotifications 报告该来源是否还有未投递的通知。
	// Service 的空闲唤醒用它判断「要不要起合成轮次」。
	HasPendingBackgroundNotifications(sessionID string) bool
}

// ToolEvent 一次工具调用的生命周期事件，供 UI 实时渲染工具卡状态。
// 只在调度器前后各发一次（start / end），不改变执行顺序与并发语义。
type ToolEvent struct {
	Step       int
	CallID     string
	Name       string
	Input      string
	Output     string
	Artifacts  []types.ToolArtifact
	Err        error
	DurationMs int64
}

// TurnLoopOptions 执行循环配置
type TurnLoopOptions struct {
	// MaxSteps 是步数提醒阈值，不是硬上限。
	//
	// 超过后往本轮上下文注入一次模型可见提醒，轮次继续跑直到模型不再请求工具
	// （对齐原版 ZCode：tool call 数量不设硬停止条件）。
	// <= 0 时由 normalizeTurnOptions 填 15。
	MaxSteps   int
	BudgetOpts corecontext.BudgetOptions
	// Summarizer 用于模型总结式压缩；为 nil 时退回本地裁剪（EnforceBudget）。
	Summarizer corecontext.Summarizer
	Retriever  MemoryRetriever
	Extractor  MemoryExtractor
	// SemanticRecall 控制是否在每轮开始自动跑召回（selector + 正文注入）。
	//
	// 默认 false：只注入 MEMORY.md 索引，由模型按需读取（对齐原版 ZCode 的
	// default-index 分支）。打开后才会走两阶段召回，并受 recallState 去重与
	// 字符预算约束。
	SemanticRecall bool
	// MemoryRoot 是本会话记忆库的绝对路径，仅用于系统提示词的 Memory 段。
	// 它与 Retriever 分开：语义召回关闭时仍要让模型知道记忆库在哪里。
	MemoryRoot string
	// ProjectInstructions / ProjectInstructionsPath 是工作区 AGENTS.md 的正文与路径。
	// 会话级而非全局：不同项目有自己的规则，切换工作区时必须一起换。
	ProjectInstructions     string
	ProjectInstructionsPath string
	// AgentListing 返回本轮可用的子代理类型清单（按会话项目解析）。
	// 只注入本轮请求，不写入 transcript（对齐原版 agent listing 的 ambient 语义）。
	AgentListing func() string
	// KnowledgeGuidance 返回本轮的知识库使用引导（本会话启用了哪些库、应先检索、
	// 检索结果用 [cite:片段ID] 标注出处）。仅在会话启用了知识库时返回非空，
	// 与 AgentListing 同位置、同 Synthetic 语义：只进本轮请求，不落盘。
	//
	// 用 func 而不是静态字符串：用户可以在会话中途增删知识库，runner 却被缓存复用，
	// 只有运行时求值才能反映最新作用域。
	KnowledgeGuidance func() string
	// VisualizeGuidance 返回本轮的交互视图引导（会话可视化目录 + ::visualize
	// 指令）。与 KnowledgeGuidance 同位置、同 Synthetic 语义：只进本轮请求，
	// 不落盘。WebView 不可用或 HTML 预览关闭时返回空串，整段省略。
	VisualizeGuidance func() string
	SystemPrompt      string
	WorkspacePath     string
	// ProjectRoot 是本轮所属的项目主目录（worktree 会话下才是源仓库）。
	// 与 WorkspacePath 分开：工具根跟执行目录走，而 workspace 作用域的
	// MCP/插件工具跟项目走。为空时不做项目过滤（草稿/无会话路径）。
	ProjectRoot string
	// PlanFileReference 控制压缩后是否回注已批准方案文件。
	//
	// 只有主会话开启：子代理与父会话共享 tools.SessionFromContext，
	// 开启后会把父会话的方案误当成自己的方案塞进子代理上下文。
	PlanFileReference bool
	// PlanFallbackDir 是无项目身份时的方案兜底目录（~/.cofellow/plans）。
	// 有 ProjectRoot 时优先 <project>/.cofellow/plans，与此字段无关。
	PlanFallbackDir string
	// Platform 与 ShellName / ShellRule 写入系统提示词的环境块，
	// 让模型知道当前平台与 Bash 工具的实际执行方言（Windows 上可能是
	// PowerShell / cmd.exe，不该按 POSIX 写 ls/cat）。三者均由装配层注入：
	// 内核不做平台/ shell 探测。
	Platform     string
	ShellName    string
	ShellRule    string
	SkillsPrompt string
	// ReplyLanguage 是用户设置的 Agent 回复语言（空=跟随对话语言）。
	// 它不进 system prompt，而是在值变化时以尾部公告下发（见 session_context.go），
	// 避免每一次语言切换都让整条请求的前缀缓存失效。
	ReplyLanguage string
	// ToolImages 表示当前模型支持图片输入（模型配置里的 SupportsVision）。
	// 为 true 时，工具结算后把产物图片作为合成 user 消息回灌；查不到配置时
	// 由 loop 再用 modelcatalog 的能力位兜底。
	ToolImages   bool
	OnStepFinish func(step int, resp *ModelStepResponse)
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
	// DisallowedTools 本轮禁止暴露给模型及禁止执行的工具名列表
	// （如定时/闲时执行轮防递归创建边界）。
	DisallowedTools []string
	// BackgroundTasks 为 nil 时不注入后台命令通知（无头测试/旧调用路径）。
	// 非 nil 时每一步模型请求前取走本会话已结束的后台命令短通知。
	BackgroundTasks BackgroundTaskNotifier
	// OnTurnStart 在每轮真正开始前同步调用（可能来自执行协程）。
	// 宿主用它做回合边界维护：例如重新探测 MCP tools/list。实现方必须
	// 自己保证不长时间阻塞——网络探测应另起协程。
	OnTurnStart func()
	// ToolLoading 决定每轮请求的工具面：
	//   - ToolLoadingFull（默认零值）：注册表全量 schema 都发给模型（旧行为）；
	//   - ToolLoadingDefer：只发常驻工具，Deferrable 工具仅公告名称，
	//     模型用 ToolSearch 取回 schema 后才下发。
	//
	// 零值等于「全量」是刻意的：任何没显式配置的调用路径（无头测试、
	// 旧调用方）行为保持不变，按需加载必须由宿主明确开启。
	ToolLoading ToolLoadingMode
}

// ToolLoadingMode 是工具面加载策略。
type ToolLoadingMode string

const (
	// ToolLoadingFull 全量下发（旧行为）。
	ToolLoadingFull ToolLoadingMode = "full"
	// ToolLoadingDefer 按需加载：Deferrable 工具默认只公告名称。
	ToolLoadingDefer ToolLoadingMode = "defer"
)

// toolSearchToolName 是检索入口的工具名，与 builtin.ToolSearchToolName 一致。
//
// 用常量而不是 import builtin：loop 只依赖 tools 包；工具实现包反过来依赖
// tools，把执行循环接进 builtin 会把两层绑死。
const toolSearchToolName = "ToolSearch"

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
	// repetitionGuard 管「单轮回复重复循环」的检测与重发预算（§5）。
	// 预算按一次请求链累计，正常一步结束后清零；与 loopGuard（跨步连续
	// 相同调用的提醒）是两条独立规则，不可合并。
	repetitionGuard *corecontext.RepetitionGuard
	// repeatedResultGuard 管「相同调用拿到相同结果」的提醒（§4.3）。
	// 与 loopGuard 的区别：这里看结果指纹，跨批次（不要求连续）。
	repeatedResultGuard *corecontext.RepeatedResultGuard

	// providerID / modelID 是当前模型身份，用于统计的模型归属。
	// 与 model 同属 stateMu：每一步读取时取同一份快照，保证「流式中切模型从下一步生效」
	// 时，用量也归到下一步实际生效的模型。
	providerID       string
	modelID          string
	modelFingerprint string
	reasoningLevel   string
	// modelFollowsGlobal 表示当前客户端是外部热切换写入的全局默认模型，
	// 而不是该会话自己的选择。Runtime.ApplyConfig 在把「跟随全局」的会话
	// runner 切到新模型时置位；执行前的 PrepareRunner 据此避免用会话里的
	// 旧记录把刚生效的切换切回去。
	modelFollowsGlobal bool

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

	// readFileState 是 Read 工具的「同视图、文件未变」去重状态（见
	// internal/tools/read_state.go）。挂在 TurnLoop 上而不是每个工具实例上：
	// 工具实例每轮被 Registry.For 克隆一次，状态必须跨轮存活才有意义。
	// 按会话 + 子智能体作用域隔离，父会话与各子代理互不借用结论。
	readFileState *tools.ReadFileState

	// turnAdded 记录本轮**新产生**的消息（assistant 回复、tool 结果、steer 输入），
	// 不含调用方传入的历史。
	//
	// 为什么需要它：模型请求里携带的历史会被 EnforceBudget 裁剪，
	// 不能拿裁剪后的数组去覆盖会话 transcript（否则压缩即永久删除原文）。
	// seat 只用这里的增量往 transcript 追加，投影由 Session.ActiveContext 单独维护。
	//
	// 由 addedMu 单独保护（而不是只靠 turnMu）：轮次进行中 seat 的检查点协程
	// 会周期性读取它，把已产生的半轮落盘——进程被杀时不至于丢掉整轮输出。
	// 锁顺序：turnMu → addedMu（轮次入口持 turnMu 写入，检查点只碰 addedMu）。
	addedMu   sync.Mutex
	addedSeq  int
	turnAdded []types.ModelMessage

	// compactBoundary 是本轮产生的压缩边界（如果有）。
	// 它描述「模型这次只看到了 summary + 尾部」，真正落盘由 seat 写进 Session.ActiveContext；
	// transcript 不会被裁剪（方案 B）。
	compactBoundary *types.CompactBoundary

	// rapidRefillCount / toolBatchSinceCompact 是「压缩后立刻又超窗」的熔断计数。
	// 与连续失败计数分开：前者衡量是否有实际进展，后者衡量压缩本身是否可用。
	rapidRefillCount      int
	toolBatchSinceCompact int
	// autoCompactFailures 是连续自动压缩失败次数。
	// 连续失败熔断阈值 3：连续失败说明摘要器/模型不可用，继续每步重试
	// 只会空转；成功一次即清零。
	autoCompactFailures int

	// lastRequestHistory 是最近一次真正发给模型的完整历史。
	// reactive 必须基于它压缩：请求前预压缩可能已经把历史压得很小，
	// 再压一次只会「摘要比原文还大」，救不回真正的超窗。
	lastRequestHistory []types.ModelMessage

	// compactAnchor 是最近一次成功模型请求的真实上下文锚点。
	//
	// 为什么需要它：本地估算只有「字符数/3」，对中文/代码会低估约 25-30%，
	// 自动压缩按估算判断时永远晚于真实超窗（实测 1.03M 真实占用只估到 744K）。
	// 用最近一条已提交 assistant 的真实 usage 做锚点，只对锚点之后的新消息
	// 做估算，避免估算误差被整段历史放大。
	//
	// 锁：SetModel 不持有 turnMu，因此不能复用 turnMu；锁顺序固定为
	// turnMu → compactAnchorMu。
	compactAnchorMu sync.Mutex
	compactAnchor   compactAnchor

	// SessionStart 钩子去重状态（由 turnMu 串行保护）。
	lastHookSessionID string
	sessionStarted    bool

	// recall 是本会话的召回累积状态（已召回文件集合 + 累积正文 + 字符数）。
	//
	// 每会话 TurnLoop 一个实例，因此它就是「会话级」的；由 turnMu 串行保护。
	// 见 recall_state.go 的动机说明（重复召回 + 系统提示词逐轮变化致缓存失效）。
	recall recallState

	// sessionCtx 跟踪项目指令 / 技能清单 / 日期 / 召回正文的尾部公告状态，
	// 让 system 只保留会话内不变的段（见 session_context.go）。
	// 与 recall 一样由 turnMu 串行保护。
	sessionCtx sessionContextState

	// promotedTools 记录本会话里已通过 ToolSearch 提升的工具名。
	//
	// 作用域是「会话」而不是「轮次」：用户在同一次对话里第二次提到 PDF 时，
	// 不应该再让模型重新搜索一遍。每个会话一个 TurnLoop（Runtime 按
	// sessionID+workspace 缓存 runner），所以放在实例字段上天然按会话隔离。
	// 不落盘：schema 会随插件升级变化，跨进程复用旧 schema 会让模型按
	// 过期参数调用；重启后重新搜索一次是正确且廉价的。
	// 由 turnMu 串行保护（只有一轮在跑）。
	promotedTools map[string]bool
	// announcedDeferred 记录已经向模型公告过「名称可用但 schema 未加载」的工具。
	// 公告只插一次：每轮重复会把提醒本身变成上下文噪声（原版同一原则）。
	announcedDeferred map[string]bool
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
		machine:             machine.NewTurnMachine(),
		registry:            reg,
		scheduler:           sched,
		model:               model,
		opts:                opts,
		loopGuard:           corecontext.NewLoopGuard(3),
		repetitionGuard:     corecontext.NewRepetitionGuard(corecontext.DefaultRepetitionLoopMaxResends),
		repeatedResultGuard: corecontext.NewRepeatedResultGuard(),
		readFileState:       tools.NewReadFileState(),
		promotedTools:       make(map[string]bool),
		announcedDeferred:   make(map[string]bool),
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

// SkillsPrompt 返回当前技能清单提示词。供热更新回归测试读取，
// 不参与执行路径（执行时由 opts.SkillsPrompt 直接使用同一份快照）。
func (l *TurnLoop) SkillsPrompt() string {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.opts.SkillsPrompt
}

// SetRegistry 热替换工具注册表（插件投影按会话刷新时使用）。
//
// 只换指针，不关闭旧注册表里的工具：插件子进程的生命周期由投影器/池管理。
func (l *TurnLoop) SetRegistry(reg *tools.Registry) {
	if l == nil || reg == nil {
		return
	}
	l.stateMu.Lock()
	l.registry = reg
	l.stateMu.Unlock()
}

// Registry 返回当前工具注册表快照（诊断/测试用，不参与执行路径）。
func (l *TurnLoop) Registry() *tools.Registry { return l.registrySnapshot() }

// registrySnapshot 取当前注册表指针；执行每轮时用快照，避免与热替换竞争。
func (l *TurnLoop) registrySnapshot() *tools.Registry {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.registry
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
//
// 换检索器等价于换记忆库（切换工作区、记忆开关、模型热更都会走到这里），
// 因此必须同时清空召回累积状态：否则项目 A 已召回的文件集合与正文会继续
// 留在项目 B 的系统提示词里——正是「召回到别的项目记忆」的成因之一。
//
// 只在检索器**真的换了**时才清：执行前的 PrepareRunner 等路径会带着同一份
// 检索器重复调用本方法，无条件清空会让会话级去重每轮失效，等于没做。
func (l *TurnLoop) SetMemory(retriever MemoryRetriever, extractor MemoryExtractor) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	changed := retriever != l.opts.Retriever
	l.opts.Retriever = retriever
	l.opts.Extractor = extractor
	if changed {
		// 换成 nil（关闭记忆）也要清：旧正文不该继续占着提示词。
		l.recall.reset()
		l.sessionCtx.resetMemory()
	}
}

// SetSemanticRecall 切换自动语义召回。
//
// 切换时必须清空累积状态：关闭后旧召回正文不能继续留在系统提示词里；
// 重新打开时也不该复用关闭期间的旧集合（记忆文件可能已经变了）。
func (l *TurnLoop) SetSemanticRecall(enabled bool) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	if l.opts.SemanticRecall == enabled {
		return
	}
	l.opts.SemanticRecall = enabled
	l.recall.reset()
}

// ResetContextAnnouncements 丢弃已公告的动态上下文状态。
//
// Retry 会截断最后一轮的历史，而日期/指令/技能/召回增量公告就在那一轮里；
// 不重置的话 runner 认为它们「已经告诉过模型」，重试后模型可能一直看不到
// 项目指令或技能清单。由 service.Retry 通过可选接口调用。
func (l *TurnLoop) ResetContextAnnouncements() {
	l.turnMu.Lock()
	defer l.turnMu.Unlock()
	l.sessionCtx.reset()
	l.recall.resetAnnounced()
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
	if opts.Hooks != nil {
		l.scheduler.SetHooks(opts.Hooks)
	}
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
	l.model = m
	l.stateMu.Unlock()
	// 不同模型的 tokenizer 不同，旧锚点的真实 usage 不能继续用于新模型。
	l.resetCompactAnchor()
}

// SetModelFingerprint 记录构造当前客户端所用的完整模型配置指纹。
//
// 只比较 (ProviderID, ModelID) 不够：同一个模型改了 BaseURL / APIKey / 协议 /
// 上下文窗口 / 输出上限 / 思考档位时，旧的客户端仍然带着旧参数发请求，
// 表现为「设置里改了，实际请求没变」。指纹只用于热切换判定，不进入请求。
func (l *TurnLoop) SetModelFingerprint(fingerprint string) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.modelFingerprint = fingerprint
}

// ModelFingerprint 返回当前客户端对应的模型配置指纹（空表示未知）。
func (l *TurnLoop) ModelFingerprint() string {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.modelFingerprint
}

// SetModelReasoningLevel 记录当前客户端使用的思考档位（诊断与热切换验证用）。
func (l *TurnLoop) SetModelReasoningLevel(level string) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.reasoningLevel = level
}

// ModelReasoningLevel 返回当前客户端使用的思考档位。
func (l *TurnLoop) ModelReasoningLevel() string {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.reasoningLevel
}

// SetModelFollowsGlobal 标记当前客户端是否来自外部工具的全局模型热切换。
//
// 只由 Runtime.ApplyConfig 在「跟随全局」的会话 runner 被切到新全局模型时置位；
// 任何按会话自己的选择重建客户端的路径（PrepareRunner、ApplyModelSelection、
// 切换会话）都必须清零，否则执行前同步会误以为这是全局切换而放弃会话模型。
func (l *TurnLoop) SetModelFollowsGlobal(follows bool) {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	l.modelFollowsGlobal = follows
}

// ModelFollowsGlobal 返回当前客户端是否由全局模型热切换而来。
func (l *TurnLoop) ModelFollowsGlobal() bool {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.modelFollowsGlobal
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

// emitTurnEvent 向 ctx 里的 TurnSink 发一条轮次事件；子代理轮次静默丢弃。
//
// 为什么需要这层守卫：子代理的 childLoop 继承父轮 ctx（含 TurnSink 与
// 父 turnID），它发出的 model.step / tool.* / turn.* 事件会带着父会话 ID
// 进父会话事件流。UI 的上下文容量面板改为「每步实时更新」后，这些事件会把
// 子代理的 token 水位写进主会话面板；调用轨迹也会混入子代理的调用记录。
// 原版 ZCode 在 product-projection.ts 用 isMainTurn 守卫 contextWindowState，
// 这里对齐：StreamScope 非空（子代理/内部辅助调用）一律不发。
// 子代理自己的进度走 subagent.Manager 的 observe 通道（OnToolStart/OnToolEnd
// 回调与 OnScopedText），不依赖 TurnSink。
func emitTurnEvent(ctx context.Context, turnID string, kind types.EventKind, payload any) {
	if types.StreamScope(ctx) != "" {
		return
	}
	types.EmitTurnEventFor(ctx, turnID, kind, payload)
}

// compactAnchor 是最近一次成功模型请求的真实上下文锚点。
//
// tokens 是锚点请求的真实输入 + 输出；
// length 是锚点请求之后 history 的长度（assistant 消息已入历史）；
// model 是锚点请求使用的 provider/model，切模型后锚点失效。
type compactAnchor struct {
	tokens int
	length int
	model  string
}

// resetCompactAnchor 丢弃锚点。轮次开始、压缩成功、切模型、历史被替换时调用。
func (l *TurnLoop) resetCompactAnchor() {
	l.compactAnchorMu.Lock()
	l.compactAnchor = compactAnchor{}
	l.compactAnchorMu.Unlock()
}

// setCompactAnchor 记录一次成功请求的真实 usage 锚点。
func (l *TurnLoop) setCompactAnchor(tokens, length int, model string) {
	l.compactAnchorMu.Lock()
	l.compactAnchor = compactAnchor{tokens: tokens, length: length, model: model}
	l.compactAnchorMu.Unlock()
}

// compactAnchorSnapshot 读取当前锚点。
func (l *TurnLoop) compactAnchorSnapshot() compactAnchor {
	l.compactAnchorMu.Lock()
	defer l.compactAnchorMu.Unlock()
	return l.compactAnchor
}

// estimatedInputTokens 返回当前请求的上下文占用估算与口径。
//
// 有 provider usage 锚点且模型未变时：锚点真实值 + 锚点之后新增消息的估算；
// 否则回退纯字符估算。口径字符串用于日志/事件（estimate | provider_usage）。
//
// 锚点取最近一条已提交 assistant 的真实 usage，只对锚点之后的新消息做估算，
// 避免「字符数/3」对中文/代码的系统性低估把自动压缩推到超窗之后。
func (l *TurnLoop) estimatedInputTokens(history []types.ModelMessage, providerID, modelID string) (int, string) {
	anchor := l.compactAnchorSnapshot()
	if anchor.tokens > 0 && anchor.length > 0 && anchor.length <= len(history) &&
		anchor.model == providerID+"/"+modelID {
		return anchor.tokens + corecontext.EstimateTokens(history[anchor.length:]), "provider_usage"
	}
	return corecontext.EstimateTokens(history), "estimate"
}

// resetUsage 开始新一轮的用量统计，并确定本轮 turnID。
//
// turnID 优先取 ctx 里 seat 注入的值：SubmitResult、事件流与落盘用量必须是同一个
// id。ctx 没注入时（CLI/测试直接构造 TurnLoop）退回自生成，旧路径行为不变。
func (l *TurnLoop) resetUsage(ctx context.Context) {
	l.usageMu.Lock()
	l.lastUsage = types.TokenUsage{}
	l.lastPromptTokens = 0
	l.lastBreakdown = ContextBreakdown{}
	// 新轮次开始：清空明细并记录起点，供轮次结束后组装 TurnUsageRecord。
	l.turnStartedAt = time.Now()
	l.turnSteps = nil
	l.turnTools = nil
	if id := types.TurnIDFromContext(ctx); id != "" {
		l.turnID = id
	} else {
		l.turnID = fmt.Sprintf("turn_%d", l.turnStartedAt.UnixNano())
	}
	l.usageMu.Unlock()
	// 新轮次的历史来自会话投影，上一轮的 usage 锚点不再对应当前 history。
	l.resetCompactAnchor()
}

// turnIDSnapshot 读取本轮 ID。turnID 由 resetUsage 生成（受 usageMu 保护），
// 轮次入口需要它来给事件盖章，因此提供一个只读访问器而不是放宽锁。
func (l *TurnLoop) turnIDSnapshot() string {
	l.usageMu.Lock()
	defer l.usageMu.Unlock()
	return l.turnID
}

// resetTurnAdded 清空本轮新增消息的收集器（由 turnMu 串行保护）。
func (l *TurnLoop) resetTurnAdded() {
	l.addedMu.Lock()
	l.turnAdded = nil
	l.addedSeq = 0
	l.addedMu.Unlock()
	l.compactBoundary = nil
	l.rapidRefillCount = 0
	l.toolBatchSinceCompact = 0
	l.autoCompactFailures = 0
	// lastRequestHistory 只服务于本轮内的 reactive 压缩重放，
	// 轮次结束就不该再占着最后一次请求的整份历史切片。
	// 不清的话它会一直跟着 TurnLoop 活到下一次请求覆盖为止。
	l.lastRequestHistory = nil
}

// noteAdded 记录一条本轮新产生的消息，供 seat 追加到 transcript。
//
// 只收「本轮新增」而不是整个请求历史：请求历史里可能混着 system 提示词
// 与压缩裁剪后的投影，把它们写回 transcript 会污染完整历史。
//
// 这里补一个轮次内稳定的 ID：中途检查点落盘与终态覆盖写必须写出同一批
// 消息 ID，否则「检查点已存半轮、终态再全量覆盖」会让消息身份漂移，
// 压缩边界（按 ID 定位保留段）与编辑/删除的 sourceIndex 都会对不上。
//
// 返回值是带 ID 的副本。调用方必须把返回值放进本轮请求历史：
// 压缩边界按 ID 定位覆盖区间与保留段，请求历史里若还是无 ID 的副本，
// 算出的边界就会带空锚点（写进会话后投影会整段丢保留段，或者下次加载
// 被判为失效而静默作废压缩）。
func (l *TurnLoop) noteAdded(msg types.ModelMessage) types.ModelMessage {
	// 先取 ID（turnID 由 usageMu 保护），再进 addedMu：
	// 顺序固定为 usageMu → addedMu，检查点只取 addedMu，不会形成环。
	turnID := l.turnIDSnapshot()
	l.addedMu.Lock()
	defer l.addedMu.Unlock()
	if msg.ID == "" {
		msg.ID = fmt.Sprintf("%s_a%d", turnID, l.addedSeq)
	}
	l.addedSeq++
	l.turnAdded = append(l.turnAdded, msg)
	return msg
}

// TurnAddedMessages 返回本轮新产生的消息（不含调用方传入的历史）。
//
// 可在轮次进行中调用（seat 的中途检查点）：返回值是副本，
// 避免调用方 append 污染内部切片。中断轮同样包含已产生的内容——半轮输出不能丢。
func (l *TurnLoop) TurnAddedMessages() []types.ModelMessage {
	l.addedMu.Lock()
	defer l.addedMu.Unlock()
	return append([]types.ModelMessage(nil), l.turnAdded...)
}

// TurnCompactBoundary 返回本轮产生的压缩边界；没有压缩时为 nil。
func (l *TurnLoop) TurnCompactBoundary() *types.CompactBoundary {
	if l.compactBoundary == nil {
		return nil
	}
	b := *l.compactBoundary
	return &b
}

// CompactNow 手动压缩一次（/compact 的内核入口）。
//
// 与自动压缩共用 CompactWithSummary 与当前摘要器；不改内部历史，只返回
// 「模型下一轮应看到的投影」与边界，由 service 写回会话。拿 turnMu 是为了
// 避免摘要期间起跑新轮次；调用方仍需先确认会话空闲。
//
// 两处与自动压缩不同（对齐原版 compact/manual.ts 的 Manual 语义）：
//   - 保留 0 组：手动压缩是「用户主动要求腾空上下文」，保留段越多腾得越少；
//   - 接受自定义指令：/compact 后面的文字会作为 Additional Instructions
//     交给摘要模型，指明这次要重点保留什么。
func (l *TurnLoop) CompactNow(ctx context.Context, history []types.ModelMessage, instructions string) ([]types.ModelMessage, *types.CompactBoundary, error) {
	l.turnMu.Lock()
	defer l.turnMu.Unlock()

	l.stateMu.RLock()
	opts := l.opts
	l.stateMu.RUnlock()

	if opts.Summarizer == nil {
		return nil, nil, errors.New("当前模型没有可用的摘要器")
	}
	if len(history) == 0 {
		return nil, nil, errors.New("会话为空，无需压缩")
	}
	manualOpts := opts.BudgetOpts
	// 显式 keep=0：连保留段一起总结。KeepRecentGroupsSet 让它不被
	// CompactWithSummary 里的「默认 1 组」覆盖。
	manualOpts.KeepRecentGroups = 0
	manualOpts.KeepRecentGroupsSet = true
	projected, boundary, err := corecontext.CompactWithSummary(ctx, history, manualOpts, opts.Summarizer, "manual", instructions)
	if err != nil {
		return nil, nil, err
	}
	if boundary == nil {
		return nil, nil, errors.New("历史太短，无需压缩")
	}
	// 手动压缩同样改写上下文，因此要与 auto/reactive 走同一套收尾：
	// 原版三条路径共用 compactActiveConversation，补回与去重失效对所有
	// 触发方式一视同仁。漏掉这里会出现「/compact 之后模型重读文件被回
	// 未变更，但正文已被摘要吃掉」——去重单独存在时会撒谎。
	projected = l.postCompactRestore(ctx, projected)
	projected = l.postCompactPlanReference(ctx, opts, projected, boundary)
	l.sessionCtx.reset()
	// 手动压缩改写了投影，旧锚点不再对应当前 history。
	l.resetCompactAnchor()
	return projected, boundary, nil
}

// noteCompactTrim 把预算裁剪转换成压缩边界。
//
// 当前阶段还没有模型摘要：先用固定提示作为 summary（与原 EnforceBudget
// 插入的提示一致），保证语义可解释；后续接摘要时只替换这里的 summary 文本。
func (l *TurnLoop) noteCompactTrim(trim *corecontext.BudgetTrim) {
	if trim == nil || trim.DroppedFromID == "" || trim.DroppedToID == "" {
		// 旧数据缺少 ID 时不能建边界：宁可让本轮走旧的裁剪语义，
		// 也不写入一个无法定位的边界（会在下次加载时被 Normalize 丢弃）。
		return
	}
	l.compactBoundary = &types.CompactBoundary{
		ID:              fmt.Sprintf("cmp_%d", time.Now().UnixNano()),
		Summary:         "[System Note: Earlier conversation turns were compacted to fit the model context window. Continue from the preserved messages below.]",
		CoverFromID:     trim.DroppedFromID,
		CoverToID:       trim.DroppedToID,
		PreservedFromID: trim.KeptFromID,
		PreTokens:       trim.PreTokens,
		PostTokens:      trim.PostTokens,
		Trigger:         "auto",
		CreatedAt:       time.Now(),
	}
}

// compactErrorText 把压缩失败原因转成日志文本；没有错误但也没有边界时
// 说明历史不足（CompactWithSummary 返回 nil boundary），单独标注便于诊断。
func compactErrorText(err error) string {
	if err != nil {
		return err.Error()
	}
	return "no compactable history"
}

// lastAssistantCompletedAtMs 返回历史里最后一条 assistant 的完成时刻（毫秒）。
// 微压缩的空闲触发用它判断「会话放置了多久」；没有时间戳时返回 0（不触发）。
func lastAssistantCompletedAtMs(history []types.ModelMessage) int64 {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == types.RoleAssistant && !history[i].CreatedAt.IsZero() {
			return history[i].CreatedAt.UnixMilli()
		}
	}
	return 0
}

// compactSkipReason 给出自动压缩跳过的原因。
func compactSkipReason(tokens, threshold int, history []types.ModelMessage) string {
	if tokens <= threshold {
		return "below_threshold"
	}
	if !corecontext.HasEnoughMessagesToCompact(history) {
		return "not_enough_messages"
	}
	return "unknown"
}

// compactHistory 执行一次上下文压缩，并把「压缩发生」作为事件广播出去。
//
// 顺序与原版一致（runtime/methods/turn-loop.ts）：
//  1. 微压缩（可选，默认关闭）：只清过期工具输出，无损拓扑；
//  2. 全量压缩（可选，默认开启）：模型总结 + 保留最近 1 组；
//  3. 本地裁剪兜底：摘要不可用或失败时丢中段历史。
//
// 前两步各自有独立阈值：微压缩用推导阈值（比全量阈值更早触发），
// 全量压缩才用 MaxTokens。这样「清旧输出」不会等到窗口快满才发生。
// 摘要失败必须回退到本地裁剪，不能中断用户轮次。
// 无论哪条路径成功，都发一条 EventContextCompacted 让 UI 显示分隔提示。
func (l *TurnLoop) compactHistory(ctx context.Context, turnID string, history []types.ModelMessage, opts TurnLoopOptions) []types.ModelMessage {
	// 1) 微压缩：独立开关 + 独立阈值。
	if opts.BudgetOpts.MicrocompactOn() {
		microOpts := opts.BudgetOpts.MicrocompactOptions()
		microOpts.LastAssistantCompletedAtMs = lastAssistantCompletedAtMs(history)
		if compacted, modified := corecontext.Microcompact(history, microOpts); modified {
			preMicro := corecontext.EstimateTokens(history)
			history = compacted
			// 微压缩清掉的是 read/bash/grep 这类工具的旧输出（白名单里就有 read）。
			// 被清掉的那些正文已经不在请求里，去重记录必须作废：
			// 否则模型重读同一文件会被回「未变更」，而它早已看不到那份内容。
			tools.InvalidateReadFileState(ctx)
			postMicro := corecontext.EstimateTokens(compacted)
			emitTurnEvent(ctx, turnID, types.EventMicrocompactBoundary, types.MicrocompactBoundaryPayload{
				PreTokens:  preMicro,
				PostTokens: postMicro,
			})
			emitTurnEvent(ctx, turnID, types.EventContextCompacted, types.ContextCompactedPayload{
				Trigger:    "micro",
				PreTokens:  preMicro,
				PostTokens: corecontext.EstimateTokens(compacted),
			})
		}
	}

	// 触发判断用 provider usage 锚点（有真实 usage 时），而不是纯字符估算：
	// 字符/3 对中文/代码会低估约 25-30%，按它判断会把自动压缩推到真实超窗之后。
	_, providerID, modelID := l.modelSnapshot()
	preTokens, tokenSource := l.estimatedInputTokens(history, providerID, modelID)
	if preTokens <= opts.BudgetOpts.MaxTokens || !corecontext.HasEnoughMessagesToCompact(history) {
		reason := compactSkipReason(preTokens, opts.BudgetOpts.MaxTokens, history)
		// 跳过是每个模型步都会发生的常态，只记 debug 日志，不发 UI 事件：
		// Skipped 只用于手动 /compact 的「无需压缩」，自动压缩的 below_threshold
		// 不进时间线。
		loopLog.Debug("compact.auto.skipped", "Auto compact skipped", logging.Fields{
			SessionID: tools.SessionFromContext(ctx),
			TurnID:    turnID,
			Status:    "skipped",
			Context: map[string]any{
				"tokenCount":   preTokens,
				"tokenSource":  tokenSource,
				"threshold":    opts.BudgetOpts.MaxTokens,
				"messageCount": len(history),
				"reason":       reason,
			},
		})
		return history
	}

	// 2) 全量压缩：可被配置关闭（关掉后只剩本地裁剪）。
	// 连续失败熔断：摘要器/模型连续 3 次失败后不再每步重试，直接走本地裁剪。
	if opts.Summarizer != nil && opts.BudgetOpts.AutoCompactOn() && l.autoCompactFailures < 3 {
		operationID := fmt.Sprintf("cmp_%d", time.Now().UnixNano())
		startedAt := time.Now().UnixMilli()
		emitTurnEvent(ctx, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
			OperationID: operationID,
			Status:      types.ContextCompactingStarted,
			Trigger:     "auto",
			Phase:       "pre_request",
			Reason:      "context_limit",
			PreTokens:   preTokens,
			StartedAt:   startedAt,
		})
		loopLog.Info("compact.auto.started", "Auto compact started", logging.Fields{
			SessionID: tools.SessionFromContext(ctx),
			TurnID:    turnID,
			Status:    "started",
			Context: map[string]any{
				"tokenCount":    preTokens,
				"tokenSource":   tokenSource,
				"threshold":     opts.BudgetOpts.MaxTokens,
				"contextWindow": opts.BudgetOpts.ContextWindow,
				"outputReserve": opts.BudgetOpts.OutputReserveTokens,
				"bufferTokens":  opts.BudgetOpts.BufferTokens,
				"messageCount":  len(history),
			},
		})
		// 自动压缩不接受自定义指令：它是阈值触发的维护动作，用户不在场。
		projected, boundary, err := corecontext.CompactWithSummary(
			ctx, history, opts.BudgetOpts, opts.Summarizer, "auto", "",
		)
		if err == nil && boundary != nil {
			l.compactBoundary = boundary
			l.autoCompactFailures = 0
			l.sessionCtx.reset()
			// 压缩改写了 history 的前缀，旧锚点不再对应当前投影。
			l.resetCompactAnchor()
			// 先补回最近读过的文件，再让去重状态只保留「确实补进来」的那些。
			// 顺序不能反：postCompactRestore 内部会用补回的记录替换状态表，
			// 如果先 Restore 再补回，补完的内容就与状态表脱节了。
			projected = l.postCompactRestore(ctx, projected)
			projected = l.postCompactPlanReference(ctx, opts, projected, boundary)
			loopLog.Info("compact.auto.completed", "Auto compact completed", logging.Fields{
				SessionID: tools.SessionFromContext(ctx),
				TurnID:    turnID,
				Status:    "completed",
				Context: map[string]any{
					"tokenCount":  preTokens,
					"tokenSource": tokenSource,
					"threshold":   opts.BudgetOpts.MaxTokens,
					"preTokens":   boundary.PreTokens,
					"postTokens":  boundary.PostTokens,
					"boundaryId":  boundary.ID,
				},
			})
			emitTurnEvent(ctx, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
				OperationID: operationID,
				Status:      types.ContextCompactingCompleted,
				Trigger:     "auto",
				Phase:       "pre_request",
				Reason:      "context_limit",
				PreTokens:   boundary.PreTokens,
				PostTokens:  boundary.PostTokens,
				BoundaryID:  boundary.ID,
				StartedAt:   startedAt,
				EndedAt:     time.Now().UnixMilli(),
			})
			emitTurnEvent(ctx, turnID, types.EventContextCompacted, types.ContextCompactedPayload{
				Trigger:    boundary.Trigger,
				PreTokens:  boundary.PreTokens,
				PostTokens: boundary.PostTokens,
			})
			return projected
		}
		// 摘要失败不阻断轮次：继续走本地裁剪，并把原因留给日志/诊断。
		l.autoCompactFailures++
		emitTurnEvent(ctx, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
			OperationID: operationID,
			Status:      types.ContextCompactingFailed,
			Trigger:     "auto",
			Phase:       "pre_request",
			Reason:      "context_limit",
			PreTokens:   preTokens,
			StartedAt:   startedAt,
			EndedAt:     time.Now().UnixMilli(),
			Error:       compactErrorText(err),
		})
		loopLog.Warn("compact.auto.failed", "Auto compact failed; falling back to local trim", logging.Fields{
			SessionID: tools.SessionFromContext(ctx),
			TurnID:    turnID,
			Status:    "failed",
			Context: map[string]any{
				"tokenCount":   preTokens,
				"tokenSource":  tokenSource,
				"threshold":    opts.BudgetOpts.MaxTokens,
				"failureCount": l.autoCompactFailures,
				"maxFailures":  3,
				"error":        compactErrorText(err),
			},
		})
	}

	// 本地裁剪兜底：锚点判定已超阈值，但纯字符估算可能仍低于阈值
	// （这正是锚点要解决的问题）。必须 ForceTrim，否则兜底会原样返回，
	// 请求仍带着超窗上下文发出去。
	trimOpts := opts.BudgetOpts
	trimOpts.ForceTrim = true
	trimmed, trim, _ := corecontext.EnforceBudgetWithTrim(history, trimOpts)
	if trim != nil {
		l.noteCompactTrim(trim)
		// 本地裁剪只丢中段、保留尾部公告；不需要重发全量指令/技能/日期，
		// 只让回复语言重新公告（它可能在被丢的中段里）。
		l.sessionCtx.resetReplyLanguage()
		// 本地裁剪改写了 history 的中段，旧锚点不再对应当前投影。
		l.resetCompactAnchor()
		// 本地裁剪把中段整段丢掉（含 system 之外的 tool_result）：
		// 记录必须作废。这条路径没有摘要，也就不存在「摘要吃掉了原文」之外的
		// 补回价值——按原版语义只在摘要压缩后补回，这里只做作废。
		tools.InvalidateReadFileState(ctx)
		if l.compactBoundary != nil {
			l.compactBoundary.Trigger = "local"
			emitTurnEvent(ctx, turnID, types.EventContextCompacted, types.ContextCompactedPayload{
				Trigger:    l.compactBoundary.Trigger,
				PreTokens:  l.compactBoundary.PreTokens,
				PostTokens: l.compactBoundary.PostTokens,
			})
		}
	}
	return trimmed
}

// isContextOverflowError 判断模型错误是否为「输入上下文超窗」。
//
// 不只会是 HTTP 400：不同网关用 413/422，OpenAI 兼容端点还会在 200 的
// finish_reason 里报。文案兜底与 state 码结合，避免漏判。
// 必须排除 output token 截断（那是续写问题，不是输入超窗）。
func isContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "max_tokens") || strings.Contains(msg, "output token") {
		return false
	}
	candidates := []string{
		"context_length_exceeded",
		"context window exceeded",
		"context_window_exceeded",
		"prompt is too long",
		"prompt too long",
		"input is too long",
		"context exceeded",
		"too many tokens",
	}
	for _, c := range candidates {
		if strings.Contains(msg, c) {
			return true
		}
	}
	return strings.Contains(msg, "context") &&
		(strings.Contains(msg, "too long") || strings.Contains(msg, "exceed"))
}

// streamRecoveryMaxAttempts 单个 step 的流恢复预算（对齐原版 ZCode
// runtime/methods/streaming-recovery.ts 的 STREAM_RECOVERY_MAX_RETRIES = 10）。
//
// 为什么单独一档而不复用 adapter 的重试次数：adapter 的 postStream 只覆盖
// 「尚未开始读流」阶段，一旦 200 已返回、正文开始流式输出，之后任何一次读失败
// （unexpected EOF / incomplete_response / 流空闲 stall）都在 adapter 之外，
// 只能由内核从安全锚点重开。中转渠道一次长任务断流四五次是常态，
// 预算太小等于没有恢复。
const streamRecoveryMaxAttempts = 10

// isRetryableStreamError 判断模型错误是否属于「流中途断开、重开即可恢复」。
//
// 与 isContextOverflowError 互斥：超窗要先压缩再重放，走另一条分支。
// 判定原则是 fail-closed：只有**显式的瞬时证据**才恢复——
//   - 连接/读取层失败（NetworkError）与流空闲超时（StreamIdleTimeoutError）；
//   - provider 在流内错误里明确给出限流/过载/超时语义（ProviderStreamError）；
//   - 裸的 finish_reason=error（StreamAbortError，没有 error event 可判）；
//   - 未知错误文本里出现 read stream/unexpected EOF/timeout 这类断流特征。
//
// 不能把所有 status 0 的流内错误都当成抖动：provider 也用它表达
// 循环保护、内容策略、配额终止等业务错误。把它们重试十次只会把一次
// 失败放大成十分钟等待，而且每次都会带着同一段失败上下文再发一遍。
func isRetryableStreamError(err error) bool {
	if err == nil {
		return false
	}
	// 用户中断、调用方超时不是「抖动」：重开只会把用户按下的停止变成继续跑。
	// 放在显式接口之前：NetworkError 会 Unwrap 原始错误，读流时若底层是
	// context.Canceled，不能被 NetworkError.StreamRecoverable() 覆盖。
	// 流空闲超时的 Cause 刻意不进错误链（见 StreamIdleTimeoutError），
	// 因此不会被这里误判。
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// 显式声明优先：无论 true 还是 false 都是最终结论。ProviderStreamError
	// 用它把 provider 的业务停止（包括循环保护）钉成不可恢复，不能再被
	// 下面的文本兜底翻案。
	var recoverable interface{ StreamRecoverable() bool }
	if errors.As(err, &recoverable) {
		return recoverable.StreamRecoverable()
	}
	var abortErr *types.StreamAbortError
	if errors.As(err, &abortErr) {
		return true
	}
	// HTTP 级失败（401/429/5xx）已在 adapter 的 postStream 里按各自策略处理过，
	// 到这里再重开没有意义。未知的 status 0 APIError 也按 fail-closed 处理。
	if _, ok := apiStatusOf(err); ok {
		return false
	}
	return isTransientStreamFailureMessage(err.Error())
}

// isTransientStreamFailureMessage 是给「没有结构化接口的未知错误」的最后一道
// 正向证据：只有文本明确像断流时才恢复。它只服务传输层，不用于识别 provider
// 的业务错误——业务错误必须由 ProviderStreamError 显式声明。
func isTransientStreamFailureMessage(message string) bool {
	m := strings.ToLower(message)
	for _, token := range []string{
		"unexpected eof",
		"connection reset",
		"broken pipe",
		"econnreset",
		"epipe",
		"etimedout",
		"stream idle",
		"stream stalled",
		"stream interrupted",
		"timed out",
		"timeout",
	} {
		if strings.Contains(m, token) {
			return true
		}
	}
	return false
}

// streamRecoveryReason 给恢复事件一个可检索的失败类别。
func streamRecoveryReason(err error) string {
	// 声明可恢复的具体类别优先：空闲超时与「对端断开」在运维上要能分开看，
	// 前者指向网络/上游卡住，后者指向连接被切断。
	var kind interface{ StreamRecoveryKind() string }
	if errors.As(err, &kind) {
		if k := kind.StreamRecoveryKind(); k != "" {
			return k
		}
	}
	var abortErr *types.StreamAbortError
	if errors.As(err, &abortErr) {
		return "upstream_aborted"
	}
	if status, ok := apiStatusOf(err); ok && status == 0 {
		return "stream_error_payload"
	}
	return "read_stream_failed"
}

// apiStatusOf 读取错误的 HTTP 状态码。
//
// 走结构化接口而不是类型断言 model.APIError：loop 是 model 的调用方，
// 反向 import 会成环（见 model.APIError.StatusCodeValue 的注释）。
// ok=false 表示这个错误不携带状态码（连接层失败等）。
func apiStatusOf(err error) (int, bool) {
	var s interface{ StatusCodeValue() int }
	if errors.As(err, &s) {
		return s.StatusCodeValue(), true
	}
	return 0, false
}

// textCharsOf / reasonCharsOf / toolsCountOf 安全读取一次失败响应的规模。
//
// 断流时 resp 可能为 nil（连接都没建立），也可能是只吐了几个字的半截响应；
// 日志与恢复事件都要能无条件取值，不用每处再写一遍 nil 判断。
//
// 字符数必须按 rune 而非字节：payload 里的 DiscardedTextChars 会被 UI 用来
// 从消息末尾倒摘对应数量的字符，而 UI 按 rune 切（Go 的 []rune / JS 的码点）。
// 用 len() 会把一个中文字算成 3 个，界面就会多摘掉两倍的内容。
func textCharsOf(resp *ModelStepResponse) int {
	if resp == nil {
		return 0
	}
	return utf8.RuneCountInString(resp.Text)
}

func reasonCharsOf(resp *ModelStepResponse) int {
	if resp == nil {
		return 0
	}
	return utf8.RuneCountInString(resp.Reasoning)
}

func toolsCountOf(resp *ModelStepResponse) int {
	if resp == nil {
		return 0
	}
	return len(resp.ToolCalls)
}

// reactiveCompact 在超窗后压缩一次历史，返回是否成功。
//
// 顺序：先摘要压缩；没有摘要器或摘要失败时回退本地裁剪。
// 两项都失败则返回 false，由调用方把原错误交给用户。
//
// rapid refill 熔断：如果连续 3 次压缩都发生在不足 3 个工具批次之内，
// 说明上下文在被反复「压回阈值以上」，继续压只会空转，此时直接放弃。
func (l *TurnLoop) reactiveCompact(ctx context.Context, turnID string, history []types.ModelMessage, opts TurnLoopOptions) ([]types.ModelMessage, bool) {
	l.rapidRefillCount++
	if l.rapidRefillCount >= 3 && l.toolBatchSinceCompact < 3 {
		emitTurnEvent(ctx, turnID, types.EventContextCompacted, types.ContextCompactedPayload{
			Trigger: "blocked",
		})
		return nil, false
	}

	if opts.Summarizer != nil {
		operationID := fmt.Sprintf("cmp_%d", time.Now().UnixNano())
		startedAt := time.Now().UnixMilli()
		preTokens := corecontext.EstimateTokens(history)
		emitTurnEvent(ctx, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
			OperationID: operationID,
			Status:      types.ContextCompactingStarted,
			Trigger:     "reactive",
			Phase:       "reactive",
			Reason:      "provider_overflow",
			PreTokens:   preTokens,
			StartedAt:   startedAt,
		})
		// 先保留最近 1 轮（尽量少丢现场）；若已压得只剩一轮、没有可总结的轮次，
		// 再退一步连保留段一起总结。两次都要求「投影确实变小」，否则视为失败。
		var projected []types.ModelMessage
		var boundary *types.CompactBoundary
		for _, keep := range []int{1, 0} {
			o := opts.BudgetOpts
			o.KeepRecentGroups = keep
			o.KeepRecentGroupsSet = true
			o.ForceTrim = true
			// 模型已经明确报超窗：说明本地估算低估了真实占用。
			// 把目标预算按比例收紧，确保这次压缩真的让投影变小，而不是再次撞窗。
			o.MaxTokens = tightenedBudget(o.MaxTokens)
			p, b, err := corecontext.CompactWithSummary(ctx, history, o, opts.Summarizer, "reactive", "")
			if err == nil && b != nil && corecontext.EstimateTokens(p) < corecontext.EstimateTokens(history) {
				projected, boundary = p, b
				break
			}
		}
		if boundary != nil {
			l.compactBoundary = boundary
			l.toolBatchSinceCompact = 0
			l.sessionCtx.reset()
			// 压缩改写了 history 的前缀，旧锚点不再对应当前投影。
			l.resetCompactAnchor()
			// reactive 是真实用户轮里的超窗救援，补回价值最高的场景：
			// 模型正在干活、文件读到一半，此刻丢掉原文最容易诱发重读。
			projected = l.postCompactRestore(ctx, projected)
			projected = l.postCompactPlanReference(ctx, opts, projected, boundary)
			loopLog.Warn("compact.reactive.completed", "Reactive compact completed; retrying model request", logging.Fields{
				SessionID: tools.SessionFromContext(ctx),
				TurnID:    turnID,
				Status:    "completed",
				Context: map[string]any{
					"preTokens":  boundary.PreTokens,
					"postTokens": boundary.PostTokens,
					"boundaryId": boundary.ID,
				},
			})
			emitTurnEvent(ctx, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
				OperationID: operationID,
				Status:      types.ContextCompactingCompleted,
				Trigger:     "reactive",
				Phase:       "reactive",
				Reason:      "provider_overflow",
				PreTokens:   boundary.PreTokens,
				PostTokens:  boundary.PostTokens,
				BoundaryID:  boundary.ID,
				StartedAt:   startedAt,
				EndedAt:     time.Now().UnixMilli(),
			})
			emitTurnEvent(ctx, turnID, types.EventContextCompacted, types.ContextCompactedPayload{
				Trigger:    boundary.Trigger,
				PreTokens:  boundary.PreTokens,
				PostTokens: boundary.PostTokens,
			})
			return projected, true
		}
		emitTurnEvent(ctx, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
			OperationID: operationID,
			Status:      types.ContextCompactingFailed,
			Trigger:     "reactive",
			Phase:       "reactive",
			Reason:      "provider_overflow",
			PreTokens:   preTokens,
			StartedAt:   startedAt,
			EndedAt:     time.Now().UnixMilli(),
			Error:       "summary compaction failed",
		})
	}

	fallbackOpts := opts.BudgetOpts
	fallbackOpts.MaxTokens = tightenedBudget(fallbackOpts.MaxTokens)
	fallbackOpts.ForceTrim = true
	trimmed, trim, modified := corecontext.EnforceBudgetWithTrim(history, fallbackOpts)
	if !modified || trim == nil {
		return nil, false
	}
	trim.PreTokens = corecontext.EstimateTokens(history)
	l.compactBoundary = &types.CompactBoundary{
		ID:              fmt.Sprintf("cmp_%d", time.Now().UnixNano()),
		Summary:         "[System Note: Earlier conversation turns were compacted to fit the model context window. Continue from the preserved messages below.]",
		CoverFromID:     trim.DroppedFromID,
		CoverToID:       trim.DroppedToID,
		PreservedFromID: trim.KeptFromID,
		PreTokens:       trim.PreTokens,
		PostTokens:      trim.PostTokens,
		Trigger:         "reactive",
		CreatedAt:       time.Now(),
	}
	l.toolBatchSinceCompact = 0
	// 本地裁剪只丢中段、保留尾部公告；只让回复语言重新公告。
	l.sessionCtx.resetReplyLanguage()
	// 本地裁剪改写了 history 的中段，旧锚点不再对应当前投影。
	l.resetCompactAnchor()
	tools.InvalidateReadFileState(ctx)
	emitTurnEvent(ctx, turnID, types.EventContextCompacted, types.ContextCompactedPayload{
		Trigger:    "reactive",
		PreTokens:  trim.PreTokens,
		PostTokens: trim.PostTokens,
	})
	return trimmed, true
}

// tightenedBudget 在模型已报超窗时把目标预算收紧一档。
//
// 为什么不能沿用原预算：本地估算只有「字符/3」，对中文、代码和工具 JSON
// 都会低估；模型真实拒收时，用同一个预算再裁一次往往仍然超窗。
// 直接按 60% 目标压缩，才能保证这次 reactive 有实际效果。
func tightenedBudget(max int) int {
	if max <= 0 {
		return 0
	}
	target := max * 6 / 10
	// 小预算（测试或极小窗口模型）不能因为「低于 2048」就放弃收紧，
	// 否则 reactive 会在已经超窗的上下文上原样重试。
	if target < 1 {
		target = max
	}
	return target
}

// emitTurnFinished 发轮次终态事件。
//
// 用 LastTurnDetail 而不是 LastTurnUsage：adapter 需要完整的一轮事实
// （步数、工具调用、是否含估算值），重连后的快照与本地渲染用的是同一份。
// 该调用会读 usageMu，因此必须在 turnMu 内、且不与其它 usageMu 段嵌套。
func (l *TurnLoop) emitTurnFinished(ctx context.Context, turnID string, status types.TurnUsageStatus, turnErr error) {
	rec := l.LastTurnDetail(status)
	payload := types.TurnFinishedPayload{
		Status:     string(status),
		Usage:      rec.Totals(),
		Breakdown:  l.LastContextBreakdown(),
		StopReason: stopReasonOfRecord(rec),
	}
	if turnErr != nil {
		payload.ErrMessage = turnErr.Error()
		// 分类信息随事件走：远端 adapter（Bot/手机）没有错误对象，
		// 不能要求它们各自再实现一套文案分类（§10.1 A 表 #3）。
		if classify := l.optionsSnapshot().ErrorClassifier; classify != nil {
			payload.ErrTitle, payload.ErrDetail, payload.Retryable = classify(turnErr)
		}
	}
	// 轮次结算是排障的第一现场：耗时、步数、工具失败率与错误原文都落在
	// 一行里，跨会话可 grep。turn_usages 只按会话可查，不能替代全局日志。
	fields := logging.Fields{
		SessionID: tools.SessionFromContext(ctx),
		TurnID:    turnID,
		Status:    string(status),
		Duration:  time.Duration(rec.DurationMs) * time.Millisecond,
		Context: map[string]any{
			"steps":            len(rec.Steps),
			"toolCalls":        rec.ToolCalls,
			"toolErrors":       rec.ToolErrors,
			"ttftMs":           rec.TTFTMs,
			"inputTokens":      rec.InputTokens,
			"outputTokens":     rec.OutputTokens,
			"cachedTokens":     rec.CachedTokens,
			"cacheWriteTokens": rec.CacheWriteTokens,
			"totalTokens":      rec.TotalTokens,
			"contextTokens":    rec.ContextTokens,
			"estimated":        rec.Estimated,
			"errorTitle":       payload.ErrTitle,
			"retryable":        payload.Retryable,
		},
	}
	if turnErr != nil {
		loopLog.Error("turn.finished", "Turn failed", turnErr, fields)
	} else {
		loopLog.Info("turn.finished", "Turn finished", fields)
	}
	emitTurnEvent(ctx, turnID, types.EventTurnFinished, payload)
}

// stopReasonOfRecord 从最后一步的 finish_reason 推导轮次结束原因。
//
// 只区分协议层需要区分的两种「非正常收尾」：
//   - length / max_tokens：输出被截断；
//   - refusal：模型明确拒答。
//
// 其余（stop / end_turn / 未知词）返回空串，由调用方按「正常结束」处理——
// 兼容端点会自创取值，把未知词当异常会让正常轮次被误报。
func stopReasonOfRecord(rec types.TurnUsageRecord) string {
	if len(rec.Steps) == 0 {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(rec.Steps[len(rec.Steps)-1].FinishReason)) {
	case "length", "max_tokens", "max_output_tokens":
		return "max_tokens"
	case "refusal":
		return "refusal"
	}
	return ""
}

// recordStep 记录一次模型步骤的用量与归属。
//
// 供应商未返回 usage 时按历史估算补齐并标记 Estimated：统计页据此区分
// 「真实账单数据」与「估算值」，不允许两者混为一档而不标注。
// breakdown 是与该步同一次请求算出的分类占用，随步骤一起下发，
// UI 的上下文容量面板才能在 model.step 事件里同步刷新分类占比。
func (l *TurnLoop) recordStep(start time.Time, dur, ttft time.Duration, providerID, modelID string, resp *ModelStepResponse, history []types.ModelMessage, breakdown ContextBreakdown) types.StepUsage {
	if resp == nil {
		return types.StepUsage{}
	}
	step := types.StepUsage{
		StartedAt:     start,
		DurationMs:    dur.Milliseconds(),
		TTFTMs:        ttft.Milliseconds(),
		ProviderID:    providerID,
		ModelID:       modelID,
		ToolCallCount: len(resp.ToolCalls),
		FinishReason:  strings.TrimSpace(resp.FinishReason),
		Breakdown:     &breakdown,
	}
	if usage := resp.Usage; usage != nil && !usage.IsZero() {
		n := usage.Normalize()
		step.InputTokens = n.PromptTokens
		step.OutputTokens = n.CompletionTokens
		step.CachedTokens = n.CachedTokens
		step.CacheWriteTokens = n.CacheWriteTokens
		step.ContextTokens = n.PromptTokens
		step.TotalTokens = n.TotalTokens
	} else {
		// 无真实 usage：用字符启发式估算，并显式标记。
		estimated := corecontext.EstimateTokens(history)
		step.InputTokens = estimated
		step.ContextTokens = estimated
		step.TotalTokens = estimated
		step.Estimated = true
	}

	// 记录 provider usage 锚点：真实输入 + 输出，以及 assistant 消息入历史后的长度。
	// 调用点都在 assistant 消息 append 之前，因此 len(history)+1 就是锚点之后
	// 增量估算的起点（assistant 本身已计入真实 usage，不重复估算）。
	// 估算值（供应商没给 usage）不能当锚点，否则会把估算误差固化进后续判断。
	if !step.Estimated && step.ContextTokens > 0 {
		l.setCompactAnchor(step.ContextTokens+step.OutputTokens, len(history)+1, providerID+"/"+modelID)
	}

	l.usageMu.Lock()
	l.turnSteps = append(l.turnSteps, step)
	l.usageMu.Unlock()
	return step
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

	// 首字时间取本轮第一次模型请求：它最接近用户按回车后等待的那一段。
	// 第一步只出工具调用（没有正文/思考增量）时保持 0，界面不渲染，
	// 不用后续步骤的数字冒充整轮首字时间。
	if len(rec.Steps) > 0 {
		rec.TTFTMs = rec.Steps[0].TTFTMs
	}

	for _, step := range rec.Steps {
		rec.InputTokens += step.InputTokens
		rec.OutputTokens += step.OutputTokens
		rec.CachedTokens += step.CachedTokens
		rec.CacheWriteTokens += step.CacheWriteTokens
		rec.TotalTokens += step.TotalTokens
		// 上下文水位取最后一步，而不是整轮累加；多步工具调用会重发历史，
		// 累加值会越来越大，却与「当前窗口还剩多少」无关。
		rec.ContextTokens = step.ContextTokens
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

	l.resetUsage(ctx)
	l.resetTurnAdded()
	// 「相同调用+相同结果」的窗口按轮计算：用户的新输入进入后，上一轮的
	// 重复事实不再具有提醒价值（对齐原版「用户新输入进入 turn 时清空历史」）。
	l.repeatedResultGuard.Reset()
	opts := l.optionsSnapshot()
	if opts.OnTurnStart != nil {
		opts.OnTurnStart()
	}
	if opts.WorkspacePath != "" {
		ctx = tools.ContextWithWorkspace(ctx, opts.WorkspacePath)
	}
	if opts.ProjectRoot != "" {
		ctx = tools.ContextWithProjectRoot(ctx, opts.ProjectRoot)
	}
	// 本轮实际使用的模型随 ctx 下发给工具：子代理要继承「发起它的这一轮」
	// 的模型，而不是进程级全局默认。会话可能早就切到别的模型了，Agent 工具
	// 拿不到这份身份就只能回落到全局值。
	if providerID, modelID := l.ModelIdentity(); providerID != "" && modelID != "" {
		ctx = tools.ContextWithParentModel(ctx, tools.ParentModel{
			ProviderID:     providerID,
			ModelID:        modelID,
			ReasoningLevel: l.ModelReasoningLevel(),
		})
	}
	// Read 去重状态随 ctx 下发给工具：工具实例每轮被克隆，状态必须挂在
	// TurnLoop 上并在每轮入口注入，才能跨轮记住「这个文件我已经读过」。
	ctx = tools.ContextWithReadFileState(ctx, l.readFileState)
	turnStart := time.Now()

	// 轮次身份在 resetUsage 里刚生成；事件需要它来给 Seq 分轮。
	// 只有轮次生命周期事件带 TurnID，正文增量不带（它属于当前轮）。
	turnID := l.turnIDSnapshot()
	shouldRunStopHook := false
	defer func() {
		status := types.TurnUsageCompleted
		if err != nil {
			status = types.TurnUsageError
			if errors.Is(err, context.Canceled) || errors.Is(err, ErrInterrupted) {
				status = types.TurnUsageCancelled
			}
		}
		if shouldRunStopHook && opts.Hooks != nil {
			stopCtx := context.WithoutCancel(ctx)
			_, _ = opts.Hooks.Run(stopCtx, hooks.EventStop, hooks.HookPayload{
				SessionID:  tools.SessionFromContext(ctx),
				CWD:        opts.WorkspacePath,
				StopReason: string(status),
			})
		}
		l.emitTurnFinished(ctx, turnID, status, err)
	}()
	// 一轮只发一次 started。模型身份用于 adapter 渲染模型胶囊。
	modelClient, providerID, modelID := l.modelSnapshot()
	emitTurnEvent(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{
		ModelID:    modelID,
		ProviderID: providerID,
	})

	// 1. 状态机推进：Idle -> ProcessingInput
	if err := l.machine.Transition(machine.PhaseProcessingInput); err != nil {
		return history, err
	}

	userPrompt := userContent.PlainText()
	// 轮次开始也落日志：与 turn.finished 成对，进程崩溃时能看出最后跑到哪一轮。
	// inputChars 只记长度，不记正文——正文归会话库所有。
	//
	// scope 非空表示这是子智能体的 childLoop：它的 ctx 由父轮派生，turnID 也继承父轮，
	// 所以日志里若照抄父轮的 turn.started/turn.finished，会出现「同一个 turnID 有两次
	// started、两个并行 step 计数器」的假象（2026-12-01 实际排查过：一条 183 步的轮次
	// 被读成两条独立执行）。事件流没有这个问题——emitTurnEvent 早已按 scope 静默，
	// 只有日志漏了同一个守卫。
	streamScope := types.StreamScope(ctx)
	loopLog.Info("turn.started", "Turn started", logging.Fields{
		SessionID: tools.SessionFromContext(ctx),
		TurnID:    turnID,
		Status:    "started",
		Context: map[string]any{
			"providerId": providerID,
			"modelId":    modelID,
			"inputChars": len(userPrompt),
			"scope":      streamScope,
		},
	})

	// 1.5 会话与提交生命周期钩子（SessionStart / UserPromptSubmit）
	hookContexts, hookErr := l.runPreTurnHooks(ctx, opts, userPrompt, history, userContent)
	if hookErr != nil {
		_ = l.machine.Transition(machine.PhaseError)
		return history, hookErr
	}
	shouldRunStopHook = true

	// 纯图片模型（gpt-image-1 / DALL·E 等）没有对话接口：跳过记忆召回与工具循环，
	// 直接调用独立图片端点。客户端实现 ImageGenerator 才走这条分支，
	// 普通对话客户端（含「回复里附带图片」的模型）不受影响。
	if gen, ok := modelClient.(ImageGenerator); ok {
		return l.executeImageTurn(ctx, turnID, opts, providerID, modelID, userPrompt, history, gen)
	}

	// 2. 记忆两阶段检索 (Pre-turn Memory Recall)
	//
	// 会话级去重：只召回本会话尚未注入过的记忆，新命中追加到累积块。
	// 没有新命中时累积块逐字不变，系统提示词因此稳定（前缀缓存可命中）。
	var recalledBlock string
	var recalledItems []types.RecalledMemoryItem
	if opts.SemanticRecall && opts.Retriever != nil && !l.recall.exhausted() {
		// 记忆召回是内部辅助调用，剥离 TurnSink 避免选择器流式输出污染父轮正文。
		recallCtx := types.WithoutTurnSink(ctx)
		if aware, ok := opts.Retriever.(ModelAwareSessionMemoryRetriever); ok {
			// 选择器用该会话此刻的模型；记忆客户端本身仍按项目共享。
			recalled, items, _ := aware.RecallExcludingWithModel(recallCtx, userPrompt, l.recall.excludeSet(), l.GetModel())
			recalledBlock = recalled
			recalledItems = items
		} else if detailed, ok := opts.Retriever.(SessionMemoryRetriever); ok {
			recalled, items, _ := detailed.RecallExcluding(recallCtx, userPrompt, l.recall.excludeSet())
			recalledBlock = recalled
			recalledItems = items
		} else if detailed, ok := opts.Retriever.(DetailedMemoryRetriever); ok {
			recalled, items, _ := detailed.RecallDetails(recallCtx, userPrompt)
			recalledBlock = recalled
			recalledItems = items
		} else {
			recalled, files, _ := opts.Retriever.Recall(recallCtx, userPrompt)
			recalledBlock = recalled
			for _, fn := range files {
				if fn == "" {
					continue
				}
				recalledItems = append(recalledItems, types.RecalledMemoryItem{
					Filename: fn,
					Title:    strings.TrimSuffix(fn, ".md"),
				})
			}
		}
		if recalledBlock != "" && len(recalledItems) > 0 {
			// 未实现会话去重的 Retriever 也可能返回重复条目，这里再过一遍：
			// 已召回的文件名不再计入本轮，避免累积块里出现同一份正文两遍。
			recalledItems = l.recall.filterNew(recalledItems)
			l.recall.add(recalledBlock, recalledItems)
			emitTurnEvent(ctx, turnID, types.EventMemoryRecalled, types.MemoryRecalledPayload{
				Items: recalledItems,
			})
		}
	}
	// 注入的永远是累积块（本轮无新命中时保持不变）。
	memoryBlock := l.recall.block

	// 2.5 记忆索引：让模型知道「有哪些记忆存在」。
	// 索引与召回正文是两个层次：索引始终注入（语义召回关闭时它是模型主动查
	// 记忆的唯一目录），正文只在打开语义召回时按 query 精选。
	var memoryIndex string
	if opts.Retriever != nil {
		if p, ok := opts.Retriever.(MemoryIndexProvider); ok {
			memoryIndex = l.recall.memoryIndex(p)
		}
	}
	// Memory 段包含：记忆系统说明 + MEMORY.md 索引。
	// 召回正文不在这里：它属于会变化的动态上下文，统一走尾部公告，
	// 否则每召回一条新记忆都会让 system 前缀失效。
	systemMemory := corecontext.BuildMemorySection(opts.MemoryRoot, memoryIndex, "")

	// 3. 系统提示词自动装配：只放会话内不变的段。
	//
	// 项目指令、技能清单、日期、召回正文都由下面的尾部公告下发（首轮全量、
	// 之后只发变化）。它们以前拼在 system 里，任何一项变化都会让整段请求
	// 前缀失效；现在 system 在会话内逐字稳定，缓存可以持续命中。
	//
	// 压缩摘要也是 system 角色（Anthropic 只接受顶层 system），但它不是
	// 系统提示词：必须跳过它去找真正的提示词，否则压缩一次之后
	// hasSystem 恒为真，基础提示词与记忆索引永久停止注入。
	hasSystem := false
	for _, m := range history {
		if m.Role != types.RoleSystem {
			break
		}
		if !m.CompactSummary {
			hasSystem = true
			break
		}
	}
	if !hasSystem && (opts.SystemPrompt != "" || systemMemory != "") {
		sysMsg := corecontext.AssembleSystemPromptWithSections(corecontext.SystemPromptSections{
			Base:            opts.SystemPrompt,
			WorkspacePath:   opts.WorkspacePath,
			Platform:        opts.Platform,
			ShellName:       opts.ShellName,
			ShellRule:       opts.ShellRule,
			MemoryRoot:      opts.MemoryRoot,
			MemoryIndex:     memoryIndex,
			OmitCurrentDate: true,
		})
		// 系统提示词也要有 ID：压缩覆盖区间可能从 history 的第一条正文开始，
		// 没有 ID 会让边界锚点为空。
		sysMsg.ID = turnID + "_sys"
		// 摘要在前时插到摘要之后：摘要描述的是「更早的对话」，
		// 系统提示词必须比它更靠近请求尾部，否则模型会把指令读成历史的一部分。
		if len(history) > 0 && history[0].Role == types.RoleSystem {
			history = append([]types.ModelMessage{history[0], sysMsg}, history[1:]...)
		} else {
			history = append([]types.ModelMessage{sysMsg}, history...)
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
		// ID 必须在进入请求历史时就存在：压缩边界按 ID 定位覆盖区间与保留段。
		// 宿主（desktop/web/mobile）追加用户消息时也会补，这里是子代理与
		// 无宿主调用的兜底，两处都幂等。
		history = append(history, types.ModelMessage{
			ID:        turnID + "_user",
			Role:      types.RoleUser,
			Content:   userContent,
			CreatedAt: time.Now(),
		})
	}
	if len(hookContexts) > 0 {
		history = append(history, types.ModelMessage{
			ID:        turnID + "_hookctx",
			Role:      types.RoleUser,
			Content:   types.NewTextContent("[System Note: Hook context]\n" + strings.Join(hookContexts, "\n\n")),
			CreatedAt: time.Now(),
		})
	}

	// 用户用 `#sess_…` 引用了别的会话：注入一条模型可见提醒（对齐原版
	// referenced_session_context）。它必须排在「幂等追加用户消息」与 pre-turn
	// hooks 之后：提前注入会让 needAppend 失配（同一份用户内容发两遍），
	// 也会让首轮判定把 user 角色 note 当成已有历史，SessionStart 静默失效。
	if note := l.referencedSessionNote(userPrompt); note != "" {
		message := sessionReferenceNoteMessage(turnID, note)
		message.CreatedAt = time.Now()
		history = append(history, l.noteAdded(message))
	}

	// 动态上下文（项目指令 / 技能清单 / 日期 / 召回正文）以尾部公告下发：
	// 首轮全量，之后只发变化。它必须落在本轮用户消息之后：seat 在调用前已经
	// 把用户消息放进 historyBefore，落盘顺序永远是「用户消息 → turnAdded」，
	// 公告换个位置就会让下一轮的请求前缀与落盘顺序不一致。
	// 历史里已有 system（压缩后）时，Memory 说明也在公告里补发，绝不改写 history[0]。
	announceMemory := ""
	if hasSystem {
		announceMemory = systemMemory
	}
	if text := l.sessionCtx.announcements(opts, memoryBlock, announceMemory, time.Now()); text != "" {
		note := types.ModelMessage{
			Role:      types.RoleUser,
			Content:   types.NewTextContent(text),
			Synthetic: true,
			CreatedAt: time.Now(),
		}
		note = l.noteAdded(note)
		history = append(history, note)
	}

	// 记忆索引在会话内冻结（见 recallState.memoryIndex），Extraction 中途
	// 新增的记忆只作为尾部提醒告知模型：追加一条 synthetic user 消息并落盘。
	// 落盘是必须的——下一轮请求要从历史里读到同一段字节，否则这里少一条
	// 消息会让上一轮的工具结果整段落在缓存前缀之外；synthetic 不进 UI。
	if p, ok := opts.Retriever.(MemoryIndexProvider); ok {
		if delta := l.recall.indexDelta(p); delta != "" {
			note := types.ModelMessage{
				Role:      types.RoleUser,
				Content:   types.NewTextContent(delta),
				Synthetic: true,
				CreatedAt: time.Now(),
			}
			note = l.noteAdded(note)
			history = append(history, note)
		}
	}

	// 子代理类型清单作为本轮 ambient 附件注入（对齐原版 agent_listing_delta）：
	// 原版在上下文公告之后、技能公告之前把 synthetic user notice 挂到请求历史，
	// 位置在用户消息之后。这里同样必须在「幂等追加用户消息」与 pre-turn hooks
	// 之后：否则 needAppend 会失配（同一份用户内容发两遍，图片双倍计费），
	// 而 isFirstSessionTurn 会把这条 user 角色 note 当成已有历史，导致
	// SessionStart hook 永不触发。
	if opts.AgentListing != nil {
		if listing := strings.TrimSpace(opts.AgentListing()); listing != "" {
			// 只进本轮请求，不调 noteAdded：它与原版「每轮只发增量的 attachment」
			// 不同，下一轮会重新生成，落盘会让历史里累积重复清单。
			history = append(history, types.ModelMessage{
				ID:        turnID + "_agent_listing",
				Role:      types.RoleUser,
				Content:   types.NewTextContent("[System Note: " + listing + "]"),
				Synthetic: true,
				CreatedAt: time.Now(),
			})
		}
	}

	// 本会话启用了知识库时，把「有哪些库可查 + 先检索再回答 + 用 [cite:片段ID] 标注出处」
	// 作为本轮 ambient 注入：用户不必明说「用知识库」，模型也能主动检索。
	// 位置与 AgentListing 相同（幂等追加用户消息之后），标 Synthetic 只进本轮请求。
	if opts.KnowledgeGuidance != nil {
		if guidance := strings.TrimSpace(opts.KnowledgeGuidance()); guidance != "" {
			history = append(history, types.ModelMessage{
				ID:        turnID + "_knowledge",
				Role:      types.RoleUser,
				Content:   types.NewTextContent("[System Note: " + guidance + "]"),
				Synthetic: true,
				CreatedAt: time.Now(),
			})
		}
	}

	// 交互视图（Gen UI / visualize）引导：会话可视化目录 + ::visualize 指令。
	// 与知识库引导同位置、同 Synthetic 语义；WebView 不可用或 HTML 预览关闭时
	// 返回空串，整段省略（对齐原版 visualize 插件禁用时不注入的做法）。
	if opts.VisualizeGuidance != nil {
		if guidance := strings.TrimSpace(opts.VisualizeGuidance()); guidance != "" {
			history = append(history, types.ModelMessage{
				ID:        turnID + "_visualize",
				Role:      types.RoleUser,
				Content:   types.NewTextContent("[System Note: " + guidance + "]"),
				Synthetic: true,
				CreatedAt: time.Now(),
			})
		}
	}

	stepCount := 0
	// stepLimitNoticed 保证步数提醒整轮只插一次。
	stepLimitNoticed := false
	// pendingReminder 是 LoopGuard 在「工具批次执行前」产生的提醒文本。
	// 它必须等到下一个 step 的请求前才注入：本批工具结果要先回灌给模型，
	// 提醒才有可操作的上下文（原版同样在工具批次之后提醒）。
	pendingReminder := ""
	// reactiveAttempted 是「本 step 已做过一次超窗压缩重试」的闩锁。
	// 放在 step 级而不是整轮：工具批次结束后进入新 step，允许再次恢复。
	reactiveAttempted := false
	// streamRecoveryAttempts 是本 step 已用掉的流恢复次数。
	// 与 reactiveAttempted 一样是 step 级：工具批次推进到下一步后重新获得预算。
	// 断流恢复不改变请求内容（安全锚点重发同一请求），所以不需要重置历史。
	streamRecoveryAttempts := 0
	// 本轮工具快照：文件/检索/命令工具的根绑定在实例上，并行会话必须各自一份
	// （kernel-ui-decoupling-spec.md §5 方案 A）。工作区相同与否都取快照——
	// 判定「是否同工作区」会让两条路径的语义分叉，而拷贝 20 余项可以忽略。
	disallowed := append([]string(nil), opts.DisallowedTools...)
	if tools.AutomationIDFromContext(ctx) == "" {
		// CronPauseSelf 仅对定时任务执行轮可见；普通用户轮与闲时轮统一隐藏。
		disallowed = append(disallowed, "CronPauseSelf")
	}
	turnRegistry := l.registrySnapshot().For(opts.WorkspacePath).Without(disallowed...)
	// 子代理从 ctx 取父轮的工具面（含插件/MCP），再做 spec 的 allow/deny 过滤。
	ctx = tools.ContextWithRegistry(ctx, turnRegistry)
	// 按需加载的会话状态：promoted 跨轮保留（同一对话第二次提到 PDF 不该重搜一次），
	// announced 同理只公告一次。先清掉已下线插件的记录，避免重新启用后
	// 让模型拿到一个没有 schema 的名字（见 pruneRetiredTools）。
	allMetas := turnRegistry.List()
	pruneRetiredTools(allMetas, l.promotedTools, l.announcedDeferred)
	deferredNames := deferrableSet(allMetas)
	selection := selectTurnToolDefs(allMetas, opts.ToolLoading, l.promotedTools)
	toolDefs := selection.defs
	// toolSurfaceLocked 标记本轮已因 ErrLockTurnTools 锁死工具面。
	// 每步会重算 toolDefs（按需加载下提升的新工具要立刻进入请求），
	// 没有这个闩锁时重算会把「锁死」覆盖回去，产品边界失效。
	toolSurfaceLocked := false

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
				steerMsg := types.ModelMessage{
					Role:      types.RoleUser,
					Content:   sMsg,
					CreatedAt: time.Now(),
				}
				steerMsg = l.noteAdded(steerMsg)
				history = append(history, steerMsg)
			}
			l.steerMsgs = nil
		}
		l.steerMu.Unlock()

		stepCount++
		// 步数上限只是提醒阈值，不是硬停条件。
		//
		// 对齐原版 ZCode（model-anomaly-fallbacks.md:7「tool call 数量不设硬停止条件」）：
		// 探索型任务每 read/glob 都是一步，硬停会把正常的长任务判成死循环。
		// 超过阈值时往本轮请求历史里插一条模型可见提醒，轮次继续跑，
		// 直到模型自己不再请求工具。
		// 每步检查历史里是否已有提醒：压缩可能把旧提醒吸收掉（reactive compact
		// 还会用插提醒之前的基座重放），发现丢了就补回来；已有则不重复插入。
		// 只改 history，不调用 noteAdded —— 提醒属于本轮请求，
		// 落进 transcript 会让重试/分支/UI 轮次归属错位。

		// 触发上下文压缩：优先用模型摘要；摘要不可用/失败时回退到本地裁剪。
		// 两条路径都只改本轮请求历史（history），transcript 由 seat 按增量落盘。
		// 先备份压缩前的完整历史：reactive 需要基于「模型真正拒收的那份」重压，
		// 否则在已压缩的短历史上再压只会越压越大。
		l.lastRequestHistory = append([]types.ModelMessage(nil), history...)
		history = l.compactHistory(ctx, turnID, history, opts)

		// 提醒必须插在压缩之后：否则会被本次摘要吸收，模型看不到。
		if opts.MaxSteps > 0 && stepCount > opts.MaxSteps && !hasStepLimitReminder(history) {
			history = append(history, stepLimitReminderMessage(stepCount, opts.MaxSteps))
			if !stepLimitNoticed {
				// 软提醒可以因压缩被补插，但「跑到第几步才触发」只记一次，
				// 它才是判断长任务/死循环的依据。
				stepLimitNoticed = true
				loopLog.Warn("step.limit", "Step reminder threshold exceeded", logging.Fields{
					SessionID: tools.SessionFromContext(ctx),
					TurnID:    turnID,
					Status:    "waiting",
					Context: map[string]any{
						"steps":     stepCount,
						"threshold": opts.MaxSteps,
					},
				})
			}
		}
		if pendingReminder != "" {
			history = append(history, loopGuardReminderMessage(pendingReminder))
			pendingReminder = ""
		}
		// 后台命令终态通知：只在请求前注入短文本（任务 ID/状态/输出路径），
		// 完整输出留在文件里由模型按需 Read。与 steer 一样落盘，
		// 避免下一次请求的前缀与本次不一致而击穿 prompt 缓存。
		if opts.BackgroundTasks != nil {
			for _, note := range opts.BackgroundTasks.DrainBackgroundNotifications(
				tools.SessionFromContext(ctx), opts.WorkspacePath,
			) {
				msg := types.ModelMessage{
					Role:      types.RoleUser,
					Content:   types.NewTextContent(note),
					Synthetic: true,
					CreatedAt: time.Now(),
				}
				msg = l.noteAdded(msg)
				history = append(history, msg)
			}
		}
		// 按需加载公告：模型唯一能知道「这些工具存在、但 schema 未加载」的渠道。
		// 只在有新出现的延迟工具时插入一次，已有记录的不重复（每轮重播会把
		// 提醒本身变成上下文噪声），已提升的也不再公告（下一步就能直接调用）。
		// 工具面每步重算：本步之前若有 ToolSearch 提升，新工具必须立刻进入
		// 请求，否则模型要再搜一次才能调用。
		if opts.ToolLoading == ToolLoadingDefer && !toolSurfaceLocked {
			selection = selectTurnToolDefs(allMetas, opts.ToolLoading, l.promotedTools)
			toolDefs = selection.defs
			if announcement, fresh := deferredAnnouncement(selection.deferred, l.promotedTools, l.announcedDeferred); announcement != "" {
				history = append(history, loopGuardReminderMessage(announcement))
				for _, name := range fresh {
					l.announcedDeferred[name] = true
				}
			}
		}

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
		// 首字时间：装饰 ctx 里的 TurnSink 观测第一个正文/思考增量自动到达的时刻。
		// 不改三个协议实现——sink 是它们的共同出口，TTFT 与协议无关。
		// 只看 text/reasoning：tool.start 要等整段响应解析完才发，算进去会把
		// 「生成完整工具调用 JSON 的时间」误报成首字时间。
		var firstToken firstTokenMark
		callCtx := withFirstTokenSink(ctx, &firstToken)
		// 重复循环检测只装在本轮模型请求上：观测器按请求创建，
		// 内部辅助调用（记忆召回/提炼、标题）与子代理各有自己的 ctx/循环，
		// 不会共享这个窗口，也不会被本轮的预算影响。
		if observer := l.repetitionGuard.BeginRequest(); observer != nil {
			callCtx = types.WithRepetitionObserver(callCtx, observer)
		}
		// preflight 输出上限：provider 的 context window 是 input + output 共享，
		// 按「窗口 − 当前估算占用 − 1000」收缩 max_tokens，避免输入+输出越窗后
		// 被上游截断成空回复（按剩余窗口收缩）。
		if window := opts.BudgetOpts.ContextWindow; window > 0 {
			used, _ := l.estimatedInputTokens(history, providerID, modelID)
			if available := window - used - 1000; available > 0 {
				callCtx = types.WithMaxOutputTokens(callCtx, available)
			}
		}
		resp, err := client.Chat(callCtx, history, toolDefs)
		stepDuration := time.Since(stepStart)
		if err == nil {
			// 一步正常结束：重发预算按请求链计，清零（对齐原版
			// completeRepetitionGuardStep）。
			l.repetitionGuard.Reset()
		}
		if err != nil && isContextOverflowError(err) && !reactiveAttempted {
			// Reactive compact：模型明确报「上下文超窗」时，压缩一次并重放当前 step。
			// 每个 step 只试一次；压缩后再失败就返回原错误，避免无限重试。
			reactiveAttempted = true
			// 用真正发给模型的那份历史压缩（预压缩可能已把它缩小，但那不是失败原因）。
			base := l.lastRequestHistory
			if len(base) == 0 {
				base = history
			}
			if compacted, ok := l.reactiveCompact(ctx, turnID, base, opts); ok {
				history = compacted
				// 不追加任何消息，直接重放本 step。
				// 状态机不允许 awaiting_model_response 直接回 processing_input，
				// 先按「错误后自愈」的既有路径回 Idle，再重新进入。
				_ = l.machine.Transition(machine.PhaseError)
				l.machine.Reset()
				if err := l.machine.Transition(machine.PhaseProcessingInput); err != nil {
					return history, err
				}
				// 步数提醒由下一轮「历史里是否已有」的检查负责补回：
				// 压缩基座取自 lastRequestHistory，提醒可能被丢掉。
				stepCount--
				continue
			}
		}
		// 流中途断线恢复（对齐原版 streaming-recovery.ts）。
		//
		// 为什么必须有：adapter 的 postStream 只覆盖「尚未开始读流」阶段。
		// 200 已返回、正文开始流式输出之后，任何一次读失败（unexpected EOF /
		// incomplete_response / 上游用 finish_reason=error 收尾）都不在它的重试
		// 范围内，改造前会直接结束整轮——用户在长任务里看到的就是「跑着跑着自动停了」。
		//
		// 安全锚点：只丢弃**尚未提交**的助手尾巴。已回灌的工具结果与更早的完整
		// 轮次都已在 history 里，本步的 resp 还没有写进 history（写历史在下面的
		// 致命分支里），所以直接重发同一个请求就是安全的——不需要回滚历史。
		if err != nil && streamRecoveryAttempts < streamRecoveryMaxAttempts &&
			isRetryableStreamError(err) && !isContextOverflowError(err) {
			streamRecoveryAttempts++
			// 重复循环是「主动中断的流」：与断流共用同一条恢复路径
			// （丢弃未提交尾巴、从安全锚点原样重发），但额外发一条异常事件
			// 并占用独立的重发预算。用尽预算后 BeginRequest 返回 nil，
			// 该请求不再检测、按原样走完，不会无限截断重发。
			if repErr, ok := types.AsModelRepetitionLoopError(err); ok {
				resend := l.repetitionGuard.RecordResend()
				emitTurnEvent(ctx, turnID, types.EventModelAnomalyWarning, types.ModelAnomalyWarningPayload{
					Category:        "repetition_loop",
					Severity:        "warning",
					ObservedCount:   resend,
					ToolName:        repErr.Detection.ToolName,
					WarningInjected: false,
				})
				loopLog.Log(logging.LevelWarn, "model.repetition_loop",
					"Model output degenerated into a repetition loop; re-issuing the request", err, logging.Fields{
						SessionID: tools.SessionFromContext(ctx),
						TurnID:    turnID,
						Status:    "waiting",
						Duration:  stepDuration,
						Context: map[string]any{
							"providerId":       providerID,
							"modelId":          modelID,
							"step":             stepCount,
							"resendNumber":     resend,
							"detectionKind":    repErr.Detection.Kind,
							"stream":           string(repErr.Detection.Stream),
							"compressionRatio": repErr.Detection.CompressionRatio,
							"generatedChars":   repErr.Detection.GeneratedChars,
							"toolName":         repErr.Detection.ToolName,
							"unitPreview":      repErr.Detection.UnitPreview,
						},
					})
			}
			// 先撕掉界面上已画出的半截输出：新流会从头开始吐，
			// 不丢弃就会出现「断掉的前半段 + 重来的完整内容」拼接。
			// 事件必须在重发请求**之前**发出，否则新增量会先到达。
			emitTurnEvent(ctx, turnID, types.EventRetrying, types.RetryingPayload{
				Kind:        "stream_recovery",
				Attempt:     streamRecoveryAttempts,
				MaxAttempts: streamRecoveryMaxAttempts,
				Reason:      streamRecoveryReason(err),
			})
			emitTurnEvent(ctx, turnID, types.EventStreamDiscarded, types.StreamDiscardedPayload{
				Step:                    stepCount,
				Attempt:                 streamRecoveryAttempts,
				MaxAttempts:             streamRecoveryMaxAttempts,
				DiscardedTextChars:      textCharsOf(resp),
				DiscardedReasoningChars: reasonCharsOf(resp),
				Reason:                  streamRecoveryReason(err),
			})
			loopLog.Log(logging.LevelWarn, "model.stream.recovery", "Recovering model stream from a partial failure", err, logging.Fields{
				SessionID: tools.SessionFromContext(ctx),
				TurnID:    turnID,
				Status:    "waiting",
				Duration:  stepDuration,
				Context: map[string]any{
					"providerId":         providerID,
					"modelId":            modelID,
					"step":               stepCount,
					"attempt":            streamRecoveryAttempts,
					"maxAttempts":        streamRecoveryMaxAttempts,
					"discardedChars":     textCharsOf(resp) + reasonCharsOf(resp),
					"discardedToolCalls": toolsCountOf(resp),
					"reason":             streamRecoveryReason(err),
				},
			})
			// 状态机不允许 awaiting_model_response 直接回 processing_input，
			// 沿用 reactive compact 的「错误后自愈」路径：回 Idle 再重新进入。
			_ = l.machine.Transition(machine.PhaseError)
			l.machine.Reset()
			if terr := l.machine.Transition(machine.PhaseProcessingInput); terr != nil {
				return history, terr
			}
			stepCount--
			continue
		}
		if err != nil {
			_ = l.machine.Transition(machine.PhaseError)
			// 流式中异常停止或被用户中断：已收到的文本与工具调用仍追加至历史，
			// 避免丢弃半轮输出导致退出后历史丢失。Incomplete 让它只进 transcript/UI，
			// 下一次模型请求的投影会把它排除，避免半截推理变成下一轮的上下文毒药。
			if resp != nil && (resp.Text != "" || resp.Reasoning != "" || len(resp.ToolCalls) > 0) {
				assistantMsg := types.ModelMessage{
					Role:       types.RoleAssistant,
					Content:    types.NewTextContent(resp.Text),
					ToolCalls:  resp.ToolCalls,
					Reasoning:  resp.Reasoning,
					ProviderID: providerID,
					ModelID:    modelID,
					Incomplete: true,
					DurationMs: time.Since(turnStart).Milliseconds(),
					CreatedAt:  time.Now(),
				}
				assistantMsg = l.noteAdded(assistantMsg)
				history = append(history, assistantMsg)
			}
			// 模型请求失败/被打断都要留证据：重试次数、耗时与错误原文只在
			// 这里能看到，UI 只显示分类后的文案。
			event, status := "model.request.failed", "failed"
			level := logging.LevelError
			if errors.Is(err, context.Canceled) || errors.Is(err, ErrInterrupted) {
				event, status = "model.request.cancelled", "cancelled"
				level = logging.LevelWarn
			}
			loopLog.Log(level, event, "Model request ended with error", err, logging.Fields{
				SessionID: tools.SessionFromContext(ctx),
				TurnID:    turnID,
				Status:    status,
				Duration:  stepDuration,
				Context: map[string]any{
					"providerId": providerID,
					"modelId":    modelID,
					"step":       stepCount,
				},
			})
			return history, fmt.Errorf("model chat failed: %w", interruptErr(err))
		}
		// 2xx 但上游用失败语义收尾（finish_reason=error / content_filter / refusal）：
		// 即使已经收到半轮思考或正文，也不能当成功轮次结束。曾经的现场是网关把
		// 超过生成时限的流补了一个 finish_reason=error，界面上只留下「已工作
		// 7 分 54 秒」和半截思考、没有任何错误卡片，用户看起来像卡死。
		if resp != nil {
			if reason := abnormalFinishReason(resp); reason != "" {
				_ = l.machine.Transition(machine.PhaseError)
				// 半轮输出仍进历史：与网络中断路径一致，用户能看到模型想到/写到了哪里。
				// Incomplete 让它只进 transcript/UI，请求投影不会再回放这段失败推理。
				if resp.Text != "" || resp.Reasoning != "" || len(resp.ToolCalls) > 0 {
					assistantMsg := types.ModelMessage{
						Role:       types.RoleAssistant,
						Content:    types.NewTextContent(resp.Text),
						ToolCalls:  resp.ToolCalls,
						Reasoning:  resp.Reasoning,
						ProviderID: providerID,
						ModelID:    modelID,
						Incomplete: true,
						DurationMs: time.Since(turnStart).Milliseconds(),
						CreatedAt:  time.Now(),
					}
					assistantMsg = l.noteAdded(assistantMsg)
					history = append(history, assistantMsg)
				}
				abortErr := &types.StreamAbortError{ProviderID: providerID, FinishReason: resp.FinishReason}
				loopLog.Log(logging.LevelWarn, "model.response.aborted", "Model stream ended with a failed finish reason", abortErr, logging.Fields{
					SessionID: tools.SessionFromContext(ctx),
					TurnID:    turnID,
					Status:    "failed",
					Duration:  stepDuration,
					Context: map[string]any{
						"providerId":   providerID,
						"modelId":      modelID,
						"step":         stepCount,
						"finishReason": resp.FinishReason,
						"textChars":    len(resp.Text),
						"reasonChars":  len(resp.Reasoning),
						"toolCalls":    len(resp.ToolCalls),
					},
				})
				return history, abortErr
			}
		}
		// 2xx 但没有正文、工具调用和 usage：供应商可能返回了空 choices，
		// 或把错误写进了一个当前协议不认识的字段。不能把它当成功收尾，
		// 否则 UI 只留下一轮空白，用户无法排查。保留 finish_reason 作为证据。
		// 图片也是有效产出：纯图片回复（没有正文/tool call）不能判成空响应。
		if resp != nil && strings.TrimSpace(resp.Text) == "" && strings.TrimSpace(resp.Reasoning) == "" &&
			len(resp.ToolCalls) == 0 && len(resp.Images) == 0 && resp.Usage == nil {
			_ = l.machine.Transition(machine.PhaseError)
			reason := "模型返回了空响应（没有正文、工具调用或用量）"
			if trimmed := strings.TrimSpace(resp.FinishReason); trimmed != "" {
				reason += "；finish_reason=" + trimmed
			}
			loopLog.Log(logging.LevelWarn, "model.response.empty", "Model returned an empty response", nil, logging.Fields{
				SessionID: tools.SessionFromContext(ctx),
				TurnID:    turnID,
				Status:    "failed",
				Duration:  stepDuration,
				Context: map[string]any{
					"providerId":   providerID,
					"modelId":      modelID,
					"step":         stepCount,
					"finishReason": resp.FinishReason,
				},
			})
			return history, fmt.Errorf("%s", reason)
		}
		l.recordUsage(resp.Usage)
		breakdown := computeContextBreakdown(requestHistoryForBreakdown(client, history), toolDefs, opts, resp.Usage)
		l.setBreakdown(breakdown)
		step := l.recordStep(stepStart, stepDuration, firstToken.duration(stepStart), providerID, modelID, resp, history, breakdown)
		// 逐次调用结算先于整轮结算发出：调用轨迹在轮次运行中就能显示
		// IN/OUT、模型与真实耗时，而不是等 turn.finished 才有数字。
		emitTurnEvent(ctx, turnID, types.EventModelStep, step)
		// 模型请求结算落日志：耗时/首字/用量/重试后成败，排查 400/429 与
		// 「模型轮次很慢」时不必再临时加 print。
		loopLog.Info("model.request.completed", "Model request completed", logging.Fields{
			SessionID: tools.SessionFromContext(ctx),
			TurnID:    turnID,
			Status:    "completed",
			Duration:  time.Duration(step.DurationMs) * time.Millisecond,
			Context: map[string]any{
				"providerId":       step.ProviderID,
				"modelId":          step.ModelID,
				"step":             stepCount,
				"ttftMs":           step.TTFTMs,
				"inputTokens":      step.InputTokens,
				"outputTokens":     step.OutputTokens,
				"cachedTokens":     step.CachedTokens,
				"cacheWriteTokens": step.CacheWriteTokens,
				"contextTokens":    step.ContextTokens,
				"totalTokens":      step.TotalTokens,
				"toolCallCount":    step.ToolCallCount,
				"estimated":        step.Estimated,
				"finishReason":     resp.FinishReason,
			},
		})

		// 重复调用只提醒、不熔断。
		//
		// 对齐原版 ZCode（model-anomaly-fallbacks.md §四「只给模型警告，不因为重复本身硬停」）：
		// 探索任务里重读同一个文件是正常行为，熔断会把「模型正在自纠偏」误判成死循环。
		// 提醒在这里产生、在下一个 step 的请求前注入（pendingReminder），
		// 保证本批工具结果已经回灌，模型能看到可操作的新信息。
		if len(resp.ToolCalls) > 0 {
			if reason := l.loopGuard.RecordAndCheck(resp.ToolCalls); reason != "" {
				pendingReminder = appendReminder(pendingReminder, reason)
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

		// 引用角标单独成事件：它需要插进已经流式画出的正文里，
		// 与正文增量同通道会让 adapter 分不清「这段文字」还是「这段的角标」。
		if len(resp.Citations) > 0 {
			emitTurnEvent(ctx, turnID, types.EventCitations, types.CitationsPayload{
				Step:      stepCount,
				Citations: resp.Citations,
			})
		}

		// 没有工具调用 -> 轮次终结
		if len(resp.ToolCalls) == 0 {
			assistantMsg := types.ModelMessage{
				Role: types.RoleAssistant,
				Content: types.ModelMessageContent{
					IsText: true,
					Text:   resp.Text,
				},
				Artifacts:  persistGeneratedImages(ctx, resp.Images),
				Reasoning:  resp.Reasoning,
				Citations:  resp.Citations,
				ProviderID: providerID,
				ModelID:    modelID,
				DurationMs: time.Since(turnStart).Milliseconds(),
				CreatedAt:  time.Now(),
			}
			assistantMsg = l.noteAdded(assistantMsg)
			history = append(history, assistantMsg)
			return l.completeTurn(ctx, history, opts)
		}

		// 有工具调用 -> 组装 Assistant ToolCalls 消息先进入历史
		assistantMsg := types.ModelMessage{
			Role: types.RoleAssistant,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   resp.Text,
			},
			ToolCalls: resp.ToolCalls,
			// 中途步骤也可能先出图再继续调工具；图片同样挂在这条 assistant 上，
			// 不能等最终轮才收，否则多步任务的图片会丢。
			Artifacts:  persistGeneratedImages(ctx, resp.Images),
			Reasoning:  resp.Reasoning,
			Citations:  resp.Citations,
			ProviderID: providerID,
			ModelID:    modelID,
			DurationMs: stepDuration.Milliseconds(),
			CreatedAt:  time.Now(),
		}
		assistantMsg = l.noteAdded(assistantMsg)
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
			// Provider 端已执行的服务端工具：start 由模型客户端在流式过程中
			// 上报（EventProviderToolStart）——那时正文还没开始，卡片才会排在
			// 正文之前；这里再发一次会建出第二张卡。end 仍走 appendToolBatch，
			// 它同时负责写 tool 结果与统计（铁律 2 的闭合点）。
			providerExecuted := c.ProviderExecuted != nil && *c.ProviderExecuted
			if providerExecuted {
				continue
			}
			// 逐条 started 只在 debug 打开：一批只读工具会瞬间刷出十几条，
			// 默认 info 下用 completed 的 duration 就足以定位慢调用。
			loopLog.Debug("tool.call.started", "Tool call started", logging.Fields{
				SessionID:  tools.SessionFromContext(ctx),
				TurnID:     turnID,
				ToolCallID: c.ID,
				Status:     "started",
				Context: map[string]any{
					"toolName": c.Name,
					"step":     stepCount,
				},
			})
			if opts.OnToolStart != nil {
				opts.OnToolStart(ToolEvent{
					Step:   stepCount,
					CallID: c.ID,
					Name:   c.Name,
					Input:  string(c.Input),
				})
			}
			emitTurnEvent(ctx, turnID, types.EventToolStart, types.ToolStartPayload{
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
			// Provider 端已执行的调用（服务端联网、出图）不需要客户端执行：
			// 直接按「已结算」填结果，输出文本由模型客户端按本地工具的
			// 同一份契约生成，卡片渲染因此零改动。
			if c.ProviderExecuted != nil && *c.ProviderExecuted {
				results[i] = scheduler.ExecutionResult{
					ToolCallID: c.ID,
					ToolName:   c.Name,
					Output:     c.ProviderOutput,
				}
				continue
			}
			// 工具面已锁死（ErrLockTurnTools）时，任何工具调用都必须拒绝：
			// 本轮只允许一次纯文本答复，不能让模型通过「先 ToolSearch 再调用」
			// 或者碰巧已提升的工具绕过这条产品边界。
			if toolSurfaceLocked {
				results[i] = scheduler.ExecutionResult{
					ToolCallID: c.ID,
					ToolName:   c.Name,
					Output:     "本轮工具面已锁定：该操作触发了不可恢复的产品边界，请直接用文字回复用户。",
					Error:      fmt.Errorf("tool surface locked"),
				}
				continue
			}
			// 按需加载的拦截：模型可能从公告里知道名字就直接调用，但请求里
			// 没有该工具的 schema。这时必须拒绝并把「先 ToolSearch」写进结果，
			// 否则上游会按缺失参数报校验错误，模型会误以为工具坏了并反复重试。
			if reason, deferred := deferredCallRejection(c.Name, deferredNames, l.promotedTools); deferred {
				results[i] = scheduler.ExecutionResult{
					ToolCallID: c.ID,
					ToolName:   c.Name,
					Output:     reason,
					Error:      fmt.Errorf("deferred tool: %s", reason),
				}
				continue
			}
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
		// 把「当前模型能否看图」交给工具：read 命中图片时要据此决定
		// 是否声明「你看不到这张图」，而不是让模型凭一句「已读取图片」瞎编。
		toolCtx := tools.ContextWithVision(ctx, l.VisionEnabled(opts))
		execResults, schedErr := l.scheduler.ExecuteCallsWith(toolCtx, turnRegistry, allowedCalls)
		if len(execResults) != len(allowedCalls) {
			execResults = fillInterruptedResults(ctx, allowedCalls, execResults, schedErr)
		}
		for j, res := range execResults {
			results[allowedIndex[j]] = res
		}
		// 先写 ToolResult 再返回错误：中断/失败也要让历史保持闭合，
		// 否则下一条用户消息会带着悬空 ToolCall 发给模型。
		l.appendToolBatch(ctx, turnID, &history, opts, stepCount, resp.ToolCalls, results)
		// ToolSearch 成功执行后把本次命中的工具标记为「已提升」：
		// 下一步它们会作为完整定义进入请求，模型按名字直接调用即可。
		if opts.ToolLoading == ToolLoadingDefer {
			l.promoteToolResults(results)
		}
		for _, res := range results {
			if errors.Is(res.Error, tools.ErrLockTurnTools) {
				// 命中不可恢复产品边界（如 20 条上限）：锁定后续工具面，只允许一次纯文本答复。
				//
				// 必须按**注册表全量**锁，而不是本轮 toolDefs：按需加载下 toolDefs
				// 只是可见子集，用它锁定会留下大量仍可执行但不再声明的工具。
				turnRegistry = turnRegistry.Without(toolNamesOfDefs(allMetas)...)
				toolDefs = nil
				toolSurfaceLocked = true
				break
			}
		}
		if schedErr != nil {
			_ = l.machine.Transition(machine.PhaseError)
			return history, fmt.Errorf("tool scheduler execution failed: %w", interruptErr(schedErr))
		}

		// 工具结果要求「结果闭合后结束本轮」：显式忽略计划审批走这里。
		// appendToolBatch 已把所有 ToolResult 写进历史（铁律 2），因此可以安全
		// 收尾；不继续请求模型，避免它凭空猜用户想要什么（对齐原版
		// turnControl.stopTurnAfterResult）。
		for _, res := range results {
			if errors.Is(res.Error, tools.ErrStopTurn) {
				if err := l.machine.Transition(machine.PhaseAggregatingResults); err != nil {
					return history, err
				}
				return l.completeTurn(ctx, history, opts)
			}
		}

		// §4.3：相同调用拿到相同结果 → 只提醒、不中断。
		//
		// 必须在工具**结算之后**判定：少了「结果」这一维，就退化成 §4.1 的
		// 连续 streak——参数相同、结果一直在变的轮询会被误伤。同一批次里
		// 相同的调用只算一次；轮询类工具由 guard 内部豁免。
		settledCalls := make([]corecontext.SettledToolCall, 0, len(results))
		for i, res := range results {
			settledCalls = append(settledCalls, corecontext.SettledToolCall{
				ToolCallID: res.ToolCallID,
				ToolName:   resp.ToolCalls[i].Name,
				Input:      resp.ToolCalls[i].Input,
				Result:     res.Output,
			})
		}
		for _, warning := range l.repeatedResultGuard.Observe(settledCalls) {
			emitTurnEvent(ctx, turnID, types.EventModelAnomalyWarning, types.ModelAnomalyWarningPayload{
				Category:        "repeated_tool_result",
				Severity:        "warning",
				ObservedCount:   warning.ObservedCount,
				Threshold:       warning.Threshold,
				ToolCallID:      warning.ToolCallID,
				ToolName:        warning.ToolName,
				WarningInjected: warning.WarningInjected,
			})
			if warning.WarningInjected {
				pendingReminder = appendReminder(pendingReminder, repeatedToolResultReminder(warning.ToolName))
			}
		}

		// 全部调用都是 Provider 端已执行的服务端工具：模型在同一次响应里
		// 既完成了检索也给出了正文，没有「等客户端回灌结果再继续」的下一步。
		// 再发一次请求只会让模型重复回答（并再付一次搜索费）。
		//
		// 必须先经 AggregatingResults 再到 Completing：状态机的合法路径是
		// executing_tools → aggregating_results → completing，直接跳到
		// completing 会被拒绝（线上表现：本轮执行失败 + invalid turn phase
		// transition from "executing_tools" to "completing"）。
		if allProviderExecuted(resp.ToolCalls) {
			if err := l.machine.Transition(machine.PhaseAggregatingResults); err != nil {
				return history, err
			}
			return l.completeTurn(ctx, history, opts)
		}

		// 状态机流转到聚合结果，随后进入下一轮输入处理
		if err := l.machine.Transition(machine.PhaseAggregatingResults); err != nil {
			return history, err
		}
		if err := l.machine.Transition(machine.PhaseProcessingInput); err != nil {
			return history, err
		}
		// 工具批次结束 = 这一 step 收尾，下一个 step 重新获得一次 reactive 机会。
		reactiveAttempted = false
		l.toolBatchSinceCompact++
	}
}

// completeTurn 是本轮的正常收尾：状态机流转 + 异步记忆提炼。
//
// 两条路径共用：模型直接给出正文（无工具调用），以及全部工具调用都由
// Provider 端执行完毕（服务端联网/出图）。两处的「本轮结束」语义完全相同，
// 复制一份会让记忆提炼在新增路径上被漏掉。
func (l *TurnLoop) completeTurn(ctx context.Context, history []types.ModelMessage, opts TurnLoopOptions) ([]types.ModelMessage, error) {
	if err := l.machine.Transition(machine.PhaseCompleting); err != nil {
		return history, err
	}
	_ = l.machine.Transition(machine.PhaseIdle)

	// 触发异步记忆提炼沉淀 (Post-turn Memory Distillation)
	if opts.Extractor != nil {
		// 会话模型可能已被 PrepareRunner 切成另一家供应商：提炼要用
		// 本轮真正跑过的客户端，否则会向全局模型白发一次请求。
		if aware, ok := opts.Extractor.(ModelAwareMemoryExtractor); ok {
			aware.TriggerAsyncWithModel(history, l.GetModel())
		} else {
			opts.Extractor.TriggerAsync(history)
		}
	}
	return history, nil
}

// allProviderExecuted 判断这批调用是否全部由 Provider 端执行完毕。
func allProviderExecuted(calls []types.ModelToolCall) bool {
	if len(calls) == 0 {
		return false
	}
	for _, c := range calls {
		if c.ProviderExecuted == nil || !*c.ProviderExecuted {
			return false
		}
	}
	return true
}

// stepLimitReminderMarker 是步数提醒的稳定文本标记，测试与补插逻辑都依赖它。
// 改文案必须同步 internal/core/loop/step_limit_test.go 的断言。
const stepLimitReminderMarker = "configured step reminder threshold"

// hasStepLimitReminder 判断本轮请求历史里是否已经带着步数提醒。
//
// 用 Synthetic 一起判定：真实用户消息即使复述了这段文案，也不应该让宿主
// 误以为提醒已经插过。
func hasStepLimitReminder(history []types.ModelMessage) bool {
	for _, msg := range history {
		if msg.Role == types.RoleUser && msg.Synthetic &&
			strings.Contains(msg.Content.PlainText(), stepLimitReminderMarker) {
			return true
		}
	}
	return false
}

// stepLimitReminderMessage 构造步数软提醒。
//
// 为什么用 RoleUser：RoleSystem 会被 Anthropic 适配器提升到请求顶层 system 字段
// （internal/model/anthropic.go），位置语义丢失且破坏 prompt cache 前缀；
// RoleUser + 固定文本前缀是与既有 compact「[System Note: ...]」一致的做法。
// 文本里的 stepLimitReminderMarker 是补插判定与测试用的稳定标记，改文案必须
// 同步更新该常量。
func stepLimitReminderMessage(stepCount, maxSteps int) types.ModelMessage {
	return types.ModelMessage{
		Role: types.RoleUser,
		Content: types.NewTextContent(fmt.Sprintf(
			"[System Note: You have passed the configured step reminder threshold (%d steps, limiter not enforced). "+
				"This is a reminder, not a hard limit — keep working if the task still needs it. "+
				"If you are going in circles, narrow the scope, summarize what you have, or report the blocker to the user.]",
			maxSteps,
		)),
		// Synthetic：宿主注入的模型可见提醒，不是用户真实输入。
		// 主会话不落 transcript，但子代理终态 Finish 会写全量 history；
		// 不标记会让子代理详情出现一条伪造用户气泡。
		Synthetic: true,
		CreatedAt: time.Now(),
	}
}

// loopGuardReminderMessage 构造重复调用提醒。
func loopGuardReminderMessage(reason string) types.ModelMessage {
	return types.ModelMessage{
		Role:      types.RoleUser,
		Content:   types.NewTextContent("[System Note: " + reason + "]"),
		Synthetic: true,
		CreatedAt: time.Now(),
	}
}

// repeatedToolResultReminder 构造「相同调用拿到相同结果」的提醒正文（§4.3）。
//
// 文案与原版逐字一致：它只在模型可见的 system note 里出现，不改变工具契约。
func repeatedToolResultReminder(toolName string) string {
	return fmt.Sprintf(
		"You just called %s with exactly the same input as an earlier call in this turn, and got exactly the same result.\n"+
			"Repeating it will not change the outcome. If you are deliberately waiting for something to change, that is fine; otherwise, use the existing result and take a different next step.",
		toolName,
	)
}

// appendReminder 把一条提醒并入待注入队列。
//
// 一个 step 可能同时命中多条规则（§4.1 连续相同调用、§4.3 相同结果），
// 直接覆盖会让后一条把前一条吞掉。
func appendReminder(existing, add string) string {
	switch {
	case add == "":
		return existing
	case existing == "":
		return add
	default:
		return existing + "\n" + add
	}
}

// runPreTurnHooks 在轮次正式开始前运行 SessionStart（仅首轮）与 UserPromptSubmit 钩子。
// UserPromptSubmit 返回 deny 时阻断本轮；additionalContext 会作为本轮上下文注入给模型。
func (l *TurnLoop) runPreTurnHooks(
	ctx context.Context,
	opts TurnLoopOptions,
	userPrompt string,
	history []types.ModelMessage,
	userContent types.ModelMessageContent,
) ([]string, error) {
	if opts.Hooks == nil {
		return nil, nil
	}
	sessionID := tools.SessionFromContext(ctx)
	var contexts []string

	if l.shouldFireSessionStart(sessionID, history, userContent) {
		dec, _ := opts.Hooks.Run(ctx, hooks.EventSessionStart, hooks.HookPayload{
			SessionID: sessionID,
			CWD:       opts.WorkspacePath,
		})
		if dec != nil && strings.TrimSpace(dec.AdditionalContext) != "" {
			contexts = append(contexts, strings.TrimSpace(dec.AdditionalContext))
		}
	}

	dec, _ := opts.Hooks.Run(ctx, hooks.EventUserPromptSubmit, hooks.HookPayload{
		SessionID: sessionID,
		CWD:       opts.WorkspacePath,
		Prompt:    userPrompt,
	})
	if dec != nil {
		if dec.Decision == "deny" {
			reason := strings.TrimSpace(dec.Reason)
			if reason == "" {
				reason = "blocked by UserPromptSubmit hook"
			}
			return nil, fmt.Errorf("blocked by UserPromptSubmit hook: %s", reason)
		}
		if strings.TrimSpace(dec.AdditionalContext) != "" {
			contexts = append(contexts, strings.TrimSpace(dec.AdditionalContext))
		}
	}
	return contexts, nil
}

func (l *TurnLoop) shouldFireSessionStart(sessionID string, history []types.ModelMessage, userContent types.ModelMessageContent) bool {
	if !isFirstSessionTurn(history, userContent) {
		return false
	}
	if sessionID != "" {
		if l.lastHookSessionID == sessionID {
			return false
		}
		l.lastHookSessionID = sessionID
		return true
	}
	if l.sessionStarted {
		return false
	}
	l.sessionStarted = true
	return true
}

func isFirstSessionTurn(history []types.ModelMessage, userContent types.ModelMessageContent) bool {
	prior := history
	if len(prior) > 0 {
		last := prior[len(prior)-1]
		if last.Role == types.RoleUser && types.EqualContent(last.Content, userContent) {
			prior = prior[:len(prior)-1]
		}
	}
	for _, m := range prior {
		if m.Role == types.RoleUser || m.Role == types.RoleAssistant {
			return false
		}
	}
	return true
}

// optionsSnapshot 在一次轮次开始时复制配置，避免执行中途被 setter 改写。
func (l *TurnLoop) optionsSnapshot() TurnLoopOptions {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.opts
}

// Running 报告当前是否存在可接受 steer 的活跃轮次。
//
// 判定口径与 Steer 一致：Idle / Error / Completing 都不接受引导。
// 子代理宿主在投递运行中消息前用它等待「轮次真正开始」——ExecuteTurnWithContent
// 在进入运行态之前会清空 steer 队列，不等待就投会静默丢失。
func (l *TurnLoop) Running() bool {
	l.stateMu.RLock()
	phase := l.machine.Phase()
	l.stateMu.RUnlock()

	switch phase {
	case machine.PhaseIdle, machine.PhaseError, machine.PhaseCompleting:
		return false
	}
	return true
}

// Steer 向正在执行中的轮次注入实时引导（用户消息）。
// 若当前非运行阶段返回错误；若正在运行则加入 steer 队列，在下一步开始前追加到会话历史。
func (l *TurnLoop) Steer(content types.ModelMessageContent) error {
	if !l.Running() {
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
		// 服务端内置工具由上游执行完毕，客户端既没有它的元数据也不该向用户
		// 弹审批：对一次「已经发生」的搜索要授权没有意义。
		if c.ProviderExecuted != nil && *c.ProviderExecuted {
			continue
		}
		var meta tools.ToolMetadata
		if tool, ok := registry.Get(c.Name); ok {
			meta = tool.Metadata()
		}
		// SessionID 来自执行 ctx（由 seat 注入）：会话级授权必须按会话隔离，
		// 否则并行的两个会话会互相放行对方的「始终允许」与本会话授权。
		req := permission.Request{
			ToolName:   c.Name,
			Input:      c.Input,
			Meta:       meta,
			SessionID:  tools.SessionFromContext(ctx),
			ToolCallID: c.ID,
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

// VisionEnabled 判断当前模型是否能接收图片输入。
//
// 两路来源：装配层给的 SupportsVision（opts.ToolImages），以及 modelcatalog
// 的能力位兜底——用户在设置里手填的模型常常没有 supportsVision，
// 但目录里认识它。任一路为真即视为能看图。
//
// 单独抽成方法是因为它有两个消费者：回灌（appendToolBatch）与工具自身
// （read 要知道该不该声明「你看不到这张图」），两者必须同一口径。
func (l *TurnLoop) VisionEnabled(opts TurnLoopOptions) bool {
	if opts.ToolImages {
		return true
	}
	providerID, modelID := l.ModelIdentity()
	return modelcatalog.ImageSupported(providerID, modelID)
}

// appendToolBatch 按 ToolCall 顺序广播 OnToolEnd 并写入 ToolResult，保证数量与顺序闭合。
//
// 防御：results 可能短于 calls（例如中断路径只补齐了一部分），
// 此时为缺位调用补一条「无结果」记录，绝不让 ToolResult 数量少于 ToolCall。
func (l *TurnLoop) appendToolBatch(ctx context.Context, turnID string, history *[]types.ModelMessage, opts TurnLoopOptions, step int, calls []types.ModelToolCall, results []scheduler.ExecutionResult) {
	// 视觉模型才能在整批结算后追加图片消息；模型身份来自当前生效的客户端
	// （SetModelInfo 与 SetModel 成对更新，会话级模型切换也覆盖）。
	visionEnabled := l.VisionEnabled(opts)
	var imageArtifacts []types.ToolArtifact

	for i, c := range calls {
		var res scheduler.ExecutionResult
		// settled 表示调度器确实结算过这次调用（结果存在且带 ToolCallID）。
		// 必须在下面补 ToolCallID 之前判定：补完之后两者就分不开了。
		settled := i < len(results) && results[i].ToolCallID != ""
		if i < len(results) {
			res = results[i]
		}
		if res.ToolCallID == "" {
			res.ToolCallID = c.ID
		}
		if res.ToolName == "" {
			res.ToolName = c.Name
		}
		// 空正文分两种情况，不能混为一谈：
		//   - 完全没有结算信息（结果切片短于调用列表）：按中断处理，
		//     不能让模型看到一条空正文的 ToolResult；
		//   - 已结算但输出为空：这是**成功**的静默调用（`cat >> f <<EOF`、
		//     无输出的 `go build`、无匹配的 `grep | head`），必须写成
		//     中性占位。此前两者共用中断文案，导致大量「没插手却被中断」。
		if res.Output == "" && res.Error == nil {
			if settled {
				res.Output = emptyToolOutput
			} else {
				res.Output = scheduler.InterruptedOutputWithReason(scheduler.InterruptReason(ctx))
				res.Error = ErrInterrupted
			}
		}
		if res.Output == "" && res.Error != nil {
			res.Output = res.Error.Error()
		}
		// ErrStopTurn 是「结果闭合后结束本轮」的控制信号，不是工具失败：
		// 事件与统计都不该把它显示成红色错误（模型仍会看到输出正文）。
		stopTurn := errors.Is(res.Error, tools.ErrStopTurn)
		errText := ""
		// 对宿主回调/事件都隐藏 stop-turn 哨兵：它不是工具失败，UI 不该画红。
		eventErr := res.Error
		if stopTurn {
			eventErr = nil
		} else if res.Error != nil {
			errText = res.Error.Error()
		}
		if opts.OnToolEnd != nil {
			opts.OnToolEnd(ToolEvent{
				Step:       step,
				CallID:     res.ToolCallID,
				Name:       res.ToolName,
				Output:     res.Output,
				Artifacts:  res.Artifacts,
				Err:        eventErr,
				DurationMs: res.DurationMs,
			})
		}
		// 与 start 同一原则：回调给宿主（子代理卡），事件给这条流的目的地。
		// 这里必须放在 recordToolResult 之前——事件是旁路能力，不能影响统计。
		emitTurnEvent(ctx, turnID, types.EventToolEnd, types.ToolEndPayload{
			Step:       step,
			CallID:     res.ToolCallID,
			Name:       res.ToolName,
			Output:     res.Output,
			Err:        errText,
			Artifacts:  res.Artifacts,
			DurationMs: res.DurationMs,
		})
		// 工具结算写入本轮明细：调用次数与失败率/耗时都从这里来，
		// 与 UI 的 OnToolEnd 回调分开记录（回调可缺失，统计不能因此丢数据）。
		l.recordToolResult(res.ToolName, res.Error != nil && !stopTurn, res.DurationMs)
		// 工具结算落日志：只记工具名、耗时和错误，不记入参与输出。
		toolFields := logging.Fields{
			SessionID:  tools.SessionFromContext(ctx),
			TurnID:     turnID,
			ToolCallID: res.ToolCallID,
			Status:     "completed",
			Duration:   time.Duration(res.DurationMs) * time.Millisecond,
			Context: map[string]any{
				"toolName": res.ToolName,
				"step":     step,
			},
		}
		if res.Error != nil && !stopTurn {
			toolFields.Status = "failed"
			// 取消来源是排查「没按停止却被中断」的唯一直接证据：
			// 工具结果里的 [interrupted by user] 是无 reason 的后备文案，
			// 光看它无法区分「用户点了停止」「会话被回收」「上层 ctx 到期」。
			// ctx 还活着时 context.Cause 只能拿到取消原因的快照，
			// 因此在失败路径上无条件带上；ctx 未取消时留空，不制造假信息。
			if reason := scheduler.InterruptReason(ctx); reason != "" {
				toolFields.Context["interruptReason"] = reason
			}
			// 同时记录 ctx 自身状态与是否被本轮判为中断，三者口径不同：
			//   ctxErr：ctx 现在是否已取消（含本轮结束后才取消的竞态）
			//   interruptReason：取消来源标记（空 = 无显式来源）
			if ctx.Err() != nil {
				toolFields.Context["ctxErr"] = ctx.Err().Error()
			}
			loopLog.Log(logging.LevelWarn, "tool.call.failed", "Tool call failed", res.Error, toolFields)
		} else {
			loopLog.Info("tool.call.completed", "Tool call completed", toolFields)
		}
		toolMsg := types.ModelMessage{
			Role:       types.RoleTool,
			ToolCallID: res.ToolCallID,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   res.Output,
			},
			Artifacts: res.Artifacts,
			CreatedAt: time.Now(),
		}
		toolMsg = l.noteAdded(toolMsg)
		*history = append(*history, toolMsg)

		// 视觉模型的图片回灌在整批 tool 结果写完后统一追加：
		// OpenAI 要求同一批 tool_calls 的 tool 消息连续，不能在两条 tool
		// 消息之间插 user 消息，否则请求会 400。
		if visionEnabled {
			imageArtifacts = append(imageArtifacts, res.Artifacts...)
		}
	}

	if visionEnabled && len(imageArtifacts) > 0 {
		if imageMsg, ok := buildToolImageMessage("", imageArtifacts); ok {
			imageMsg = l.noteAdded(imageMsg)
			*history = append(*history, imageMsg)
		}
	}
}

// executeImageTurn 是纯图片模型的一轮执行：单次调用独立图片端点，
// 把结果落盘为 assistant 产物后结束。没有工具、没有多步推理。
//
// 状态机仍走完整合法链路（ProcessingInput -> AwaitingModelResponse ->
// Streaming -> Completing -> Idle），保证事件流与用量明细和普通轮次同构。
func (l *TurnLoop) executeImageTurn(ctx context.Context, turnID string, opts TurnLoopOptions, providerID, modelID, prompt string, history []types.ModelMessage, gen ImageGenerator) ([]types.ModelMessage, error) {
	if err := l.machine.Transition(machine.PhaseAwaitingModelResponse); err != nil {
		return history, err
	}
	stepStart := time.Now()
	blocks, err := gen.GenerateImages(ctx, prompt)
	if err != nil {
		_ = l.machine.Transition(machine.PhaseError)
		return history, fmt.Errorf("图片生成失败: %w", err)
	}
	stepDuration := time.Since(stepStart)

	resp := &ModelStepResponse{Images: blocks, FinishReason: "stop"}
	step := l.recordStep(stepStart, stepDuration, 0, providerID, modelID, resp, history, ContextBreakdown{})
	emitTurnEvent(ctx, turnID, types.EventModelStep, step)
	loopLog.Info("model.image.completed", "Image generation completed", logging.Fields{
		SessionID: tools.SessionFromContext(ctx),
		TurnID:    turnID,
		Status:    "completed",
		Duration:  stepDuration,
		Context: map[string]any{
			"providerId": providerID,
			"modelId":    modelID,
			"images":     len(blocks),
		},
	})

	if err := l.machine.Transition(machine.PhaseStreaming); err != nil {
		return history, err
	}
	if opts.OnStepFinish != nil {
		opts.OnStepFinish(1, resp)
	}

	artifacts := persistGeneratedImages(ctx, blocks)
	if len(artifacts) == 0 {
		// 生成了图片却一张都没落盘（目录不可写/内容非法）：不能留下一条空回复。
		_ = l.machine.Transition(machine.PhaseError)
		return history, fmt.Errorf("图片已生成但保存失败")
	}

	assistantMsg := types.ModelMessage{
		Role:       types.RoleAssistant,
		Content:    types.ModelMessageContent{IsText: true},
		Artifacts:  artifacts,
		ProviderID: providerID,
		ModelID:    modelID,
		DurationMs: stepDuration.Milliseconds(),
		CreatedAt:  time.Now(),
	}
	assistantMsg = l.noteAdded(assistantMsg)
	history = append(history, assistantMsg)

	if err := l.machine.Transition(machine.PhaseCompleting); err != nil {
		return history, err
	}
	_ = l.machine.Transition(machine.PhaseIdle)
	return history, nil
}

const (
	// maxToolImagesPerCall 限制一次工具结算回灌的图片数量，避免多图任务烧预算。
	maxToolImagesPerCall = 2
	// maxToolImageBytes 限制单张图片大小；超过则只保留产物卡，不发给模型。
	maxToolImageBytes = 6 << 20
)

// persistGeneratedImages 把模型直接产出的图片落到会话产物目录。
// 图片不进正文、也不进 tool_result：它走与工具产物相同的侧通道，
// 由 assistant 消息的 Artifacts 承载（UI 后续据此渲染，模型请求不读该字段）。
// 单张失败只跳过该张，不影响本轮正文与其它图片。
func persistGeneratedImages(ctx context.Context, blocks []types.ContentBlock) []types.ToolArtifact {
	if len(blocks) == 0 {
		return nil
	}
	out := make([]types.ToolArtifact, 0, len(blocks))
	for _, b := range blocks {
		if b.Type != types.BlockImage {
			continue
		}
		dataURL := strings.TrimSpace(b.DataURL)
		if dataURL == "" {
			dataURL = strings.TrimSpace(b.URI)
		}
		if dataURL == "" {
			continue
		}
		artifact, err := tools.SaveGeneratedImage(ctx, dataURL, b.Name)
		if err != nil {
			loopLog.Log(logging.LevelWarn, "image.generated.save_failed", "Save generated image failed", err, logging.Fields{
				SessionID: tools.SessionFromContext(ctx),
				Context:   map[string]any{"mediaType": b.MediaType},
			})
			continue
		}
		out = append(out, artifact)
	}
	return out
}

// buildToolImageMessage 把工具产物里的图片拼成一条合成 user 消息。
// 只有图片产物、文件存在且不超过大小上限时才生成；否则返回 false。
func buildToolImageMessage(toolName string, artifacts []types.ToolArtifact) (types.ModelMessage, bool) {
	blocks := make([]types.ContentBlock, 0, maxToolImagesPerCall+1)
	included := 0
	for _, artifact := range artifacts {
		if included >= maxToolImagesPerCall {
			break
		}
		if artifact.Kind != "image" || strings.TrimSpace(artifact.Path) == "" {
			continue
		}
		stat, err := os.Stat(artifact.Path)
		if err != nil || !stat.Mode().IsRegular() || stat.Size() > maxToolImageBytes {
			continue
		}
		raw, err := os.ReadFile(artifact.Path)
		if err != nil || len(raw) == 0 {
			continue
		}
		mediaType := strings.TrimSpace(artifact.MIME)
		if mediaType == "" {
			mediaType = "image/png"
		}
		// 回灌前压到模型预算内（对齐原版 bash 图片输出的 resizeToFit 2000px）。
		// 产物原图仍留在工具卡里，模型看到的是压缩版；不压的话一张 4K 截图
		// 会随之后每一步重传，长会话上传量直接翻几倍。
		prepared, perr := tools.PrepareImageForModelWithBudget(context.Background(), raw, mediaType, tools.AttachmentImageBudget())
		if perr != nil {
			// 坏图不能原样发给模型：整条请求会被上游拒收。跳过这张，
			// 工具卡里的产物文件仍在，模型可以按路径重新读取。
			continue
		}
		raw, mediaType = prepared.Data, prepared.MediaType
		label := strings.TrimSpace(artifact.Label)
		if label == "" {
			label = strings.TrimSpace(artifact.Name)
		}
		if label == "" {
			label = filepath.Base(artifact.Path)
		}
		if included == 0 {
			intro := "工具产出了图片产物，请结合图片回答（原图也保存在工具卡的产物中）："
			if source := strings.TrimSpace(toolName); source != "" {
				intro = fmt.Sprintf("工具 %s 产出了图片产物，请结合图片回答（原图也保存在工具卡的产物中）：", source)
			}
			blocks = append(blocks, types.ContentBlock{
				Type: types.BlockText,
				Text: intro,
			})
		}
		blocks = append(blocks, types.ContentBlock{
			Type:      types.BlockImage,
			MediaType: mediaType,
			DataURL:   "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(raw),
			Name:      label,
		})
		included++
	}
	if included == 0 {
		return types.ModelMessage{}, false
	}
	return types.ModelMessage{
		Role:      types.RoleUser,
		Content:   types.ModelMessageContent{Blocks: blocks},
		Synthetic: true,
		CreatedAt: time.Now(),
	}, true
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
func fillInterruptedResults(ctx context.Context, calls []types.ModelToolCall, results []scheduler.ExecutionResult, err error) []scheduler.ExecutionResult {
	if len(results) != len(calls) {
		results = make([]scheduler.ExecutionResult, len(calls))
	}
	reason := scheduler.InterruptReason(ctx)
	for i := range results {
		if results[i].ToolCallID == "" {
			output := scheduler.InterruptedOutputWithReason(reason)
			if err != nil {
				output = err.Error()
			}
			results[i] = scheduler.ExecutionResult{
				ToolCallID: calls[i].ID,
				ToolName:   calls[i].Name,
				Output:     output,
				Error:      err,
			}
		}
	}
	return results
}

// computeContextBreakdown 估算一次请求的输入分类。
//
// 口径对齐原版 ZCode 的圆环分段条（context-composition classifier）：
// 只列已识别来源，占比由 Normalize 收敛到供应商真实 prompt tokens。
//
// 三个容易漏算的地方（它们此前都以「其他」的形式出现）：
//   - 历史 reasoning：DeepSeek V4 / MiMo 的 tool-call 续轮会回放当前轮推理。
//     history 传进来的应是 client 投影后的结果，这里按 assistant 消息上的
//     Reasoning 字段计价；被投影剥掉的（ReasoningOmitted）不会计入。
//   - 合成注记：项目指令、技能清单、日期、记忆召回、子代理清单、hook 上下文、
//     后台任务通知都是 Synthetic user 消息——它们是原版 meta_user_context，
//     属于「上下文注入」，不是用户对话。
//   - compact summary / 压缩摘要仍归入消息（与原版 compact_summary→messages 一致）。
func computeContextBreakdown(history []types.ModelMessage, toolDefs []tools.ToolMetadata, opts TurnLoopOptions, usage *types.TokenUsage) ContextBreakdown {
	var b ContextBreakdown

	for _, m := range history {
		if m.Role == types.RoleSystem {
			continue
		}
		tokens := corecontext.EstimateTokens([]types.ModelMessage{m})
		if m.Role == types.RoleAssistant && m.Reasoning != "" && !m.ReasoningOmitted {
			// EstimateTokens 只看正文与 tool call 参数，不看 reasoning。
			tokens += corecontext.EstimateStringTokens(m.Reasoning)
		}
		if m.Synthetic {
			b.MetaUserContext += tokens
		} else {
			b.Messages += tokens
		}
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

	estimated := b.Messages + b.SystemPrompt + b.Skills + b.SystemTools + b.MCPTools + b.MetaUserContext
	if usage != nil && usage.PromptTokens > 0 {
		b.Total = usage.PromptTokens
	} else {
		b.Total = estimated
	}
	return b.Normalize()
}

// RawJSON 辅助构建 JSON 参数
func RawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// promoteToolResults 从本批工具结果里解析 ToolSearch 的提升标记并记入会话状态。
//
// 只认「名字是 ToolSearch 且执行成功」的结果：失败结果里没有标记，
// 解析会返回空；把解析失败也当成提升会让模型下一步拿到一个没有 schema 的名字。
func (l *TurnLoop) promoteToolResults(results []scheduler.ExecutionResult) {
	outcomes := make([]toolCallOutcome, 0, len(results))
	for _, res := range results {
		outcomes = append(outcomes, toolCallOutcome{
			toolName: res.ToolName,
			output:   res.Output,
			failed:   res.Error != nil,
		})
	}
	promoteFromToolResults(outcomes, l.promotedTools, l.announcedDeferred)
}
