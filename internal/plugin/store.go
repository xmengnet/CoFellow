package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/config"
)

const (
	KnownMarketplacesFile = "known_marketplaces.json"
	InstalledPluginsFile  = "installed_plugins.json"
	// EnabledPluginsFile 是 CoFellow 自己的启用态存储。
	//
	// 为什么不再写 config.json：原版 ZCode 的启用态在 ~/.zcode/cli/config.json，
	// 而 CoFellow 的 config.json 由设置页频繁整体重写（未知字段会被丢弃），
	// 两边都不适合作为插件开关的落盘点。
	EnabledPluginsFile = "enabled_plugins.json"
	// WorkspaceOverridesFile 是项目级启停覆盖。
	//
	// 插件包、缓存、安装记录始终是本机一份；项目只覆盖 enabled 值。
	// 选择用户私有文件而不是项目内配置，避免往用户仓库写文件。
	WorkspaceOverridesFile = "workspace_plugin_overrides.json"

	OfficialMarketplaceID = "zcode-plugins-official"
	ClaudeMarketplaceID   = "claude-plugins-official"

	OfficialMarketplaceCDNURL = "https://cdn-zcode.z.ai/zcode/official-plugin/marketplace.json"
	ClaudeMarketplaceGitHub   = "anthropics/claude-plugins-official"
)

// CoFellow 云端官方市场：插件随市场独立更新，不再绑定客户端发版。
//
// 域名 cofellow.your-domain.example 尚未解析时先指向 GitHub Pages；DNS 与 CNAME 就绪后
// 只改这里（以及市场产物里的下载地址）即可，市场 ID 不变，不影响已登记用户。
const (
	CloudMarketplaceID  = "cofellow-official"
	CloudMarketplaceURL = "https://xmengnet.github.io/cofellow-marketplace/plugins/marketplace.json"
)

// OfficialMarketplacePriority 返回可信官方来源的优先级（越小越优先），
// 非官方来源返回 -1。
//
// 同一插件可能同时出现在云端、ZCode 兼容源与内置快照里：它们共享发布者，
// 商店只展示优先级最高的一条，避免同名重复与「装了两份」。
func OfficialMarketplacePriority(id string) int {
	switch id {
	case CloudMarketplaceID:
		return 0
	case OfficialMarketplaceID:
		return 1
	case BuiltinMarketplaceID:
		return 2
	default:
		return -1
	}
}

// IsTrustedOfficialMarketplace 报告市场是否属于同一个官方发布者的分发通道。
func IsTrustedOfficialMarketplace(id string) bool {
	return OfficialMarketplacePriority(id) >= 0
}

// IsProtectedMarketplace 报告市场源是否随应用分发、不允许用户删除。
// CoFellow 官方市场、云端市场与 ZCode 兼容源都是内置事实来源，删掉会直接让商店失去内容。
func IsProtectedMarketplace(id string) bool {
	return IsTrustedOfficialMarketplace(id)
}

// Store 负责插件市场与已安装插件的元数据持久化。
//
// 目录分两类：
//   - baseDir：CoFellow 自己的可写目录（known_marketplaces / installed_plugins /
//     enabled_plugins / cache / data 都写这里）；
//   - sharedDir：原版 ZCode CLI 的插件目录，**只读**复用其市场目录快照与内置插件缓存。
//
// 分开的原因：此前一旦检测到 ~/.zcode/cli/plugins 就把 baseDir 指向它，
// 启停插件会直接改写原版 ZCode 的 config.json 与 installed_plugins.json，
// 原版的默认启用表（如 browser-use: true）又会反向污染 CoFellow。
type Store struct {
	mu          sync.RWMutex
	baseDir     string
	sharedDir   string // 空表示没有可只读复用的外部目录
	knownPath   string
	instPath    string
	enabledPath string
	// workspaceOverridesPath 是项目级启停覆盖文件（用户私有）。
	workspaceOverridesPath string
}

