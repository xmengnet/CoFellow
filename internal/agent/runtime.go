package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/automation"
	"zcode-go/internal/config"
	corecontext "zcode-go/internal/core/context"
	"zcode-go/internal/core/hooks"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/permission"
	"zcode-go/internal/core/plan"
	"zcode-go/internal/core/subagent"
	"zcode-go/internal/memory/extraction"
	"zcode-go/internal/memory/recall"
	"zcode-go/internal/memory/store"
	"zcode-go/internal/model"
	"zcode-go/internal/plugin"
	"zcode-go/internal/session"
	"zcode-go/internal/skills"
	"zcode-go/internal/tools"
	"zcode-go/internal/tools/bash"
	"zcode-go/internal/tools/builtin"
	"zcode-go/internal/tools/diff"
	"zcode-go/internal/tools/mcp"
	"zcode-go/internal/tools/search"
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
	// HooksRunner 生命周期与工具执行钩子执行器（PreToolUse / PostToolUse 等）
	HooksRunner *hooks.Runner
	// Permission 是权限服务，由 SetPermissionBroker 显式接入 TurnLoop。
	Permission   *permission.Service
	Scheduler    *automation.Scheduler
	OffPeakQueue *automation.OffPeakQueue
	MemStore     *store.MemoryStore
	SessStore    session.Store
	ModelClient  loop.ModelClient
	TurnLoop     *loop.TurnLoop
	Retriever    *recall.MemoryRetriever
	Extractor    *extraction.MemoryExtractor
	// memoryEnabled 是记忆总开关：关闭时 Retriever/Extractor 不接入 TurnLoop，
	// 已沉淀的记忆文件保留，重新开启后立即恢复召回与异步提炼。
	memoryEnabled bool
	PluginStore   *plugin.Store
	PluginProj    *plugin.Projector
	// PluginPool 管理插件 MCP 子进程的按需启动与空闲回收（唯一生命周期所有者）。
	PluginPool *plugin.MCPPool
	// pluginMu 保护 PluginProj 指针：重投影在后台 goroutine 替换投影器，
	// UI 线程同时通过 PluginDiagnostics 读取旧快照，必须成对加锁。
	pluginMu sync.RWMutex
	// skillScanDirs / systemPrompt / workspace 记录构造期来源，重投影时按原样重建。
	skillScanDirs []string
	// systemPromptMu 保护 systemPrompt：保存个性化指令在 UI 线程重写它，
	// 定时/闲时任务在后台 goroutine 读取它构造独立 TurnLoop。
	systemPromptMu sync.RWMutex
	systemPrompt   string
	// webSearchMu 保护 WebSearch 配置：设置页保存后热更新，工具执行协程并发读取。
	webSearchMu   sync.RWMutex
	webSearchCfg  config.WebSearchConfig
	workspacePath string
	// workspaceTools / skillTool 供 SetWorkspace 统一重绑工具根与技能目录。
	workspaceTools []tools.WorkspaceAware
	skillTool      *skills.SkillTool
	MCPClients     []*mcp.Client
	Callbacks      *StreamCallbacks
	// permissionBroker 记录 SetPermissionBroker 注入的审批器，
	// 供 NewSessionRunner 给新会话的 TurnLoop 接线（否则新会话的 Ask 会被降级为 Deny）。
	permissionBroker permission.Broker
	// sessionRunners 是本 Runtime 创建过的每会话 TurnRunner。
	// 用于热切模型/权限时统一同步；键是 sessionID。
	runnersMu      sync.RWMutex
	sessionRunners map[string]agentsession.TurnRunner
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
	bashTool := &bash.BashTool{WorkDir: workspaceRoot}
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

	// 4.5 技能系统 (1)
	skillReg := skills.NewRegistry()
	scanDirs := []string{
		filepath.Join(rcfg.WorkspacePath, ".agents", "skills"),
		filepath.Join(rcfg.WorkspacePath, ".cofellow", "skills"),
		filepath.Join(config.AppHome(), "skills"),
	}
	for _, sd := range scanDirs {
		_, _ = skillReg.ScanDirectory(sd)
	}
	skillTool := skills.NewSkillTool(skillReg)
	_ = reg.Register(skillTool)

	// 4.6 规划模式与交互提问门禁 (3)
	//
	// 计划模式是**会话级**状态：A 会话进入计划模式不能拦住 B 的写操作，
	// 两个会话同时提交方案时各自的等待通道也不能互相覆盖。
	// 因此用 Registry 按会话持有 Controller，工具从执行期 ctx 解析。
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
	_ = reg.Register(subagent.NewAgentTool(subagentMgr))
	_ = reg.Register(subagent.NewSendMessageTool(subagentMgr))
	// TaskOutput / TaskStop：父 Agent 不阻塞地读取进度、停止跑偏的后台子代理。
	_ = reg.Register(subagent.NewTaskOutputTool(subagentMgr))
	_ = reg.Register(subagent.NewTaskStopTool(subagentMgr))

	// 4.8 自动化调度与闲时计算 (5)
	autoStore, _ := automation.NewStore(filepath.Join(config.AppHome(), "automations.json"))
	autoSched := automation.NewScheduler(autoStore, nil)
	_ = reg.Register(automation.NewCronCreateTool(autoSched))
	_ = reg.Register(automation.NewCronListTool(autoSched))
	_ = reg.Register(automation.NewCronDeleteTool(autoSched))
	autoSched.Start(ctx)

	offpeakQueue := automation.NewOffPeakQueue()
	_ = reg.Register(automation.NewOffPeakCreateTool(offpeakQueue))
	_ = reg.Register(automation.NewOffPeakListTool(offpeakQueue))

	// 4.9 挂载外部 MCP 插件
	mcpClients := mountConfiguredMCPClients(ctx, reg, cfg.MCPServers)

	// 4.10 挂载插件市场已安装插件（Skills 与 MCP Tools）
	//
	// 懒启动：ProjectAll 只登记 MCP server 与工具元数据，不 spawn 子进程。
	// 应用启动/空闲时不应有任何插件宿主进程（每个宿主约 70–150MB）。
	pluginStore := plugin.NewStore(plugin.DefaultPluginsDir())
	_ = pluginStore.EnsureDirectories()
	launchMode := plugin.NormalizeLaunchMode(cfg.Plugins.MCPRuntime())
	pluginPool := plugin.NewMCPPool(launchMode, plugin.DetectSystemEnvironment(),
		cfg.Plugins.MCPIdleGrace(), nil)
	pluginProj := plugin.NewProjector(pluginStore, skillReg)
	pluginProj.WorkspaceDir = rcfg.WorkspacePath
	pluginProj.LaunchMode = launchMode
	// LazyStart 关闭时回到「启动期同步拉起」，用于对照与回退。
	pluginProj.EnableLazyMCP(pluginPool)
	pluginProj.LazyStart = cfg.Plugins.MCPLazyStart()
	if projectedTools, err := projectToolsWithSeed(ctx, pluginProj, pluginPool); err == nil {
		for _, pt := range projectedTools {
			_ = reg.Register(pt)
		}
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
	hooksCfg, _ := hooks.LoadHooks()
	var hooksRunner *hooks.Runner
	if hooksCfg != nil {
		hooksRunner = hooks.NewRunner(hooksCfg)
	}

	systemPrompt := composeSystemPrompt(defaultSystemPrompt)
	loopOpts := loop.TurnLoopOptions{
		MaxSteps:      maxStepsOf(cfg),
		BudgetOpts:    deriveBudgetOptions(cfg),
		Summarizer:    newModelSummarizer(modelClient),
		Retriever:     loopRetriever,
		Extractor:     loopExtractor,
		WorkspacePath: rcfg.WorkspacePath,
		SkillsPrompt:  skillReg.FormatSkillsPrompt(),
		// 工具生命周期事件（可选）：直接透传给 UI 订阅方。
		OnToolStart:     toolStartCallback(rcfg.Callbacks),
		OnToolEnd:       toolEndCallback(rcfg.Callbacks),
		SystemPrompt:    systemPrompt,
		ErrorClassifier: classifyTurnErrorForLoop,
		Hooks:           hooksRunner,
	}
	agentLoop := loop.NewTurnLoop(reg, modelClient, loopOpts)
	// 模型身份只用于使用统计的模型归属（不参与网络请求）。
	agentLoop.SetModelInfo(cfg.Selection.ProviderID, cfg.Selection.ModelID)
	agentLoop.SetModelFingerprint(config.ModelFingerprint(cfg.Model))

	runtime := &Runtime{
		skillScanDirs:  scanDirs,
		systemPrompt:   systemPrompt,
		workspacePath:  rcfg.WorkspacePath,
		workspaceTools: workspaceTools,
		skillTool:      skillTool,
		Config:         cfg,
		Registry:       reg,
		SkillReg:       skillReg,
		SubagentMgr:    subagentMgr,
		PlanCtrl:       planCtrl,
		PlanReg:        planReg,
		Permission:     permSvc,
		HooksRunner:    hooksRunner,
		Scheduler:      autoSched,
		OffPeakQueue:   offpeakQueue,
		MemStore:       memStore,
		SessStore:      sessStore,
		ModelClient:    modelClient,
		TurnLoop:       agentLoop,
		Retriever:      retriever,
		Extractor:      extractor,
		memoryEnabled:  memoryEnabled,
		webSearchCfg:   cfg.WebSearch,
		// 初始指纹与构造期客户端一致，ApplyConfig 才能据此判断「真的变了才重建」。
		modelFingerprint: config.ModelFingerprint(cfg.Model),
		PluginStore:      pluginStore,
		PluginProj:       pluginProj,
		PluginPool:       pluginPool,
		MCPClients:       mcpClients,
		Callbacks:        rcfg.Callbacks,
	}
	runtimeRef = runtime
	// 定时任务必须在 Runtime 构造完成后接线：runner 需要 Registry / ModelClient / SessStore。
	autoSched.SetRunner(runtime.runAutomationTask)
	return runtime, nil
}

