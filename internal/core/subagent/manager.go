package subagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
)

// Manager 管理子智能体的定义、创建、生命周期与消息派发
type Manager struct {
	mu           sync.RWMutex
	specs        map[SubagentType]SubagentSpec
	instances    map[string]*SubagentInstance
	baseRegistry *tools.Registry
	modelClient  loop.ModelClient
	// modelProviderID/modelModelID 是 modelClient 对应的模型身份，供
	// 「既无规格覆盖也无父轮模型」的编程式派生登记用量归属。
	modelProviderID string
	modelModelID    string
	store           *Store
	clientFactory   func(selection ModelSelection) loop.ModelClient
	// userInstructions 是设置页「个性化」的用户级默认指令，Spawn 时追加到子智能体提示词。
	// 由 Runtime.ReloadUserInstructions 同步，只在下次 Spawn 生效。
	userInstructions string
	// permission 是父级的权限判定入口；子代理必须继承它，否则能绕过档位直接写文件
	// （parity spec P1-5）。为 nil 时子代理不做判定，只应在无头测试里出现。
	permission permission.Checker
	// toolLoading 跟随父级的工具加载策略；零值（空串）等于全量下发，
	// 与父级 TurnLoopOptions.ToolLoading 的零值语义保持一致。
	toolLoading loop.ToolLoadingMode
	// budgetOpts 是父级按模型窗口推导出的上下文预算，子代理必须继承。
	// 不继承时 TurnLoop 会回落到 32k，长探索任务反复撞线并被压缩到失忆
	// （见 SetBudgetOptions 的注释）。
	budgetOpts corecontext.BudgetOptions
	// budgetFactory 按「子代理实际模型」推导上下文预算（Runtime 注入）。
	//
	// budgetOpts 是全局模型的预算；子代理可能继承父轮模型或规格覆盖，
	// 窗口与全局不同时沿用 budgetOpts 会让压缩阈值错位（1M 窗口的模型按
	// 64k 压缩 → 聊几轮就失忆重读）。工厂存在时优先按实际模型推导。
	budgetFactory func(selection ModelSelection) corecontext.BudgetOptions
	// summarizerFactory 按「子代理实际使用的客户端」造摘要器。
	// 为 nil 时子代理压缩只能走本地裁剪（会整段丢历史）。
	summarizerFactory func(loop.ModelClient) corecontext.Summarizer
	// grants 由父级方案的 allowed_prompts 与用户规则构成，子代理共享同一份会话授权。
	broker permission.Broker
	// skillRegistry 供规格的 `skills` 字段预加载技能正文。
	// 为 nil 时只是不预加载，子代理仍可通过 Skill 工具按需装载（若工具池允许）。
	// skillRegistryFor 按会话工作区解析技能（Runtime 注入）；为空时回退全局快照。
	skillRegistryFor func(executionDir, projectRoot string) *skills.Registry
	skillRegistry    *skills.Registry
	// pluginDirsFor 按项目返回插件提供的子代理目录（Runtime 注入）。
	pluginDirsFor func(projectRoot string) []string
	// projectSpecs 缓存按会话解析的规格表；Reload/插件重投影时清空。
	// Agent 工具每轮都会读 Metadata，不能每次都扫目录。
	projectSpecs map[string]map[SubagentType]SubagentSpec
	// globalDisallowed 是对所有子代理生效的工具黑名单（小写归一）。
	// 由 Runtime 在模型启用服务端联网时注入，见 SetGlobalDisallowedTools。
	globalDisallowed map[string]bool
	// cancelMu 保护 running 的取消函数：后台子代理必须能被父轮次一起取消，
	// 否则「停止本轮」之后它仍在后台改文件（旧实现用 context.Background() 跑）。
	cancelMu sync.Mutex
	running  map[string]context.CancelFunc
	// observers 是执行过程事件的订阅者列表（父界面、日志、未来的网关）。
	// 见 events.go 的 AddSink：单槽会让后注册者静默覆盖先注册者。
	observers []func(SubagentEvent)
	// workspacePath 是子代理提示词里声明的 Working Directory。
	// 与工具根保持一致：工具实例复用父级的（已绑定工作区），提示词也必须写同一路径，
	// 否则模型看到 "."、实际写入却在项目目录，相对路径推理会出错。
	workspacePath string
	// liveMu/live 是同时存活（pending/running）的实例计数，用于实例上限。
	liveMu sync.Mutex
	live   int
	// alwaysBackground 决定 Agent 工具是否隐藏 run_in_background 并强制后台。
	// 由 Runtime 按 App 设置注入；默认 false 只影响直接构造 Manager 的内核测试。
	alwaysBackground bool
	// notifyMu 保护父会话的完成通知队列。队列只在内存中：子代理进程
	// 完成才产生通知，跨进程重启没有可恢复的后台实例。
	notifyMu      sync.Mutex
	notifications map[string][]pendingNotification
	// backgroundWake 在队列新增通知时唤醒父会话（Runtime → Service）。
	// 回调在 Manager 锁外调用；实现方必须自行异步化，不能长阻塞。
	backgroundWake func(sessionID string)
	// recorder 把每次执行落盘成可回看的子会话（见 recorder.go）。
	// 为 nil 时不落盘：CLI 与无头测试保持原行为。
	recorder SessionRecorder
	// sessionLoader 从持久化子会话冷恢复实例（进程重启后的 SendMessage）。
	// 为 nil 时未知 agentID 仍返回 not found。
	sessionLoader SessionLoader
	// turnSinkFactory 按子会话 ID 造事件 sink（见 turn_events.go）。
	turnSinkFactory func(sessionID string) types.TurnSink
	// turnSinks 是 agentID → 子会话事件转发器（只在已落盘时存在）。
	turnSinks map[string]*subagentTurnSink
	// parentSinks 是 agentID → 父轮次事件 sink。
	//
	// 子代理的进度原本只进子会话事件流，父会话看不到；协议适配层
	// （ACP 的 subagent_update）需要它才能告诉用户「子代理在跑/跑完了」。
	// 由 AgentTool 从父轮次 ctx 取出后随 SpawnOptions 传进来。
	parentSinks map[string]types.TurnSink
	// bg 是后台 bash 管理器：子代理被取消时按 owner 收掉它派生的后台命令。
	// 为 nil 时不清理（无头测试/未装配后台执行）。
	bg *bash.BackgroundManager
}

// SetBackgroundManager 注入后台 bash 管理器，用于取消子代理时清理其后台命令。
func (m *Manager) SetBackgroundManager(bg *bash.BackgroundManager) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bg = bg
}

// stopOwnedBackground 终止某个子代理派生的所有运行中后台命令。
func (m *Manager) stopOwnedBackground(agentID string) {
	m.mu.RLock()
	bg := m.bg
	m.mu.RUnlock()
	if bg != nil {
		bg.StopOwner(agentID)
	}
}

// SetPermission 注入父级权限判定与审批器；子代理循环会带上它们。
//
// 为什么必须继承：子代理拥有与父级相同的工具（write/edit/bash），
// 如果 child loop 不带 Permission，它在 plan 模式下也能写文件、在 build 档也不会请求确认，
// 等于把父级的档位约束用一个 Agent 调用绕过去了。
func (m *Manager) SetPermission(checker permission.Checker, broker permission.Broker) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.permission = checker
	m.broker = broker
}

// SetModelClient 在父级热切模型后同步子代理使用的客户端。
// 不重建 Manager 是为了保住已注册的 specs 与实例；新 Spawn 取新客户端。
func (m *Manager) SetModelClient(client loop.ModelClient) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.modelClient = client
}

// SetModelIdentity 记录 modelClient 对应的模型身份，与 SetModelClient 成对调用。
//
// 只影响「既无规格覆盖、也没有父轮模型」的派生（例如无 ctx 的编程式 Spawn）：
// 这些子代理没有别的身份来源，不给它登记就会在用量/轨迹里显示成空模型。
func (m *Manager) SetModelIdentity(providerID, modelID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.modelProviderID = providerID
	m.modelModelID = modelID
}

// SetSkillRegistry 注入技能注册表：规格声明了 skills 时，Spawn 会把对应技能正文
// 预加载进子代理的系统提示词（对齐原版 ZCode 的「skills 预加载为 meta 用户消息」）。
func (m *Manager) SetSkillRegistry(reg *skills.Registry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.skillRegistry = reg
}

// SetSkillRegistryResolver 注入「按执行目录/项目根解析技能」的回调。
// 子代理规格里的 `skills:` 预加载必须跟父会话的项目走；只读全局快照会在
// 用户切到别的项目后拿到错的技能正文。
func (m *Manager) SetSkillRegistryResolver(fn func(executionDir, projectRoot string) *skills.Registry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.skillRegistryFor = fn
}

// SetPluginAgentDirsResolver 注入「按项目返回插件子代理目录」的回调。
// 派生子代理时按父轮项目解析规格，不能读最后切换项目的全局列表。
func (m *Manager) SetPluginAgentDirsResolver(fn func(projectRoot string) []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pluginDirsFor = fn
	m.projectSpecs = nil
}

// InvalidateProjectSpecs 清空按会话的规格缓存（插件/工作区 agents 变化后调用）。
func (m *Manager) InvalidateProjectSpecs() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.projectSpecs = nil
}

