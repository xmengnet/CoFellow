package config

import (
	"sort"
	"strings"
)

// ModelSpec 单个模型的目录元数据。
// 对应原版 model config 的 properties/optionSpecs：
//   - ContextWindow 上下文窗口
//   - MaxOutputTokens 单次最大输出
//   - InputFormat 支持的输入模态（目前只看文本 + 图像）
//   - SupportsToolCall 是否支持函数调用
//   - ReasoningLevels 可选思考强度档位（空=不支持思考档位）
//   - ReasoningMode 思考能力形态（空=未知，按老逻辑「有档位即可调」）
//   - ReasoningMap 档位下发到请求体的参数形态（空=按协议取默认）
type ModelSpec struct {
	ID              string `json:"id"`
	Name            string `json:"name,omitempty"`
	ContextWindow   int    `json:"contextWindow,omitempty"`
	MaxOutputTokens int    `json:"maxOutputTokens,omitempty"`
	SupportsVision  bool   `json:"supportsVision,omitempty"`
	// SupportsImageOutput 表示模型能在对话响应里直接产出图片（输出模态含 image），
	// 与 SupportsVision（输入模态）是两件独立的事，不能互相推导。
	SupportsImageOutput bool `json:"supportsImageOutput,omitempty"`
	// ImageGeneration 表示模型是「纯图片生成模型」，只能通过独立图片端点
	// `POST {baseURL}/images/generations` 调用，不能当对话模型使用。
	// 与 SupportsImageOutput 的区别：后者是「在 Chat/Responses 回复里附带图片」，
	// 本字段是「压根没有对话接口」。两者互斥，命中本字段时运行时不再发 Chat 请求。
	ImageGeneration bool     `json:"imageGeneration,omitempty"`
	SupportsTools   bool     `json:"supportsTools,omitempty"`
	ReasoningLevels []string `json:"reasoningLevels,omitempty"`
	// ReasoningMode 是能力形态，决定 UI 控件与下发方式：
	//   ""        未知（历史配置默认，按老逻辑：有 levels 即视为可调档）
	//   "none"    不可思考
	//   "toggle"  仅开关（档位固定为 none/enabled）
	//   "levels"  可调档
	//   "budget"  仅预算（Anthropic 旧模型、Qwen）
	//   "always"  始终思考、既不可关闭也不可调档
	ReasoningMode string `json:"reasoningMode,omitempty"`
	// ReasoningSource 是结论来源，用于设置页徽标与排障：
	// "provider"（/models 声明）/ "catalog"（models.dev 快照）/ "rule"（家族规则）/ "manual"（手填）
	ReasoningSource string `json:"reasoningSource,omitempty"`
	// ReasoningMap 指定档位如何落进请求体（见 model 包的 ReasoningMap 预设）。
	//
	// 空值表示「按协议取默认」：Chat Completions → reasoning_effort，
	// Responses → reasoning.effort，Anthropic → thinking(budget/adaptive)。
	// 用户选了一个非默认预设时，请求层改按该预设生成字段——原版 ZCode 用
	// CEL option map 表达同一件事，这里用固定枚举替代，覆盖已知的协议方言。
	ReasoningMap string `json:"reasoningMap,omitempty"`
	// Kind 区分模型用途："" / "chat" 是对话模型，"embedding" 是嵌入模型。
	//
	// 嵌入模型只用于知识库向量化，不能出现在聊天模型菜单，也不能被选为对话模型；
	// 知识库设置页只列这一类。旧配置没有该字段，零值即对话模型，行为不变。
	Kind string `json:"kind,omitempty"`
	// Disabled 关闭的模型不出现在聊天页模型菜单，也不参与选择解析。
	Disabled bool `json:"disabled,omitempty"`

	// CustomHeaders 是用户为该模型追加的请求头，覆盖内置同名头。
	//
	// 纯用户数据：任何自动补全（远端同步、目录、规则）都不得写入它。
	CustomHeaders []CustomHeader `json:"customHeaders,omitempty"`
	// CustomBody 是用户为该模型追加的请求体字段，语义见 model 包的
	// ApplyCustomBody：顶层替换 + 两边都是 object 时递归合并，tools 追加去重。
	CustomBody []CustomBody `json:"customBody,omitempty"`
	// BuiltinTools 是用户勾选的服务端内置工具 type 值（如 deepseek_web_search）。
	//
	// 空值表示不启用任何服务端工具。候选由 SuggestBuiltinTools 按模型与协议
	// 现算、不落盘；磁盘只存用户的选择，因此上游同步永远不会覆盖它。
	//
	// 这里存的是**规范名**，与具体渠道无关；真正发给网关的名字由
	// BuiltinToolDialect 决定（见 ResolveBuiltinToolWire）。
	BuiltinTools []string `json:"builtinTools,omitempty"`
	// BuiltinToolDialect 指定服务端内置工具的命名方言：
	// "official" 用规范名，"relay" 用短别名，空值按 BaseURL 自动判断。
	//
	// 之所以需要它：官方 api.deepseek.com 认 deepseek_web_search，而 new-api
	// 一类网关只认 web_search，且发错名字时被静默丢弃（HTTP 200 但不检索）。
	BuiltinToolDialect string `json:"builtinToolDialect,omitempty"`
}

