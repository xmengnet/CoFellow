package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"zcode-go/internal/config"
)

const (
	KnownMarketplacesFile = "known_marketplaces.json"
	InstalledPluginsFile  = "installed_plugins.json"

	OfficialMarketplaceID = "zcode-plugins-official"
	ClaudeMarketplaceID   = "claude-plugins-official"

	OfficialMarketplaceCDNURL = "https://cdn-zcode.z.ai/zcode/official-plugin/marketplace.json"
	ClaudeMarketplaceGitHub   = "anthropics/claude-plugins-official"
)

// Store 负责插件市场与已安装插件的元数据持久化
type Store struct {
	mu        sync.RWMutex
	baseDir   string
	knownPath string
	instPath  string
}

// DefaultPluginsDir 获取插件系统的存储根目录。
//
// 优先级：
//  1. COFELLOW_PLUGIN_DIR 显式指定（测试与高级用户）；
//  2. 已存在的 ZCode 原版插件存储 ~/.zcode/cli/plugins —— 直接复用真实市场目录、
//     内置插件缓存与已安装记录，避免出现「列表里有插件但一个都跑不起来」的假数据；
//  3. 回退到自有目录 ~/.cofellow/plugins。
func DefaultPluginsDir() string {
	if dir := os.Getenv("COFELLOW_PLUGIN_DIR"); dir != "" {
		return filepath.Clean(dir)
	}
	if zcodeRoot := ZCodePluginStorageRoot(); zcodeRoot != "" {
		return zcodeRoot
	}
	return filepath.Join(config.AppHome(), "plugins")
}

// ZCodePluginStorageRoot 探测原版 ZCode CLI 的插件存储根目录（<root>/cli/plugins）。
// 只做存在性探测，不创建任何目录；不存在时返回空串。
func ZCodePluginStorageRoot() string {
	candidates := make([]string, 0, 2)
	if root := os.Getenv("ZCODE_STORAGE_ROOT"); root != "" {
		candidates = append(candidates, filepath.Join(root, "cli", "plugins"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".zcode", "cli", "plugins"))
	}
	for _, dir := range candidates {
		if stat, err := os.Stat(filepath.Join(dir, "marketplaces")); err == nil && stat.IsDir() {
			return dir
		}
	}
	return ""
}

// NewStore 创建插件存储管理器实例
func NewStore(baseDir string) *Store {
	if baseDir == "" {
		baseDir = DefaultPluginsDir()
	}
	return &Store{
		baseDir:   baseDir,
		knownPath: filepath.Join(baseDir, KnownMarketplacesFile),
		instPath:  filepath.Join(baseDir, InstalledPluginsFile),
	}
}

// BaseDir 返回基础存储路径
func (s *Store) BaseDir() string {
	return s.baseDir
}

// CacheDir 返回指定插件版本的只读安装缓存路径
func (s *Store) CacheDir(marketplace, plugin, version string) string {
	return filepath.Join(s.baseDir, "cache", marketplace, plugin, version)
}

// DataDir 返回指定插件的持久化数据路径
func (s *Store) DataDir(pluginID string) string {
	return filepath.Join(s.baseDir, "data", pluginID)
}

// EnsureDirectories 初始化必需的基础子目录与默认市场记录
func (s *Store) EnsureDirectories() error {
	dirs := []string{
		s.baseDir,
		filepath.Join(s.baseDir, "marketplaces"),
		filepath.Join(s.baseDir, "cache"),
		filepath.Join(s.baseDir, "data"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			return fmt.Errorf("create directory %s failed: %w", d, err)
		}
	}

	return s.EnsureDefaultMarketplaces()
}