func (m *Manager) skillsFor(executionDir, projectRoot string) *skills.Registry {
	m.mu.RLock()
	resolver, fallback := m.skillRegistryFor, m.skillRegistry
	m.mu.RUnlock()
	if resolver != nil {
		if reg := resolver(executionDir, projectRoot); reg != nil {
			return reg
		}
	}
	return fallback
}

// SetGlobalDisallowedTools 设置对所有子代理都生效的工具黑名单。
//
// 用途：模型启用服务端联网后，父级已把本地 WebSearch / web_fetch 从工具面
// 与执行路径上摘掉，子代理却仍按自己的规格白名单拿到它们（内置 explore 规格
// 里就写着 web_fetch / WebSearch）。白名单不报错、只是「能用」，于是子代理
// 会绕开服务端搜索直接打搜索 API——这正是父级想避免的双份计费。
//
// 传空表示清空（例如换回不支持服务端工具的模型）。
func (m *Manager) SetGlobalDisallowedTools(names []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(names) == 0 {
		m.globalDisallowed = nil
		return
	}
	m.globalDisallowed = make(map[string]bool, len(names))
	for _, name := range names {
		if key := strings.ToLower(strings.TrimSpace(name)); key != "" {
			m.globalDisallowed[key] = true
		}
	}
}

// globalDisallowedSnapshot 返回全局黑名单的只读拷贝（调用方无需再加锁）。
func (m *Manager) globalDisallowedSnapshot() map[string]bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.globalDisallowed) == 0 {
		return nil
	}
	out := make(map[string]bool, len(m.globalDisallowed))
	for k := range m.globalDisallowed {
		out[k] = true
	}
	return out
}

// SetUserInstructions 更新子智能体使用的用户级默认指令。
func (m *Manager) SetUserInstructions(content string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userInstructions = strings.TrimSpace(content)
}

// SetWorkspacePath 同步子代理提示词里的工作目录。
// 父级切换工作区时必须一起更新：child loop 的工具实例复用父级已重绑的那批，
// 只有提示词里的路径会落后，模型会按 "." 推理相对路径。
func (m *Manager) SetWorkspacePath(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.workspacePath = strings.TrimSpace(path)
	if m.store != nil {
		m.store.SetWorkspacePath(path)
		go m.Reload()
	}
}

// SetToolLoading 同步子代理的工具加载策略。
//
// 必须与父级一致：子代理在没有 allowedTools 白名单时会拿到完整工具面
// （含全部 MCP/插件工具）。父级按需加载而子代理全量下发，
// 一次「探索」子代理就会把整套 schema 重新灌进自己的上下文。
func (m *Manager) SetToolLoading(mode loop.ToolLoadingMode) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.toolLoading = mode
}

// SetBudgetOptions 同步父级的上下文预算（窗口推导后的输入预算 + 保留窗口）。
//
// 为什么必须继承：childOptions 若不传 BudgetOpts，normalizeTurnOptions 会给它
// 回落到 DefaultBudgetOptions（32k 输入预算）。父会话在 200k 窗口模型上按
// 「窗口 - 输出预留 - 10%」算出的预算是 ~170k，子代理却只有 32k——
// 探索型任务读十几个文件就撞线，进入「压缩 → 清掉工具输出 → 重读同一批文件」
// 的死循环（2026-12-08 实测一条 280 步的子代理）。
func (m *Manager) SetBudgetOptions(opts corecontext.BudgetOptions) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.budgetOpts = opts
}

// SetBudgetFactory 注入「按模型选择推导预算」的工厂。
//
// 与 SetBudgetOptions 的关系：budgetOpts 是全局模型的预算兜底；工厂存在时
// childOptions 优先按子代理实际模型（规格覆盖 / 父轮模型）推导，避免窗口
// 不一致导致的压缩阈值错位。工厂返回零值（MaxTokens<=0）时回落到 budgetOpts。
func (m *Manager) SetBudgetFactory(factory func(selection ModelSelection) corecontext.BudgetOptions) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.budgetFactory = factory
}

// budgetFor 返回子代理实际模型的预算；无工厂或解析失败时回落到父级预算。
//
// 调用方不得持有 m.mu（本方法自己加读锁）。
func (m *Manager) budgetFor(selection *ModelSelection) corecontext.BudgetOptions {
	m.mu.RLock()
	factory := m.budgetFactory
	fallback := m.budgetOpts
	m.mu.RUnlock()
	if factory != nil && selection != nil {
		if opts := factory(*selection); opts.MaxTokens > 0 {
			return opts
		}
	}
	return fallback
}

// SetSummarizerFactory 注入「按客户端造摘要器」的工厂。
//
// 与预算一起构成压缩的两条路径：预算决定何时压，摘要器决定压得好不好。
// 缺摘要器时压缩只能走本地裁剪，会把中段历史整段丢掉（含工具结果），
// 模型因此失忆并重读文件——这正是死循环的另一半。
//
// 用工厂而不是直接传实例：子代理可能用规格自己的模型覆盖（ModelSelection），
// 摘要器必须绑定「这个子代理实际用的客户端」，而不是父会话那一个。
func (m *Manager) SetSummarizerFactory(factory func(loop.ModelClient) corecontext.Summarizer) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.summarizerFactory = factory
}

// composeSystemPrompt 把用户级默认指令追加到子智能体基础提示词。
func (m *Manager) composeSystemPrompt(base string) string {
	m.mu.RLock()
	content := m.userInstructions
	m.mu.RUnlock()

	base = strings.TrimSpace(base)
	if content == "" {
		return base
	}
	if base == "" {
		return "## User Instructions\n\n" + content
	}
	return base + "\n\n## User Instructions\n\n" + content
}

// composeSpecSystemPrompt 将规格系统提示词、工作区 AGENTS.md 以及全局用户指令依次拼装。
func (m *Manager) composeSpecSystemPrompt(spec SubagentSpec, wsPath, projectRoot string) string {
	base := strings.TrimSpace(spec.SystemPrompt)

	if strings.TrimSpace(wsPath) == "" {
		m.mu.RLock()
		wsPath = m.workspacePath
		m.mu.RUnlock()
	}

	var sections []string
	if base != "" {
		sections = append(sections, base)
	}

	// 1. 若允许注入工作区 AGENTS.md，读取并拼入
	if spec.ShouldInjectAgentsMd() && wsPath != "" {
		wsAgentsMd := filepath.Join(wsPath, "AGENTS.md")
		if data, err := os.ReadFile(wsAgentsMd); err == nil {
			trimmed := strings.TrimSpace(string(data))
			if trimmed != "" {
				sections = append(sections, fmt.Sprintf("## Project Instructions (from %s)\n\n%s", wsAgentsMd, trimmed))
			}
		}
	}

	// 2. 预加载规格显式声明的技能：子代理没有父级的技能清单会话状态，
	// 若不在派生时注入，`skills:` 字段就是一条被静默忽略的配置。
	if section := m.renderSkillSections(spec.Skills, m.skillsFor(wsPath, projectRoot)); section != "" {
		sections = append(sections, section)
	}

	combined := strings.Join(sections, "\n\n")
	return m.composeSystemPrompt(combined)
}

// renderSkillSections 把规格声明的技能正文渲染成系统提示词片段。
// 技能不存在或已停用时跳过——配置错误不应该让派生直接失败。
func (m *Manager) renderSkillSections(names []string, reg *skills.Registry) string {
	if len(names) == 0 {
		return ""
	}
	if reg == nil {
		return ""
	}

	var sb strings.Builder
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		sk, ok := reg.Get(name)
		if !ok || !sk.Enabled {
			continue
		}
		if sb.Len() == 0 {
			sb.WriteString("## Preloaded Skills\n\nThe following skills are pinned for this task; follow their instructions.\n")
		}
		fmt.Fprintf(&sb, "\n<skill-instructions name=%q path=%q>\n%s\n</skill-instructions>\n", sk.Name, sk.Path, sk.Content)
	}
	return strings.TrimSpace(sb.String())
}

