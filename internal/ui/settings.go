package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/locales"
)

// SettingsSectionID 设置页左侧一级分类 ID
type SettingsSectionID string

const (
	// 基础设置
	SettingsSectionGeneral       SettingsSectionID = "general"
	SettingsSectionAppearance    SettingsSectionID = "appearance"
	SettingsSectionModelProvider SettingsSectionID = "modelProvider"
	SettingsSectionShortcuts     SettingsSectionID = "shortcuts"
	// SettingsSectionRemote 移动端远程控制（扫码配对、设备管理）。
	// 归在「基础设置」组：它与数据目录/应用行为一样是全局开关，
	// 不属于 Agent 能力，也不属于统计。
	SettingsSectionRemote SettingsSectionID = "remote"

	// Agent 能力
	SettingsSectionPersonalization SettingsSectionID = "personalization"
	// SettingsSectionAgentBehavior 汇集 Agent 的工具策略、消息输入与提问行为
	// （原版「行为与工具」分区）。这些设置以前散落在「常规」页。
	SettingsSectionAgentBehavior SettingsSectionID = "agentBehavior"
	SettingsSectionMemory        SettingsSectionID = "memory"
	// SettingsSectionKnowledge 知识库的全局配置：嵌入/重排模型、默认分块与检索参数、
	// 存储与索引概览。与「记忆」并列放在 Agent 组：两者都是供 Agent 使用的资料面。
	SettingsSectionKnowledge SettingsSectionID = "knowledge"
	// SettingsSectionVoice 语音输入：选择转写模型与识别语言。
	// 与知识库并列——两者都是「给某个功能指定一个专用模型」的配置面。
	SettingsSectionVoice     SettingsSectionID = "voice"
	SettingsSectionSubagents SettingsSectionID = "subagents"
	SettingsSectionPlugin    SettingsSectionID = "plugin"
	SettingsSectionMCP       SettingsSectionID = "mcp"
	SettingsSectionSkill     SettingsSectionID = "skill"
	SettingsSectionHooks     SettingsSectionID = "hooks"

	// 数据与统计
	SettingsSectionUsage    SettingsSectionID = "usage"
	SettingsSectionProjects SettingsSectionID = "projects"
	// SettingsSectionWorktrees 按设备管理本机所有受管 worktree（对齐原版设置页）。
	SettingsSectionWorktrees SettingsSectionID = "worktrees"
	SettingsSectionArchives  SettingsSectionID = "archives"
	// SettingsSectionImport 从原生 ZCode 导入记忆与会话（见 docs/status/zcode-import-onboarding-spec.md）。
	SettingsSectionImport SettingsSectionID = "import"
)

// SettingsSectionMeta 导航项元数据
type SettingsSectionMeta struct {
	ID    SettingsSectionID
	Label func() string
	Icon  func() *ui.SVG
}

// SettingsNavGroup 导航分组（左侧边栏的分组标题 + 条目）
type SettingsNavGroup struct {
	Title    func() string
	Sections []SettingsSectionMeta
}

