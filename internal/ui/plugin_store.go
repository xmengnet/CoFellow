package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/locales"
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
	// 分区身份用稳定 ID；展示名走 pluginSectionLabel()，切语言不会改坏
	// map key、折叠状态与排序。
	PluginSectionFeatured = "featured"
	PluginSectionApps     = "apps"
	PluginSectionDev      = "dev"
)

// pluginListPageSize 每个分组首屏渲染的条目数。
//
// 列表没有窗口化（mygo 的 Scroll 不提供虚拟化），把整份目录塞进一帧会把打开市场
// 拖到秒级：官方目录 75 条、Claude 目录 317 条，双列就是 150+ 行。分页后单帧上限
// 是 pluginListPageSize×分组数，用户点「显示更多」再逐页追加。
const pluginListPageSize = 8

// userConfigField 是配置弹窗里的一行 schema + key。
type userConfigField struct {
	Key  string
	Item plugin.UserConfigItem
}

// PluginStoreState 记录插件商店界面的交互与视图状态
type PluginStoreState struct {
	ViewMode    PluginStoreViewMode
	SearchQuery string // 搜索框输入
	// CategoryFilter 当前选中的分类（空串表示「全部」）。
	// 与搜索框是「与」关系：先按分类收窄，再在结果里匹配关键字。
	CategoryFilter string
	// CategoryExpanded 分类筛选器是否展开全部（默认只展示高频分类）。
	CategoryExpanded bool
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

	// ShowIncompatible 是否显示与 ZCode 强耦合、纯 Go 端跑不起来的条目。
	// 默认隐藏：它们能点安装但装上无效，是商店里最主要的「假插件」来源。
	ShowIncompatible bool
	// SectionCollapsed 记录各分类区块是否被用户折叠（默认全部展开）。
	SectionCollapsed map[string]bool
	// SectionLimit 记录各分组当前已展开到第几页（按 pluginListPageSize 递增）。
	// 缺省表示只显示第一页；「显示更多」逐页追加，避免整份目录挤进一帧。
	SectionLimit map[string]int
	// AddMenuOpen 顶栏「添加」菜单的展开状态。
	AddMenuOpen bool
	// SourcesOpen 顶栏「市场源」弹窗是否展开。
	SourcesOpen bool
	// AddMarketOpen 「添加插件市场」弹窗是否展开。
	AddMarketOpen bool
	// AddMarketID / AddMarketURL 是新增市场表单的两个输入（ID 可留空，自动推导）。
	AddMarketID  string
	AddMarketURL string
	// AddMarketError 表单校验/首次拉取失败原因（只显示在弹窗内）。
	AddMarketError string
	// AddMarketBusy 正在校验并首次拉取新增市场。
	AddMarketBusy bool
	// RefreshingSource 正在刷新的市场 id（该行显示刷新中）。
	RefreshingSource string
	// IsFetchingCatalogs 正在从公开源拉取市场目录。
	IsFetchingCatalogs bool
	// catalogFetchStarted 避免每次渲染重复触发自动拉取。
	catalogFetchStarted bool

	// installedIndex 已安装/内置插件的索引（key 为 "<name>@<marketplace>"）。
	// 由 refreshInstalledIndex 重建；渲染期只读，避免每行都重扫目录（317 行插件时
	// 逐行调用 EffectivePlugins 会把一帧拖到秒级）。
	installedIndex map[string]plugin.EffectivePlugin

	// previewToken 标识「最新一次预览请求」。后台结果只在 token 未变时回填，
	// 用来丢弃用户已切走或又发起新预览的旧结果。
	//
	// 必须原子：写方是主线程的 OpenPluginDetail/startPluginPreview，读方是
	// 后台预览协程。用普通字段（原先的 SelectedPluginID）时 -race 会报竞争。
	previewToken atomic.Uint64

	// previewMu 保护下面这组「后台预览回填」字段。
	//
	// 为什么单独一把锁而不是复用 app.mu：这些字段的写方是**后台 goroutine**
	// （startPluginPreview 下载完清单后回填），读方是主渲染协程。生产环境里
	// Dispatcher 是 win.Update，两者天然串行；但 NewChatApp 的兜底 dispatcher
	// 是 func(fn func()) { fn() }（就地执行），此时后台协程与渲染直接并发，
	// -race 会报 PreviewLoading / PreviewError 的读写竞争。
	//
	// 锁粒度刻意只覆盖这几个字段：渲染期高频读取它们（详情页每帧），
	// 用 app.mu 会与其它 UI 状态争锁；这里只保证「后台写 / 前台读」的可见性。
	previewMu sync.RWMutex
}

// pluginPreviewSnapshot 是预览状态的一致性快照（渲染侧只读它，不直接读字段）。
type pluginPreviewSnapshot struct {
	Loading  bool
	Error    string
	Skills   []plugin.PreviewSkill
	Commands []string
	Manifest *plugin.Manifest
}

// pluginPreviewResult 是一次预览回填的内容。
type pluginPreviewResult struct {
	Loading  bool
	Error    string
	Skills   []plugin.PreviewSkill
	Commands []string
	Manifest *plugin.Manifest
}

// pluginPreviewSnapshot 返回预览状态快照。渲染协程每帧调用，持读锁。
func (app *ChatApp) pluginPreviewSnapshot() pluginPreviewSnapshot {
	app.PluginStoreState.previewMu.RLock()
	defer app.PluginStoreState.previewMu.RUnlock()
	st := &app.PluginStoreState
	return pluginPreviewSnapshot{
		Loading:  st.PreviewLoading,
		Error:    st.PreviewError,
		Skills:   st.PreviewSkills,
		Commands: st.PreviewCommands,
		Manifest: st.SelectedManifest,
	}
}

