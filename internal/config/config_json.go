package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// 本文件是 config.json 的**磁盘 schema 唯一事实源**。
//
// 磁盘上的供应商与模型按 id 命名（与 ZCode / OpenCode 的 provider 对象同构）：
//
//	{
//	  "provider": {
//	    "deepseek": {
//	      "name": "DeepSeek",
//	      "protocol": "openai",
//	      "baseUrl": "https://api.deepseek.com/v1",
//	      "apiKey": "sk-…",
//	      "enabled": true,
//	      "builtin": true,
//	      "models": {
//	        "deepseek-chat": { "name": "DeepSeek Chat", "enabled": true }
//	      }
//	    }
//	  },
//	  "selection": { "providerId": "deepseek", "modelId": "deepseek-chat" }
//	}
//
// 之所以在 JSON 边界做转换、而不把 Go 侧改成 map：
//   - UI 与运行时依赖顺序（供应商菜单、模型的默认回退），有序切片是真相；
//   - 外部工具（Magpie 插件）只需要能按 id 写入**单条** provider，
//     自定义 Marshal/Unmarshal 已经满足，不需要把整个代码库改成 map。

// appConfigWire 是 AppConfig 的磁盘形态。
//
// 新增 AppConfig 字段时必须同步这里，否则保存会静默丢字段；
// 测试 TestAppConfigWireCoversAllFields 用反射兜底。
type appConfigWire struct {
	Model          ModelConfig                `json:"model"`
	Budget         BudgetConfig               `json:"budget"`
	MCPServers     map[string]MCPServerConfig `json:"mcpServers,omitempty"`
	Provider       json.RawMessage            `json:"provider,omitempty"`
	Selection      Selection                  `json:"selection,omitempty"`
	Appearance     AppearanceConfig           `json:"appearance,omitempty"`
	UILanguage     string                     `json:"uiLanguage,omitempty"`
	Permission     PermissionConfig           `json:"permission,omitempty"`
	Memory         MemoryConfig               `json:"memory,omitempty"`
	Notifications  NotificationConfig         `json:"notifications,omitempty"`
	Behavior       BehaviorConfig             `json:"behavior,omitempty"`
	Terminal       TerminalConfig             `json:"terminal,omitempty"`
	Browser        BrowserConfig              `json:"browser,omitempty"`
	Preview        PreviewConfig              `json:"preview,omitempty"`
	Plugins        PluginRuntimeConfig        `json:"plugins,omitempty"`
	SkillOverrides map[string]SkillOverride   `json:"skillOverrides,omitempty"`
	Shortcuts      map[string]string          `json:"shortcuts,omitempty"`
	WebSearch      WebSearchConfig            `json:"webSearch,omitempty"`
	WebFetch       WebFetchConfig             `json:"webFetch,omitempty"`
	Knowledge      KnowledgeConfig            `json:"knowledge,omitempty"`
	Voice          VoiceConfig                `json:"voice,omitempty"`
	Bots           BotsConfig                 `json:"bots,omitempty"`
}

// providerJSON 是单个 provider 在磁盘上的形状；ID 是外层 map 的 key。
type providerJSON struct {
	Name     string          `json:"name"`
	Logo     string          `json:"logo,omitempty"`
	Protocol string          `json:"protocol,omitempty"`
	BaseURL  string          `json:"baseUrl"`
	APIKey   string          `json:"apiKey,omitempty"`
	Enabled  bool            `json:"enabled"`
	Builtin  bool            `json:"builtin,omitempty"`
	Models   json.RawMessage `json:"models,omitempty"`
}

// modelJSON 是单个模型在磁盘上的形状；模型 ID 是外层 map 的 key。
type modelJSON struct {
	Name                string   `json:"name,omitempty"`
	ContextWindow       int      `json:"contextWindow,omitempty"`
	MaxOutputTokens     int      `json:"maxOutputTokens,omitempty"`
	SupportsVision      bool     `json:"supportsVision,omitempty"`
	SupportsImageOutput bool     `json:"supportsImageOutput,omitempty"`
	ImageGeneration     bool     `json:"imageGeneration,omitempty"`
	SupportsTools       bool     `json:"supportsTools,omitempty"`
	ReasoningLevels     []string `json:"reasoningLevels,omitempty"`
	// ReasoningMode / ReasoningSource 是能力形态与结论来源（见 ModelSpec）。
	// 两者都 omitempty：旧配置读入后为空，行为与改造前完全一致。
	ReasoningMode string `json:"reasoningMode,omitempty"`
	// ReasoningSource 只在自动补全或手填时写入；空值表示「不确定来源」。
	ReasoningSource string `json:"reasoningSource,omitempty"`
	// ReasoningMap 是档位的下发形态（空=按协议取默认）。
	ReasoningMap string `json:"reasoningMap,omitempty"`
	// Kind 区分对话/嵌入模型；空值按对话处理，旧配置无需迁移。
	Kind    string `json:"kind,omitempty"`
	Enabled bool   `json:"enabled"`
	// 以下三项是纯用户数据，不参与任何自动补全（见 ModelSpec 注释）。
	CustomHeaders []CustomHeader `json:"customHeaders,omitempty"`
	CustomBody    []CustomBody   `json:"customBody,omitempty"`
	BuiltinTools  []string       `json:"builtinTools,omitempty"`
	// BuiltinToolDialect 是服务端内置工具的命名方言（official/relay，空=按 BaseURL 自动）。
	BuiltinToolDialect string `json:"builtinToolDialect,omitempty"`
}

