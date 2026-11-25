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
type ModelSpec struct {
	ID              string   `json:"id"`
	Name            string   `json:"name,omitempty"`
	ContextWindow   int      `json:"contextWindow,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	SupportsVision  bool     `json:"supportsVision,omitempty"`
	SupportsTools   bool     `json:"supportsTools,omitempty"`
	ReasoningLevels []string `json:"reasoningLevels,omitempty"`
	// Disabled 关闭的模型不出现在聊天页模型菜单，也不参与选择解析。
	Disabled bool `json:"disabled,omitempty"`
}

// DisplayName 返回展示名，未配置时回落到 ID。
func (m ModelSpec) DisplayName() string {
	if strings.TrimSpace(m.Name) != "" {
		return m.Name
	}
	return m.ID
}

// ProviderConfig 一个模型供应商实例（用户已添加的，或内置预设）。
type ProviderConfig struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Logo     string      `json:"logo,omitempty"`     // ailogo 图标 ID
	Protocol string      `json:"protocol,omitempty"` // "openai" | "anthropic"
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
		if !m.Disabled {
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
)

var reasoningLMH = []string{ReasoningLow, ReasoningMedium, ReasoningHigh}

// ReasoningLevelRank 返回档位由低到高的排序权重。
//
// 用显式权重而不是字符串排序：low/high/max 这类非等距组合必须按强度排，
// 否则 UI 会把 max 放到 high 前面。未知档位排在已知档位之后，保持供应商顺序。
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
		if m, ok := p.ModelByID(modelID); ok && !m.Disabled {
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
	if !ok || model.Disabled {
		enabled := p.EnabledModels()
		if len(enabled) == 0 {
			return ModelConfig{}, false
		}
		model = enabled[0]
	}

	cfg := ModelConfig{
		BaseURL:         p.BaseURL,
		APIKey:          p.APIKey,
		ModelName:       model.ID,
		ProviderID:      p.ID,
		Protocol:        p.Protocol,
		Temperature:     c.Model.Temperature,
		MaxTokens:       model.MaxOutputTokens,
		ContextWindow:   model.ContextWindow,
		SupportsVision:  model.SupportsVision,
		ReasoningLevels: append([]string(nil), model.ReasoningLevels...),
		ReasoningLevel:  ClampReasoningLevel(model.ReasoningLevels, c.Selection.ReasoningLevel),
	}
	if cfg.Temperature <= 0 {
		cfg.Temperature = 0.2
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 4096
	}
	return cfg, true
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
			prev.SupportsTools = prev.SupportsTools || m.SupportsTools
			// 档位取并集：历史迁移可能先写入三档、后续远端又声明了 max/ultra。
			// 若只保留先出现的一份，重新拉取模型后四档仍会退化成三档。
			prev.ReasoningLevels = MergeReasoningLevels(prev.ReasoningLevels, m.ReasoningLevels)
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
	}
	return strings.ToLower(strings.TrimSpace(raw))
}