// NewManager 创建子智能体管理器并注册默认规格
func NewManager(baseReg *tools.Registry, modelClient loop.ModelClient) *Manager {
	m := &Manager{
		specs:         make(map[SubagentType]SubagentSpec),
		instances:     make(map[string]*SubagentInstance),
		baseRegistry:  baseReg,
		modelClient:   modelClient,
		running:       make(map[string]context.CancelFunc),
		notifications: make(map[string][]pendingNotification),
		turnSinks:     make(map[string]*subagentTurnSink),
		parentSinks:   make(map[string]types.TurnSink),
	}

	// 注册默认子智能体规格
	m.RegisterSpec(SubagentSpec{
		ID:           CreateAgentStateId(SourceBuiltin, ScopeBuiltin, "general-purpose"),
		Name:         "general-purpose",
		Type:         TypeGeneralPurpose,
		Description:  "通用子智能体，具备多步推理与代码编写能力",
		SystemPrompt: "You are a specialized subagent working on a delegated task. Focus strictly on the assigned task and provide a concise, factual final report.",
		Scope:        ScopeBuiltin,
		Source:       SourceBuiltin,
		Enabled:      true,
		ReadOnly:     true,
		MaxSteps:     15,
	})

	m.RegisterSpec(SubagentSpec{
		ID:           CreateAgentStateId(SourceBuiltin, ScopeBuiltin, "explore"),
		Name:         "explore",
		Type:         TypeExplore,
		Description:  "代码与文件探索只读子智能体，仅具备只读工具权限，杜绝副作用污染",
		SystemPrompt: "You are an exploration subagent. Search and inspect the files or code thoroughly, synthesize your findings, and provide a clear structured summary without modifying any files. Use glob for broad file pattern matching, grep for searching file contents, and bash only for read-only commands (ls, git status, git log, git diff, find, cat, head, tail). Prefer parallel tool calls for grepping and reading files.",
		AllowedTools: []string{"read", "diff", "bash", "glob", "grep", "web_fetch", "WebSearch", "TodoWrite"},
		Scope:        ScopeBuiltin,
		Source:       SourceBuiltin,
		Enabled:      true,
		ReadOnly:     true,
		MaxSteps:     10,
	})

	m.RegisterSpec(SubagentSpec{
		ID:           CreateAgentStateId(SourceBuiltin, ScopeBuiltin, "code-search"),
		Name:         "code-search",
		Type:         TypeCodeSearch,
		Description:  "代码符号与结构搜索子智能体",
		SystemPrompt: "You are a code search subagent. Locate the target symbols, definitions, and references, and report exact file paths and line numbers. Use glob to find candidate files, grep to search symbols and references, and bash only for read-only commands (ls, git status, git log, git diff, find, cat, head, tail).",
		AllowedTools: []string{"read", "diff", "bash", "glob", "grep"},
		Scope:        ScopeBuiltin,
		Source:       SourceBuiltin,
		Enabled:      true,
		ReadOnly:     true,
		MaxSteps:     8,
	})

	return m
}

// SetStore 注入存储层并执行首次规格载入
func (m *Manager) SetStore(s *Store) {
	m.mu.Lock()
	m.store = s
	m.projectSpecs = nil
	m.mu.Unlock()
	m.Reload()
}

// Store 获取已注入的存储层（未注入时创建默认 Store）
func (m *Manager) Store() *Store {
	m.mu.RLock()
	s := m.store
	ws := m.workspacePath
	m.mu.RUnlock()
	if s != nil {
		return s
	}
	newStore := NewStore("", ws)
	m.mu.Lock()
	if m.store == nil {
		m.store = newStore
	} else {
		newStore = m.store
	}
	m.mu.Unlock()
	return newStore
}

// SetModelClientFactory 注入按规格 ModelSelection 构造独立客户端的工厂
func (m *Manager) SetModelClientFactory(factory func(selection ModelSelection) loop.ModelClient) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clientFactory = factory
}

// Reload 从 Store 重新加载**全局**规格（内置 + 用户级）。
//
// 不能读 Store.LoadAll()：那会带上「最后活动项目」的 workspace/插件 agents，
// 再被 specsFor 当成种子复制给所有项目——B 项目的 agent 会残留在 A 的
// listing 与 Spawn 里。项目级规格统一由 specsFor 调 LoadAllAt(exec, dirs)
// 按会话叠加，与原版「每个 AgentRuntime 只加载自己 workingDirectory 的
// definitions」一致。
func (m *Manager) Reload() {
	store := m.Store()
	if store == nil {
		return
	}
	specs, err := store.LoadAllAt("", nil)
	if err != nil {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.specs = make(map[SubagentType]SubagentSpec)
	for _, spec := range specs {
		m.specs[spec.Type] = spec
	}
	m.projectSpecs = nil
}

// RegisterSpec 注册或覆盖子智能体规格定义
func (m *Manager) RegisterSpec(spec SubagentSpec) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.specs[spec.Type] = spec
	m.projectSpecs = nil
}

// GetSpec 获取指定类型的规格定义
func (m *Manager) GetSpec(t SubagentType) (SubagentSpec, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	spec, ok := m.specs[t]
	return spec, ok
}

// ListSpecs 列出所有可用的子智能体规格
func (m *Manager) ListSpecs() []SubagentSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.listSpecsLocked(false)
}

// ListEnabledSpecs 列出所有当前启用的子智能体规格
func (m *Manager) ListEnabledSpecs() []SubagentSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.listSpecsLocked(true)
}

func (m *Manager) listSpecsLocked(onlyEnabled bool) []SubagentSpec {
	list := make([]SubagentSpec, 0, len(m.specs))
	for _, spec := range m.specs {
		if onlyEnabled && !spec.Enabled {
			continue
		}
		list = append(list, spec)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Scope == ScopeBuiltin && list[j].Scope != ScopeBuiltin {
			return true
		}
		if list[i].Scope != ScopeBuiltin && list[j].Scope == ScopeBuiltin {
			return false
		}
		return list[i].Name < list[j].Name
	})
	return list
}

func (m *Manager) availableTypeNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var names []string
	for t, spec := range m.specs {
		if spec.Enabled {
			names = append(names, string(t))
		}
	}
	sort.Strings(names)
	return names
}

// resolveSpec 解析子智能体类型：先按小写精确匹配，再回退到原样。
// 空类型按 general-purpose 处理，与 Spawn 的默认语义一致。
func (m *Manager) resolveSpec(t SubagentType) (SubagentSpec, bool) {
	if strings.TrimSpace(string(t)) == "" {
		t = TypeGeneralPurpose
	}
	spec, ok := m.GetSpec(SubagentType(strings.ToLower(string(t))))
	if !ok {
		spec, ok = m.GetSpec(t)
	}
	return spec, ok
}

// pickSpec 在一张规格表里按「小写精确 → 原样 → 空类型按 general-purpose」解析。
// want 为空时按 general-purpose 处理（与 Spawn 的默认语义一致）。
func pickSpec(specs map[SubagentType]SubagentSpec, want SubagentType) (SubagentSpec, bool) {
	t := want
	if strings.TrimSpace(string(t)) == "" {
		t = TypeGeneralPurpose
	}
	if spec, ok := specs[SubagentType(strings.ToLower(string(t)))]; ok {
		return spec, true
	}
	spec, ok := specs[t]
	return spec, ok
}

// resolveSpecFor 按父轮的执行目录/项目根解析规格：用户/工作区/插件规格
// 都以该会话为准，而不是 Manager 上一次 Reload 的活动项目快照。
func (m *Manager) resolveSpecFor(want SubagentType, executionDir, projectRoot string) (SubagentSpec, bool) {
	if strings.TrimSpace(executionDir) == "" && strings.TrimSpace(projectRoot) == "" {
		return m.resolveSpec(want)
	}
	return pickSpec(m.specsFor(executionDir, projectRoot), want)
}

// ListEnabledSpecsFor 列出某个会话可见的启用规格（Agent 工具的类型描述用）。
func (m *Manager) ListEnabledSpecsFor(executionDir, projectRoot string) []SubagentSpec {
	specs := m.specsFor(executionDir, projectRoot)
	list := make([]SubagentSpec, 0, len(specs))
	for _, spec := range specs {
		if spec.Enabled {
			list = append(list, spec)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Scope == ScopeBuiltin && list[j].Scope != ScopeBuiltin {
			return true
		}
		if list[i].Scope != ScopeBuiltin && list[j].Scope == ScopeBuiltin {
			return false
		}
		return list[i].Name < list[j].Name
	})
	return list
}