// DefaultPluginsDir 返回 CoFellow 自己的插件状态目录。
//
// 优先级：COFELLOW_PLUGIN_DIR（测试与高级用户）→ 自有目录 ~/.cofellow/plugins。
// 原版 ZCode 的 ~/.zcode/cli/plugins 不再作为基目录，只作为只读来源（见 SharedPluginsDir）。
func DefaultPluginsDir() string {
	if dir := os.Getenv("COFELLOW_PLUGIN_DIR"); dir != "" {
		return filepath.Clean(dir)
	}
	return filepath.Join(config.AppHome(), "plugins")
}

// SharedPluginsDir 返回可只读复用的原版 ZCode 插件目录；没有则返回空串。
// 显式设置 COFELLOW_PLUGIN_DIR 时视为完全隔离，不共享。
func SharedPluginsDir() string {
	if os.Getenv("COFELLOW_PLUGIN_DIR") != "" {
		return ""
	}
	root := ZCodePluginStorageRoot()
	if root == "" {
		return ""
	}
	if filepath.Clean(root) == filepath.Clean(DefaultPluginsDir()) {
		return ""
	}
	return root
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

// NewStore 创建插件存储管理器实例。
// baseDir 为空时使用 DefaultPluginsDir；sharedDir 由 SharedPluginsDir 自动填充。
func NewStore(baseDir string) *Store {
	if baseDir == "" {
		baseDir = DefaultPluginsDir()
	}
	s := &Store{
		baseDir:                baseDir,
		sharedDir:              SharedPluginsDir(),
		knownPath:              filepath.Join(baseDir, KnownMarketplacesFile),
		instPath:               filepath.Join(baseDir, InstalledPluginsFile),
		enabledPath:            filepath.Join(baseDir, EnabledPluginsFile),
		workspaceOverridesPath: filepath.Join(baseDir, WorkspaceOverridesFile),
	}
	return s
}

// BaseDir 返回基础存储路径
func (s *Store) BaseDir() string {
	return s.baseDir
}

// SharedDir 返回只读复用的原版 ZCode 插件目录；没有时为空串。
func (s *Store) SharedDir() string {
	return s.sharedDir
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

// autoSeededMarketplaceIDs 是历史版本在启动时**自动写入**的市场源。
//
// 早期实现无条件把 ZCode 官方市场与 Claude 官方市场塞进 known_marketplaces.json，
// 于是每个新用户首次打开插件市场都会被灌进 300+ 个 Claude 条目——绝大多数依赖
// Claude Code 的宿主协议，装了也用不了，还把列表渲染拖到秒级。
// 现在只有 ZCode 官方市场仍然是默认源；这份清单只用于回滚旧版本写下的记录。
var autoSeededMarketplaceIDs = map[string]bool{
	ClaudeMarketplaceID: true,
}

// EnsureDefaultMarketplaces 确保默认插件市场存在：
//
//  1. CoFellow 官方市场（随二进制分发，本地 directory 源）；
//  2. ZCode 官方 CDN 市场（兼容源）；
//  3. CoFellow 云端市场（插件独立更新；首次启动写入本地种子目录）。
//
// 不再自动添加 Claude 官方市场：它由用户在「添加」菜单里显式接入。
func (s *Store) EnsureDefaultMarketplaces() error {
	// 先解包内置插件：官方市场目录引用的是解包后的绝对路径。
	// 这一步不持 s.mu（只碰 builtinMu 与磁盘），避免在锁内做文件遍历。
	builtinsDir := filepath.Join(s.baseDir, "builtin")
	builtins := s.builtinPlugins()
	var builtinCatalog *MarketplaceManifest
	if builtins != nil {
		builtinCatalog = buildBuiltinMarketplace(builtinsDir)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadKnownMarketplacesLocked()
	existing := make(map[string]bool)
	for _, r := range records {
		existing[r.ID] = true
	}

	now := time.Now().UTC().Format(time.RFC3339)
	changed := false

	if !existing[BuiltinMarketplaceID] {
		records = append(records, KnownMarketplaceRecord{
			ID:          BuiltinMarketplaceID,
			Name:        "CoFellow 官方市场",
			Description: "随应用分发、开箱即用的官方插件",
			Source: MarketplaceSource{
				Type: SourceTypeDirectory,
				Path: builtinsDir,
			},
			AddedAt: now,
		})
		changed = true
	}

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

	if !existing[CloudMarketplaceID] {
		records = append(records, KnownMarketplaceRecord{
			ID:          CloudMarketplaceID,
			Name:        "CoFellow 云端市场",
			Description: "CoFellow 官方插件市场：插件随市场独立更新",
			Source: MarketplaceSource{
				Type: SourceTypeURL,
				URL:  CloudMarketplaceURL,
			},
			AddedAt: now,
		})
		changed = true
	}

	if changed {
		if err := s.saveKnownMarketplacesLocked(records); err != nil {
			return err
		}
	}

	// 每次启动都重写快照：二进制升级后内置插件版本立即反映到商店，
	// 不依赖用户手动「刷新市场源」。
	if builtinCatalog != nil {
		if err := s.SaveMarketplaceCatalog(BuiltinMarketplaceID, builtinCatalog); err != nil {
			return err
		}
	}

	// 云端目录只在没有快照时写种子：用户刷新过之后以远端为准，
	// 不能用本地种子反向覆盖已发布的更新。
	return s.SeedCloudCatalog()
}

// PruneAutoSeededMarketplaces 移除旧版本自动写入、现在不再默认提供的市场源。
//
// 只改代码不清理是不够的：记录已经落盘，用户的列表里会一直留着那几百条。
// 返回被移除的市场 id，便于上层做一次性提示。
func (s *Store) PruneAutoSeededMarketplaces() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadKnownMarketplacesLocked()
	if len(records) == 0 {
		return nil
	}

	kept := make([]KnownMarketplaceRecord, 0, len(records))
	var removed []string
	for _, r := range records {
		if autoSeededMarketplaceIDs[r.ID] {
			removed = append(removed, r.ID)
			continue
		}
		kept = append(kept, r)
	}
	if len(removed) == 0 {
		return nil
	}
	if err := s.saveKnownMarketplacesLocked(kept); err != nil {
		return nil
	}
	// 目录快照一并清掉，否则 LoadMarketplaceCatalog 仍能从磁盘读到残留。
	for _, id := range removed {
		_ = os.RemoveAll(filepath.Join(s.baseDir, "marketplaces", id))
	}
	return removed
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

// RemoveMarketplace 移除指定的市场源，连同它的目录快照。
//
// 快照必须一起删：只删登记记录时 LoadAllCatalogs 已不会列出它，
// 但磁盘上的 marketplaces/<id>/ 仍然存在，重新添加同名市场会读到陈旧目录。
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
	if err := s.saveKnownMarketplacesLocked(filtered); err != nil {
		return err
	}
	_ = os.RemoveAll(filepath.Join(s.baseDir, "marketplaces", id))
	return nil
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
//
// 读取顺序：自有目录 → 只读复用的原版 ZCode 目录（sharedDir）。
// 这样全新安装的 CoFellow 只要机器上装过 ZCode，就能直接看到完整市场列表，
// 而不会因为没有本地快照而空列表。
func (s *Store) LoadMarketplaceCatalog(marketplaceID string) (*MarketplaceManifest, error) {
	paths := []string{filepath.Join(s.baseDir, "marketplaces", marketplaceID, "marketplace.json")}
	if s.sharedDir != "" {
		paths = append(paths, filepath.Join(s.sharedDir, "marketplaces", marketplaceID, "marketplace.json"))
	}
	var firstErr error
	for _, dest := range paths {
		data, err := os.ReadFile(dest)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		return ParseMarketplaceCatalog(data)
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("catalog %q not found", marketplaceID)
	}
	return nil, firstErr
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
		catalog, err := s.LoadMarketplaceCatalog(known.ID)
		if err != nil || catalog == nil {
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
	// CoFellow 官方内置插件开箱即用；ZCode 官方内置按白名单默认启用。
	if record.Marketplace == BuiltinMarketplaceID {
		return true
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
		// 自有目录没有已知市场清单时，只读复用原版 ZCode 的清单。
		// 首次启动的 CoFellow 因此能直接看到用户已有的全部市场，而不必先联网拉目录。
		if s.sharedDir != "" {
			if shared, sharedErr := os.ReadFile(filepath.Join(s.sharedDir, KnownMarketplacesFile)); sharedErr == nil {
				data = shared
			}
		}
	}
	if len(data) == 0 {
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

	// installed_plugins.json 只存安装记录；启用态在独立的 enabled_plugins.json。
	// 合并后 UI 才能显示正确的开关态（缺失的 key 表示「未显式设置」）。
	enabled := s.loadEnabledPluginsLocked()
	for i := range f.Plugins {
		if state, ok := enabled[f.Plugins[i].ID]; ok {
			f.Plugins[i].Enabled = state
		}
	}
	return f.Plugins
}

// enabledPluginsFileFormat 是 enabled_plugins.json 的磁盘结构。
type enabledPluginsFileFormat struct {
	Version int             `json:"version"`
	Plugins map[string]bool `json:"plugins"`
}

// loadEnabledPluginsLocked 读取 CoFellow 自己的 enabled_plugins.json。
//
// 刻意不读原版 ZCode 的 ~/.zcode/cli/config.json：两份配置的默认值语义不同
// （原版把 browser-use 默认开启，而它的 control-browser 技能在纯 Go 端不可用），
// 混读会让 CoFellow 出现「能用的没开、不能用的开了」。
func (s *Store) loadEnabledPluginsLocked() map[string]bool {
	data, err := os.ReadFile(s.enabledPath)
	if err != nil {
		return nil
	}
	var f enabledPluginsFileFormat
	if err := json.Unmarshal(data, &f); err != nil {
		return nil
	}
	return f.Plugins
}

// saveEnabledPluginsLocked 原子写入启用态；空 map 也保留结构，便于诊断。
func (s *Store) saveEnabledPluginsLocked(states map[string]bool) error {
	if states == nil {
		states = map[string]bool{}
	}
	f := enabledPluginsFileFormat{Version: 1, Plugins: states}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.enabledPath, data)
}

// SetPluginEnabledPersistent 把启用态写入 CoFellow 自己的 enabled_plugins.json。
//
// 为什么显式写布尔值而不是删 key：内置插件的「默认启用」只在 key 缺失时生效，
// 停用后删 key 会被 DefaultEnabledOfficialPlugins 重新拉起来。
func (s *Store) SetPluginEnabledPersistent(id string, enabled bool) error {
	if err := s.SetPluginEnabled(id, enabled); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	states := s.loadEnabledPluginsLocked()
	if states == nil {
		states = map[string]bool{}
	}
	states[id] = enabled
	return s.saveEnabledPluginsLocked(states)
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
	// 官方来源按优先级排前：调用方常按名称反查条目（marketplaceOf），
	// 同名时必须是云端条目优先，否则会安装到错误的来源。
	sort.SliceStable(catalogs, func(i, j int) bool {
		pi, pj := OfficialMarketplacePriority(catalogs[i].ID), OfficialMarketplacePriority(catalogs[j].ID)
		if pi < 0 {
			pi = 99
		}
		if pj < 0 {
			pj = 99
		}
		return pi < pj
	})
	// 三条官方通道的快照更新节奏不同步，缺图标的条目从同名条目借图标。
	// 在装载期做一次，桌面、Web 与手机端拿到的是同一份修补结果。
	BackfillOfficialIcons(catalogs)
	return catalogs
}

// MarketplaceCatalog 一个已装载的市场目录
type MarketplaceCatalog struct {
	ID      string
	Name    string
	Catalog *MarketplaceManifest
}
