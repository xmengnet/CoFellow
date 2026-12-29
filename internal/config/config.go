package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MCPServerConfig 外部 MCP 插件配置
type MCPServerConfig struct {
	Type            string            `json:"type,omitempty"`    // 传输类型："stdio"、"http"、"sse"（默认 "stdio"）
	URL             string            `json:"url,omitempty"`     // HTTP/SSE 端点 URL
	Command         string            `json:"command,omitempty"` // stdio 启动命令（如 npx, uvx 等）
	Args            []string          `json:"args,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`         // HTTP/SSE 请求头
	TimeoutMS       int               `json:"timeoutMs,omitempty"`       // 超时时间（毫秒），默认 30000
	ProtocolVersion string            `json:"protocolVersion,omitempty"` // 协议版本："auto" 或具体版本（如 "2024-11-05"）
	Scope           string            `json:"scope,omitempty"`           // 作用域："user"（本机·用户）或 "workspace"
	ProjectID       string            `json:"projectId,omitempty"`       // 绑定的项目 ID（当 Scope 为 "workspace" 时）
	ProjectName     string            `json:"projectName,omitempty"`     // 绑定的项目名称
	// ProjectPath 是绑定项目的绝对路径：运行时只认路径，不依赖 UI 的项目库。
	// 旧配置可能只有 ProjectID，重新保存设置时由 UI 补齐。
	ProjectPath string `json:"projectPath,omitempty"`
	// Isolation 是连接隔离级别，对齐原版 McpServerConfig.isolation：
	//   - "" / "session"：每个会话一条连接（默认，连接内状态不跨会话）；
	//   - "workspace"：同一项目/工作区的会话共享一条连接（仅无状态 server 使用）。
	Isolation string `json:"isolation,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
}

// ModelConfig 模型推理连接配置（由供应商 + 模型选择解析而来）
type ModelConfig struct {
	BaseURL   string `json:"baseUrl"`
	APIKey    string `json:"apiKey"`
	ModelName string `json:"modelName"`
	// ProviderID 是历史 reasoning 回放策略的能力判断依据（例如 MiMo）。
	// 空值仍可运行；OpenAI 兼容客户端会按 model id 兜底识别。
	ProviderID  string  `json:"providerId,omitempty"`
	Temperature float32 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"maxTokens,omitempty"`
	// Protocol 显式指定协议（ProtocolOpenAI / ProtocolResponses / ProtocolAnthropic），
	// 为空时由 model.EffectiveProtocol 按 URL 与模型名推断（历史 Claude 中转依赖这条）。
	Protocol string `json:"protocol,omitempty"`
	// ContextWindow / MaxOutputTokens / SupportsVision 来自模型目录元数据。
	ContextWindow   int  `json:"contextWindow,omitempty"`
	MaxOutputTokens int  `json:"maxOutputTokens,omitempty"`
	SupportsVision  bool `json:"supportsVision,omitempty"`
	// SupportsImageOutput 表示模型能在对话响应里直接产出图片。
	// 与 SupportsVision 独立：能看图的模型不一定能出图，反之亦然。
	SupportsImageOutput bool `json:"supportsImageOutput,omitempty"`
	// ImageGeneration 表示模型是纯图片生成模型，只能走独立图片端点。
	// 运行时据此构造 ImageClient，而不是 Chat/Responses 客户端。
	ImageGeneration bool     `json:"imageGeneration,omitempty"`
	SupportsTools   bool     `json:"supportsTools,omitempty"`
	ReasoningLevels []string `json:"reasoningLevels,omitempty"`
	ReasoningLevel  string   `json:"reasoningLevel,omitempty"`
	// ReasoningMode 是能力形态（none/toggle/levels/budget/always，空=未知），
	// 来自 ModelSpec.ReasoningMode。请求层据此决定 toggle 形态怎么下发。
	ReasoningMode string `json:"reasoningMode,omitempty"`
	// ReasoningMap 是档位的下发形态（空=按协议取默认），来自 ModelSpec.ReasoningMap。
	ReasoningMap string `json:"reasoningMap,omitempty"`
	// ReasoningReplay 是历史 reasoning 的回放范围：
	// none / current-turn / tool-round / all。空值按模型能力自动判定
	// （DeepSeek V4 / MiMo 默认 current-turn，其余 none）。
	// 高级配置可显式覆盖；正常用户不需要改。
	ReasoningReplay string `json:"reasoningReplay,omitempty"`

	// CustomHeaders / CustomBody / BuiltinTools 来自 ModelSpec 的同名字段，
	// 是用户对该模型的请求级覆盖。空值不影响任何既有行为。
	CustomHeaders []CustomHeader `json:"customHeaders,omitempty"`
	CustomBody    []CustomBody   `json:"customBody,omitempty"`
	BuiltinTools  []string       `json:"builtinTools,omitempty"`
	// BuiltinToolDialect 是服务端内置工具的命名方言（official/relay，空=按 BaseURL 自动）。
	// 请求层据此决定 tools[].type 用规范名还是渠道别名。
	BuiltinToolDialect string `json:"builtinToolDialect,omitempty"`
}

// BudgetConfig 上下文预算与截断配置
type BudgetConfig struct {
	MaxContextTokens    int `json:"maxContextTokens"`
	KeepRecentToolTurns int `json:"keepRecentToolTurns"`
	// AutoCompact 控制是否启用模型总结式自动压缩（默认 true）。
	// 关掉之后只剩本地裁剪：长会话会丢中段历史而不是折成摘要。
	AutoCompact *bool `json:"autoCompact,omitempty"`
	// Microcompact 是微压缩（清旧工具输出）的开关。
	//
	// 默认关闭：它有损且需要独立阈值判断，原版同样是 opt-in
	//（runtime/methods/microcompact.ts 只在 enabled === true 时生效）。
	Microcompact *bool `json:"microcompact,omitempty"`
	// MicrocompactKeepRecentGroups 是微压缩保留的最近工具批次组数（默认 5）。
	MicrocompactKeepRecentGroups int `json:"microcompactKeepRecentGroups,omitempty"`
	// MaxSteps 单轮的「步数提醒阈值」，不是硬上限。
	//
	// 超过阈值时只往本轮上下文注入一条模型可见提醒，轮次继续跑直到模型
	// 自己不再请求工具（对齐原版 ZCode：tool call 数量不设硬停止条件）。
	// 0 表示使用默认值（40）。字段名与 JSON key 保持不变，避免旧配置迁移。
	MaxSteps int `json:"maxSteps,omitempty"`
}

// PermissionRule 单条权限规则：工具名 + 可选匹配模式 + 动作。
// Pattern 语义由工具决定：bash 按命令前缀匹配，文件工具按路径 glob 匹配。
type PermissionRule struct {
	Tool    string `json:"tool"`
	Pattern string `json:"pattern,omitempty"`
	Action  string `json:"action"` // allow | ask | deny
}

// PermissionConfig 权限档位、计划模式开关与规则（持久化在 ~/.cofellow/config.json）。
//
// 档位（Mode）与计划模式（PlanEnabled）是两个独立事实：档位决定工具的允许/询问/拒绝，
// 计划模式只控制「只读闸门」。旧实现把 plan 当作档位之一，导致方案批准后闸门仍然生效
// （ApprovePlan 只改 plan.Controller 的状态，而 mode 仍是 plan），批准后无法写文件。
type PermissionConfig struct {
	Mode string `json:"mode,omitempty"` // yolo | guarded | build | edit
	// PlanEnabled 是用户对下一次任务的计划模式意图。nil 表示配置缺失（按默认值处理）；
	// 指针而非 bool，才能区分「显式关闭」与「从未配置过」。
	PlanEnabled     *bool            `json:"planEnabled,omitempty"`
	Allow           []PermissionRule `json:"allow,omitempty"`
	Ask             []PermissionRule `json:"ask,omitempty"`
	Deny            []PermissionRule `json:"deny,omitempty"`
	DisallowedTools []string         `json:"disallowedTools,omitempty"`
}

// 权限档位常量与默认值。字符串与 core/permission 保持一致，避免 config 依赖内核包。
const (
	PermissionModeYolo    = "yolo"
	PermissionModeGuarded = "guarded"
	PermissionModeBuild   = "build"
	PermissionModeEdit    = "edit"

	// LegacyPermissionModePlan 是历史配置里出现过的 plan 档位值。
	// 它不再属于合法档位：读盘时被迁移成 Mode=build + PlanEnabled=true，
	// 保证升级用户的首轮体验不变（仍只读、仍先出计划）。保留常量只为读取旧值。
	LegacyPermissionModePlan = "plan"

	// DefaultPermissionMode 是全新配置与非法值的回落档位。
	// 取 build（变更前确认）：既不会静默改文件，也不会像 yolo 那样少确认。
	DefaultPermissionMode = PermissionModeBuild
	// DefaultPlanEnabled 是计划模式开关的默认值。默认开启，
	// 与旧版默认「plan 档位」的首轮体验一致；但批准方案后 build 档位立即生效，
	// 写文件会走「变更前确认」而不是被只读闸门直接拒绝。
	DefaultPlanEnabled = true
)

// PlanModeEnabled 返回计划模式开关的生效值：显式配置优先，缺失时用默认值。
func (p *PermissionConfig) PlanModeEnabled() bool {
	if p.PlanEnabled == nil {
		return DefaultPlanEnabled
	}
	return *p.PlanEnabled
}

