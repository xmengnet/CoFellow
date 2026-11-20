package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"zcode-go/internal/config"
)

// SettingsSectionID 设置页左侧一级分类 ID
type SettingsSectionID string

const (
	// 基础设置
	SettingsSectionGeneral       SettingsSectionID = "general"
	SettingsSectionAppearance    SettingsSectionID = "appearance"
	SettingsSectionModelProvider SettingsSectionID = "modelProvider"
	SettingsSectionBrowser       SettingsSectionID = "browser"
	SettingsSectionRemoteDevices SettingsSectionID = "remoteDevices"
	SettingsSectionComputerUse   SettingsSectionID = "computerUse"
	SettingsSectionShortcuts     SettingsSectionID = "shortcuts"

	// Agent 能力
	SettingsSectionPersonalization SettingsSectionID = "personalization"
	SettingsSectionMemory          SettingsSectionID = "memory"
	SettingsSectionSubagents       SettingsSectionID = "subagents"
	SettingsSectionPlugin          SettingsSectionID = "plugin"
	SettingsSectionMCP             SettingsSectionID = "mcp"
	SettingsSectionSkill           SettingsSectionID = "skill"
	SettingsSectionCommands        SettingsSectionID = "commands"
	SettingsSectionHooks           SettingsSectionID = "hooks"

	// 数据与统计
	SettingsSectionDataSync SettingsSectionID = "dataSync"
	SettingsSectionUsage    SettingsSectionID = "usage"
	SettingsSectionProjects SettingsSectionID = "projects"
	SettingsSectionArchives SettingsSectionID = "archives"
	// SettingsSectionImport 从原生 ZCode 导入记忆与会话（见 docs/zcode-import-onboarding-spec.md）。
	SettingsSectionImport SettingsSectionID = "import"
)

// SettingsSectionMeta 导航项元数据
type SettingsSectionMeta struct {
	ID    SettingsSectionID
	Label string
	Icon  func() *ui.SVG
}

// SettingsNavGroup 导航分组（左侧边栏的分组标题 + 条目）
type SettingsNavGroup struct {
	Title    string
	Sections []SettingsSectionMeta
}

// SettingsNavGroups 与原版设置侧栏一致的三段分组
var SettingsNavGroups = []SettingsNavGroup{
	{
		Title: "基础设置",
		Sections: []SettingsSectionMeta{
			{ID: SettingsSectionGeneral, Label: "常规", Icon: lucide.SlidersHorizontal},
			{ID: SettingsSectionAppearance, Label: "外观", Icon: lucide.Palette},
			{ID: SettingsSectionModelProvider, Label: "模型设置", Icon: lucide.Box},
			{ID: SettingsSectionBrowser, Label: "浏览器控制", Icon: lucide.Compass},
			{ID: SettingsSectionRemoteDevices, Label: "远程设备", Icon: lucide.MonitorSmartphone},
			{ID: SettingsSectionComputerUse, Label: "电脑控制", Icon: lucide.Monitor},
			{ID: SettingsSectionShortcuts, Label: "键盘快捷键", Icon: lucide.Keyboard},
		},
	},
	{
		Title: "Agent 能力",
		Sections: []SettingsSectionMeta{
			{ID: SettingsSectionPersonalization, Label: "个性化", Icon: lucide.User},
			{ID: SettingsSectionMemory, Label: "记忆", Icon: lucide.Brain},
			{ID: SettingsSectionSubagents, Label: "子智能体", Icon: lucide.Users},
			{ID: SettingsSectionPlugin, Label: "插件", Icon: lucide.Plug},
			{ID: SettingsSectionMCP, Label: "MCP 服务器", Icon: lucide.Server},
			{ID: SettingsSectionSkill, Label: "技能", Icon: lucide.Sparkles},
			{ID: SettingsSectionCommands, Label: "命令", Icon: lucide.Terminal},
			{ID: SettingsSectionHooks, Label: "钩子", Icon: lucide.Anchor},
		},
	},
	{
		Title: "数据与统计",
		Sections: []SettingsSectionMeta{
			{ID: SettingsSectionDataSync, Label: "数据同步", Icon: lucide.RefreshCw},
			{ID: SettingsSectionUsage, Label: "使用统计", Icon: lucide.ChartBar},
			{ID: SettingsSectionProjects, Label: "项目", Icon: lucide.Folder},
			{ID: SettingsSectionArchives, Label: "归档管理", Icon: lucide.Archive},
			{ID: SettingsSectionImport, Label: "导入 ZCode 数据", Icon: lucide.HardDriveDownload},
		},
	},
}

