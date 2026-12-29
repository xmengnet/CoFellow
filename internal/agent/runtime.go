package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/config"
	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/memory/dream"
	"liyp.cc/cofellow/internal/memory/extraction"
	"liyp.cc/cofellow/internal/memory/recall"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/model"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
	"liyp.cc/cofellow/internal/tools/builtin"
	"liyp.cc/cofellow/internal/tools/diff"
	"liyp.cc/cofellow/internal/tools/mcp"
	"liyp.cc/cofellow/internal/tools/search"
	"liyp.cc/cofellow/pkg/shell"
)

// StreamCallbacks 流式输出回调
type StreamCallbacks struct {
	OnReasoning func(chunk string)
	OnText      func(chunk string)
	// OnToolStart / OnToolEnd 让 UI 在工具执行前后即时更新工具卡状态。
	// 回调来自 Agent 执行协程，订阅方必须自行切回 UI 线程。
	OnToolStart func(ev ToolEvent)
	OnToolEnd   func(ev ToolEvent)
	// OnSubagentEvent 接收子代理执行过程事件（步数、最近工具、正文增量、终态）。
	//
	// 为什么与 OnText 分开：父轮与子代理共用同一个 model 客户端，若不区分归属，
	// 子代理正文会被追加进主对话。Runtime 把模型层的 scoped 流回调转成本事件，
	// 保证父界面只看到「子代理卡」，不会看到混入的正文。
	OnSubagentEvent func(ev subagent.SubagentEvent)
}

// ToolEvent 是 loop.ToolEvent 的别名：应用层订阅工具事件时不必再导入 core/loop。
type ToolEvent = loop.ToolEvent

// defaultSystemPrompt 是 Agent 的固定基础提示词。用户级默认指令（设置 → 个性化）
// 通过 composeSystemPrompt 追加在它之后，构造期与保存后热更新共用同一条装配路径。
const defaultSystemPrompt = `You are CoFellow, an expert AI software engineer and interactive coding partner.
You write code that reads like the surrounding code, follow project conventions, and perform robust multi-step actions using tools.
Always assist safely and constructively.

## Execution & Tool Guidelines
- Read and inspect files before modifying them.
- When you need to edit files or run commands, invoke the appropriate tools directly.
- The host environment manages permissions (such as Guarded, Build, or Yolo modes). If an action requires user confirmation, the system will prompt the user interactively — you do not need to ask for permission manually before calling the tool.
- If a tool fails or is denied, carefully inspect the error message and adapt your approach.
- For web pages, prefer the lightest tool: WebSearch for discovery, web_fetch for reading content. Only use the browser tool when you need JavaScript-rendered content, a screenshot, or must click/type on the page — it starts a real browser process, which is much heavier.

## Plan Mode
- Plan Mode is an explicit read-only planning phase.
- Use EnterPlanMode when designing complex implementations, architectural changes, or when the user asks for a plan.
- While in Plan Mode, do not edit files or execute destructive commands. Use read-only tools to explore and analyze.
- When your plan is ready for user review, call ExitPlanMode with your implementation plan and any necessary tool requests (allowed_prompts).
- Only call ExitPlanMode when you are currently in Plan Mode. When not in Plan Mode, execute modifications directly.

## User Questions
- Use AskUserQuestion only when genuinely blocked on user preferences or decisions between multiple valid approaches. Frame questions clearly with distinct, mutually exclusive choices.`

// userInstructionsContent 返回 {AppHome}/AGENTS.md 中可注入的正文。
// 文件缺失/为空/读取失败都返回空串：用户指令不能让 Agent 启动失败。
func userInstructionsContent() string {
	instructions, err := config.LoadUserInstructions()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(instructions.Content)
}

// composeSystemPrompt 把 {AppHome}/AGENTS.md 的用户自定义指令追加到基础提示词。
func composeSystemPrompt(base string) string {
	content := userInstructionsContent()
	if content == "" {
		return strings.TrimSpace(base)
	}
	return strings.TrimSpace(base) + "\n\n## User Instructions\n" +
		"The user provided the following standing instructions in " + config.UserInstructionsPath() +
		". Follow them in every session unless they conflict with safety or higher-priority instructions.\n\n" +
		content
}

// RuntimeConfig 运行时启动配置
type RuntimeConfig struct {
	WorkspacePath string
	Callbacks     *StreamCallbacks
}

// Runtime 统合 Agent 内核的所有子系统与 18+ 核心工具
type Runtime struct {
	Config      *config.AppConfig
	Registry    *tools.Registry
	SkillReg    *skills.Registry
	SubagentMgr *subagent.Manager
	PlanCtrl    *plan.Controller
	// PlanReg 是按会话持有的计划控制器集合（多会话并行必须隔离计划模式）。
	// PlanCtrl 是无会话身份时的兜底实例（CLI/测试）。
	PlanReg *plan.Registry

	// personaTriggerStopper 是伙伴画像蒸馏触发器（可为 nil）。
	//
	// 存一份引用只为了关停：Runtime 不主动调用它（事件监听在 buddy 包里
	// 自行驱动）。宿主退出时 Stop 掉，避免 goroutine 与事件订阅泄漏。
	personaTriggerStopper interface{ Stop() }
	// HooksRunner 生命周期与工具执行钩子执行器（PreToolUse / PostToolUse 等）
	HooksRunner *hooks.Runner
	// Permission 是权限服务，由 SetPermissionBroker 显式接入 TurnLoop。
	Permission   *permission.Service
	Scheduler    *automation.Scheduler
	OffPeakQueue *automation.OffPeakQueue
	// Background 持有 run_in_background 的 Bash 进程与输出文件。
	// 与 BashTool 副本共享；Runtime.Close 时统一终止，避免留下孤儿进程。
	Background *bash.BackgroundManager
	// browserTool 是 browser 工具的只读实例；宿主通过 SetBrowserViewHost
	// 注入应用内 WebView 面板，browser_act 共享同一个 manager。
	browserTool *builtin.BrowserTool
	// backgroundNotifier 合并后台命令与后台子代理的完成通知，
	// 由主 TurnLoop / 会话 runner / 自动化 runner 共用。
	backgroundNotifier loop.BackgroundTaskNotifier
	// automationCtx 向 CronCreate / OffPeakCreate 提供宿主侧权限与模型快照，
	// 模型因此无法通过工具入参自行提权（A22）。
	automationCtx *automation.ToolContextProviders
	// automationCfgMu 保护解析器的首次注入：桌面启动后再挂载 Web/远控时
	// Mount 会重复调用 Set*，只接受第一次，避免运行期写函数字段的竞态。
	automationCfgMu        sync.Mutex
	automationProjectSet   bool
	automationAssistantSet bool
	// turnService 是 Agent 服务层（轮次编排唯一入口）。自动化/闲时执行必须走它，
	// 否则后台轮次会绕开 seat 队列，与前端对话并发写同一份会话历史。
	turnService *service.Service
	MemStore    *store.MemoryStore
	// Knowledge 是用户导入资料的知识库（纯 Go SQLite + FTS5）。
	// 与 MemStore 的自动记忆相互独立：记忆由模型提炼，知识库由用户导入。
	Knowledge *knowledge.Service
	// knowledgeScope 返回某会话启用的知识库 ID；nil 表示不限制。
	// 由 UI 通过 SetKnowledgeScope 注入，工具执行期按 sessionID 读取。
	knowledgeScope   func(sessionID string) []string
	knowledgeScopeMu sync.RWMutex
	// visualizeGuidance 返回某会话的交互视图引导（可视化目录 + ::visualize
	// 指令）；nil 表示不启用。由宿主注入：桌面端按 WebView 能力与 HTML 预览
	// 开关决定，CLI/Web/远控不注入。内核不 import UI/mygo。
	visualizeGuidance   func(sessionID string) string
	visualizeGuidanceMu sync.RWMutex
	SessStore           session.Store
	ModelClient         loop.ModelClient
	TurnLoop            *loop.TurnLoop
	// todoStore 按会话保存 TodoRead/TodoWrite 状态。对齐原版
	// sessionStore.readTodos/updateTodos({sessionID})：进程级单例会让
	// A 会话的待办串到 B，B 再写会覆盖 A。
	todoStore *builtin.TodoStore
	Retriever *recall.MemoryRetriever
	Extractor *extraction.MemoryExtractor
	// memoryEnabled 是记忆总开关：关闭时 Retriever/Extractor 不接入 TurnLoop，
	// 已沉淀的记忆文件保留，重新开启后立即恢复召回与异步提炼。
	memoryEnabled   bool
	memoryEnabledMu sync.RWMutex
	PluginStore     *plugin.Store
	PluginProj      *plugin.Projector
	// pluginTargets 是「每个执行目录一份」的插件投影与子进程池。
	// 同名插件在多个项目启用时互不覆盖；key 是执行目录绝对路径。
	pluginTargetsMu sync.RWMutex
	pluginTargets   map[string]*pluginTarget
	// pluginMu 保护 PluginProj 指针与 pluginToolNames：重投影在后台 goroutine 替换
	// 投影器，UI 线程同时通过 PluginDiagnostics 读取旧快照，必须成对加锁。
	pluginMu sync.RWMutex
	// pluginToolNames 是上一次投影进 Registry 的插件工具名集合（不含内置工具）。
	// 重投影按它做差分：新集合之外的旧工具必须从 Registry 移除，否则模型仍能
	// 调用指向已关闭 MCP 子进程的 adapter。
	pluginToolNames []string
	// skillSources / systemPrompt / workspace 记录构造期来源，重投影时按原样重建。
	// skillSourcesMu 保护 skillSources：技能目录监听协程与切工作区（UI 线程）并发读写。
	skillSourcesMu sync.RWMutex
	skillSources   []skills.SourceDir
	// skillWatchMu 保护技能目录变更的宿主通知；监听协程调用时必须切回 UI 线程。
	skillWatchMu    sync.RWMutex
	onSkillsChanged func()
	// skillOverrides 是持久化的技能启停快照（键为 SKILL.md 绝对路径）。
	// 单独持有而不是每次读 Runtime.Config：设置页/Web 切换后立即生效，
	// 不必等配置文件监听器把 r.Config 换成新指针。
	skillOverridesMu sync.RWMutex
	skillOverrides   map[string]config.SkillOverride
	// skillRegMu 保护 SkillReg 指针：技能目录监听协程会在后台重扫并替换它，
	// UI/CLI/Web 线程同时通过 SkillRegistry() 读取，不能裸访问字段。
	skillRegMu sync.RWMutex
	// systemPromptMu 保护 systemPrompt：保存个性化指令在 UI 线程重写它，
	// 定时/闲时任务在后台 goroutine 读取它构造独立 TurnLoop。
	systemPromptMu sync.RWMutex
	systemPrompt   string
	// webSearchMu 保护 WebSearch 配置：设置页保存后热更新，工具执行协程并发读取。
	webSearchMu  sync.RWMutex
	webSearchCfg config.WebSearchConfig
	// webFetchMu 保护 WebFetch 配置：抓取来源链与搜索配置分开热更新。
	webFetchMu    sync.RWMutex
	webFetchCfg   config.WebFetchConfig
	workspacePath string
	// projectRoot 是项目主目录（源仓库）。普通任务与 workspacePath 相同；
	// worktree 任务下 workspacePath 是 worktree cwd，而记忆/项目设置按 projectRoot。
	projectRoot string
	// pluginWorkspaceKey 是项目级插件启停覆盖的键（项目主目录绝对路径）。
	// worktree 会话与源仓库共用同一份覆盖；空值表示用户视图。
	pluginWorkspaceKey string
	// workspaceTools / skillTool 供 SetWorkspace 统一重绑工具根与技能目录。
	workspaceTools []tools.WorkspaceAware
	skillTool      *skills.SkillTool
	// MCP 运行态：用户配置的 MCP server 连接、工具目录与状态。
	//
	// 连接按「server + isolation scope」分池（对齐原版 pool 的 lease 语义）：
	// 默认每个会话一条连接，只有 Isolation=workspace 的 server 才在同一
	// 项目/工作区内共享；catalog 池用固定 scope 只服务设置页状态与工具目录。
	//
	// mcpApplyMu 串行化「配置重挂」（避免两次配置变更同时关闭/建立同一 client）；
	// mcpMu 只保护下面的快照字段，不能被网络/子进程 IO 长时间持有。
	mcpApplyMu sync.Mutex
	// mcpServerLocks 按 server 串行化「取连接/建连接」，不串行化不同 server：
	// 一个 server 的握手最长可到 30s，用全局锁会让别的会话重连被它拖住。
	mcpServerLocksMu sync.Mutex
	mcpServerLocks   map[string]*sync.Mutex
	mcpMu            sync.Mutex
	mcpClosed        bool
	// mcpRefreshing 防止回合边界刷新重叠：一次 tools/list 可能涉及多个远端，
	// 每轮都并发重入会把设置页状态搅乱。
	mcpRefreshing bool
	// mcpClients 的 key 是 mcpPoolKey（server + "\x00" + isolation scope）。
	mcpClients map[string]*mcp.Client
	// mcpPoolServer 反查每个池属于哪个 server（detach/状态聚合用）。
	mcpPoolServer map[string]string
	// mcpToolNames 是每个 server 的最近一次工具目录（状态页展示）。
	mcpToolNames map[string][]string
	// mcpDiscovered 是每个 server 的最近一次 tools/list 快照，供会话注册表
	// 立即投影工具面（连接按需建立，工具面不因回收而消失）。
	mcpDiscovered map[string][]mcp.DiscoveredTool
	// mcpLastUsed 记录每个连接最近一次被使用/建立的时刻，回合边界按空闲阈值回收。
	mcpLastUsed map[string]time.Time
	// mcpInFlight 记录每个连接正在执行的调用数；空闲回收/配置移除跳过这些连接。
	mcpInFlight map[string]int
	// mcpRetired 保存「配置已变或移除但仍有调用在途」的连接，最后一个调用释放后关闭。
	mcpRetired map[string][]*mcp.Client
	// mcpPending 记录正在异步建立的连接，避免 NewSessionRunner/回合入口重复 spawn。
	mcpPending      map[string]bool
	mcpFingerprints map[string]string
	// mcpScopes 记录每个 server 的项目归属（workspace 作用域为 ProjectPath，
	// 用户级为空）。刷新 tools/list 重建工具时要沿用同一归属，否则过滤失效。
	mcpScopes   map[string]string
	mcpStatuses map[string]MCPServerStatus
	mcpServers  map[string]config.MCPServerConfig
	// sessionMCP 是客户端按会话注入的 MCP server（ACP 的 session/new mcpServers）。
	//
	// 与全局配置合并，同名时以会话级为准（见 mcpServersForSessionLocked）。
	// 单独存而不是并进 mcpServers：全局配置是「本机所有会话共享」的事实，
	// 会话级注入只对那一个会话生效，混在一起会让别的会话看到别人的 server。
	sessionMCP     map[string]map[string]config.MCPServerConfig
	mcpProjectRoot string
	// mcpNotify 在 MCP 状态变化时通知宿主（设置页重绘）；可能在后台协程调用。
	mcpNotifyMu sync.RWMutex
	mcpNotify   func()
	// mcpSweepStop 关闭空闲连接巡检协程；mcpSweepOnce 保证只启动一次。
	// 巡检与回合解耦：没有新回合也要能把空闲的会话池子进程收掉。
	mcpSweepStop chan struct{}
	mcpSweepOnce sync.Once
	Callbacks    *StreamCallbacks
	// permissionBroker 记录 SetPermissionBroker 注入的审批器，
	// 供 NewSessionRunner 给新会话的 TurnLoop 接线（否则新会话的 Ask 会被降级为 Deny）。
	permissionBroker permission.Broker
	// sessionRunners 是本 Runtime 创建过的每会话 TurnRunner。
	// 用于热切模型/权限时统一同步；键是 sessionID。
	runnersMu      sync.RWMutex
	sessionRunners map[string]agentsession.TurnRunner
	// runnerOverlayRev 记录每个 runner 装配时的覆盖层指纹（键与 sessionRunners 相同）。
	// 身份/技能变化后 revision 不同，下一轮取 runner 时重建，而不是继续用旧身份。
	runnerOverlayRev map[string]string
	// overlayProvider 是宿主注入的会话覆盖层解析器（伙伴 / 委派任务）。
	overlayMu       sync.RWMutex
	overlayProvider SessionOverlayProvider
	// runnerMemoryRoot 记录每个 runner 绑定的项目根（键与 sessionRunners 相同）。
	//
	// 记忆召回必须按会话自己的项目根绑定，而 runner 只从工厂拿到执行目录
	// （worktree 会话那里是 worktree cwd）。把项目根记在这里，热更新
	// （记忆开关、模型替换）才能按各自的项目重建，而不是把「当前激活项目」
	// 的记忆库推给所有会话——那正是「召回到别的项目记忆」的成因。
	runnerMemoryRoot map[string]string
	// memoryMu 保护 memoryClients 缓存。
	memoryMu sync.Mutex
	// memoryClients 按项目哈希缓存召回/提炼器：同一项目的多个会话共用一套，
	// 不同项目互不干扰。键是 store.ComputeProjectHash(项目根)。
	memoryClients map[string]*projectMemoryClients
	// memoryClientsModel 是缓存对应的模型指纹；模型一换必须整体失效，
	// 否则 Selector 会一直用切换前的客户端。
	memoryClientsModel string
	// modelFingerprint 是当前 ModelClient 对应的完整模型配置指纹。
	// ApplyConfig（外部改写配置文件触发的热重载）用它判断「要不要重建客户端」：
	// 只改了外观/快捷键时不应重建，重建会丢掉连接池与子代理流订阅。
	modelFingerprint string
	// appliedModelFingerprint 是 ApplyConfig **自己上次**应用过的模型指纹。
	// 与 modelFingerprint 分开的理由：构造期客户端按 LoadConfig 原样建
	// （含 COFELLOW_BASE_URL 之类环境变量覆盖，不含 ResolveSelection 补齐的
	// 目录元数据），与「解析后」的形态天然不同。拿构造期指纹当基线会把
	// 第一次热重载误判成「变了」；空串表示「还没有 ApplyConfig 基线」，
	// 此时直接建立基线、不重建。
	appliedModelFingerprint string
	// configWatcher 是配置文件监听器（WatchConfig 注入）。
	// Runtime 自己写盘后要经它同步基线，否则监听器会把自写当成外部修改。
	configWatcherMu sync.RWMutex
	configWatcher   *config.ConfigWatcher
}