// Normalize 把空值/未知档位收敛到默认值，迁移历史 plan 档位，并丢弃动作非法的规则。
func (p *PermissionConfig) Normalize() {
	// 迁移：历史配置的 mode=plan 拆成「基础档位 + 计划开关」。
	// 只在 PlanEnabled 未被显式写过时迁移，避免覆盖用户后续的开关选择。
	if p.Mode == LegacyPermissionModePlan {
		p.Mode = DefaultPermissionMode
		if p.PlanEnabled == nil {
			enabled := true
			p.PlanEnabled = &enabled
		}
	}
	switch p.Mode {
	case PermissionModeYolo, PermissionModeGuarded, PermissionModeBuild, PermissionModeEdit:
	default:
		p.Mode = DefaultPermissionMode
	}
	p.Allow = normalizePermissionRules(p.Allow)
	p.Ask = normalizePermissionRules(p.Ask)
	p.Deny = normalizePermissionRules(p.Deny)
}

func normalizePermissionRules(rules []PermissionRule) []PermissionRule {
	out := rules[:0]
	for _, r := range rules {
		if r.Tool == "" {
			continue
		}
		switch r.Action {
		case "allow", "ask", "deny":
			out = append(out, r)
		}
	}
	return out
}

// 预算与步数默认值。集中在这里，运行时与配置迁移保持同一口径。
const (
	DefaultMaxContextTokens    = 64000
	DefaultKeepRecentToolTurns = 3
	DefaultMaxSteps            = 40
)

// 外观主题模式
const (
	ThemeModeSystem = "system" // 跟随系统（默认）
	ThemeModeLight  = "light"
	ThemeModeDark   = "dark"
)

// 界面主题预设：lobe 是内置默认（不读写任何主题文件），其余是主题 id
// （内置 Catppuccin flavor 或 ~/.cofellow/themes/<id>.json）。
const (
	ThemeLobe = "lobe"
)

// themeIDPattern 限定主题 id 的字符集，与 pkg/themepalette 的 id 规则一致。
var themeIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// 代码高亮主题预设
const (
	CodeThemeLobe        = "lobe"         // Lobe 默认（跟随设计令牌）
	CodeThemeGitHubLight = "github-light" // GitHub Light
	CodeThemeGitHubDark  = "github-dark"  // GitHub Dark
)

// AppearanceConfig 外观设置（持久化在 ~/.cofellow/config.json，随配置一起原子写入）。
// 只存"用户偏好"，不存任何渲染结果；加载时统一 Normalize，避免手改配置写出越界值。
type AppearanceConfig struct {
	ThemeMode string `json:"themeMode,omitempty"`
	// UIScale 是整窗内容缩放（百分比，100 = 原始大小）。
	// 用 MyGo 的 Context.SetZoom 实现：文字、图标、间距、布局一起缩放，等效浏览器缩放。
	UIScale        int    `json:"uiScale,omitempty"`
	ChatFontSize   int    `json:"chatFontSize,omitempty"` // 会话正文字号 (px)
	CodeFontSize   int    `json:"codeFontSize,omitempty"` // 代码字号 (px)
	CodeThemeLight string `json:"codeThemeLight,omitempty"`
	CodeThemeDark  string `json:"codeThemeDark,omitempty"`
	// ThemeLight / ThemeDark 是「浅色主题 / 深色主题」各自选中的界面主题 id，
	// 与代码主题一一对应：跟随系统时按当前明暗取对应的那一份。
	ThemeLight string `json:"themeLight,omitempty"`
	ThemeDark  string `json:"themeDark,omitempty"`
}

// DefaultAppearance 默认外观：跟随系统、14px 正文、12px 代码、Lobe 代码色。
func DefaultAppearance() AppearanceConfig {
	return AppearanceConfig{
		ThemeMode:      ThemeModeSystem,
		UIScale:        100,
		ChatFontSize:   14,
		CodeFontSize:   12,
		CodeThemeLight: CodeThemeLobe,
		CodeThemeDark:  CodeThemeLobe,
		ThemeLight:     ThemeLobe,
		ThemeDark:      ThemeLobe,
	}
}

// Normalize 把空值/越界值收敛到可用范围（配置文件可能被手改或来自旧版本）。
func (a *AppearanceConfig) Normalize() {
	switch a.ThemeMode {
	case ThemeModeSystem, ThemeModeLight, ThemeModeDark:
	default:
		a.ThemeMode = ThemeModeSystem
	}
	a.UIScale = clampInt(a.UIScale, 80, 150, 100)
	a.ChatFontSize = clampInt(a.ChatFontSize, 11, 22, 14)
	a.CodeFontSize = clampInt(a.CodeFontSize, 10, 20, 12)
	a.CodeThemeLight = normalizeCodeTheme(a.CodeThemeLight, CodeThemeLobe)
	a.CodeThemeDark = normalizeCodeTheme(a.CodeThemeDark, CodeThemeLobe)
	a.ThemeLight = normalizeThemeID(a.ThemeLight)
	a.ThemeDark = normalizeThemeID(a.ThemeDark)
}

// normalizeThemeID 只做格式校验：主题文件是否存在属于表现层的事，
// 配置层（内核）不依赖主题加载器。未知 id 在界面上回落到 lobe。
func normalizeThemeID(v string) string {
	v = strings.TrimSpace(v)
	if themeIDPattern.MatchString(v) {
		return v
	}
	return ThemeLobe
}

func normalizeCodeTheme(v, fallback string) string {
	switch v {
	case CodeThemeLobe, CodeThemeGitHubLight, CodeThemeGitHubDark:
		return v
	default:
		return fallback
	}
}

func clampInt(v, lo, hi, fallback int) int {
	if v == 0 {
		return fallback
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// MemoryConfig 记忆偏好（持久化在 ~/.cofellow/config.json）。
//
// Enabled 用指针而不是 bool：旧配置没有 memory 字段时必须回落到「开启」，
// 只有用户显式写入 false 才表示关闭。bool 的零值会把缺失字段误判为关闭。
type MemoryConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
	// SemanticRecall 控制是否在每轮开始前自动做语义召回（selector + 正文注入）。
	//
	// 默认关闭，与原版 ZCode 的默认分支一致：只把 MEMORY.md 索引注入提示词，
	// 让模型按需用 Read/Grep 自己查。自动召回会把边际相关的旧记忆硬塞进
	// system prompt，既增加一次模型调用，也会让提示词前缀缓存失效。
	SemanticRecall *bool `json:"semanticRecall,omitempty"`
}

// Normalize 把缺失的开关收敛到默认值（开启），保证 Load/Save 口径一致。
func (m *MemoryConfig) Normalize() {
	if m.Enabled == nil {
		enabled := true
		m.Enabled = &enabled
	}
}

// IsEnabled 返回记忆开关状态；缺失字段按开启处理。
func (m MemoryConfig) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
}

// IsSemanticRecallEnabled 返回自动语义召回开关；缺失字段按关闭处理。
//
// 缺失按关闭而不是开启：这是行为变更，旧配置（没有该字段）升级后
// 不能继续每轮自动召回，否则「对齐原版默认」的修复对老用户无效。
func (m MemoryConfig) IsSemanticRecallEnabled() bool {
	return m.SemanticRecall != nil && *m.SemanticRecall
}

// NotificationConfig 桌面通知偏好（持久化在 ~/.cofellow/config.json）。
//
// 全部用指针：旧配置没有 notifications 段时必须回落到「开启」。
// bool 零值会把缺失字段误判为关闭，用户升级后功能会静默消失。
//
// 分层（对齐原版 ZCode 的两个开关）：
//   - Enabled 是总开关，关掉后任何通知都不弹；
//   - Sound 只控制提示音（映射成系统通知的 silent 标记），不影响是否展示；
//   - OnAsk 控制「需要你确认 / 回复 / 批准」这类阻塞通知。
//     它与 Enabled 是「与」关系：总开关关掉时它无能为力。
//   - OnAutomation 控制定时任务 / 闲时任务的终态通知。它是独立关注度：
//     有人要任务完成提醒，但不希望每次无人值守跑批都弹一次。
type NotificationConfig struct {
	Enabled      *bool `json:"enabled,omitempty"`
	Sound        *bool `json:"sound,omitempty"`
	OnAsk        *bool `json:"onAsk,omitempty"`
	OnAutomation *bool `json:"onAutomation,omitempty"`
}

// Normalize 把缺失的开关收敛成显式默认值（开启），保证 Load/Save 口径一致。
func (n *NotificationConfig) Normalize() {
	if n.Enabled == nil {
		n.Enabled = boolPtr(true)
	}
	if n.Sound == nil {
		n.Sound = boolPtr(true)
	}
	if n.OnAsk == nil {
		n.OnAsk = boolPtr(true)
	}
	if n.OnAutomation == nil {
		n.OnAutomation = boolPtr(true)
	}
}

// IsEnabled 返回通知总开关；缺失字段按开启处理。
func (n NotificationConfig) IsEnabled() bool { return n.Enabled == nil || *n.Enabled }

// IsSoundEnabled 返回提示音开关；缺失字段按开启处理。
func (n NotificationConfig) IsSoundEnabled() bool { return n.Sound == nil || *n.Sound }

// IsAskEnabled 返回「需要你确认」类通知开关；缺失字段按开启处理。
func (n NotificationConfig) IsAskEnabled() bool {
	if !n.IsEnabled() {
		return false
	}
	return n.OnAsk == nil || *n.OnAsk
}

// IsAutomationEnabled 返回定时/闲时任务终态通知开关；缺失字段按开启处理。
func (n NotificationConfig) IsAutomationEnabled() bool {
	if !n.IsEnabled() {
		return false
	}
	return n.OnAutomation == nil || *n.OnAutomation
}