// 模型用途取值。
const (
	ModelKindChat          = "chat"
	ModelKindEmbedding     = "embedding"
	ModelKindTranscription = "transcription"
)

// IsEmbedding 报告该模型是否用于嵌入（知识库向量化）。
//
// 同时认两种来源：显式 kind 字段，以及旧配置里手填的常见嵌入模型名。
// 后者让「升级前就加进供应商列表的 text-embedding-*」立即从聊天菜单消失，
// 不需要用户手工改 JSON。
func (m ModelSpec) IsEmbedding() bool {
	if m.Kind == ModelKindEmbedding {
		return true
	}
	return m.Kind == "" && LooksLikeEmbeddingModel(m.ID)
}

// IsTranscription 报告该模型是否用于语音转写（/audio/transcriptions）。
//
// 只有显式 kind 才算：语音模型名（whisper-1、paraformer-zh 等）与对话模型
// 没有稳定的命名边界，按名字猜会误伤对话模型，因此不做自动归类——
// 用户必须在模型设置里勾上「语音识别模型」。
func (m ModelSpec) IsTranscription() bool {
	return m.Kind == ModelKindTranscription
}

// IsChatModel 报告该模型能否作为对话/工具模型使用。
//
// 嵌入与语音转写都没有 chat 端点：它们只服务于各自的功能入口，
// 不能出现在聊天模型菜单，也不能成为会话的当前模型。
func (m ModelSpec) IsChatModel() bool {
	return !m.IsEmbedding() && !m.IsTranscription()
}

// LooksLikeEmbeddingModel 按模型 ID 判断是否为嵌入模型。
//
// 用于两个场景：供应商 /models 没声明类型时的自动归类，以及把已保存的嵌入
// 模型从聊天菜单里隐藏（此前手填的条目没有 kind 字段）。
// 只做保守匹配：命中常见命名族即返回 true，宁可漏判也不误伤对话模型——
// 误判会让模型从聊天菜单里"消失"，而漏判只会多显示一行。
func LooksLikeEmbeddingModel(id string) bool {
	lower := strings.ToLower(strings.TrimSpace(id))
	if lower == "" {
		return false
	}
	// 取最后一段：网关常以 provider/model 形式返回。
	if i := strings.LastIndexAny(lower, "/:"); i >= 0 {
		lower = lower[i+1:]
	}
	patterns := []string{
		"embed", "embedding", "embeddings",
		"bge-m3", "bge-large", "bge-base", "bge-small",
		"text-embedding",
		"nomic-embed",
		"jina-embed",
		"voyage-",
		"gte-",
		"e5-",
		"m3e-",
	}
	for _, p := range patterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// DisplayName 返回展示名，未配置时回落到 ID。
func (m ModelSpec) DisplayName() string {
	if strings.TrimSpace(m.Name) != "" {
		return m.Name
	}
	return m.ID
}

// 接口协议取值。
//
// 与原版 ZCode 的 providerApiType 一一对应（packages/provider/src/config/provider-data-schema.ts）：
//   - ChatCompletions → "openai-chat-completions"，路径 {base}/chat/completions
//   - Responses       → "openai-responses"，路径 {base}/responses
//   - Anthropic       → "anthropic-messages"，路径 {base}/v1/messages
//
// 原版没有 Gemini 与 System One 协议（legacy 里 gemini 只在迁移期报错），这里同样不提供。
const (
	// ProtocolOpenAI 是 OpenAI Chat Completions，也是历史配置的默认值。
	// 保留短名 "openai" 而不是改成 "openai-chat-completions"：磁盘上已有大量旧值。
	ProtocolOpenAI = "openai"
	// ProtocolResponses 是 OpenAI Responses API（GPT-5 系列原生协议）。
	ProtocolResponses = "responses"
	// ProtocolAnthropic 是 Anthropic Messages API。
	ProtocolAnthropic = "anthropic"
)

// ProtocolOptions 是协议下拉的候选值，顺序即界面顺序（与原版下拉一致）。
var ProtocolOptions = []string{ProtocolOpenAI, ProtocolResponses, ProtocolAnthropic}

// NormalizeProtocol 把任意写法收敛成受支持的协议取值。
//
// 空值与未知值一律回落到 Chat Completions：历史配置里 protocol 常为空，
// 而旧的推断逻辑（按 URL/模型名猜 anthropic）只在 protocol 为空时生效，
// 新逻辑保留同一兜底语义，避免旧配置切到未实现的协议后请求全灭。
func NormalizeProtocol(protocol string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case ProtocolResponses, "openai-responses", "responses-api":
		return ProtocolResponses
	case ProtocolAnthropic, "anthropic-messages", "claude", "openai:messages":
		return ProtocolAnthropic
	case ProtocolOpenAI, "openai-chat-completions", "openai:chat", "chat-completions", "":
		return ProtocolOpenAI
	}
	return ProtocolOpenAI
}

// ProtocolLabel 返回协议的中文展示名。
func ProtocolLabel(protocol string) string {
	switch NormalizeProtocol(protocol) {
	case ProtocolResponses:
		return "OpenAI Responses"
	case ProtocolAnthropic:
		return "Anthropic 原生"
	}
	return "OpenAI 兼容"
}