// applyPluginPreview 回填一次预览结果（后台协程可调用），持写锁。
func (app *ChatApp) applyPluginPreview(r pluginPreviewResult) {
	st := &app.PluginStoreState
	st.previewMu.Lock()
	defer st.previewMu.Unlock()
	st.PreviewLoading = r.Loading
	st.PreviewError = r.Error
	st.PreviewSkills = r.Skills
	st.PreviewCommands = r.Commands
	// Manifest 为 nil 表示这次结果不带清单（如仅更新加载态），保留原值：
	// 下载完成前已经解析出的清单不该被一次 Loading=true 的回填抹掉。
	if r.Manifest != nil {
		st.SelectedManifest = r.Manifest
	}
}

// setPluginPreviewLoading 只翻转加载态（withLock=false 的路径由调用方保证串行）。
func (app *ChatApp) setPluginPreviewLoading(loading bool) {
	st := &app.PluginStoreState
	st.previewMu.Lock()
	defer st.previewMu.Unlock()
	st.PreviewLoading = loading
}

// setPluginPreviewManifest 写入本地已解析的清单（打开详情、尚未进入后台预览时）。
func (app *ChatApp) setPluginPreviewManifest(manifest *plugin.Manifest) {
	st := &app.PluginStoreState
	st.previewMu.Lock()
	defer st.previewMu.Unlock()
	st.SelectedManifest = manifest
}

// resetPluginPreview 清空预览状态（打开另一个插件时调用）。
func (app *ChatApp) resetPluginPreview() {
	st := &app.PluginStoreState
	st.previewMu.Lock()
	defer st.previewMu.Unlock()
	st.PreviewLoading = false
	st.PreviewError = ""
	st.PreviewSkills = nil
	st.PreviewCommands = nil
}

// InitPluginStore 初始化插件商店后端存储与初始预设目录
func (app *ChatApp) InitPluginStore() {
	app.initPluginStoreLocal()

	// ZCode 官方目录还没有快照（例如机器上没装 ZCode）时，自动从公开源拉一次，
	// 让新用户打开页面就能看到完整市场，而不是只剩内置插件。
	//
	// 判据必须是「官方目录缺失」而不是「所有目录为空」：CoFellow 官方市场随
	// 二进制分发，永远存在；用 len(Catalogs)==0 会让新机器永远不拉 ZCode 源。
	//
	// 只有**市场页**该做这件事：设置页的插件/技能分组只读本地快照，
	// 打开设置就联网取目录会让离线用户白等一个 90 秒超时，
	// 也会让无头测试在结束后仍有写盘协程（TempDir cleanup 失败）。
	//
	// 云端市场不在这里自动拉取：EnsureDefaultMarketplaces 会写入一份本地种子
	// 目录，首次打开就能看到条目；远端更新由「刷新市场源」显式触发。
	if autoFetchCatalogsOnOpen && app.PluginStoreState.officialCatalog() == nil && !app.PluginStoreState.catalogFetchStarted {
		app.PluginStoreState.catalogFetchStarted = true
		app.FetchCatalogs()
	}
}

// autoFetchCatalogsOnOpen 控制「首次打开插件市场就后台拉远程目录」。
//
// 生产行为，但在测试里必须关掉：拉取在后台 goroutine 里完成并把结果写回
// UI 状态，而测试用的 dispatcher 是同步直通（不落到渲染线程），写入与
// 渲染并发就会触发竞态检测器；顺带还让测试依赖真实网络。
// 需要覆盖拉取本身的用例直接调 FetchCatalogs，不依赖这个开关。
var autoFetchCatalogsOnOpen = true

// initPluginStoreLocal 只做本地初始化：store、目录快照、已安装索引与折叠态。
//
// 与 InitPluginStore 的差别是**不发网络请求**。设置页与本地面板只需要读盘事实。
func (app *ChatApp) initPluginStoreLocal() {
	if app.PluginStore == nil {
		app.PluginStore = plugin.NewStore(plugin.DefaultPluginsDir())
		_ = app.PluginStore.EnsureDirectories()
	}

	// 从插件存储读取真实市场目录，不做硬编码回退
	if len(app.PluginStoreState.Catalogs) == 0 {
		app.loadCatalogs()
	}

	if app.PluginStoreState.SectionCollapsed == nil {
		app.PluginStoreState.SectionCollapsed = make(map[string]bool)
	}
	if app.PluginStoreState.SectionLimit == nil {
		app.PluginStoreState.SectionLimit = make(map[string]int)
	}
	// 只在首次初始化时重建索引：设置页每帧都会调用本函数，重复 refresh 会
	// 每帧触发 OnPluginsChanged → ReprojectPlugins，白白重建插件投影。
	// 安装/启停/卸载等真实变更仍由各自入口显式 refreshInstalledIndex。
	if app.PluginStoreState.installedIndex == nil {
		app.refreshInstalledIndex()
	}
}

// prefetchPluginIcons 预取列表首屏会渲染的插件图标。
//
// 图标是异步下载的，只在滚动到可见时才触发会让首屏一片首字母占位。
// 打开插件市场时主动把这些条目排进下载队列（有并发上限，不会打满网络）。
//
// 只预热**当前渲染窗口**内的条目：整份目录预热会让打开市场瞬间排进几百个 HTTP
// 请求（Claude 目录 317 条里 243 条带图标），既拖慢首屏也无谓占用带宽。
// 后续「显示更多」时由渲染路径按需触发下载。
func (app *ChatApp) prefetchPluginIcons() {
	for _, section := range app.PluginStoreState.GroupedPlugins() {
		if section.Collapsed {
			continue
		}
		for _, item := range section.Items {
			if url := iconURLOf(item.Entry); url != "" {
				pluginIconBitmap(url, app.redrawAfterIcon)
			}
		}
	}
}

// OpenPluginStore 切换至插件商店主视图
func (app *ChatApp) OpenPluginStore() {
	app.InitPluginStore()
	// 图标预热只属于市场列表：它是 HTTP 下载，设置页不需要，
	// 放在这里也避免「打开设置就开始拉图标」。
	app.prefetchPluginIcons()
	app.ActiveTab = 2 // 2: 插件市场主视图
	app.PluginStoreState.ViewMode = PluginViewStore
}