// PluginRuntimeConfig 插件 MCP 子进程的运行策略。
//
// 三个字段都用指针：旧配置没有 plugins 段时必须回落到「懒启动 + auto 运行时 + 5 分钟回收」，
// 零值会把缺失字段误判为「启动期全量拉起 + wrapper 运行时」。
type PluginRuntimeConfig struct {
	// LazyStart 为真表示只在首次调用工具时才启动插件 MCP 子进程。
	LazyStart *bool `json:"lazyStart,omitempty"`
	// IdleGraceMinutes 是引用计数归零后子进程继续存活的分钟数；<=0 用默认值。
	IdleGraceMinutes *int `json:"idleGraceMinutes,omitempty"`
	// Runtime 决定用系统 Node 直跑 / Electron-as-node / 原 wrapper。
	Runtime string `json:"runtime,omitempty"`
}

// DefaultPluginIdleGraceMinutes 与 plugin.DefaultIdleGrace 保持一致（5 分钟）。
const DefaultPluginIdleGraceMinutes = 5

// MCPLazyStart 返回懒启动开关；缺失按开启处理。
func (p PluginRuntimeConfig) MCPLazyStart() bool {
	return p.LazyStart == nil || *p.LazyStart
}

// MCPIdleGrace 返回空闲回收时长；缺失或非正数用默认值。
func (p PluginRuntimeConfig) MCPIdleGrace() time.Duration {
	minutes := DefaultPluginIdleGraceMinutes
	if p.IdleGraceMinutes != nil && *p.IdleGraceMinutes > 0 {
		minutes = *p.IdleGraceMinutes
	}
	return time.Duration(minutes) * time.Minute
}

// MCPRuntime 返回运行时策略；缺失回落 "auto"。
func (p PluginRuntimeConfig) MCPRuntime() string {
	if strings.TrimSpace(p.Runtime) == "" {
		return "auto"
	}
	return p.Runtime
}

// Normalize 把缺失的开关收敛到默认值，保证 Load/Save 口径一致。
func (p *PluginRuntimeConfig) Normalize() {
	if p.LazyStart == nil {
		enabled := true
		p.LazyStart = &enabled
	}
	if p.IdleGraceMinutes == nil || *p.IdleGraceMinutes <= 0 {
		minutes := DefaultPluginIdleGraceMinutes
		p.IdleGraceMinutes = &minutes
	}
	if strings.TrimSpace(p.Runtime) == "" {
		p.Runtime = "auto"
	}
}

// WebSearchProviderConfig 单个直连搜索服务配置。
//
// 与 LobeHub 的 SEARCH_PROVIDERS 对齐：按切片顺序尝试；只有 Enabled 且
// 配置了 API Key / 实例地址的来源才会实际参与请求。
type WebSearchProviderConfig struct {
	ID       string `json:"id"`                 // deepseek / tavily / brave / exa / bocha / google / searxng / search1api / jina / firecrawl / kagi / anspire
	Enabled  bool   `json:"enabled"`            // 是否加入自动回退链
	APIKey   string `json:"apiKey,omitempty"`   // 服务 API Key（SearXNG 不需要）
	Endpoint string `json:"endpoint,omitempty"` // 自定义接口地址 / SearXNG 实例地址
	EngineID string `json:"engineId,omitempty"` // Google Programmable Search Engine ID
}

// IsConfigured 判断来源是否具备最小可用凭证（配置字段优先，环境变量兜底）。
//
// 凭证只表示可以发起请求；是否进入回退链还取决于 Enabled，便于保留
// 已填写的 Key 时临时跳过某个来源。
func (p WebSearchProviderConfig) IsConfigured() bool {
	env := func(key string) string { return strings.TrimSpace(os.Getenv(key)) }
	switch p.ID {
	case WebSearchProviderDeepSeek:
		return strings.TrimSpace(p.APIKey) != "" || env("DEEPSEEK_API_KEY") != ""
	case WebSearchProviderTavily:
		return strings.TrimSpace(p.APIKey) != "" || env("TAVILY_API_KEY") != ""
	case WebSearchProviderBrave:
		return strings.TrimSpace(p.APIKey) != "" || env("BRAVE_API_KEY") != ""
	case WebSearchProviderExa:
		return strings.TrimSpace(p.APIKey) != "" || env("EXA_API_KEY") != ""
	case WebSearchProviderBocha:
		return strings.TrimSpace(p.APIKey) != "" || env("BOCHA_API_KEY") != ""
	case WebSearchProviderGoogle:
		key := strings.TrimSpace(p.APIKey)
		if key == "" {
			key = env("GOOGLE_PSE_API_KEY")
		}
		engine := strings.TrimSpace(p.EngineID)
		if engine == "" {
			engine = env("GOOGLE_PSE_ENGINE_ID")
		}
		return key != "" && engine != ""
	case WebSearchProviderSearXNG:
		return strings.TrimSpace(p.Endpoint) != "" || env("SEARXNG_URL") != ""
	case WebSearchProviderSearch1API:
		return strings.TrimSpace(p.APIKey) != "" ||
			env("SEARCH1API_SEARCH_API_KEY") != "" ||
			env("SEARCH1API_API_KEY") != ""
	case WebSearchProviderJina:
		return strings.TrimSpace(p.APIKey) != "" ||
			env("JINA_READER_API_KEY") != "" ||
			env("JINA_API_KEY") != ""
	case WebSearchProviderFirecrawl:
		return strings.TrimSpace(p.APIKey) != "" || env("FIRECRAWL_API_KEY") != ""
	case WebSearchProviderKagi:
		return strings.TrimSpace(p.APIKey) != "" || env("KAGI_API_KEY") != ""
	case WebSearchProviderAnspire:
		return strings.TrimSpace(p.APIKey) != "" || env("ANSPIRE_API_KEY") != ""
	default:
		return false
	}
}

// 搜索来源与各来源的稳定 ID。
const (
	WebSearchSourceAuto     = "auto"
	WebSearchSourceBuiltin  = "builtin"
	WebSearchSourceProvider = "provider"
	WebSearchSourceMCP      = "mcp"

	WebSearchProviderDeepSeek = "deepseek"
	WebSearchProviderTavily   = "tavily"
	WebSearchProviderBrave    = "brave"
	WebSearchProviderExa      = "exa"
	WebSearchProviderBocha    = "bocha"
	WebSearchProviderGoogle   = "google"
	WebSearchProviderSearXNG  = "searxng"
	// 以下来源与 LobeHub SearchService 的 SearchImplType 对齐。
	WebSearchProviderSearch1API = "search1api"
	WebSearchProviderJina       = "jina"
	WebSearchProviderFirecrawl  = "firecrawl"
	WebSearchProviderKagi       = "kagi"
	WebSearchProviderAnspire    = "anspire"
)

// webSearchProviderOrder 是新建配置的默认回退顺序。
// 与 LobeHub 一致：顺序即优先级，任一来源报错或零结果时继续尝试下一个。
//
// DeepSeek 排在最前：它复用 DeepSeek 账号的 Key，一次填写即可用，且对中文
// 检索质量最好；其余来源沿用 LobeHub SearchService 的顺序。
var webSearchProviderOrder = []string{
	WebSearchProviderDeepSeek,
	WebSearchProviderTavily,
	WebSearchProviderBrave,
	WebSearchProviderExa,
	WebSearchProviderBocha,
	WebSearchProviderGoogle,
	WebSearchProviderSearXNG,
	WebSearchProviderSearch1API,
	WebSearchProviderJina,
	WebSearchProviderFirecrawl,
	WebSearchProviderKagi,
	WebSearchProviderAnspire,
}

// DefaultWebSearchProviders 返回全部内置搜索来源（默认关闭）。
//
// 联网检索是可选能力：首次使用时由用户显式开启来源，避免安装后无声地向
// 第三方搜索服务发起请求。
func DefaultWebSearchProviders() []WebSearchProviderConfig {
	providers := make([]WebSearchProviderConfig, 0, len(webSearchProviderOrder))
	for _, id := range webSearchProviderOrder {
		providers = append(providers, WebSearchProviderConfig{ID: id})
	}
	return providers
}

// WebSearchConfig 网页检索能力与来源配置
type WebSearchConfig struct {
	Enabled        bool                      `json:"enabled"`                  // 是否启用 WebSearch 工具
	Source         string                    `json:"source"`                   // auto（原生→直连→MCP）| builtin | provider | mcp
	MCPToolName    string                    `json:"mcpToolName,omitempty"`    // 指定使用的 MCP 工具名（如 mcp__open_websearch）
	APIKey         string                    `json:"apiKey,omitempty"`         // 独立搜索 API Key（留空则复用模型供应商 Key）
	Endpoint       string                    `json:"endpoint,omitempty"`       // 搜索端点 API URL（留空则自动根据模型推断或默认）
	MaxResults     int                       `json:"maxResults,omitempty"`     // 返回结果上限（默认 5）
	TimeRange      string                    `json:"timeRange,omitempty"`      // anytime | day | week | month | year
	AllowedDomains []string                  `json:"allowedDomains,omitempty"` // 限定只返回指定域名（可选）
	BlockedDomains []string                  `json:"blockedDomains,omitempty"` // 排除指定域名（可选）
	Providers      []WebSearchProviderConfig `json:"providers,omitempty"`      // 直连搜索服务链（按顺序回退）
	// TavilySearchDepth / TavilyExtractDepth 是 Tavily 的搜索与正文提取深度。
	// GUI 只使用配置字段；空值或非法值一律回落到 basic，不读取环境变量。
	TavilySearchDepth  string `json:"tavilySearchDepth,omitempty"`
	TavilyExtractDepth string `json:"tavilyExtractDepth,omitempty"`
	// DefaultsRevision 记录默认值迁移版本。旧配置没有该字段，Normalize 会把
	// 「没有 providers 段」或「过渡版本全开且无任何凭证」的默认形态一次性
	// 收敛为全关；用户主动改过开关、填过凭证或加过域名规则的配置不受影响。
	DefaultsRevision *int `json:"defaultsRevision,omitempty"`
	// providersKeyMissing 只在 LoadConfig 中根据原始 JSON 设置：配置文件的
	// webSearch 段没有 providers 键。DefaultConfig 会预填来源切片，单看长度
	// 无法区分“旧版没有来源链”和“用户把来源全部关闭”。
	providersKeyMissing bool
}

