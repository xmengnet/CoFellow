package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 常量定义：标准插件清单路径约定。
//
// CoFellow 自己的清单目录是 .cofellow-plugin；其余三种（ZCode / Claude / Codex）
// 与根级 plugin.json 作为兼容格式继续识别，保证从原版生态导入的插件照常可用。
const (
	ManifestPathCoFellow = ".cofellow-plugin/plugin.json"
	ManifestPathZCode    = ".zcode-plugin/plugin.json"
	ManifestPathClaude   = ".claude-plugin/plugin.json"
	ManifestPathCodex    = ".codex-plugin/plugin.json"
	ManifestPathRoot     = "plugin.json"

	DefaultVersion = "0.0.0"
)

// rawManifest 用于弹性解析不同生态可能存在的字段类型差异
type rawManifest struct {
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Description string          `json:"description"`
	Author      any             `json:"author"` // 可能是 string 或 {"name": "..."}
	Homepage    string          `json:"homepage"`
	Repository  string          `json:"repository"`
	Skills      any             `json:"skills"`   // 可能是 string 或 []string
	Commands    any             `json:"commands"` // 可能是 string 或 []string
	Agents      any             `json:"agents"`   // 可能是 string 或 []string
	Hooks       json.RawMessage `json:"hooks"`
	MCPServers  json.RawMessage `json:"mcpServers"`
	UserConfig  json.RawMessage `json:"userConfig"`
	UI          json.RawMessage `json:"ui"`
}

// FindManifestFile 探测目录下的插件清单文件，返回绝对路径与清单格式规范
func FindManifestFile(pluginDir string) (path string, format string, err error) {
	candidates := []struct {
		rel    string
		format string
	}{
		// 自有格式优先：同一目录同时存在多份清单时，CoFellow 的清单说了算。
		{ManifestPathCoFellow, "cofellow"},
		{ManifestPathZCode, "zcode"},
		{ManifestPathClaude, "claude"},
		{ManifestPathCodex, "codex"},
		{ManifestPathRoot, "generic"},
	}

	for _, c := range candidates {
		fullPath := filepath.Join(pluginDir, filepath.FromSlash(c.rel))
		if info, statErr := os.Stat(fullPath); statErr == nil && !info.IsDir() {
			return fullPath, c.format, nil
		}
	}
	return "", "", fmt.Errorf("no valid plugin manifest found in %s", pluginDir)
}

// LoadManifestFromDir 自动探测并解析指定目录下的插件清单，同时自动合并 .mcp.json
func LoadManifestFromDir(pluginDir string) (*Manifest, error) {
	manifestPath, _, err := FindManifestFile(pluginDir)
	if err != nil {
		return nil, err
	}
	return LoadManifestFromFile(manifestPath, pluginDir)
}