// OpenPluginDetail 打开指定插件详情
func (app *ChatApp) OpenPluginDetail(entry plugin.MarketplaceEntry) {
	app.InitPluginStore()
	app.PluginStoreState.SelectedEntry = &entry
	app.PluginStoreState.ViewMode = PluginViewDetail
	// 作废仍在飞的旧预览：后台结果回来时 token 已变，不会再写进状态。
	app.PluginStoreState.previewToken.Add(1)
	// 预览四件套与清单都在 previewMu 下改写：后台回填走同一把锁，
	// 否则「切到另一个插件」与「上一个插件预览返回」会竞争。
	app.resetPluginPreview()
	manifest := app.manifestForEntry(entry)
	app.setPluginPreviewManifest(manifest)
	if manifest != nil {
		return
	}
	// 不可用条目不必下载预览：装上也跑不起来，拉包只会浪费带宽。
	if incompatible, _ := entryIncompatibility(app.marketplaceOf(entry), entry); incompatible {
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
	marketplace := app.marketplaceOf(entry)
	token := app.PluginStoreState.previewToken.Add(1)
	app.setPluginPreviewLoading(true)

	// 无真实异步派发器（无头测试/CLI）时同步执行：构造期填入的同步兜底
	// 只是「直接调用闭包」，后台协程拿到它仍会在线程外写 UI 状态，
	// 与渲染/断言并发（-race 实测）。生产宿主注入 win.Update，不受影响。
	// 无真实异步派发器（无头测试/CLI）时**不执行**下载：无头环境没有 UI 循环，
	// 同步跑完会立刻把 Loading 翻回 false，测试断言的「进入加载态」永远看不到；
	// 后台协程又会在线程外写状态（-race 实测）。加载态保持到显式 dispose 即可，
	// 生产宿主注入 win.Update，不受这条分支影响。
	if !app.asyncDispatcher {
		return
	}

	go func() {
		result := plugin.PreviewEntryManifest(context.Background(), marketplace, entry)
		app.Dispatcher(func() { app.finishPluginPreview(token, result) })
	}()
}

// finishPluginPreview 收敛一次预览结果；调用方保证当前在 UI 线程。
func (app *ChatApp) finishPluginPreview(token uint64, result plugin.PreviewResult) {
	// 用户已经切到别的插件、或又发起了更新的预览：丢弃这次结果。
	if app.PluginStoreState.previewToken.Load() != token {
		return
	}
	if result.Err != nil {
		app.applyPluginPreview(pluginPreviewResult{Loading: false, Error: result.Err.Error()})
		return
	}
	app.applyPluginPreview(pluginPreviewResult{
		Loading:  false,
		Skills:   result.Skills,
		Commands: result.Commands,
		Manifest: result.Manifest,
	})
}

// manifestForEntry 读取插件的真实清单（安装目录 / 内置 cachePath）。
func (app *ChatApp) manifestForEntry(entry plugin.MarketplaceEntry) *plugin.Manifest {
	// 1) 已安装：读安装目录里的真实清单。
	// 用 installedState 而不是 IsPluginInstalled：云端条目在内置版已装时应复用
	// 内置目录里的清单，否则详情页会白白下载一遍同版本的包。
	if inst, ok := app.installedState(entry, app.marketplaceOf(entry)); ok {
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
		app.PluginStoreState.StatusNotice = locales.PluginStoreNoConfigurableItems(displayNameOf(entry))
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
				state.UserConfigError = locales.PluginStoreRequiredFieldMissing(userConfigLabel(field))
				return
			}
			continue
		}
		if strings.EqualFold(field.Item.Type, "number") {
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				state.UserConfigError = locales.PluginStoreFieldMustBeNumber(userConfigLabel(field))
				return
			}
		}
		cfg[field.Key] = value
	}

	if err := app.PluginStore.SetPluginUserConfig(state.UserConfigPluginID, cfg); err != nil {
		state.UserConfigError = locales.PluginStoreSaveConfigFailed(err.Error())
		return
	}

	name := state.UserConfigPluginID
	app.ClosePluginUserConfig()
	app.flashSuccess(locales.PluginStoreConfigSaved(), name)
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
			app.flashError(locales.PluginStoreUpdateEnableStateFailed(err.Error()))
			return
		}
		_ = app.PluginStore.SetPluginEnabledPersistent(pluginID, false)
		app.flashSuccess(locales.PluginStorePluginDisabled(), displayNameOf(entry))
		app.refreshInstalledIndex()
		return
	}

	newEnabled := !inst.Enabled
	if err := app.PluginStore.SetPluginEnabledPersistent(pluginID, newEnabled); err != nil {
		app.flashError(locales.PluginStoreUpdateEnableStateFailed(err.Error()))
		return
	}

	title := locales.PluginStorePluginDisabled()
	if newEnabled {
		title = locales.PluginStorePluginEnabled()
	}
	app.flashSuccess(title, inst.Name)
	app.refreshInstalledIndex()
}

// TogglePluginEnableForScope 按设置页当前 Scope 切换插件：
// 用户 Scope 写全局 enabled_plugins.json；项目 Scope 写 workspace 覆盖。
func (app *ChatApp) TogglePluginEnableForScope(p plugin.EffectivePlugin) {
	if app.PluginStore == nil {
		return
	}
	key := app.pluginScopeKey()
	if key == "" {
		app.TogglePluginEnable(p.ID)
		return
	}
	next := !p.Enabled
	if err := app.PluginStore.SetPluginEnabledForWorkspace(key, p.ID, next); err != nil {
		app.flashError(locales.PluginStoreUpdateProjectPluginStateFailed(err.Error()))
		return
	}
	title := locales.PluginStorePluginDisabledInProject()
	if next {
		title = locales.PluginStorePluginEnabledInProject()
	}
	app.flashSuccess(title, app.pluginDisplayName(p.Name))
	app.refreshInstalledIndex()
}