// providerJSONIn 读盘用：Enabled 缺失按 true 处理，只有显式 false 才关闭。
type providerJSONIn struct {
	Name     string          `json:"name"`
	Logo     string          `json:"logo"`
	Protocol string          `json:"protocol"`
	BaseURL  string          `json:"baseUrl"`
	APIKey   string          `json:"apiKey"`
	Enabled  *bool           `json:"enabled"`
	Builtin  bool            `json:"builtin"`
	Models   json.RawMessage `json:"models"`
}

type modelJSONIn struct {
	Name                string         `json:"name"`
	ContextWindow       int            `json:"contextWindow"`
	MaxOutputTokens     int            `json:"maxOutputTokens"`
	SupportsVision      bool           `json:"supportsVision"`
	SupportsImageOutput bool           `json:"supportsImageOutput"`
	ImageGeneration     bool           `json:"imageGeneration"`
	SupportsTools       bool           `json:"supportsTools"`
	ReasoningLevels     []string       `json:"reasoningLevels"`
	ReasoningMode       string         `json:"reasoningMode"`
	ReasoningSource     string         `json:"reasoningSource"`
	ReasoningMap        string         `json:"reasoningMap"`
	Kind                string         `json:"kind"`
	Enabled             *bool          `json:"enabled"`
	CustomHeaders       []CustomHeader `json:"customHeaders"`
	CustomBody          []CustomBody   `json:"customBody"`
	BuiltinTools        []string       `json:"builtinTools"`
	BuiltinToolDialect  string         `json:"builtinToolDialect"`
}

// MarshalJSON 以标准 schema 写盘：provider / models 都是按 id 命名的对象。
func (c AppConfig) MarshalJSON() ([]byte, error) {
	provider, err := marshalProviderMap(c.Providers)
	if err != nil {
		return nil, err
	}
	wire := appConfigWire{
		Model:          c.Model,
		Budget:         c.Budget,
		MCPServers:     c.MCPServers,
		Provider:       provider,
		Selection:      c.Selection,
		Appearance:     c.Appearance,
		UILanguage:     c.UILanguage,
		Permission:     c.Permission,
		Memory:         c.Memory,
		Notifications:  c.Notifications,
		Behavior:       c.Behavior,
		Terminal:       c.Terminal,
		Browser:        c.Browser,
		Preview:        c.Preview,
		Plugins:        c.Plugins,
		SkillOverrides: c.SkillOverrides,
		Shortcuts:      c.Shortcuts,
		WebSearch:      c.WebSearch,
		WebFetch:       c.WebFetch,
		Knowledge:      c.Knowledge,
		Voice:          c.Voice,
		Bots:           c.Bots,
	}
	return json.Marshal(wire)
}

// UnmarshalJSON 读盘。只**写**新 schema，但**读**时兼容旧的 providers 数组：
// 旧配置在内存里迁移成新结构，下次保存自动写成新格式。
//
// 为什么不能「读到旧格式就报错」：实测升级后 LoadConfig 失败，
// NewRuntime 回落 DefaultConfig，应用照常启动但模型/BaseURL 全是空的
// （CLI 打印 `Model:  | BaseURL: `），用户看到的是「应用突然不会说话」。
// 规范落在写盘侧即可；读盘侧必须让存量配置无损升级。
func (c *AppConfig) UnmarshalJSON(data []byte) error {
	type alias AppConfig
	aux := struct {
		*alias
		Provider        json.RawMessage `json:"provider"`
		LegacyProviders json.RawMessage `json:"providers"`
	}{alias: (*alias)(c)}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	switch {
	case len(aux.Provider) > 0 && !jsonNull(aux.Provider):
		providers, err := unmarshalProviderMap(aux.Provider)
		if err != nil {
			return err
		}
		c.Providers = providers
	case len(aux.LegacyProviders) > 0 && !jsonNull(aux.LegacyProviders):
		providers, err := unmarshalLegacyProviders(aux.LegacyProviders)
		if err != nil {
			return err
		}
		c.Providers = providers
	}
	return nil
}

