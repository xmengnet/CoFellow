package plugin

import "encoding/json"

// MCPServerConfig 描述一个 MCP 服务器启动配置
type MCPServerConfig struct {
	// Type 传输类型：stdio（默认）/ http / sse。
	// 真实插件里 http 型（如 crowdin）没有 command，走 URL 直连，由
	// internal/tools/mcp 的 Streamable HTTP / legacy SSE 客户端投影。
	Type    string            `json:"type,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	// Headers 用于远程 MCP 的鉴权头，值支持 ${user_config.*} / ${ENV} 展开。
	Headers map[string]string `json:"headers,omitempty"`
	// TimeoutMS 是远程建链与单次请求预算；<=0 使用内置默认值。
	TimeoutMS int `json:"timeoutMs,omitempty"`
	// ProtocolVersion 为空或 auto 时使用客户端默认协议版本。
	ProtocolVersion string `json:"protocolVersion,omitempty"`
	Cwd             string `json:"cwd,omitempty"`
}

// UserConfigItem 描述插件所需的用户配置项（API Key, URL, 端口等）
type UserConfigItem struct {
	Type        string `json:"type"` // string, number, boolean
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Default     any    `json:"default,omitempty"`
	Sensitive   bool   `json:"sensitive,omitempty"` // 是否为敏感凭证 (密码/Token)
	Required    bool   `json:"required,omitempty"`
}

// UISurface 插件声明的界面组件（纯 Go 单机版做降级展示处理）。
//
// 真实官方插件（documents / pdf / presentations / spreadsheets）的声明是
// `"ui": {"surfaces": [{"id", "title": {"zh-CN": …, "en-US": …}, "icon", "server", "resourceUri"}]}`；
// 早期生态也有 `"ui": [{"id","title","path"}]` 的数组形态，两种都要能解析。
type UISurface struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path,omitempty"`
	Icon  string `json:"icon,omitempty"`
	// Server 是该面板绑定的 MCP server 名；CoFellow 没有面板宿主，
	// 投影层据此跳过「只为面板服务」的 MCP，避免依赖 ZCode 桌面端。
	Server      string `json:"server,omitempty"`
	ResourceURI string `json:"resourceUri,omitempty"`
}