// ClearPluginWorkspaceOverride 删除当前项目的启停覆盖，恢复用户默认。
func (app *ChatApp) ClearPluginWorkspaceOverride(pluginID string) {
	if app.PluginStore == nil || !app.pluginScopeIsProject() {
		return
	}
	if err := app.PluginStore.ClearPluginWorkspaceOverrides(app.pluginScopeKey(), pluginID); err != nil {
		app.flashError(locales.PluginStoreRestoreDefaultFailed(err.Error()))
		return
	}
	app.flashSuccess(locales.PluginStoreRestoredUserDefault(), "")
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
		state.StatusNotice = locales.PluginStoreUpdatingTo(displayNameOf(entry), entry.Version)
	} else {
		state.StatusNotice = locales.PluginStoreInstalling(displayNameOf(entry))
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
				action := locales.PluginStoreActionInstall()
				if updating {
					action = locales.PluginStoreActionUpdate()
				}
				state.StatusNotice = locales.PluginStoreActionFailed(action, displayNameOf(entry), err.Error())
				state.NoticeIsError = true
				return
			}
			if updating {
				app.flashSuccess(locales.PluginStorePluginUpdated(),
					locales.PluginStoreUpdatedTo(displayNameOf(entry), entry.Version))
			} else {
				app.flashSuccess(locales.PluginStorePluginInstalled(),
					locales.PluginStoreInstalledWithMode(displayNameOf(entry), outcome.Mode))
			}
			app.refreshInstalledIndex()
		})
	}()
}

// flashSuccess 用 Toast 报告一次成功操作。
//
// 成功类消息是一次性的：留在列表上方的常驻横幅里既占位置又要用户手动关掉
// （截图里那条「市场目录已刷新」就是这么来的）。错误则相反，需要常驻可读，
// 仍走 flashError 的内联横幅。
func (app *ChatApp) flashSuccess(title, description string) {
	app.PluginStoreState.StatusNotice = ""
	app.PluginStoreState.NoticeIsError = false
	app.toast(feedback.ToastSuccess, title, description)
}

// flashError 用内联横幅报告失败原因（错误需要留在页面上可读）。
func (app *ChatApp) flashError(message string) {
	app.PluginStoreState.StatusNotice = message
	app.PluginStoreState.NoticeIsError = true
}

// UninstallPlugin 卸载指定插件
func (app *ChatApp) UninstallPlugin(pluginID string) {
	if app.PluginStore == nil {
		return
	}
	_ = app.PluginStore.RemoveInstalled(pluginID)
	_ = app.PluginStore.SetPluginEnabledPersistent(pluginID, false)
	app.flashSuccess(locales.PluginStorePluginUninstalled(), pluginID)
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
			app.flashSuccess(locales.PluginStoreScanComplete(),
				locales.PluginStoreFoundExternalPlugins(len(results)))
		})
	}()
}

// ImportExternalPlugin 将扫描到的本地外部插件一键导入
func (app *ChatApp) ImportExternalPlugin(candidate plugin.DiscoveredLocalPlugin, mode plugin.ImportMode) {
	app.InitPluginStore()
	rec, err := plugin.ImportLocalPlugin(app.PluginStore, candidate, mode)
	if err != nil {
		app.flashError(locales.PluginStoreImportFailed(err.Error()))
		return
	}

	app.flashSuccess(locales.PluginStorePluginImported(),
		locales.PluginStoreImportedWithMode(rec.Name, string(mode)))
	app.refreshInstalledIndex()
}

// installedRecord 把 EffectivePlugin 适配成 UI 用的安装记录。
// isBuiltinInstall 判断安装态是否来自随应用分发的内置插件。
//
// installedRecord 已经用 SourceType 区分来源（builtin / installed），
// 内置插件不能卸载：删掉目录下次启动也会重新解包。
func isBuiltinInstall(record *plugin.InstalledPluginRecord) bool {
	return record != nil && record.SourceType == "builtin"
}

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
	if !plugin.IsTrustedOfficialMarketplace(marketplace) {
		return nil, false
	}
	// 官方三条通道共享同一个插件身份：内置版安装了、云端有更新时，
	// 云端条目必须表现为「已安装 + 可更新」，而不是再装一份。
	for _, candidate := range []string{
		plugin.CloudMarketplaceID,
		plugin.OfficialMarketplaceID,
		plugin.BuiltinMarketplaceID,
	} {
		if candidate == marketplace {
			continue
		}
		if p, ok := app.PluginStoreState.installedIndex[entry.Name+"@"+candidate]; ok {
			return installedRecord(p), true
		}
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

// --------------------------------- 市场源管理 --------------------------------

// MarketplaceSourceItem 是「市场源」弹窗里的一行。
type MarketplaceSourceItem struct {
	ID          string
	Name        string
	PluginCount int
	LastUpdated string
	// Removable 表示用户可以删除：官方内置源不允许删（删了就没有插件可装）。
	Removable bool
}

// MarketplaceSources 返回市场源列表，顺序与 known_marketplaces.json 一致。
//
// 插件数优先取本地目录快照的真实条数（目录可能比登记时的 pluginCount 新），
// 没有快照时回落到登记的 pluginCount。
func (app *ChatApp) MarketplaceSources() []MarketplaceSourceItem {
	if app.PluginStore == nil {
		return nil
	}
	loaded := make(map[string]int, len(app.PluginStoreState.Catalogs))
	for _, cat := range app.PluginStoreState.Catalogs {
		loaded[cat.ID] = len(cat.Catalog.Plugins)
	}

	records := app.PluginStore.ListMarketplaces()
	items := make([]MarketplaceSourceItem, 0, len(records))
	for _, r := range records {
		count := r.PluginCount
		if n, ok := loaded[r.ID]; ok {
			count = n
		}
		items = append(items, MarketplaceSourceItem{
			ID:          r.ID,
			Name:        marketplaceDisplayName(r),
			PluginCount: count,
			LastUpdated: r.LastUpdated,
			Removable:   !plugin.IsProtectedMarketplace(r.ID),
		})
	}
	return items
}

// marketplaceDisplayName 给市场一个可读标题。
//
// 登记名常是 id 的复制品（"zcode-plugins-official"），对用户没有意义；
// 已知市场用固定中文名，其余按 id 原样显示——绝不编造。
func marketplaceDisplayName(r plugin.KnownMarketplaceRecord) string {
	switch r.ID {
	case plugin.BuiltinMarketplaceID:
		return locales.PluginStoreCoFellowOfficialMarket()
	case plugin.OfficialMarketplaceID:
		return locales.PluginStoreZCodeOfficialMarket()
	case plugin.ClaudeMarketplaceID:
		return locales.PluginStoreClaudeCodePlugins()
	}
	if strings.TrimSpace(r.Name) != "" {
		return r.Name
	}
	return r.ID
}

// RefreshMarketplaceSource 刷新单个市场源的目录快照。
func (app *ChatApp) RefreshMarketplaceSource(id string) {
	if app.PluginStore == nil || app.PluginStoreState.RefreshingSource != "" {
		return
	}
	app.PluginStoreState.RefreshingSource = id

	store := app.PluginStore
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		catalog, err := store.RefreshCatalog(ctx, id)

		app.Dispatcher(func() {
			app.PluginStoreState.RefreshingSource = ""
			if err != nil {
				app.flashError(locales.PluginStoreRefreshSourceFailed(id, err.Error()))
				return
			}
			app.loadCatalogs()
			app.refreshInstalledIndex()
			app.flashSuccess(locales.PluginStoreSourceRefreshed(),
				locales.PluginStoreSourceWithPluginCount(id, len(catalog.Plugins)))
		})
	}()
}