// LoadManifestFromFile 从指定 JSON 清单文件路径读取插件定义，并关联插件根目录
func LoadManifestFromFile(manifestFile, pluginDir string) (*Manifest, error) {
	data, err := os.ReadFile(manifestFile)
	if err != nil {
		return nil, fmt.Errorf("read plugin manifest failed: %w", err)
	}

	var raw rawManifest
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse manifest json failed: %w", err)
	}

	name := strings.TrimSpace(raw.Name)
	if name == "" {
		// 若清单未声明 name，回退使用目录名
		name = filepath.Base(pluginDir)
	}

	version := strings.TrimSpace(raw.Version)
	if version == "" {
		version = DefaultVersion
	}

	m := &Manifest{
		Name:        name,
		Version:     version,
		Description: raw.Description,
		Homepage:    raw.Homepage,
		Repository:  raw.Repository,
		MCPServers:  make(map[string]MCPServerConfig),
		UserConfig:  make(map[string]UserConfigItem),
		Skills:      parseStringOrSlice(raw.Skills),
		Commands:    parseStringOrSlice(raw.Commands),
		Agents:      parseStringOrSlice(raw.Agents),
	}

	// 处理 Author (可能是字符串，也可能是对象)
	if raw.Author != nil {
		switch v := raw.Author.(type) {
		case string:
			m.Author = v
		case map[string]any:
			if authorName, ok := v["name"].(string); ok {
				m.Author = authorName
			}
		}
	}

	// 解析 userConfig
	if len(raw.UserConfig) > 0 {
		var ucfg map[string]UserConfigItem
		if err := json.Unmarshal(raw.UserConfig, &ucfg); err == nil {
			m.UserConfig = ucfg
		}
	}

	// 解析 UI surfaces：兼容 {"surfaces": [...]} 对象与 [...] 数组两种声明形态。
	if len(raw.UI) > 0 {
		m.UISurfaces = parseUISurfaces(raw.UI)
	}

	// 解析 mcpServers（若清单直接内联）
	if len(raw.MCPServers) > 0 {
		var servers map[string]MCPServerConfig
		if err := json.Unmarshal(raw.MCPServers, &servers); err == nil {
			for k, v := range servers {
				m.MCPServers[k] = v
			}
		}
	}

	// 解析内联 hooks（原始事件表，归一化在 plugin/hooks.go）。
	if len(raw.Hooks) > 0 {
		if parsed, err := parseHooksJSON(raw.Hooks); err == nil {
			m.Hooks = parsed
		}
	}

	// 自动检查并合并独立的 .mcp.json 或 mcp.json
	loadStandaloneMCPFiles(pluginDir, m)

	// 若未显式配置 agents 路径，且目录中存在 agents/ 子目录，默认加入 "agents"
	if len(m.Agents) == 0 {
		if stat, err := os.Stat(filepath.Join(pluginDir, "agents")); err == nil && stat.IsDir() {
			m.Agents = []string{"agents"}
		}
	}

	// 若未显式配置 skills 路径，且目录中存在 skills/ 子目录，默认加入 "skills"
	if len(m.Skills) == 0 {
		if stat, err := os.Stat(filepath.Join(pluginDir, "skills")); err == nil && stat.IsDir() {
			m.Skills = []string{"skills"}
		}
	}

	// 若未显式配置 commands 路径，且目录中存在 commands/ 子目录，默认加入 "commands"
	if len(m.Commands) == 0 {
		if stat, err := os.Stat(filepath.Join(pluginDir, "commands")); err == nil && stat.IsDir() {
			m.Commands = []string{"commands"}
		}
	}

	return m, nil
}

// parseUISurfaces 解析 ui 字段：真实官方插件用对象 {"surfaces": [...]}，
// 早期生态用扁平数组。对象形态解析失败时再按数组重试，避免只支持一种写法。
func parseUISurfaces(raw json.RawMessage) []UISurface {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "{") {
		var wrapper struct {
			Surfaces []UISurface `json:"surfaces"`
		}
		if err := json.Unmarshal(raw, &wrapper); err == nil {
			return wrapper.Surfaces
		}
		return nil
	}
	var surfaces []UISurface
	if err := json.Unmarshal(raw, &surfaces); err == nil {
		return surfaces
	}
	return nil
}