// UnmarshalJSON 兼容 title 既可能是字符串、也可能是多语言 map。
func (s *UISurface) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID          string          `json:"id"`
		Title       json.RawMessage `json:"title"`
		Path        string          `json:"path"`
		Icon        string          `json:"icon"`
		Server      string          `json:"server"`
		ResourceURI string          `json:"resourceUri"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.ID = raw.ID
	s.Path = raw.Path
	s.Icon = raw.Icon
	s.Server = raw.Server
	s.ResourceURI = raw.ResourceURI
	s.Title = parseLocalizedText(raw.Title)
	return nil
}

// parseLocalizedText 把「字符串或 {locale: text}」的字段归一化成单个展示文本。
// 取舍顺序：zh-CN → en-US / en → 任一非空值。
func parseLocalizedText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var literal string
	if err := json.Unmarshal(raw, &literal); err == nil {
		return literal
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	for _, key := range []string{"zh-CN", "zh_CN", "en-US", "en_US", "en"} {
		if v := m[key]; v != "" {
			return v
		}
	}
	for _, v := range m {
		if v != "" {
			return v
		}
	}
	return ""
}

// Manifest 统一插件清单定义，自动归一化 ZCode, Claude Code 与 Codex 插件
type Manifest struct {
	Name        string                     `json:"name"`
	Version     string                     `json:"version"`
	Description string                     `json:"description,omitempty"`
	Author      string                     `json:"author,omitempty"`
	Homepage    string                     `json:"homepage,omitempty"`
	Repository  string                     `json:"repository,omitempty"`
	Skills      []string                   `json:"skills,omitempty"`
	Commands    []string                   `json:"commands,omitempty"`
	MCPServers  map[string]MCPServerConfig `json:"mcpServers,omitempty"`
	UserConfig  map[string]UserConfigItem  `json:"userConfig,omitempty"`
	UISurfaces  []UISurface                `json:"ui,omitempty"`
	// Hooks 是清单内联的 hook 声明（原始事件表，由 plugin/hooks.go 归一化）。
	// 只读：不会写回用户的 ~/.cofellow/hooks.json。
	Hooks map[string][]PluginHookEntry `json:"-"`
	// Agents 是清单声明的子代理目录（相对插件根）；空时按 <install>/agents 自动探测。
	Agents []string       `json:"agents,omitempty"`
	Raw    map[string]any `json:"-"`
}

// StoreListing 商店展示元数据（图标、官网、示例提示词等）。
// 字段来源是真实 marketplace.json 条目（displayName / icon / category …），
// 以及插件包内 plugin.json 的 ui.surfaces 声明。
type StoreListing struct {
	DisplayName    string   `json:"displayName,omitempty"`
	Icon           string   `json:"icon,omitempty"` // 真实图标 URL（官方 CDN 或包内相对路径）
	Category       string   `json:"category,omitempty"`
	Homepage       string   `json:"homepage,omitempty"`
	Repository     string   `json:"repository,omitempty"`
	License        string   `json:"license,omitempty"`
	ExamplePrompts []string `json:"examplePrompts,omitempty"`

	// ComponentTypes 目录声明的组件类型（skill / mcp / ui …），来自条目本身。
	ComponentTypes []string `json:"componentTypes,omitempty"`
	// HasUISurface 插件清单声明了 ui.surfaces，安装并启用后可「打开」面板。
	HasUISurface bool `json:"hasUISurface,omitempty"`
}

// MarketplaceSourceType 市场源类型
type MarketplaceSourceType string

const (
	SourceTypeURL       MarketplaceSourceType = "url"
	SourceTypeGitHub    MarketplaceSourceType = "github"
	SourceTypeGit       MarketplaceSourceType = "git"
	SourceTypeDirectory MarketplaceSourceType = "directory"
	SourceTypeFile      MarketplaceSourceType = "file"
	// SourceTypeGitSubdir 仓库子目录源（Claude 生态 git-subdir 形态）。
	SourceTypeGitSubdir MarketplaceSourceType = "git-subdir"
	// SourceTypeRelative 相对市场仓库根的路径（如 "./plugins/agent-sdk-dev"）。
	SourceTypeRelative MarketplaceSourceType = "relative"
)

// MarketplaceSource 描述插件或市场的获取来源
type MarketplaceSource struct {
	Type        MarketplaceSourceType `json:"source"`
	URL         string                `json:"url,omitempty"`
	Repo        string                `json:"repo,omitempty"`        // 针对 github: "owner/repo"
	Ref         string                `json:"ref,omitempty"`         // 分支/Tag/commit
	Path        string                `json:"path,omitempty"`        // 子目录 (如 git-subdir) 或本地路径
	SparsePaths []string              `json:"sparsePaths,omitempty"` // 稀疏检出目录
	SHA256      string                `json:"sha256,omitempty"`      // 校验哈希
	// ArchiveType 产物形态（"zip" / "git-subdir" 等），来自真实目录条目的 source.type。
	ArchiveType string `json:"archiveType,omitempty"`
}

// MarketplaceEntry 市场目录中的一个插件条目。
// 字段对齐真实 marketplace.json：source 既可能是对象（url+zip / git-subdir），
// 也可能是字符串（"filesystem"，配合 cachePath 指向随包内置的插件根目录）。
type MarketplaceEntry struct {
	Name           string             `json:"name"`
	Category       string             `json:"category,omitempty"`
	Description    string             `json:"description,omitempty"`
	Version        string             `json:"version,omitempty"`
	Author         string             `json:"-"`
	Icon           string             `json:"icon,omitempty"`
	DisplayName    string             `json:"displayName,omitempty"`
	Source         *MarketplaceSource `json:"source,omitempty"`
	CachePath      string             `json:"cachePath,omitempty"` // source=filesystem 时的本地根目录
	ComponentTypes []string           `json:"componentTypes,omitempty"`
	Listing        *StoreListing      `json:"listing,omitempty"`
	Dependencies   []string           `json:"dependencies,omitempty"`
	// Tags 是商店关键词。解析时同时接受官方 ZCode 的 keywords 键
	// （见 parseCatalogEntry）：云端市场两种都写，官方目录只写 keywords。
	Tags           []string           `json:"tags,omitempty"`
	PublisherType  string             `json:"publisherType,omitempty"` // "official" | "community"
	Raw            json.RawMessage    `json:"-"`
}

// MarketplaceManifest 一个插件市场的 catalog.json 结构
type MarketplaceManifest struct {
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Featured    []string           `json:"featured,omitempty"` // 精选插件名称列表
	Plugins     []MarketplaceEntry `json:"plugins"`
}

// KnownMarketplaceRecord 记录在 known_marketplaces.json 中的已知市场源
type KnownMarketplaceRecord struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Source      MarketplaceSource `json:"source"`
	AddedAt     string            `json:"addedAt"`
	LastUpdated string            `json:"lastUpdated,omitempty"`
	PluginCount int               `json:"pluginCount"`
}

// InstalledPluginRecord 记录在 installed_plugins.json 中的已安装插件实体
type InstalledPluginRecord struct {
	ID          string            `json:"id"` // 格式: "<name>@<marketplace>"
	Name        string            `json:"name"`
	Marketplace string            `json:"marketplace"`
	Version     string            `json:"version"`
	InstallPath string            `json:"installPath"` // 本地解压或软链绝对路径
	InstalledAt string            `json:"installedAt"`
	UpdatedAt   string            `json:"updatedAt,omitempty"`
	Enabled     bool              `json:"enabled"`
	Scope       string            `json:"scope"`      // "user" 或 "workspace"
	SourceType  string            `json:"sourceType"` // "official-cdn", "github", "symlink", "copy"
	UserConfig  map[string]string `json:"userConfig,omitempty"`
}