// DefaultWebSearchConfig 默认联网搜索配置（总开关与全部来源均关闭）。
func DefaultWebSearchConfig() WebSearchConfig {
	return WebSearchConfig{
		Enabled:    false,
		Source:     WebSearchSourceAuto,
		MaxResults: 5,
		TimeRange:  "anytime",
		Providers:  DefaultWebSearchProviders(),
	}
}

const (
	WebSearchDepthBasic    = "basic"
	WebSearchDepthAdvanced = "advanced"
)

// NormalizeSearchDepth 收敛 Tavily 深度值。
// GUI 没有「跟随环境变量」语义：空值或未知值都回落到 basic，
// 避免设置页显示一个实际由宿主机环境决定、用户无法复现的档位。
func NormalizeSearchDepth(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case WebSearchDepthAdvanced:
		return WebSearchDepthAdvanced
	default:
		return WebSearchDepthBasic
	}
}

// WebFetchProviderConfig 是 web_fetch 可用的第三方抓取来源。
//
// 凭证不在这里重复保存：API Key 与 Endpoint 统一复用 WebSearch 中同 ID
// 的来源行（deepseek / tavily），避免同一个 Key 在两处维护、两处泄漏。
type WebFetchProviderConfig struct {
	ID      string `json:"id"`      // deepseek / tavily
	Enabled bool   `json:"enabled"` // 是否加入抓取回退链
}

// WebFetchConfig 是 web_fetch 的抓取来源配置。
//
// Source:
//   - auto：直连抓取优先，失败后按 Providers 顺序回退到第三方；
//   - direct：只直连，不向第三方发送 URL；
//   - provider：跳过直连，直接使用第三方来源（适合被反爬拦截的站点）。
type WebFetchConfig struct {
	Source    string                   `json:"source,omitempty"`
	Providers []WebFetchProviderConfig `json:"providers,omitempty"`
}

const (
	WebFetchSourceAuto     = "auto"
	WebFetchSourceDirect   = "direct"
	WebFetchSourceProvider = "provider"

	WebFetchProviderDeepSeek = "deepseek"
	WebFetchProviderTavily   = "tavily"
)

// webFetchProviderOrder 是网页抓取来源的默认展示与回退顺序。
// DeepSeek 的官方 Fetch API 返回 Markdown，Tavily 使用 Extract；
// 两者都复用联网搜索里同 ID 来源的凭证。
var webFetchProviderOrder = []string{
	WebFetchProviderDeepSeek,
	WebFetchProviderTavily,
}

// DefaultWebFetchConfig 默认直连优先，并保留既有的 Tavily Extract 兜底：
// 旧版本只要填了 TAVILY_API_KEY，直连失败后就会调用 Tavily；新配置默认
// 继续启用 Tavily 以保持行为一致，DeepSeek 是新能力，默认关闭。
func DefaultWebFetchConfig() WebFetchConfig {
	providers := make([]WebFetchProviderConfig, 0, len(webFetchProviderOrder))
	for _, id := range webFetchProviderOrder {
		providers = append(providers, WebFetchProviderConfig{
			ID:      id,
			Enabled: id == WebFetchProviderTavily,
		})
	}
	return WebFetchConfig{
		Source:    WebFetchSourceAuto,
		Providers: providers,
	}
}

// Normalize 收敛抓取来源模式与来源链。
//
// 缺失的来源补在末尾且默认关闭：旧配置没有 webFetch 段时会先继承
// DefaultWebFetchConfig（Tavily 开启），显式写了 providers 的用户则保留
// 自己的选择，不会因为补项被动打开新的第三方出口。
func (w *WebFetchConfig) Normalize() {
	// 零值代表“旧配置/宿主还没初始化”，不能解释成“两个来源都关”。
	// 设置页里用户显式关闭时，Providers 仍然有两条记录，不会命中这里。
	if strings.TrimSpace(w.Source) == "" && len(w.Providers) == 0 {
		*w = DefaultWebFetchConfig()
		return
	}

	switch w.Source {
	case WebFetchSourceAuto, WebFetchSourceDirect, WebFetchSourceProvider:
	default:
		w.Source = WebFetchSourceAuto
	}

	known := make(map[string]bool, len(webFetchProviderOrder))
	for _, id := range webFetchProviderOrder {
		known[id] = true
	}
	seen := make(map[string]bool, len(w.Providers))
	normalized := make([]WebFetchProviderConfig, 0, len(webFetchProviderOrder))
	for _, provider := range w.Providers {
		provider.ID = strings.ToLower(strings.TrimSpace(provider.ID))
		if provider.ID == "" || !known[provider.ID] || seen[provider.ID] {
			continue
		}
		seen[provider.ID] = true
		normalized = append(normalized, provider)
	}
	for _, id := range webFetchProviderOrder {
		if !seen[id] {
			normalized = append(normalized, WebFetchProviderConfig{ID: id})
		}
	}
	w.Providers = normalized
}

// Normalize 把 WebSearch 配置收敛到合法有效值
func (w *WebSearchConfig) Normalize() {
	if w.MaxResults <= 0 {
		w.MaxResults = 5
	} else if w.MaxResults > 10 {
		w.MaxResults = 10
	}
	switch w.Source {
	case WebSearchSourceAuto, WebSearchSourceBuiltin, WebSearchSourceProvider, WebSearchSourceMCP:
	default:
		w.Source = WebSearchSourceAuto
	}
	switch w.TimeRange {
	case "anytime", "day", "week", "month", "year":
	default:
		w.TimeRange = "anytime"
	}
	w.TavilySearchDepth = NormalizeSearchDepth(w.TavilySearchDepth)
	w.TavilyExtractDepth = NormalizeSearchDepth(w.TavilyExtractDepth)

	hadProviders := len(w.Providers) > 0 && !w.providersKeyMissing

	// 旧配置没有 providers 段时补齐默认来源；已有配置保留用户顺序与字段，
	// 只丢弃未知 ID，并把缺失的内置来源补在末尾，避免升级后少看到服务选项。
	known := make(map[string]bool, len(webSearchProviderOrder))
	for _, id := range webSearchProviderOrder {
		known[id] = true
	}
	seen := make(map[string]bool, len(w.Providers))
	normalized := make([]WebSearchProviderConfig, 0, len(webSearchProviderOrder))
	for _, provider := range w.Providers {
		provider.ID = strings.ToLower(strings.TrimSpace(provider.ID))
		if provider.ID == "" || !known[provider.ID] || seen[provider.ID] {
			continue
		}
		seen[provider.ID] = true
		normalized = append(normalized, provider)
	}
	for _, id := range webSearchProviderOrder {
		if !seen[id] {
			// 升级补齐的来源默认关闭；用户显式保存过的条目保持原状。
			normalized = append(normalized, WebSearchProviderConfig{ID: id})
		}
	}
	w.Providers = normalized

	if w.DefaultsRevision == nil {
		if w.matchesLegacyAllEnabledDefaults(hadProviders) {
			w.Enabled = false
			for i := range w.Providers {
				w.Providers[i].Enabled = false
			}
		}
		revision := 1
		w.DefaultsRevision = &revision
	}
}

// matchesLegacyAllEnabledDefaults 判断配置是否仍是旧版本写入的默认形态。
// hadProviders=false 对应最早版本：没有 providers 段，总开关默认为开；
// hadProviders=true 对应过渡版本：全部来源开启但没有凭证。
// 两者都要求没有任何凭证/端点/MCP 兜底/域名过滤，且搜索模式与参数未改过，
// 只有这种“从未配置”的状态才做一次性关闭迁移。
func (w WebSearchConfig) matchesLegacyAllEnabledDefaults(hadProviders bool) bool {
	if !w.Enabled || w.Source != WebSearchSourceAuto || strings.TrimSpace(w.MCPToolName) != "" {
		return false
	}
	if strings.TrimSpace(w.APIKey) != "" || strings.TrimSpace(w.Endpoint) != "" {
		return false
	}
	if w.MaxResults != 5 || w.TimeRange != "anytime" {
		return false
	}
	if len(w.AllowedDomains) > 0 || len(w.BlockedDomains) > 0 {
		return false
	}
	if !hadProviders {
		// 最早版本没有来源链；补齐后的来源必须全部为默认关闭。
		for _, provider := range w.Providers {
			if provider.Enabled || provider.IsConfigured() {
				return false
			}
		}
		return true
	}
	if len(w.Providers) != len(webSearchProviderOrder) {
		return false
	}
	for _, provider := range w.Providers {
		if !provider.Enabled || provider.IsConfigured() {
			return false
		}
	}
	return true
}

// 关闭主窗口行为取值。
const (
	// CloseActionUnset 表示用户还没选过：首次关闭时宿主必须询问一次。
	CloseActionUnset = ""
	// CloseActionMinimize 隐藏窗口到托盘，任务继续在后台跑。
	CloseActionMinimize = "minimize"
	// CloseActionQuit 真正退出应用（保存草稿、停调度器）。
	CloseActionQuit = "quit"
)

// 运行中发送方式取值（对应设置页「运行中发送方式」的分段控件）。
const (
	// SendModeQueue：任务运行时发送的消息排进队列，本轮结束后依次发送。
	SendModeQueue = "queue"
	// SendModeSteer：任务运行时发送的消息插进正在跑的这一轮，立即生效。
	SendModeSteer = "steer"
)