// FormatAgentListingFor 返回某会话可见的子代理清单，供每轮上下文注入。
// 与原版一致：类型由 ambient note 告知，而不是写进 Agent 工具的 schema。
func (m *Manager) FormatAgentListingFor(executionDir, projectRoot string) string {
	specs := m.ListEnabledSpecsFor(executionDir, projectRoot)
	if len(specs) == 0 {
		return ""
	}
	lines := make([]string, 0, len(specs)+1)
	lines = append(lines, "Available agent types for the Agent tool:")
	for _, spec := range specs {
		line := "- " + string(spec.Type) + ": " + spec.Description
		if len(spec.AllowedTools) > 0 {
			line += " (Tools: " + strings.Join(spec.AllowedTools, ", ") + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// availableTypeNamesFor 返回某个会话可见的类型名（拼错类型时的报错用）。
func (m *Manager) availableTypeNamesFor(executionDir, projectRoot string) []string {
	specs := m.specsFor(executionDir, projectRoot)
	names := make([]string, 0, len(specs))
	for t := range specs {
		names = append(names, string(t))
	}
	sort.Strings(names)
	return names
}

// specsFor 合并「全局注册表快照」与「该会话执行目录/项目」的规格；
// 项目来源后写，与 Reload 的优先级一致（插件 > 工作区 > 用户 > 内置）。
func (m *Manager) specsFor(executionDir, projectRoot string) map[SubagentType]SubagentSpec {
	key := executionDir + "\x00" + projectRoot
	m.mu.RLock()
	if cached := m.projectSpecs[key]; cached != nil {
		m.mu.RUnlock()
		return cached
	}
	specs := make(map[SubagentType]SubagentSpec)
	for t, spec := range m.specs {
		specs[t] = spec
	}
	resolver := m.pluginDirsFor
	m.mu.RUnlock()
	if store := m.Store(); store != nil {
		var dirs []string
		if resolver != nil {
			dirs = resolver(projectRoot)
		}
		if loaded, err := store.LoadAllAt(executionDir, dirs); err == nil {
			for _, spec := range loaded {
				specs[spec.Type] = spec
			}
		}
	}
	m.mu.Lock()
	if m.projectSpecs == nil {
		m.projectSpecs = make(map[string]map[SubagentType]SubagentSpec)
	}
	m.projectSpecs[key] = specs
	m.mu.Unlock()
	return specs
}

// SpecBackgroundFor 按父轮项目解析规格的 background 角色级设置。
func (m *Manager) SpecBackgroundFor(t SubagentType, executionDir, projectRoot string) bool {
	spec, ok := m.resolveSpecFor(t, executionDir, projectRoot)
	return ok && spec.Background
}

// SpecBackground 报告该规格是否声明了 background: true。
// AgentTool 用它决定返回「已后台启动」还是同步报告；Spawn 内部还会再强制一次，
// 保证 CLI 直接调用 Manager 时行为一致。
func (m *Manager) SpecBackground(t SubagentType) bool {
	spec, ok := m.resolveSpec(t)
	return ok && spec.Background
}

// defaultSubagentMaxSteps 是规格未声明 maxTurns 时的步数提醒阈值。
// 与 TurnLoopOptions 的默认值保持一致；它不是硬上限。
const defaultSubagentMaxSteps = 15

// maxStepsForSpec 取规格的步数提醒阈值，未声明时回落到默认值。
func maxStepsForSpec(spec SubagentSpec) int {
	if spec.MaxSteps > 0 {
		return spec.MaxSteps
	}
	return defaultSubagentMaxSteps
}

// Spawn 启动子智能体实例 (支持同步等待交付或后台异步运行)
func (m *Manager) Spawn(ctx context.Context, opts SpawnOptions) (*SubagentInstance, error) {
	subType := opts.SubagentType
	if subType == "" {
		subType = TypeGeneralPurpose
	}

	spec, exists := m.resolveSpecFor(subType, opts.WorkspacePath, opts.ProjectRoot)
	if !exists {
		return nil, fmt.Errorf("unknown subagent type %q; available types: %s", subType, strings.Join(m.availableTypeNamesFor(opts.WorkspacePath, opts.ProjectRoot), ", "))
	}
	if !spec.Enabled {
		return nil, fmt.Errorf("subagent %q is currently disabled in settings", subType)
	}

	// 角色级 background: true：该规格一律后台运行，模型显式传 false 也不改变
	// （与全局 alwaysBackground 的优先级语义一致——配置意图高于单次入参）。
	if spec.Background {
		opts.RunInBackground = true
		opts.NotifyOnComplete = true
	}

	// 实例上限：模型可以在同一轮里连续派发多个子代理，没有上限时
	// 一旦它进入「派发-不看结果-再派发」的循环，实例表会无限增长，
	// 每个实例还各持一份完整 History。超限时明确拒绝并提示清理手段，
	// 而不是静默排队（排队会让父轮以为已经派发成功）。
	//
	// 名额在实例结束时归还（见 runInstance 的 defer），所以上限约束的是
	// 同时存活的实例数，不是累计派发次数。
	if err := m.acquireSlot(); err != nil {
		return nil, err
	}
	// Spawn 中途失败（构造 loop 等）必须归还名额，否则一次失败永久少一个槽位。
	spawned := false
	defer func() {
		if !spawned {
			m.releaseSlot()
		}
	}()

	agentID := generateAgentID()

	// 构建子智能体隔离的工具注册中心（屏蔽共享状态工具、遵循允许/禁用清单）
	childReg := m.buildScopedRegistry(spec)

	maxSteps := maxStepsForSpec(spec)

	inst := &SubagentInstance{
		ID:               agentID,
		Type:             spec.Type,
		Description:      opts.Description,
		Status:           StatusPending,
		Prompt:           opts.Prompt,
		CreatedAt:        time.Now(),
		doneChan:         make(chan struct{}),
		ParentCallID:     opts.ParentCallID,
		ParentSessionID:  opts.ParentSessionID,
		WorkspacePath:    opts.WorkspacePath,
		ProjectRoot:      opts.ProjectRoot,
		NotifyOnComplete: opts.NotifyOnComplete,
	}

	// 初始系统消息注入：基础规格提示词 + 用户级默认指令。
	// 用户指令在 Spawn 时取快照，已创建的实例不会被后续保存改写。
	// 工作目录跟随发起这一轮（opts.WorkspacePath），不跟随管理器的全局绑定。
	if systemPrompt := m.composeSpecSystemPrompt(spec, m.workspaceFor(opts), opts.ProjectRoot); systemPrompt != "" {
		inst.History = append(inst.History, types.ModelMessage{
			Role: types.RoleSystem,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   systemPrompt,
			},
		})
	}

	m.mu.Lock()
	m.instances[agentID] = inst
	if opts.ParentSink != nil {
		if m.parentSinks == nil {
			m.parentSinks = make(map[string]types.TurnSink)
		}
		m.parentSinks[agentID] = opts.ParentSink
	}
	m.mu.Unlock()
	spawned = true

	// childLoop 必须在实例注册之后构造：childOptions 会把事件回调绑到
	// 这个实例（记步数与最近工具），早于注册就会拿到 nil 而丢掉所有进度。
	childClient, childSelection := m.childClientFor(spec, opts.ParentModel)
	childLoop := loop.NewTurnLoop(childReg, childClient, m.childOptions(spec, maxSteps, inst, opts, childClient, childSelection))
	m.applyChildModelIdentity(inst, childLoop, childSelection)

	// 子会话落盘：把这次执行变成一条可回看的会话记录。
	//
	// 必须在 Started 事件之前绑定：Started 会触发新轮次的 turn.started，
	// 绑定晚了第一轮的开场事件就会丢，客户端会少一轮对话骨架。
	// 失败时 bindSubagentSession 返回空串，后续记录器调用全部跳过。
	m.bindSubagentSession(SubagentSessionInfo{
		AgentID:          agentID,
		SubagentType:     spec.Type,
		Title:            opts.Description,
		Prompt:           opts.Prompt,
		ParentSessionID:  opts.ParentSessionID,
		ParentToolCallID: opts.ParentCallID,
		WorkspacePath:    m.workspaceFor(opts),
		ProjectRoot:      opts.ProjectRoot,
	})

	// 发布 Started：UI 立刻能把进度挂到派生它的那张 Agent 工具卡上。
	m.observe(SubagentEvent{
		Kind:         EventStarted,
		AgentID:      agentID,
		ParentCallID: opts.ParentCallID,
		Subagent:     spec.Type,
		Description:  opts.Description,
		Prompt:       opts.Prompt,
		Status:       StatusPending,
		MaxSteps:     maxSteps,
	})

	if opts.RunInBackground {
		// 后台异步执行：与原版 ZCode 的 detachParent 语义一致——
		// 后台子智能体不随父 turn 结束或「停止本轮」而取消，只能通过
		// StopTask（Cancel）或进程退出（CancelAll）显式停止。
		// 旧实现绑定父 ctx，父 turn 一结束子代理就被误杀（活不过一轮）。
		// WithoutCancel 保留父 ctx 的 values（trace、stream scope），只断开取消传播。
		bgCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		m.trackRunning(agentID, cancel)
		bgCtx = types.WithStreamScope(bgCtx, agentID)
		go m.watchStall(bgCtx, inst)
		go func() {
			defer m.untrackRunning(agentID)
			m.runInstance(bgCtx, inst, opts.Prompt, childLoop, opts.NotifyOnComplete)
		}()
		return inst, nil
	}

	// 同步执行
	m.runInstance(types.WithStreamScope(ctx, agentID), inst, opts.Prompt, childLoop, false)
	return inst, nil
}

// childClientFor 解析子代理实际使用的客户端与模型身份。
//
// 顺序对齐原版 ZCode 的 resolveSubagentSelection：
//  1. 规格自己配置的 ModelSelection（用户在「设置 → 子智能体」显式指定）；
//  2. 父轮模型（发起这次 Agent 调用的那一轮实际在跑的模型）；
//  3. 运行时全局客户端（无 ctx 的编程式派生，例如测试或嵌入调用）。
//
// 第 2 步是必须的：会话可以有自己的模型，而 Runtime 级的 Manager 只在全局
// 模型变化时换客户端。没有这一步时，用户在会话里切到模型 A、全局停在 B，
// 子代理会悄悄跑到 B 上执行，且按 B 的上下文窗口压缩。
//
// 返回的第二个值是「这个客户端对应的身份」，用于登记 SetModelInfo；
// 全局兜底时用 SetModelIdentity 记下的身份（未知则为 nil，保持原样）。
func (m *Manager) childClientFor(spec SubagentSpec, parent ModelSelection) (loop.ModelClient, *ModelSelection) {
	m.mu.RLock()
	factory := m.clientFactory
	global := m.modelClient
	m.mu.RUnlock()

	tryFactory := func(sel ModelSelection) (loop.ModelClient, *ModelSelection, bool) {
		if factory == nil || strings.TrimSpace(sel.ProviderID) == "" || strings.TrimSpace(sel.ModelID) == "" {
			return nil, nil, false
		}
		if client := factory(sel); client != nil {
			chosen := sel
			return client, &chosen, true
		}
		return nil, nil, false
	}

	if spec.ModelSelection != nil {
		if client, selected, ok := tryFactory(*spec.ModelSelection); ok {
			return client, selected
		}
		// 规格覆盖解析失败（供应商被删/停用）时退到父轮模型，而不是直接
		// 跳到全局：父轮模型至少和用户此刻在用的执行上下文一致。
		// 与原版的差别是有意为之——那边直接抛错；这里保留「配错了仍能跑」，
		// 但不再静默落到全局模型。
	}
	if client, selected, ok := tryFactory(parent); ok {
		return client, selected
	}
	return global, nil
}

// applyChildModelIdentity 把解析结果登记到实例与子循环。
//
// 子循环不登记身份时，step 用量与事件里的 provider/model 都是空串，
// 轨迹面板与用量统计无法区分「哪个模型跑的这一步」。
func (m *Manager) applyChildModelIdentity(inst *SubagentInstance, child *loop.TurnLoop, selection *ModelSelection) {
	if child == nil {
		return
	}
	if selection != nil {
		chosen := *selection
		inst.mu.Lock()
		inst.modelSelection = &chosen
		inst.mu.Unlock()
		child.SetModelInfo(chosen.ProviderID, chosen.ModelID)
		child.SetModelReasoningLevel(chosen.Reasoning)
		return
	}
	m.mu.RLock()
	providerID, modelID := m.modelProviderID, m.modelModelID
	m.mu.RUnlock()
	if providerID != "" && modelID != "" {
		child.SetModelInfo(providerID, modelID)
	}
}

// instanceModelSelection 取实例记录下来的模型选择（续跑沿用同一模型）。
func (m *Manager) instanceModelSelection(inst *SubagentInstance) ModelSelection {
	if inst == nil {
		return ModelSelection{}
	}
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if inst.modelSelection == nil {
		return ModelSelection{}
	}
	return *inst.modelSelection
}

// snapshotWorkspacePath 取当前工作目录（锁内读，供子会话记录器写入）。
func (m *Manager) snapshotWorkspacePath() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.workspacePath
}

// workspaceFor 取这次派生的执行目录：优先用调用方（父轮 ctx）给出的目录，
// 缺省回落到管理器全局绑定。
//
// 全局绑定只是「最近一次切到的项目」；并发项目里它不代表当前父轮，
// 用它会让子代理读写到别的项目。
func (m *Manager) workspaceFor(opts SpawnOptions) string {
	if ws := strings.TrimSpace(opts.WorkspacePath); ws != "" {
		return ws
	}
	return m.snapshotWorkspacePath()
}

// childOptions 构造子代理的循环配置。
//
// 子代理继承父级的权限判定与审批器（parity spec P1-5）：
// 否则它在 plan 模式下也能写文件、在 build 档也不会请求确认，
// 等于用一次 Agent 调用绕过整个档位约束。
// 子代理不继承 Memory 召回/提炼，也不注入父级全量技能清单——保持隔离上下文；
// 只有规格显式声明的 skills 会在派生时预加载（见 composeSpecSystemPrompt）。
// 工具事件镜像到 observer：父界面据此显示步数与最近工具，而不是只看到一张静止的卡。
//
// client 是**这个子代理实际使用的**模型客户端（可能来自规格的 ModelSelection
// 覆盖）：预算与摘要器都按它构造，否则摘要会走父会话的模型与上下文窗口。
//
// selection 是 client 对应的模型身份（nil 表示回落到全局客户端）。预算按它
// 推导：子代理继承父轮模型或规格覆盖时，窗口可能与全局不同，沿用全局预算
// 会让压缩阈值错位。
func (m *Manager) childOptions(spec SubagentSpec, maxSteps int, inst *SubagentInstance, opts SpawnOptions, client loop.ModelClient, selection *ModelSelection) loop.TurnLoopOptions {
	// workspaceFor 在为空时会读全局绑定（自己加锁），必须在拿 RLock 之前
	// 调用：否则持读锁再 RLock 遇到等待中的写者会死锁。
	workspace := m.workspaceFor(opts)
	m.mu.RLock()
	checker, broker := m.permission, m.broker
	toolLoading := m.toolLoading
	summarizerFactory := m.summarizerFactory
	m.mu.RUnlock()
	// budgetFor 自己加读锁，必须在上面 RUnlock 之后调用。
	budgetOpts := m.budgetFor(selection)

	// 规格级 permissionMode 只能在父级档位上收紧（见 modeScopedChecker）。
	if mode := permissionModeForSpec(spec); mode != "" && checker != nil {
		checker = modeScopedChecker{base: checker, mode: mode}
	}

	agentID := inst.ID
	subType := inst.Type
	description := inst.Description

	// 审批等待不算停滞：包一层 broker，把「正在等用户」的状态记到实例上。
	// 否则用户还没看到审批弹窗，停滞提醒就先报「子代理卡住了」。
	if broker != nil {
		broker = &progressTrackingBroker{base: broker, inst: inst}
	}

	onToolStart := func(ev loop.ToolEvent) {
		inst.noteProgress()
		inst.noteToolActivity(ev.Step, ev.Name)
		m.observe(SubagentEvent{
			Kind:         EventToolStart,
			AgentID:      agentID,
			ParentCallID: opts.ParentCallID,
			Subagent:     subType,
			Description:  description,
			Step:         ev.Step,
			Tool:         ev.Name,
			Input:        ev.Input,
			MaxSteps:     maxSteps,
		})
	}
	onToolEnd := func(ev loop.ToolEvent) {
		inst.noteProgress()
		errText := ""
		if ev.Err != nil {
			errText = ev.Err.Error()
		}
		inst.noteToolActivity(ev.Step, "")
		m.observe(SubagentEvent{
			Kind:         EventToolEnd,
			AgentID:      agentID,
			ParentCallID: opts.ParentCallID,
			Subagent:     subType,
			Description:  description,
			Step:         ev.Step,
			Tool:         ev.Name,
			Input:        ev.Input,
			Output:       ev.Output,
			Err:          errText,
			MaxSteps:     maxSteps,
		})
	}

	// 预算与摘要器：缺了任一条，长探索任务都会进入「压缩 → 失忆 → 重读」循环。
	// 摘要器绑定本子代理实际使用的客户端，模型覆盖（ModelSelection）时才不会
	// 用父会话的模型去总结子代理的历史。
	var summarizer corecontext.Summarizer
	if summarizerFactory != nil {
		summarizer = summarizerFactory(client)
	}

	return loop.TurnLoopOptions{
		MaxSteps:         maxSteps,
		BudgetOpts:       budgetOpts,
		Summarizer:       summarizer,
		Permission:       checker,
		PermissionBroker: broker,
		WorkspacePath:    workspace,
		ProjectRoot:      opts.ProjectRoot,
		ToolLoading:      toolLoading,
		OnToolStart:      onToolStart,
		OnToolEnd:        onToolEnd,
		// 模型步完成也是真实进度：长时间只思考不调工具时，
		// 停滞监听不能把「模型仍在出结果」误判成卡死。
		OnStepFinish: func(int, *loop.ModelStepResponse) { inst.noteProgress() },
	}
}

// progressTrackingBroker 在审批阻塞期间标记实例，供停滞监听跳过。
type progressTrackingBroker struct {
	base permission.Broker
	inst *SubagentInstance
}

var _ permission.Broker = (*progressTrackingBroker)(nil)

func (b *progressTrackingBroker) AskPermission(ctx context.Context, req permission.Request) (permission.Decision, error) {
	b.inst.setPermissionWaiting(true)
	defer b.inst.setPermissionWaiting(false)
	return b.base.AskPermission(ctx, req)
}

// maxLiveInstances 是同时存活的子代理上限。
// 取 16 的理由：模型单次派发通常只有 1–5 个（探索类任务会多一点），
// 超过 16 基本说明它在滥用 Agent 工具；指标准确性不重要，
// 重要的是有明确上限——步数本身已不再是硬停条件，并发数仍需要边界。
const maxLiveInstances = 16

// acquireSlot 占用一个实例名额；超限时返回可读错误。
//
// 「存活」定义为 pending/running。已完成的实例仍保留在 instances 里供
// SendMessage 追问与 TaskOutput 读取（最多保留 maxRetainedInstances 个），
// 但不占名额——否则长会话跑几十个子代理后就再也派发不出去了。
func (m *Manager) acquireSlot() error {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if m.live >= maxLiveInstances {
		return fmt.Errorf("too many concurrent subagents (limit %d); wait for a running one to finish or call TaskStop on an existing agent", maxLiveInstances)
	}
	m.live++
	return nil
}

// releaseSlot 归还一个实例名额。
func (m *Manager) releaseSlot() {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if m.live > 0 {
		m.live--
	}
}

// maxRetainedInstances 是已完成实例的保留上限，超出后按创建时间淘汰最旧的。
// 保留是为了让 SendMessage / TaskOutput 在完成后仍能读到结果，而不是必须当场消费。
const maxRetainedInstances = 50

// pruneInstances 淘汰超出保留上限的已完成实例（调用方不得持有 m.mu）。
func (m *Manager) pruneInstances() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.instances) <= maxRetainedInstances {
		return
	}
	type entry struct {
		id string
		at time.Time
	}
	finished := make([]entry, 0, len(m.instances))
	for id, inst := range m.instances {
		inst.mu.RLock()
		done := inst.Status == StatusCompleted || inst.Status == StatusFailed || inst.Status == StatusKilled
		at := inst.CreatedAt
		inst.mu.RUnlock()
		if done {
			finished = append(finished, entry{id: id, at: at})
		}
	}
	// 先删最旧的，直到回到上限；运行中的实例永不淘汰。
	sort.Slice(finished, func(i, j int) bool { return finished[i].at.Before(finished[j].at) })
	for _, e := range finished {
		if len(m.instances) <= maxRetainedInstances {
			break
		}
		delete(m.instances, e.id)
		// 子会话登记随实例一起清掉：否则保留表滚动时 turnSinks 会无限增长，
		// 冷恢复新增的登记尤其明显。
		delete(m.turnSinks, e.id)
		delete(m.parentSinks, e.id)
	}
}