// ReprojectPlugins 重建插件投影：重新读安装/启用态，重置 skills 与 MCP 工具，
// 并同步更新 TurnLoop 的技能提示词。UI 里装完或启停插件后调用。
func (r *Runtime) ReprojectPlugins(ctx context.Context) error {
	if r.PluginStore == nil {
		return nil
	}

	r.pluginMu.RLock()
	oldProj := r.PluginProj
	r.pluginMu.RUnlock()
	if oldProj == nil {
		return nil
	}

	// 1. 只失效受影响的进程，不无差别杀掉全部插件宿主。
	//    懒启动模式下进程由 PluginPool 管理：重投影只要求它下次按新配置重建，
	//    仍在被其他插件会话使用的宿主不该被牵连关闭。
	if r.PluginPool != nil {
		r.PluginPool.Reset()
	}
	_ = oldProj.Close()

	// 2. 重建 skills 注册表：只保留插件目录之外的固定来源不受影响，
	//    插件带来的技能全部重新扫描，避免已停用插件的技能残留。
	skillReg := skills.NewRegistry()
	for _, dir := range r.skillScanDirs {
		_, _ = skillReg.ScanDirectory(dir)
	}

	projector := plugin.NewProjector(r.PluginStore, skillReg)
	projector.WorkspaceDir = r.workspacePath
	projector.LaunchMode = plugin.NormalizeLaunchMode(r.Config.Plugins.MCPRuntime())
	projector.EnableLazyMCP(r.PluginPool)
	projector.LazyStart = r.Config.Plugins.MCPLazyStart()

	projected, err := projectToolsWithSeed(ctx, projector, r.PluginPool)
	if err != nil {
		return err
	}
	for _, tool := range projected {
		// 用 Replace 而不是 Register：重投影前旧 MCP 子进程已关闭，
		// 同名工具若保留旧 adapter 会指向已关闭的管道。
		_ = r.Registry.Replace(tool)
	}

	r.SkillReg = skillReg
	// 插件带来的技能变更必须同步给 Skill 工具，否则 / 菜单与模型调用会看到两套清单。
	if r.skillTool != nil {
		r.skillTool.SetRegistry(skillReg)
	}
	// 投影完成后再发布新指针：UI 在重投影期间读到的始终是完整快照。
	r.pluginMu.Lock()
	r.PluginProj = projector
	r.pluginMu.Unlock()
	r.TurnLoop.SetSkillsPrompt(skillReg.FormatSkillsPrompt())
	return nil
}

