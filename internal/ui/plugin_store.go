package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"zcode-go/internal/plugin"
)

// PluginStoreViewMode 插件商店的主视图状态
type PluginStoreViewMode string

const (
	PluginViewStore  PluginStoreViewMode = "store"  // 商店列表浏览
	PluginViewDetail PluginStoreViewMode = "detail" // 插件详情查看
	PluginViewManage PluginStoreViewMode = "manage" // 已安装插件管理
	PluginViewImport PluginStoreViewMode = "import" // 本地外部 Agent 插件扫描与导入
)

// 商店列表的两个分类区块（对齐原版「应用插件 / 开发者工具」分组）。
const (
	PluginSectionApps = "应用插件"
	PluginSectionDev  = "开发者工具"
)

// userConfigField 是配置弹窗里的一行 schema + key。
type userConfigField struct {
	Key  string
	Item plugin.UserConfigItem
}

// PluginStoreState 记录插件商店界面的交互与视图状态
type PluginStoreState struct {
	ViewMode         PluginStoreViewMode
	ActiveSegment    int    // 0: 公开, 1: 社区, 2: 个人
	SearchQuery      string // 搜索框输入
	SelectedPluginID string
	SelectedEntry    *plugin.MarketplaceEntry
	SelectedManifest *plugin.Manifest
	// PreviewLoading 未安装插件的清单正在后台下载解析（详情页据此显示加载态）。
	PreviewLoading bool
	// PreviewError 预览失败原因（下载失败、包内无清单等）；空表示没有错误。
	PreviewError string
	// PreviewSkills 是预览阶段解析出的技能摘要（含 name/description）。
	// 预览用临时目录且随后即删，因此技能信息必须在预览时就随结果带回来。
	PreviewSkills []plugin.PreviewSkill
	// PreviewCommands 是预览阶段展开的斜杠命令名。
	PreviewCommands []string

	// Catalogs 全部已装载的市场目录（官方 + 个人来源），顺序来自 known_marketplaces.json。
	Catalogs []plugin.MarketplaceCatalog

	DiscoveredLocal []plugin.DiscoveredLocalPlugin
	IsScanningLocal bool
	IsRefreshing    bool
	StatusNotice    string
	NoticeIsError   bool
	// InstallingID 正在安装的插件名（非空时该行显示安装中）
	InstallingID string
	// UpdatingID 正在更新的插件名（复用同一条下载/激活路径）。
	UpdatingID string

	// UserConfigOpen 插件配置弹窗是否展开。
	UserConfigOpen bool
	// UserConfigPluginID 当前配置的插件 ID（"<name>@<marketplace>"）。
	UserConfigPluginID string
	// UserConfigItems 配置项 schema，打开时按 key 升序固定下来，避免每帧重排。
	UserConfigItems []userConfigField
	// UserConfigValues 配置表单草稿（key -> 输入值指针），是弹窗内唯一编辑态，
	// 保存前不落盘。用指针而不是每帧重建字符串，避免输入焦点/光标被重置。
	UserConfigValues map[string]*string
	// UserConfigError 表单校验错误（只显示在弹窗内）。
	UserConfigError string

	// SectionCollapsed 记录各分类区块是否被用户折叠（默认全部展开）。
	SectionCollapsed map[string]bool
	// AddMenuOpen 顶栏「添加」菜单的展开状态。
	AddMenuOpen bool
	// IsFetchingCatalogs 正在从公开源拉取市场目录。
	IsFetchingCatalogs bool
	// catalogFetchStarted 避免每次渲染重复触发自动拉取。
	catalogFetchStarted bool

	// installedIndex 已安装/内置插件的索引（key 为 "<name>@<marketplace>"）。
	// 由 refreshInstalledIndex 重建；渲染期只读，避免每行都重扫目录（317 行插件时
	// 逐行调用 EffectivePlugins 会把一帧拖到秒级）。
	installedIndex map[string]plugin.EffectivePlugin
}