// 工具加载策略取值（对应设置页「常规 → 工具加载」分段控件）。
const (
	// ToolLoadingDefer：MCP/插件工具默认只公告名称，模型用 ToolSearch 取回 schema。
	ToolLoadingDefer = "defer"
	// ToolLoadingFull：每轮把注册表里的全部工具 schema 发给模型（旧行为）。
	ToolLoadingFull = "full"
)

// BehaviorConfig 应用行为偏好（持久化在 ~/.cofellow/config.json）。
//
// CloseAction 用字符串而不是 bool：三个状态（未设置 / 最小化 / 退出）缺一不可。
// 用 bool 无法表达「用户还没选过」——那会让首次关闭直接静默取一个默认行为，
// 而图一的交互语义是「未设置时首次会询问」。
//
// 其余开关全部用指针：旧配置没有这些字段时必须回落到原有行为——
// 保持唤醒默认关闭（不改动系统电源策略）、Ctrl+Enter 发送默认关闭
// （Enter 仍是发送）、运行中发送默认排队。bool 零值会把缺失误判为关闭，
// 与「新增字段默认开启」相反方向也要同样谨慎，所以统一用指针表达三态。
type BehaviorConfig struct {
	CloseAction string `json:"closeAction,omitempty"`
	// KeepAwake 保持电脑唤醒：开启后本机不进入休眠，后台 Agent 与定时任务
	// 可持续运行（仍可关闭显示器 / 锁屏）。
	KeepAwake *bool `json:"keepAwake,omitempty"`
	// CtrlEnterSend 控制发送键：true 时 Ctrl/Cmd+Enter 发送、Enter 换行；
	// false（默认）时 Enter 发送、Shift+Enter 换行。
	CtrlEnterSend *bool `json:"ctrlEnterSend,omitempty"`
	// SendMode 是任务运行中发送消息的方式（queue 排队 / steer 插话）。
	SendModeValue string `json:"sendMode,omitempty"`
	// ToolLoading 决定每轮请求把多少工具 schema 发给模型：
	// "defer"（默认）只发常驻内置工具，MCP/插件工具仅公告名称，
	// 模型用 ToolSearch 取回 schema 后才下发；"full" 恢复全量下发。
	//
	// 为什么默认按需：开几个官方插件就能让工具面涨到 80+，每轮 schema
	// 都要付一遍 token，且这些工具在一个会话里通常只用一两个。
	ToolLoading string `json:"toolLoading,omitempty"`
	// ShowEditorSessions 决定桌面侧栏是否显示编辑器（ACP）创建的会话。
	//
	// 默认 false：编辑器每开一个线程就建一条会话，混进任务列表会变成噪音。
	// 打开后可以跨端继续同一个对话。
	ShowEditorSessions *bool `json:"showEditorSessions,omitempty"`
	// ReplyLanguage 是 Agent 回复语言（自由文本，例如「简体中文」「English」）。
	// 留空表示跟随对话语言。它不进 system prompt，而是在值变化时以一条
	// 尾部公告下发，避免破坏前缀缓存（对齐原版 ZCode 的 language 附件）。
	ReplyLanguage string `json:"replyLanguage,omitempty"`
	// AskAutoContinue 控制澄清提问是否在 5 分钟未作答后自动继续。
	// 缺失时默认开启（与其它「新增字段默认开启」的开关同一口径）。
	AskAutoContinue *bool `json:"askAutoContinue,omitempty"`
	// AgentAlwaysBackground 控制子智能体是否总在后台运行。
	// 缺失时默认开启：模型无法选择前台阻塞，Agent 调用立即返回，
	// 完成后以 task-notification 在之后的回合送回结果。
	AgentAlwaysBackground *bool `json:"agentAlwaysBackground,omitempty"`
}

// TerminalConfig 是「集成终端」的本地偏好。
type TerminalConfig struct {
	// Shell 是用户选定的终端 shell，取 pkg/shell.Option.ID：
	// "auto"（或空）表示自动选择；Windows 上是 "git-bash" / "pwsh" /
	// "powershell" / "cmd"；其它平台是 shell 名（"zsh" / "bash" …）。
	//
	// 存 ID 而不是绝对路径：路径会随升级/换盘变化（Git 换盘、Homebrew
	// 换前缀），存路径会让一个有效选择在升级后变成失效选择。
	// 手改成绝对路径也认（见 shell.ResolvePreference），兼容旧写法。
	Shell string `json:"shell,omitempty"`
}

// Normalize 收敛到合法取值。
//
// 只做最小校验（长度与字符集）：某个 ID 在本机是否可用取决于 PATH 与
// 安装情况，那是 pkg/shell 在解析时的判断；这里若按当前机器过滤，
// 配置会被「换一台机器就丢选择」的行为污染。
// 解析时不可用则静默回落到自动选择（同样在 pkg/shell 里）。
func (t *TerminalConfig) Normalize() {
	t.Shell = strings.TrimSpace(t.Shell)
	if len(t.Shell) > 260 {
		t.Shell = t.Shell[:260]
	}
	if t.Shell == "auto" {
		t.Shell = ""
	}
}

// ShellValue 返回已规范化的终端 shell 偏好；空串表示自动选择。
func (t TerminalConfig) ShellValue() string {
	t.Normalize()
	return t.Shell
}

// BrowserConfig 是 browser 工具的本地偏好。
type BrowserConfig struct {
	// Executable 是用户手动指定的 Chrome/Chromium 路径。
	//
	// 为空时按 Chrome → Chromium → Edge → Brave 探测；设置后优先使用它，
	// 但环境变量 COFELLOW_BROWSER_EXECUTABLE 仍然覆盖这里（方便临时排障）。
	Executable string `json:"executable,omitempty"`
	// ShowWindow 决定 browser 工具是否弹出可见浏览器窗口。
	//
	// 缺失字段按 false 处理：默认 headless（无窗口、不抢焦点），
	// 这是 2026-12-07 对齐后的默认行为——工具的目标是读页面，
	// 不是让用户看浏览器；需要看时在「设置 → 行为与工具」打开，
	// 或用环境变量 COFELLOW_BROWSER_HEADLESS=0 临时覆盖。
	ShowWindow *bool `json:"showWindow,omitempty"`
	// Backend 是 browser 工具的后端："" / "chromedp" / "webview"。
	//
	// 缺失或未知值按 chromedp（保持旧行为）。webview 只在桌面端、
	// mygo.WebViewAvailable() 为 true 时可用；不可用时回退 chromedp。
	Backend string `json:"backend,omitempty"`
	// MuteAudio 决定 headless 浏览器是否静音。
	//
	// 缺失字段按 true 处理：headless 播放音频时用户看不到窗口、无法手动
	// 静音，默认静音是唯一安全的选择。需要听声音时显式关闭。
	MuteAudio *bool `json:"muteAudio,omitempty"`
	// LaunchArgs 是自定义启动参数（白名单校验）。
	//
	// 用于 H5/Unity 测试场景（--autoplay-policy、--use-angle、--use-gl 等），
	// 让 AI 不需要自己拼 chromium 命令。--user-data-dir、--remote-debugging-port、
	// --headless、--mute-audio 由工具管理，--no-sandbox、--disable-web-security
	// 等降低安全边界的参数一律拒绝。
	LaunchArgs []string `json:"launchArgs,omitempty"`
	// CDPEndpoint 非空时连接现有 Chrome（ws://... 或 http://host:port），
	// 而不是启动新进程。
	CDPEndpoint string `json:"cdpEndpoint,omitempty"`
}

// 浏览器后端取值。
const (
	BrowserBackendChromedp = "chromedp"
	BrowserBackendWebView  = "webview"
)

// BackendValue 返回规范化的浏览器后端；未知值回落 chromedp。
func (b BrowserConfig) BackendValue() string {
	if b.Backend == BrowserBackendWebView {
		return BrowserBackendWebView
	}
	return BrowserBackendChromedp
}

// IsShowWindow 报告 browser 工具是否应弹出可见窗口。
// 缺失字段按 headless 处理（不弹窗、不抢焦点）。
func (b BrowserConfig) IsShowWindow() bool {
	return b.ShowWindow != nil && *b.ShowWindow
}

// IsMuteAudio 报告 headless 浏览器是否静音。
// 缺失字段按 true 处理（默认静音）。
func (b BrowserConfig) IsMuteAudio() bool {
	return b.MuteAudio == nil || *b.MuteAudio
}

// PreviewConfig 是 HTML / SVG 预览的渲染后端偏好。
//
// 两个字段都只在桌面端、mygo.WebViewAvailable() 为 true 时才有 webview
// 选项；不可用时设置页不显示开关，运行时回退 source / native。
type PreviewConfig struct {
	// HTMLBackend: "" / "webview" / "source"。
	HTMLBackend string `json:"htmlBackend,omitempty"`
	// SVGBackend: "" / "webview" / "native"。
	SVGBackend string `json:"svgBackend,omitempty"`
}

// 预览后端取值。
const (
	PreviewBackendWebView = "webview"
	PreviewBackendSource  = "source"
	PreviewBackendNative  = "native"
)

// HTMLBackendValue 返回规范化的 HTML 预览后端。
//
// 缺失/未知值：WebView 可用时 webview，否则 source。
// 显式 source 永远 source；显式 webview 在不可用时回退 source。
func (p PreviewConfig) HTMLBackendValue(webViewAvailable bool) string {
	switch p.HTMLBackend {
	case PreviewBackendSource:
		return PreviewBackendSource
	case PreviewBackendWebView:
		if webViewAvailable {
			return PreviewBackendWebView
		}
		return PreviewBackendSource
	default:
		if webViewAvailable {
			return PreviewBackendWebView
		}
		return PreviewBackendSource
	}
}