// settingsNavGroups 设置侧栏的三段分组，只包含已落地的页面。
//
// 用函数而不是包级 var：文案必须跟随界面语言变化，包级 var 会在
// init 时把当时的语言固化下来。
func settingsNavGroups() []SettingsNavGroup {
	return []SettingsNavGroup{
		{
			Title: locales.SettingsNavBasics,
			Sections: []SettingsSectionMeta{
				{ID: SettingsSectionGeneral, Label: locales.SettingsGeneral, Icon: lucide.SlidersHorizontal},
				{ID: SettingsSectionAppearance, Label: locales.SettingsAppearance, Icon: lucide.Palette},
				{ID: SettingsSectionModelProvider, Label: locales.SettingsModelProvider, Icon: lucide.Box},
				{ID: SettingsSectionShortcuts, Label: locales.SettingsShortcuts, Icon: lucide.Keyboard},
				{ID: SettingsSectionRemote, Label: locales.SettingsRemote, Icon: lucide.Smartphone},
			},
		},
		{
			Title: locales.SettingsNavAgent,
			Sections: []SettingsSectionMeta{
				{ID: SettingsSectionPersonalization, Label: locales.SettingsPersonalization, Icon: lucide.User},
				{ID: SettingsSectionAgentBehavior, Label: locales.SettingsAgentBehavior, Icon: lucide.SlidersVertical},
				{ID: SettingsSectionMemory, Label: locales.SettingsMemory, Icon: lucide.Brain},
				{ID: SettingsSectionKnowledge, Label: locales.SettingsKnowledge, Icon: lucide.Library},
				{ID: SettingsSectionVoice, Label: locales.SettingsVoice, Icon: lucide.Mic},
				{ID: SettingsSectionSubagents, Label: locales.SettingsSubagents, Icon: lucide.Users},
				{ID: SettingsSectionPlugin, Label: locales.SettingsPlugin, Icon: lucide.Plug},
				{ID: SettingsSectionMCP, Label: locales.SettingsMCP, Icon: lucide.Server},
				{ID: SettingsSectionSkill, Label: locales.SettingsSkill, Icon: lucide.Sparkles},
				{ID: SettingsSectionHooks, Label: locales.SettingsHooks, Icon: lucide.Anchor},
			},
		},
		{
			Title: locales.SettingsNavData,
			Sections: []SettingsSectionMeta{
				{ID: SettingsSectionUsage, Label: locales.SettingsUsage, Icon: lucide.ChartBar},
				{ID: SettingsSectionProjects, Label: locales.SettingsProjects, Icon: lucide.Folder},
				{ID: SettingsSectionWorktrees, Label: locales.SettingsWorktrees, Icon: lucide.GitBranch},
				{ID: SettingsSectionArchives, Label: locales.SettingsArchives, Icon: lucide.Archive},
				{ID: SettingsSectionImport, Label: locales.SettingsImport, Icon: lucide.HardDriveDownload},
			},
		},
	}
}

// settingsSectionLabel 返回分区展示名
func settingsSectionLabel(id SettingsSectionID) string {
	for _, g := range settingsNavGroups() {
		for _, s := range g.Sections {
			if s.ID == id {
				return s.Label()
			}
		}
	}
	return locales.SettingsFallback()
}