// EnsureDefaultMarketplaces 确保默认官方市场（ZCode 官方 CDN 与 Claude 官方）存在
func (s *Store) EnsureDefaultMarketplaces() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadKnownMarketplacesLocked()
	existing := make(map[string]bool)
	for _, r := range records {
		existing[r.ID] = true
	}

	now := time.Now().UTC().Format(time.RFC3339)
	changed := false

	// 1. ZCode 官方市场 (CDN)
	if !existing[OfficialMarketplaceID] {
		records = append(records, KnownMarketplaceRecord{
			ID:          OfficialMarketplaceID,
			Name:        "ZCode Official Marketplace",
			Description: "Built-in and CDN verified official plugins for CoFellow/ZCode",
			Source: MarketplaceSource{
				Type: SourceTypeURL,
				URL:  OfficialMarketplaceCDNURL,
			},
			AddedAt: now,
		})
		changed = true
	}

	// 2. Claude Code 官方市场
	if !existing[ClaudeMarketplaceID] {
		records = append(records, KnownMarketplaceRecord{
			ID:          ClaudeMarketplaceID,
			Name:        "Claude Official Plugins",
			Description: "Directory of popular Claude Code extensions and MCP integrations",
			Source: MarketplaceSource{
				Type: SourceTypeGitHub,
				Repo: ClaudeMarketplaceGitHub,
			},
			AddedAt: now,
		})
		changed = true
	}

	if changed {
		return s.saveKnownMarketplacesLocked(records)
	}
	return nil
}

// ListMarketplaces 获取当前所有已知市场列表
func (s *Store) ListMarketplaces() []KnownMarketplaceRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadKnownMarketplacesLocked()
}

// AddMarketplace 添加一个新市场源
func (s *Store) AddMarketplace(record KnownMarketplaceRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadKnownMarketplacesLocked()
	for i, r := range records {
		if r.ID == record.ID {
			records[i] = record
			return s.saveKnownMarketplacesLocked(records)
		}
	}

	if record.AddedAt == "" {
		record.AddedAt = time.Now().UTC().Format(time.RFC3339)
	}
	records = append(records, record)
	return s.saveKnownMarketplacesLocked(records)
}

// RemoveMarketplace 移除指定的市场源
func (s *Store) RemoveMarketplace(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadKnownMarketplacesLocked()
	filtered := make([]KnownMarketplaceRecord, 0, len(records))
	for _, r := range records {
		if r.ID != id {
			filtered = append(filtered, r)
		}
	}
	return s.saveKnownMarketplacesLocked(filtered)
}

// SaveMarketplaceCatalog 缓存指定市场的 catalog.json 快照
func (s *Store) SaveMarketplaceCatalog(marketplaceID string, manifest *MarketplaceManifest) error {
	dir := filepath.Join(s.baseDir, "marketplaces", marketplaceID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}

	dest := filepath.Join(dir, "marketplace.json")
	return atomicWriteFile(dest, data)
}

// LoadMarketplaceCatalog 读取缓存的指定市场 catalog 快照。
// 真实 ZCode 目录把展示字段放在条目顶层、source 可为字符串，用 ParseMarketplaceCatalog 归一化。
func (s *Store) LoadMarketplaceCatalog(marketplaceID string) (*MarketplaceManifest, error) {
	dest := filepath.Join(s.baseDir, "marketplaces", marketplaceID, "marketplace.json")
	data, err := os.ReadFile(dest)
	if err != nil {
		return nil, err
	}
	return ParseMarketplaceCatalog(data)
}

// ListInstalled 获取所有已安装插件列表
func (s *Store) ListInstalled() []InstalledPluginRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadInstalledPluginsLocked()
}

// GetInstalled 获取指定 ID 的已安装插件
func (s *Store) GetInstalled(id string) (*InstalledPluginRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.loadInstalledPluginsLocked() {
		if item.ID == id {
			c := item
			return &c, true
		}
	}
	return nil, false
}

// SaveInstalled 保存或更新已安装插件实体
func (s *Store) SaveInstalled(record *InstalledPluginRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadInstalledPluginsLocked()
	found := false
	now := time.Now().UTC().Format(time.RFC3339)

	for i, r := range records {
		if r.ID == record.ID {
			record.UpdatedAt = now
			records[i] = *record
			found = true
			break
		}
	}

	if !found {
		if record.InstalledAt == "" {
			record.InstalledAt = now
		}
		records = append(records, *record)
	}

	return s.saveInstalledPluginsLocked(records)
}