// settingsSectionLabel 返回分区展示名
func settingsSectionLabel(id SettingsSectionID) string {
	for _, g := range SettingsNavGroups {
		for _, s := range g.Sections {
			if s.ID == id {
				return s.Label
			}
		}
	}
	return "设置"
}

// SettingsModelDraft 模型新增/编辑弹窗草稿
type SettingsModelDraft struct {
	Open      bool
	Provider  string // 目标供应商 ID
	Editing   string // 正在编辑的模型 ID（空=新增）
	ID        string
	Name      string
	Context   int
	Output    int
	Vision    bool
	Tools     bool
	Reasoning bool
	// ReasoningLevels 是模型真实可用的档位列表（可含 none/max/xhigh/ultra）。
	// Reasoning 仅表示“是否支持思考档位”，保存时以本列表为事实；
	// 旧版本用它来强制写入 low/medium/high，导致四/五档模型被覆盖成三档。
	ReasoningLevels []string
	Error           string

	// ContextValue / OutputValue 是上面两个 int 的浮点镜像，仅供 field.InputNumber 绑定。
	//
	// 为什么需要它们：Lobe 的 InputNumber 只接受 *float64，而这两个字段是 int。
	// 旧实现在渲染时用局部变量 `fmt.Sprintf("%d", d.Context)` 喂给 field.Input，
	// 输入写进局部变量、CommitModelDialog 仍读 d.Context —— 两个输入框等于完全无效。
	//
	// 读写方向是单向的、由渲染与保存两个时机驱动：
	//   - 打开弹窗 / 每帧渲染：int → float（syncModelDialogNumbers），用户看到真实值；
	//   - 点保存：float → int（commitModelDialogNumbers），输入框是唯一写入路径。
	// int 字段仍是持久化事实，外部代码（含测试）可以直接写 Context/Output，
	// 渲染时会被投影进镜像，不会被陈旧镜像覆盖。
	ContextValue float64
	OutputValue  float64
	// NumbersEdited 表示用户通过弹窗里的输入框改过 Context/Output。
	// 由渲染层的 InputNumber.Changed() 置位，保存时据此决定是否用镜像覆盖 int。
	// 这样 int 字段始终是持久化事实：程序化写入（导入、测试）不会被陈旧镜像冲掉。
	NumbersEdited bool
}

// syncModelDialogNumbers 把 int 字段投影到浮点镜像（打开弹窗与渲染时调用）。
// 用户已经编辑过输入框时不回写，否则每帧都会把用户的输入重置成旧值。
func (d *SettingsModelDraft) syncModelDialogNumbers() {
	if d.NumbersEdited {
		return
	}
	d.ContextValue = float64(d.Context)
	d.OutputValue = float64(d.Output)
}

// commitModelDialogNumbers 把用户在输入框里改过的值写回 int 字段。
func (d *SettingsModelDraft) commitModelDialogNumbers() {
	if !d.NumbersEdited {
		return
	}
	d.Context = nonNegativeInt(d.ContextValue)
	d.Output = nonNegativeInt(d.OutputValue)
}

func nonNegativeInt(v float64) int {
	if v != v || v < 0 { // NaN 或负数
		return 0
	}
	return int(v)
}

// SettingsDraft 设置界面编辑草稿实体
type SettingsDraft struct {
	// 供应商与选择（编辑副本，保存时写回配置）
	Providers          []config.ProviderConfig
	SelectedProviderID string
	Selection          config.Selection

	// 模型列表新增/编辑弹窗
	ModelDialog SettingsModelDraft

	// 连接测试与保存状态反馈
	IsTestingConnection bool
	TestResultSuccess   bool
	TestResultMessage   string
	SaveResultMessage   string

	// 在线拉取模型列表状态
	IsFetchingModels   bool
	FetchResultMessage string
	FetchSuccess       bool

	// 常规设置字段
	WorkspaceRoot  string
	ConfigPath     string
	DataDir        string
	PermissionMode string

	// 外观设置（主题 / 字号 / 代码显示），保存时整体写回 config.Appearance
	Appearance config.AppearanceConfig
	// 快捷键设置（commandId -> 按键串），保存时写回 config.Shortcuts
	Shortcuts     map[string]string
	ShortcutQuery string // 快捷键列表过滤词

	// 项目管理页的临时 UI 状态（搜索 / 勾选 / 移除确认）。
	// 不写配置；SettingsFromConfig 重建草稿时自然清空。
	ProjectManager ProjectManagerState

	// 归档管理页的临时 UI 状态（搜索 / 分组折叠 / 删除确认）。
	ArchiveManager ArchiveManagerState

	// 记忆设置页的临时浏览状态（目录快照 / 选中项目 / 搜索词 / 错误）。
	// 不写配置；开关本身由 ChatApp.MemoryEnabled 独占。
	MemoryManager MemoryManagerState

	// 使用统计页的扫描快照：Loaded=false 时渲染前重扫一次，
	// 轮次结束或点刷新会把它置为 false。
	UsageStats usageStatsState

	// NavScrolledTo 记录已经滚动到可见区域的分区：只在切换分区时滚动一次，
	// 避免每帧 ScrollIntoView 抢走用户手动滚动。
	NavScrolledTo SettingsSectionID
}