// InitPluginStore 初始化插件商店后端存储与初始预设目录
func (app *ChatApp) InitPluginStore() {
	if app.PluginStore == nil {
		app.PluginStore = plugin.NewStore(plugin.DefaultPluginsDir())
		_ = app.PluginStore.EnsureDirectories()
	}

	// 从插件存储读取真实市场目录，不做硬编码回退
	if len(app.PluginStoreState.Catalogs) == 0 {
		app.loadCatalogs()
	}

	// 本地没有任何目录快照（例如机器上没装 ZCode）时，自动从公开源拉一次，
	// 让新用户打开页面就能看到完整市场，而不是一片空白。
	if len(app.PluginStoreState.Catalogs) == 0 && !app.PluginStoreState.catalogFetchStarted {
		app.PluginStoreState.catalogFetchStarted = true
		app.FetchCatalogs()
	}
	if app.PluginStoreState.SectionCollapsed == nil {
		app.PluginStoreState.SectionCollapsed = make(map[string]bool)
	}
	app.refreshInstalledIndex()
	app.prefetchPluginIcons()
}

// prefetchPluginIcons 预取列表里会出现的插件图标。
//
// 图标是异步下载的，只在滚动到可见时才触发会让首屏一片首字母占位。
// 打开插件市场时主动把这些条目排进下载队列（有并发上限，不会打满网络），
// 用户通常还在看标题时图标就已经就位。
func (app *ChatApp) prefetchPluginIcons() {
	entries := app.PluginStoreState.scopedEntries()
	if len(entries) == 0 {
		return
	}
	// 只预热当前分段的条目，避免在「社区」分段时去下「公开」的上千个图标。
	for _, item := range entries {
		if url := iconURLOf(item.Entry); url != "" {
			pluginIconBitmap(url, app.redrawAfterIcon)
		}
	}
}

// OpenPluginStore 切换至插件商店主视图
func (app *ChatApp) OpenPluginStore() {
	app.InitPluginStore()
	app.ActiveTab = 3 // 3: 插件市场主视图
	app.PluginStoreState.ViewMode = PluginViewStore
}

// OpenPluginDetail 打开指定插件详情
func (app *ChatApp) OpenPluginDetail(entry plugin.MarketplaceEntry) {
	app.InitPluginStore()
	app.PluginStoreState.SelectedEntry = &entry
	app.PluginStoreState.SelectedPluginID = fmt.Sprintf("%s@%s", entry.Name, app.marketplaceOf(entry))
	app.PluginStoreState.ViewMode = PluginViewDetail
	app.PluginStoreState.PreviewError = ""
	app.PluginStoreState.PreviewLoading = false
	app.PluginStoreState.PreviewSkills = nil
	app.PluginStoreState.PreviewCommands = nil

	manifest := app.manifestForEntry(entry)
	app.PluginStoreState.SelectedManifest = manifest
	if manifest != nil {
		return
	}
	// 未安装且本地没有缓存目录：后台按需下载插件包、解析清单、清理临时文件。
	// 这是「不安装也能看到功能」的路径，与原版 describe 语义一致。
	app.startPluginPreview(entry)
}

// startPluginPreview 为未安装插件拉取清单预览。
//
// 结果经 Dispatcher 回到 UI 线程：下载在后台协程里跑，避免阻塞首帧；
// 只有仍是当前选中插件时才回填，防止用户快速切换导致内容串台。
func (app *ChatApp) startPluginPreview(entry plugin.MarketplaceEntry) {
	app.PluginStoreState.PreviewLoading = true
	marketplace := app.marketplaceOf(entry)
	pluginID := fmt.Sprintf("%s@%s", entry.Name, marketplace)

	go func() {
		result := plugin.PreviewEntryManifest(context.Background(), marketplace, entry)
		apply := func() {
			// 用户已经切到别的插件：丢弃这次结果。
			if app.PluginStoreState.SelectedPluginID != pluginID {
				return
			}
			app.PluginStoreState.PreviewLoading = false
			if result.Err != nil {
				app.PluginStoreState.PreviewError = result.Err.Error()
				return
			}
			app.PluginStoreState.PreviewError = ""
			app.PluginStoreState.PreviewSkills = result.Skills
			app.PluginStoreState.PreviewCommands = result.Commands
			app.PluginStoreState.SelectedManifest = result.Manifest
		}
		if app.Dispatcher != nil {
			app.Dispatcher(apply)
		} else {
			apply()
		}
	}()
}