// RemoveMarketplaceSource 删除一个市场源及其目录快照。
// 已安装的插件不受影响：卸载插件是「插件管理」里的独立动作。
func (app *ChatApp) RemoveMarketplaceSource(id string) {
	if app.PluginStore == nil {
		return
	}
	if plugin.IsProtectedMarketplace(id) {
		app.flashError(locales.PluginStoreBuiltinMarketCannotDelete())
		return
	}
	if err := app.PluginStore.RemoveMarketplace(id); err != nil {
		app.flashError(locales.PluginStoreRemoveSourceFailed(err.Error()))
		return
	}
	app.PluginStoreState.Catalogs = nil
	app.loadCatalogs()
	app.refreshInstalledIndex()
	app.flashSuccess(locales.PluginStoreSourceRemoved(), id)
}

// OpenAddMarketModal 打开「添加插件市场」弹窗并清空上次的输入与错误。
func (app *ChatApp) OpenAddMarketModal() {
	app.PluginStoreState.AddMarketOpen = true
	app.PluginStoreState.AddMarketID = ""
	app.PluginStoreState.AddMarketURL = ""
	app.PluginStoreState.AddMarketError = ""
	app.PluginStoreState.AddMarketBusy = false
}

// CloseAddMarketModal 关闭弹窗并清空草稿，避免残留上次失败的输入。
func (app *ChatApp) CloseAddMarketModal() {
	app.PluginStoreState.AddMarketOpen = false
	app.PluginStoreState.AddMarketID = ""
	app.PluginStoreState.AddMarketURL = ""
	app.PluginStoreState.AddMarketError = ""
	app.PluginStoreState.AddMarketBusy = false
}

// SubmitAddMarket 校验输入、登记市场并立即拉一次目录。
//
// 先拉目录再算成功：登记一个拉不到目录的地址只会让列表多一行空白，
// 用户在弹窗里当场看到失败原因比事后排查便宜得多。
func (app *ChatApp) SubmitAddMarket() {
	state := &app.PluginStoreState
	if app.PluginStore == nil || state.AddMarketBusy {
		return
	}

	source, err := parseMarketplaceInput(state.AddMarketURL)
	if err != nil {
		state.AddMarketError = err.Error()
		return
	}

	id := strings.TrimSpace(state.AddMarketID)
	if id == "" {
		id = deriveMarketplaceID(source)
	}
	if id == "" {
		state.AddMarketError = locales.PluginStoreCannotDeriveMarketID()
		return
	}
	for _, existing := range app.PluginStore.ListMarketplaces() {
		if existing.ID == id {
			state.AddMarketError = locales.PluginStoreMarketIDExists(id)
			return
		}
	}

	state.AddMarketBusy = true
	state.AddMarketError = ""

	store := app.PluginStore
	record := plugin.KnownMarketplaceRecord{
		ID:      id,
		Name:    id,
		Source:  source,
		AddedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := store.AddMarketplace(record); err != nil {
		state.AddMarketBusy = false
		state.AddMarketError = locales.PluginStoreRegisterMarketFailed(err.Error())
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		catalog, refreshErr := store.RefreshCatalog(ctx, id)

		app.Dispatcher(func() {
			state.AddMarketBusy = false
			if refreshErr != nil {
				// 登记成功但拉不到目录：保留记录会让用户看到一行永远空白的市场，
				// 直接回滚更诚实——失败这件事在弹窗里已经说清楚了。
				_ = store.RemoveMarketplace(id)
				state.AddMarketError = locales.PluginStoreReadMarketCatalogFailed(refreshErr.Error())
				return
			}
			app.CloseAddMarketModal()
			app.PluginStoreState.Catalogs = nil
			app.loadCatalogs()
			app.refreshInstalledIndex()
			app.flashSuccess(locales.PluginStoreSourceAdded(),
				locales.PluginStoreSourceWithPluginCount(id, len(catalog.Plugins)))
		})
	}()
}

// parseMarketplaceInput 把用户输入的地址解析成市场源描述。
//
// 支持三种输入：完整 http(s) 地址（直接取 marketplace.json）、
// GitHub "owner/repo" 简写与仓库地址（按 raw.githubusercontent 约定探测）、
// 以及以 file:// 或绝对路径给出的本地目录。
func parseMarketplaceInput(raw string) (plugin.MarketplaceSource, error) {
	input := strings.TrimSpace(raw)
	if input == "" {
		return plugin.MarketplaceSource{}, errors.New(locales.PluginStoreEnterMarketAddress())
	}

	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		// GitHub 仓库地址走 github 源，才能按约定探测 .cofellow-plugin /
		// .claude-plugin 与仓库根的 marketplace.json；其余按通用 URL 直接取目录文件。
		if repo := githubRepoFromAddress(input); repo != "" {
			return plugin.MarketplaceSource{Type: plugin.SourceTypeGitHub, Repo: repo}, nil
		}
		return plugin.MarketplaceSource{Type: plugin.SourceTypeURL, URL: input}, nil
	}

	// "owner/repo" 简写：不含协议、只有一个斜杠、不含空格。
	if parts := strings.Split(input, "/"); len(parts) == 2 &&
		!strings.Contains(input, " ") && parts[0] != "" && parts[1] != "" {
		return plugin.MarketplaceSource{Type: plugin.SourceTypeGitHub, Repo: input}, nil
	}

	if path := strings.TrimPrefix(input, "file://"); filepath.IsAbs(path) {
		return plugin.MarketplaceSource{
			Type: plugin.SourceTypeDirectory,
			URL:  path,
			Path: path,
		}, nil
	}

	return plugin.MarketplaceSource{}, errors.New(locales.PluginStoreUnrecognizedAddress())
}