// trackRunning 登记一个可取消的后台实例。
func (m *Manager) trackRunning(id string, cancel context.CancelFunc) {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	if m.running == nil {
		m.running = make(map[string]context.CancelFunc)
	}
	m.running[id] = cancel
}

// untrackRunning 实例结束后清理登记。
func (m *Manager) untrackRunning(id string) {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	delete(m.running, id)
}

// Cancel 取消一个正在后台运行的子代理。
// 返回 false 表示该实例不在运行（已完成或不存在），不是错误。
//
// 默认停止者是用户：这个入口只被「用户在界面上点停止」调用（活跃胶囊的停止
// 按钮、App 侧停止请求）。模型自己停走 CancelBy(…, StopInitiatorModel)。
func (m *Manager) Cancel(id string) bool {
	return m.CancelBy(id, StopInitiatorUser)
}

// CancelBy 按指定停止者取消子代理，语义对齐原版 SubagentStopOptions.initiator。
//
// initiator 会写进实例并随 killed 通知回投父会话（"was stopped by user" /
// "was stopped by CoFellow"）；空串等同于「系统路径」，既不改措辞也不回投通知
// ——应用退出（CancelAll）必须保持静默，不能因为收尾而凭空起一个回合。
func (m *Manager) CancelBy(id, initiator string) bool {
	m.cancelMu.Lock()
	cancel, ok := m.running[id]
	m.cancelMu.Unlock()
	if !ok {
		return false
	}
	// 先写终态再断 ctx：执行协程可能立刻从 ExecuteTurn 返回，晚一步写标记
	// 就会与 runInstance 的状态判定赛跑，把用户主动停止误报成 failed。
	if inst, ok := m.Get(id); ok {
		inst.markStopped(stopReasonText(initiator), initiator)
	}
	cancel()
	// 取消只断开 ctx 对前台命令的传播；后台 bash 是刻意脱离 ctx 的，
	// 必须按 owner 显式收掉（原版 subagent_child scope 的清理合同）。
	m.stopOwnedBackground(id)
	return true
}