// manifestForEntry 读取插件的真实清单（安装目录 / 内置 cachePath）。
func (app *ChatApp) manifestForEntry(entry plugin.MarketplaceEntry) *plugin.Manifest {
	// 1) 已安装：读安装目录里的真实清单
	if inst, ok := app.IsPluginInstalled(entry.Name, app.marketplaceOf(entry)); ok {
		if m, err := plugin.LoadManifestFromDir(inst.InstallPath); err == nil {
			return m
		}
	}

	// 2) 内置但未安装：目录条目自带 cachePath，直接读那份真实清单
	if entry.CachePath != "" {
		if m, err := plugin.LoadManifestFromDir(entry.CachePath); err == nil {
			return m
		}
	}

	// 3) 都没有就返回 nil：详情页如实显示「未安装，尚未下载清单」，
	//    不再编造 skills/MCP 条目冒充插件能力。
	return nil
}

// OpenPluginUserConfig 打开插件配置弹窗，用已保存值或 manifest 默认值填充草稿。
func (app *ChatApp) OpenPluginUserConfig(entry plugin.MarketplaceEntry) {
	app.InitPluginStore()

	manifest := app.manifestForEntry(entry)
	if manifest == nil || len(manifest.UserConfig) == 0 {
		app.PluginStoreState.StatusNotice = fmt.Sprintf("%s 没有可配置项", displayNameOf(entry))
		app.PluginStoreState.NoticeIsError = true
		return
	}

	marketplace := app.marketplaceOf(entry)
	id := fmt.Sprintf("%s@%s", entry.Name, marketplace)

	keys := make([]string, 0, len(manifest.UserConfig))
	for key := range manifest.UserConfig {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	fields := make([]userConfigField, 0, len(keys))
	for _, key := range keys {
		fields = append(fields, userConfigField{Key: key, Item: manifest.UserConfig[key]})
	}

	// 已保存值优先；内置插件尚未落盘时读取 EffectivePlugins 里的配置视图。
	current := map[string]string(nil)
	if inst, ok := app.PluginStore.GetInstalled(id); ok {
		current = inst.UserConfig
	} else if p, ok := app.PluginStoreState.installedIndex[id]; ok {
		current = p.UserConfig
	}

	values := make(map[string]*string, len(fields))
	for _, field := range fields {
		value := ""
		if saved, ok := current[field.Key]; ok && saved != "" {
			value = saved
		} else {
			value = userConfigDefaultString(field.Item.Default)
		}
		fieldValue := value
		values[field.Key] = &fieldValue
	}

	state := &app.PluginStoreState
	state.UserConfigOpen = true
	state.UserConfigPluginID = id
	state.UserConfigItems = fields
	state.UserConfigValues = values
	state.UserConfigError = ""
}

// ClosePluginUserConfig 关闭配置弹窗并丢弃未保存草稿。
func (app *ChatApp) ClosePluginUserConfig() {
	state := &app.PluginStoreState
	state.UserConfigOpen = false
	state.UserConfigError = ""
	state.UserConfigValues = nil
	state.UserConfigItems = nil
	state.UserConfigPluginID = ""
}

// SavePluginUserConfig 校验并落盘配置；成功后触发重投影，让依赖配置的 MCP 立即生效。
func (app *ChatApp) SavePluginUserConfig() {
	state := &app.PluginStoreState
	if app.PluginStore == nil || state.UserConfigPluginID == "" {
		return
	}

	cfg := make(map[string]string, len(state.UserConfigItems))
	for _, field := range state.UserConfigItems {
		value := ""
		if ptr := state.UserConfigValues[field.Key]; ptr != nil {
			value = strings.TrimSpace(*ptr)
		}
		if value == "" {
			if field.Item.Required {
				state.UserConfigError = fmt.Sprintf("请填写必填项「%s」", userConfigLabel(field))
				return
			}
			continue
		}
		if strings.EqualFold(field.Item.Type, "number") {
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				state.UserConfigError = fmt.Sprintf("「%s」需要是数字", userConfigLabel(field))
				return
			}
		}
		cfg[field.Key] = value
	}

	if err := app.PluginStore.SetPluginUserConfig(state.UserConfigPluginID, cfg); err != nil {
		state.UserConfigError = fmt.Sprintf("保存配置失败：%v", err)
		return
	}

	name := state.UserConfigPluginID
	app.ClosePluginUserConfig()
	state.StatusNotice = fmt.Sprintf("已保存 %s 的配置", name)
	state.NoticeIsError = false
	app.refreshInstalledIndex()
}