// NewRuntime 初始化生产级 Agent 统一运行时
func NewRuntime(ctx context.Context, rcfg RuntimeConfig) (*Runtime, error) {
	if rcfg.WorkspacePath == "" || rcfg.WorkspacePath == "." {
		rcfg.WorkspacePath = config.DefaultWorkspaceDir()
	}

	// 1. 初始化目录与配置
	if err := config.EnsureDirectories(); err != nil {
		return nil, fmt.Errorf("failed to ensure directories: %w", err)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	// 构造期不改写 cfg.Model。
	//
	// 构造函数里的 ModelClient 直接按 LoadConfig 的结果建（含环境变量覆盖），
	// 「构造期指纹」与「ApplyConfig 重新 ResolveSelection 后的指纹」可能有
	// 目录元数据差异（MaxOutputTokens/ReasoningLevels）。这个差异不该在构造期
	// 抹平——那会破坏 COFELLOW_BASE_URL 这类测试/无头逃生口。
	// 由 ApplyConfig 自己处理：它比较「本次解析」与「上次解析」（都取自同一路径），
	// 从不与构造期指纹比，因此不会因元数据补齐误判成「变了」。

	// 2. 初始化持久化存储 (会话与记忆)
	// 默认使用纯 Go SQLite 会话库（WAL 模式极速并发、与原版表结构对齐），并静默迁移历史 JSON 数据
	var sessStore session.Store
	if sqliteStore, err := session.NewSqliteSessionStore(config.SessionsDBPath()); err == nil {
		_, _ = session.MigrateJSONToSqlite(config.SessionsDir(), sqliteStore)
		sessStore = sqliteStore
	} else if jsonStore, err := session.NewSessionStore(config.SessionsDir()); err == nil {
		sessStore = jsonStore
	} else {
		return nil, fmt.Errorf("failed to init session store: %w", err)
	}

	projHash := store.ComputeProjectHash(rcfg.WorkspacePath)
	memStore, err := store.NewMemoryStore(config.ProjectMemoryDir(projHash))
	if err != nil {
		return nil, fmt.Errorf("failed to init memory store: %w", err)
	}

	// 知识库是新增的只读资料面：初始化失败不应阻塞启动，仅让 kb_* 工具缺席。
	knowledgeSvc, kerr := knowledge.Open(config.KnowledgeDBPath())
	if kerr != nil {
		fmt.Fprintf(os.Stderr, "warning: knowledge base disabled: %v\n", kerr)
	}
	// 启动时把上次中断的索引标成 interrupted：不自动重跑付费的嵌入调用，
	// 由用户决定是否重建（规范 §9）。
	if knowledgeSvc != nil {
		_, _ = knowledgeSvc.RecoverInterrupted(ctx)
	}
	// 嵌入模型来自配置（供应商连接信息 + 模型名）；未配置时知识库保持纯 BM25。
	var knowledgeEmbedder knowledge.Embedder
	if knowledgeSvc != nil {
		knowledgeEmbedder = knowledgeEmbedderFromConfig(cfg)
		if knowledgeEmbedder != nil {
			knowledgeSvc.SetEmbedder(knowledgeEmbedder)
		}
		if reranker := knowledgeRerankerFromConfig(cfg); reranker != nil {
			knowledgeSvc.SetReranker(reranker)
		}
		// 新建知识库的默认分块/检索参数来自配置；零值回落到包级默认。
		knowledgeSvc.SetCreateDefaults(knowledgeCreateDefaults(cfg))
	}

	// 3. 构建模型客户端 (多 Provider 工厂)
	//
	// 子代理事件订阅在 4.7 才建立，但 StreamHandler 必须现在构造（客户端按它建）。
	// 用闭包捕获后置的 subagentMgr：子代理流只在 Spawn 之后才会出现，
	// 此时指针已经赋值；nil 期间不会收到 scoped 事件。
	//
	// 父轮正文不再经 StreamHandler：它走 ctx 里的 TurnSink（见 core/types/events.go）。
	// 因此这个 handler 只剩子代理通道，"谁收到正文" 由 adapter 决定。
	var subagentMgr *subagent.Manager
	modelClient := model.NewProvider(cfg.Model, newStreamHandler(func() *subagent.Manager { return subagentMgr }))

	// 4. 初始化工具注册中心与核心内置工具 (18+ 工具)
	reg := tools.NewRegistry()

	// 4.1 文件读写与修改 (3)
	// 这些工具都持有工作区根：模型给的相对路径按根解析，而不是落到进程启动目录。
	workspaceRoot := rcfg.WorkspacePath
	readTool := &builtin.ReadTool{Root: workspaceRoot}
	writeTool := &builtin.WriteTool{Root: workspaceRoot}
	editTool := &builtin.EditTool{Root: workspaceRoot}
	_ = reg.Register(readTool)
	_ = reg.Register(writeTool)
	_ = reg.Register(editTool)

	// 4.2 Myers Diff 代码审查 (1)
	_ = reg.Register(&diff.DiffTool{})

	// 4.3 AST 安全 Shell (1)
	// 后台命令的输出文件放应用数据目录，不污染用户仓库；关闭时统一清理进程。
	bgManager := bash.NewBackgroundManager(filepath.Join(config.AppHome(), "background"))
	bashTool := &bash.BashTool{WorkDir: workspaceRoot, Background: bgManager}
	_ = reg.Register(bashTool)

	// 4.4 极速代码检索 (2)
	globTool := &search.GlobTool{Root: workspaceRoot}
	grepTool := &search.GrepTool{Root: workspaceRoot}
	_ = reg.Register(globTool)
	_ = reg.Register(grepTool)

	// 工作区切换时需要统一重绑的工具集合（Runtime.SetWorkspace 使用）。
	workspaceTools := []tools.WorkspaceAware{readTool, writeTool, editTool, bashTool, globTool, grepTool}

	// 4.4.1 待办跟踪 (2)
	// UI 早有 Todo 卡片渲染分支、权限层 plan 白名单也列了这两个工具，
	// 但此前宿主从未注册它们，模型调用会得到 "tool not registered"。
	todoStore := builtin.NewTodoStore()
	_ = reg.Register(builtin.NewTodoWriteTool(todoStore))
	_ = reg.Register(builtin.NewTodoReadTool(todoStore))

	// 4.4.1.0 会话引用读取 (1)
	//
	// 对齐原版 ReadSession：输入框 @ 面板选中的会话以 `#sess_…` 纯文本插入，
	// 轮次开始由内核注入引用提醒，模型再按需调用本工具取背景。
	// 只在根会话可见；子代理由 blockedChildTools 统一剔除。
	_ = reg.Register(builtin.NewReadSessionTool(sessStore))

	// 4.4.1.1 知识库工具在 runtimeRef 就绪后注册（见下方「4.4.5」）：
	// 它们的作用域需要读取 Runtime 上的按会话启用项，构造期还没有 Runtime。

	// 4.4.2 网页内容抓取与正文提炼 (1)
	// webSearchTool 的闭包引用 runtimeRef，必须先声明；web_fetch 只用到配置读取，
	// 可以共用同一个延迟解析的 runtime 引用。
	var runtimeRef *Runtime
	webFetchTool := builtin.NewWebFetchTool()
	webFetchTool.WebSearchConfigProvider = func() config.WebSearchConfig {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.WebSearchConfig()
		}
		return cfg.WebSearch
	}
	webFetchTool.WebFetchConfigProvider = func() config.WebFetchConfig {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.WebFetchConfig()
		}
		return cfg.WebFetch
	}
	_ = reg.Register(webFetchTool)

	// 4.4.3 联网搜索：原生支持 DeepSeek 等模型原生协议，并无缝支持 MCP 搜索引擎兜底 (1)
	webSearchTool := builtin.NewWebSearchTool(func() (config.ModelConfig, *tools.Registry) {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.Config.Model, runtimeRef.Registry
		}
		return cfg.Model, reg
	})
	webSearchTool.WebSearchConfigProvider = func() config.WebSearchConfig {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.WebSearchConfig()
		}
		return cfg.WebSearch
	}
	_ = reg.Register(webSearchTool)

	// 4.4.4 真实浏览器操作（文字优先，截图落产物）(2)
	//
	// chromedp 直接走 CDP，纯 Go 无 CGO；浏览器进程生命周期跟随 Runtime 的 ctx。
	// 默认 headless（不弹窗、空闲自动回收），需要可见窗口时由用户在设置里打开
	// browser.showWindow；读取类与写入类拆成两个工具：Guarded/Build 档位自动
	// 放行读取，只有 click/type 才弹审批。未安装 Chromium 系浏览器时不阻塞启动。
	browserTool := builtin.NewBrowserTool(ctx)
	browserTool.SetExecutableProvider(func() string {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.Config.Browser.Executable
		}
		if cfg != nil {
			return cfg.Browser.Executable
		}
		return ""
	})
	browserTool.SetShowWindowProvider(func() bool {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.Config.Browser.IsShowWindow()
		}
		if cfg != nil {
			return cfg.Browser.IsShowWindow()
		}
		return false
	})
	browserTool.SetBackendProvider(func() string {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.Config.Browser.BackendValue()
		}
		if cfg != nil {
			return cfg.Browser.BackendValue()
		}
		return config.BrowserBackendChromedp
	})
	browserTool.SetMuteAudioProvider(func() bool {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.Config.Browser.IsMuteAudio()
		}
		if cfg != nil {
			return cfg.Browser.IsMuteAudio()
		}
		return true
	})
	browserTool.SetLaunchArgsProvider(func() []string {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.Config.Browser.LaunchArgs
		}
		if cfg != nil {
			return cfg.Browser.LaunchArgs
		}
		return nil
	})
	browserTool.SetCDPEndpointProvider(func() string {
		if runtimeRef != nil && runtimeRef.Config != nil {
			return runtimeRef.Config.Browser.CDPEndpoint
		}
		if cfg != nil {
			return cfg.Browser.CDPEndpoint
		}
		return ""
	})
	_ = reg.Register(browserTool)
	_ = reg.Register(builtin.NewBrowserActTool(browserTool.Mgr))

	// 4.5 技能系统 (1)
	//
	// 启动与切工作区共用 defaultSkillSources：用户级优先于项目级（与原版 ZCode 一致），
	// 同名技能按来源优先级裁决，而不是「谁最后扫到谁生效」。
	skillSources := defaultSkillSources(rcfg.WorkspacePath, rcfg.WorkspacePath)
	skillReg := buildSkillRegistry(cfg.SkillOverrides, skillSources)
	skillTool := skills.NewSkillTool(skillReg)
	_ = reg.Register(skillTool)

	// 4.5.1 按需加载的工具检索入口 (1)
	//
	// 必须早于 MCP 与插件投影注册，且它自己不是 Deferrable：按需加载模式下
	// 模型能看到的检索入口只有这一个，它若也被延迟就永远无法取回任何 schema。
	// 工具持有 Registry 指针而不是元数据快照：插件重投影后新增/下线的工具
	// 必须立刻可检索，不能等重启。
	_ = reg.Register(&builtin.ToolSearchTool{Registry: reg})

	// 4.6 规划模式与交互提问门禁 (3)
	//
	// 计划模式是**会话级**状态：A 会话进入计划模式不能拦住 B 的写操作，
	// 两个会话同时提交方案时各自的等待通道也不能互相覆盖。
	// 因此用 Registry 按会话持有 Controller，工具从执行期 ctx 解析。
	//
	// plansDir 只是兜底：ExitPlanMode 执行时若 ctx 带项目根，会落到
	// <project>/.cofellow/plans（同一项目多会话共用目录、随项目清理）；
	// CLI / 无项目身份时才写这里，避免所有项目的方案混在一个全局目录。
	plansDir := filepath.Join(config.AppHome(), "plans")
	planReg := plan.NewRegistry(func(sessionID string) *plan.Controller {
		c := plan.NewController()
		c.SetPlanDirectory(plansDir)
		return c
	})
	_ = reg.Register(plan.NewEnterPlanModeToolWithRegistry(planReg))
	_ = reg.Register(plan.NewExitPlanModeToolWithRegistry(planReg))
	_ = reg.Register(plan.NewAskUserQuestionToolWithRegistry(planReg))
	// planCtrl 是「无会话身份」时（CLI、e2e、未绑定会话的调用）的兜底实例。
	//
	// 它必须注册进 Registry：工具执行期按 tools.SessionFromContext(ctx) 取 Controller，
	// CLI 拿不到身份时 sessionID 为 ""，走的就是 planReg.For("")。若这里只 new 一个
	// 独立实例，宿主持有的 PlanCtrl 与工具实际用到的对象不同，
	// SetAnswerResolver / ApprovePlan 全部落到孤儿上：工具侧永久阻塞在提问/审批，
	// CLI 答复则报 request stale。SetFallback 让两者成为同一个对象。
	planCtrl := plan.NewController()
	planCtrl.SetPlanDirectory(plansDir)
	planReg.SetFallback(planCtrl)
	// 提问自动继续：默认开启；已有与之后创建的 Controller 都继承同一开关。
	planReg.SetAskAutoContinue(cfg.Behavior.IsAskAutoContinue())

	// 4.6.1 权限服务：模式/规则来自配置，bash 风险交给 AST 分析。
	// 默认不挂到 TurnLoop：UI 审批器接线前 dangerous 命令会因无人应答被拒绝，
	// 因此由 SetPermissionBroker 显式启用。
	permSvc := permission.NewService(permission.Options{
		Mode:            permission.ParseMode(cfg.Permission.Mode),
		Allow:           toPermissionRules(cfg.Permission.Allow),
		Ask:             toPermissionRules(cfg.Permission.Ask),
		Deny:            toPermissionRules(cfg.Permission.Deny),
		DisallowedTools: cfg.Permission.DisallowedTools,
	}, toolRiskLevel)
	// 按会话判定计划模式：有 SessionID 时看该会话自己的状态。
	permSvc.SetPlanModeProvider(planCtrl.IsInPlanMode)
	permSvc.SetPlanModeProviderFor(planReg.IsInPlanModeFor)
	// 方案批准后把 allowed_prompts 转成**该会话**的工具授权；方案文件按会话分。
	// Registry 构造时已给每个 Controller 注入 plansDir 与 fixed sessionID，
	// 这里补的是授权回调（需要知道授给哪个会话）。
	planReg.SetGrantHandler(func(sessionID string, grants []plan.AllowedPrompt) {
		names := make([]string, 0, len(grants))
		for _, g := range grants {
			names = append(names, g.Tool)
		}
		permSvc.GrantToolsFor(sessionID, names)
	})
	planCtrl.SetGrantHandler(func(grants []plan.AllowedPrompt) {
		names := make([]string, 0, len(grants))
		for _, g := range grants {
			names = append(names, g.Tool)
		}
		permSvc.GrantTools(names)
	})
	planCtrl.SetPlanDirectory(plansDir)

	// 4.7 子智能体架构 (4)
	subagentMgr = subagent.NewManager(reg, modelClient)
	// 构造期登记的模型身份：无 ctx 的编程式派生（测试/嵌入调用）用它做用量归属。
	// 正常路径（Agent 工具）优先继承父轮模型，见 subagent.SpawnOptions.ParentModel。
	identityProvider, identityModel := modelIdentity(cfg)
	subagentMgr.SetModelIdentity(identityProvider, identityModel)
	// 子代理派生的后台 bash 由它自己持有：取消子代理时要按 owner 收掉，
	// 否则「停止」只停了轮次，进程还在后台跑（原版 subagent_child scope）。
	subagentMgr.SetBackgroundManager(bgManager)
	// 上下文预算与摘要器必须与父级同源，否则子代理会回落到 32k 预算且只能
	// 本地裁剪：长探索任务反复撞线 → 工具输出被清空 → 重读同一批文件，形成死循环。
	// 摘要器按「子代理实际使用的客户端」构造，规格的模型覆盖才不会走错模型。
	subagentMgr.SetBudgetOptions(deriveBudgetOptions(cfg))
	subagentMgr.SetSummarizerFactory(func(client loop.ModelClient) corecontext.Summarizer {
		return newModelSummarizer(client)
	})
	// 规格里的 `skills:` 由 Manager 在派生时预加载技能正文；不注入注册表，
	// 该字段就是一条被静默忽略的配置。技能热重扫后会在 reloadSkillsNow 里同步。
	subagentMgr.SetSkillRegistry(skillReg)
	// 服务端联网覆盖搜索时，子代理也必须禁用本地搜索工具：
	// 内置 explore 规格的白名单里写着 WebSearch / web_fetch，不叠黑名单的话
	// 子代理仍能绕开服务端搜索直接打搜索 API（双份计费）。
	subagentMgr.SetGlobalDisallowedTools(model.LocalSearchToolNames(cfg.Model.BuiltinTools))
	subagentMgr.SetAlwaysBackground(cfg.Behavior.IsAgentAlwaysBackground())
	// 用户级默认指令同样适用于子智能体（对齐原版子智能体上下文）。
	subagentMgr.SetUserInstructions(userInstructionsContent())
	// 子代理提示词里的 Working Directory 必须与工具根一致：工具实例复用父级
	// （已绑定工作区），若提示词仍写 "."，模型会按错误路径推理相对路径。
	subagentMgr.SetWorkspacePath(rcfg.WorkspacePath)
	// 事件镜像：订阅方是父界面（UI 切到子代理卡），CLI/无头路径可以不接。
	// 多订阅而非覆盖：以后日志/网关再接一路时不会顶掉 UI（AddSink 返回取消函数，
	// Runtime 生命周期内保持订阅，Close 时由 Manager 一起回收）。
	if rcfg.Callbacks != nil && rcfg.Callbacks.OnSubagentEvent != nil {
		subagentMgr.AddSink(rcfg.Callbacks.OnSubagentEvent)
	}
	// 子智能体的模型覆盖由设置页写入每个规格的 ModelSelection；
	// Manager 只有在拿到工厂时才会为它构造独立客户端，否则覆盖静默失效、
	// 所有子代理都跑父模型。这里把「选择 → 配置 → 客户端」接到同一条解析链上。
	subagentMgr.SetModelClientFactory(func(sel subagent.ModelSelection) loop.ModelClient {
		return subagentModelClient(sel)
	})
	// 预算按子代理**实际模型**推导：子代理可能继承父轮模型或规格覆盖，
	// 窗口与全局不同时沿用全局预算会让压缩阈值错位（1M 窗口按 64k 压缩）。
	subagentMgr.SetBudgetFactory(subagentBudgetFor)
	_ = reg.Register(subagent.NewAgentTool(subagentMgr))
	_ = reg.Register(subagent.NewSendMessageTool(subagentMgr))
	// TaskOutput / TaskStop：父 Agent 不阻塞地读取进度、停止跑偏的后台子代理。
	_ = reg.Register(subagent.NewTaskOutputTool(subagentMgr, bgManager))
	// TaskStop / TaskOutput 需要与主循环共用通知源：后台命令与后台子代理
	// 的完成通知在下一个模型步前一起被取走。
	backgroundNotifier := loop.BackgroundTaskNotifier(bgManager)
	if subagentMgr != nil {
		backgroundNotifier = compositeBackgroundNotifier{bgManager, subagentMgr}
	}
	_ = reg.Register(subagent.NewTaskStopTool(subagentMgr, bgManager))

	// 4.8 自动化调度与闲时计算 (7)
	//
	// 调度循环不再在构造期直接 Start：owner 租约、runner/host 装配与执行器注入
	// 都发生在 Runtime 构造完成后（见 StartAutomation）。构造期启动会出现
	// 「循环先跑、runner 还是 nil」的启动窗口，把到期任务误判成执行失败。
	autoStore, err := automation.NewStore(filepath.Join(config.AppHome(), "automations.json"))
	if err != nil {
		return nil, fmt.Errorf("failed to init automation store: %w", err)
	}
	autoSched := automation.NewScheduler(autoStore, nil)

	// 工具上下文捕获器在 Runtime 装配完成后回填（需要读 Config / Permission）。
	automationCtx := &automation.ToolContextProviders{}
	offpeakQueue := automation.NewOffPeakQueueWithStore(autoStore)
	_ = reg.Register(automation.NewCronCreateTool(autoSched, automationCtx))
	_ = reg.Register(automation.NewCronListTool(autoSched))
	_ = reg.Register(automation.NewCronUpdateTool(autoSched))
	_ = reg.Register(automation.NewCronDeleteTool(autoSched))
	_ = reg.Register(automation.NewCronPauseSelfTool(autoSched))
	_ = reg.Register(automation.NewOffPeakCreateTool(offpeakQueue, automationCtx))
	_ = reg.Register(automation.NewOffPeakListTool(offpeakQueue))

	// 4.9 用户配置的外部 MCP 服务器：在 Runtime 构造完成后后台挂载。
	//
	// 这里不再同步连接：每个 server 的握手预算默认 30s，串行挂载会把窗口
	// 拖到几十秒后才出现。连接状态与失败原因由 Runtime.MCPStatus 暴露给设置页。

	// 4.10 挂载插件市场已安装插件（Skills 与 MCP Tools）
	//
	// 懒启动：ProjectAll 只登记 MCP server 与工具元数据，不 spawn 子进程。
	// 应用启动/空闲时不应有任何插件宿主进程（每个宿主约 70–150MB）。
	pluginStore := plugin.NewStore(plugin.DefaultPluginsDir())
	_ = pluginStore.EnsureDirectories()
	// 清掉旧版本自动写入、现在不再默认提供的市场源（Claude 官方市场）。
	// 记录已落盘，只改种子逻辑无法让它从用户列表里消失。
	_ = pluginStore.PruneAutoSeededMarketplaces()
	// 插件工具按执行目录投影，**不再注册进全局 Registry**：同名插件在多个
	// 项目启用时，各自会话的注册表各有一份（见 plugin_targets.go）。
	pluginTargets := make(map[string]*pluginTarget)
	var pluginProj *plugin.Projector
	var pluginToolNames []string
	if t, err := newPluginTarget(ctx, pluginStore, cfg, rcfg.WorkspacePath, rcfg.WorkspacePath, true); err == nil && t != nil {
		pluginTargets[pluginTargetKey(t.execDir, "")] = t
		pluginProj = t.proj
		pluginToolNames = t.names
	}

	// 5. 初始化记忆双阶段召回与提炼器（仅在 memory.enabled 时接入 TurnLoop）
	memoryEnabled := cfg.MemoryEnabled()
	var retriever *recall.MemoryRetriever
	var extractor *extraction.MemoryExtractor
	if memoryEnabled {
		selector := recall.NewModelSelector(modelClient)
		retriever = recall.NewMemoryRetriever(memStore, selector)

		extractorImpl := extraction.NewModelExtractor(modelClient)
		extractor = extraction.NewMemoryExtractor(memStore, extractorImpl)
	}

	// 6. 装配主执行循环 TurnLoop
	// 关闭记忆时接口必须显式传 nil：typed-nil 指针装进接口会变成非 nil，
	// TurnLoop 的 `opts.Retriever != nil` 判断就会失效。
	var loopRetriever loop.MemoryRetriever
	var loopExtractor loop.MemoryExtractor
	if retriever != nil {
		loopRetriever = retriever
	}
	if extractor != nil {
		loopExtractor = extractor
	}

	// 4.11 加载全局生命周期与工具执行钩子 (Hooks)
	// 插件声明的 hooks 与用户配置合并后交给同一个 Runner：用户配置在前（优先执行），
	// 插件 hooks 追加在后；两者都不落盘到对方的存储里。
	hooksCfg, _ := hooks.LoadHooks()
	hooksCfg = plugin.HooksConfigWithPluginsForWorkspace(hooksCfg, pluginStore, plugin.NormalizeWorkspaceKey(rcfg.WorkspacePath))
	var hooksRunner *hooks.Runner
	if hooksCfg != nil {
		hooksRunner = hooks.NewRunner(hooksCfg)
	}

	systemPrompt := composeSystemPrompt(defaultSystemPrompt)
	projectInstructions, projectInstructionsPath := config.LoadProjectInstructions(rcfg.WorkspacePath)
	memoryRoot := ""
	if memoryEnabled && memStore != nil {
		memoryRoot = memStore.BaseDir()
	}
	// Bash 工具实际执行用的 shell：与 bash 工具 / hooks 共用同一份 Resolve()。
	// 仅用于告诉模型「命令在什么方言里执行」，不改变执行路径本身。
	shellDesc := shell.Describe()
	loopOpts := loop.TurnLoopOptions{
		MaxSteps:   maxStepsOf(cfg),
		BudgetOpts: deriveBudgetOptions(cfg),
		// 平台与 Bash 工具的实际执行 shell：写进系统提示词的环境块，
		// 让模型在 Windows（PowerShell / cmd.exe）下不要按 POSIX 写 ls/cat。
		// 探测在这里做（装配层），内核只接收字符串。
		Platform:  runtime.GOOS,
		ShellName: shellDesc.Name,
		ShellRule: shellDesc.Rule,
		// Summarizer 在 loop 构造后换成跟随 GetModel 的 provider（见下）。
		Retriever: loopRetriever,
		Extractor: loopExtractor,
		// 语义召回默认关闭：只注入 MEMORY.md 索引，模型按需读取。
		SemanticRecall:          cfg.MemorySemanticRecallEnabled(),
		MemoryRoot:              memoryRoot,
		ProjectInstructions:     projectInstructions,
		ProjectInstructionsPath: projectInstructionsPath,
		WorkspacePath:           rcfg.WorkspacePath,
		PlanFileReference:       true,
		PlanFallbackDir:         filepath.Join(config.AppHome(), "plans"),
		// 构造期 r.Config 尚未赋值，能力判定直接用入参 cfg。
		SkillsPrompt:  skillReg.FormatSkillsPromptExcluding(disabledSkillsForBuiltinToolsOf(cfg)),
		ReplyLanguage: cfg.Behavior.ReplyLanguageValue(),
		ToolImages:    cfg.Model.SupportsVision,
		// 工具加载策略：默认按需（MCP/插件工具只公告名称，模型用 ToolSearch 取回）。
		ToolLoading: toolLoadingMode(cfg),
		// 工具生命周期事件（可选）：直接透传给 UI 订阅方。
		OnToolStart:     toolStartCallback(rcfg.Callbacks),
		OnToolEnd:       toolEndCallback(rcfg.Callbacks),
		SystemPrompt:    systemPrompt,
		ErrorClassifier: classifyTurnErrorForLoop,
		Hooks:           hooksRunner,
		BackgroundTasks: backgroundNotifier,
		// 服务端联网已覆盖搜索能力时，本地 WebSearch / web_fetch 必须连执行
		// 一起禁掉：只摘 schema 时模型仍能直接调用它们，导致服务端与直连
		// 各搜一次（双份计费）并出现两套结果卡片。
		DisallowedTools: model.LocalSearchToolNames(cfg.Model.BuiltinTools),
	}
	agentLoop := loop.NewTurnLoop(reg, modelClient, loopOpts)
	// 摘要器跟随「此刻」的模型：ApplyConfig 热切换 SetModel 后，压缩仍用新客户端。
	agentLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
		o.Summarizer = newModelSummarizerFor(agentLoop.GetModel)
	})
	// 模型身份只用于使用统计的模型归属（不参与网络请求）。
	agentLoop.SetModelInfo(cfg.Selection.ProviderID, cfg.Selection.ModelID)
	agentLoop.SetModelFingerprint(config.ModelFingerprint(cfg.Model))

	runtime := &Runtime{
		skillSources:       skillSources,
		skillOverrides:     config.NormalizeSkillOverrides(cfg.SkillOverrides),
		systemPrompt:       systemPrompt,
		workspacePath:      rcfg.WorkspacePath,
		pluginWorkspaceKey: plugin.NormalizeWorkspaceKey(rcfg.WorkspacePath),
		workspaceTools:     workspaceTools,
		skillTool:          skillTool,
		Config:             cfg,
		Registry:           reg,
		SkillReg:           skillReg,
		SubagentMgr:        subagentMgr,
		PlanCtrl:           planCtrl,
		PlanReg:            planReg,
		Permission:         permSvc,
		HooksRunner:        hooksRunner,
		Scheduler:          autoSched,
		OffPeakQueue:       offpeakQueue,
		Background:         bgManager,
		backgroundNotifier: backgroundNotifier,
		automationCtx:      automationCtx,
		browserTool:        browserTool,
		MemStore:           memStore,
		Knowledge:          knowledgeSvc,
		SessStore:          sessStore,
		ModelClient:        modelClient,
		TurnLoop:           agentLoop,
		todoStore:          todoStore,
		Retriever:          retriever,
		Extractor:          extractor,
		memoryEnabled:      memoryEnabled,
		webSearchCfg:       cfg.WebSearch,
		webFetchCfg:        cfg.WebFetch,
		// 初始指纹与构造期客户端一致，ApplyConfig 才能据此判断「真的变了才重建」。
		modelFingerprint: config.ModelFingerprint(cfg.Model),
		PluginStore:      pluginStore,
		PluginProj:       pluginProj,
		pluginToolNames:  pluginToolNames,
		pluginTargets:    pluginTargets,
		mcpClients:       make(map[string]*mcp.Client),
		mcpPoolServer:    make(map[string]string),
		mcpToolNames:     make(map[string][]string),
		mcpDiscovered:    make(map[string][]mcp.DiscoveredTool),
		mcpLastUsed:      make(map[string]time.Time),
		mcpInFlight:      make(map[string]int),
		mcpRetired:       make(map[string][]*mcp.Client),
		mcpPending:       make(map[string]bool),
		mcpServerLocks:   make(map[string]*sync.Mutex),
		mcpFingerprints:  make(map[string]string),
		mcpScopes:        make(map[string]string),
		mcpStatuses:      make(map[string]MCPServerStatus),
		Callbacks:        rcfg.Callbacks,
	}
	runtimeRef = runtime
	// 主 TurnLoop（草稿/无会话路径）同样每轮注入 agent listing 并刷新规格快照。
	if runtime.TurnLoop != nil {
		runtime.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.OnTurnStart = runtime.turnStart
			o.AgentListing = func() string {
				return runtime.agentListingFor(runtime.workspacePath, runtime.projectRoot)
			}
		})
	}
	// 子代理规格里的 `skills:` 与插件 agents 都按父轮项目解析。
	subagentMgr.SetSkillRegistryResolver(runtime.skillsRegistryFor)
	subagentMgr.SetPluginAgentDirsResolver(func(projectRoot string) []string {
		if runtime.PluginStore == nil {
			return nil
		}
		return plugin.LoadPluginAgentDirsForWorkspace(runtime.PluginStore, plugin.NormalizeWorkspaceKey(projectRoot))
	})
	// 4.4.5 知识库检索、读取与目录 (3)
	//
	// 必须在 runtimeRef 就绪后注册：作用域按会话读取运行时状态（输入框启用哪些库），
	// 用闭包而不是构造期快照，会话切换与启用项变化都能立刻生效。
	if knowledgeSvc != nil {
		scope := func(sessionID string) []string {
			runtime.knowledgeScopeMu.RLock()
			fn := runtime.knowledgeScope
			runtime.knowledgeScopeMu.RUnlock()
			if fn == nil {
				return nil
			}
			return fn(sessionID)
		}
		searchTool := builtin.NewKnowledgeSearchTool(knowledgeSvc)
		searchTool.Scope = scope
		readTool := builtin.NewKnowledgeReadTool(knowledgeSvc)
		readTool.Scope = scope
		listTool := builtin.NewKnowledgeListTool(knowledgeSvc)
		listTool.Scope = scope
		manageTool := builtin.NewKnowledgeManageTool(knowledgeSvc)
		manageTool.Scope = scope
		_ = reg.Register(searchTool)
		_ = reg.Register(readTool)
		_ = reg.Register(listTool)
		_ = reg.Register(manageTool)
	}
	// 回合边界动态刷新 MCP 工具面：配置没变但 server 端工具集变了时，
	// 下一轮请求也能看到新工具。刷新在后台协程里跑，不阻塞本轮。
	agentLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
		o.OnTurnStart = runtime.RefreshMCPToolsAsync
	})
	// 宿主侧上下文捕获：CronCreate/OffPeakCreate 的权限、模型与工作区只从这里取，
	// 模型入参里没有这些字段（A22/A7）。
	automationCtx.DefaultWorkspace = func() string { return runtime.workspacePath }
	automationCtx.PermissionForSession = func(sessionID, _ string) string {
		if runtime.Permission != nil && sessionID != "" {
			if mode := runtime.Permission.ModeFor(sessionID); mode != "" {
				return string(mode)
			}
		}
		if runtime.Config != nil {
			return runtime.Config.Permission.Mode
		}
		return ""
	}
	automationCtx.ModelForSession = func(sessionID, ws string) *automation.ModelSelection {
		if runtime.SessStore != nil && sessionID != "" {
			if sess, err := runtime.SessStore.LoadSession(sessionID); err == nil && sess != nil {
				if sess.ProviderID != "" && sess.ModelID != "" {
					return &automation.ModelSelection{
						ProviderID:     sess.ProviderID,
						ModelID:        sess.ModelID,
						ReasoningLevel: sess.ReasoningLevel,
					}
				}
			}
		}
		_ = ws
		if runtime.Config != nil && runtime.Config.Selection.ProviderID != "" {
			return &automation.ModelSelection{
				ProviderID:     runtime.Config.Selection.ProviderID,
				ModelID:        runtime.Config.Selection.ModelID,
				ReasoningLevel: runtime.Config.Selection.ReasoningLevel,
			}
		}
		return nil
	}
	// 会话已有的项目归属是工作区兜底：worktree 会话的 workspace 是 worktree
	// 目录，按路径匹配不到项目根，但会话记录的 ProjectID 仍然可靠。
	automationCtx.ProjectIDForSession = func(sessionID string) string {
		if runtime.SessStore == nil || sessionID == "" {
			return ""
		}
		if sess, err := runtime.SessStore.LoadSession(sessionID); err == nil && sess != nil {
			return sess.ProjectID
		}
		return ""
	}

	// 执行器必须在构造期就位：手动「立即运行」和 UI/CLI 的显式 Trigger 不依赖
	// 调度循环是否已启动。调度循环本身由 StartAutomation 在宿主装配完成后启动。
	runtime.Scheduler.SetRunExecutor(runtime.executeAutomationRun)
	runtime.Scheduler.SetOffPeakExecutor(runtime.OffPeakQueue, runtime.executeOffPeakTask, runtime.systemIdleForOffPeak)
	// 启动期就把插件子代理目录交给 subagent.Store，避免首次会话看不到插件代理。
	runtime.syncPluginAgentDirs()
	// 用户配置的 MCP 连接在后台建立：窗口不必等待任何外部 server 握手。
	runtime.startMCPMount()
	// 空闲连接巡检：会话分池后每个会话独占一套 MCP 子进程，必须能在没有
	// 新回合的时候按空闲阈值回收（对齐原版 30s 空闲关连接的口径）。
	runtime.startMCPIdleSweeper(ctx)
	// 技能目录监听：技能生成器/用户手写 SKILL.md 后，几秒内自动进入 / 菜单
	// 与下一轮系统提示词，不必手动点刷新。ctx 无 Done（测试里的 Background）
	// 时不启动，避免测试进程留下永久 ticker。
	if ctx.Done() != nil {
		runtime.WatchSkills(ctx, 0)
		// 子代理定义目录同理：外部编辑 agents/*.md 或切换启用态后，
		// 下一次派发即可看到新规格，不必重启应用。
		runtime.WatchSubagents(ctx, 0)
	}
	return runtime, nil
}

