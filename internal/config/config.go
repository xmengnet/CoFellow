package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// MCPServerConfig 外部 MCP 插件配置
type MCPServerConfig struct {
	Command  string            `json:"command"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
}

// ModelConfig 模型推理连接配置（由供应商 + 模型选择解析而来）
type ModelConfig struct {
	BaseURL     string  `json:"baseUrl"`
	APIKey      string  `json:"apiKey"`
	ModelName   string  `json:"modelName"`
	Temperature float32 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"maxTokens,omitempty"`
	// Protocol 显式指定协议（"openai" / "anthropic"），为空时按 URL 与模型名推断。
	Protocol string `json:"protocol,omitempty"`
	// ContextWindow / MaxOutputTokens / SupportsVision 来自模型目录元数据。
	ContextWindow   int      `json:"contextWindow,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	SupportsVision  bool     `json:"supportsVision,omitempty"`
	SupportsTools   bool     `json:"supportsTools,omitempty"`
	ReasoningLevels []string `json:"reasoningLevels,omitempty"`
	ReasoningLevel  string   `json:"reasoningLevel,omitempty"`
}

// BudgetConfig 上下文预算与截断配置
type BudgetConfig struct {
	MaxContextTokens    int `json:"maxContextTokens"`
	KeepRecentToolTurns int `json:"keepRecentToolTurns"`
	// MaxSteps 单轮最多模型步数。0 表示使用默认值（40），旧配置无需迁移。
	MaxSteps int `json:"maxSteps,omitempty"`
}

// PermissionRule 单条权限规则：工具名 + 可选匹配模式 + 动作。
// Pattern 语义由工具决定：bash 按命令前缀匹配，文件工具按路径 glob 匹配。
type PermissionRule struct {
	Tool    string `json:"tool"`
	Pattern string `json:"pattern,omitempty"`
	Action  string `json:"action"` // allow | ask | deny
}

// PermissionConfig 权限模式与规则（持久化在 ~/.cofellow/config.json）。
// 旧配置没有该字段时按 guarded 处理。
type PermissionConfig struct {
	Mode            string           `json:"mode,omitempty"` // yolo | guarded | build | edit | plan
	Allow           []PermissionRule `json:"allow,omitempty"`
	Ask             []PermissionRule `json:"ask,omitempty"`
	Deny            []PermissionRule `json:"deny,omitempty"`
	DisallowedTools []string         `json:"disallowedTools,omitempty"`
}

// 权限模式常量与默认值。字符串与 core/permission 保持一致，避免 config 依赖内核包。
const (
	PermissionModeYolo    = "yolo"
	PermissionModeGuarded = "guarded"
	PermissionModeBuild   = "build"
	PermissionModeEdit    = "edit"
	PermissionModePlan    = "plan"

	DefaultPermissionMode = PermissionModeGuarded
)

// Normalize 把空值/未知模式收敛到默认值，并丢弃动作非法的规则。
func (p *PermissionConfig) Normalize() {
	switch p.Mode {
	case PermissionModeYolo, PermissionModeGuarded, PermissionModeBuild, PermissionModeEdit, PermissionModePlan:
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
	UIScale         int    `json:"uiScale,omitempty"`
	ChatFontSize    int    `json:"chatFontSize,omitempty"` // 会话正文字号 (px)
	CodeFontSize    int    `json:"codeFontSize,omitempty"` // 代码字号 (px)
	CodeThemeLight  string `json:"codeThemeLight,omitempty"`
	CodeThemeDark   string `json:"codeThemeDark,omitempty"`
	ShowLineNumbers bool   `json:"showLineNumbers,omitempty"`
	WrapCodeLines   bool   `json:"wrapCodeLines,omitempty"`
}

// DefaultAppearance 默认外观：跟随系统、14px 正文、12px 代码、GitHub 亮/暗代码色。
func DefaultAppearance() AppearanceConfig {
	return AppearanceConfig{
		ThemeMode:      ThemeModeSystem,
		UIScale:        100,
		ChatFontSize:   14,
		CodeFontSize:   12,
		CodeThemeLight: CodeThemeGitHubLight,
		CodeThemeDark:  CodeThemeGitHubDark,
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
	a.CodeThemeLight = normalizeCodeTheme(a.CodeThemeLight, CodeThemeGitHubLight)
	a.CodeThemeDark = normalizeCodeTheme(a.CodeThemeDark, CodeThemeGitHubDark)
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

// AppConfig 应用全局配置实体
type AppConfig struct {
	Model      ModelConfig                `json:"model"`
	Budget     BudgetConfig               `json:"budget"`
	MCPServers map[string]MCPServerConfig `json:"mcpServers,omitempty"`
	// Providers 用户已添加的供应商（内置目录条目也在其中，可禁用）。
	Providers []ProviderConfig `json:"providers,omitempty"`
	// Selection 当前生效的供应商 + 模型 + 思考档位。
	Selection Selection `json:"selection,omitempty"`
	// Appearance 外观偏好（主题/字号/代码高亮），与模型配置一起原子持久化。
	Appearance AppearanceConfig `json:"appearance,omitempty"`
	// Permission 权限模式与规则；旧配置缺失时按 guarded 处理。
	Permission PermissionConfig `json:"permission,omitempty"`
	// Memory 记忆开关；旧配置缺失时按开启处理。
	Memory MemoryConfig `json:"memory,omitempty"`
}

// MemoryEnabled 返回记忆开关状态（缺失字段按开启处理）。
func (c *AppConfig) MemoryEnabled() bool {
	if c == nil {
		return true
	}
	return c.Memory.IsEnabled()
}

// DefaultConfig 生成默认基础配置。
// 首次运行即带上内置供应商目录，并把选择指向 DeepSeek 默认模型。
func DefaultConfig() *AppConfig {
	return &AppConfig{
		Model: ModelConfig{
			BaseURL:     "https://api.deepseek.com/v1",
			APIKey:      "",
			ModelName:   "deepseek-chat",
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
		Selection: Selection{
			ProviderID: "deepseek",
			ModelID:    "deepseek-chat",
		},
		Appearance: DefaultAppearance(),
		Permission: PermissionConfig{Mode: DefaultPermissionMode},
		Memory:     MemoryConfig{Enabled: boolPtr(true)},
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
func LoadConfig() (*AppConfig, error) {
	cfg := DefaultConfig()

	path := ConfigFilePath()
	data, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(data, cfg)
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

// SaveConfig 原子持久化配置到 ~/.cofellow/config.json
//
// 安全：配置里含 API Key，落盘必须是 0600。CreateTemp 默认就是 0600，
// 这里再显式 chmod 一次，避免 umask 或平台差异把临时文件放成可读。
func SaveConfig(cfg *AppConfig) error {
	if err := EnsureDirectories(); err != nil {
		return err
	}

	// 保存前把供应商选择同步到运行时 ModelConfig，保证磁盘上永远是自洽的一份配置。
	if resolved, ok := cfg.ResolveSelection(); ok {
		cfg.Model = resolved
	}
	// 外观偏好同样收敛后再写，防止把非法值持久化。
	cfg.Appearance.Normalize()
	// 权限模式与规则同样收敛后再写。
	cfg.Permission.Normalize()
	// 记忆开关同样收敛后再写，保证磁盘上永远是显式布尔值。
	cfg.Memory.Normalize()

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