// CancelAll 取消所有后台子代理；Runtime.Close 与「停止本轮」的级联清理使用。
func (m *Manager) CancelAll() int {
	m.cancelMu.Lock()
	ids := make([]string, 0, len(m.running))
	cancels := make([]context.CancelFunc, 0, len(m.running))
	for id, c := range m.running {
		ids = append(ids, id)
		cancels = append(cancels, c)
	}
	m.cancelMu.Unlock()
	for _, c := range cancels {
		c()
	}
	// CancelAll 是「应用退出 / 停止整轮」：每个被取消的子代理都要带走
	// 自己派生的后台 bash，不能只取消它们的轮次。
	for _, id := range ids {
		m.stopOwnedBackground(id)
	}
	return len(cancels)
}

// runInstance 执行子智能体循环。
//
// 结算顺序（每一步都要成立，否则 UI 会停在错误的终态）：
//  1. 先把状态改成终态并释放存活名额；
//  2. 再发 Finished 事件（订阅方读到的 Status 与事件一致）；
//  3. 最后关闭 doneChan——等待方被唤醒时状态一定已落定。
func (m *Manager) runInstance(ctx context.Context, inst *SubagentInstance, prompt string, childLoop *loop.TurnLoop, notifyOnComplete bool) {
	// 这轮工具执行 owner 是本子代理：后台 bash 因此获得 1 小时上限，
	// 并在 Cancel/CancelAll 时被按 owner 清理。
	ctx = tools.ContextWithTaskOwner(ctx, inst.ID)
	inst.mu.Lock()
	inst.Status = StatusRunning
	inst.currentLoop = childLoop
	inst.lastProgressAt = time.Now()
	inst.mu.Unlock()
	// 终态或早退都要摘掉循环引用：否则保留在实例表里的已完成实例会一直
	// 持有整轮子循环（注册表、工具定义、历史快照）。
	defer func() {
		inst.mu.Lock()
		inst.currentLoop = nil
		inst.mu.Unlock()
	}()

	// 运行中的增量落盘：子智能体可能跑很久，只在终态写一次的话，
	// 用户点进详情看到的永远是空白，进程被强杀还会整段丢失。
	// 语义与主会话的 checkpoint 一致——只写稳定前缀，绝不落悬空工具调用。
	//
	// 数据源必须拼「inst.History + 本轮 prompt + childLoop 已产生的消息」：
	// inst.History 要等 ExecuteTurn 返回才赋值，运行期只是 [system]，
	// 直接读它会让整个运行期落盘空壳（详情页退化成摘要块）。
	stopPersist := m.startSubagentPersist(inst, func() []types.ModelMessage {
		return inst.liveSnapshot(prompt, childLoop.TurnAddedMessages)
	})

	history, err := childLoop.ExecuteTurn(ctx, prompt, inst.History)

	stopPersist()

	inst.mu.Lock()
	inst.History = history
	// 最后一段助手正文在成功与失败路径下都是「部分报告」：失败时父模型据此
	// 判断已经做到哪一步，而不是只收到一句错误、必须从头再来。
	if partial := lastAssistantText(history); partial != "" {
		inst.FinalReport = partial
	}
	var status SubagentStatus
	var errText, report string
	if err != nil {
		// TaskStop 先写下的 killed 终态不能被循环返回的 ctx 取消错误覆盖成 failed。
		if inst.Status == StatusKilled {
			status = StatusKilled
		} else {
			inst.Status = StatusFailed
			status = StatusFailed
		}
		if inst.Error == "" {
			inst.Error = err.Error()
		}
		errText = inst.Error
		report = inst.FinalReport
	} else {
		inst.Status = StatusCompleted
		if inst.FinalReport == "" {
			inst.FinalReport = "Task executed successfully (no text output returned)."
		}
		status, report = StatusCompleted, inst.FinalReport
	}
	now := time.Now()
	inst.FinishedAt = &now
	parentCallID := inst.ParentCallID
	parentSessionID := inst.ParentSessionID
	agentID := inst.ID
	subType := inst.Type
	desc := inst.Description
	doneChan := inst.doneChan
	inst.mu.Unlock()

	// 用量累加：子代理可能被多次续跑，每次都要把这一轮的 token/工具/耗时
	// 汇入实例，TaskOutput 与 hand-back 才能给出「总共花了多少」。
	usageStatus := types.TurnUsageCompleted
	switch status {
	case StatusFailed:
		usageStatus = types.TurnUsageError
	case StatusKilled:
		usageStatus = types.TurnUsageCancelled
	}
	inst.addUsage(childLoop.LastTurnDetail(usageStatus))

	// 名额在终态落定后立即归还：完成实例仍可 SendMessage 追问，
	// 但那一次续跑会重新 acquireSlot（见 SendMessage），不会重复占位。
	m.releaseSlot()

	// 终态落盘：全量 transcript + 状态。放在 Finished 事件之前，
	// 保证订阅方收到 turn.finished 后立刻回拉快照就能读到完整记录
	// （否则最后一段正文会晚一个写周期才出现）。
	m.finishSubagentSession(agentID, inst, status, history, report, errText)

	m.observe(SubagentEvent{
		Kind:         EventFinished,
		AgentID:      agentID,
		ParentCallID: parentCallID,
		Subagent:     subType,
		Description:  desc,
		Output:       report,
		Err:          errText,
		Status:       status,
	})
	// 后台完成通知：父会话正忙时由下一次模型步取走；空闲时唤醒一个新回合。
	//
	// 被显式停止（用户点停止 / 模型 TaskStop）**同样要回投**——父模型不收到这条
	// killed 通知就会一直等一个永远不来的结果。只有两条路静默：
	//   - 上下文被系统路径取消（应用退出、停止整轮的级联取消）：没写 stopInitiator，
	//     这是「不要继续」的明确意图，凭空起一个回合去处理失败结果毫无意义；
	//   - 通知本身被关掉或没有父会话（同步执行由 hand-back 直接交付）。
	notify := false
	if notifyOnComplete && parentSessionID != "" {
		notify = !isCanceledSubagentRun(err) || inst.StopInitiator() != ""
	}
	if notify {
		m.enqueueBackgroundNotification(parentSessionID,
			formatSubagentNotification(agentID, status, desc, report, errText, inst.StopInitiator(), inst.usageSnapshot()))
	}
	close(doneChan)
	m.pruneInstances()
}