// SetAutomationFinished 注册「定时任务一次执行结束」回调（宿主发桌面通知用）。
//
// 定时任务是无人值守的：执行结果原先只写 LastOutput/LastError 字段，
// 用户不看列表就不知道跑没跑成功（automation-parity-spec A16）。
// 回调在任务协程上同步调用，实现方不得阻塞——通知要异步发出。
// Scheduler 为 nil（未启用自动化）时是空操作。
func (r *Runtime) SetAutomationFinished(fn func(id, title string, err error)) {
	if r == nil || r.Scheduler == nil || fn == nil {
		return
	}
	r.Scheduler.SetOnFinished(func(a *automation.Automation, _ string, err error) {
		if a == nil {
			return
		}
		fn(a.ID, a.Title, err)
	})
}

// SetTurnService 注入 Agent 服务层，供自动化/闲时任务复用统一轮次编排。
//
// 必须在 StartAutomation 之前调用：后台执行若绕开 service，就绕开了
// seat 队列与落盘收尾，会与用户正在进行的对话并发写同一份会话。
func (r *Runtime) SetTurnService(svc *service.Service) {
	r.turnService = svc
	if svc == nil || r.SubagentMgr == nil {
		return
	}
	// 子代理完成通知的两个方向：
	//   - 父轮运行中：TurnLoop 经 backgroundNotifier 在下一步前取走；
	//   - 父会话空闲：Manager 回调 Runtime，由 Service 起一个合成回合唤醒。
	svc.SetSubagentNotifications(r.SubagentMgr)
	r.SubagentMgr.SetBackgroundWake(func(sessionID string) {
		r.wakeSubagent(sessionID)
	})
	// 后台 bash 与子代理共用空闲唤醒：bash 完成时也走同一条合成轮次链路。
	if r.backgroundNotifier != nil {
		svc.SetBackgroundWakeSource(r.backgroundNotifier)
	}
	// 后台 bash 退出时主动唤醒空闲父会话（此前只有被动 drain，父轮结束后
	// 完成的通知永远没人取——「后台任务完成后主会话不继续」的根因）。
	if r.Background != nil {
		r.Background.SetWake(func(sessionID string) {
			r.wakeSubagent(sessionID)
		})
	}

	// 子智能体的完整对话落盘成只读子会话，并把它的执行事件转发进
	// 服务层事件环——手机 / Web / 桌面因此能用同一套
	// /api/sessions/{id} 与 /api/sessions/{id}/events 看实时输出。
	//
	// 放在这里而不是构造期：事件环属于 Service，Service 由宿主在
	// Runtime 装配完成后注入（桌面/Web/远控共用同一条装配路径）。
	if r.SessStore != nil {
		r.SubagentMgr.SetSessionRecorder(newSubagentSessionRecorder(r.SessStore))
		// 冷恢复：进程重启后对历史子智能体的 SendMessage 可以从子会话续跑，
		// 而不是只能报 not found。
		r.SubagentMgr.SetSessionLoader(newSubagentSessionLoader(r.SessStore))
	}
	r.SubagentMgr.SetTurnSinkFactory(func(sessionID string) types.TurnSink {
		return &types.SeqSink{SessionID: sessionID, OnEvent: svc.EmitTurnEvent}
	})
	// 实例表只读视图：列表接口用它补上「刚派发、尚未落盘」的子智能体，
	// 以及进程内才准确知道的 failed 终态。
	svc.SetSubagentInstanceSource(subagentInstanceAdapter{mgr: r.SubagentMgr})
}

// subagentInstanceAdapter 把 subagent.Manager 的实例快照翻译成服务层类型。
//
// 为什么不直接让 service 依赖 core/subagent：服务层只需要「有哪些、什么状态」，
// 让它认识子智能体的执行细节会让 CLI 与测试被迫构造一个真实 Manager。
type subagentInstanceAdapter struct {
	mgr *subagent.Manager
}

// ListSubagentInstances 实现 service.SubagentInstanceSource。
func (a subagentInstanceAdapter) ListSubagentInstances() []service.LiveSubagentInstance {
	if a.mgr == nil {
		return nil
	}
	instances := a.mgr.ListLiveInstances()
	out := make([]service.LiveSubagentInstance, 0, len(instances))
	for _, inst := range instances {
		out = append(out, service.LiveSubagentInstance{
			AgentID:          inst.AgentID,
			SubagentType:     inst.SubagentType,
			Title:            inst.Title,
			Status:           inst.Status,
			Summary:          inst.Summary,
			StartedAt:        inst.StartedAt,
			ParentSessionID:  inst.ParentSessionID,
			ParentToolCallID: inst.ParentToolCallID,
			SessionID:        inst.SessionID,
		})
	}
	return out
}

// StartAutomation 启动调度循环（在手/CLI/Web 宿主装配完成后调用）。
//
// 与构造期启动的区别：调度循环一旦启动就会认领到期任务，
// 那时服务层与执行器必须已经就绪，否则启动窗口内的任务会被记成
// 「no runner attached」的业务失败（A11）。只有 owner 租约持有者才真正跑循环。
func (r *Runtime) StartAutomation(ctx context.Context) {
	if r.Scheduler == nil {
		return
	}
	r.Scheduler.Start(ctx)
}