// EffectiveProtocol 返回一次请求实际要用的协议。
//
// 与 NormalizeProtocol 的差别只在空值：空值表示「用户没显式选过」，
// 下游仍保留按 URL / 模型名识别 Anthropic 的历史行为（Claude 中转常配
// https://xxx/anthropic 或 claude-* 模型名，但 protocol 字段是空的）。
// 非空值一律按 NormalizeProtocol 收敛，不再做 URL 猜测——用户显式选了
// Chat Completions 却被 URL 里的 "anthropic" 改道是最难排查的一类问题。
func EffectiveProtocol(protocol, baseURL, modelName string) string {
	if strings.TrimSpace(protocol) != "" {
		return NormalizeProtocol(protocol)
	}
	lowerURL := strings.ToLower(baseURL)
	lowerModel := strings.ToLower(strings.TrimSpace(modelName))
	if strings.Contains(lowerURL, "anthropic") ||
		strings.Contains(lowerURL, "/api/anthropic") ||
		strings.HasPrefix(lowerModel, "claude-") {
		return ProtocolAnthropic
	}
	return ProtocolOpenAI
}

// ProviderConfig 一个模型供应商实例（用户已添加的，或内置预设）。
type ProviderConfig struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Logo string `json:"logo,omitempty"` // ailogo 图标 ID
	// Protocol 为 ProtocolOpenAI / ProtocolResponses / ProtocolAnthropic，
	// 写盘时用 NormalizeProtocol 收敛，读盘时未知值按 Chat Completions 处理。
	Protocol string      `json:"protocol,omitempty"`
	BaseURL  string      `json:"baseUrl"`
	APIKey   string      `json:"apiKey,omitempty"`
	Disabled bool        `json:"disabled,omitempty"`
	Models   []ModelSpec `json:"models,omitempty"`
	// Builtin 标记来自内置目录（不可删除，可禁用）。
	Builtin bool `json:"builtin,omitempty"`
}

// ModelByID 在供应商内按 ID 查找模型。
func (p ProviderConfig) ModelByID(id string) (ModelSpec, bool) {
	for _, m := range p.Models {
		if m.ID == id {
			return m, true
		}
	}
	return ModelSpec{}, false
}

// EnabledModels 返回未关闭的模型列表。
func (p ProviderConfig) EnabledModels() []ModelSpec {
	var out []ModelSpec
	for _, m := range p.Models {
		if !m.Disabled && m.IsChatModel() {
			out = append(out, m)
		}
	}
	return out
}

// EnabledTranscriptionModels 返回该供应商启用的语音转写模型。
func (p ProviderConfig) EnabledTranscriptionModels() []ModelSpec {
	var out []ModelSpec
	for _, m := range p.Models {
		if !m.Disabled && m.IsTranscription() {
			out = append(out, m)
		}
	}
	return out
}

// EnabledEmbeddingModels 返回该供应商启用的嵌入模型。
func (p ProviderConfig) EnabledEmbeddingModels() []ModelSpec {
	var out []ModelSpec
	for _, m := range p.Models {
		if !m.Disabled && m.IsEmbedding() {
			out = append(out, m)
		}
	}
	return out
}

// Ready 判断该供应商是否已配置完成（本地地址免 Key）。
func (p ProviderConfig) Ready() bool {
	if strings.TrimSpace(p.BaseURL) == "" || strings.TrimSpace(p.ID) == "" {
		return false
	}
	if strings.Contains(p.BaseURL, "localhost") || strings.Contains(p.BaseURL, "127.0.0.1") {
		return true
	}
	return strings.TrimSpace(p.APIKey) != ""
}