// steerDeliveryWindow 是「投递给运行中实例」的等待窗口。
//
// TurnLoop 在进入运行态之前会清空 steer 队列（防止上一轮的残留引导串轮），
// 恰好在这个窗口内到达的消息必须等它跨过起点再投，否则会被静默吃掉。
// 200ms 与原版一致（message-steering.ts：20 × 10ms），超时如实报错，
// 绝不假装送达——父模型会据此决定重试还是等它结束。
const (
	steerDeliveryWindow = 200 * time.Millisecond
	steerPollInterval   = 10 * time.Millisecond
)

// steerRunning 把消息作为引导投递给运行中的实例，不开启新轮次。
//
// 语义对齐原版（message-steering.ts 的 delivery: "guide"）：消息在当前轮
// 下一个模型步开始前追加进与会话历史，模型像处理用户插话一样处理它。
func (m *Manager) steerRunning(agentID, parentCallID string, subType SubagentType, current *loop.TurnLoop, message string) (string, error) {
	if current == nil {
		return "", fmt.Errorf("subagent %q is starting up; retry in a moment", agentID)
	}
	deadline := time.Now().Add(steerDeliveryWindow)
	for {
		if current.Running() {
			if err := current.Steer(types.NewTextContent(message)); err == nil {
				m.observe(SubagentEvent{
					Kind:         EventSteered,
					AgentID:      agentID,
					ParentCallID: parentCallID,
					Subagent:     subType,
					Text:         message,
				})
				return fmt.Sprintf("Message delivered to running subagent %s; it will see it before its next step.", agentID), nil
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("subagent %q is finishing its current turn; retry after it settles", agentID)
		}
		time.Sleep(steerPollInterval)
	}
}

// SendMessage 向已存在的子智能体发送消息。
//
// 运行中：作为引导投递给当前轮，在下一个模型步生效（不阻塞、不新开轮次）。
// 已结束：同步续跑一轮并返回其报告。
func (m *Manager) SendMessage(ctx context.Context, agentID string, message string) (string, error) {
	m.mu.RLock()
	inst, exists := m.instances[agentID]
	m.mu.RUnlock()

	if !exists {
		// 进程重启后实例表是空的：能从子会话冷恢复就先恢复，再走续跑。
		restored, err := m.restoreInstance(agentID)
		if err != nil {
			return "", err
		}
		if restored == nil {
			return "", fmt.Errorf("subagent %q not found", agentID)
		}
		inst = restored
	}

	inst.mu.Lock()
	if inst.Status == StatusRunning {
		current := inst.currentLoop
		parentCallID := inst.ParentCallID
		subType := inst.Type
		inst.mu.Unlock()
		return m.steerRunning(agentID, parentCallID, subType, current, message)
	}
	if inst.Status == StatusPending {
		inst.mu.Unlock()
		return "", fmt.Errorf("subagent %q has not started yet", agentID)
	}
	subType := inst.Type
	description := inst.Description
	parentCallID := inst.ParentCallID
	parentSessionID := inst.ParentSessionID
	workspacePath := inst.WorkspacePath
	projectRoot := inst.ProjectRoot
	inst.mu.Unlock()

	// 续跑必须继续使用原规格。resolveSpecFor 未命中或规格已停用时返回零值 spec，
	// 会让 buildScopedRegistryFrom 退化成「继承全部安全工具」，并丢掉
	// permissionMode 的收紧（只读 explore 可能因此获得写文件能力）。
	// 解析期间不持有 inst.mu：specsFor 可能读盘，且此时还没有改任何状态。
	spec, ok := m.resolveSpecFor(subType, workspacePath, projectRoot)
	if !ok {
		return "", fmt.Errorf("subagent type %q is no longer available; cannot resume %q", subType, agentID)
	}
	if !spec.Enabled {
		return "", fmt.Errorf("subagent %q is currently disabled in settings; cannot resume %q", subType, agentID)
	}
	maxSteps := maxStepsForSpec(spec)

	inst.mu.Lock()
	// 规格解析可能读盘；期间另一个 SendMessage 可能已经把它拉起来。
	if inst.Status == StatusRunning {
		current := inst.currentLoop
		inst.mu.Unlock()
		return m.steerRunning(agentID, parentCallID, subType, current, message)
	}
	if inst.Status == StatusPending {
		inst.mu.Unlock()
		return "", fmt.Errorf("subagent %q has not started yet", agentID)
	}
	inst.Status = StatusRunning
	inst.doneChan = make(chan struct{})
	// 续跑重置进度时钟：否则停滞监听会拿上一轮结束时的旧时间戳，
	// 在后台协程真正启动前就判「已空闲数小时」。
	inst.lastProgressAt = time.Now()
	inst.mu.Unlock()

	// 续跑同样要占名额：否则「并发上限」只约束首次派发，
	// 父轮可以用 SendMessage 把十几个已完成实例同时唤醒。
	if err := m.acquireSlot(); err != nil {
		inst.mu.Lock()
		inst.Status = StatusFailed
		inst.Error = err.Error()
		inst.mu.Unlock()
		return "", err
	}

	baseReg := tools.RegistryFromContext(ctx)
	if baseReg == nil {
		baseReg = m.baseRegistry
	}
	childReg := m.buildScopedRegistryFrom(spec, baseReg)
	// 续跑沿用实例首次派生时解析出的模型；冷恢复没有记录时退回到本次调用方
	// （ctx 里的父轮模型）。两者都没有才用全局客户端——中途换模型等于换执行者，
	// 历史里的推理与工具结果会在另一个模型上被重新解读。
	resumeSelection := m.instanceModelSelection(inst)
	if resumeSelection.ProviderID == "" || resumeSelection.ModelID == "" {
		if pm := tools.ParentModelFromContext(ctx); pm.ProviderID != "" && pm.ModelID != "" {
			resumeSelection = ModelSelection{
				ProviderID: pm.ProviderID,
				ModelID:    pm.ModelID,
				Reasoning:  pm.ReasoningLevel,
			}
		}
	}
	// 冷恢复同样要继承预算与摘要器：会话被恢复后往往还要继续跑很多步，
	// 回到 32k 预算会立刻重演「压缩 → 失忆 → 重读」。
	resumeClient, resumeChosen := m.childClientFor(spec, resumeSelection)
	childLoop := loop.NewTurnLoop(childReg, resumeClient, m.childOptions(spec, maxSteps, inst, SpawnOptions{
		Description:   description,
		SubagentType:  subType,
		ParentCallID:  parentCallID,
		WorkspacePath: workspacePath,
		ProjectRoot:   projectRoot,
	}, resumeClient, resumeChosen))
	m.applyChildModelIdentity(inst, childLoop, resumeChosen)

	m.observe(SubagentEvent{
		Kind:         EventStarted,
		AgentID:      agentID,
		ParentCallID: parentCallID,
		Subagent:     subType,
		Description:  description,
		Status:       StatusRunning,
		MaxSteps:     maxSteps,
	})

	// 有父会话时后台恢复：立即 ack，结果通过 task-notification 回到父会话。
	// 对齐原版「已结束子代理异步恢复」语义——父模型不该被一次续跑阻塞住，
	// 尤其当它同时还在处理别的工具结果时。
	if parentSessionID != "" {
		bgCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		m.trackRunning(agentID, cancel)
		bgCtx = types.WithStreamScope(bgCtx, agentID)
		go m.watchStall(bgCtx, inst)
		go func() {
			defer m.untrackRunning(agentID)
			m.runInstance(bgCtx, inst, message, childLoop, true)
		}()
		return fmt.Sprintf("Message sent to subagent %s; it is resuming in the background. "+
			"Its reply will arrive as a task notification. Use TaskOutput with agent_id %q to check progress.",
			agentID, agentID), nil
	}

	// 无父会话（CLI 直接调用）：没有通知回投目标，只能同步返回结果。
	m.runInstance(types.WithStreamScope(ctx, agentID), inst, message, childLoop, false)

	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if inst.Status == StatusFailed {
		return "", fmt.Errorf("subagent execution failed: %s", inst.Error)
	}
	return inst.FinalReport, nil
}

// restoreInstance 尝试从持久化子会话冷恢复一个实例。
//
// 只在 SendMessage 遇到未知 agentID 时调用：正常路径下实例表就是权威。
// 恢复出的实例是终态（不可能是 running/pending），因此不占存活名额；
// History 直接来自子会话 transcript——落盘只写稳定前缀（无悬空工具调用），
// 满足铁律 2，可以安全地继续追加。
func (m *Manager) restoreInstance(agentID string) (*SubagentInstance, error) {
	m.mu.RLock()
	loader := m.sessionLoader
	m.mu.RUnlock()
	if loader == nil {
		return nil, nil
	}

	cold, ok, err := loader.LoadSubagentInstance(agentID)
	if err != nil {
		return nil, fmt.Errorf("restore subagent %q: %w", agentID, err)
	}
	if !ok || cold.AgentID == "" {
		return nil, nil
	}

	status := cold.Status
	switch status {
	case StatusFailed, StatusKilled:
		// 保留真实终态：续跑成功后 runInstance 会覆盖成 completed。
	default:
		// 空值 = 早期记录或运行中被强杀；按列表接口的口径视为 completed。
		status = StatusCompleted
	}

	inst := &SubagentInstance{
		ID:              agentID,
		Type:            cold.SubagentType,
		Description:     cold.Description,
		Status:          status,
		History:         cold.History,
		CreatedAt:       time.Now(),
		ParentCallID:    cold.ParentCallID,
		ParentSessionID: cold.ParentSessionID,
		WorkspacePath:   cold.WorkspacePath,
		ProjectRoot:     cold.ProjectRoot,
		doneChan:        make(chan struct{}),
	}
	close(inst.doneChan) // 已结算：Done() 立即可读

	m.mu.Lock()
	if existing, found := m.instances[agentID]; found {
		m.mu.Unlock()
		return existing, nil
	}
	m.instances[agentID] = inst
	m.mu.Unlock()

	// 续跑的事件写回同一条子会话。轮次序号下界取历史长度：
	// 冷恢复拿不到原来的轮次数，但任何 ≥ 历史长度的值都不会与旧 TurnID 重合。
	_, factory := m.recorderSnapshot()
	m.registerTurnSink(agentID, cold.SessionID, len(cold.History), factory)
	return inst, nil
}

// Get 获取子智能体实例
func (m *Manager) Get(agentID string) (*SubagentInstance, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inst, ok := m.instances[agentID]
	return inst, ok
}

// List 列出所有子智能体实例
func (m *Manager) List() []*SubagentInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := make([]*SubagentInstance, 0, len(m.instances))
	for _, inst := range m.instances {
		list = append(list, inst)
	}
	return list
}