// systemIdleForOffPeak 报告当前是否适合消费闲时任务。
//
// 策略（automation-parity-spec §4.7 / D5）：没有用户轮次在跑时才消费，
// 避免后台任务和用户抢同一份模型配额与 CPU。没有 seat 注册表时（CLI/无头）
// 视为空闲。
func (r *Runtime) systemIdleForOffPeak() bool {
	if r.turnService == nil {
		return true
	}
	return r.turnService.Seats().RunningCount() == 0
}

// ReprojectPlugins 重建插件投影：重新读安装/启用态，重置 skills 与 MCP 工具，
// 并同步更新 TurnLoop 的技能提示词。UI 里装完或启停插件后调用。
func (r *Runtime) ReprojectPlugins(ctx context.Context) error {
	if r.PluginStore == nil {
		return nil
	}

	// 按执行目录重建插件投影与工具。插件工具不进全局 Registry，
	// 由 pushPluginRegistries 注入各会话自己的注册表。
	if err := r.reprojectPluginTargets(ctx, true); err != nil {
		r.refreshPluginWorkspaceState()
		return err
	}
	r.refreshPluginWorkspaceState()
	return nil
}

// refreshPluginWorkspaceState 按**当前活动项目**刷新技能注册表、提示词、
// hooks 与子代理目录，并把 PluginProj 指针指向当前项目的投影。
//
// 切工作区（不重建其他目录的投影）与插件变更（重建全部）都要走它。
func (r *Runtime) refreshPluginWorkspaceState() {
	if r.PluginStore == nil {
		return
	}
	skillReg := buildSkillRegistry(r.currentSkillOverrides(), r.skillSourcesSnapshot())
	plugin.LoadPluginSkillsForWorkspace(r.PluginStore, skillReg, r.pluginWorkspaceKey)
	r.setSkillRegistry(skillReg)
	if r.skillTool != nil {
		r.skillTool.SetRegistry(skillReg)
	}
	if r.TurnLoop != nil {
		r.TurnLoop.SetSkillsPrompt(skillReg.FormatSkillsPromptExcluding(r.disabledSkillsForBuiltinTools()))
	}
	r.refreshSessionRunnerSkills()
	r.ReloadHooks()
	r.syncPluginAgentDirs()

	r.pluginMu.Lock()
	if t := r.lookupPluginTarget("", absOrSelf(r.workspacePath)); t != nil {
		r.PluginProj = t.proj
		r.pluginToolNames = append([]string(nil), t.names...)
	}
	r.pluginMu.Unlock()
}

func (r *Runtime) syncPluginAgentDirs() {
	if r.SubagentMgr == nil || r.PluginStore == nil {
		return
	}
	if store := r.SubagentMgr.Store(); store != nil {
		store.SetPluginAgentDirs(plugin.LoadPluginAgentDirsForWorkspace(r.PluginStore, r.pluginWorkspaceKey))
	}
	r.SubagentMgr.Reload()
}

// PluginCommands 返回当前已启用插件提供的斜杠命令快照，供 `/` 菜单展示与展开。
func (r *Runtime) PluginCommands() []plugin.ProjectedCommand {
	if r == nil || r.PluginStore == nil {
		return nil
	}
	return plugin.LoadPluginCommandsForWorkspace(r.PluginStore, r.pluginWorkspaceKey)
}

// ReloadSkills 重新扫描全部技能目录并热更新技能注册表与 SkillTool。
//
// 必须重建注册表而不是往旧表里再扫一遍：后者不会移除已删除/改名的技能，
// 用户点了「重新扫描」却仍能看到已删掉的条目。
func (r *Runtime) ReloadSkills() {
	r.reloadSkillsNow()
}

// ReloadSkillsWithConfig 用一份最新的配置快照重扫技能。
//
// 设置页/Web 切换技能开关时先用它更新覆盖快照，再重建注册表；
// 这样不必等配置文件监听器把 Runtime.Config 换成新指针。
func (r *Runtime) ReloadSkillsWithConfig(cfg *config.AppConfig) {
	if r == nil {
		return
	}
	if cfg != nil {
		r.setSkillOverrides(cfg.SkillOverrides)
	}
	r.reloadSkillsNow()
}

func (r *Runtime) reloadSkillsNow() {
	if r == nil {
		return
	}
	skillReg := buildSkillRegistry(r.currentSkillOverrides(), r.skillSourcesSnapshot())
	// 插件技能不在磁盘来源里，重建后必须补注册，否则刷新会把插件技能全部抹掉。
	if r.PluginStore != nil {
		plugin.LoadPluginSkillsForWorkspace(r.PluginStore, skillReg, r.pluginWorkspaceKey)
	}

	r.setSkillRegistry(skillReg)
	if r.skillTool != nil {
		r.skillTool.SetRegistry(skillReg)
	}
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetSkillRegistry(skillReg)
	}
	skillsPrompt := skillReg.FormatSkillsPromptExcluding(r.disabledSkillsForBuiltinTools())
	if r.TurnLoop != nil {
		r.TurnLoop.SetSkillsPrompt(skillsPrompt)
	}
	// 会话级 runner 各自持有 TurnLoopOptions，且技能来源跟工作区走：
	// 逐个按自己的目录重建，不能拿当前激活项目的清单广播。
	r.refreshSessionRunnerSkills()
	// Skill 工具是注册表里的一个实例，也要随技能内容变化换成新快照。
	r.pushScopeRegistries()
}

// PluginDiagnostics 返回当前插件投影器的诊断快照，供 UI 展示失败原因。
func (r *Runtime) PluginDiagnostics() []plugin.DiagnosticItem {
	r.pluginMu.RLock()
	proj := r.PluginProj
	r.pluginMu.RUnlock()
	if proj == nil {
		return nil
	}
	return proj.Diagnostics()
}

// ReloadUserInstructions 重新读取 {AppHome}/AGENTS.md 并热更新系统提示词。
//
// 生效边界：TurnLoop 只在会话历史没有 system message 时插入系统提示词，而历史里的
// system message 会随会话持久化；因此这里更新的是「之后新建会话」的首次装配。
// 已存在会话保留旧提示词，与原版「已保存，新会话生效」的承诺一致。
func (r *Runtime) ReloadUserInstructions() {
	prompt := composeSystemPrompt(defaultSystemPrompt)
	r.systemPromptMu.Lock()
	r.systemPrompt = prompt
	r.systemPromptMu.Unlock()
	if r.TurnLoop != nil {
		r.TurnLoop.UpdateOptions(func(opts *loop.TurnLoopOptions) {
			opts.SystemPrompt = prompt
		})
	}
	// 每会话 runner 也要同步：它们各自持有独立的 TurnLoopOptions，
	// 只更新主实例时多会话路径永远用旧提示词。
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		runner.UpdateOptions(func(opts *loop.TurnLoopOptions) { opts.SystemPrompt = prompt })
	})
	// 子智能体在下一次 Spawn 时读取新指令；已 spawn 的实例保留创建时的 system message。
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetUserInstructions(userInstructionsContent())
	}
}

// currentSystemPrompt 返回当前生效的系统提示词快照（含用户级默认指令）。
func (r *Runtime) currentSystemPrompt() string {
	r.systemPromptMu.RLock()
	defer r.systemPromptMu.RUnlock()
	return r.systemPrompt
}

// skillPrompt 返回当前技能提示词快照（执行轮装配用）。
func (r *Runtime) skillPrompt() string {
	reg := r.SkillRegistry()
	if reg == nil {
		return ""
	}
	return reg.FormatSkillsPromptExcluding(r.disabledSkillsForBuiltinTools())
}

// skillsPromptFor 返回某一个会话工作区的技能清单。
//
// 技能来源（执行目录 > 项目主目录 > 用户级）与插件启停覆盖都跟工作区走。
// 会话 runner 若读全局快照，就会拿到最近一次切项目后的清单：`/` 菜单与
// 模型看到的技能会串到别的项目。这里按该会话自己的执行目录重建一份。
//
// 调用点在 NewSessionRunner 的缓存未命中之后：一个会话+工作区只扫一次，
// 不是每条消息都扫。
func (r *Runtime) skillsPromptFor(executionDir, projectRoot string) string {
	return r.skillsRegistryFor(executionDir, projectRoot).FormatSkillsPromptExcluding(r.disabledSkillsForBuiltinTools())
}

// skillsRegistryFor 构造某个会话工作区可见的技能注册表（用户级 + 项目级 +
// 本项目插件技能）。会话的 SkillsPrompt 与 Skill 工具都读这份，避免提示词
// 列 A 的技能、Skill 工具却从 B 的注册表加载。
func (r *Runtime) skillsRegistryFor(executionDir, projectRoot string) *skills.Registry {
	sources := defaultSkillSources(executionDir, projectRoot)
	reg := buildSkillRegistry(r.currentSkillOverrides(), sources)
	if r.PluginStore != nil {
		plugin.LoadPluginSkillsForWorkspace(r.PluginStore, reg, plugin.NormalizeWorkspaceKey(projectRoot))
	}
	return reg
}

// turnStart 是每个轮次开始时的公共刷新：MCP 工具与子代理规格都按轮重读，
// 对齐原版「每轮加载 definitions」的语义（外部改动最迟下一轮生效）。
func (r *Runtime) turnStart() {
	r.RefreshMCPToolsAsync()
	if r.SubagentMgr != nil {
		r.SubagentMgr.InvalidateProjectSpecs()
	}
}

func (r *Runtime) agentListingFor(executionDir, projectRoot string) string {
	if r == nil || r.SubagentMgr == nil {
		return ""
	}
	return r.SubagentMgr.FormatAgentListingFor(executionDir, projectRoot)
}

// hooksConfigFor 返回某个项目主目录下的 hooks 配置：用户级 hooks + 该项目
// 启用的插件 hooks。
//
// 插件 hooks 带项目级启停，不能共用一份全局配置：A 项目的会话会触发
// B 项目的插件 hooks（甚至执行 B 的脚本）。
func (r *Runtime) hooksConfigFor(projectRoot string) *hooks.HooksConfig {
	userHooks, _ := hooks.LoadHooks()
	return plugin.HooksConfigWithPluginsForWorkspace(userHooks, r.PluginStore, plugin.NormalizeWorkspaceKey(projectRoot))
}

// ReloadHooks 重新读取用户 hooks 与插件 hooks，更新全局执行器和每个会话
// 自己的执行器。设置页保存 hooks、插件启停变化后调用。
func (r *Runtime) ReloadHooks() {
	if r.HooksRunner != nil {
		r.HooksRunner.UpdateConfig(r.hooksConfigFor(r.projectRoot))
	}
	r.refreshSessionRunnerHooks()
}

// refreshSessionRunnerHooks 按每个 runner 自己的项目根重建 hooks 执行器。
//
// 与会话 runner 用同一份执行器会让项目级插件 hooks 串项目；这里逐键替换，
// 而不是把当前激活项目的配置广播给所有会话。
func (r *Runtime) refreshSessionRunnerHooks() {
	type entry struct {
		runner  agentsession.TurnRunner
		project string
	}
	r.runnersMu.RLock()
	entries := make([]entry, 0, len(r.sessionRunners))
	for key, runner := range r.sessionRunners {
		entries = append(entries, entry{runner: runner, project: r.runnerMemoryRoot[key]})
	}
	r.runnersMu.RUnlock()
	byProject := make(map[string]*hooks.HooksConfig, len(entries))
	for _, e := range entries {
		cfg, ok := byProject[e.project]
		if !ok {
			cfg = r.hooksConfigFor(e.project)
			byProject[e.project] = cfg
		}
		runnerHooks := hooks.NewRunner(cfg)
		e.runner.UpdateOptions(func(o *loop.TurnLoopOptions) { o.Hooks = runnerHooks })
	}
}

// localSearchToolDenylist 返回「模型已启用服务端联网，本地搜索工具应禁止」的名单。
//
// 只摘 schema 是不够的：注册表里还留着 WebSearch / web_fetch 时，模型仍能
// 直接调用它们，于是同一问题被服务端与直连各搜一次（双份计费），界面上还会
// 出现两套结果卡片。这里把名单交给 loop 的 DisallowedTools，使「看不见」与
// 「不能执行」成为同一件事。
//
// 口径与请求层完全一致（共用 model.LocalSearchToolNames），不会出现
// 「请求里摘了、执行时没摘」这种只能靠日志发现的偏差。
func (r *Runtime) localSearchToolDenylist() []string {
	if r == nil || r.Config == nil {
		return nil
	}
	return model.LocalSearchToolNames(r.Config.Model.BuiltinTools)
}

// disabledSkillsForBuiltinTools 返回因服务端联网而应从技能清单里下架的技能名。
//
// 为什么必须下架：`web-search` 技能的正文通篇讲「用 WebSearch 工具、
// max_results/time_range/allowed_domains 参数、Tavily→Brave 回退链」。
// 服务端联网启用后这些能力已不存在，技能正文就变成一段错误指令。
//
// 只在真正覆盖了搜索时才下架：仅开 deepseek_read_url（只覆盖抓取）时，
// 本地 WebSearch 仍然保留，此时 web-search 技能依然有效。
func (r *Runtime) disabledSkillsForBuiltinTools() []string {
	if r == nil || r.Config == nil {
		return nil
	}
	return disabledSkillsForBuiltinToolsOf(r.Config)
}

// refreshSkillsPromptForBuiltinTools 按当前内置工具能力重算技能清单并热更新。
//
// 为什么单独抽：技能清单在五处装配（构造、插件重投影、技能重扫、工作区切换、
// 会话 runner）各自读取，模型能力变化时必须把这五处一起推新，否则已打开的
// 会话仍会看到 web-search 技能，与主循环的新清单不一致。
func (r *Runtime) refreshSkillsPromptForBuiltinTools() {
	reg := r.SkillRegistry()
	if reg == nil {
		return
	}
	prompt := reg.FormatSkillsPromptExcluding(r.disabledSkillsForBuiltinTools())
	if r.TurnLoop != nil {
		r.TurnLoop.SetSkillsPrompt(prompt)
	}
	r.refreshSessionRunnerSkills()
}

// disabledSkillsForBuiltinToolsOf 是上者的纯函数形态，供构造期（r.Config
// 尚未赋值）直接拿入参 cfg 判定。
func disabledSkillsForBuiltinToolsOf(cfg *config.AppConfig) []string {
	if cfg == nil {
		return nil
	}
	// 判据是「本地 WebSearch 是否真的被摘掉」，而不是「有没有服务端工具」：
	// 只开 read_url 时服务端只接管了抓取，本地 WebSearch 仍然可用，
	// 此时下架 web-search 技能等于让模型丢掉一个有效能力。
	for _, name := range model.LocalSearchToolNames(cfg.Model.BuiltinTools) {
		if name == "websearch" {
			return []string{"web-search"}
		}
	}
	return nil
}

// builtinToolsForPrompt 返回当前模型生效的服务端内置工具（供提示词与技能清单）。
func (r *Runtime) builtinToolsForPrompt() []string {
	if r == nil || r.Config == nil {
		return nil
	}
	return r.Config.Model.BuiltinTools
}

// pluginReprojectTimeout 是换工作区时重建插件投影的预算。
// 懒启动下只扫本地清单，正常远低于此；关闭懒启动的调试路径也能在超时后放弃。
const pluginReprojectTimeout = 60 * time.Second

// SetWorkspace 把运行时切换到指定工作区。
//
// 修复背景：此前项目/会话切换只改界面标签，Runtime 仍绑定启动目录，
// bash 的 WorkDir 与文件工具的解析基准都没变，导致「在项目 X 里新建任务」实际改的是
// 启动目录的文件。这里把四处必须同步变更的状态一次性重绑：
//  1. 工具根（bash cwd、read/write/edit 相对路径基准、glob/grep 搜索起点）；
//  2. TurnLoop 系统提示词里的 Working Directory；
//  3. 记忆库（按项目哈希隔离，不能把上一个项目的记忆注入新项目）；
//  4. 技能目录与插件投影的工作区。
//
// 注意：记忆哈希沿用调用方给的原样路径（""./"" 等历史路径保持不变），
// 只有工具根与提示词使用绝对路径，避免历史记忆因归一化而"消失"。
func (r *Runtime) SetWorkspace(path string) error {
	return r.SetWorkspaceFor(path, "")
}

// SetWorkspaceFor 把运行时绑定到「执行目录 + 项目主目录」。
//
// worktree 任务让两者分开：工具、终端、Git 面板按 executionDir（worktree cwd）工作，
// 而记忆库、项目级技能与插件投影按 projectRoot（源仓库）加载。projectRoot 为空时
// 两者相同（普通任务的旧行为完全不变）。
//
// 为什么必须分开：记忆库按目录哈希分桶，若按 worktree 路径算哈希，每个 worktree
// 都会得到一份空白记忆；项目级技能在 worktree 里本来也应跟着项目走。
func (r *Runtime) SetWorkspaceFor(executionDir, projectRoot string) error {
	path := strings.TrimSpace(executionDir)
	if path == "" {
		return fmt.Errorf("workspace path cannot be empty")
	}
	proj := strings.TrimSpace(projectRoot)
	if proj == "" {
		proj = path
	}

	toolRoot := path
	if abs, err := filepath.Abs(path); err == nil {
		toolRoot = abs
	}
	projectAbs := proj
	if abs, err := filepath.Abs(proj); err == nil {
		projectAbs = abs
	}

	// 快速通道：若执行目录与项目目录都没变且技能与记忆库已就绪，跳过重复重绑。
	if r.workspacePath == path && r.projectRoot == proj && r.SkillRegistry() != nil && r.MemStore != nil {
		return nil
	}

	r.workspacePath = path
	r.projectRoot = proj
	r.pluginWorkspaceKey = plugin.NormalizeWorkspaceKey(projectAbs)
	// MCP 的 workspace 作用域按项目主目录过滤：先更新目标项目，
	// 再异步重挂（用户级 server 不变，只差分 workspace 级项）。
	r.mcpMu.Lock()
	r.mcpProjectRoot = projectAbs
	r.mcpMu.Unlock()
	for _, t := range r.workspaceTools {
		t.SetWorkspaceRoot(toolRoot)
	}
	if r.TurnLoop != nil {
		r.TurnLoop.SetWorkspace(toolRoot)
	}
	// 主循环（无会话/草稿路径）跟随当前工作区。
	//
	// 每会话 runner **不**在这里改写：它们各自持有构造时的 WorkspacePath、
	// 项目 AGENTS.md 与技能清单。广播会把正在跑/在别的项目里的会话一并
	// 改成新工作区——正是「切到 B 项目后，A 会话的下一轮读到 B 的 AGENTS.md
	// 与 cwd」的成因。会话自己的工作区真的变了（worktree 切换）时，
	// runnerKey 包含工作区，下一次提交会构造对应目录的新 runner。
	projectInstructions, projectInstructionsPath := config.LoadProjectInstructions(toolRoot)
	if r.TurnLoop != nil {
		r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.WorkspacePath = toolRoot
			o.ProjectInstructions = projectInstructions
			o.ProjectInstructionsPath = projectInstructionsPath
		})
	}
	// 子代理的提示词工作目录也要跟着换：工具实例已重绑到新根，
	// 提示词里的 Working Directory 若还是旧路径，模型会按错目录推理。
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetWorkspacePath(toolRoot)
	}

	// 记忆库按**项目主目录**隔离：worktree 会话必须共用源仓库那一份，
	// 否则每个 worktree 都会有一份空白记忆（这就是「worktree 只是 cwd」的关键）。
	// 即使记忆总开关关闭也要更新 MemStore（设置页浏览与导入依赖它），
	// 但召回/提炼只在开启时重新接入 TurnLoop。
	if ms, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(projectAbs))); err == nil {
		r.MemStore = ms
		r.rebindMemoryClients()
	}

	// 技能目录随执行目录变化：重扫并刷新提示词里的清单。
	//
	// 顺序由 defaultSkillSources 统一决定（执行目录 > 项目主目录 > 用户级），
	// 同名技能按来源优先级裁决，而不是「最后扫到的胜出」。
	if r.skillTool != nil {
		sources := defaultSkillSources(toolRoot, projectAbs)
		r.setSkillSources(sources)
		skillReg := buildSkillRegistry(r.currentSkillOverrides(), sources)
		r.skillTool.SetRegistry(skillReg)
		r.setSkillRegistry(skillReg)
		if r.TurnLoop != nil {
			r.TurnLoop.SetSkillsPrompt(skillReg.FormatSkillsPromptExcluding(r.disabledSkillsForBuiltinTools()))
		}
		// 每会话 runner 保留自己的清单（构造时按各自工作区生成）；
		// 像上面那样广播会让别的项目的会话看到本项目的技能。
	}

	// 工作区切换后，workspace 作用域的 MCP server 需要按新项目重新过滤/挂载。
	// 异步执行：连接外部 server 可能要几十秒，不能卡住 UI 线程上的重绑。
	r.ReloadMCPServers()

	// 插件投影不再修改「活动投影器」的 WorkspaceDir：每个执行目录有独立的
	// 投影与子进程池，由下面的 ReprojectPlugins 统一建立/替换。

	// 懒启动模式下这一步只登记元数据，不 spawn 子进程，代价可忽略；
	// 关闭懒启动（回退路径）时会同步拉起，属于已知的调试成本。
	ctx, cancel := context.WithTimeout(context.Background(), pluginReprojectTimeout)
	defer cancel()
	if err := r.reprojectPluginTargets(ctx, false); err != nil {
		return fmt.Errorf("reproject plugins for workspace %q: %w", toolRoot, err)
	}
	r.refreshPluginWorkspaceState()
	return nil
}