// userConfigLabel 配置项展示名：优先 title，缺失时用 key。
func userConfigLabel(field userConfigField) string {
	if strings.TrimSpace(field.Item.Title) != "" {
		return field.Item.Title
	}
	return field.Key
}

// userConfigDefaultString 把 manifest 的 default（可能是 string/bool/number）转成表单字符串。
func userConfigDefaultString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case json.Number:
		return v.String()
	default:
		return fmt.Sprintf("%v", v)
	}
}

// catalogEntry 在当前已装载目录里按市场 + 名称查条目。
func (app *ChatApp) catalogEntry(marketplace, name string) (plugin.MarketplaceEntry, bool) {
	for _, cat := range app.PluginStoreState.Catalogs {
		if cat.ID != marketplace {
			continue
		}
		for _, entry := range cat.Catalog.Plugins {
			if entry.Name == name {
				return entry, true
			}
		}
	}
	return plugin.MarketplaceEntry{}, false
}

// entryUpdateAvailable 判断目录条目是否比已安装版本更新。
// 内置插件（cachePath）随应用分发，不提供在线更新。
func entryUpdateAvailable(entry plugin.MarketplaceEntry, installed *plugin.InstalledPluginRecord) bool {
	if installed == nil || entry.CachePath != "" {
		return false
	}
	return plugin.CompareVersions(entry.Version, installed.Version) > 0
}

// recordUpdateAvailable 为管理页的安装记录找到可更新条目。
func (app *ChatApp) recordUpdateAvailable(record plugin.InstalledPluginRecord) (plugin.MarketplaceEntry, bool) {
	if record.Version == "" {
		return plugin.MarketplaceEntry{}, false
	}
	entry, ok := app.catalogEntry(record.Marketplace, record.Name)
	if !ok || entry.CachePath != "" {
		return plugin.MarketplaceEntry{}, false
	}
	if plugin.CompareVersions(entry.Version, record.Version) <= 0 {
		return plugin.MarketplaceEntry{}, false
	}
	return entry, true
}

// allPluginDiagnostics 读取运行时投影器的诊断快照（未接线时返回空）。
func (app *ChatApp) allPluginDiagnostics() []plugin.DiagnosticItem {
	if app.PluginDiagnostics == nil {
		return nil
	}
	return app.PluginDiagnostics()
}

// pluginDiagnosticsFor 过滤出指定插件的诊断。
func (app *ChatApp) pluginDiagnosticsFor(id string) []plugin.DiagnosticItem {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	all := app.allPluginDiagnostics()
	out := make([]plugin.DiagnosticItem, 0, len(all))
	for _, item := range all {
		if item.PluginID == id {
			out = append(out, item)
		}
	}
	return out
}

// marketplaceOf 返回条目所属市场 id：在已装载目录里按名称查找。
func (app *ChatApp) marketplaceOf(entry plugin.MarketplaceEntry) string {
	for _, cat := range app.PluginStoreState.Catalogs {
		for _, p := range cat.Catalog.Plugins {
			if p.Name == entry.Name {
				return cat.ID
			}
		}
	}
	switch app.PluginStoreState.ActiveSegment {
	case 2:
		for _, cat := range app.PluginStoreState.Catalogs {
			if cat.ID != plugin.OfficialMarketplaceID {
				return cat.ID
			}
		}
	}
	return plugin.OfficialMarketplaceID
}