// Provider 返回当前选中的供应商（可能为 nil）。
func (d *SettingsDraft) Provider() *config.ProviderConfig {
	for i := range d.Providers {
		if d.Providers[i].ID == d.SelectedProviderID {
			return &d.Providers[i]
		}
	}
	return nil
}

// ProviderByID 按 ID 取编辑副本中的供应商。
func (d *SettingsDraft) ProviderByID(id string) *config.ProviderConfig {
	for i := range d.Providers {
		if d.Providers[i].ID == id {
			return &d.Providers[i]
		}
	}
	return nil
}

// SelectProvider 切换选中的供应商，并把选择指向它的第一个模型。
func (d *SettingsDraft) SelectProvider(id string) {
	d.SelectedProviderID = id
	p := d.Provider()
	if p == nil {
		return
	}
	d.Selection.ProviderID = id
	if _, ok := p.ModelByID(d.Selection.ModelID); !ok {
		d.Selection.ModelID = ""
		if len(p.Models) > 0 {
			d.Selection.ModelID = p.Models[0].ID
		}
	}
}

// ActiveProvider 返回当前选择的供应商（可能为 nil）。
func (d *SettingsDraft) ActiveProvider() *config.ProviderConfig {
	return d.ProviderByID(d.Selection.ProviderID)
}

// ActiveModel 返回当前选择的模型。
func (d *SettingsDraft) ActiveModel() (config.ModelSpec, bool) {
	p := d.ActiveProvider()
	if p == nil {
		return config.ModelSpec{}, false
	}
	if m, ok := p.ModelByID(d.Selection.ModelID); ok {
		return m, true
	}
	if len(p.Models) > 0 {
		return p.Models[0], true
	}
	return config.ModelSpec{}, false
}

// ProviderList 返回全部供应商（含已关闭的，由 UI 置灰展示）。
func (d *SettingsDraft) ProviderList() []config.ProviderConfig {
	return d.Providers
}

// EnabledProviders 返回已启用的供应商。
func (d *SettingsDraft) EnabledProviders() []config.ProviderConfig {
	var out []config.ProviderConfig
	for _, p := range d.Providers {
		if !p.Disabled {
			out = append(out, p)
		}
	}
	return out
}

// SettingsFromConfig 从配置装配设置草稿（调用方需持有锁）
func SettingsFromConfig(cfg *config.AppConfig, workspaceRoot, permission string) SettingsDraft {
	// 外观偏好从磁盘配置读取（LoadConfig 已 Normalize），不能在打开面板时重置成默认值，
	// 否则用户改过的主题/字号会在下次打开设置时被悄悄改回。
	appearance := cfg.Appearance
	appearance.Normalize()

	return SettingsDraft{
		Providers:          append([]config.ProviderConfig(nil), cfg.Providers...),
		SelectedProviderID: cfg.Selection.ProviderID,
		Selection:          cfg.Selection,
		ConfigPath:         config.ConfigFilePath(),
		DataDir:            config.AppHome(),
		WorkspaceRoot:      workspaceRoot,
		PermissionMode:     permission,
		Appearance:         appearance,
		Shortcuts:          config.NormalizeShortcuts(cfg.Shortcuts),
	}
}

// ReasoningLevelLabel 思考档位的中文展示名。
func ReasoningLevelLabel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case config.ReasoningNone:
		return "关闭"
	case config.ReasoningMin:
		return "极低"
	case config.ReasoningLow:
		return "低"
	case config.ReasoningMedium:
		return "中"
	case config.ReasoningHigh:
		return "高"
	case config.ReasoningXHigh:
		return "极高"
	case config.ReasoningMax:
		return "最高"
	case config.ReasoningUltra:
		return "极致"
	}
	return level
}