// SVGBackendValue 返回规范化的 SVG 预览后端。
//
// 缺失/未知值：WebView 可用时 webview，否则 native。
// 显式 native 永远 native；显式 webview 在不可用时回退 native。
func (p PreviewConfig) SVGBackendValue(webViewAvailable bool) string {
	switch p.SVGBackend {
	case PreviewBackendNative:
		return PreviewBackendNative
	case PreviewBackendWebView:
		if webViewAvailable {
			return PreviewBackendWebView
		}
		return PreviewBackendNative
	default:
		if webViewAvailable {
			return PreviewBackendWebView
		}
		return PreviewBackendNative
	}
}

// Normalize 收敛到合法取值：未知值回落为未设置（下次关闭重新询问）。
func (b *BehaviorConfig) Normalize() {
	switch b.CloseAction {
	case CloseActionMinimize, CloseActionQuit:
		// 显式选择，保留。
	default:
		b.CloseAction = CloseActionUnset
	}
	// 发送方式只接受两个已知取值；手改配置写入别的内容时回落为排队，
	// 否则界面选中态无处安放、内核也拿不到可执行的语义。
	switch b.SendModeValue {
	case SendModeQueue, SendModeSteer:
		// 显式选择，保留。
	default:
		b.SendModeValue = SendModeQueue
	}
	// 工具加载同样只接受两个已知取值；旧配置没有该字段时按「按需加载」，
	// 这是本版对上下文预算的默认策略（MCP/插件工具 schema 不再每轮全量下发）。
	switch b.ToolLoading {
	case ToolLoadingDefer, ToolLoadingFull:
		// 显式选择，保留。
	default:
		b.ToolLoading = ToolLoadingDefer
	}
	// 回复语言只做去掉首尾空白、折叠内部空白与长度截断；
	// 手改配置写入空串等价于「未设置」。
	b.ReplyLanguage = NormalizeReplyLanguage(b.ReplyLanguage)
}

// ShouldQuit 报告关窗时是否应真正退出。
func (b BehaviorConfig) ShouldQuit() bool { return b.CloseAction == CloseActionQuit }

// ShouldCloseToTray 报告关窗时是否应隐藏到托盘。
func (b BehaviorConfig) ShouldCloseToTray() bool { return b.CloseAction == CloseActionMinimize }

// IsUnset 报告用户是否还没选过关闭行为（宿主据此弹一次询问）。
func (b BehaviorConfig) IsUnset() bool { return b.CloseAction == CloseActionUnset }

// IsKeepAwake 报告是否要保持电脑唤醒；缺失字段按关闭处理（不改动系统电源行为）。
func (b BehaviorConfig) IsKeepAwake() bool { return b.KeepAwake != nil && *b.KeepAwake }

// IsShowEditorSessions 报告桌面侧栏是否显示编辑器（ACP）创建的会话。
// 缺失字段按关闭处理：编辑器线程默认不进任务列表。
func (b BehaviorConfig) IsShowEditorSessions() bool {
	return b.ShowEditorSessions != nil && *b.ShowEditorSessions
}

// IsCtrlEnterSend 报告是否用 Ctrl/Cmd+Enter 发送；缺失字段按关闭处理
// （Enter 仍是发送键，与既有用户习惯一致）。
func (b BehaviorConfig) IsCtrlEnterSend() bool {
	return b.CtrlEnterSend != nil && *b.CtrlEnterSend
}

// SendMode 返回任务运行中的发送方式；缺失或未知值按排队处理。
func (b BehaviorConfig) SendMode() string {
	if b.SendModeValue == SendModeSteer {
		return SendModeSteer
	}
	return SendModeQueue
}

// ToolLoadingDeferred 报告是否采用按需加载工具（MCP/插件工具默认只公告名称）。
// 缺失或未知值按按需处理，与 Normalize 的收敛方向一致。
func (b BehaviorConfig) ToolLoadingDeferred() bool {
	return b.ToolLoading != ToolLoadingFull
}

// ReplyLanguageValue 返回已规范化的回复语言；空串表示跟随对话语言。
func (b BehaviorConfig) ReplyLanguageValue() string {
	return NormalizeReplyLanguage(b.ReplyLanguage)
}

// IsAskAutoContinue 报告澄清提问是否应在超时后自动继续。
// 缺失字段按开启处理（原版默认开启；旧配置没有该字段时升级后行为一致）。
func (b BehaviorConfig) IsAskAutoContinue() bool {
	return b.AskAutoContinue == nil || *b.AskAutoContinue
}

// IsAgentAlwaysBackground 报告子智能体是否总在后台运行。
// 缺失字段按开启处理（原版默认开启）。
func (b BehaviorConfig) IsAgentAlwaysBackground() bool {
	return b.AgentAlwaysBackground == nil || *b.AgentAlwaysBackground
}

// AppConfig 应用全局配置实体
type AppConfig struct {
	Model      ModelConfig                `json:"model"`
	Budget     BudgetConfig               `json:"budget"`
	MCPServers map[string]MCPServerConfig `json:"mcpServers,omitempty"`
	// Providers 用户已添加的供应商（内置目录条目也在其中，可禁用）。
	//
	// 内存里保持有序切片（UI 菜单与默认回退依赖顺序）；磁盘上由
	// config_json.go 写成按 id 命名的 "provider" 对象，见该文件顶部注释。
	Providers []ProviderConfig `json:"-"`
	// Selection 当前生效的供应商 + 模型 + 思考档位。
	Selection Selection `json:"selection,omitempty"`
	// Appearance 外观偏好（主题/字号/代码高亮），与模型配置一起原子持久化。
	Appearance AppearanceConfig `json:"appearance,omitempty"`
	// UILanguage 是界面语言偏好：空串表示跟随系统，其余为受支持的
	// BCP 47 标签（当前 zh-Hans / en）。与 Behavior.ReplyLanguage
	// （Agent 回复语言）和 Voice.Language（语音识别语言）是三个独立概念。
	UILanguage string `json:"uiLanguage,omitempty"`
	// Permission 权限模式与规则；旧配置缺失时按 guarded 处理。
	Permission PermissionConfig `json:"permission,omitempty"`
	// Memory 记忆开关；旧配置缺失时按开启处理。
	Memory MemoryConfig `json:"memory,omitempty"`
	// Notifications 桌面通知偏好（总开关 / 提示音 / 审批提醒 / 自动化）。
	Notifications NotificationConfig `json:"notifications,omitempty"`
	// Behavior 应用行为偏好（关闭主窗口时最小化还是退出）。
	Behavior BehaviorConfig `json:"behavior,omitempty"`
	// Terminal 集成终端偏好（shell 选择）。
	Terminal TerminalConfig `json:"terminal,omitempty"`
	// Browser 浏览器工具偏好（手动指定可执行文件路径）。
	Browser BrowserConfig `json:"browser,omitempty"`
	// Preview HTML / SVG 预览的渲染后端偏好（WebView / 纯 Go / 源码）。
	Preview PreviewConfig `json:"preview,omitempty"`
	// Plugins 插件 MCP 子进程的运行策略（懒启动/空闲回收/运行时选择）。
	Plugins PluginRuntimeConfig `json:"plugins,omitempty"`
	// SkillOverrides 按 SKILL.md 绝对路径记录技能启停；只有 enable=false 会落盘。
	SkillOverrides map[string]SkillOverride `json:"skillOverrides,omitempty"`
	// Shortcuts 快捷键绑定映射（commandId -> 按键串，如 "toggleTerminal": "mod+j"）
	Shortcuts map[string]string `json:"shortcuts,omitempty"`
	// WebSearch 联网检索来源与行为偏好配置
	WebSearch WebSearchConfig `json:"webSearch,omitempty"`
	// WebFetch 网页抓取来源与回退配置。与 WebSearch 独立：
	// 关闭 WebSearch 不会影响 web_fetch 使用已配置的抓取来源。
	WebFetch WebFetchConfig `json:"webFetch,omitempty"`
	// Knowledge 知识库的嵌入模型配置。缺省表示纯 BM25（默认行为）。
	Knowledge KnowledgeConfig `json:"knowledge,omitempty"`
	// Voice 语音输入（语音转文字）的模型选择。缺省表示不启用，
	// 输入框不显示麦克风按钮。
	Voice VoiceConfig `json:"voice,omitempty"`
	// Bots 即时通讯平台接入（Telegram / 飞书）。缺省表示不启用任何平台，
	// 宿主不拉起任何 adapter（零副作用）。见 bots.go。
	Bots BotsConfig `json:"bots,omitempty"`
}

// KnowledgeConfig 知识库嵌入模型配置。
//
// 复用模型供应商的连接信息（BaseURL/APIKey/ProviderID），只记录用户选择的
// 嵌入模型名。维度在首次成功调用后由知识库自身记录，不在这里手填：
// 用户不知道也不需要知道 768/1024 这类细节，猜错只会让每次检索都失败。
type KnowledgeConfig struct {
	// ProviderID 供应商 ID（用于展示名称与协议）；空表示手填 BaseURL。
	ProviderID string `json:"providerId,omitempty"`
	BaseURL    string `json:"baseUrl,omitempty"`
	APIKey     string `json:"apiKey,omitempty"`
	// Model 嵌入模型名，例如 text-embedding-3-small / nomic-embed-text。
	// 空表示不使用嵌入，知识库保持纯 BM25。
	Model string `json:"model,omitempty"`
	// RerankModel 重排模型名（OpenAI 兼容 /rerank）。空表示不重排。
	RerankModel string `json:"rerankModel,omitempty"`
	// RerankPath 重排端点路径，默认 /rerank。
	RerankPath string `json:"rerankPath,omitempty"`

	// 以下为「新建知识库」的默认分块与检索参数：只在建库时播种初值，
	// 每个库建好后仍可在库详情里单独覆盖，互不影响。
	// 零值表示使用内置默认（分块 1024 / 重叠 200 / TopK 6 / 阈值 0）。
	DefaultChunkSize    int     `json:"defaultChunkSize,omitempty"`
	DefaultChunkOverlap int     `json:"defaultChunkOverlap,omitempty"`
	DefaultTopK         int     `json:"defaultTopK,omitempty"`
	DefaultThreshold    float64 `json:"defaultThreshold,omitempty"`
	// ChunkStrategy / ChunkSeparator 是新库的默认切分策略与分隔符，空表示沿用结构感知默认。
	ChunkStrategy  string `json:"chunkStrategy,omitempty"`
	ChunkSeparator string `json:"chunkSeparator,omitempty"`
}