// legacyProviderJSON / legacyModelJSON 是旧版 providers 数组的元素形状。
type legacyProviderJSON struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Logo     string            `json:"logo"`
	Protocol string            `json:"protocol"`
	BaseURL  string            `json:"baseUrl"`
	APIKey   string            `json:"apiKey"`
	Disabled bool              `json:"disabled"`
	Builtin  bool              `json:"builtin"`
	Models   []legacyModelJSON `json:"models"`
}

type legacyModelJSON struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	ContextWindow       int      `json:"contextWindow"`
	MaxOutputTokens     int      `json:"maxOutputTokens"`
	SupportsVision      bool     `json:"supportsVision"`
	SupportsImageOutput bool     `json:"supportsImageOutput"`
	ImageGeneration     bool     `json:"imageGeneration"`
	SupportsTools       bool     `json:"supportsTools"`
	ReasoningLevels     []string `json:"reasoningLevels"`
	// 旧版 schema 没有这两个字段；这里留着是为了让「旧版数组里恰好带了
	// reasoningMode / reasoningSource 的手改配置」也能迁移过来，不至于丢数据。
	ReasoningMode   string `json:"reasoningMode"`
	ReasoningSource string `json:"reasoningSource"`
	Disabled        bool   `json:"disabled"`
	// 用户级请求覆盖；旧配置没有这些字段，读入即零值。
	CustomHeaders      []CustomHeader `json:"customHeaders"`
	CustomBody         []CustomBody   `json:"customBody"`
	BuiltinTools       []string       `json:"builtinTools"`
	BuiltinToolDialect string         `json:"builtinToolDialect"`
}