// loadStandaloneMCPFiles 检测并加载独立的 .mcp.json 或 mcp.json
func loadStandaloneMCPFiles(pluginDir string, m *Manifest) {
	mcpCandidates := []string{".mcp.json", "mcp.json"}
	for _, rel := range mcpCandidates {
		mcpPath := filepath.Join(pluginDir, rel)
		data, err := os.ReadFile(mcpPath)
		if err != nil {
			continue
		}

		// 尝试解析外层有 mcpServers 包装的结构
		var wrapper struct {
			MCPServers map[string]MCPServerConfig `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &wrapper); err == nil && len(wrapper.MCPServers) > 0 {
			for k, v := range wrapper.MCPServers {
				if _, exists := m.MCPServers[k]; !exists {
					m.MCPServers[k] = v
				}
			}
			return
		}

		// 尝试直接为 map[string]MCPServerConfig 的结构
		var direct map[string]MCPServerConfig
		if err := json.Unmarshal(data, &direct); err == nil && len(direct) > 0 {
			for k, v := range direct {
				if _, exists := m.MCPServers[k]; !exists {
					m.MCPServers[k] = v
				}
			}
			return
		}
	}
}

// parseStringOrSlice 弹性解析字段既可能是单个字符串、也可能是字符串切片
func parseStringOrSlice(val any) []string {
	if val == nil {
		return nil
	}
	switch v := val.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			return []string{trimmed}
		}
	case []any:
		res := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					res = append(res, trimmed)
				}
			}
		}
		return res
	case []string:
		return v
	}
	return nil
}

// ParseMarketplaceManifest 解析市场 Catalog JSON（支持官方和 Claude 市场规范）
func ParseMarketplaceManifest(data []byte) (*MarketplaceManifest, error) {
	var m MarketplaceManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("unmarshal marketplace manifest failed: %w", err)
	}
	return &m, nil
}

// ParseMarketplaceCatalog 解析真实 marketplace.json。
// 与 ParseMarketplaceManifest 的区别：真实目录把展示字段（displayName/icon/category）
// 直接放在条目顶层，source 既可能是对象也可能是字符串（"filesystem"），并可能带 cachePath。
func ParseMarketplaceCatalog(data []byte) (*MarketplaceManifest, error) {
	var raw struct {
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Featured    []string          `json:"featured"`
		Plugins     []json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("unmarshal marketplace catalog failed: %w", err)
	}

	catalog := &MarketplaceManifest{
		Name:        raw.Name,
		Description: raw.Description,
		Featured:    raw.Featured,
		Plugins:     make([]MarketplaceEntry, 0, len(raw.Plugins)),
	}

	for _, item := range raw.Plugins {
		entry, err := parseCatalogEntry(item)
		if err != nil {
			// 单条损坏不影响整份目录，跳过并继续
			continue
		}
		catalog.Plugins = append(catalog.Plugins, entry)
	}
	return catalog, nil
}

func parseCatalogEntry(data json.RawMessage) (MarketplaceEntry, error) {
	var env struct {
		Name           string          `json:"name"`
		Category       string          `json:"category"`
		Description    string          `json:"description"`
		Version        string          `json:"version"`
		Author         json.RawMessage `json:"author"`
		Icon           string          `json:"icon"`
		DisplayName    string          `json:"displayName"`
		Source         json.RawMessage `json:"source"`
		CachePath      string          `json:"cachePath"`
		ComponentTypes []string        `json:"componentTypes"`
		PublisherType  string          `json:"publisherType"`
		Keywords       []string        `json:"keywords"`
		Tags           []string        `json:"tags"`
		Listing        *StoreListing   `json:"listing"`
		Dependencies   []string        `json:"dependencies"`
		Homepage       string          `json:"homepage"`
		Repository     string          `json:"repository"`
		License        string          `json:"license"`
		ExamplePrompts []string        `json:"examplePrompts"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return MarketplaceEntry{}, err
	}
	if strings.TrimSpace(env.Name) == "" {
		return MarketplaceEntry{}, fmt.Errorf("catalog entry without name")
	}

	entry := MarketplaceEntry{
		Name:           env.Name,
		Category:       env.Category,
		Description:    env.Description,
		Version:        env.Version,
		Icon:           env.Icon,
		DisplayName:    env.DisplayName,
		CachePath:      env.CachePath,
		ComponentTypes: env.ComponentTypes,
		PublisherType:  env.PublisherType,
		Tags:           mergeTags(env.Tags, env.Keywords),
		Dependencies:   env.Dependencies,
		Listing:        env.Listing,
		Raw:            append(json.RawMessage(nil), data...),
	}
	entry.Author = parseAuthorName(env.Author)
	entry.Source = parseCatalogSource(env.Source)

	// 目录未提供 listing 时，用条目顶层字段补齐展示信息
	if entry.Listing == nil {
		entry.Listing = &StoreListing{}
	}
	if entry.Listing.DisplayName == "" {
		entry.Listing.DisplayName = entry.DisplayName
	}
	if entry.Listing.Icon == "" {
		entry.Listing.Icon = entry.Icon
	}
	if entry.Listing.Category == "" {
		entry.Listing.Category = entry.Category
	}
	if len(entry.Listing.ComponentTypes) == 0 {
		entry.Listing.ComponentTypes = entry.ComponentTypes
	}
	// 官方 ZCode 目录把 homepage/repository/license/examplePrompts 放在条目顶层，
	// 云端市场则写进 listing。两边都要能用：详情页只读 listing。
	if entry.Listing.Homepage == "" {
		entry.Listing.Homepage = env.Homepage
	}
	if entry.Listing.Repository == "" {
		entry.Listing.Repository = env.Repository
	}
	if entry.Listing.License == "" {
		entry.Listing.License = env.License
	}
	if len(entry.Listing.ExamplePrompts) == 0 {
		entry.Listing.ExamplePrompts = env.ExamplePrompts
	}
	for _, t := range entry.ComponentTypes {
		if t == "ui" {
			entry.Listing.HasUISurface = true
		}
	}

	return entry, nil
}

func parseAuthorName(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var name string
	if err := json.Unmarshal(raw, &name); err == nil {
		return name
	}
	var obj struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Name
	}
	return ""
}