// Enabled 报告是否配置了嵌入模型：只有模型名决定是否启用嵌入。
func (k KnowledgeConfig) Enabled() bool {
	return k.Model != ""
}

// ResolveKnowledgeEmbedding 把知识库嵌入配置解析成可直接建客户端的连接参数。
//
// 优先用 ProviderID 对应供应商的 BaseURL/APIKey（用户已经在模型设置里配过），
// 其次用知识库自己的字段（允许指向一个没有登记为供应商的嵌入端点）。
// 返回 ok=false 表示未配置嵌入模型，调用方应保持纯 BM25。
func (c *AppConfig) ResolveKnowledgeEmbedding() (baseURL, apiKey, model string, ok bool) {
	if c == nil {
		return "", "", "", false
	}
	k := c.Knowledge
	model = strings.TrimSpace(k.Model)
	if model == "" {
		return "", "", "", false
	}
	baseURL = strings.TrimSpace(k.BaseURL)
	apiKey = strings.TrimSpace(k.APIKey)
	if strings.TrimSpace(k.ProviderID) != "" {
		if p, found := c.FindProvider(k.ProviderID); found {
			if baseURL == "" {
				baseURL = p.BaseURL
			}
			if apiKey == "" {
				apiKey = p.APIKey
			}
		}
	}
	return baseURL, apiKey, model, true
}

// ResolveKnowledgeRerank 解析重排配置；ok=false 表示未配置重排。
func (c *AppConfig) ResolveKnowledgeRerank() (baseURL, apiKey, model, path string, ok bool) {
	if c == nil {
		return "", "", "", "", false
	}
	k := c.Knowledge
	model = strings.TrimSpace(k.RerankModel)
	if model == "" {
		return "", "", "", "", false
	}
	baseURL = strings.TrimSpace(k.BaseURL)
	apiKey = strings.TrimSpace(k.APIKey)
	if strings.TrimSpace(k.ProviderID) != "" {
		if p, found := c.FindProvider(k.ProviderID); found {
			if baseURL == "" {
				baseURL = p.BaseURL
			}
			if apiKey == "" {
				apiKey = p.APIKey
			}
		}
	}
	return baseURL, apiKey, model, strings.TrimSpace(k.RerankPath), true
}

// VoiceConfig 是语音输入的模型选择（OpenAI 兼容 /audio/transcriptions）。
//
// 形态与 KnowledgeConfig 的嵌入模型一致：复用已登记供应商的连接信息，
// 只额外记录用户选中的语音模型与语言。Model 为空表示未启用语音输入，
// 输入框不显示麦克风按钮（与 Cherry Studio 的 recognition.model_id 同语义）。
//
// 为什么不把 TTS 的字段也放进来：语音识别与语音合成是两个独立的模型选择，
// 合成需要 voice/speed 等另一组参数；等真正落地时再加 VoiceOutputConfig，
// 避免现在塞一个用不上的空结构。
type VoiceConfig struct {
	// ProviderID 供应商 ID（用于展示名称与复用 BaseURL/APIKey）。
	ProviderID string `json:"providerId,omitempty"`
	// BaseURL / APIKey 允许指向一个没有登记为供应商的转写端点。
	// 两者留空时按 ProviderID 取。
	BaseURL string `json:"baseUrl,omitempty"`
	APIKey  string `json:"apiKey,omitempty"`
	// Model 转写模型名，例如 whisper-1 / FunAudioLLM/SenseVoiceSmall。
	// 空表示不启用语音输入。
	Model string `json:"model,omitempty"`
	// Language 是 ISO-639-1 语言提示，例如 zh / en；空表示自动识别。
	//
	// 显式指定能明显减少短句被识别成其他语言的概率，尤其是中英混说。
	Language string `json:"language,omitempty"`
	// Prompt 是可选的上文提示，用于喂给模型专有名词与标点风格；
	// 空表示不传。
	Prompt string `json:"prompt,omitempty"`
	// InputDeviceID 是录音使用的麦克风设备 ID（由语音库枚举得到）。
	// 空表示跟随系统默认设备——系统默认变化时录音会自动跟过去，
	// 这也是大多数用户需要的形态（插上耳机就用耳机麦克风）。
	InputDeviceID string `json:"inputDeviceId,omitempty"`
}

// Enabled 报告是否配置了语音模型：只有模型名决定是否启用。
func (v VoiceConfig) Enabled() bool {
	return strings.TrimSpace(v.Model) != ""
}

// ResolveVoice 把语音配置解析成可直接建客户端的连接参数。
//
// 解析顺序与 ResolveKnowledgeEmbedding 一致：先用自己的 BaseURL/APIKey，
// 缺哪项再从 ProviderID 对应的供应商补齐。
// 返回 ok=false 表示未选择语音模型，调用方据此隐藏录音入口。
func (c *AppConfig) ResolveVoice() (baseURL, apiKey, model string, ok bool) {
	if c == nil {
		return "", "", "", false
	}
	v := c.Voice
	model = strings.TrimSpace(v.Model)
	if model == "" {
		return "", "", "", false
	}
	baseURL = strings.TrimSpace(v.BaseURL)
	apiKey = strings.TrimSpace(v.APIKey)
	if strings.TrimSpace(v.ProviderID) != "" {
		if p, found := c.FindProvider(v.ProviderID); found {
			if baseURL == "" {
				baseURL = p.BaseURL
			}
			if apiKey == "" {
				apiKey = p.APIKey
			}
		}
	}
	return baseURL, apiKey, model, true
}

// DefaultVoiceLanguage 返回默认的识别语言提示：跟随界面语言，
// 简体中文环境用 zh，其余用空（自动识别）。
//
// 不强行默认 en：中文用户占多数，而把中文录音标成 en 会让识别结果
// 直接变成拼音或英文翻译。
func DefaultVoiceLanguage(uiLanguage string) string {
	switch strings.ToLower(strings.TrimSpace(uiLanguage)) {
	case "zh", "zh-cn", "zh-hans", "chinese":
		return "zh"
	default:
		return ""
	}
}

// MemoryEnabled 返回记忆开关状态（缺失字段按开启处理）。
func (c *AppConfig) MemoryEnabled() bool {
	if c == nil {
		return true
	}
	return c.Memory.IsEnabled()
}

// MemorySemanticRecallEnabled 返回自动语义召回开关（缺失字段按关闭处理）。
func (c *AppConfig) MemorySemanticRecallEnabled() bool {
	if c == nil {
		return false
	}
	return c.Memory.IsSemanticRecallEnabled()
}

// NotificationsEnabled 返回通知总开关（缺失字段按开启处理）。
func (c *AppConfig) NotificationsEnabled() bool {
	if c == nil {
		return true
	}
	return c.Notifications.IsEnabled()
}

// DefaultNotificationsSettings 把磁盘配置投影成通知策略层的偏好。
//
// 放在 config 包而不是 notify 包，是为了让「配置 → 策略」的映射只有一处：
// 设置页写盘、外部热更新、启动投影都调这一个函数，不会各自拼一套默认值。
func (c *AppConfig) DefaultNotificationsSettings() NotificationSettingsView {
	if c == nil {
		return NotificationSettingsView{Enabled: true, Sound: true, OnAsk: true, OnAutomation: true}
	}
	return NotificationSettingsView{
		Enabled:      c.Notifications.IsEnabled(),
		Sound:        c.Notifications.IsSoundEnabled(),
		OnAsk:        c.Notifications.IsAskEnabled(),
		OnAutomation: c.Notifications.IsAutomationEnabled(),
	}
}

// NotificationSettingsView 是通知偏好的只读投影（不反向依赖 notify 包）。
type NotificationSettingsView struct {
	Enabled      bool
	Sound        bool
	OnAsk        bool
	OnAutomation bool
}

// DefaultConfig 生成默认基础配置。
//
// 只带内置供应商目录，不预设任何模型选择：首次运行时由 EnsureProviders 按
// 「供应商是否可用」（有 API Key 或指向 localhost）推导出唯一可用状态，
// 没有配置任何 Key 时选择为空、模型菜单为空，由用户去设置页配置后开启。
// 旧版本在此写死 Selection=deepseek/deepseek-chat，导致界面显示一个
// 没有 Key 的模型并且所有内置模型都呈「已启用」，选中即连接失败。
func DefaultConfig() *AppConfig {
	return &AppConfig{
		Model: ModelConfig{
			Temperature: 0.2,
			MaxTokens:   4096,
		},
		Budget: BudgetConfig{
			MaxContextTokens:    DefaultMaxContextTokens,
			KeepRecentToolTurns: DefaultKeepRecentToolTurns,
			MaxSteps:            DefaultMaxSteps,
		},
		MCPServers: make(map[string]MCPServerConfig),
		Providers:  DefaultProviders(),
		Appearance: DefaultAppearance(),
		Permission: PermissionConfig{
			Mode:        DefaultPermissionMode,
			PlanEnabled: boolPtr(DefaultPlanEnabled),
		},
		Memory: MemoryConfig{Enabled: boolPtr(true)},
		Notifications: NotificationConfig{
			Enabled:      boolPtr(true),
			Sound:        boolPtr(true),
			OnAsk:        boolPtr(true),
			OnAutomation: boolPtr(true),
		},
		Shortcuts: DefaultShortcuts(),
		WebSearch: DefaultWebSearchConfig(),
		WebFetch:  DefaultWebFetchConfig(),
	}
}