// unmarshalLegacyProviders 把旧 providers 数组迁移成按 id 命名的 provider 列表。
//
// 空 id 或重复 id 的条目跳过（手改配置时才可能出现），与 EnsureProviders
// 的去重口径一致：保留第一条。
func unmarshalLegacyProviders(raw []byte) ([]ProviderConfig, error) {
	var legacy []legacyProviderJSON
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, fmt.Errorf("providers: %w", err)
	}
	out := make([]ProviderConfig, 0, len(legacy))
	seen := make(map[string]bool, len(legacy))
	for _, lp := range legacy {
		id := strings.TrimSpace(lp.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		p := ProviderConfig{
			ID:       id,
			Name:     lp.Name,
			Logo:     lp.Logo,
			Protocol: lp.Protocol,
			BaseURL:  lp.BaseURL,
			APIKey:   lp.APIKey,
			Disabled: lp.Disabled,
			Builtin:  lp.Builtin,
		}
		if len(lp.Models) > 0 {
			p.Models = make([]ModelSpec, 0, len(lp.Models))
			modelSeen := make(map[string]bool, len(lp.Models))
			for _, lm := range lp.Models {
				mid := strings.TrimSpace(lm.ID)
				if mid == "" || modelSeen[mid] {
					continue
				}
				modelSeen[mid] = true
				p.Models = append(p.Models, ModelSpec{
					ID:                  mid,
					Name:                lm.Name,
					ContextWindow:       lm.ContextWindow,
					MaxOutputTokens:     lm.MaxOutputTokens,
					SupportsVision:      lm.SupportsVision,
					SupportsImageOutput: lm.SupportsImageOutput,
					ImageGeneration:     lm.ImageGeneration,
					SupportsTools:       lm.SupportsTools,
					ReasoningLevels:     lm.ReasoningLevels,
					ReasoningMode:       lm.ReasoningMode,
					ReasoningSource:     lm.ReasoningSource,
					Disabled:            lm.Disabled,
					CustomHeaders:       ValidCustomHeaders(lm.CustomHeaders),
					CustomBody:          ValidCustomBody(lm.CustomBody),
					BuiltinTools:        lm.BuiltinTools,
					BuiltinToolDialect:  lm.BuiltinToolDialect,
				})
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// marshalProviderMap 按切片顺序写 provider 对象，保留 UI 的展示顺序。
func marshalProviderMap(providers []ProviderConfig) (json.RawMessage, error) {
	if len(providers) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	seen := make(map[string]bool, len(providers))
	for i, p := range providers {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			return nil, fmt.Errorf("provider #%d has an empty id", i)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate provider id %q", id)
		}
		seen[id] = true

		models, err := marshalModelMap(p.Models)
		if err != nil {
			return nil, fmt.Errorf("provider %q: %w", id, err)
		}
		key, err := json.Marshal(id)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(providerJSON{
			Name:     p.Name,
			Logo:     p.Logo,
			Protocol: p.Protocol,
			BaseURL:  p.BaseURL,
			APIKey:   p.APIKey,
			Enabled:  !p.Disabled,
			Builtin:  p.Builtin,
			Models:   models,
		})
		if err != nil {
			return nil, err
		}
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// marshalModelMap 按切片顺序写模型对象，保留模型的默认回退顺序。
func marshalModelMap(models []ModelSpec) (json.RawMessage, error) {
	if len(models) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	seen := make(map[string]bool, len(models))
	for i, m := range models {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			return nil, fmt.Errorf("model #%d has an empty id", i)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate model id %q", id)
		}
		seen[id] = true

		key, err := json.Marshal(id)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(modelJSON{
			Name:                m.Name,
			ContextWindow:       m.ContextWindow,
			MaxOutputTokens:     m.MaxOutputTokens,
			SupportsVision:      m.SupportsVision,
			SupportsImageOutput: m.SupportsImageOutput,
			ImageGeneration:     m.ImageGeneration,
			SupportsTools:       m.SupportsTools,
			ReasoningLevels:     m.ReasoningLevels,
			ReasoningMode:       m.ReasoningMode,
			ReasoningSource:     m.ReasoningSource,
			ReasoningMap:        m.ReasoningMap,
			Kind:                m.Kind,
			Enabled:             !m.Disabled,
			CustomHeaders:       m.CustomHeaders,
			CustomBody:          m.CustomBody,
			BuiltinTools:        m.BuiltinTools,
			BuiltinToolDialect:  m.BuiltinToolDialect,
		})
		if err != nil {
			return nil, err
		}
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// unmarshalProviderMap 用 token 流按磁盘顺序读取，保证 provider 顺序稳定。
func unmarshalProviderMap(raw []byte) ([]ProviderConfig, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf(`"provider" 必须是按 id 命名的对象`)
	}

	out := make([]ProviderConfig, 0, 8)
	seen := make(map[string]bool, 8)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		id, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf(`"provider" 的 key 必须是字符串`)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate provider id %q", id)
		}
		seen[id] = true

		var in providerJSONIn
		if err := dec.Decode(&in); err != nil {
			return nil, fmt.Errorf("provider %q: %w", id, err)
		}
		p := ProviderConfig{
			ID:       id,
			Name:     in.Name,
			Logo:     in.Logo,
			Protocol: in.Protocol,
			BaseURL:  in.BaseURL,
			APIKey:   in.APIKey,
			Disabled: in.Enabled != nil && !*in.Enabled,
			Builtin:  in.Builtin,
		}
		if len(in.Models) > 0 && !jsonNull(in.Models) {
			models, err := unmarshalModelMap(in.Models)
			if err != nil {
				return nil, fmt.Errorf("provider %q: %w", id, err)
			}
			p.Models = models
		}
		out = append(out, p)
	}
	if _, err := dec.Token(); err != nil { // 收尾的 '}'
		return nil, err
	}
	return out, nil
}

// unmarshalModelMap 用 token 流按磁盘顺序读取模型，模型 ID 来自 key。
func unmarshalModelMap(raw []byte) ([]ModelSpec, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf(`"models" 必须是按 id 命名的对象`)
	}

	out := make([]ModelSpec, 0, 8)
	seen := make(map[string]bool, 8)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		id, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf(`"models" 的 key 必须是字符串`)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate model id %q", id)
		}
		seen[id] = true

		var in modelJSONIn
		if err := dec.Decode(&in); err != nil {
			return nil, fmt.Errorf("model %q: %w", id, err)
		}
		out = append(out, ModelSpec{
			ID:                  id,
			Name:                in.Name,
			ContextWindow:       in.ContextWindow,
			MaxOutputTokens:     in.MaxOutputTokens,
			SupportsVision:      in.SupportsVision,
			SupportsImageOutput: in.SupportsImageOutput,
			ImageGeneration:     in.ImageGeneration,
			SupportsTools:       in.SupportsTools,
			ReasoningLevels:     in.ReasoningLevels,
			ReasoningMode:       in.ReasoningMode,
			ReasoningSource:     in.ReasoningSource,
			ReasoningMap:        in.ReasoningMap,
			Kind:                NormalizeModelKind(in.Kind),
			Disabled:            in.Enabled != nil && !*in.Enabled,
			CustomHeaders:       ValidCustomHeaders(in.CustomHeaders),
			CustomBody:          ValidCustomBody(in.CustomBody),
			BuiltinTools:        in.BuiltinTools,
			BuiltinToolDialect:  in.BuiltinToolDialect,
		})
	}
	if _, err := dec.Token(); err != nil { // 收尾的 '}'
		return nil, err
	}
	return out, nil
}

func jsonNull(raw []byte) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