// modelOverriddenByEnv 报告 model 段是否被环境变量覆盖（LoadConfig 末尾的那段逻辑）。
//
// 这些变量是无头运行与测试的逃生口：E2E 用 COFELLOW_BASE_URL 指向本地 mock server，
// 此时**不能**再用配置文件的 selection 重新解析 model（会把请求打回真实供应商），
// 也不能让 ApplyConfig 的外部改写覆盖它。
func modelOverriddenByEnv() bool {
	for _, key := range []string{"COFELLOW_API_KEY", "DEEPSEEK_API_KEY", "OPENAI_API_KEY", "COFELLOW_BASE_URL", "COFELLOW_MODEL"} {
		if os.Getenv(key) != "" {
			return true
		}
	}
	return false
}

// modelIdentity 是实际生效的模型身份（provider, model）。
//
// 正常路径下 model 段由 selection 派生，两者一致；外部只写 model.modelName
// 时（Magpie 切回自有模型），model 段才是实际客户端，身份必须取 model。
func modelIdentity(cfg *config.AppConfig) (string, string) {
	if cfg == nil {
		return "", ""
	}
	providerID, modelID := cfg.Selection.ProviderID, cfg.Selection.ModelID
	if v := strings.TrimSpace(cfg.Model.ProviderID); v != "" {
		providerID = v
	}
	if v := strings.TrimSpace(cfg.Model.ModelName); v != "" {
		modelID = v
	}
	return providerID, modelID
}

// externalModelPick 识别「外部工具只改了 model.modelName」的写入。
//
// 场景：Magpie 的 agent 插件切回 CoFellow 自己的模型时，会先恢复 selection 与
// model 的其它字段，再只写 model.modelName。此时 model 与 selection 指向同一个
// provider、baseUrl 一致，且 modelName 是该 provider 的有效模型——这是一次明确的
// 模型选择，应以 model 为准；其它情况（selection 切了 provider、baseUrl 变了、
// 模型已删除）仍回到 selection，避免旧 model 段复活。
func externalModelPick(next *config.AppConfig, resolved config.ModelConfig) (config.ModelConfig, bool) {
	if next == nil || resolved.ModelName == "" {
		return config.ModelConfig{}, false
	}
	m := next.Model
	name := strings.TrimSpace(m.ModelName)
	if name == "" || name == resolved.ModelName {
		return config.ModelConfig{}, false
	}
	providerID := strings.TrimSpace(m.ProviderID)
	if providerID == "" || providerID != next.Selection.ProviderID {
		return config.ModelConfig{}, false
	}
	p, ok := next.FindProvider(providerID)
	if !ok || p.Disabled {
		return config.ModelConfig{}, false
	}
	if strings.TrimSpace(m.BaseURL) == "" || m.BaseURL != p.BaseURL {
		return config.ModelConfig{}, false
	}
	if _, ok := p.ModelByID(name); !ok {
		return config.ModelConfig{}, false
	}
	// selection 里的模型也必须仍然有效：选择已失效时让 ResolveSelection 走它的回落。
	if _, ok := p.ModelByID(next.Selection.ModelID); !ok {
		return config.ModelConfig{}, false
	}
	pick := *next
	pick.Selection = config.Selection{ProviderID: providerID, ModelID: name, ReasoningLevel: m.ReasoningLevel}
	resolvedPick, ok := pick.ResolveSelection()
	if !ok {
		return config.ModelConfig{}, false
	}
	return resolvedPick, true
}

// ApplyConfig 把一份**已解析好的**配置整体应用到运行时（热重载的唯一入口）。
//
// 与 UpdateModelConfig 的分工：
//   - UpdateModelConfig 是「进程内某处改了模型，请顺便写盘」的场景（设置页保存），
//     它自己会读盘合并、写盘、再热更；
//   - ApplyConfig 是「盘上的配置已经变了，请按它调整运行时」的场景（外部工具改写
//     配置文件、插件注入 baseUrl/Key），**不写盘**——写盘会把外部工具的
//     注释、未知字段、写入时序全部破坏，也违背 Magpie 那类插件的原地修改契约。
//
// 幂等性由调用方（config.ConfigWatcher）按意图哈希保证：同一份内容不会重复进来。
// 这里仍然做一次内部 diff，避免无变化时重建客户端（重建会丢掉子代理流订阅，
// 也白白丢弃连接池）。
func (r *Runtime) ApplyConfig(next *config.AppConfig) error {
	if r == nil || next == nil {
		return nil
	}

	// 上一份已应用的配置：用来判断会话 runner 是否仍跟随全局模型。
	prev := r.Config
	prevProvider, prevModel := modelIdentity(prev)
	prevReplyLanguage := prev.Behavior.ReplyLanguageValue()
	prevAskAutoContinue := prev.Behavior.IsAskAutoContinue()
	prevAgentAlwaysBackground := prev.Behavior.IsAgentAlwaysBackground()

	// 先按 selection 解析出运行时 ModelConfig。
	//
	// 这一步不能省：cfg.Model 是 SaveConfig 写盘时才填的派生字段，
	// 而外部工具（插件/脚本/手改）通常只改 providers 与 selection，不碰 model 段。
	// 直接拿 next.Model 会用上一份（甚至空）连接参数去建客户端。
	// 环境变量覆盖 model 时跳过，原因见 modelOverriddenByEnv。
	if !modelOverriddenByEnv() {
		if resolved, ok := next.ResolveSelection(); ok {
			if pick, ok := externalModelPick(next, resolved); ok {
				next.Model = pick
			} else {
				next.Model = resolved
			}
		}
	}

	r.Config = next
	identityProvider, identityModel := modelIdentity(next)

	// 1) 模型：指纹变了才重建客户端。指纹覆盖 BaseURL/Key/协议/窗口/思考档位，
	//    所以「只改了 Key」这类最常见的外部改写也会命中。
	//
	// 基线用 r.appliedModelFingerprint（ApplyConfig 自己的上次结果），
	// 而不是构造期指纹：构造函数按 LoadConfig 原样建客户端（含环境变量覆盖、
	// 不含 ResolveSelection 补齐的目录元数据），两者形态不同，直接比会误判成「变了」。
	want := config.ModelFingerprint(next.Model)
	// 首次 ApplyConfig 必须真正生效（构造期客户端按 LoadConfig 原样建，
	// 可能与解析后的 selection 不一致）；之后才按指纹判重。
	firstApply := r.appliedModelFingerprint == ""
	if r.ModelClient == nil || firstApply || r.appliedModelFingerprint != want {
		newClient := model.NewProvider(next.Model, newStreamHandler(func() *subagent.Manager { return r.SubagentMgr }))
		r.ModelClient = newClient
		r.modelFingerprint = want
		r.appliedModelFingerprint = want

		if r.TurnLoop != nil {
			r.TurnLoop.SetModel(newClient)
			// 身份必须跟实际客户端一致：外部只写 model.modelName 时，
			// selection 还停在旧模型，不能再拿 selection 当身份。
			r.TurnLoop.SetModelInfo(identityProvider, identityModel)
			r.TurnLoop.SetModelFingerprint(r.modelFingerprint)
			r.TurnLoop.SetModelReasoningLevel(next.Model.ReasoningLevel)
			r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
				o.MaxSteps = maxStepsOf(next)
				o.BudgetOpts = deriveBudgetOptions(next)
				o.ToolImages = next.Model.SupportsVision
			})
		}
		// 只有「仍跟随全局模型」的会话换客户端：有独立模型记忆的会话保持不动，
		// 它们由执行前的 PrepareRunner 按自己的选择重建（与 UpdateModelConfig 同策略）。
		globalModelChanged := identityProvider != prevProvider || identityModel != prevModel
		r.syncSessionRunners(func(runner agentsession.TurnRunner) {
			prov, mod := runner.ModelIdentity()
			followsGlobal := prov == prevProvider && mod == prevModel
			if followsGlobal {
				runner.SetModel(newClient)
				runner.SetModelInfo(identityProvider, identityModel)
				if setter, ok := runner.(interface{ SetModelFingerprint(string) }); ok {
					setter.SetModelFingerprint(r.modelFingerprint)
				}
				// 全局模型确实切换了：给这个 runner 打上「当前客户端来自全局热切换」
				// 标记，执行前的 PrepareRunner 才不会按会话里的旧记录把新模型切回去。
				// 只改 Key/URL（身份不变）时不能打标：新建会话的 runner 本来就带全局
				// 指纹，误标记会让它丢掉会话自己选择的模型。
				if globalModelChanged {
					if setter, ok := runner.(interface{ SetModelFollowsGlobal(bool) }); ok {
						setter.SetModelFollowsGlobal(true)
					}
				}
			}
			runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
				o.MaxSteps = maxStepsOf(next)
				// 预算必须按 runner **自己**的模型推导：跟随全局的会话用新全局模型，
				// 有自己的模型记忆的会话仍用原模型窗口。否则全局切到一个没有窗口
				// 元数据的模型时，1M 窗口的会话预算会一起掉到 64000，聊几轮就压缩。
				o.BudgetOpts = deriveBudgetOptionsForRunnerModel(next, prov, mod)
				o.ToolLoading = toolLoadingMode(next)
				if followsGlobal {
					o.ToolImages = next.Model.SupportsVision
				}
			})
		})
		if r.SubagentMgr != nil {
			r.SubagentMgr.SetModelClient(newClient)
			// 身份与客户端成对更新：无 ctx 的编程式派生靠它登记用量归属，
			// 漏掉就会显示成「空模型跑的步」。
			r.SubagentMgr.SetModelIdentity(identityProvider, identityModel)
			// 换模型往往伴随上下文窗口变化：子代理的压缩预算必须一起走，
			// 否则切到大窗口模型后子代理仍按旧窗口压缩。
			r.SubagentMgr.SetBudgetOptions(deriveBudgetOptions(next))
		}
		// 记忆召回/提炼也走模型客户端；不重建会一直用切换前的模型（含旧 Key）。
		r.rebindMemoryClients()
	}

	// 工具加载策略与模型无关：即便模型没换，外部改写 config.json 的
	// behavior.toolLoading 也必须在下一轮生效。主循环与所有会话 runner 一起更新，
	// 否则会出现「主会话按需加载、其他会话仍全量下发」的分裂。
	if r.TurnLoop != nil {
		r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.ToolLoading = toolLoadingMode(next)
		})
	}
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.ToolLoading = toolLoadingMode(next)
		})
	})
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetToolLoading(toolLoadingMode(next))
	}

	// 回复语言：只改循环选项，不重建客户端；下一轮请求的尾部公告会体现新值。
	if language := next.Behavior.ReplyLanguageValue(); language != prevReplyLanguage {
		r.SetReplyLanguage(language)
	}
	// 提问自动继续：关闭时要立刻撤销当前所有等待中提问的计时器（原版语义），
	// 重新开启只影响之后新注册的提问。
	if enabled := next.Behavior.IsAskAutoContinue(); enabled != prevAskAutoContinue {
		r.SetAskAutoContinue(enabled)
	}
	// 子智能体后台策略：只影响下一次 Agent 调用，已派发的实例按原形态跑完。
	if enabled := next.Behavior.IsAgentAlwaysBackground(); enabled != prevAgentAlwaysBackground {
		r.SetAgentAlwaysBackground(enabled)
	}
	// 服务端内置工具变化时，子代理黑名单与技能清单都要跟着重算：
	// 换模型（或勾/取消服务端搜索）后，上一份「禁用本地搜索」的判定可能已失效。
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetGlobalDisallowedTools(model.LocalSearchToolNames(next.Model.BuiltinTools))
	}
	r.refreshSkillsPromptForBuiltinTools()

	// 2) 权限档位与规则。
	if r.Permission != nil {
		r.Permission.SetMode(permission.ParseMode(next.Permission.Mode))
	}

	// 3) 记忆开关（外部改写关掉记忆后，下一轮就不再召回）。
	enabled := next.MemoryEnabled()
	if enabled != r.memoryEnabledValue() {
		r.SetMemoryEnabled(enabled)
	}

	// 3.5) 知识库嵌入模型：外部改写 knowledge 段后，下一页检索就用新模型。
	// 旧向量按 model_id 隔离，不会与新模型混用。
	if r.Knowledge != nil {
		r.Knowledge.SetEmbedder(knowledgeEmbedderFromConfig(next))
		r.Knowledge.SetReranker(knowledgeRerankerFromConfig(next))
	}
	// 3.1) 自动语义召回开关：换开关必须清空旧召回正文，否则关闭后
	// 历史召回内容还会留在系统提示词里，看起来像「关了还在召回」。
	semanticRecall := next.MemorySemanticRecallEnabled()
	if r.TurnLoop != nil {
		r.TurnLoop.SetSemanticRecall(semanticRecall)
	}
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		if setter, ok := runner.(interface{ SetSemanticRecall(bool) }); ok {
			setter.SetSemanticRecall(semanticRecall)
			return
		}
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) { o.SemanticRecall = semanticRecall })
	})

	// 4) 联网检索配置。
	r.SetWebSearchConfig(next.WebSearch)
	// 4.1) 网页抓取来源配置。
	r.SetWebFetchConfig(next.WebFetch)

	// 5) MCP 服务器：配置可能新增/删除/改地址，异步差分重挂。
	//    旧实现完全没有这一段，设置页保存后必须重启才能生效；外部改写
	//    config.json 更是连 ApplyConfig 都不会触发（意图哈希里没有 MCP）。
	r.ApplyMCPServers(next.MCPServers)

	// 6) 技能启停覆盖：外部改写 config.json 后重扫技能目录与提示词。
	if r.setSkillOverrides(next.SkillOverrides) {
		r.ReloadSkills()
	}

	return nil
}

// 修复：这里过去直接把 Runtime 启动时读到的 *旧* AppConfig 整体写回磁盘。
// 设置页的保存顺序是「先 SaveConfig(新供应商/Key/选择) → 再通知 Runtime 热更新」，
// 于是第三步会用旧 Providers/Selection 重新解析，把刚保存的 Key 和选择覆盖掉，
// 表现就是「设置页保存了但没生效」。现在改为先读盘上的最新配置，只覆盖 model 段。
func (r *Runtime) UpdateModelConfig(modelCfg config.ModelConfig) error {
	latest, err := config.LoadConfig()
	if err != nil || latest == nil {
		// 读盘失败时退化为内存配置，至少不丢本次更新的模型参数。
		latest = r.Config
	}
	latest.Model = modelCfg
	var matchedProviderID string
	var matchedModelID string
	if p, ok := latest.FindProvider(latest.Selection.ProviderID); ok && !p.Disabled {
		if m, found := p.ModelByID(modelCfg.ModelName); found {
			matchedProviderID = p.ID
			matchedModelID = m.ID
		}
	}
	if matchedProviderID == "" {
		if p, m, ok := latest.FindProviderByModelID(modelCfg.ModelName); ok {
			matchedProviderID = p.ID
			matchedModelID = m.ID
		}
	}
	if matchedProviderID != "" {
		latest.Selection.ProviderID = matchedProviderID
		latest.Selection.ModelID = matchedModelID
		if modelCfg.ReasoningLevel != "" {
			latest.Selection.ReasoningLevel = modelCfg.ReasoningLevel
		}
	}
	if err := config.SaveConfig(latest); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	r.Config = latest
	// 自写盘后同步监听器基线：否则监听器会把这次写入当成外部修改，
	// 再走一次 ApplyConfig 重建客户端（白丢连接池与子代理流订阅）。
	r.markConfigApplied(latest)
	// markConfigApplied 会把「盘上最新的 MCP 配置」一起标记为已应用；
	// 若其中包含尚未生效的外部 MCP 变更，这里必须补一次差分重挂。
	r.ApplyMCPServers(latest.MCPServers)
	// 同理：技能启停覆盖也可能被这次自写盘一起标记为已应用。
	if r.setSkillOverrides(latest.SkillOverrides) {
		r.ReloadSkills()
	}

	// 热切模型会重建客户端。handler 必须用同一工厂重建，否则新客户端上
	// 子代理的流会「无人订阅」而被静默丢弃（子代理卡停止更新，且无任何报错）。
	newClient := model.NewProvider(modelCfg, newStreamHandler(func() *subagent.Manager { return r.SubagentMgr }))
	r.ModelClient = newClient
	// 同步 Runtime 级指纹：否则下一次 ApplyConfig 会以为客户端是旧的，白重建一次。
	r.modelFingerprint = config.ModelFingerprint(modelCfg)
	if r.TurnLoop != nil {
		r.TurnLoop.SetModel(newClient)
		// 身份随模型一起热更新，否则统计会把新模型的用量记到旧模型名下。
		r.TurnLoop.SetModelInfo(latest.Selection.ProviderID, latest.Selection.ModelID)
		r.TurnLoop.SetModelFingerprint(config.ModelFingerprint(modelCfg))
		// 模型窗口变化后预算与步数要跟着更新；旧配置的 64000 不再覆盖大窗口模型。
		// 摘要器由动态 provider 跟随 TurnLoop.GetModel，这里不再重复写入。
		r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.MaxSteps = maxStepsOf(latest)
			o.BudgetOpts = deriveBudgetOptions(latest)
			o.ToolImages = latest.Model.SupportsVision
		})
	}
	// 会话 Runner 分两类处理：
	//   - 仍跟随全局模型的会话（身份与 latest.Selection 相同）需要换新客户端，
	//     否则摘要器/压缩仍走旧客户端；
	//   - 已有自己模型记忆的会话不能被全局切换覆盖，由执行前的 PrepareRunner
	//     按该会话的选择重建。
	// 这样既保留「全局默认一变，继承它的会话立即生效」，也不会串改其他会话。
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		prov, mod := runner.ModelIdentity()
		followsGlobal := prov == latest.Selection.ProviderID && mod == latest.Selection.ModelID
		if followsGlobal {
			runner.SetModel(newClient)
			runner.SetModelInfo(latest.Selection.ProviderID, latest.Selection.ModelID)
			if r, ok := runner.(interface{ SetModelFingerprint(string) }); ok {
				r.SetModelFingerprint(config.ModelFingerprint(modelCfg))
			}
		}
		// 这是进程内主动保存的全局模型，不是外部工具的热切换：
		// 清掉旧标记，下一轮按会话记录（当前会话已被设置页同步为新模型）重新判定。
		if setter, ok := runner.(interface{ SetModelFollowsGlobal(bool) }); ok {
			setter.SetModelFollowsGlobal(false)
		}
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.MaxSteps = maxStepsOf(latest)
			// 与 ApplyConfig 同口径：预算按 runner 自己的模型推导，
			// 不跟随全局的会话不能被这次全局保存一起改成全局窗口。
			o.BudgetOpts = deriveBudgetOptionsForRunnerModel(latest, prov, mod)
			if followsGlobal {
				o.ToolImages = latest.Model.SupportsVision
			}
		})
	})
	// 子代理持有自己的客户端引用：不同步就会一直用切换前的模型。
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetModelClient(newClient)
		// 身份必须与客户端一起更新，否则兜底派生的用量归属还停在旧模型。
		identityProvider, identityModel := modelIdentity(latest)
		r.SubagentMgr.SetModelIdentity(identityProvider, identityModel)
		r.SubagentMgr.SetBudgetOptions(deriveBudgetOptions(latest))
	}
	// 记忆召回/提炼也走模型客户端；不重建会一直用切换前的模型。
	r.rebindMemoryClients()
	return nil
}