// deriveMarketplaceID 用地址推导一个稳定的市场 id。
func deriveMarketplaceID(source plugin.MarketplaceSource) string {
	base := source.Repo
	if base == "" {
		base = source.Path
	}
	if base == "" {
		base = source.URL
	}
	base = strings.TrimSpace(base)
	base = strings.TrimSuffix(base, "/")
	base = strings.TrimPrefix(base, "file://")

	// 取最后一段并去掉已知后缀，避免 id 变成整条 URL。
	if idx := strings.LastIndexAny(base, "/:"); idx >= 0 && idx+1 < len(base) {
		base = base[idx+1:]
	}
	base = strings.TrimSuffix(base, ".git")
	base = strings.TrimSuffix(base, ".json")
	if base == "marketplace" {
		// ".../marketplace.json" 这类地址的最后一段没有区分度，回落到父目录名。
		trimmed := strings.TrimSuffix(strings.TrimSuffix(source.URL, "/"), "/marketplace.json")
		if idx := strings.LastIndex(trimmed, "/"); idx >= 0 && idx+1 < len(trimmed) {
			base = trimmed[idx+1:]
		}
	}
	return base
}

// githubRepoFromAddress 从 GitHub 地址解析 "owner/repo"，非 GitHub 返回空串。
func githubRepoFromAddress(raw string) string {
	trimmed := strings.TrimSuffix(strings.TrimSpace(raw), ".git")
	trimmed = strings.TrimSuffix(trimmed, "/")

	for _, prefix := range []string{
		"https://github.com/", "http://github.com/",
		"git@github.com:", "ssh://git@github.com/",
	} {
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(trimmed, prefix), "/")
		if len(parts) < 2 {
			return ""
		}
		return parts[0] + "/" + parts[1]
	}
	// raw.githubusercontent.com/owner/repo/ref/path
	if rest, ok := strings.CutPrefix(trimmed, "https://raw.githubusercontent.com/"); ok {
		parts := strings.Split(rest, "/")
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
	}
	return ""
}

// FetchCatalogs 从已知市场的公开源拉取目录（无本地 ZCode 安装时的主要入口）。
func (app *ChatApp) FetchCatalogs() {
	if app.PluginStore == nil || app.PluginStoreState.IsFetchingCatalogs {
		return
	}
	app.PluginStoreState.IsFetchingCatalogs = true
	app.PluginStoreState.StatusNotice = locales.PluginStoreFetchingCatalogs()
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
				app.flashError(locales.PluginStoreFetchCatalogsFailed(err.Error()))
				return
			}
			app.flashSuccess(locales.PluginStoreCatalogsFetched(), locales.PluginStoreMarketCount(refreshed))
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

	// 装完/启停插件后技能与 `/` 菜单都可能变化：清空 UI 快照缓存，
	// 否则下一次打开 `/` 面板仍会展示旧的插件命令与已下线技能。
	app.InvalidateSkillsCache()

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

// cloudCatalog 返回 CoFellow 云端官方目录快照（未拉取时为 nil）。
func (state *PluginStoreState) cloudCatalog() *plugin.MarketplaceManifest {
	for _, c := range state.Catalogs {
		if c.ID == plugin.CloudMarketplaceID {
			return c.Catalog
		}
	}
	return nil
}