// Selection 当前生效的模型选择。
type Selection struct {
	ProviderID     string `json:"providerId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
}

// ProviderPreset 内置供应商模板（尚未添加到用户的供应商列表）。
type ProviderPreset struct {
	ID       string
	Name     string
	Logo     string
	Protocol string
	BaseURL  string
	Models   []ModelSpec
}

// Reasoning 常用思考档位。
//
// 这里刻意不把档位限定成三档：不同供应商真实返回的组合差异很大
// （low/high/max、low/medium/high/xhigh/max、none/low/high/max…）。
// 模型目录保存供应商真实声明，UI 与请求层只做“原值透传”。
const (
	ReasoningNone   = "none"
	ReasoningMin    = "minimal"
	ReasoningLow    = "low"
	ReasoningMedium = "medium"
	ReasoningHigh   = "high"
	ReasoningXHigh  = "xhigh"
	ReasoningMax    = "max"
	ReasoningUltra  = "ultra"
	// ReasoningEnabled 是 toggle 形态的「开启」值，不是强度档位。
	// 请求层必须把它翻译成开关字段（thinking / enable_thinking），
	// 绝不能塞进 reasoning_effort —— 严格校验的上游会直接 400。
	ReasoningEnabled = "enabled"
)

var reasoningLMH = []string{ReasoningLow, ReasoningMedium, ReasoningHigh}

// ReasoningLevelRank 返回档位由低到高的排序权重。
//
// 用显式权重而不是字符串排序：low/high/max 这类非等距组合必须按强度排，
// 否则 UI 会把 max 放到 high 前面。未知档位排在已知档位之后，保持供应商顺序。
//
// "enabled" 是 toggle 形态的开启值，不是强度档位：它代表「思考已开启」，
// 强度上大致对应 high。给它一个真实权重（而不是 100）只是为了让
// ClampReasoningLevel 在两档 toggle 列表里能正确收敛，请求层会按
// IsToggleLevel 单独处理，绝不会把它当成 effort 下发。
func ReasoningLevelRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case ReasoningNone, "off", "disabled", "false":
		return 0
	case ReasoningMin, "min":
		return 1
	case ReasoningLow:
		return 2
	case ReasoningMedium, "mid", "default":
		return 3
	case ReasoningHigh:
		return 4
	case ReasoningXHigh, "extra-high", "extra_high":
		return 5
	case ReasoningMax:
		return 6
	case ReasoningUltra:
		return 7
	case "enabled", "on", "true":
		return 4 // 与 high 同权重：开启思考 ≈ 中高强度
	}
	return 100
}

// BuiltinProviderPresets 内置供应商目录。
// 只保留本机可直接使用的官方/兼容端点；原始 ZCode 里的 Coding Plan 等商业产品不在单机版范围内。
var BuiltinProviderPresets = []ProviderPreset{
	{
		ID: "zai", Name: "Z.ai", Logo: "zai", Protocol: "anthropic",
		BaseURL: "https://api.z.ai/api/anthropic",
		Models: []ModelSpec{
			{ID: "glm-4.6", ContextWindow: 200000, MaxOutputTokens: 96000, SupportsTools: true, ReasoningLevels: reasoningLMH},
			{ID: "glm-4.5-air", ContextWindow: 131072, MaxOutputTokens: 24576, SupportsTools: true, ReasoningLevels: reasoningLMH},
		},
	},
	{
		ID: "zhipu", Name: "智谱 BigModel", Logo: "zhipu", Protocol: "openai",
		BaseURL: "https://open.bigmodel.cn/api/paas/v4",
		Models: []ModelSpec{
			{ID: "glm-4.6", ContextWindow: 200000, MaxOutputTokens: 96000, SupportsTools: true, ReasoningLevels: reasoningLMH},
			{ID: "glm-4.5-flash", ContextWindow: 131072, MaxOutputTokens: 24576, SupportsTools: true},
		},
	},
	{
		ID: "deepseek", Name: "DeepSeek", Logo: "deepseek", Protocol: "openai",
		BaseURL: "https://api.deepseek.com/v1",
		Models: []ModelSpec{
			{ID: "deepseek-chat", ContextWindow: 131072, MaxOutputTokens: 8192, SupportsTools: true},
			{ID: "deepseek-reasoner", ContextWindow: 131072, MaxOutputTokens: 65536, SupportsTools: true},
		},
	},
	{
		ID: "kimi", Name: "Kimi", Logo: "kimi", Protocol: "openai",
		BaseURL: "https://api.moonshot.cn/v1",
		Models: []ModelSpec{
			{ID: "kimi-k2-0905-preview", ContextWindow: 262144, MaxOutputTokens: 16384, SupportsTools: true},
			{ID: "moonshot-v1-128k", ContextWindow: 131072, MaxOutputTokens: 8192, SupportsTools: true},
		},
	},
	{
		ID: "minimax", Name: "MiniMax", Logo: "minimax", Protocol: "openai",
		BaseURL: "https://api.minimax.chat/v1",
		Models: []ModelSpec{
			{ID: "MiniMax-M2", ContextWindow: 200000, MaxOutputTokens: 16384, SupportsTools: true, ReasoningLevels: reasoningLMH},
			{ID: "MiniMax-Text-01", ContextWindow: 1000000, MaxOutputTokens: 8192, SupportsTools: true},
		},
	},
	{
		ID: "alibaba", Name: "阿里云百炼", Logo: "alibaba", Protocol: "openai",
		BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		Models: []ModelSpec{
			{ID: "qwen3-coder-plus", ContextWindow: 262144, MaxOutputTokens: 65536, SupportsTools: true},
			{ID: "qwen-max", ContextWindow: 131072, MaxOutputTokens: 8192, SupportsTools: true, SupportsVision: true},
		},
	},
	{
		ID: "xiaomimimo", Name: "Xiaomi MiMo", Logo: "xiaomimimo", Protocol: "openai",
		BaseURL: "https://api.xiaomi.com/v1",
		Models: []ModelSpec{
			{ID: "MiMo-v2-flash", ContextWindow: 131072, MaxOutputTokens: 16384, SupportsTools: true},
		},
	},
	{
		ID: "tencentcloud", Name: "腾讯 TokenHub", Logo: "tencentcloud", Protocol: "openai",
		BaseURL: "https://api.lkej.cn/v1",
		Models: []ModelSpec{
			{ID: "hunyuan-turbos-latest", ContextWindow: 131072, MaxOutputTokens: 16384, SupportsTools: true},
		},
	},
	{
		ID: "volcengine", Name: "火山方舟", Logo: "volcengine", Protocol: "openai",
		BaseURL: "https://ark.cn-beijing.volces.com/api/v3",
		Models: []ModelSpec{
			{ID: "doubao-seed-1-6", ContextWindow: 262144, MaxOutputTokens: 32768, SupportsTools: true, SupportsVision: true},
			{ID: "deepseek-v3-1", ContextWindow: 131072, MaxOutputTokens: 16384, SupportsTools: true},
		},
	},
	{
		ID: "stepfun", Name: "阶跃星辰", Logo: "stepfun", Protocol: "openai",
		BaseURL: "https://api.stepfun.com/v1",
		Models: []ModelSpec{
			{ID: "step-3", ContextWindow: 262144, MaxOutputTokens: 16384, SupportsTools: true, SupportsVision: true},
		},
	},
	{
		ID: "openrouter", Name: "OpenRouter", Logo: "openrouter", Protocol: "openai",
		BaseURL: "https://openrouter.ai/api/v1",
		Models: []ModelSpec{
			{ID: "anthropic/claude-sonnet-4.5", ContextWindow: 200000, MaxOutputTokens: 64000, SupportsTools: true, SupportsVision: true, ReasoningLevels: reasoningLMH},
			{ID: "openai/gpt-5", ContextWindow: 400000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, ReasoningLevels: reasoningLMH},
		},
	},
	{
		ID: "openai", Name: "OpenAI", Logo: "openai", Protocol: "openai",
		BaseURL: "https://api.openai.com/v1",
		Models: []ModelSpec{
			{ID: "gpt-5", ContextWindow: 400000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, ReasoningLevels: reasoningLMH},
			{ID: "gpt-4o", ContextWindow: 128000, MaxOutputTokens: 16384, SupportsTools: true, SupportsVision: true},
			{ID: "gpt-4o-mini", ContextWindow: 128000, MaxOutputTokens: 16384, SupportsTools: true, SupportsVision: true},
		},
	},
	{
		ID: "anthropic", Name: "Anthropic Claude", Logo: "anthropic", Protocol: "anthropic",
		BaseURL: "https://api.anthropic.com",
		Models: []ModelSpec{
			{ID: "claude-sonnet-4-5", ContextWindow: 200000, MaxOutputTokens: 64000, SupportsTools: true, SupportsVision: true, ReasoningLevels: reasoningLMH},
			{ID: "claude-3-7-sonnet-20250219", ContextWindow: 200000, MaxOutputTokens: 64000, SupportsTools: true, SupportsVision: true, ReasoningLevels: reasoningLMH},
		},
	},
	{
		ID: "xai", Name: "xAI Grok", Logo: "xai", Protocol: "openai",
		BaseURL: "https://api.x.ai/v1",
		Models: []ModelSpec{
			{ID: "grok-4", ContextWindow: 256000, MaxOutputTokens: 32768, SupportsTools: true, SupportsVision: true, ReasoningLevels: reasoningLMH},
		},
	},
	{
		ID: "ollama", Name: "Ollama (本地)", Logo: "ollama", Protocol: "openai",
		BaseURL: "http://localhost:11434/v1",
		Models: []ModelSpec{
			{ID: "qwen3-coder:30b", ContextWindow: 262144, MaxOutputTokens: 8192, SupportsTools: true},
			{ID: "qwen2.5-coder:7b", ContextWindow: 32768, MaxOutputTokens: 8192, SupportsTools: true},
			{ID: "deepseek-r1:8b", ContextWindow: 131072, MaxOutputTokens: 8192},
		},
	},
}

// BuiltinPresetByID 按 ID 查找内置预设。
func BuiltinPresetByID(id string) (ProviderPreset, bool) {
	for _, p := range BuiltinProviderPresets {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderPreset{}, false
}

// ProviderFromPreset 用内置预设构造一个供应商实例。
func ProviderFromPreset(preset ProviderPreset) ProviderConfig {
	models := make([]ModelSpec, len(preset.Models))
	for i, m := range preset.Models {
		models[i] = m
		// 档位切片必须深拷贝：预设之间大量复用同一个 reasoningLMH。
		// 共享底层数组时，任何一次 JSON 反序列化/编辑都会写穿到所有内置模型，
		// 表现为「加载一次配置后，别的模型的思考档位也变了」。
		models[i].ReasoningLevels = append([]string(nil), m.ReasoningLevels...)
	}
	return ProviderConfig{
		ID:       preset.ID,
		Name:     preset.Name,
		Logo:     preset.Logo,
		Protocol: preset.Protocol,
		BaseURL:  preset.BaseURL,
		Models:   models,
		Builtin:  true,
	}
}

// DefaultProviders 首次运行的供应商列表：预置一个 DeepSeek 与一个 Ollama 条目，
// 与历史单模型配置的默认值保持一致。
func DefaultProviders() []ProviderConfig {
	providers := make([]ProviderConfig, 0, len(BuiltinProviderPresets))
	for _, preset := range BuiltinProviderPresets {
		providers = append(providers, ProviderFromPreset(preset))
	}
	return providers
}

// FindProvider 在配置中按 ID 查找供应商。
func (c *AppConfig) FindProvider(id string) (ProviderConfig, bool) {
	for _, p := range c.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderConfig{}, false
}

// FindProviderByModelID 在已启用的供应商中根据模型 ID 查找供应商与模型配置。
func (c *AppConfig) FindProviderByModelID(modelID string) (ProviderConfig, ModelSpec, bool) {
	for _, p := range c.Providers {
		if p.Disabled {
			continue
		}
		if m, ok := p.ModelByID(modelID); ok && !m.Disabled && m.IsChatModel() {
			return p, m, true
		}
	}
	return ProviderConfig{}, ModelSpec{}, false
}

// UpsertProvider 新增或替换供应商。
func (c *AppConfig) UpsertProvider(p ProviderConfig) {
	for i := range c.Providers {
		if c.Providers[i].ID == p.ID {
			c.Providers[i] = p
			return
		}
	}
	c.Providers = append(c.Providers, p)
}

// RemoveProvider 删除供应商（内置条目改为禁用，避免丢失目录元数据）。
func (c *AppConfig) RemoveProvider(id string) {
	for i := range c.Providers {
		if c.Providers[i].ID == id {
			if c.Providers[i].Builtin {
				c.Providers[i].Disabled = true
				c.Providers[i].APIKey = ""
			} else {
				c.Providers = append(c.Providers[:i], c.Providers[i+1:]...)
			}
			if c.Selection.ProviderID == id {
				c.Selection = Selection{}
			}
			return
		}
	}
}

// ResolveSelection 把选择解析成运行时需要的 ModelConfig。
func (c *AppConfig) ResolveSelection() (ModelConfig, bool) {
	p, ok := c.FindProvider(c.Selection.ProviderID)
	if !ok || p.Disabled {
		return ModelConfig{}, false
	}
	model, ok := p.ModelByID(c.Selection.ModelID)
	// 嵌入模型不能当对话模型用：手改配置把 Selection 指到 embedding 时
	// 必须回落到下一个可用对话模型，否则每次请求都会拿它去调 /chat/completions。
	if !ok || model.Disabled || !model.IsChatModel() {
		enabled := p.EnabledModels()
		if len(enabled) == 0 {
			return ModelConfig{}, false
		}
		model = enabled[0]
	}
	return c.modelConfigFor(p, model, c.Selection.ReasoningLevel), true
}

// ResolveModel 严格解析「指定供应商下的指定模型」，不做回落。
//
// 与 ResolveSelection 的区别就是没有回落分支：找不到已启用可用的该模型时返回 false。
// 供「按会话自己记录的模型推导预算」这类路径使用——那种场景下拿同供应商的
// 另一个模型冒充会让压缩阈值跟着错误的窗口走，宁可回落到全局默认。
func (c *AppConfig) ResolveModel(providerID, modelID string) (ModelConfig, bool) {
	if strings.TrimSpace(providerID) == "" || strings.TrimSpace(modelID) == "" {
		return ModelConfig{}, false
	}
	p, ok := c.FindProvider(providerID)
	if !ok || p.Disabled {
		return ModelConfig{}, false
	}
	model, ok := p.ModelByID(modelID)
	if !ok || model.Disabled || !model.IsChatModel() {
		return ModelConfig{}, false
	}
	return c.modelConfigFor(p, model, ""), true
}

// modelConfigFor 把「供应商 + 模型」拼成运行时 ModelConfig。
// 全局级字段（Temperature / ReasoningReplay）取自 c.Model。
func (c *AppConfig) modelConfigFor(p ProviderConfig, model ModelSpec, reasoningLevel string) ModelConfig {
	cfg := ModelConfig{
		BaseURL:             p.BaseURL,
		APIKey:              p.APIKey,
		ModelName:           model.ID,
		ProviderID:          p.ID,
		Protocol:            p.Protocol,
		Temperature:         c.Model.Temperature,
		MaxTokens:           model.MaxOutputTokens,
		ContextWindow:       model.ContextWindow,
		SupportsVision:      model.SupportsVision,
		SupportsImageOutput: model.SupportsImageOutput,
		ImageGeneration:     model.ImageGeneration,
		ReasoningLevels:     append([]string(nil), model.ReasoningLevels...),
		ReasoningLevel:      ClampReasoningLevel(model.ReasoningLevels, reasoningLevel),
		ReasoningMode:       EffectiveReasoningMode(model),
		ReasoningMap:        model.ReasoningMap,
		// 全局高级覆盖；空值由 model 包按模型能力自动判定。
		ReasoningReplay: c.Model.ReasoningReplay,
		CustomHeaders:   model.CustomHeaders,
		CustomBody:      model.CustomBody,
		BuiltinTools:    EffectiveBuiltinTools(p.ID, model, p.Protocol),
		// 方言决定请求里 tools[].type 用规范名还是渠道别名；
		// 空值由请求层按 BaseURL 自动判断（官方端点用规范名，中转用别名）。
		BuiltinToolDialect: model.BuiltinToolDialect,
	}
	if cfg.Temperature <= 0 {
		cfg.Temperature = 0.2
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 4096
	}
	return cfg
}

// EnsureProviders 迁移与补齐：旧版单模型配置 → 供应商列表 + 选择。
func (c *AppConfig) EnsureProviders() {
	if len(c.Providers) == 0 {
		c.Providers = DefaultProviders()
		// 旧配置的 BaseURL/APIKey 迁移到匹配的预设
		if strings.TrimSpace(c.Model.APIKey) != "" || strings.TrimSpace(c.Model.BaseURL) != "" {
			pid := inferProviderID(c.Model.BaseURL, c.Model.ModelName)
			if p, ok := c.FindProvider(pid); ok {
				p.BaseURL = firstNonEmpty(c.Model.BaseURL, p.BaseURL)
				p.APIKey = c.Model.APIKey
				if strings.TrimSpace(c.Model.ModelName) != "" {
					p.Models = append([]ModelSpec{{ID: c.Model.ModelName, ContextWindow: c.Model.ContextWindow}}, p.Models...)
				}
				c.UpsertProvider(p)
			}
			c.Selection = Selection{ProviderID: pid, ModelID: c.Model.ModelName}
		}
	}

	// 补齐内置供应商目录中新增的条目（保留用户已填的 Key 与模型清单）
	for _, preset := range BuiltinProviderPresets {
		if _, ok := c.FindProvider(preset.ID); ok {
			continue
		}
		c.Providers = append(c.Providers, ProviderFromPreset(preset))
	}

	// 去重：历史迁移会把同一个模型追加两次（如 deepseek-reasoner），
	// 保留元数据更完整的一条，避免设置页出现重复模型。
	c.dedupeProviders()

	// 思考能力补全：给还没有档位的模型补上目录/规则结论（不覆盖手填值）。
	// 放在去重之后，这样同一模型的重复条目不会各补一次；也放在 Selection
	// 校验之前，保证 ResolveSelection 能用到补全后的档位。
	// 只在内存里补，下次保存配置时才落盘（避免启动时产生一次写盘）。
	c.EnrichReasoning()

	// 纠偏历史异常：自定义供应商不能标记为 Builtin，且不能残留 zai 等官方 logo
	for i := range c.Providers {
		p := &c.Providers[i]
		if strings.HasPrefix(p.ID, "custom-") {
			p.Builtin = false
			if p.Logo == "zai" || p.Logo == "" {
				p.Logo = "custom"
			}
		}
	}

	// 校验当前 Selection 的合法性：必须指向一个已启用（!Disabled）且有可用模型的供应商。
	// 若当前选择失效或为空，优先回退到第一个已就绪（Ready，有 Key 或本地端点）且启用的供应商；
	// 若无就绪的，回退到第一个启用的供应商；全无时置空。
	selectionValid := false
	if c.Selection.ProviderID != "" {
		if curP, ok := c.FindProvider(c.Selection.ProviderID); ok && !curP.Disabled {
			if curM, found := curP.ModelByID(c.Selection.ModelID); found && !curM.Disabled {
				selectionValid = true
			} else if enabled := curP.EnabledModels(); len(enabled) > 0 {
				c.Selection.ModelID = enabled[0].ID
				selectionValid = true
			}
		}
	}

	if !selectionValid {
		c.Selection = Selection{}
		// 优先选取已就绪且启用的供应商
		for _, p := range c.Providers {
			if p.Disabled || !p.Ready() {
				continue
			}
			if enabled := p.EnabledModels(); len(enabled) > 0 {
				c.Selection = Selection{ProviderID: p.ID, ModelID: enabled[0].ID}
				selectionValid = true
				break
			}
		}
		// 若无就绪供应商，回退到第一个有启用模型的已启用供应商
		if !selectionValid {
			for _, p := range c.Providers {
				if p.Disabled {
					continue
				}
				if enabled := p.EnabledModels(); len(enabled) > 0 {
					c.Selection = Selection{ProviderID: p.ID, ModelID: enabled[0].ID}
					break
				}
			}
		}
	}
}

func inferProviderID(baseURL, modelName string) string {
	lowerURL := strings.ToLower(baseURL)
	lowerModel := strings.ToLower(modelName)
	switch {
	case strings.Contains(lowerURL, "z.ai"):
		return "zai"
	case strings.Contains(lowerURL, "bigmodel"):
		return "zhipu"
	case strings.Contains(lowerURL, "deepseek"):
		return "deepseek"
	case strings.Contains(lowerURL, "moonshot") || strings.Contains(lowerModel, "kimi"):
		return "kimi"
	case strings.Contains(lowerURL, "minimax"):
		return "minimax"
	case strings.Contains(lowerURL, "dashscope") || strings.Contains(lowerModel, "qwen"):
		return "alibaba"
	case strings.Contains(lowerURL, "anthropic") || strings.HasPrefix(lowerModel, "claude"):
		return "anthropic"
	case strings.Contains(lowerURL, "localhost") || strings.Contains(lowerURL, "127.0.0.1"):
		return "ollama"
	case strings.Contains(lowerURL, "openai.com"):
		return "openai"
	case strings.Contains(lowerURL, "openrouter"):
		return "openrouter"
	case strings.Contains(lowerURL, "ark.cn-beijing"):
		return "volcengine"
	case strings.Contains(lowerURL, "xiaomi"):
		return "xiaomimimo"
	}
	return "custom"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ReasoningLevelsSorted 返回稳定的思考档位顺序供 UI 使用。
func ReasoningLevelsSorted(levels []string) []string {
	out := append([]string(nil), levels...)
	sort.SliceStable(out, func(i, j int) bool {
		return ReasoningLevelRank(out[i]) < ReasoningLevelRank(out[j])
	})
	return out
}

// dedupeProviders 合并重复的供应商与模型条目（按 ID）。
func (c *AppConfig) dedupeProviders() {
	seen := make(map[string]int, len(c.Providers))
	out := make([]ProviderConfig, 0, len(c.Providers))
	for _, p := range c.Providers {
		if idx, ok := seen[p.ID]; ok {
			out[idx] = mergeProviderConfig(out[idx], p)
			continue
		}
		seen[p.ID] = len(out)
		out = append(out, p)
	}
	for i := range out {
		out[i].Models = dedupeModels(out[i].Models)
	}
	c.Providers = out
}

// mergeProviderConfig 合并两份供应商配置：保留非空字段，模型清单取并集。
func mergeProviderConfig(dst, src ProviderConfig) ProviderConfig {
	dst.Name = firstNonEmpty(dst.Name, src.Name)
	dst.Logo = firstNonEmpty(dst.Logo, src.Logo)
	dst.Protocol = firstNonEmpty(dst.Protocol, src.Protocol)
	dst.BaseURL = firstNonEmpty(dst.BaseURL, src.BaseURL)
	dst.APIKey = firstNonEmpty(dst.APIKey, src.APIKey)
	dst.Disabled = dst.Disabled && src.Disabled
	dst.Builtin = dst.Builtin || src.Builtin
	dst.Models = dedupeModels(append(append([]ModelSpec(nil), dst.Models...), src.Models...))
	return dst
}

// dedupeModels 按 ID 合并重复模型：取更大的窗口/输出上限，能力开关取或。
func dedupeModels(models []ModelSpec) []ModelSpec {
	seen := make(map[string]int, len(models))
	out := make([]ModelSpec, 0, len(models))
	for _, m := range models {
		if idx, ok := seen[m.ID]; ok {
			prev := &out[idx]
			prev.Name = firstNonEmpty(prev.Name, m.Name)
			if m.ContextWindow > prev.ContextWindow {
				prev.ContextWindow = m.ContextWindow
			}
			if m.MaxOutputTokens > prev.MaxOutputTokens {
				prev.MaxOutputTokens = m.MaxOutputTokens
			}
			prev.SupportsVision = prev.SupportsVision || m.SupportsVision
			prev.SupportsImageOutput = prev.SupportsImageOutput || m.SupportsImageOutput
			prev.ImageGeneration = prev.ImageGeneration || m.ImageGeneration
			prev.SupportsTools = prev.SupportsTools || m.SupportsTools
			// 档位取并集：历史迁移可能先写入三档、后续远端又声明了 max/ultra。
			// 若只保留先出现的一份，重新拉取模型后四档仍会退化成三档。
			prev.ReasoningLevels = MergeReasoningLevels(prev.ReasoningLevels, m.ReasoningLevels)
			// 映射与档位不同：它是单一取值，不是集合。先出现的非空值胜出，
			// 与 mergeProviderConfig 的「保留非空字段」一致。
			prev.ReasoningMap = firstNonEmpty(prev.ReasoningMap, m.ReasoningMap)
			continue
		}
		seen[m.ID] = len(out)
		out = append(out, m)
	}
	return out
}

// MergeReasoningLevels 合并两组档位：大小写/别名归一，保留真实档位并排序。
//
// 别名只做去重（例如 minimal/min），不会把 max 折叠进 high：
// 供应商声明了 max，就必须能在设置页与对话页选到 max 并原值下发。
func MergeReasoningLevels(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, levels := range groups {
		for _, raw := range levels {
			level := normalizeReasoningLevelValue(raw)
			if level == "" || seen[level] {
				continue
			}
			seen[level] = true
			out = append(out, level)
		}
	}
	return ReasoningLevelsSorted(out)
}

// normalizeReasoningLevelValue 把供应商写法收敛成稳定的小写档位值。
//
// 只做等价写法合并，不改变“有效思考档位”的数量：
// max 仍是 max，xhigh 仍是 xhigh，none/off 仍是关闭档。
func normalizeReasoningLevelValue(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ReasoningNone, "off", "disabled", "false":
		return ReasoningNone
	case ReasoningMin, "min":
		return ReasoningMin
	case ReasoningLow:
		return ReasoningLow
	case ReasoningMedium, "mid", "default":
		return ReasoningMedium
	case ReasoningHigh:
		return ReasoningHigh
	case ReasoningXHigh, "extra-high", "extra_high":
		return ReasoningXHigh
	case ReasoningMax:
		return ReasoningMax
	case ReasoningUltra:
		return ReasoningUltra
	case "enabled", "on", "true":
		// toggle 形态的开启值。必须归一成 "enabled"（而不是折叠成 high）：
		// 它要作为档位被 UI 选中、被配置持久化，请求层再据 IsToggleLevel
		// 翻译成开关字段，而不是 reasoning_effort。
		return "enabled"
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

// NormalizeModelKind 把未知/空的模型用途收敛为对话模型。
// 嵌入是新增能力，旧配置没有该字段；严格白名单避免手写错值把模型藏起来。
func NormalizeModelKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case ModelKindEmbedding:
		return ModelKindEmbedding
	case ModelKindTranscription:
		return ModelKindTranscription
	}
	return ""
}