// rebindMemoryClients 按当前开关与记忆库重建召回/提炼器，并同步给 TurnLoop。
// 关闭时必须显式传 nil 接口，不能把 typed-nil 指针塞进接口（接口会变成非 nil）。
func (r *Runtime) rebindMemoryClients() {
	if r.TurnLoop == nil {
		return
	}
	semanticRecall := r.Config.MemorySemanticRecallEnabled()
	if !r.memoryEnabledValue() || r.MemStore == nil || r.ModelClient == nil {
		r.Retriever = nil
		r.Extractor = nil
		r.TurnLoop.SetMemory(nil, nil)
		r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.MemoryRoot = ""
			o.SemanticRecall = semanticRecall
		})
		r.syncSessionRunners(func(runner agentsession.TurnRunner) {
			runner.SetMemory(nil, nil)
			runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
				o.MemoryRoot = ""
				o.SemanticRecall = semanticRecall
			})
		})
		return
	}
	r.Retriever = recall.NewMemoryRetriever(r.MemStore, recall.NewModelSelector(r.ModelClient))
	r.Extractor = extraction.NewMemoryExtractor(r.MemStore, extraction.NewModelExtractor(r.ModelClient))
	r.Extractor.SetConsolidator(dream.NewMemoryConsolidator(r.MemStore, dream.NewModelDreamClient(r.ModelClient)))
	r.TurnLoop.SetMemory(r.Retriever, r.Extractor)
	r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
		o.MemoryRoot = r.MemStore.BaseDir()
		o.SemanticRecall = semanticRecall
	})
	// 每会话 runner 只同步「提取器」与「关闭记忆」这两种情况；
	// 召回器必须按各会话自己的项目根重建，不能把当前激活项目的记忆库
	// 推给所有会话（见 memoryClientsFor 与 syncRunnerMemory 的说明）。
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		root, ok := r.memoryRootOfRunner(runner)
		if !ok {
			// 不知道项目根的 runner（测试桩 / 旧路径）：沿用全局绑定，
			// 行为与改造前一致，不因为查不到而失去记忆能力。
			runner.SetMemory(r.Retriever, r.Extractor)
			runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
				o.MemoryRoot = r.MemStore.BaseDir()
				o.SemanticRecall = semanticRecall
			})
			return
		}
		ret, ext := r.memoryClientsFor(root)
		// 与 NewSessionRunner 同理：换库后提取器也要给每个会话独立游标。
		if concrete, ok := ext.(*extraction.MemoryExtractor); ok {
			ext = concrete.FreshCursor()
		}
		runner.SetMemory(ret, ext)
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.MemoryRoot = config.ProjectMemoryDir(store.ComputeProjectHash(root))
			o.SemanticRecall = semanticRecall
		})
	})
}

// projectMemoryClients 是一个项目的召回/提炼器（同一项目的会话共用）。
type projectMemoryClients struct {
	retriever *recall.MemoryRetriever
	extractor *extraction.MemoryExtractor
}

// memoryClientsFor 返回指定项目根的记忆客户端（不存在则重建）。
//
// 为什么按项目根而不是按 Runner：同一项目的多个会话共享一份记忆库，
// 复用客户端可以避免每次新建（Selector 无状态，复用安全）；
// 不同项目各自一份，互不覆盖——这是跨项目串味的根治点。
func (r *Runtime) memoryClientsFor(projectRoot string) (loop.MemoryRetriever, loop.MemoryExtractor) {
	if !r.memoryEnabledValue() || r.ModelClient == nil {
		return nil, nil
	}
	hash := store.ComputeProjectHash(projectRoot)

	r.memoryMu.Lock()
	defer r.memoryMu.Unlock()

	// 模型换了就必须整体失效：Selector 与 Extractor 都持有客户端引用。
	if r.memoryClientsModel != r.modelFingerprint {
		r.memoryClients = nil
		r.memoryClientsModel = r.modelFingerprint
	}
	if r.memoryClients == nil {
		r.memoryClients = make(map[string]*projectMemoryClients)
	}
	if c := r.memoryClients[hash]; c != nil {
		return c.retriever, c.extractor
	}

	memStore, err := store.NewMemoryStore(config.ProjectMemoryDir(hash))
	if err != nil {
		// 目录建不出来时退回全局那套：宁可给会话一个可用的召回器，
		// 也不要因为一个项目的记忆目录异常让它彻底没有记忆能力。
		return r.retrieverInterface(), r.extractorInterface()
	}
	projectExtractor := extraction.NewMemoryExtractor(memStore, extraction.NewModelExtractor(r.ModelClient))
	// 每个项目记忆库各自维护索引上限，因此整理器必须绑定该项目的 memStore。
	projectExtractor.SetConsolidator(dream.NewMemoryConsolidator(memStore, dream.NewModelDreamClient(r.ModelClient)))
	c := &projectMemoryClients{
		retriever: recall.NewMemoryRetriever(memStore, recall.NewModelSelector(r.ModelClient)),
		extractor: projectExtractor,
	}
	r.memoryClients[hash] = c
	return c.retriever, c.extractor
}

// SetPersonaTrigger 注入可关停的伙伴画像蒸馏触发器。可为 nil（测试/最小宿主）。
func (r *Runtime) SetPersonaTrigger(t interface{ Stop() }) {
	if r == nil {
		return
	}
	r.personaTriggerStopper = t
}

// StopPersonaTrigger 关停画像蒸馏触发器；幂等。
func (r *Runtime) StopPersonaTrigger() {
	if r == nil || r.personaTriggerStopper == nil {
		return
	}
	r.personaTriggerStopper.Stop()
	r.personaTriggerStopper = nil
}

// MemoryEnabled 返回记忆总开关当前状态。
func (r *Runtime) MemoryEnabled() bool {
	return r.memoryEnabledValue()
}

// memoryEnabledValue 读记忆总开关（SetMemoryEnabled 可在运行中切换）。
func (r *Runtime) memoryEnabledValue() bool {
	if r == nil {
		return false
	}
	r.memoryEnabledMu.RLock()
	defer r.memoryEnabledMu.RUnlock()
	return r.memoryEnabled
}

// SetMemoryEnabled 热切换记忆开关：
//   - 关闭后下一轮不再召回，也不再异步沉淀；已沉淀的记忆文件保留；
//   - 重新开启后立即恢复召回与提炼，不需要重启进程。
//
// 持久化由 UI 的 SetMemoryEnabled 负责；这里只同步运行时与内存配置。
func (r *Runtime) SetMemoryEnabled(enabled bool) {
	r.memoryEnabledMu.Lock()
	r.memoryEnabled = enabled
	r.memoryEnabledMu.Unlock()
	if r.Config != nil {
		r.Config.Memory.Enabled = &enabled
	}
	r.rebindMemoryClients()
}

// SetMemorySemanticRecallEnabled 热切换自动语义召回。
//
// 与 ApplyConfig 里的同段逻辑一致：
//   - 关闭时清空已注入的召回正文，否则看起来「关了还在召回」；
//   - 正在跑的会话 runner 也要同步，否则它们仍按旧选项召回。
//
// 持久化由调用方（设置页 / Web API）负责。
func (r *Runtime) SetMemorySemanticRecallEnabled(enabled bool) {
	if r == nil {
		return
	}
	if r.Config != nil {
		r.Config.Memory.SemanticRecall = &enabled
	}
	if r.TurnLoop != nil {
		r.TurnLoop.SetSemanticRecall(enabled)
	}
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		if setter, ok := runner.(interface{ SetSemanticRecall(bool) }); ok {
			setter.SetSemanticRecall(enabled)
			return
		}
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) { o.SemanticRecall = enabled })
	})
}

// WebSearchConfig 返回当前生效的联网搜索配置（设置页保存后可热更新）。
func (r *Runtime) WebSearchConfig() config.WebSearchConfig {
	r.webSearchMu.RLock()
	defer r.webSearchMu.RUnlock()
	cfg := r.webSearchCfg
	if r.Config != nil && cfg.Source == "" {
		cfg = r.Config.WebSearch
	}
	cfg.Normalize()
	return cfg
}

// SetWebSearchConfig 热更新联网搜索来源、凭证与回退顺序。
//
// 工具每次执行都会读取本快照，因此不需要重建 Registry；旧配置仅在保存失败时保留。
func (r *Runtime) SetWebSearchConfig(cfg config.WebSearchConfig) {
	cfg.Normalize()
	r.webSearchMu.Lock()
	r.webSearchCfg = cfg
	r.webSearchMu.Unlock()
	if r.Config != nil {
		r.Config.WebSearch = cfg
	}
}

// WebFetchConfig 返回当前生效的网页抓取来源配置（设置页保存后可热更新）。
func (r *Runtime) WebFetchConfig() config.WebFetchConfig {
	r.webFetchMu.RLock()
	defer r.webFetchMu.RUnlock()
	cfg := r.webFetchCfg
	if r.Config != nil && cfg.Source == "" {
		cfg = r.Config.WebFetch
	}
	cfg.Normalize()
	return cfg
}

// SetWebFetchConfig 热更新 web_fetch 的来源模式与回退链。
//
// 工具每次执行都会读取本快照，因此不需要重建 Registry；搜索配置与抓取
// 配置分开更新，关闭 WebSearch 不会影响 web_fetch。
func (r *Runtime) SetWebFetchConfig(cfg config.WebFetchConfig) {
	cfg.Normalize()
	r.webFetchMu.Lock()
	r.webFetchCfg = cfg
	r.webFetchMu.Unlock()
	if r.Config != nil {
		r.Config.WebFetch = cfg
	}
}

// SetToolLoading 热更新工具加载策略（设置页「常规 → 工具加载」保存后调用）。
//
// 只改执行循环的选项，不重建 Registry、不重启任何会话：选项在下一个 step
// 的请求前被读取，因此开关立即生效，且不会丢弃已提升的工具记录
// （TurnLoop.promotedTools 与选项无关）。
func (r *Runtime) SetToolLoading(deferred bool) {
	if r == nil {
		return
	}
	mode := loop.ToolLoadingFull
	if deferred {
		mode = loop.ToolLoadingDefer
	}
	if r.Config != nil {
		if deferred {
			r.Config.Behavior.ToolLoading = config.ToolLoadingDefer
		} else {
			r.Config.Behavior.ToolLoading = config.ToolLoadingFull
		}
	}
	if r.TurnLoop != nil {
		r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) { o.ToolLoading = mode })
	}
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) { o.ToolLoading = mode })
	})
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetToolLoading(mode)
	}
}

// SetReplyLanguage 热更新 Agent 回复语言。
//
// 与工具加载同一思路：只改循环选项，不重建客户端、不重启会话。新值会在
// 下一次上下文组装时通过 sessionContext 的尾部公告下发；值没变时公告不会重发。
func (r *Runtime) SetReplyLanguage(language string) {
	if r == nil {
		return
	}
	language = config.NormalizeReplyLanguage(language)
	if r.Config != nil {
		r.Config.Behavior.ReplyLanguage = language
	}
	if r.TurnLoop != nil {
		r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) { o.ReplyLanguage = language })
	}
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) { o.ReplyLanguage = language })
	})
}

// SetAskAutoContinue 热更新「提问自动继续」。
//
// 关闭必须立即作用于所有正在等待的提问：Registry 会停止各 Controller 的
// 计时器并把这些提问转为永久等待；重新开启只影响之后新注册的提问。
func (r *Runtime) SetAskAutoContinue(enabled bool) {
	if r == nil {
		return
	}
	if r.Config != nil {
		value := enabled
		r.Config.Behavior.AskAutoContinue = &value
	}
	if r.PlanReg != nil {
		r.PlanReg.SetAskAutoContinue(enabled)
	}
}

// SetAgentAlwaysBackground 热更新「子智能体总在后台运行」。
//
// 只改 Agent 工具的 schema 与 Spawn 形态，不重启任何会话；正在运行的
// 前台子代理继续按原形态跑完，下一次 Agent 调用生效。
func (r *Runtime) SetAgentAlwaysBackground(enabled bool) {
	if r == nil {
		return
	}
	if r.Config != nil {
		value := enabled
		r.Config.Behavior.AgentAlwaysBackground = &value
	}
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetAlwaysBackground(enabled)
	}
}

// wakeSubagent 在后台子代理完成后唤醒父会话。
//
// Manager 的回调可能来自子代理执行协程；Service 的合成提交是异步的，
// 这里只做一次轻量转发，不阻塞子代理收尾。
func (r *Runtime) wakeSubagent(sessionID string) {
	if r == nil || r.turnService == nil || sessionID == "" {
		return
	}
	r.turnService.WakeWithSubagentNotifications(sessionID)
}

// TodoStore 返回按会话保存的待办存储。
//
// 协议适配层（ACP 的 plan 更新）需要读它：TodoWrite 的结果只落在工具输出里，
// 没有独立事件，适配层只能按会话反查当前列表。
func (r *Runtime) TodoStore() *builtin.TodoStore {
	if r == nil {
		return nil
	}
	return r.todoStore
}

// SetPermissionBroker 接入交互式审批器并启用权限判定。
//
// 为什么不在 NewRuntime 里直接挂载：还没有审批 UI 时，guarded 模式下的危险命令会进入
// Ask 分支，而 Ask 不能静默放行（安全红线），只能拒绝，表现为「什么都跑不了」。
// UI 完成审批卡接线后调用本方法，权限层才真正接管执行。
func (r *Runtime) SetPermissionBroker(broker permission.Broker) {
	// 记住 broker：新会话的 TurnRunner 也要接上，否则新会话的 Ask 会被降级为 Deny
	// （表现为「换个会话后所有需确认的操作都被拒绝」）。
	r.permissionBroker = broker
	if r.Permission == nil || r.TurnLoop == nil {
		return
	}
	r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
		o.Permission = r.Permission
		o.PermissionBroker = broker
	})
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.Permission = r.Permission
			o.PermissionBroker = broker
		})
	})
	// 子代理必须继承同一套权限判定与审批器，否则它能绕过档位直接写文件。
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetPermission(r.Permission, broker)
	}
}

// SetPermissionMode 切换并持久化权限档位，供 UI 的模式选择器调用。
// 计划模式开关走 SetPlanEnabled——两者是独立事实，不能互相兼职。
func (r *Runtime) SetPermissionMode(mode permission.Mode) error {
	mode = permission.ParseMode(string(mode))

	latest, err := config.LoadConfig()
	if err != nil || latest == nil {
		latest = r.Config
	}
	if latest != nil {
		latest.Permission.Mode = string(mode)
		if err := config.SaveConfig(latest); err != nil {
			return fmt.Errorf("failed to save permission mode: %w", err)
		}
		r.Config = latest
		r.markConfigApplied(latest)
		// 同上：进程内写盘可能顺带吞掉外部 MCP/技能变更，补一次同步。
		r.ApplyMCPServers(latest.MCPServers)
		if r.setSkillOverrides(latest.SkillOverrides) {
			r.ReloadSkills()
		}
	}
	if r.Permission != nil {
		r.Permission.SetMode(mode)
	}
	return nil
}

// SetModelForSession 切换会话级模型选择，写回会话记录并立即作用于已存在的 runner。
//
// 为什么两件事都要做：
//   - 写会话记录：下一轮 prepareRunner 以会话记录的 ProviderID/ModelID 为准，
//     只改 runner 不写盘会在下一条消息时被 prepareRunner 按旧记录切回去；
//   - 换 runner 的客户端：会话可能正处在一轮多步执行中，不换则后续步骤仍打旧模型。
//
// 与 ApplyConfig 的分工：那个是「全局默认模型变了」，这里是「这一条会话换了模型」，
// 互不影响——全局改默认不该动已有会话，会话改模型也不该改全局。
func (r *Runtime) SetModelForSession(sessionID, providerID, modelID, reasoningLevel string) {
	if r == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	providerID = strings.TrimSpace(providerID)
	modelID = strings.TrimSpace(modelID)
	if providerID == "" || modelID == "" {
		return
	}

	// 1. 写会话记录。未知会话直接跳过：这里不是创建会话的入口，
	//    凭空造一条记录会让会话列表出现没有工作区的孤儿。
	var workspacePath string
	if r.SessStore != nil {
		sess, err := r.SessStore.LoadSession(sessionID)
		if err != nil || sess == nil {
			return
		}
		sess.ProviderID = providerID
		sess.ModelID = modelID
		sess.ReasoningLevel = reasoningLevel
		workspacePath = sess.WorkspacePath
		if err := r.SessStore.SaveSession(sess); err != nil {
			return
		}
	}

	// 2. 让已存在的 runner 立刻换客户端。没有 runner 时什么都不做：
	//    下一次起跑会用 NewSessionRunner 按会话记录建一个正确的。
	runner := r.SessionRunner(sessionID, workspacePath)
	if runner == nil {
		return
	}
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return
	}
	cfg.Selection = config.Selection{
		ProviderID:     providerID,
		ModelID:        modelID,
		ReasoningLevel: reasoningLevel,
	}
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		return
	}
	runner.SetModel(r.NewModelClient(resolved))
	runner.SetModelInfo(providerID, modelID)
	// 下面几项都是 runner 的可选能力（见 agent/session 的 TurnRunner）：
	// 用类型断言而不是接口方法，避免给所有实现加负担。
	if r, ok := runner.(interface{ SetModelFingerprint(string) }); ok {
		r.SetModelFingerprint(config.ModelFingerprint(resolved))
	}
	// 显式指定模型后不再「跟随全局」：否则下一轮 prepareRunner 会以为
	// 这是外部热切换留下的状态，跳过会话记录里的新模型。
	if r, ok := runner.(interface{ SetModelFollowsGlobal(bool) }); ok {
		r.SetModelFollowsGlobal(false)
	}
	if r, ok := runner.(interface{ SetModelReasoningLevel(string) }); ok {
		r.SetModelReasoningLevel(resolved.ReasoningLevel)
	}
}