// RemoveInstalled 移除已安装记录（默认不清除 data 目录）
func (s *Store) RemoveInstalled(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadInstalledPluginsLocked()
	filtered := make([]InstalledPluginRecord, 0, len(records))
	for _, r := range records {
		if r.ID != id {
			filtered = append(filtered, r)
		}
	}
	return s.saveInstalledPluginsLocked(filtered)
}

// SetPluginEnabled 切换插件的启用/禁用状态
func (s *Store) SetPluginEnabled(id string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadInstalledPluginsLocked()
	for i, r := range records {
		if r.ID == id {
			records[i].Enabled = enabled
			records[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			return s.saveInstalledPluginsLocked(records)
		}
	}

	// 内置插件没有安装记录：停用它时必须补一条记录，否则下次读盘会被
	// DefaultEnabledOfficialPlugins 的默认值重新拉起来。
	record, ok := s.builtinRecordLocked(id)
	if !ok {
		return fmt.Errorf("plugin %s not found", id)
	}
	record.Enabled = enabled
	record.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	records = append(records, *record)
	return s.saveInstalledPluginsLocked(records)
}

// builtinRecordLocked 在官方目录里按 "<name>@<marketplace>" 查找内置插件并构造安装记录。
func (s *Store) builtinRecordLocked(id string) (*InstalledPluginRecord, bool) {
	name, marketplace, ok := strings.Cut(id, "@")
	if !ok {
		return nil, false
	}
	for _, known := range s.loadKnownMarketplacesLocked() {
		if known.ID != marketplace {
			continue
		}
		catalogPath := filepath.Join(s.baseDir, "marketplaces", known.ID, "marketplace.json")
		data, err := os.ReadFile(catalogPath)
		if err != nil {
			continue
		}
		catalog, err := ParseMarketplaceCatalog(data)
		if err != nil {
			continue
		}
		for _, entry := range catalog.Plugins {
			if entry.Name != name || entry.CachePath == "" {
				continue
			}
			return &InstalledPluginRecord{
				ID:          id,
				Name:        entry.Name,
				Marketplace: known.ID,
				Version:     entry.Version,
				InstallPath: entry.CachePath,
				InstalledAt: time.Now().UTC().Format(time.RFC3339),
				Scope:       "user",
				SourceType:  "builtin",
			}, true
		}
	}
	return nil, false
}

// SetPluginUserConfig 更新插件的用户配置。
//
// 内置插件默认不在 installed_plugins.json 里，直接返回 not found 会让「配置」
// 按钮对随应用分发的插件永远失败。这里与 SetPluginEnabled 保持一致：缺记录时
// 先按目录里的内置插件补一条，且必须继承当前的启用态，否则保存配置会把一个
// 默认启用的内置插件意外变成停用。
func (s *Store) SetPluginUserConfig(id string, cfg map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC().Format(time.RFC3339)
	records := s.loadInstalledPluginsLocked()
	for i, r := range records {
		if r.ID == id {
			records[i].UserConfig = cfg
			records[i].UpdatedAt = now
			return s.saveInstalledPluginsLocked(records)
		}
	}

	record, ok := s.builtinRecordLocked(id)
	if !ok {
		return fmt.Errorf("plugin %s not found", id)
	}
	record.UserConfig = cfg
	record.Enabled = s.builtinEnabledLocked(record)
	record.UpdatedAt = now
	records = append(records, *record)
	return s.saveInstalledPluginsLocked(records)
}

// builtinEnabledLocked 复刻 EffectivePlugins 的启用态判定：
// 显式 enabledPlugins 优先，其次官方内置插件的默认启用集合。
func (s *Store) builtinEnabledLocked(record *InstalledPluginRecord) bool {
	if state, ok := s.loadEnabledPluginsLocked()[record.ID]; ok {
		return state
	}
	if record.Marketplace == OfficialMarketplaceID {
		return DefaultEnabledOfficialPlugins[record.Name]
	}
	return false
}

// --- 内部持久化操作 ---

type knownMarketplacesFileFormat struct {
	Marketplaces []KnownMarketplaceRecord `json:"marketplaces"`
}

type installedPluginsFileFormat struct {
	Version int                     `json:"version"`
	Plugins []InstalledPluginRecord `json:"plugins"`
}

func (s *Store) loadKnownMarketplacesLocked() []KnownMarketplaceRecord {
	data, err := os.ReadFile(s.knownPath)
	if err != nil {
		return nil
	}
	var f knownMarketplacesFileFormat
	if err := json.Unmarshal(data, &f); err == nil {
		return f.Marketplaces
	}
	return nil
}

func (s *Store) saveKnownMarketplacesLocked(records []KnownMarketplaceRecord) error {
	f := knownMarketplacesFileFormat{Marketplaces: records}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.knownPath, data)
}