// LiveInstance 是实例表对外暴露的只读快照（服务层列表用）。
//
// 不直接返回 *SubagentInstance：调用方拿到指针会绕过 mu 读字段（data race），
// 而且服务层只需要的「有哪些、什么状态、归属哪个父会话」，不需要 History。
type LiveInstance struct {
	AgentID          string
	SubagentType     string
	Title            string
	Status           string
	Summary          string
	StartedAt        string
	ParentSessionID  string
	ParentToolCallID string
	// SessionID 是记录器分配的子会话 ID（空表示尚未落盘）。
	SessionID string
}

// ListLiveInstances 返回实例表的只读快照（新的在前，与服务层列表口径一致）。
func (m *Manager) ListLiveInstances() []LiveInstance {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	instances := make([]*SubagentInstance, 0, len(m.instances))
	for _, inst := range m.instances {
		instances = append(instances, inst)
	}
	turnSinks := make(map[string]*subagentTurnSink, len(m.turnSinks))
	for k, v := range m.turnSinks {
		turnSinks[k] = v
	}
	m.mu.RUnlock()

	out := make([]LiveInstance, 0, len(instances))
	for _, inst := range instances {
		inst.mu.RLock()
		item := LiveInstance{
			AgentID:          inst.ID,
			SubagentType:     string(inst.Type),
			Title:            inst.Description,
			Status:           string(inst.Status),
			Summary:          firstLine(inst.FinalReport),
			StartedAt:        inst.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			ParentSessionID:  inst.ParentSessionID,
			ParentToolCallID: inst.ParentCallID,
		}
		if inst.Error != "" && item.Summary == "" {
			item.Summary = firstLine(inst.Error)
		}
		inst.mu.RUnlock()
		if sink := turnSinks[inst.ID]; sink != nil {
			item.SessionID = sink.sessionID
		}
		out = append(out, item)
	}
	return out
}

// lastAssistantText 取 transcript 里最后一段非空助手正文。
// 成功时它就是最终报告；失败/被停止时它是失败前的部分成果。
func lastAssistantText(history []types.ModelMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		msg := history[i]
		if msg.Role == types.RoleAssistant && strings.TrimSpace(msg.Content.Text) != "" {
			return msg.Content.Text
		}
	}
	return ""
}

// firstLine 取首行作为列表的第二行摘要。
func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	if len(text) > 120 {
		text = text[:120] + "…"
	}
	return text
}

// blockedChildTools 是子代理永远拿不到的工具。
//
// 这些工具都以**父会话**为作用域读写共享状态，子代理拿到它们不是「多一个能力」，
// 而是把父会话的状态改坏：
//   - Agent：递归派生，实例表无界增长；
//   - SendMessage / TaskOutput / TaskStop：实例表是进程级全局的，子代理能窥探甚至
//     停止与它无关的兄弟实例；
//   - EnterPlanMode / ExitPlanMode：子代理与父会话共享 SessionFromContext，
//     会改掉父会话的计划状态（原版 Tool Pool 同样强制剔除 plan 工具）；
//   - AskUserQuestion：以父会话身份弹窗并阻塞父轮；
//   - TodoRead / TodoWrite：子代理的执行 ctx 仍带父会话 ID（没有独立子会话
//     sessionID），拿到它们会覆盖父会话的待办。原版子 runtime 有独立 sessionId，
//     所以工具池允许；CoFellow 在补齐独立子会话身份前继续剔除。
//
// 黑名单优先于规格白名单：即使 md 里显式列出这些工具也不放行。
var blockedChildTools = map[string]bool{
	"Agent":           true,
	"SendMessage":     true,
	"TaskOutput":      true,
	"TaskStop":        true,
	"EnterPlanMode":   true,
	"ExitPlanMode":    true,
	"AskUserQuestion": true,
	"TodoRead":        true,
	"TodoWrite":       true,
	// 会话引用读取只属于绑定了会话工具的根会话；子代理读到别的会话历史
	// 既不明白引用语境，也会把无关正文灌进隔离上下文。
	"ReadSession": true,
}

// buildScopedRegistry 按规格构建子级工具集：
// 黑名单永远剔除 → disallowedTools 剔除 → 非空白名单只保留名单内工具。
func (m *Manager) buildScopedRegistry(spec SubagentSpec) *tools.Registry {
	return m.buildScopedRegistryFrom(spec, m.baseRegistry)
}

// buildScopedRegistryFrom 以指定注册表为父工具面构造子代理注册表。
// 父轮传入的是会话快照（含插件/MCP 工具），不能退回全局 Registry。
func (m *Manager) buildScopedRegistryFrom(spec SubagentSpec, base *tools.Registry) *tools.Registry {
	childReg := tools.NewRegistry()
	if base == nil {
		return childReg
	}

	allowed := spec.AllowedTools
	allowedMap := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		allowedMap[strings.ToLower(strings.TrimSpace(a))] = true
	}
	disallowedMap := make(map[string]bool, len(spec.DisallowedTools))
	for _, d := range spec.DisallowedTools {
		disallowedMap[strings.ToLower(strings.TrimSpace(d))] = true
	}
	// 全局黑名单必须叠在规格之上：规格白名单写着 WebSearch 也照样剔除，
	// 否则子代理会绕开服务端搜索直接打本地搜索 API（双份计费）。
	for name := range m.globalDisallowedSnapshot() {
		disallowedMap[name] = true
	}
	// 声明了 skills 的规格需要 Skill 工具来按需装载其余技能；
	// 白名单模式下不自动补上，`skills:` 就只在派生时生效、运行中不可用。
	if len(spec.Skills) > 0 && len(allowed) > 0 {
		allowedMap["skill"] = true
	}

	for _, meta := range base.List() {
		if blockedChildTools[meta.Name] {
			continue
		}
		name := strings.ToLower(meta.Name)
		if disallowedMap[name] {
			continue
		}
		if len(allowed) > 0 && !allowedMap[name] {
			continue
		}
		if t, ok := base.Get(meta.Name); ok {
			_ = childReg.Register(t)
		}
	}
	return childReg
}

// permissionModeForSpec 把规格里的 permissionMode 收敛为合法档位。
// 空串或未知值表示不覆盖，子代理完全继承父级档位。
func permissionModeForSpec(spec SubagentSpec) permission.Mode {
	raw := permission.Mode(strings.ToLower(strings.TrimSpace(spec.PermissionMode)))
	switch raw {
	case permission.ModeYolo, permission.ModeGuarded, permission.ModeBuild, permission.ModeEdit:
		return raw
	default:
		return ""
	}
}

// modeScopedChecker 在继承的父级 Checker 上叠加规格声明的档位。
//
// 权限层只做「收紧」：规格不能把父级的 guarded 放宽成 yolo，
// 只能让子代理比父会话更保守（原版子代理权限规则的同一约束）。
type modeScopedChecker struct {
	base permission.Checker
	mode permission.Mode
}

func (c modeScopedChecker) Check(ctx context.Context, req permission.Request) (permission.Decision, error) {
	mode := c.mode
	req.ModeOverride = &mode
	return c.base.Check(ctx, req)
}

func (c modeScopedChecker) Remember(req permission.Request, d permission.Decision) {
	c.base.Remember(req, d)
}

// generateAgentID 生成类似 agent_a1b2c3d4e5f67890 的唯一标识符
func generateAgentID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("agent_%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("agent_%s", hex.EncodeToString(b))
}