// SetPermissionModeFor 为指定会话切换并生效权限档位，隔离会话级权限状态。
func (r *Runtime) SetPermissionModeFor(sessionID string, mode permission.Mode) {
	if r.Permission != nil {
		r.Permission.SetModeFor(sessionID, mode)
	}
}

// PermissionModeFor 返回指定会话当前生效的权限档位。
func (r *Runtime) PermissionModeFor(sessionID string) permission.Mode {
	if r.Permission != nil {
		return r.Permission.ModeFor(sessionID)
	}
	return permission.ModeGuarded
}

// SetPlanEnabled 切换并持久化计划模式开关。
//
// 只改 permission.planEnabled，不动权限档位：档位决定工具的允许/询问/拒绝，
// 计划开关只表示「下一个任务是否从计划开始」。PlanCtrl 的运行态由 UI 的
// applyPlanRuntime 直接切换；这里负责配置持久化与运行时配置同步。
func (r *Runtime) SetPlanEnabled(enabled bool) error {
	latest, err := config.LoadConfig()
	if err != nil || latest == nil {
		latest = r.Config
	}
	if latest == nil {
		return nil
	}
	value := enabled
	latest.Permission.PlanEnabled = &value
	if err := config.SaveConfig(latest); err != nil {
		return fmt.Errorf("failed to save plan enabled: %w", err)
	}
	r.Config = latest
	r.markConfigApplied(latest)
	// 同上：进程内写盘可能顺带吞掉外部 MCP/技能变更，补一次同步。
	r.ApplyMCPServers(latest.MCPServers)
	if r.setSkillOverrides(latest.SkillOverrides) {
		r.ReloadSkills()
	}
	return nil
}

// SetActiveSessionIDProvider 注入当前会话 ID，用于方案文件命名（UI 切换会话时更新）。
func (r *Runtime) SetActiveSessionIDProvider(fn func() string) {
	if r.PlanCtrl != nil {
		r.PlanCtrl.SetSessionIDProvider(fn)
	}
}

// Tools 返回进程内可见的全部工具元数据（只读快照）。
//
// 不只是全局 Registry：插件工具与 MCP 工具按执行目录/项目挂在各自目标上，
// 只读 Registry 会让设置页与 Web 能力清单漏掉它们。
func (r *Runtime) Tools() []tools.ToolMetadata {
	if r == nil {
		return nil
	}
	seen := make(map[string]tools.ToolMetadata)
	add := func(metas []tools.ToolMetadata) {
		for _, m := range metas {
			if _, ok := seen[m.Name]; !ok {
				seen[m.Name] = m
			}
		}
	}
	if r.Registry != nil {
		add(r.Registry.List())
	}
	r.pluginTargetsMu.RLock()
	for _, target := range r.pluginTargets {
		for _, tool := range target.tools {
			if tool != nil {
				add([]tools.ToolMetadata{tool.Metadata()})
			}
		}
	}
	r.pluginTargetsMu.RUnlock()
	r.mcpMu.Lock()
	discoveredByServer := make(map[string][]mcp.DiscoveredTool, len(r.mcpDiscovered))
	for server, discovered := range r.mcpDiscovered {
		discoveredByServer[server] = append([]mcp.DiscoveredTool(nil), discovered...)
	}
	r.mcpMu.Unlock()
	for server, discovered := range discoveredByServer {
		seenNames := make(map[string]bool, len(discovered))
		for _, dt := range discovered {
			exposed := mcpExposedToolName(server, dt.Name)
			if seenNames[exposed] {
				continue
			}
			seenNames[exposed] = true
			add([]tools.ToolMetadata{mcp.NewToolAdapterAs(nil, exposed, dt).Metadata()})
		}
	}

	out := make([]tools.ToolMetadata, 0, len(seen))
	for _, m := range seen {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// toPermissionRules 把配置规则转换成内核规则，避免 core/permission 反向依赖 config。
func toPermissionRules(in []config.PermissionRule) []permission.Rule {
	out := make([]permission.Rule, 0, len(in))
	for _, r := range in {
		out = append(out, permission.Rule{
			Tool:    r.Tool,
			Pattern: r.Pattern,
			Action:  permission.Kind(r.Action),
		})
	}
	return out
}

// ToolRiskLevel 导出同一个 bash AST 分级，供 UI 审批卡展示风险等级时复用，
// 保证「卡片上写的风险」与「内核判定用的风险」来自同一套规则。
func ToolRiskLevel(tool string, input json.RawMessage) permission.Risk {
	return toolRiskLevel(tool, input)
}

// classifyTurnErrorForLoop 把内核错误分类接进 turn.finished 事件
// （agent/session.ClassifyTurnError → TurnLoopOptions.ErrorClassifier）。
// 远端 adapter 据此渲染错误卡片，不必各自实现文案分类（§10.1 A 表 #3）。
func classifyTurnErrorForLoop(err error) (title, detail string, retryable bool) {
	info := agentsession.ClassifyTurnError(err)
	return info.Title, info.Detail, info.Retryable
}

// toolRiskLevel 用 bash 的 AST 安全分析给命令分级；其它工具默认 Normal。
func toolRiskLevel(tool string, input json.RawMessage) permission.Risk {
	if tool != "bash" {
		return permission.RiskNormal
	}
	var in bash.BashInput
	if err := json.Unmarshal(input, &in); err != nil {
		// 参数都解析不了时按危险处理，交给审批/拒绝，而不是默认放行。
		return permission.RiskDangerous
	}
	level, _ := bash.AnalyzeCommandSafety(in.Command)
	switch level {
	case bash.SafetyStrictDeny:
		return permission.RiskDestructive
	case bash.SafetyNeedConfirm:
		return permission.RiskDangerous
	default:
		return permission.RiskNormal
	}
}

// WatchConfig 在后台监听 ~/.cofellow/config.json，被外部改写时自动热应用。
//
// 使用场景（2026-11-26 用户需求）：让 Magpie 风格的插件直接改写配置文件来切换
// 模型/BaseURL/Key，而不必重启应用。此前所有热更新都要求进程内调用，
// 外部写入只能等重启——这正是插件最核心的使用方式，所以必须补上。
//
// 参数：
//   - ctx：应用生命周期，取消即停止监听（由调用方用 Runtime 的根 ctx 或自己的 ctx）；
//   - onApplied：热应用成功后的通知（host 用它把新配置投影到 UI）。
//     在监听协程上串行调用，实现方需自行切回 UI 线程。
//
// 返回的 watcher 也暴露给宿主：host 在**进程内**改完配置并自己应用后，
// 应调用 watcher.MarkApplied(cfg)，否则监听器会把这次自写当成外部修改。
func (r *Runtime) WatchConfig(ctx context.Context, interval time.Duration, onApplied func(*config.AppConfig)) *config.ConfigWatcher {
	watcher := config.NewConfigWatcher(interval)
	// 基线：当前运行时已经应用的配置。
	watcher.MarkApplied(r.Config)
	// Runtime 记住它：进程内写盘（UpdateModelConfig / SetPermissionMode 等）
	// 之后要经 markConfigApplied 同步基线，否则监听器会把自写当成外部修改。
	r.configWatcherMu.Lock()
	r.configWatcher = watcher
	r.configWatcherMu.Unlock()

	go watcher.Run(ctx, func(next *config.AppConfig) {
		if err := r.ApplyConfig(next); err != nil {
			return
		}
		if onApplied != nil {
			onApplied(next)
		}
	})
	return watcher
}

// markConfigApplied 在进程内热更新写盘之后同步监听器基线。
//
// 不这么做会出现「自写 → 监听触发 → ApplyConfig 再重建客户端」的双重热更新：
// 功能上不算错，但会白白丢掉连接池，也会让子代理的流订阅重建一次。
func (r *Runtime) markConfigApplied(cfg *config.AppConfig) {
	if r == nil {
		return
	}
	r.configWatcherMu.RLock()
	w := r.configWatcher
	r.configWatcherMu.RUnlock()
	if w != nil {
		w.MarkApplied(cfg)
	}
}

// maxStepsOf 读取单轮最大步数，旧配置或显式 0 回落到默认值。
func maxStepsOf(cfg *config.AppConfig) int {
	if cfg != nil && cfg.Budget.MaxSteps > 0 {
		return cfg.Budget.MaxSteps
	}
	return config.DefaultMaxSteps
}

// toolLoadingMode 把配置里的工具加载策略翻译成执行循环的枚举。
// 缺失或未知值按按需加载处理（与 config.BehaviorConfig.Normalize 的收敛方向一致）。
func toolLoadingMode(cfg *config.AppConfig) loop.ToolLoadingMode {
	if cfg != nil && !cfg.Behavior.ToolLoadingDeferred() {
		return loop.ToolLoadingFull
	}
	return loop.ToolLoadingDefer
}

// deriveBudgetOptions 由模型上下文窗口推导输入预算。
// 窗口已知时按「窗口 - 输出预留 - 10% 安全余量」计算；未知窗口回落到配置预算。
// 这样 128k/200k 模型不会仍被默认 64000 截断，同时保留小窗口模型的安全边界。
func deriveBudgetOptions(cfg *config.AppConfig) corecontext.BudgetOptions {
	if cfg == nil {
		return agentsession.DeriveBudgetOptions(nil, config.ModelConfig{})
	}
	return agentsession.DeriveBudgetOptions(cfg, cfg.Model)
}

// deriveBudgetOptionsForRunnerModel 按 runner 记录的模型身份推导预算。
//
// 全局配置热更新时不能一刀切地把全局预算写进每个会话 runner：跟随全局的会话
// 该换成新全局模型的窗口，但有着自己模型记忆的会话必须继续用它自己那份窗口，
// 否则「全局切到一个没有窗口元数据的模型」会让所有会话的压缩阈值一起掉到
// 64000（大窗口会话聊几轮就被压缩）。
//
// 身份在配置里查不到（模型已被删除/停用）时回落到全局模型：那种情况下
// 会话记录的模型本来也用不了，下一轮 PrepareRunner 会把会话切回全局默认。
func deriveBudgetOptionsForRunnerModel(cfg *config.AppConfig, providerID, modelID string) corecontext.BudgetOptions {
	if cfg == nil {
		return agentsession.DeriveBudgetOptions(nil, config.ModelConfig{})
	}
	if resolved, ok := cfg.ResolveModel(providerID, modelID); ok {
		return agentsession.DeriveBudgetOptions(cfg, resolved)
	}
	return agentsession.DeriveBudgetOptions(cfg, cfg.Model)
}

// Close 优雅释放所有外部进程与定时资源
func (r *Runtime) Close() {
	if r.Scheduler != nil {
		r.Scheduler.Stop()
	}
	// 后台子代理必须一起取消：否则进程退出后它们仍在改工作区文件。
	if r.SubagentMgr != nil {
		// 先摘掉唤醒回调：取消触发的收尾不应在退出过程中再起新回合。
		r.SubagentMgr.SetBackgroundWake(nil)
		r.SubagentMgr.CancelAll()
	}
	// 后台 Bash 进程同理：应用退出后不能留下仍在写文件/占端口的孤儿命令。
	if r.Background != nil {
		r.Background.Close()
	}
	if r.Knowledge != nil {
		_ = r.Knowledge.Close()
	}
	// 插件投影与子进程池按执行目录各一份；先摘指针再逐个关闭，
	// 池在投影器之后关闭，避免仍在场的 lazy adapter 指向已关闭的管道。
	r.pluginMu.Lock()
	r.PluginProj = nil
	r.pluginMu.Unlock()
	r.pluginTargetsMu.Lock()
	targets := r.pluginTargets
	r.pluginTargets = nil
	r.pluginTargetsMu.Unlock()
	for _, t := range targets {
		t.close()
	}
	// 用户配置的 MCP 连接：先停掉空闲巡检、再标记关闭，避免后台重连结果继续写入；
	// 最后关闭当前连接。
	r.stopMCPIdleSweeper()
	r.mcpMu.Lock()
	r.mcpClosed = true
	mcpClients := make([]*mcp.Client, 0, len(r.mcpClients))
	for _, client := range r.mcpClients {
		mcpClients = append(mcpClients, client)
	}
	for _, list := range r.mcpRetired {
		mcpClients = append(mcpClients, list...)
	}
	r.mcpClients = make(map[string]*mcp.Client)
	r.mcpPoolServer = make(map[string]string)
	r.mcpToolNames = make(map[string][]string)
	r.mcpDiscovered = make(map[string][]mcp.DiscoveredTool)
	r.mcpLastUsed = make(map[string]time.Time)
	r.mcpInFlight = make(map[string]int)
	r.mcpRetired = make(map[string][]*mcp.Client)
	r.mcpPending = make(map[string]bool)
	r.mcpFingerprints = make(map[string]string)
	r.mcpScopes = make(map[string]string)
	r.mcpMu.Unlock()
	r.mcpServerLocksMu.Lock()
	r.mcpServerLocks = make(map[string]*sync.Mutex)
	r.mcpServerLocksMu.Unlock()
	for _, client := range mcpClients {
		_ = client.Close()
	}
}

// projectToolsWithSeed 投影插件工具，并在懒启动模式下补齐缺失的工具元数据。
//
// 冷启动（首次安装或插件升级后 configHash 变化）时本地没有 tools/list 缓存，
// ProjectAll 只能返回 0 个插件工具。这里立刻做一次一次性采集（起进程、抓清单、
// 立即关闭），再投影一次让工具可用；常态启动全部命中缓存，这段是零开销。
func projectToolsWithSeed(ctx context.Context, proj *plugin.Projector, pool *plugin.MCPPool) ([]tools.Tool, error) {
	projected, err := proj.ProjectAll(ctx)
	if err != nil {
		return nil, err
	}
	if pool == nil || !proj.LazyStart || !pool.SeedMissing(ctx) {
		return projected, nil
	}
	if seeded, seedErr := proj.ProjectAll(ctx); seedErr == nil {
		return seeded, nil
	}
	return projected, nil
}

// EnsureDefaultSession 获取或创建当前活动会话
func (r *Runtime) EnsureDefaultSession(workspacePath string) (*session.Session, error) {
	metas, err := r.SessStore.ListSessions()
	if err == nil {
		for _, m := range metas {
			sess, err := r.SessStore.LoadSession(m.ID)
			if err == nil && sess.WorkspacePath == workspacePath {
				return sess, nil
			}
		}
	}
	title := "Task " + strings.TrimPrefix(filepath.Base(workspacePath), ".")
	if title == "Task " || title == "Task ." || title == "Task" {
		title = "Default Working Session"
	}
	return r.SessStore.CreateSession(workspacePath, title)
}

// toolStartCallback / toolEndCallback 从 StreamCallbacks 中取出工具事件回调。
// Callbacks 本身可能为 nil（CLI/测试路径），这里统一兜底，避免解引用空指针。
// NewSessionRunner 为**一个会话**构造（或复用）独立的 TurnRunner（多会话并行的核心）。
//
// 为什么必须每会话一个 TurnLoop：TurnLoop.turnMu 串行化轮次（loop.go:106），
// 共用一个实例时第二个会话的轮次会阻塞在锁上，表现为「界面停在 Thinking...
// 直到另一个会话跑完，且没有任何提示」。每会话一个实例，turnMu 自然变成
// 「本会话一轮」，并行才成立。
//
// 共享什么、隔离什么：
//   - 共享：工具注册中心（只读，每轮由 Registry.For 取工作区快照）、记忆库、
//     模型客户端、子代理管理器、自动化调度器 —— 这些没有会话级可变状态；
//   - 隔离：TurnLoop 自身（状态机、turnMu、用量明细、工具调度器）、
//     权限 Service（会话级授权按 SessionID 键隔离，但模式/规则跟随 Runtime）。
//
// 键是 sessionID + 工作区而不是仅工作区：同一工作区的两个任务正是最常见的
// 并行场景，若按工作区复用，它们仍会串行。
//
// 工具根不再靠 SetWorkspaceRoot 切换：每轮由 TurnLoop 调 Registry.For(workspacePath)，
// 因此不同工作区的会话并行时不会互相改根。
func (r *Runtime) NewSessionRunner(sessionID, workspacePath string) agentsession.TurnRunner {
	if r == nil || r.Registry == nil || r.ModelClient == nil {
		return nil
	}
	if strings.TrimSpace(workspacePath) == "" {
		workspacePath = r.workspacePath
	}
	toolRoot := workspacePath
	if abs, err := filepath.Abs(workspacePath); err == nil {
		toolRoot = abs
	}

	// 已有实例直接复用：先查缓存再扫描技能目录、读 AGENTS.md 与记忆库。
	//
	// 每次 Submit 都会经由 RunnerFactory 调到这里；把缓存判断放在重活前面，
	// 排队中的每条消息就不必重复扫目录。覆盖层指纹变了则重建：身份/技能
	// 改动在下一轮边界生效。
	overlay, hasOverlay := r.sessionOverlay(sessionID)
	overlayRev := ""
	if hasOverlay {
		overlayRev = overlay.Revision
	}
	key := runnerKey(sessionID, toolRoot)
	r.runnersMu.Lock()
	if existing := r.sessionRunners[key]; existing != nil && r.runnerOverlayRev[key] == overlayRev {
		projectRoot := r.runnerMemoryRoot[key]
		r.runnersMu.Unlock()
		// 每次提交都补一次会话级 MCP 连接：热更新新增的 server、空闲回收后
		// 的连接都由这里按需重建（内部 pending 去重，不会重复 spawn）。
		r.ensureMCPForSession(sessionID, projectRoot)
		return existing
	}
	r.runnersMu.Unlock()

	// 记忆按**该会话自己的项目根**绑定，而不是运行时当前激活的项目。
	//
	// 这是跨项目串味的根治点：workspacePath 只是执行目录（worktree 会话
	// 那里是 worktree cwd），项目身份要从会话记录里查 ProjectRoot。
	// 查不到时退回执行目录——普通任务两者相同，行为不变。
	memoryRoot := r.projectRootForSession(sessionID, toolRoot)
	r.ensureMCPForSession(sessionID, memoryRoot)
	retriever, extractor := r.memoryClientsFor(memoryRoot)
	// 提取器按项目共享 store/client，但游标必须按会话独立：否则一个长会话
	// 会把游标推到后面，短会话的 Extraction 永远判定「没有新消息」。
	if concrete, ok := extractor.(*extraction.MemoryExtractor); ok {
		extractor = concrete.FreshCursor()
	}
	// 保证本执行目录的插件投影存在（首次会话在这里按需建立；失败不阻塞
	// 会话本身，工具面少掉插件，下一次重投影会补上）。
	if _, err := r.pluginTargetFor(sessionID, toolRoot, memoryRoot); err != nil {
		log.Printf("plugin projection for %q: %v", toolRoot, err)
	}
	scope := r.buildSessionScope(sessionID, toolRoot, memoryRoot)

	r.systemPromptMu.RLock()
	sysPrompt := r.systemPrompt
	r.systemPromptMu.RUnlock()

	opts := loop.TurnLoopOptions{
		MaxSteps:   maxStepsOf(r.Config),
		BudgetOpts: deriveBudgetOptions(r.Config),
		// 摘要器在 runner 构造后换成跟随 GetModel 的 provider：prepareRunner
		// 会把 runner 切到会话自己的模型，静态摘要器会继续用全局模型。
		Retriever:               retriever,
		Extractor:               extractor,
		SemanticRecall:          r.Config.MemorySemanticRecallEnabled(),
		MemoryRoot:              scope.MemoryDir,
		ProjectInstructions:     scope.ProjectInstructions,
		ProjectInstructionsPath: scope.ProjectInstructionsPath,
		WorkspacePath:           scope.WorkspacePath,
		ProjectRoot:             scope.ProjectRoot,
		PlanFileReference:       true,
		PlanFallbackDir:         filepath.Join(config.AppHome(), "plans"),
		SkillsPrompt:            scope.SkillsPrompt,
		ReplyLanguage:           r.Config.Behavior.ReplyLanguageValue(),
		SystemPrompt:            sysPrompt,
		ToolImages:              r.Config.Model.SupportsVision,
		ToolLoading:             toolLoadingMode(r.Config),
		// 工具事件回调属于「这个 loop 的宿主」，因此每会话独立。
		// UI 收到后按 sessionID 路由（见 turn_events.go / tool_events.go）。
		OnToolStart:       toolStartCallback(r.Callbacks),
		OnToolEnd:         toolEndCallback(r.Callbacks),
		Permission:        r.Permission,
		PermissionBroker:  r.permissionBroker,
		ErrorClassifier:   classifyTurnErrorForLoop,
		Hooks:             scope.Hooks,
		BackgroundTasks:   r.backgroundNotifier,
		OnTurnStart:       r.turnStart,
		AgentListing:      func() string { return r.agentListingFor(scope.WorkspacePath, scope.ProjectRoot) },
		KnowledgeGuidance: func() string { return r.knowledgeGuidanceForSession(sessionID) },
		VisualizeGuidance: func() string { return r.visualizeGuidanceForSession(sessionID) },
		// 与主装配同一口径：服务端联网覆盖后，本地搜索工具连执行一并禁掉，
		// 否则「请求里没声明、却仍能被调用」。与会话覆盖层的 denylist 在
		// loop 里合并生效，不会互相覆盖。
		DisallowedTools: r.localSearchToolDenylist(),
	}
	// 按会话应用覆盖层（伙伴 / 委派任务）。没有覆盖时保持原装配不动。
	//
	// 起点是 scope 的注册表：基础工具 + 本执行目录的插件工具。
	registry := scope.Registry
	if registry == nil {
		registry = r.Registry
	}
	if hasOverlay {
		registry = applySessionOverlay(overlay, &opts, registry)
	}

	runner := loop.NewTurnLoop(registry, r.ModelClient, opts)
	// 压缩摘要必须用该会话「此刻」的模型：prepareRunner 通过 SetModel 切到会话
	// 自己的模型后，构造期绑定的全局摘要器会让压缩请求仍打到全局模型。
	runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
		o.Summarizer = newModelSummarizerFor(runner.GetModel)
	})
	if r.Config != nil {
		runner.SetModelInfo(r.Config.Selection.ProviderID, r.Config.Selection.ModelID)
		runner.SetModelFingerprint(config.ModelFingerprint(r.Config.Model))
	}
	// 登记到缓存。构造期间可能有同会话并发调用，先复查一次，避免重复实例
	// 覆盖掉先登记的那份（它已经带着用量明细与状态机进度）。
	r.runnersMu.Lock()
	if existing := r.sessionRunners[key]; existing != nil && r.runnerOverlayRev[key] == overlayRev {
		r.runnersMu.Unlock()
		return existing
	}
	if r.sessionRunners == nil {
		r.sessionRunners = make(map[string]agentsession.TurnRunner)
	}
	if r.runnerMemoryRoot == nil {
		r.runnerMemoryRoot = make(map[string]string)
	}
	if r.runnerOverlayRev == nil {
		r.runnerOverlayRev = make(map[string]string)
	}
	r.sessionRunners[key] = runner
	r.runnerMemoryRoot[key] = memoryRoot
	r.runnerOverlayRev[key] = overlayRev
	r.runnersMu.Unlock()
	return runner
}