// CatalogDiagnostic 返回当前目录装载状态，用于空态提示。
func (state *PluginStoreState) CatalogDiagnostic() string {
	if len(state.Catalogs) == 0 {
		return locales.PluginStoreNoLocalCatalogSnapshot()
	}
	if state.officialCatalog() == nil {
		return locales.PluginStoreOfficialCatalogMissing()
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

// categoryOf 返回条目的原始分类（条目字段优先，其次 listing）。
func categoryOf(entry plugin.MarketplaceEntry) string {
	category := strings.TrimSpace(entry.Category)
	if category == "" && entry.Listing != nil {
		category = strings.TrimSpace(entry.Listing.Category)
	}
	return category
}

// pluginCategoryChipLimit 是分类筛选器默认展示的胶囊数。
//
// 真实官方目录有 18 个分类；全铺开会把插件列表挤到首屏之外，
// 默认给高频的几个，其余折进「更多分类」。
const pluginCategoryChipLimit = 7

// pluginCategoryEntry 是分类筛选器的一项：目录里的分类值 → 展示标签。
type pluginCategoryEntry struct {
	Key   string
	Label string
}

// pluginCategoryLabels 是商店分类筛选器的固定顺序：目录分类值 → 展示标签。
//
// 顺序是特意排的：日常使用频率高的（开发者工具、生产力）在前，
// 「其它」兜底放最后。分类值来自官方 ZCode 目录与云端市场，两边一致。
//
// 用函数而不是包级变量：标签要跟随当前语言，包级变量会在 init 时把语言固化。
func pluginCategoryLabels() []pluginCategoryEntry {
	return []pluginCategoryEntry{
		{Key: "", Label: locales.PluginStoreCategoryAll()},
		{Key: "developer-tools", Label: locales.PluginStoreCategoryDeveloperTools()},
		{Key: "productivity", Label: locales.PluginStoreCategoryProductivity()},
		{Key: "utilities", Label: locales.PluginStoreCategoryUtilities()},
		{Key: "design", Label: locales.PluginStoreCategoryDesign()},
		{Key: "finance", Label: locales.PluginStoreCategoryFinance()},
		{Key: "游戏/3D", Label: locales.PluginStoreCategoryGames3D()},
	}
}

// pluginCategoryLabel 把分类值翻成当前语言的标签；未知分类原样返回。
func pluginCategoryLabel(category string) string {
	for _, item := range pluginCategoryLabels() {
		if item.Key == category {
			return item.Label
		}
	}
	return category
}

// AvailableCategories 返回当前目录里真实存在的分类（含开头的「全部」空串）。
//
// 顺序：先用固定高频分类（pluginCategoryLabels），再接目录里的其它分类
// （按条数降序，同数按字典序）。真实官方目录有 18 个分类，全按字母序排会把
// 「developer-tools」这种最常用的挤出首屏，按条数排至少让密度高的靠前。
// 只返回实际有条目的分类：摆一个点不出任何东西的分类，等于告诉用户筛选坏了。
func (state *PluginStoreState) AvailableCategories() []string {
	counts := make(map[string]int)
	for _, item := range state.scopedEntries() {
		if item.Incompatible && !state.ShowIncompatible {
			continue
		}
		if c := categoryOf(item.Entry); c != "" {
			counts[c]++
		}
	}

	available := []string{""}
	seen := make(map[string]bool, len(counts))
	for _, item := range pluginCategoryLabels() {
		if item.Key == "" {
			continue
		}
		if counts[item.Key] > 0 {
			available = append(available, item.Key)
			seen[item.Key] = true
		}
	}
	extra := make([]string, 0, len(counts))
	for c := range counts {
		if !seen[c] {
			extra = append(extra, c)
		}
	}
	sort.Slice(extra, func(i, j int) bool {
		if counts[extra[i]] != counts[extra[j]] {
			return counts[extra[i]] > counts[extra[j]]
		}
		return extra[i] < extra[j]
	})
	return append(available, extra...)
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

// scopedEntries 返回全部已装载市场的条目（带来源信息）。
//
// 不再按「公开 / 社区 / 个人」切分：那是照搬原版 ZCode 的信息架构，而 CoFellow
// 只接自有市场 + 用户显式添加的源，分段只会把同一份目录切成三块让人找不到东西。
// 现在是一个列表：官方的内置插件与用户添加的源按插件类别混排。
func (state *PluginStoreState) scopedEntries() []sourcedEntry {
	var out []sourcedEntry
	for _, cat := range state.Catalogs {
		for _, p := range cat.Catalog.Plugins {
			item := sourcedEntry{Marketplace: cat.ID, MarketplaceName: cat.Name, Entry: p}
			item.Incompatible, item.Reason = entryIncompatibility(item.Marketplace, p)
			out = append(out, item)
		}
	}
	return dedupeOfficialEntries(out)
}

// dedupeOfficialEntries 合并可信官方来源的同名条目：云端 > ZCode 官方 > 内置快照。
//
// 只处理同一个发布者的三条分发通道；用户自建市场里的同名插件原样保留，
// 因为那是另一个发布者，不能按名字吃掉。
//
// 图标不在这里处理：三条通道的快照更新节奏不同步，缺图标的条目需要从同名
// 条目借图标，那是装载期的事（plugin.BackfillOfficialIcons），这样 Web 端
// 与桌面端共用同一份修补结果。
func dedupeOfficialEntries(entries []sourcedEntry) []sourcedEntry {
	best := make(map[string]int, len(entries))
	for _, item := range entries {
		priority := plugin.OfficialMarketplacePriority(item.Marketplace)
		if priority < 0 {
			continue
		}
		if current, ok := best[item.Entry.Name]; !ok || priority < current {
			best[item.Entry.Name] = priority
		}
	}
	if len(best) == 0 {
		return entries
	}

	out := make([]sourcedEntry, 0, len(entries))
	for _, item := range entries {
		if priority := plugin.OfficialMarketplacePriority(item.Marketplace); priority >= 0 && best[item.Entry.Name] != priority {
			continue
		}
		out = append(out, item)
	}
	return out
}

// sourcedEntry 目录条目 + 它所属市场，避免同名插件跨市场混淆。
type sourcedEntry struct {
	Marketplace     string
	MarketplaceName string
	Entry           plugin.MarketplaceEntry
	// Incompatible 表示该条目在当前纯 Go 运行时跑不起来；Reason 是给用户看的原因。
	Incompatible bool
	Reason       string
}

// entryIncompatibility 判定商店条目能否在当前运行时真正工作。
//
// 只对 ZCode 官方目录生效：同名插件如果是用户自建市场提供的，按名字一刀切
// 会误伤（用户完全可以自己写一个叫 design 的插件）。
func entryIncompatibility(marketplaceID string, entry plugin.MarketplaceEntry) (bool, string) {
	if marketplaceID != plugin.OfficialMarketplaceID {
		return false, ""
	}
	reason, coupled := plugin.IsZCodeCoupledPlugin(entry.Name)
	if !coupled {
		return false, ""
	}
	return true, reason
}

// HiddenIncompatibleCount 返回因强耦合而被隐藏的条目数（不受搜索与分页影响）。
func (state *PluginStoreState) HiddenIncompatibleCount() int {
	if state.ShowIncompatible {
		return 0
	}
	count := 0
	for _, item := range state.scopedEntries() {
		if item.Incompatible {
			count++
		}
	}
	return count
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
	all := state.scopedEntries()
	entries := make([]sourcedEntry, 0, len(all))
	for _, item := range all {
		if item.Incompatible && !state.ShowIncompatible {
			continue
		}
		entries = append(entries, item)
	}

	query := strings.ToLower(strings.TrimSpace(state.SearchQuery))
	category := strings.TrimSpace(state.CategoryFilter)
	if query == "" && category == "" {
		return entries
	}

	matched := make([]sourcedEntry, 0, len(entries))
	for _, item := range entries {
		if entryMatchesFilter(item.Entry, query, category) {
			matched = append(matched, item)
		}
	}
	return matched
}

// entryMatchesFilter 是筛选的唯一判据（分类为硬性收窄，关键字覆盖标签等）。
//
// 抽成纯函数是为了让「分类 + 搜索」的组合语义能被单测直接验证，
// 而不必依赖磁盘上的真实市场快照。
func entryMatchesFilter(entry plugin.MarketplaceEntry, query, category string) bool {
	// 分类是硬性收窄：选了「开发者工具」就不该出现生产力插件，
	// 即使它的描述里恰好含有关键字。
	if category != "" && !strings.EqualFold(categoryOf(entry), category) {
		return false
	}
	if query == "" {
		return true
	}
	return entryMatchesQuery(entry, query)
}

// entryMatchesQuery 判断条目是否命中搜索关键字。
//
// 覆盖名称、展示名、描述、分类、作者与标签：目录里作者和标签是最容易被
// 用来找插件的信息（「哪个插件能看 pdf」往往命中标签而不是描述）。
func entryMatchesQuery(entry plugin.MarketplaceEntry, query string) bool {
	fields := []string{
		entry.Name,
		displayNameOf(entry),
		entry.Description,
		categoryOf(entry),
		entry.Author,
	}
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), query) {
			return true
		}
	}
	for _, tag := range entry.Tags {
		if strings.Contains(strings.ToLower(tag), query) {
			return true
		}
	}
	return false
}