// TogglePluginEnable 切换插件启用状态。
// 内置插件没有 installed_plugins.json 记录，停用它时先补一条记录再翻转，
// 否则「停用」会在下次读盘时丢失。
func (app *ChatApp) TogglePluginEnable(pluginID string) {
	if app.PluginStore == nil {
		return
	}

	inst, ok := app.PluginStore.GetInstalled(pluginID)
	if !ok {
		entry, marketplace, found := app.entryByMarketplaceID(pluginID)
		if !found {
			return
		}
		if entry.CachePath == "" {
			return
		}
		record := &plugin.InstalledPluginRecord{
			ID:          pluginID,
			Name:        entry.Name,
			Marketplace: marketplace,
			Version:     entry.Version,
			InstallPath: entry.CachePath,
			Enabled:     false,
			Scope:       "user",
			SourceType:  "builtin",
		}
		if err := app.PluginStore.SaveInstalled(record); err != nil {
			app.PluginStoreState.StatusNotice = fmt.Sprintf("更新启用状态失败: %v", err)
			app.PluginStoreState.NoticeIsError = true
			return
		}
		_ = app.PluginStore.SetPluginEnabledPersistent(pluginID, false)
		app.PluginStoreState.StatusNotice = fmt.Sprintf("插件 %s 已停用", displayNameOf(entry))
		app.PluginStoreState.NoticeIsError = false
		app.refreshInstalledIndex()
		return
	}

	newEnabled := !inst.Enabled
	if err := app.PluginStore.SetPluginEnabledPersistent(pluginID, newEnabled); err != nil {
		app.PluginStoreState.StatusNotice = fmt.Sprintf("更新启用状态失败: %v", err)
		app.PluginStoreState.NoticeIsError = true
		return
	}

	state := "已停用"
	if newEnabled {
		state = "已启用"
	}
	app.PluginStoreState.StatusNotice = fmt.Sprintf("插件 %s %s", inst.Name, state)
	app.PluginStoreState.NoticeIsError = false
	app.refreshInstalledIndex()
}

// InstallPlugin 依据真实目录条目安装插件。
// 内置插件（cachePath）直接采用本地目录；带 zip 的 CDN 条目会真正下载校验解压。
func (app *ChatApp) InstallPlugin(entry plugin.MarketplaceEntry) {
	app.installPlugin(entry, false)
}

// UpdatePlugin 把已安装插件更新到目录里的新版本。
// 复用安装同一条路径（下载 → 校验 → 原子激活 → 保存记录），不新增写入口。
func (app *ChatApp) UpdatePlugin(entry plugin.MarketplaceEntry) {
	app.installPlugin(entry, true)
}

func (app *ChatApp) installPlugin(entry plugin.MarketplaceEntry, updating bool) {
	app.InitPluginStore()
	marketplace := app.marketplaceOf(entry)
	state := &app.PluginStoreState

	state.InstallingID = entry.Name
	state.UpdatingID = ""
	if updating {
		state.UpdatingID = entry.Name
		state.StatusNotice = fmt.Sprintf("正在更新 %s 到 %s …", displayNameOf(entry), entry.Version)
	} else {
		state.StatusNotice = fmt.Sprintf("正在安装 %s …", displayNameOf(entry))
	}
	state.NoticeIsError = false

	go func() {
		outcome, err := plugin.InstallFromCatalog(
			context.Background(), app.PluginStore, marketplace, entry,
			func(msg string) {
				app.Dispatcher(func() {
					state.StatusNotice = msg
				})
			},
		)

		app.Dispatcher(func() {
			state.InstallingID = ""
			state.UpdatingID = ""
			if err != nil {
				action := "安装"
				if updating {
					action = "更新"
				}
				state.StatusNotice = fmt.Sprintf("%s %s 失败：%v", action, displayNameOf(entry), err)
				state.NoticeIsError = true
				return
			}
			if updating {
				state.StatusNotice = fmt.Sprintf("%s 已更新到 %s", displayNameOf(entry), entry.Version)
			} else {
				state.StatusNotice = fmt.Sprintf("%s %s", displayNameOf(entry), outcome.Mode)
			}
			state.NoticeIsError = false
			app.refreshInstalledIndex()
		})
	}()
}

// UninstallPlugin 卸载指定插件
func (app *ChatApp) UninstallPlugin(pluginID string) {
	if app.PluginStore == nil {
		return
	}
	_ = app.PluginStore.RemoveInstalled(pluginID)
	_ = app.PluginStore.SetPluginEnabledPersistent(pluginID, false)
	app.PluginStoreState.StatusNotice = fmt.Sprintf("已卸载插件: %s", pluginID)
	app.PluginStoreState.NoticeIsError = false
	app.refreshInstalledIndex()
	if app.PluginStoreState.ViewMode == PluginViewDetail {
		app.PluginStoreState.ViewMode = PluginViewStore
	}
}