// SettingsModelDraft 模型新增/编辑弹窗草稿
type SettingsModelDraft struct {
	Open     bool
	Provider string // 目标供应商 ID
	Editing  string // 正在编辑的模型 ID（空=新增）
	ID       string
	Name     string
	Context  int
	Output   int
	Vision   bool
	// ImageOutput 表示模型能在回复里直接生成图片（输出模态），与 Vision
	// （看图能力）独立。目录/远端没声明时，用户可以在这里手动补齐。
	ImageOutput bool
	// ImageGeneration 表示模型是纯图片生成模型，只能走 /images/generations，
	// 不能当对话模型使用。用于 gpt-image-1 / DALL·E 等没有 chat 接口的模型。
	ImageGeneration bool
	Tools           bool
	// Embedding 把该模型标记为嵌入模型：它只用于知识库向量化，
	// 不进聊天页模型菜单，也不参与对话模型选择。
	Embedding bool
	// Transcription 把该模型标记为语音转写模型：它只用于录音转文字，
	// 同样不进聊天页菜单、不参与对话选择。与 Embedding 互斥，勾一个清另一个。
	Transcription bool
	// Reasoning 是「支持思考档位」开关，直接绑定 ReasoningLevels 是否非空。
	//
	// 它不再是唯一的档位表示：真正的档位列表在 ReasoningLevels 里，用户可以在
	// 弹窗内增删改。取消勾选时清空列表（UI 语义），但保存时会保留磁盘上已有的
	// 档位——见 CommitModelDialog 的说明。
	Reasoning bool
	// ReasoningLevels 是模型真实可用的档位列表（可含 none/max/xhigh/ultra）。
	// 旧版本用它来强制写入 low/medium/high，导致四/五档模型被覆盖成三档。
	ReasoningLevels []string
	// ReasoningSource 是这组档位的来源（provider/catalog/rule/manual），
	// 用于弹窗里的「档位来源」说明与模型行徽标。
	ReasoningSource string
	// ReasoningMode 是能力形态；编辑时沿用，档位被改动后按新档位重算。
	ReasoningMode string
	// editingLevels 是打开弹窗时的档位快照，用于判断「用户是否真的改过档位」。
	// 只看名字/上下文改动时不应把来源洗成 manual。
	editingLevels []string
	// ReasoningMap 是档位的下发形态（见 model.ReasoningMapOptions）。
	// 空值 = 跟随协议默认。
	ReasoningMap string
	Error        string

	// 档位 chip 的编辑态：EditingLevelIndex >= 0 表示正在编辑该下标的档位
	// （等于 len(ReasoningLevels) 时是「新增」）。LevelInput 是该编辑框的内容。
	EditingLevelIndex int
	LevelInput        string
	// levelEditingTracked 记录本帧是否已经给过初始焦点，避免每帧重复 AutoFocus。
	levelEditingTracked bool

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
	// CustomHeaders / CustomBody / BuiltinTools 是用户级请求覆盖。
	// BodyDraft 与 CustomBody 一一对应，保存 JSON 文本（RawMessage 不能直接
	// 绑定到文本框），提交时逐条校验后再写回 CustomBody。
	CustomHeaders []config.CustomHeader
	CustomBody    []config.CustomBody
	BodyDraft     []string
	BuiltinTools  []string

	// NumbersEdited 表示用户通过弹窗里的输入框改过 Context/Output。
	// 由渲染层的 InputNumber.Changed() 置位，保存时据此决定是否用镜像覆盖 int。
	// 这样 int 字段始终是持久化事实：程序化写入（导入、测试）不会被陈旧镜像冲掉。
	NumbersEdited bool
	// contextShown / outputShown 记录上一帧传给 InputNumber 的值。
	// Lobe 的步进按钮和 Up/Down 只改 *value，不置 Changed；
	// 用帧间差值兜住这些输入路径，否则数值会被下一帧 sync 回去。
	numbersTracked bool
	contextFrame   float64
	outputFrame    float64
}

// 档位 chip 编辑态：EditingLevelIndex 的哨兵值与操作方法。

// levelEditNone 表示不在编辑任何档位。
const levelEditNone = -1

// EditingLevelsSnapshot 返回打开弹窗时的档位快照（副本）。
//
// 保存时用它判断「用户是否真的改过档位」：只改了名字或上下文时，
// 档位来源不该被洗成 manual——那会让「来自 models.dev」的徽标在一次
// 无关保存后消失，用户再也看不出这组值可不可信。
func (d *SettingsModelDraft) EditingLevelsSnapshot() []string {
	return append([]string(nil), d.editingLevels...)
}

// levelsDiffer 判断两组档位是否不同（忽略顺序敏感性：合并后已排序）。
func levelsDiffer(a, b []string) bool {
	merged := config.MergeReasoningLevels(a)
	want := config.MergeReasoningLevels(b)
	if len(merged) != len(want) {
		return true
	}
	for i := range merged {
		if merged[i] != want[i] {
			return true
		}
	}
	return false
}

// BeginLevelEdit 进入档位编辑：index 等于 len(ReasoningLevels) 表示新增。
func (d *SettingsModelDraft) BeginLevelEdit(index int, value string) {
	d.EditingLevelIndex = index
	d.LevelInput = value
}

// CancelLevelEdit 退出档位编辑，丢弃未提交的输入。
func (d *SettingsModelDraft) CancelLevelEdit() {
	d.EditingLevelIndex = levelEditNone
	d.LevelInput = ""
}