// ReloadSkills 重新扫描全部技能目录并热更新技能注册表与 SkillTool。
func (r *Runtime) ReloadSkills() {
	if r == nil || r.SkillReg == nil {
		return
	}
	for _, dir := range r.skillScanDirs {
		_, _ = r.SkillReg.ScanDirectory(dir)
	}
	if r.skillTool != nil {
		r.skillTool.SetRegistry(r.SkillReg)
	}
	if r.TurnLoop != nil {
		r.TurnLoop.SetSkillsPrompt(r.SkillReg.FormatSkillsPrompt())
	}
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
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("workspace path cannot be empty")
	}

	toolRoot := path
	if abs, err := filepath.Abs(path); err == nil {
		toolRoot = abs
	}

	// 快速通道：若当前工作区路径未变且技能与记忆库已就绪，跳过耗时的重复重绑
	if r.workspacePath == path && r.SkillReg != nil && r.MemStore != nil {
		return nil
	}

	r.workspacePath = path
	for _, t := range r.workspaceTools {
		t.SetWorkspaceRoot(toolRoot)
	}
	if r.TurnLoop != nil {
		r.TurnLoop.SetWorkspace(toolRoot)
	}
	// 每会话 runner 独立持有 WorkspacePath（用于系统提示词里的 Working Directory）。
	// 不同步的话，切到新工作区的会话会按旧目录推理相对路径。
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		runner.UpdateOptions(func(opts *loop.TurnLoopOptions) { opts.WorkspacePath = toolRoot })
	})
	// 子代理的提示词工作目录也要跟着换：工具实例已重绑到新根，
	// 提示词里的 Working Directory 若还是旧路径，模型会按错目录推理。
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetWorkspacePath(toolRoot)
	}

	// 记忆库按项目隔离：换工作区必须换库。
	// 即使记忆总开关关闭也要更新 MemStore（设置页浏览与导入依赖它），
	// 但召回/提炼只在开启时重新接入 TurnLoop。
	if ms, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(path))); err == nil {
		r.MemStore = ms
		r.rebindMemoryClients()
	}

	// 技能目录随工作区变化：重扫并刷新提示词里的清单。
	if r.skillTool != nil {
		skillReg := skills.NewRegistry()
		dirs := []string{
			filepath.Join(path, ".agents", "skills"),
			filepath.Join(path, ".cofellow", "skills"),
			filepath.Join(config.AppHome(), "skills"),
		}
		for _, d := range dirs {
			_, _ = skillReg.ScanDirectory(d)
		}
		r.skillTool.SetRegistry(skillReg)
		r.SkillReg = skillReg
		r.skillScanDirs = dirs
		if r.TurnLoop != nil {
			r.TurnLoop.SetSkillsPrompt(skillReg.FormatSkillsPrompt())
		}
		skillsPrompt := skillReg.FormatSkillsPrompt()
		r.syncSessionRunners(func(runner agentsession.TurnRunner) {
			runner.UpdateOptions(func(opts *loop.TurnLoopOptions) { opts.SkillsPrompt = skillsPrompt })
		})
	}

	// 插件投影按工作区加载。子进程的 cwd 与 ZCODE_PROJECT_DIR 都绑在工作区上，
	// 换工作区必须重建投影：既有 lazy adapter 的 key 会在池里重新登记，
	// 旧进程随 Reset 关闭，下次调用按新 cwd 重启。
	r.pluginMu.Lock()
	if r.PluginProj != nil {
		r.PluginProj.WorkspaceDir = toolRoot
	}
	r.pluginMu.Unlock()

	// 懒启动模式下这一步只登记元数据，不 spawn 子进程，代价可忽略；
	// 关闭懒启动（回退路径）时会同步拉起，属于已知的调试成本。
	ctx, cancel := context.WithTimeout(context.Background(), pluginReprojectTimeout)
	defer cancel()
	if err := r.ReprojectPlugins(ctx); err != nil {
		return fmt.Errorf("reproject plugins for workspace %q: %w", toolRoot, err)
	}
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
				o.Summarizer = newModelSummarizer(newClient)
			})
		}
		// 只有「仍跟随全局模型」的会话换客户端：有独立模型记忆的会话保持不动，
		// 它们由执行前的 PrepareRunner 按自己的选择重建（与 UpdateModelConfig 同策略）。
		r.syncSessionRunners(func(runner agentsession.TurnRunner) {
			prov, mod := runner.ModelIdentity()
			followsGlobal := prov == prevProvider && mod == prevModel
			if followsGlobal {
				runner.SetModel(newClient)
				runner.SetModelInfo(identityProvider, identityModel)
				if setter, ok := runner.(interface{ SetModelFingerprint(string) }); ok {
					setter.SetModelFingerprint(r.modelFingerprint)
				}
			}
			runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
				o.MaxSteps = maxStepsOf(next)
				o.BudgetOpts = deriveBudgetOptions(next)
				if followsGlobal {
					o.Summarizer = newModelSummarizer(newClient)
				}
			})
		})
		if r.SubagentMgr != nil {
			r.SubagentMgr.SetModelClient(newClient)
		}
		// 记忆召回/提炼也走模型客户端；不重建会一直用切换前的模型（含旧 Key）。
		r.rebindMemoryClients()
	}

	// 2) 权限档位与规则。
	if r.Permission != nil {
		r.Permission.SetMode(permission.ParseMode(next.Permission.Mode))
	}

	// 3) 记忆开关（外部改写关掉记忆后，下一轮就不再召回）。
	enabled := next.MemoryEnabled()
	if enabled != r.memoryEnabled {
		r.SetMemoryEnabled(enabled)
	}

	// 4) 联网检索配置。
	r.SetWebSearchConfig(next.WebSearch)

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
		r.TurnLoop.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.MaxSteps = maxStepsOf(latest)
			o.BudgetOpts = deriveBudgetOptions(latest)
			// 摘要器必须跟随当前模型，否则压缩仍走旧客户端（可能已失效的 key/窗口）。
			o.Summarizer = newModelSummarizer(newClient)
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
		runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
			o.MaxSteps = maxStepsOf(latest)
			o.BudgetOpts = deriveBudgetOptions(latest)
			if followsGlobal {
				o.Summarizer = newModelSummarizer(newClient)
			}
		})
	})
	// 子代理持有自己的客户端引用：不同步就会一直用切换前的模型。
	if r.SubagentMgr != nil {
		r.SubagentMgr.SetModelClient(newClient)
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
	if !r.memoryEnabled || r.MemStore == nil || r.ModelClient == nil {
		r.Retriever = nil
		r.Extractor = nil
		r.TurnLoop.SetMemory(nil, nil)
		r.syncSessionRunners(func(runner agentsession.TurnRunner) { runner.SetMemory(nil, nil) })
		return
	}
	r.Retriever = recall.NewMemoryRetriever(r.MemStore, recall.NewModelSelector(r.ModelClient))
	r.Extractor = extraction.NewMemoryExtractor(r.MemStore, extraction.NewModelExtractor(r.ModelClient))
	r.TurnLoop.SetMemory(r.Retriever, r.Extractor)
	// 每会话 runner 必须换成新工作区的记忆库：否则切到项目 B 的会话
	// 仍在召回项目 A 的记忆（用户侧表现为「答非所问」）。
	r.syncSessionRunners(func(runner agentsession.TurnRunner) {
		runner.SetMemory(r.Retriever, r.Extractor)
	})
}