// ScanExternalAgents 扫描宿主系统上的 Claude Code / Codex 本地插件
func (app *ChatApp) ScanExternalAgents() {
	app.PluginStoreState.IsScanningLocal = true
	app.PluginStoreState.ViewMode = PluginViewImport

	go func() {
		results, _ := plugin.ScanDefaultExternalAgents(".")
		app.Dispatcher(func() {
			app.PluginStoreState.DiscoveredLocal = results
			app.PluginStoreState.IsScanningLocal = false
			app.PluginStoreState.StatusNotice = fmt.Sprintf("扫描完成，发现 %d 个外部 Agent 本地插件", len(results))
			app.PluginStoreState.NoticeIsError = false
		})
	}()
}

// ImportExternalPlugin 将扫描到的本地外部插件一键导入
func (app *ChatApp) ImportExternalPlugin(candidate plugin.DiscoveredLocalPlugin, mode plugin.ImportMode) {
	app.InitPluginStore()
	rec, err := plugin.ImportLocalPlugin(app.PluginStore, candidate, mode)
	if err != nil {
		app.PluginStoreState.StatusNotice = fmt.Sprintf("导入失败: %v", err)
		app.PluginStoreState.NoticeIsError = true
		return
	}

	app.PluginStoreState.StatusNotice = fmt.Sprintf("已成功导入插件 %s (%s 模式)", rec.Name, mode)
	app.PluginStoreState.NoticeIsError = false
	app.refreshInstalledIndex()
}

// installedRecord 把 EffectivePlugin 适配成 UI 用的安装记录。
func installedRecord(p plugin.EffectivePlugin) *plugin.InstalledPluginRecord {
	return &plugin.InstalledPluginRecord{
		ID:          p.ID,
		Name:        p.Name,
		Marketplace: p.Marketplace,
		Version:     p.Version,
		InstallPath: p.InstallPath,
		Enabled:     p.Enabled,
		Scope:       "user",
		SourceType:  map[bool]string{true: "builtin", false: "installed"}[p.Builtin],
	}
}

// installedState 返回条目的运行时安装态。
// 事实来源是 plugin.Store.EffectivePlugins()：真实安装记录 + 内置 cachePath 插件，
// 因此内置插件（PDF/文档等）一进来就是「已安装、已启用」，不需要先点安装。
func (app *ChatApp) installedState(entry plugin.MarketplaceEntry, marketplace string) (*plugin.InstalledPluginRecord, bool) {
	id := fmt.Sprintf("%s@%s", entry.Name, marketplace)
	if p, ok := app.PluginStoreState.installedIndex[id]; ok {
		return installedRecord(p), true
	}
	return nil, false
}

// entryByMarketplaceID 按 "<name>@<marketplace>" 反查目录条目。
func (app *ChatApp) entryByMarketplaceID(id string) (plugin.MarketplaceEntry, string, bool) {
	name, marketplace, ok := strings.Cut(id, "@")
	if !ok {
		return plugin.MarketplaceEntry{}, "", false
	}
	for _, cat := range app.PluginStoreState.Catalogs {
		if cat.ID != marketplace {
			continue
		}
		for _, p := range cat.Catalog.Plugins {
			if p.Name == name {
				return p, marketplace, true
			}
		}
	}
	return plugin.MarketplaceEntry{}, marketplace, false
}

// IsPluginInstalled 检查某插件是否有真实安装记录
func (app *ChatApp) IsPluginInstalled(name, marketplace string) (*plugin.InstalledPluginRecord, bool) {
	if app.PluginStore == nil {
		return nil, false
	}
	return app.PluginStore.GetInstalled(fmt.Sprintf("%s@%s", name, marketplace))
}

// ToggleSection 折叠或展开指定分组
func (app *PluginStoreState) ToggleSection(section string) {
	if app.SectionCollapsed == nil {
		app.SectionCollapsed = make(map[string]bool)
	}
	app.SectionCollapsed[section] = !app.SectionCollapsed[section]
}

// --------------------------------- 目录数据 ---------------------------------

// loadCatalogs 从插件存储读取全部真实市场目录。
// 读取失败时保留上一份快照并给出可见诊断，不回退到硬编码假数据。
func (app *ChatApp) loadCatalogs() {
	if app.PluginStore == nil {
		return
	}
	app.PluginStoreState.Catalogs = app.PluginStore.LoadAllCatalogs()
}