// parseCatalogSource 解析 source：既支持对象（url+zip / git-subdir / github …），
// 也支持字符串形式的 "filesystem"（内置插件，配合 cachePath 使用）。
func parseCatalogSource(raw json.RawMessage) *MarketplaceSource {
	if len(raw) == 0 {
		return nil
	}

	var literal string
	if err := json.Unmarshal(raw, &literal); err == nil {
		switch {
		case literal == "":
			return nil
		case strings.HasPrefix(literal, "./") || strings.HasPrefix(literal, "../"):
			// 相对市场仓库根的插件目录
			return &MarketplaceSource{Type: SourceTypeRelative, Path: literal}
		default:
			return &MarketplaceSource{Type: MarketplaceSourceType(literal)}
		}
	}

	var obj struct {
		Source   string `json:"source"`
		Type     string `json:"type"` // zip / git-subdir 等产物类型
		URL      string `json:"url"`
		Repo     string `json:"repo"`
		Ref      string `json:"ref"`
		Path     string `json:"path"`
		SHA256   string `json:"sha256"`
		Revision string `json:"revision"`
		Sha      string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	src := &MarketplaceSource{
		Type:   MarketplaceSourceType(obj.Source),
		URL:    obj.URL,
		Repo:   obj.Repo,
		Ref:    obj.Ref,
		Path:   obj.Path,
		SHA256: obj.SHA256,
	}
	if src.Ref == "" {
		src.Ref = obj.Revision
	}
	// Claude 生态用 sha 固定提交（如 git-subdir），与 ref 同为版本锚点。
	if src.Ref == "" {
		src.Ref = obj.Sha
	}
	// url + type=zip：记下产物形态，安装时据此选择解压方式
	if obj.Type != "" && src.Type == SourceTypeURL {
		src.ArchiveType = obj.Type
	}
	return src
}

// mergeTags 合并 tags 与 keywords 两路关键词，去空、去重并保持首次出现顺序。
//
// 两个键同时存在是刻意的：官方 ZCode 目录只写 keywords，我们导出的云端市场
// 为了兼容两端两种都写。合并时去重，否则详情页会把同一标签画两遍。
func mergeTags(groups ...[]string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, group := range groups {
		for _, tag := range group {
			tag = strings.TrimSpace(tag)
			if tag == "" || seen[tag] {
				continue
			}
			seen[tag] = true
			out = append(out, tag)
		}
	}
	return out
}