// MemoryEnabled 返回记忆总开关当前状态。
func (r *Runtime) MemoryEnabled() bool {
	return r.memoryEnabled
}

// SetMemoryEnabled 热切换记忆开关：
//   - 关闭后下一轮不再召回，也不再异步沉淀；已沉淀的记忆文件保留；
//   - 重新开启后立即恢复召回与提炼，不需要重启进程。
//
// 持久化由 UI 的 SetMemoryEnabled 负责；这里只同步运行时与内存配置。
func (r *Runtime) SetMemoryEnabled(enabled bool) {
	r.memoryEnabled = enabled
	if r.Config != nil {
		r.Config.Memory.Enabled = &enabled
	}
	r.rebindMemoryClients()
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
	}
	if r.Permission != nil {
		r.Permission.SetMode(mode)
	}
	return nil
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
	return nil
}

// SetActiveSessionIDProvider 注入当前会话 ID，用于方案文件命名（UI 切换会话时更新）。
func (r *Runtime) SetActiveSessionIDProvider(fn func() string) {
	if r.PlanCtrl != nil {
		r.PlanCtrl.SetSessionIDProvider(fn)
	}
}

// Tools 返回当前工具注册中心已注册的全部工具元数据列表（只读快照）
func (r *Runtime) Tools() []tools.ToolMetadata {
	if r == nil || r.Registry == nil {
		return nil
	}
	return r.Registry.List()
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

// deriveBudgetOptions 由模型上下文窗口推导输入预算。
// 窗口已知时按「窗口 - 输出预留 - 10% 安全余量」计算；未知窗口回落到配置预算。
// 这样 128k/200k 模型不会仍被默认 64000 截断，同时保留小窗口模型的安全边界。
func deriveBudgetOptions(cfg *config.AppConfig) corecontext.BudgetOptions {
	keep := config.DefaultKeepRecentToolTurns
	fallback := config.DefaultMaxContextTokens
	if cfg != nil {
		if cfg.Budget.KeepRecentToolTurns > 0 {
			keep = cfg.Budget.KeepRecentToolTurns
		}
		if cfg.Budget.MaxContextTokens > 0 {
			fallback = cfg.Budget.MaxContextTokens
		}
	}

	maxInput := fallback
	if cfg != nil && cfg.Model.ContextWindow > 0 {
		window := cfg.Model.ContextWindow
		reserve := cfg.Model.MaxOutputTokens
		if reserve <= 0 {
			reserve = 4096
		}
		candidate := window - reserve - window/10
		// 小窗口模型不能回落到更大的默认预算，否则仍会超窗；至少保留 2048 输入预算。
		if candidate < 2048 {
			candidate = window - reserve
		}
		if candidate < 2048 {
			candidate = 2048
		}
		maxInput = candidate
	}

	return corecontext.BudgetOptions{
		MaxTokens:           maxInput,
		KeepRecentToolTurns: keep,
	}
}

// Close 优雅释放所有外部进程与定时资源
func (r *Runtime) Close() {
	if r.Scheduler != nil {
		r.Scheduler.Stop()
	}
	// 后台子代理必须一起取消：否则进程退出后它们仍在改工作区文件。
	if r.SubagentMgr != nil {
		r.SubagentMgr.CancelAll()
	}
	r.pluginMu.Lock()
	proj := r.PluginProj
	r.PluginProj = nil
	r.pluginMu.Unlock()
	if proj != nil {
		_ = proj.Close()
	}
	// 懒启动模式下插件宿主由池持有；池必须在投影器之后关闭，
	// 否则仍在场的 lazy adapter 会指向已关闭的管道。
	if r.PluginPool != nil {
		_ = r.PluginPool.Close()
	}
	for _, client := range r.MCPClients {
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

	r.systemPromptMu.RLock()
	sysPrompt := r.systemPrompt
	r.systemPromptMu.RUnlock()

	opts := loop.TurnLoopOptions{
		MaxSteps:   maxStepsOf(r.Config),
		BudgetOpts: deriveBudgetOptions(r.Config),
		// 每会话独立摘要器：复用当前模型客户端（与 runner 所用的同一份配置）。
		Summarizer:    newModelSummarizer(r.ModelClient),
		Retriever:     r.retrieverInterface(),
		Extractor:     r.extractorInterface(),
		WorkspacePath: toolRoot,
		SkillsPrompt:  r.skillPrompt(),
		SystemPrompt:  sysPrompt,
		// 工具事件回调属于「这个 loop 的宿主」，因此每会话独立。
		// UI 收到后按 sessionID 路由（见 turn_events.go / tool_events.go）。
		OnToolStart:      toolStartCallback(r.Callbacks),
		OnToolEnd:        toolEndCallback(r.Callbacks),
		Permission:       r.Permission,
		PermissionBroker: r.permissionBroker,
		ErrorClassifier:  classifyTurnErrorForLoop,
	}
	key := runnerKey(sessionID, toolRoot)
	// 已有实例直接复用：重复构造会丢掉该会话的用量明细与状态机进度。
	r.runnersMu.Lock()
	if existing := r.sessionRunners[key]; existing != nil {
		r.runnersMu.Unlock()
		return existing
	}
	runner := loop.NewTurnLoop(r.Registry, r.ModelClient, opts)
	if r.Config != nil {
		runner.SetModelInfo(r.Config.Selection.ProviderID, r.Config.Selection.ModelID)
		runner.SetModelFingerprint(config.ModelFingerprint(r.Config.Model))
	}
	if r.sessionRunners == nil {
		r.sessionRunners = make(map[string]agentsession.TurnRunner)
	}
	r.sessionRunners[key] = runner
	r.runnersMu.Unlock()
	return runner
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
// 真正占资源的是模型客户端与工具，那些是共享的。
func (r *Runtime) ReleaseSessionRunner(sessionID string) {
	if sessionID == "" {
		return
	}
	prefix := sessionID + "\x00"
	r.runnersMu.Lock()
	defer r.runnersMu.Unlock()
	for k := range r.sessionRunners {
		if strings.HasPrefix(k, prefix) {
			delete(r.sessionRunners, k)
		}
	}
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

// subagentModelClient 按子智能体的模型覆盖构造独立客户端。
//
// 解析失败时返回 nil，让 Manager 回退父模型（例如供应商已被删除/停用）。
// 子智能体不共享父轮的 TurnSink，但仍要挂 scoped 通道：它的进度由父界面按
// agentID 订阅，这与父模型是谁无关。
func subagentModelClient(sel subagent.ModelSelection) loop.ModelClient {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return nil
	}
	cfg.Selection = config.Selection{
		ProviderID:     sel.ProviderID,
		ModelID:        sel.ModelID,
		ReasoningLevel: sel.Reasoning,
	}
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		return nil
	}
	return model.NewProvider(resolved, nil)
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