// FetchCatalogs 从已知市场的公开源拉取目录（无本地 ZCode 安装时的主要入口）。
func (app *ChatApp) FetchCatalogs() {
	if app.PluginStore == nil || app.PluginStoreState.IsFetchingCatalogs {
		return
	}
	app.PluginStoreState.IsFetchingCatalogs = true
	app.PluginStoreState.StatusNotice = "正在拉取市场目录…"
	app.PluginStoreState.NoticeIsError = false

	store := app.PluginStore
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		refreshed, err := store.RefreshAllCatalogs(ctx)

		app.Dispatcher(func() {
			app.PluginStoreState.IsFetchingCatalogs = false
			app.PluginStoreState.Catalogs = nil
			app.loadCatalogs()
			app.refreshInstalledIndex()

			if refreshed == 0 {
				app.PluginStoreState.StatusNotice = fmt.Sprintf("拉取市场目录失败：%v", err)
				app.PluginStoreState.NoticeIsError = true
				return
			}
			app.PluginStoreState.StatusNotice = fmt.Sprintf("已拉取 %d 个市场目录", refreshed)
			app.PluginStoreState.NoticeIsError = false
		})
	}()
}

// ReloadCatalogs 强制重新读盘（顶栏刷新按钮）。
func (app *ChatApp) ReloadCatalogs() {
	app.PluginStoreState.Catalogs = nil
	app.loadCatalogs()
	app.refreshInstalledIndex()
}

// refreshInstalledIndex 重建已安装/内置插件索引。凡是会改变安装态或启用态的操作
// （安装、卸载、启停、重新读目录）都必须调用它，否则 UI 会读到过期状态。
func (app *ChatApp) refreshInstalledIndex() {
	index := make(map[string]plugin.EffectivePlugin)
	if app.PluginStore != nil {
		for _, p := range app.PluginStore.EffectivePlugins() {
			index[p.ID] = p
		}
	}
	app.PluginStoreState.installedIndex = index

	// UI 状态变更后让宿主重建运行时投影，装完/启停后立刻真的能用。
	if app.OnPluginsChanged != nil {
		app.OnPluginsChanged()
	}
}

// officialCatalog 返回官方市场目录（zcode-plugins-official）。
func (state *PluginStoreState) officialCatalog() *plugin.MarketplaceManifest {
	for _, c := range state.Catalogs {
		if c.ID == plugin.OfficialMarketplaceID {
			return c.Catalog
		}
	}
	return nil
}

// CatalogDiagnostic 返回当前目录装载状态，用于空态提示。
func (state *PluginStoreState) CatalogDiagnostic() string {
	if len(state.Catalogs) == 0 {
		return "本机没有 ZCode 的插件目录快照（~/.zcode/cli/plugins/marketplaces 不存在或为空）"
	}
	if state.officialCatalog() == nil {
		return "官方市场目录缺失，仅显示个人来源插件"
	}
	return ""
}

// displayNameOf 返回条目用于展示的名称（优先 displayName）。
func displayNameOf(entry plugin.MarketplaceEntry) string {
	if entry.DisplayName != "" {
		return entry.DisplayName
	}
	if entry.Listing != nil && entry.Listing.DisplayName != "" {
		return entry.Listing.DisplayName
	}
	return entry.Name
}

// groupOf 返回条目所属展示分组：应用插件（有 UI 面板或生产力类）与开发者工具。
func groupOf(entry plugin.MarketplaceEntry) string {
	category := entry.Category
	if category == "" && entry.Listing != nil {
		category = entry.Listing.Category
	}
	switch category {
	case "developer-tools", "development":
		return PluginSectionDev
	}
	if hasComponent(entry, "ui") {
		return PluginSectionApps
	}
	switch category {
	case "productivity", "design", "utilities", "finance", "游戏/3D":
		return PluginSectionApps
	}
	return PluginSectionDev
}

// hasComponent 判断目录条目是否声明了某类组件（skill / mcp / ui …）。
func hasComponent(entry plugin.MarketplaceEntry, want string) bool {
	for _, t := range entry.ComponentTypes {
		if t == want {
			return true
		}
	}
	if entry.Listing != nil {
		for _, t := range entry.Listing.ComponentTypes {
			if t == want {
				return true
			}
		}
	}
	return false
}