// boolPtr 返回 bool 的指针，用于构造默认开启的记忆开关。
func boolPtr(v bool) *bool {
	return &v
}

// ConfigFilePath 获取配置文件绝对路径 (~/.cofellow/config.json)
func ConfigFilePath() string {
	return filepath.Join(AppHome(), "config.json")
}

// LoadConfig 从 ~/.cofellow/config.json 读取配置并应用环境变量覆盖
//
// 解析失败时返回错误而不是「静默当成默认配置」：
//
//	外部工具（插件、编辑器、脚本）改写配置文件是分步写入甚至非原子的，
//	读到一个半截 JSON 是常态。若在这里把错误吞掉并返回 DefaultConfig，
//	热重载会拿一份「空配置」去覆盖运行中的模型/Key/权限，
//	表现为「插件写到一半，应用突然不会说话了」。
//
// 调用方需要容错时自行回落（设置页的 `if err != nil { cfg = DefaultConfig() }`），
// 这是显式的、有意的决定；默认行为必须是报错。
func LoadConfig() (*AppConfig, error) {
	cfg := DefaultConfig()

	path := ConfigFilePath()
	data, err := os.ReadFile(path)
	if err == nil {
		if uerr := json.Unmarshal(data, cfg); uerr != nil {
			return nil, fmt.Errorf("parse config %q: %w", path, uerr)
		}
		// 旧配置没有 providers 段时，DefaultConfig 预填的 11 个来源会让
		// “来源全关”看起来像显式配置；这里按原始 JSON 记录键是否存在。
		cfg.WebSearch.providersKeyMissing = !webSearchProvidersPresentInJSON(data)
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// 供应商目录迁移与补齐（旧配置只有单模型 Model 字段）
	cfg.EnsureProviders()
	// 外观偏好收敛到合法范围（配置可能被手改或来自旧版本）
	cfg.Appearance.Normalize()
	// 权限模式与规则收敛：旧配置没有 permission 字段时回落到 guarded。
	cfg.Permission.Normalize()
	// 记忆开关收敛：旧配置没有 memory 字段时回落到开启，显式 false 保持关闭。
	cfg.Memory.Normalize()
	// 通知偏好收敛：旧配置没有 notifications 段时回落到全开。
	cfg.Notifications.Normalize()
	// 关闭行为收敛：未知值或缺失都回落为「未设置」（首次关闭时询问）。
	cfg.Behavior.Normalize()
	// 终端 shell 偏好收敛：只去掉首尾空白与 "auto"，可用性留给解析期判断。
	cfg.Terminal.Normalize()
	// 插件运行策略收敛：旧配置没有 plugins 段时回落到懒启动 + auto 运行时。
	cfg.Plugins.Normalize()
	// 技能启停覆盖收敛：只保留绝对路径 + 显式 enable=false。
	cfg.SkillOverrides = NormalizeSkillOverrides(cfg.SkillOverrides)
	// 快捷键映射补齐：旧配置缺失或空值回落到默认绑定。
	cfg.Shortcuts = NormalizeShortcuts(cfg.Shortcuts)
	// 联网检索配置收敛
	cfg.WebSearch.Normalize()
	// 网页抓取配置收敛：补齐抓取来源，保持旧的 Tavily 兜底默认值。
	cfg.WebFetch.Normalize()
	// IM 平台接入收敛：去空白、展开 ~；开关打开但凭据不全时收敛为关闭
	// （否则宿主会拿空 token 反复打平台接口）。
	cfg.Bots.Normalize()
	// 界面语言收敛：只接受当前支持的中英标签，未知值回落为跟随系统。
	cfg.UILanguage = NormalizeUILanguage(cfg.UILanguage)
	// 预算/步数补齐：旧配置没有 maxSteps，显式写 0 也要回落到可执行值。
	if cfg.Budget.MaxContextTokens <= 0 {
		cfg.Budget.MaxContextTokens = DefaultMaxContextTokens
	}
	if cfg.Budget.KeepRecentToolTurns <= 0 {
		cfg.Budget.KeepRecentToolTurns = DefaultKeepRecentToolTurns
	}
	if cfg.Budget.MaxSteps <= 0 {
		cfg.Budget.MaxSteps = DefaultMaxSteps
	}

	// model 段补全：外部工具（Magpie agent 插件）卸载时可能只恢复部分键，
	// 实测会留下 baseUrl/apiKey/providerId 而丢掉 modelName（Magpie 的
	// pluggedFile.put 会把已被外部改写的键从 stash 里删掉，restore 就补不回来）。
	// selection 不受该问题影响，是可信来源，因此只补缺失的模型名，
	// 其余字段（baseUrl/apiKey/协议/预算）一律不动——整体替换会覆盖外部工具
	// 刚写好的连接参数，也会让测试里构造的配置被判成「变了」。
	// 不补的后果：NewRuntime 构造期直接按 cfg.Model 建客户端，得到空模型名，
	// CLI/界面显示 `Model:` 为空，请求也无从发出。
	if strings.TrimSpace(cfg.Model.ModelName) == "" && cfg.Selection.ModelID != "" {
		if p, ok := cfg.FindProvider(cfg.Selection.ProviderID); ok && !p.Disabled {
			if _, found := p.ModelByID(cfg.Selection.ModelID); found {
				cfg.Model.ModelName = cfg.Selection.ModelID
				if strings.TrimSpace(cfg.Model.ProviderID) == "" {
					cfg.Model.ProviderID = cfg.Selection.ProviderID
				}
			}
		}
	}

	// 环境变量多级优雅回退
	if cfg.Model.APIKey == "" {
		if envKey := os.Getenv("COFELLOW_API_KEY"); envKey != "" {
			cfg.Model.APIKey = envKey
		} else if envKey := os.Getenv("DEEPSEEK_API_KEY"); envKey != "" {
			cfg.Model.APIKey = envKey
			if cfg.Model.BaseURL == "" {
				cfg.Model.BaseURL = "https://api.deepseek.com/v1"
			}
		} else if envKey := os.Getenv("OPENAI_API_KEY"); envKey != "" {
			cfg.Model.APIKey = envKey
			if cfg.Model.BaseURL == "" || cfg.Model.BaseURL == "https://api.deepseek.com/v1" {
				cfg.Model.BaseURL = "https://api.openai.com/v1"
				cfg.Model.ModelName = "gpt-4o"
			}
		}
	}

	if envBase := os.Getenv("COFELLOW_BASE_URL"); envBase != "" {
		cfg.Model.BaseURL = envBase
	}
	if envModel := os.Getenv("COFELLOW_MODEL"); envModel != "" {
		cfg.Model.ModelName = envModel
	}

	return cfg, nil
}

// webSearchProvidersPresentInJSON 判断配置文件是否显式包含 providers 数组。
// 空数组也视为存在（用户或旧版本主动写入过来源链），只有缺少键或 null 才算缺失。
func webSearchProvidersPresentInJSON(data []byte) bool {
	var probe struct {
		WebSearch *struct {
			Providers json.RawMessage `json:"providers"`
		} `json:"webSearch"`
	}
	if err := json.Unmarshal(data, &probe); err != nil || probe.WebSearch == nil {
		return false
	}
	raw := strings.TrimSpace(string(probe.WebSearch.Providers))
	return raw != "" && raw != "null"
}

// SaveConfig 原子持久化配置到 ~/.cofellow/config.json
//
// 安全：配置里含 API Key，落盘必须是 0600。CreateTemp 默认就是 0600，
// 这里再显式 chmod 一次，避免 umask 或平台差异把临时文件放成可读。
func SaveConfig(cfg *AppConfig) error {
	if err := EnsureDirectories(); err != nil {
		return err
	}

	// 保存前把供应商选择同步到运行时 ModelConfig，保证磁盘上永远是自洽的一份配置。
	// 先跑一次收敛：调用方可能刚填了 API Key 或切换了选择，模型开关还没按新的
	// 可用性更新，直接 ResolveSelection 会拿到 false（模型仍标记为关闭）。
	cfg.EnsureProviders()
	if resolved, ok := cfg.ResolveSelection(); ok {
		cfg.Model = resolved
	}
	// 外观偏好同样收敛后再写，防止把非法值持久化。
	cfg.Appearance.Normalize()
	// 权限模式与规则同样收敛后再写。
	cfg.Permission.Normalize()
	// 记忆开关同样收敛后再写，保证磁盘上永远是显式布尔值。
	cfg.Memory.Normalize()
	// 通知偏好同样收敛后再写。
	cfg.Notifications.Normalize()
	// 关闭行为同样收敛后再写。
	cfg.Behavior.Normalize()
	// 终端 shell 偏好同样收敛后再写。
	cfg.Terminal.Normalize()
	// 插件运行策略同样收敛后再写。
	cfg.Plugins.Normalize()
	// 技能启停覆盖同样收敛后再写：开启态删除 override，只在磁盘保留关闭项。
	cfg.SkillOverrides = NormalizeSkillOverrides(cfg.SkillOverrides)
	// 联网检索配置收敛后再写。
	cfg.WebSearch.Normalize()
	// 网页抓取配置收敛后再写。
	cfg.WebFetch.Normalize()
	// 界面语言同样收敛后再写，避免把未知标签持久化。
	cfg.UILanguage = NormalizeUILanguage(cfg.UILanguage)

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	dir := AppHome()
	tmpFile, err := os.CreateTemp(dir, ".config-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	// 临时文件权限：仅当前用户可读写（API Key 以明文存储，靠文件权限隔离）。
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	return os.Rename(tmpName, ConfigFilePath())
}