// CommitLevelEdit 提交档位编辑。
//
// 校验：空值与非重复。重复时保持编辑态不提交（与设置页其他内联编辑一致：
// 把错误留在用户眼前，而不是静默丢弃输入）。
func (d *SettingsModelDraft) CommitLevelEdit() bool {
	if d.EditingLevelIndex < 0 {
		return true
	}
	value := strings.TrimSpace(d.LevelInput)
	if value == "" {
		d.CancelLevelEdit()
		return true
	}
	for i, existing := range d.ReasoningLevels {
		if i != d.EditingLevelIndex && strings.EqualFold(strings.TrimSpace(existing), value) {
			return false // 重复：留在编辑态让用户改
		}
	}
	if d.EditingLevelIndex >= len(d.ReasoningLevels) {
		d.ReasoningLevels = append(d.ReasoningLevels, value)
	} else {
		d.ReasoningLevels[d.EditingLevelIndex] = value
	}
	d.Reasoning = len(d.ReasoningLevels) > 0
	d.CancelLevelEdit()
	return true
}

// RemoveLevel 删除某个档位；删空后自动关掉「支持思考档位」。
func (d *SettingsModelDraft) RemoveLevel(index int) {
	if index < 0 || index >= len(d.ReasoningLevels) {
		return
	}
	d.ReasoningLevels = append(d.ReasoningLevels[:index], d.ReasoningLevels[index+1:]...)
	d.Reasoning = len(d.ReasoningLevels) > 0
	// 删掉的档位正好在编辑中：退出编辑，避免下标错位后写入到别的档位上。
	if d.EditingLevelIndex >= 0 {
		d.CancelLevelEdit()
	}
}