// openable 判断插件是否真的提供界面面板（只有声明 ui 组件的才有「打开」）。
func openable(entry plugin.MarketplaceEntry) bool {
	if entry.Listing != nil && entry.Listing.HasUISurface {
		return true
	}
	return hasComponent(entry, "ui")
}

// scopedEntries 返回当前分段下带来源信息的条目。
func (state *PluginStoreState) scopedEntries() []sourcedEntry {
	var out []sourcedEntry
	for _, cat := range state.Catalogs {
		isOfficialMarket := cat.ID == plugin.OfficialMarketplaceID
		for _, p := range cat.Catalog.Plugins {
			switch state.ActiveSegment {
			case 0: // 公开：官方市场的 official 条目
				if isOfficialMarket && (p.PublisherType == "official" || p.PublisherType == "") {
					out = append(out, sourcedEntry{Marketplace: cat.ID, MarketplaceName: cat.Name, Entry: p})
				}
			case 1: // 社区：官方市场里的 community 条目
				if isOfficialMarket && p.PublisherType == "community" {
					out = append(out, sourcedEntry{Marketplace: cat.ID, MarketplaceName: cat.Name, Entry: p})
				}
			default: // 个人：官方市场之外的全部市场
				if !isOfficialMarket {
					out = append(out, sourcedEntry{Marketplace: cat.ID, MarketplaceName: cat.Name, Entry: p})
				}
			}
		}
	}
	return out
}

// sourcedEntry 目录条目 + 它所属市场，避免同名插件跨市场混淆。
type sourcedEntry struct {
	Marketplace     string
	MarketplaceName string
	Entry           plugin.MarketplaceEntry
}

// FilterPlugins 按搜索关键字过滤当前分段条目。
func (state *PluginStoreState) FilterPlugins() []plugin.MarketplaceEntry {
	entries := state.FilterSourcedPlugins()
	out := make([]plugin.MarketplaceEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Entry)
	}
	return out
}

// FilterSourcedPlugins 返回带来源的过滤结果。
func (state *PluginStoreState) FilterSourcedPlugins() []sourcedEntry {
	entries := state.scopedEntries()

	query := strings.ToLower(strings.TrimSpace(state.SearchQuery))
	if query == "" {
		return entries
	}

	matched := make([]sourcedEntry, 0, len(entries))
	for _, item := range entries {
		if strings.Contains(strings.ToLower(item.Entry.Name), query) ||
			strings.Contains(strings.ToLower(item.Entry.Description), query) ||
			strings.Contains(strings.ToLower(displayNameOf(item.Entry)), query) {
			matched = append(matched, item)
		}
	}
	return matched
}

// GroupedPlugins 按分组返回条目。
// 公开/社区按「应用插件 / 开发者工具」分组；个人分段按市场名分组（对齐原版）。
func (state *PluginStoreState) GroupedPlugins() []PluginSection {
	entries := state.FilterSourcedPlugins()
	buckets := map[string][]sourcedEntry{}

	for _, e := range entries {
		key := groupOf(e.Entry)
		if state.ActiveSegment == 2 {
			key = e.MarketplaceName
			if key == "" {
				key = e.Marketplace
			}
		}
		buckets[key] = append(buckets[key], e)
	}

	var order []string
	if state.ActiveSegment == 2 {
		for _, cat := range state.Catalogs {
			if cat.ID == plugin.OfficialMarketplaceID {
				continue
			}
			if _, ok := buckets[cat.Name]; ok {
				order = append(order, cat.Name)
			}
		}
	} else {
		order = []string{PluginSectionApps, PluginSectionDev}
	}

	sections := make([]PluginSection, 0, len(order))
	for _, name := range order {
		items := buckets[name]
		if len(items) == 0 {
			continue
		}
		sort.SliceStable(items, func(i, j int) bool {
			return strings.ToLower(displayNameOf(items[i].Entry)) < strings.ToLower(displayNameOf(items[j].Entry))
		})
		sections = append(sections, PluginSection{
			Name:      name,
			Items:     items,
			Collapsed: state.SectionCollapsed[name],
		})
	}
	return sections
}

// PluginSection 商店列表中的单个分类区块
type PluginSection struct {
	Name      string
	Items     []sourcedEntry
	Collapsed bool
}