// featuredPluginNames 汇总各市场目录声明的推荐插件名（按目录优先级去重）。
//
// 目录已经按官方来源优先级排序，云端市场的 featured 先出现，因此推荐位
// 可以随云端目录更新，而不需要跟客户端发版。
func (state *PluginStoreState) featuredPluginNames() []string {
	seen := make(map[string]bool)
	var names []string
	for _, cat := range state.Catalogs {
		if cat.Catalog == nil {
			continue
		}
		for _, name := range cat.Catalog.Featured {
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// featuredEntries 按推荐顺序挑出条目，并标记它们已被推荐位消费。
func (state *PluginStoreState) featuredEntries(entries []sourcedEntry) ([]sourcedEntry, []bool) {
	used := make([]bool, len(entries))
	names := state.featuredPluginNames()
	if len(names) == 0 {
		return nil, used
	}

	first := make(map[string]int, len(entries))
	for i, e := range entries {
		if _, ok := first[e.Entry.Name]; !ok {
			first[e.Entry.Name] = i
		}
	}

	out := make([]sourcedEntry, 0, len(names))
	for _, name := range names {
		if i, ok := first[name]; ok {
			out = append(out, entries[i])
			used[i] = true
		}
	}
	return out, used
}

// GroupedPlugins 按「应用插件 / 开发者工具」分组返回条目，并按分页窗口截断。
//
// 每个分组带 Total（真实条目数）与 HasMore（是否还有未渲染的页），UI 据此渲染
// 「显示更多（还剩 N）」。搜索时不分页：命中结果通常很少，且用户明确想要全部。
// pluginSectionLabel 返回插件市场分区的展示名（随界面语言）。
func pluginSectionLabel(name string) string {
	switch name {
	case PluginSectionFeatured:
		return locales.PluginStoreSectionFeatured()
	case PluginSectionApps:
		return locales.PluginStoreSectionApps()
	case PluginSectionDev:
		return locales.PluginStoreSectionDev()
	}
	return name
}

func (state *PluginStoreState) GroupedPlugins() []PluginSection {
	entries := state.FilterSourcedPlugins()
	buckets := map[string][]sourcedEntry{}

	// 推荐分组由市场目录的 featured 列表驱动（云端市场可远程调整），
	// 命中的条目从普通分组里移走，避免同一插件在首屏出现两次。
	featured, used := state.featuredEntries(entries)
	for i, e := range entries {
		if used[i] {
			continue
		}
		key := groupOf(e.Entry)
		buckets[key] = append(buckets[key], e)
	}

	order := []string{PluginSectionApps, PluginSectionDev}
	paginate := strings.TrimSpace(state.SearchQuery) == ""

	sections := make([]PluginSection, 0, len(order)+1)
	if len(featured) > 0 {
		sections = append(sections, PluginSection{
			Name:      PluginSectionFeatured,
			Items:     featured,
			Collapsed: state.SectionCollapsed[PluginSectionFeatured],
			Total:     len(featured),
		})
	}
	for _, name := range order {
		items := buckets[name]
		if len(items) == 0 {
			continue
		}
		sort.SliceStable(items, func(i, j int) bool {
			return strings.ToLower(displayNameOf(items[i].Entry)) < strings.ToLower(displayNameOf(items[j].Entry))
		})

		section := PluginSection{
			Name:      name,
			Items:     items,
			Collapsed: state.SectionCollapsed[name],
			Total:     len(items),
		}
		if paginate {
			limit := state.sectionLimit(name)
			if limit < len(items) {
				section.Items = items[:limit]
				section.HasMore = true
			}
		}
		sections = append(sections, section)
	}
	return sections
}

// sectionLimit 返回指定分组当前的渲染上限（至少一页）。
func (state *PluginStoreState) sectionLimit(section string) int {
	limit := state.SectionLimit[section]
	if limit <= 0 {
		limit = pluginListPageSize
	}
	return limit
}

// ShowMoreSection 「显示更多」：把该分组的渲染上限再推进一页。
func (state *PluginStoreState) ShowMoreSection(section string) {
	if state.SectionLimit == nil {
		state.SectionLimit = make(map[string]int)
	}
	state.SectionLimit[section] = state.sectionLimit(section) + pluginListPageSize
}

// PluginSection 商店列表中的单个分类区块
type PluginSection struct {
	Name      string
	Items     []sourcedEntry // 当前实际渲染的条目（可能被分页截断）
	Collapsed bool
	Total     int  // 该分组的真实条目总数
	HasMore   bool // 是否还有未渲染的条目
}