// SetLevels 用一组预设档位整体替换当前列表。
func (d *SettingsModelDraft) SetLevels(levels []string) {
	d.ReasoningLevels = config.MergeReasoningLevels(levels)
	d.Reasoning = len(d.ReasoningLevels) > 0
	d.CancelLevelEdit()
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

// beginModelDialogNumbers 记录渲染前的数值，供 noteModelDialogNumbers 比较。
func (d *SettingsModelDraft) beginModelDialogNumbers() {
	d.numbersTracked = true
	d.contextFrame = d.ContextValue
	d.outputFrame = d.OutputValue
}

// noteModelDialogNumbers 记录本帧控件实际显示的值，并识别步进类输入。
//
// InputNumber.Changed() 只在文本框内容变化时置位；箭头/上下键直接改指针。
// 这里比较「上一帧显示值」与「本帧读到的值」：不同即说明控件改了值，
// 立刻把 int 事实与镜像对齐，避免下一帧 sync 把用户输入重置掉。
func (d *SettingsModelDraft) noteModelDialogNumbers() {
	if d.NumbersEdited || !d.numbersTracked {
		return
	}
	if d.ContextValue != d.contextFrame || d.OutputValue != d.outputFrame {
		d.NumbersEdited = true
		d.Context = nonNegativeInt(d.ContextValue)
		d.Output = nonNegativeInt(d.OutputValue)
	}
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
	// ModelKindFilter 是模型设置页的类型筛选：""=全部，或 chat/embedding/transcription。
	// 纯浏览状态，不写盘；切换供应商时重置为全部。
	ModelKindFilter string

	// 保存状态反馈
	SaveResultMessage string
	// 逐模型测试状态：key 是 providerID + "/" + modelID。
	//
	// 从「底部一个测试连接」改成「每行一个测试按钮」之后，同一时刻可能有多行
	// 在测，所以状态必须是 map 而不是一组标量字段。失败的详细原因也只留在
	// 该行 tooltip 里，避免每次失败都弹 toast 把用户刷屏。
	TestingModels    map[string]bool
	ModelTestResults map[string]ModelTestResult

	// 协议探测状态：作用于当前选中的供应商。
	IsProbingProtocol    bool
	ProtocolProbeMessage string
	// ProtocolProbeSuggest 是探测命中的协议；非空时界面上出现一条
	// 「检测到该地址支持 X，是否切换？」的确认提示。
	//
	// 刻意不自动改写协议下拉：探测是启发式的（400/422 也算命中），
	// 错判一次就把用户原本能用的配置改坏，代价远高于多点一次的收益。
	ProtocolProbeSuggest string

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
	// UILanguage 是「界面语言」下拉的草稿值：""=跟随系统，或 zh-Hans/en。
	// 写盘走 SetUILanguage（即时生效，不随表单提交）。
	UILanguage string
	// Notifications 通知偏好草稿。每次点击即写盘（SetNotificationSettings），
	// 不随「保存外观」一起提交：它是即时生效的开关，不是表单字段。
	Notifications NotificationSettingsDraft
	// CloseAction 是「关闭主窗口时」的草稿值（写盘走 SetCloseBehavior）。
	CloseAction string
	// KeepAwake 是「保持电脑唤醒」的草稿值（写盘走 SetKeepAwake）。
	// 与 CloseAction 一样是即时生效的开关，不随表单提交。
	KeepAwake bool
	// ShowEditorSessions 是「在任务列表显示编辑器会话」的草稿值
	// （写盘走 SetShowEditorSessions，即时生效）。
	ShowEditorSessions bool
	// CtrlEnterSend 是「使用 Ctrl+Enter 发送」的草稿值（写盘走 SetComposerPreferences）。
	CtrlEnterSend bool
	// SendMode 是「运行中发送方式」的草稿值（取值见 config.SendMode*，
	// 写盘同样走 SetComposerPreferences）。
	SendMode string
	// ToolLoadingDeferred 是「工具加载」的草稿值：true=按需加载（默认），
	// false=全量下发。写盘走 SetToolLoading（即时生效，不随表单提交）。
	ToolLoadingDeferred bool
	// TerminalShell 是「集成终端 Shell」的下拉选中值（pkg/shell.Option.ID 或
	// "auto"）。写盘走 SetTerminalShell；新建终端时按它解析，已在跑的会话不重启。
	TerminalShell string
	// BrowserShowWindow 是「显示浏览器窗口」的草稿值：false=headless（默认，
	// 不弹窗、空闲自动回收），true=每次启动可见窗口。写盘走
	// SetBrowserShowWindow，下一次拉起浏览器时生效。
	BrowserShowWindow bool
	// BrowserMuteAudio 是「静音」的草稿值（默认 true）。写盘走 SetBrowserMuteAudio。
	BrowserMuteAudio bool
	// BrowserLaunchArgs 是「自定义启动参数」的草稿值（白名单校验）。
	// 写盘走 SetBrowserLaunchArgs。
	BrowserLaunchArgs        string
	browserLaunchArgsFocused bool
	// HTMLPreview 是「HTML / 交互视图预览」的草稿值：true=WebView 渲染，
	// false=只显示源码。写盘走 SetHTMLPreview；只在 WebView 可用时显示。
	HTMLPreview bool
	// SVGWebView 是「SVG 预览用 WebView」的草稿值：true=WebView，
	// false=纯 Go。写盘走 SetSVGWebView；只在 WebView 可用时显示。
	SVGWebView bool
	// BrowserBackend 是「浏览器后端」的草稿值（chromedp / webview）。
	// 写盘走 SetBrowserBackend；只在 WebView 可用时显示。
	BrowserBackend string
	// ReplyLanguage 是「回复语言」的输入框草稿；replyLanguageSaved 是磁盘上
	// 已保存值的副本，用于失焦时判断「是否真的改过」（避免每帧写盘）。
	ReplyLanguage        string
	replyLanguageSaved   string
	replyLanguageFocused bool
	// AskAutoContinue 是「提问自动继续」的草稿值（写盘走 SetAskAutoContinue）。
	AskAutoContinue bool
	// AgentAlwaysBackground 是「子智能体总在后台运行」的草稿值
	// （写盘走 SetAgentAlwaysBackground）。
	AgentAlwaysBackground bool
	// 快捷键设置（commandId -> 按键串），保存时写回 config.Shortcuts
	Shortcuts     map[string]string
	ShortcutQuery string // 快捷键列表过滤词

	// 项目管理页的临时 UI 状态（搜索 / 勾选 / 移除确认）。
	// 不写配置；SettingsFromConfig 重建草稿时自然清空。
	ProjectManager ProjectManagerState

	// MCP 服务器管理（编辑副本 + 界面瞬时状态）
	MCPServers map[string]config.MCPServerConfig
	MCPManager MCPManagerState

	// 联网搜索能力设置（编辑副本）
	WebSearch   config.WebSearchConfig
	WebSearchUI WebSearchUIState
	// 网页抓取能力设置（编辑副本）
	WebFetch config.WebFetchConfig

	// 工具执行钩子管理（Hooks 配置副本 + 界面瞬时状态）
	HooksConfig  hooks.HooksConfig
	HooksManager HooksManagerState

	// 归档管理页的临时 UI 状态（搜索 / 分组折叠 / 删除确认）。
	ArchiveManager ArchiveManagerState

	// 记忆设置页的临时浏览状态（目录快照 / 选中项目 / 搜索词 / 错误）。
	// 不写配置；开关本身由 ChatApp.MemoryEnabled 独占。
	MemoryManager MemoryManagerState

	// 知识库设置页：Knowledge 是嵌入/重排/默认参数的编辑副本（保存时写回配置）；
	// KnowledgeUI 是下拉展开、探查结果、保存反馈等瞬时态。
	Knowledge   config.KnowledgeConfig
	KnowledgeUI KnowledgeSettingsUIState

	// Voice 是语音输入配置草稿；VoiceUI 是供应商/模型候选与保存反馈等瞬时态。
	// 两者分开是因为前者要写盘、后者只在界面生命周期内有效。
	Voice   config.VoiceConfig
	VoiceUI VoiceSettingsUIState

	// 使用统计页的扫描快照：Loaded=false 时渲染前重扫一次，
	// 轮次结束或点刷新会把它置为 false。
	UsageStats usageStatsState

	// NavScrolledTo 记录已经滚动到可见区域的分区：只在切换分区时滚动一次，
	// 避免每帧 ScrollIntoView 抢走用户手动滚动。
	NavScrolledTo SettingsSectionID
}

// MCPManagerState 是 MCP 服务器管理面板的临时 UI 状态。
type MCPManagerState struct {
	SearchQuery          string
	EditModalOpen        bool
	IsNew                bool
	EditingKey           string
	Mode                 int    // 0: 表单模式, 1: JSON 模式
	DraftName            string // 服务器标识名
	DraftType            string // stdio | http | sse
	DraftURL             string // HTTP/SSE 端点 URL
	DraftCommand         string // stdio 启动命令
	DraftArgs            string // 参数（空格或换行分隔）
	DraftEnv             string // 环境变量（KEY=VALUE 或 JSON）
	DraftHeaders         string // 请求头（KEY=VALUE 或 JSON）
	DraftTimeoutMS       int    // 超时时间（毫秒）
	DraftTimeoutStr      string // 超时时间输入框字符串缓存
	DraftProtocolVersion string // 协议版本（"auto" 或具体版本，如 "2024-11-05"）
	DraftScope           string // 作用域（"user" | "workspace"）
	DraftProjectID       string // 绑定的项目 ID
	DraftProjectName     string // 绑定的项目名称
	DraftProjectPath     string // 绑定的项目绝对路径（运行时只认路径）
	ProjectSubmenuOpen   bool   // 作用域下拉里的项目二级子菜单是否展开
	ProjectSearchQuery   string // 作用域下拉里的项目搜索过滤词
	TestingConnection    bool   // 是否正在测试连接
	TestSuccess          bool   // 测试是否成功
	TestMessage          string // 测试反馈提示信息
	DraftDisabled        bool   // 是否停用
	DraftJSON            string // JSON 模式下的草稿
	FormError            string // 报错信息
	ShowEnvExpanded      bool   // 是否展开环境变量/请求头折叠面板
	TypeMenuOpen         bool   // 类型下拉菜单是否展开
	ProtocolMenuOpen     bool   // 协议版本下拉菜单是否展开
	ScopeMenuOpen        bool   // 作用域下拉菜单是否展开
	ImportModalOpen      bool
	ImportJSON           string
	ImportError          string
	DeleteConfirm        string // 待删除的 MCP 服务器名称
	// ToolsModalServer 非空时展示该 server 的工具清单（只读）。
	ToolsModalServer string
}

// WebSearchUIState WebSearch 配置在 UI 中的展开与编辑状态
type WebSearchUIState struct {
	ConfigExpanded    bool   // 是否展开参数配置详情
	FilterExpanded    bool   // 是否展开高级域名过滤选项
	KeyMasked         bool   // API Key 是否脱敏展示
	AllowedDomainsStr string // 白名单域名（逗号分隔）
	BlockedDomainsStr string // 黑名单域名（逗号分隔）
	MaxResultsStr     string // 最大结果数（字符串）
	MCPMenuOpen       bool   // MCP 工具下拉选择是否打开
	// ExpandedProviderID 是「联网搜索来源」列表中展开编辑的来源 ID；
	// 空表示全部收起。凭证仍唯一存放在 SettingsDraft.WebSearch.Providers。
	ExpandedProviderID string
	// SearchModalOpen 是内置插件「CoFellow 联网搜索」配置弹窗的展开状态。
	SearchModalOpen bool
	// SearchModalTab 是弹窗的当前页签：0=搜索来源，1=网页抓取。
	// 这是纯界面状态，不落盘；首次打开默认停在搜索来源。
	SearchModalTab int
}

// HooksManagerState 是 Hooks 管理面板的临时 UI 状态。
type HooksManagerState struct {
	SearchQuery    string
	SelectedEvent  string // 过滤事件类型，空表示全部
	PresetMenuOpen bool
	EditModalOpen  bool
	IsNew          bool
	EditingID      string
	DraftEvent     string
	DraftMatcher   string
	DraftCommand   string
	DraftTimeout   int
	DraftTimeoutIn string
	DraftDisabled  bool
	FormError      string
	DeleteConfirm  string // 待删除的 Hook ID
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
	// 类型筛选跟着供应商走：上一家停在「语音」，换一家不该还空着。
	d.ModelKindFilter = ""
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

// SelectProviderForInspection 只切换设置页正在浏览的供应商。
//
// 点击左侧导航是「看/改这家供应商」，不是「把当前运行模型换成它」：
// 旧实现同时改写 Selection，导致用户只是打开另一家供应商查看配置，
// 点保存后当前模型就被静默替换成那家的第一个模型。
func (d *SettingsDraft) SelectProviderForInspection(id string) {
	d.SelectedProviderID = id
	d.ModelKindFilter = ""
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

	mcpServers := make(map[string]config.MCPServerConfig, len(cfg.MCPServers))
	for k, v := range cfg.MCPServers {
		mcpServers[k] = v
	}

	webSearch := cfg.WebSearch
	webSearch.Normalize()
	webFetch := cfg.WebFetch
	webFetch.Normalize()

	maxRes := webSearch.MaxResults
	if maxRes <= 0 {
		maxRes = 5
	}
	webSearchUI := WebSearchUIState{
		ConfigExpanded:    false,
		FilterExpanded:    false,
		KeyMasked:         true,
		AllowedDomainsStr: strings.Join(webSearch.AllowedDomains, ", "),
		BlockedDomainsStr: strings.Join(webSearch.BlockedDomains, ", "),
		MaxResultsStr:     fmt.Sprintf("%d", maxRes),
	}

	hooksCfg, err := hooks.LoadHooks()
	if err != nil || hooksCfg == nil {
		hooksCfg = &hooks.HooksConfig{Hooks: make(map[string][]hooks.HookDefinition)}
	}

	return SettingsDraft{
		Providers:          append([]config.ProviderConfig(nil), cfg.Providers...),
		SelectedProviderID: cfg.Selection.ProviderID,
		Selection:          cfg.Selection,
		ConfigPath:         config.ConfigFilePath(),
		DataDir:            config.AppHome(),
		WorkspaceRoot:      workspaceRoot,
		PermissionMode:     permission,
		Appearance:         appearance,
		UILanguage:         cfg.UILanguageValue(),
		// 通知偏好同样来自磁盘（LoadConfig 已 Normalize），不能在打开设置时重置。
		Notifications: notificationDraftFromConfig(cfg),
		// 应用行为偏好同样来自磁盘：关闭行为、保持唤醒、发送键与发送方式
		// 都是即时生效的开关，打开设置页必须显示磁盘上的真实值。
		CloseAction:           cfg.Behavior.CloseAction,
		KeepAwake:             cfg.Behavior.IsKeepAwake(),
		CtrlEnterSend:         cfg.Behavior.IsCtrlEnterSend(),
		SendMode:              cfg.Behavior.SendMode(),
		ToolLoadingDeferred:   cfg.Behavior.ToolLoadingDeferred(),
		TerminalShell:         cfg.Terminal.ShellValue(),
		BrowserShowWindow:     cfg.Browser.IsShowWindow(),
		BrowserMuteAudio:      cfg.Browser.IsMuteAudio(),
		BrowserLaunchArgs:     strings.Join(cfg.Browser.LaunchArgs, " "),
		HTMLPreview:           cfg.Preview.HTMLBackend != config.PreviewBackendSource,
		SVGWebView:            cfg.Preview.SVGBackend != config.PreviewBackendNative,
		BrowserBackend:        cfg.Browser.BackendValue(),
		ReplyLanguage:         cfg.Behavior.ReplyLanguageValue(),
		replyLanguageSaved:    cfg.Behavior.ReplyLanguageValue(),
		AskAutoContinue:       cfg.Behavior.IsAskAutoContinue(),
		AgentAlwaysBackground: cfg.Behavior.IsAgentAlwaysBackground(),
		Shortcuts:             config.NormalizeShortcuts(cfg.Shortcuts),
		MCPServers:            mcpServers,
		WebSearch:             webSearch,
		WebFetch:              webFetch,
		WebSearchUI:           webSearchUI,
		HooksConfig:           *hooksCfg,
		Knowledge:             cfg.Knowledge,
		KnowledgeUI:           newKnowledgeSettingsUIState(cfg),
		Voice:                 cfg.Voice,
		VoiceUI:               newVoiceSettingsUIState(cfg),
	}
}

// ModelTestResult 是单个模型的连接测试结果。
type ModelTestResult struct {
	Success bool
	// Message 是一行摘要（成功带耗时与回复片段，失败带错误类型与原因）。
	Message string
}

// modelTestKey 是逐模型测试状态在 map 里的 key。
func modelTestKey(providerID, modelID string) string {
	return providerID + "/" + modelID
}

// ReasoningLevelLabel 思考档位的展示名（随界面语言）。
//
// 只用于展示；档位身份一律用 config.Reasoning* 稳定值，
// 不要拿这个函数的返回值做比较或落盘。
func ReasoningLevelLabel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case config.ReasoningNone:
		return locales.SettingsReasoningNone()
	case config.ReasoningMin:
		return locales.SettingsReasoningMin()
	case config.ReasoningLow:
		return locales.SettingsReasoningLow()
	case config.ReasoningMedium:
		return locales.SettingsReasoningMedium()
	case config.ReasoningHigh:
		return locales.SettingsReasoningHigh()
	case config.ReasoningXHigh:
		return locales.SettingsReasoningXHigh()
	case config.ReasoningMax:
		return locales.SettingsReasoningMax()
	case config.ReasoningUltra:
		return locales.SettingsReasoningUltra()
	case config.ReasoningEnabled, "on", "true":
		// toggle 形态的开启值。不给它一个「档位名」：
		// 显示成「高」会让用户以为可调强度，实际只能开关。
		return locales.SettingsReasoningEnabled()
	}
	return level
}