func (s *Store) loadInstalledPluginsLocked() []InstalledPluginRecord {
	data, err := os.ReadFile(s.instPath)
	if err != nil {
		return nil
	}
	var f installedPluginsFileFormat
	if err := json.Unmarshal(data, &f); err != nil {
		return nil
	}

	// 真实 installed_plugins.json 不写 enabled，启用状态在 <root>/config.json 的
	// plugins.enabledPlugins 里。两边合并后 UI 才能显示正确的开关态。
	enabled := s.loadEnabledPluginsLocked()
	for i := range f.Plugins {
		if state, ok := enabled[f.Plugins[i].ID]; ok {
			f.Plugins[i].Enabled = state
		}
	}
	return f.Plugins
}

// loadEnabledPluginsLocked 读取 ZCode config.json 中的 plugins.enabledPlugins。
func (s *Store) loadEnabledPluginsLocked() map[string]bool {
	// config.json 与 plugins 目录同级（<storageRoot>/plugins → <storageRoot>/config.json）
	configPath := filepath.Join(filepath.Dir(s.baseDir), "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil
	}
	var cfg struct {
		Plugins struct {
			EnabledPlugins map[string]bool `json:"enabledPlugins"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil
	}
	return cfg.Plugins.EnabledPlugins
}

// SetPluginEnabledPersistent 同时更新 installed_plugins.json 与 config.json 的
// enabledPlugins，保证与原版 ZCode 的启用态存储保持一致。
func (s *Store) SetPluginEnabledPersistent(id string, enabled bool) error {
	if err := s.SetPluginEnabled(id, enabled); err != nil {
		return err
	}

	configPath := filepath.Join(filepath.Dir(s.baseDir), "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		// 没有 config.json 时不算错误：启用态已写入 installed_plugins.json
		return nil
	}

	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil
	}
	pluginsSection, _ := cfg["plugins"].(map[string]any)
	if pluginsSection == nil {
		pluginsSection = map[string]any{}
		cfg["plugins"] = pluginsSection
	}
	enabledMap, _ := pluginsSection["enabledPlugins"].(map[string]any)
	if enabledMap == nil {
		enabledMap = map[string]any{}
		pluginsSection["enabledPlugins"] = enabledMap
	}
	// 显式写入布尔值：内置插件的「默认启用」只在 key 缺失时生效，
	// 若停用时直接删 key，下次启动又会被默认值拉起来。
	enabledMap[id] = enabled

	encoded, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(configPath, encoded)
}

func (s *Store) saveInstalledPluginsLocked(records []InstalledPluginRecord) error {
	f := installedPluginsFileFormat{Version: 1, Plugins: records}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.instPath, data)
}

func atomicWriteFile(filePath string, data []byte) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	return os.Rename(tmpName, filePath)
}

// LoadAllCatalogs 读取所有已知市场目录，按 known_marketplaces.json 顺序返回。
// 单个市场目录缺失（例如尚未刷新过）时跳过，不影响其它市场。
func (s *Store) LoadAllCatalogs() []MarketplaceCatalog {
	records := s.ListMarketplaces()
	catalogs := make([]MarketplaceCatalog, 0, len(records))
	for _, record := range records {
		catalog, err := s.LoadMarketplaceCatalog(record.ID)
		if err != nil || catalog == nil {
			continue
		}
		catalogs = append(catalogs, MarketplaceCatalog{
			ID:      record.ID,
			Name:    record.Name,
			Catalog: catalog,
		})
	}
	return catalogs
}

// MarketplaceCatalog 一个已装载的市场目录
type MarketplaceCatalog struct {
	ID      string
	Name    string
	Catalog *MarketplaceManifest
}