// projectRootForSession 解析某会话的项目主目录（记忆库的隔离键）。
//
// worktree 会话的 ProjectRoot 是源仓库，执行目录才是 worktree cwd；
// 记忆必须跟项目主目录走（见 docs/kernel 与 SetWorkspaceFor 的说明）。
// 会话不存在（草稿态首次提交、测试桩）时退回执行目录。
func (r *Runtime) projectRootForSession(sessionID, fallback string) string {
	if r.SessStore == nil || sessionID == "" {
		return fallback
	}
	sess, err := r.SessStore.LoadSession(sessionID)
	if err != nil || sess == nil {
		return fallback
	}
	if root := strings.TrimSpace(sess.ProjectRoot); root != "" {
		return root
	}
	if wp := strings.TrimSpace(sess.WorkspacePath); wp != "" {
		return wp
	}
	return fallback
}

// memoryRootOfRunner 反查某个已登记 runner 的项目根。
func (r *Runtime) memoryRootOfRunner(runner agentsession.TurnRunner) (string, bool) {
	r.runnersMu.RLock()
	defer r.runnersMu.RUnlock()
	for key, candidate := range r.sessionRunners {
		if candidate == runner {
			if root, ok := r.runnerMemoryRoot[key]; ok && root != "" {
				return root, true
			}
			return "", false
		}
	}
	return "", false
}

// SessionRunner 取指定会话已有的 runner（不新建）；不存在时返回 nil。
func (r *Runtime) SessionRunner(sessionID, workspacePath string) agentsession.TurnRunner {
	toolRoot := workspacePath
	if abs, err := filepath.Abs(workspacePath); err == nil {
		toolRoot = abs
	}
	r.runnersMu.RLock()
	defer r.runnersMu.RUnlock()
	return r.sessionRunners[runnerKey(sessionID, toolRoot)]
}

// ReleaseSessionRunner 丢弃某会话的 runner，避免表随会话数无限增长。
//
// 会话删除/关闭时调用。runner 本身很轻（状态机 + 一把锁），
// 真正占资源的是该会话自己的 MCP 连接与插件子进程池：
// 默认 session 隔离后它们不再与其他会话共享，必须随会话一起释放。
func (r *Runtime) ReleaseSessionRunner(sessionID string) {
	if sessionID == "" {
		return
	}
	prefix := sessionID + "\x00"
	r.runnersMu.Lock()
	for k := range r.sessionRunners {
		if strings.HasPrefix(k, prefix) {
			delete(r.sessionRunners, k)
			// 项目根映射必须同步删除：留着会让新 runner 复用旧键时
			// 拿到不匹配的项目根（或让映射无限增长）。
			delete(r.runnerMemoryRoot, k)
			delete(r.runnerOverlayRev, k)
		}
	}
	r.runnersMu.Unlock()

	// 会话删除后待办没有归属，随 runner 一起释放，避免 map 无界增长。
	if r.todoStore != nil {
		r.todoStore.RemoveSession(sessionID)
	}
	// 关闭该会话独占的连接/子进程池；workspace 隔离的共享池不受影响。
	r.releaseSessionMCP(sessionID)
	r.releasePluginTargetsForSession(sessionID)
}

// runnerKey 是每会话 runner 的键：会话 ID + 工作区绝对路径。
//
// 带上工作区是因为同一会话可能切换工作区；换了工作区必须换一个绑定新根的
// 快照，否则工具根还是旧的。
func runnerKey(sessionID, toolRoot string) string {
	if sessionID == "" {
		return toolRoot
	}
	return sessionID + "\x00" + toolRoot
}

// syncSessionRunners 把热更新作用到全部已创建的每会话 runner。
// hot 对每个 runner 调用一次；调用方负责给出幂等的更新逻辑。
func (r *Runtime) syncSessionRunners(hot func(agentsession.TurnRunner)) {
	if hot == nil {
		return
	}
	r.runnersMu.RLock()
	runners := make([]agentsession.TurnRunner, 0, len(r.sessionRunners))
	for _, runner := range r.sessionRunners {
		runners = append(runners, runner)
	}
	r.runnersMu.RUnlock()
	for _, runner := range runners {
		hot(runner)
	}
}

// refreshSessionRunnerSkills 按每个 runner 自己的工作区重算技能清单。
//
// 全局技能/插件状态变化（重投影、重扫、内置工具开关）要热更新到已存在的
// 会话，但清单本身是**按工作区**的：插件的 project 级启停、项目内
// `.cofellow/skills` 都只属于某一个项目。拿当前激活项目的一份广播，
// 会把 A 项目的技能塞进 B 项目的会话。这里从 runnerKey 与
// runnerMemoryRoot 反查各自的执行目录/项目根，逐个重建。
//
// 调用频率低（插件或技能变更、工作区切换），且每个 runner 只扫自己目录。
func (r *Runtime) refreshSessionRunnerSkills() {
	type entry struct {
		runner        agentsession.TurnRunner
		exec, project string
	}
	r.runnersMu.RLock()
	entries := make([]entry, 0, len(r.sessionRunners))
	for key, runner := range r.sessionRunners {
		entries = append(entries, entry{
			runner:  runner,
			exec:    runnerKeyWorkspace(key),
			project: r.runnerMemoryRoot[key],
		})
	}
	r.runnersMu.RUnlock()
	for _, e := range entries {
		prompt := r.skillsPromptFor(e.exec, e.project)
		e.runner.UpdateOptions(func(opts *loop.TurnLoopOptions) { opts.SkillsPrompt = prompt })
	}
}

// runnerKeyWorkspace 从 runnerKey 取回执行目录。
func runnerKeyWorkspace(key string) string {
	if i := strings.LastIndex(key, "\x00"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// retrieverInterface / extractorInterface 把具体指针转成接口，
// 关闭记忆时必须显式传 nil：typed-nil 装进接口会变成非 nil，
// TurnLoop 的 `opts.Retriever != nil` 判断就会失效。
func (r *Runtime) retrieverInterface() loop.MemoryRetriever {
	if r.Retriever == nil {
		return nil
	}
	return r.Retriever
}

func (r *Runtime) extractorInterface() loop.MemoryExtractor {
	if r.Extractor == nil {
		return nil
	}
	return r.Extractor
}

// NewModelClient 按给定模型配置构造客户端，并挂上当前的子代理 scoped 通道。
//
// 供 adapter 做「本地热替换」用（UI 设置页/模型胶囊先换客户端再通知 Runtime）。
// 父轮正文不经过客户端（走 ctx 里的 TurnSink），所以这里只需要处理子代理通道；
// 但漏掉它就会让子代理卡停止更新且毫无报错，因此必须由 Runtime 提供，
// 不能让 adapter 自己拼 StreamHandler。
func (r *Runtime) NewModelClient(cfg config.ModelConfig) loop.ModelClient {
	return model.NewProvider(cfg, newStreamHandler(func() *subagent.Manager { return r.SubagentMgr }))
}

// resolveSubagentModel 把子代理的模型选择解析成运行时配置。
//
// 客户端与预算共用同一条解析链：两边各自 ResolveSelection 会出现
// 「客户端用 A 模型、预算按 B 模型窗口算」的错位。
func resolveSubagentModel(sel subagent.ModelSelection) (*config.AppConfig, config.ModelConfig, bool) {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return nil, config.ModelConfig{}, false
	}
	cfg.Selection = config.Selection{
		ProviderID:     sel.ProviderID,
		ModelID:        sel.ModelID,
		ReasoningLevel: sel.Reasoning,
	}
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		return nil, config.ModelConfig{}, false
	}
	return cfg, resolved, true
}

// subagentModelClient 按子智能体的模型覆盖构造独立客户端。
//
// 解析失败时返回 nil，让 Manager 回退父模型（例如供应商已被删除/停用）。
// 子智能体不共享父轮的 TurnSink，但仍要挂 scoped 通道：它的进度由父界面按
// agentID 订阅，这与父模型是谁无关。
func subagentModelClient(sel subagent.ModelSelection) loop.ModelClient {
	_, resolved, ok := resolveSubagentModel(sel)
	if !ok {
		return nil
	}
	return model.NewProvider(resolved, nil)
}

// subagentBudgetFor 按子代理**实际模型**推导上下文预算。
//
// 子代理可能继承父轮模型或规格覆盖，窗口与全局不同；沿用全局预算会让
// 压缩阈值错位（1M 窗口的模型按 64k 压缩 → 聊几轮就失忆重读）。
func subagentBudgetFor(sel subagent.ModelSelection) corecontext.BudgetOptions {
	cfg, resolved, ok := resolveSubagentModel(sel)
	if !ok {
		return corecontext.BudgetOptions{}
	}
	return agentsession.DeriveBudgetOptions(cfg, resolved)
}

func toolStartCallback(cb *StreamCallbacks) func(ev loop.ToolEvent) {
	if cb == nil {
		return nil
	}
	return cb.OnToolStart
}

func toolEndCallback(cb *StreamCallbacks) func(ev loop.ToolEvent) {
	if cb == nil {
		return nil
	}
	return cb.OnToolEnd
}

// newStreamHandler 构造模型层 handler。
//
// 唯一的目的是「子代理通道」：父轮正文走 ctx 里的 TurnSink，不再经过这里。
// 集中成一个工厂，是因为热切模型（UpdateModelConfig / UI 设置页 / 模型胶囊切换）
// 会重建客户端；过去每处各写一份字面量，漏一处就导致新客户端上子代理的流
// 「无人订阅」而被丢弃——子代理卡从此不再更新，且没有任何报错。
//
// 参数用取值函数而不是 *subagent.Manager：构造期 Manager 还没建立，
// 闭包必须延迟到真正有子代理流时再取当前实例。
func newStreamHandler(mgr func() *subagent.Manager) *model.StreamHandler {
	return &model.StreamHandler{
		// 不接这两个回调时子代理增量被丢弃（不回退父轮通道），
		// 这正是「子代理内容不污染主对话」的实现方式。
		OnScopedText: func(scope, chunk string) {
			if m := mgr(); m != nil {
				m.OnScopedText(scope, chunk)
			}
		},
		OnScopedReasoning: func(scope, chunk string) {
			if m := mgr(); m != nil {
				m.OnScopedText(scope, chunk)
			}
		},
	}
}

// knowledgeEmbedderFromConfig 按配置构造知识库嵌入客户端。
//
// 复用模型供应商的连接信息：用户在模型设置里配过的 BaseURL/APIKey 直接可用，
// 只需要再填一个嵌入模型名。Ollama 与 OpenAI 兼容端点共用同一个实现。
// 未配置模型名时返回 nil，知识库保持纯 BM25。
func knowledgeEmbedderFromConfig(cfg *config.AppConfig) knowledge.Embedder {
	if cfg == nil {
		return nil
	}
	baseURL, apiKey, model, ok := cfg.ResolveKnowledgeEmbedding()
	if !ok {
		return nil
	}
	return knowledge.NewOpenAIEmbedder(knowledge.EmbeddingConfig{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Model:   model,
	})
}

// SetKnowledgeScope 注入会话级知识库作用域（UI 在构造期或启用项变化时调用）。
func (r *Runtime) SetKnowledgeScope(fn func(sessionID string) []string) {
	if r == nil {
		return
	}
	r.knowledgeScopeMu.Lock()
	r.knowledgeScope = fn
	r.knowledgeScopeMu.Unlock()
}

// SetVisualizeGuidance 注入会话级交互视图引导（桌面宿主在 WebView 可用且
// HTML 预览开启时调用；CLI/Web/远控不注入）。
func (r *Runtime) SetVisualizeGuidance(fn func(sessionID string) string) {
	if r == nil {
		return
	}
	r.visualizeGuidanceMu.Lock()
	r.visualizeGuidance = fn
	r.visualizeGuidanceMu.Unlock()
}

// SetBrowserViewHost 注入桌面宿主的应用内浏览器面板。
// CLI/Web/远控不注入，browser 工具固定走 chromedp。
func (r *Runtime) SetBrowserViewHost(host tools.BrowserViewHost) {
	if r == nil || r.browserTool == nil {
		return
	}
	r.browserTool.SetBrowserViewHost(host)
}

// visualizeGuidanceForSession 返回某会话的交互视图引导；未注入时为空。
func (r *Runtime) visualizeGuidanceForSession(sessionID string) string {
	if r == nil {
		return ""
	}
	r.visualizeGuidanceMu.RLock()
	fn := r.visualizeGuidance
	r.visualizeGuidanceMu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn(sessionID)
}

// knowledgeGuidanceForSession 生成本轮「知识库使用引导」文本。
//
// 会话没有启用任何知识库（输入框没勾选）时返回空串，loop 跳过注入：没启用库就不
// 该塞无关提示。库名查不到时退回不带库名的通用引导——引导的核心是「先检索再回答、
// 用 [cite:片段ID] 标注出处」，库名只是锦上添花。
func (r *Runtime) knowledgeGuidanceForSession(sessionID string) string {
	ids := r.knowledgeScopeIDs(sessionID)
	if len(ids) == 0 {
		return ""
	}
	prefix := "本会话已启用知识库"
	if names := r.knowledgeBaseNames(ids); len(names) > 0 {
		prefix += "：" + strings.Join(names, "、")
	}
	return prefix + "。当用户的问题可能涉及这些库中的资料（文档、笔记、FAQ、内部资料、代码说明等）时，" +
		"先调用 kb_search 检索，再基于检索结果回答，不要凭空编造库内内容；引用检索结果时，" +
		"在相关陈述后标注 [cite:片段ID]（ID 用 kb_search 返回的标记）。" +
		"若未命中或结果不足，可再用 kb_read 读取原文，或如实说明没有找到。"
}

// knowledgeScopeIDs 读取某会话当前启用的知识库 ID（运行时动态求值，反映中途增删）。
func (r *Runtime) knowledgeScopeIDs(sessionID string) []string {
	r.knowledgeScopeMu.RLock()
	fn := r.knowledgeScope
	r.knowledgeScopeMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(sessionID)
}

// knowledgeBaseNames 把知识库 ID 映射成名称；查不到的名字直接跳过。
func (r *Runtime) knowledgeBaseNames(ids []string) []string {
	if r.Knowledge == nil || len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	bases, err := r.Knowledge.ListBases(ctx)
	if err != nil {
		return nil
	}
	byID := make(map[string]string, len(bases))
	for _, b := range bases {
		byID[b.ID] = b.Name
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if name := strings.TrimSpace(byID[id]); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// knowledgeRerankerFromConfig 按配置构造重排器；未配置时返回 nil。
func knowledgeRerankerFromConfig(cfg *config.AppConfig) knowledge.Reranker {
	if cfg == nil {
		return nil
	}
	baseURL, apiKey, model, path, ok := cfg.ResolveKnowledgeRerank()
	if !ok {
		return nil
	}
	return knowledge.NewOpenAIReranker(knowledge.RerankConfig{
		BaseURL: baseURL, APIKey: apiKey, Model: model, Path: path,
	})
}

// knowledgeCreateDefaults 把配置里的建库默认参数转成 knowledge.CreateDefaults。
// 零值字段交给 Service.effectiveCreateDefaults 回落到包级默认常量。
func knowledgeCreateDefaults(cfg *config.AppConfig) knowledge.CreateDefaults {
	if cfg == nil {
		return knowledge.CreateDefaults{}
	}
	k := cfg.Knowledge
	return knowledge.CreateDefaults{
		ChunkSize:    k.DefaultChunkSize,
		ChunkOverlap: k.DefaultChunkOverlap,
		TopK:         k.DefaultTopK,
		Threshold:    k.DefaultThreshold,
		Strategy:     k.ChunkStrategy,
		Separator:    k.ChunkSeparator,
	}
}

// SetKnowledgeEmbedding 按新配置热替换知识库的嵌入模型、重排器与建库默认参数
// （设置页保存后调用）。已建立的向量按 model_id 隔离：换模型后旧向量不参与
// 检索，界面提示重建。方法名沿用历史叫法，实际覆盖整段 knowledge 配置。
func (r *Runtime) SetKnowledgeEmbedding(cfg *config.AppConfig) {
	if r == nil || r.Knowledge == nil {
		return
	}
	r.Knowledge.SetEmbedder(knowledgeEmbedderFromConfig(cfg))
	r.Knowledge.SetReranker(knowledgeRerankerFromConfig(cfg))
	r.Knowledge.SetCreateDefaults(knowledgeCreateDefaults(cfg))
}
