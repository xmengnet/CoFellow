package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/tools/bash"
	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/locales"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// SidePaneTabKind 右侧面板 Tab 类型枚举（参考 docs/ui-reference/05-side-pane.md §6）
type SidePaneTabKind string

const (
	SidePaneTabChanges SidePaneTabKind = "changes" // 全局变更审查与 Git diff 列表 (Review)
	SidePaneTabDiff    SidePaneTabKind = "diff"    // 单文件 Myers Diff 详细对比
	SidePaneTabFile    SidePaneTabKind = "file"    // 代码/文件查看器 (Code/File Viewer)
	// SidePaneTabFileManager 文件目录管理（目录树 + 文件预览），从目录中选择一个文件。
	SidePaneTabFileManager SidePaneTabKind = "file-manager"
	SidePaneTabTerminal    SidePaneTabKind = "terminal" // 终端命令执行与任务输出 (Terminal/Bash)
	// SidePaneTabBashOutput 后台 bash 任务的实时输出。
	// 与 Terminal Tab 的区别：Terminal 是一次已完成工具调用的静态快照，
	// 这里按任务 ID 每帧向 BackgroundManager 取最新状态并回读输出文件尾部。
	SidePaneTabBashOutput SidePaneTabKind = "bash-output"
	SidePaneTabPlan       SidePaneTabKind = "plan" // 计划模式步骤与详情 (Plan Detail)
	// SidePaneTabSubagent 子智能体详情（parity spec §10.4）。
	// 不复用 Terminal Tab：终端卡渲染器按 `$` 前缀给行文本着色，
	// 子代理报告会被误判成命令。
	SidePaneTabSubagent SidePaneTabKind = "subagent"
	// SidePaneTabSideChat 辅助侧栏对话（/side、/btw 与空面板入口共用）。
	// 内容是父会话的稳定边界分叉 + 独立多轮输入，不进主任务列表。
	SidePaneTabSideChat SidePaneTabKind = "side-chat"
	// SidePaneTabTrace 模型调用轨迹：按次展示模型调用、工具往返与逐步用量。
	// 数据不存快照，渲染时直接读当前会话与实时消息，因此运行中会自动刷新。
	SidePaneTabTrace SidePaneTabKind = "trace"
	// SidePaneTabBuddyTask 伙伴委派任务的只读实时详情（与子智能体详情同构）。
	// 任务本身是普通会话：按落盘 transcript 重建 + 事件续写；不跨重启恢复。
	SidePaneTabBuddyTask SidePaneTabKind = "buddy-task"
	// SidePaneTabKnowledgeChunks 知识库条目的分块列表。
	// 不复用 File Tab：分块需要编号徽标、token 数与逐块卡片，
	// 拼成 Markdown 全文会丢掉这些结构，也没法单独复制某一块。
	SidePaneTabKnowledgeChunks SidePaneTabKind = "knowledge-chunks"
	// SidePaneTabBrowser 应用内浏览器面板（browser 工具的 WebView 后端）。
	// 与 File Tab 分开：浏览器需要保留页面状态、后退/刷新与「Agent 正在控制」
	// 提示，不能套用文件预览的源码/预览切换。
	SidePaneTabBrowser SidePaneTabKind = "browser"
)

// BrowserTabData 是应用内浏览器面板的载荷。
type BrowserTabData struct {
	URL   string
	Title string
	View  *mygo.WebView
}

// KnowledgeChunksTabData 是分块列表标签页的载荷。
type KnowledgeChunksTabData struct {
	// ItemTitle 是条目名，用于标题与空态文案。
	ItemTitle string
	// Chunks 按序号排列；渲染时每块一张卡片。
	Chunks []knowledge.Chunk
	// Expanded 按分块 ID 记录卡片是否展开本块全文。
	// 展开只影响这一块：不能拿条目全文顶替，否则用户核对切分质量时
	// 会被整篇文档的大段无关内容打断。
	Expanded map[string]bool
}

// TraceTabData 调用轨迹标签页的载荷：保存身份、展开态与短缓存。
// 轨迹内容从 CurrentSession / app.Messages 投影，运行中按 200ms 刷新。
type TraceTabData struct {
	SessionID string
	// Expanded 按调用 key 记录用户手动展开/收起；未记录的调用默认展开，
	// 与原版一致：查看轨迹首先看到输入/输出，而不是一列折叠标题。
	Expanded map[string]bool
	// LiveStarts 记录运行中调用的首次出现时间，用于给每次调用单独计时。
	// 已完成调用的时间来自 StepUsage，不依赖这里。
	LiveStarts map[string]time.Time
	// Collapsed 按消息行 key 记录单条消息的收起态（默认展开）。
	Collapsed map[string]bool
	// Full 按消息行 key 记录长内容是否展开全文（默认只显示预览）。
	Full map[string]bool
	// Calls 是 buildTraceCalls 的短缓存：每帧把整条会话重新投影一遍
	// （含全部工具输入输出）既费 CPU 又制造垃圾；诊断视图 200ms 刷新足够。
	Calls        []traceCall
	CallsAt      time.Time
	CallsSession string
	// CallsSig 是投影所依据的消息/片段长度快照。运行中的 Parts 直接增长时
	// 同一帧就能发现并重建，不必等 TTL；纯粹的时间戳变化仍由 TTL 兜底。
	CallsSig uint64
	// List 是虚拟化后的调用列表状态：只建可见行，避免长会话把每次调用
	// 都建成元素（实测 141 条消息的会话单帧约 13MB 元素状态）。
	List ui.ListState
}

// SideChatTabData 辅助对话标签页的数据载荷。
//
// 只保存展示需要的事实与身份，不持有运行时实例：tab 与 Session 生命周期解耦，
// 关闭 tab 时只释放 runtime；消息以 child 会话历史为准，重启后按边界重建。
type SideChatTabData struct {
	// SessionID 是子会话 ID（tab identity 的唯一依据）。
	SessionID string
	// ParentSessionID 是父任务 ID（用于切回父任务时恢复该 tab）。
	ParentSessionID string
	// Ordinal 是辅助对话的展示编号（1、2、3…）。编号只影响标题，
	// 不能从本地化后的标题反解，否则切语言后编号会断。
	Ordinal int
	// Input 是该 tab 自己的草稿输入（各辅助对话互不影响）。
	Input string
	// Attachments 是该 tab 自己的待发送附件（粘贴图片/拖拽文件），与主 composer 的
	// PendingAttachments 相互独立。
	Attachments []*Attachment
	// VoiceCaret / VoiceCaretSet 是语音输入写回该 tab 输入框后要恢复的光标位置
	// （rune 下标），下一帧构建 TextArea 时消费。
	VoiceCaret    int
	VoiceCaretSet bool
	// Quotes 是待发送的选区引用胶囊（对齐原版 reference chip）：
	// 不拼进 Input 草稿，发送时拼到模型 Content 前、DisplayText 只带用户问题。
	Quotes []SideChatQuote
	// ModelMenuOpen / ModeMenuOpen 是本 tab 工具栏弹层的开关（按 tab 隔离）。
	ModelMenuOpen    bool
	ModeMenuOpen     bool
	QuotePopoverOpen bool
	// SideModelProviderID / SideModelID / SideReasoningLevel 缓存该 child 会话当前模型，
	// 避免每帧打库 LoadSession；空时按父会话/全局模型显示，切换后立即更新。
	SideModelProviderID string
	SideModelID         string
	SideReasoningLevel  string
	// SidePermissionMode 是该 child 会话当前权限档位缓存。
	SidePermissionMode string
	// SideModelMetaLoaded 标记本会话的模型/权限缓存已从会话记录加载过一次。
	// 一旦加载过（即使某项仍为空），渲染帧不再重复调 LoadSession 深拷贝全量历史。
	SideModelMetaLoaded bool
	SideModelLogo       string
	// ModelMenuProviderID 是本 tab 模型菜单当前筛选的供应商 ID。
	ModelMenuProviderID string
	ModelTriggerWidth   float32
	// Messages 是本 tab 的展示消息（仅边界之后的新轮次）。
	Messages []*ChatMessageItem
	// Streaming 表示本 tab 有一轮正在执行（用于停止按钮与输入框状态）。
	Streaming bool
	// FocusInput 在下一帧把焦点交还输入框。
	// 发送按钮与停止按钮共用同一树位置，焦点留在按钮上时，
	// 流式中的 Enter/Space 会直接停掉本轮（与主输入区同一类问题）。
	FocusInput bool
	// Error 是本 tab 最近一次的失败摘要（空表示正常）。
	Error string
	// nextMsgID 是 tab 内消息 ID 的分配计数器（与主会话 ID 空间无关）。
	nextMsgID int
}

// SidePaneTabSideChatID 生成辅助对话 tab 的稳定 ID（按子会话唯一）。
func SidePaneTabSideChatID(sessionID string) string {
	return "side-chat:" + sessionID
}

// ChangesTabData 审查变更标签页的数据载荷（记录各文件折叠展开态与作用域）
type ChangesTabData struct {
	ExpandedFiles map[string]bool
	TurnScoped    bool
	Title         string
	Items         []*components.ArtifactItem
}

// DiffTabData Diff 标签页的数据载荷
type DiffTabData struct {
	Path     string
	DiffText string
	AddCount int
	DelCount int
}

// FileTabData 文件/代码预览标签页的数据载荷
type FileTabData struct {
	Path      string
	Content   string
	LineCount int
	// SVG 是内容成功解析后的矢量图；nil 表示不是 SVG 或解析失败。
	SVG *ui.SVG
	// SVGError 记录解析失败原因；非空时预览默认回退为源码。
	SVGError string
	// SVGSource 表示是否展示源码；false 时优先渲染 SVG 预览。
	SVGSource bool
	// Image 是位图预览载荷（PNG/JPEG/GIF/WebP/BMP）；非空时渲染图片而不是源码。
	// 以前图片也会走文本预览，点「在侧栏预览」看到的是二进制乱码。
	Image *Attachment
	// ImageError 记录图片读取失败原因（文件过大/不存在）；非空且 Image 为空时
	// 明确提示，而不是把二进制当源码画出来。
	ImageError string
	// HTMLPreview 表示当前 Tab 使用 WebView 渲染 HTML；false 时显示源码。
	HTMLPreview bool
	// HTMLWebView 是懒创建的 HTML 预览 WebView；nil 表示尚未创建或不可用。
	HTMLWebView *mygo.WebView
	// HTMLError 记录 WebView 创建/加载失败原因；非空时回退源码并提示。
	HTMLError string
	// SVGWebView 是 SVG 预览的 WebView；nil 表示尚未创建或不可用。
	SVGWebView *mygo.WebView
	// SVGWebViewError 记录 WebView 创建/加载失败原因；非空时回退纯 Go 预览。
	SVGWebViewError string
}

// TerminalTabData 终端/命令输出标签页的数据载荷
type TerminalTabData struct {
	Command  string
	Output   string
	ExitCode int
	Status   string // "Running", "Success", "Failed"
}

// BashOutputTabData 后台 bash 任务输出标签页的数据载荷。
//
// 身份字段（TaskID/OutputPath）从打开时的快照写入；运行态字段每帧向
// BackgroundManager 重新取，保证停止/退出后不用重开面板就能看到终态。
// 输出正文按 (size, modTime) 缓存，文件没变时复用上一帧的文本，
// 避免每帧都从磁盘回读。
type BashOutputTabData struct {
	TaskID      string
	Command     string
	Description string
	OutputPath  string
	StartedAt   time.Time
	FinishedAt  time.Time
	Running     bool
	Canceled    bool
	ExitCode    int

	cached     bool
	output     string
	outputSize int64
	outputMod  time.Time
	outputErr  string
	truncated  bool
	// scroll 保存输出区的滚动位置：运行中若用户仍在底部就跟随最新输出，
	// 用户主动往上翻后停止跟随（与原版日志面板一致）。
	scroll ui.ScrollState
}

// PlanTabData 计划模式标签页的数据载荷
type PlanTabData struct {
	Plan           string
	AllowedPrompts []string
	Status         string
}

// SubagentTabData 子智能体标签页的数据载荷。
//
// 主体是 ChildSessionID：子智能体的完整对话被落盘成一条只读子会话
// （TaskType=subagent），侧栏按它的历史 + 事件流渲染，与主对话同构。
// 其余字段是「子会话里看不到的运行期信息」：类型、步数、实时输出尾部，
// 只在子会话尚未落盘或读不到时作为兜底展示。
type SubagentTabData struct {
	AgentID      string
	SubagentType string
	Description  string
	Status       string
	Steps        int
	Prompt       string
	RecentTools  []string
	RecentText   string
	Report       string
	Error        string
	// ChildSessionID 是落盘的只读子会话 ID；为空表示这次执行没有记录
	// （落盘失败 / 旧数据），此时侧栏退回摘要视图。
	ChildSessionID string
	// ParentSessionID 是派生该子智能体的父会话，反查子会话时用它。
	// 必须显式保存而不是每次读 CurrentSession：用户可能已切到别的会话。
	ParentSessionID string
	// lookupAgentID / lookupToolCallID 是反查键，自愈重试时复用。
	lookupAgentID    string
	lookupToolCallID string
	// childLookupAttempts / nextChildLookup 控制自愈重试：
	// 记录器是异步落盘的，打开面板那一刻子会话可能还没写进库；
	// 一次未命中不能永久停在摘要视图。失败按退避重试（封顶 30s），
	// 成功或达到上限后不再查询，避免旧数据每帧打库。
	childLookupAttempts int
	nextChildLookup     time.Time
	// Messages 是子会话还原出的 UI 消息（与主对话同一套聚合规则）。
	// 运行中由事件增量追加，终态后按快照全量替换。
	Messages []*ChatMessageItem
	// Streaming 表示子智能体仍在执行（决定是否显示加载指示与增量订阅）。
	Streaming bool
	// nextMsgID 是本 tab 独立的消息 ID 分配器：子会话消息不能与主会话
	// 共用计数，否则两处行 key 相撞会让 MyGo 复用错误的元素状态。
	nextMsgID int
}

// sidePaneOwnerState 是一个会话（或新任务草稿）离开右侧面板时的快照。
// 宽度 SidePaneWidth 是用户全局偏好，不进入快照；只有「是否展开、
// 打开哪些 Tab、激活哪一项」属于会话级状态。
type sidePaneOwnerState struct {
	open        bool
	tabs        []*SidePaneTab
	activeTabID string
}

// ensureSidePaneOwnerKeyLocked 为零值构造的 ChatApp 补齐当前面板所有者键。
// 调用方需持有 app.mu。
func (app *ChatApp) ensureSidePaneOwnerKeyLocked() {
	if app.sidePaneOwnerKey != "" {
		return
	}
	if app.CurrentSession != nil && app.CurrentSession.ID != "" {
		app.sidePaneOwnerKey = app.CurrentSession.ID
		return
	}
	app.sidePaneOwnerKey = draftKeyNewTask
}

// switchSidePaneOwnerLocked 把右侧面板的工作副本从当前所有者切到 ownerKey。
// 调用方需持有 app.mu。目标所有者没有快照时恢复为「收起 + 空 Tab」，
// 避免把上一个会话的文件/Diff 带到新会话。
func (app *ChatApp) switchSidePaneOwnerLocked(ownerKey string) {
	if ownerKey == "" {
		ownerKey = draftKeyNewTask
	}
	if app.sidePaneOwnerKey == ownerKey {
		return
	}
	if app.sidePaneOwners == nil {
		app.sidePaneOwners = make(map[string]sidePaneOwnerState)
	}
	// 仅当当前工作副本有明确所有者时才保存快照：dropSidePaneOwnerLocked 会清空
	// sidePaneOwnerKey，防止被删除的会话在切到下一会话时又被写回 sidePaneOwners。
	if app.sidePaneOwnerKey != "" {
		app.sidePaneOwners[app.sidePaneOwnerKey] = sidePaneOwnerState{
			open:        app.SidePaneOpen,
			tabs:        append([]*SidePaneTab(nil), app.SidePaneTabs...),
			activeTabID: app.ActiveSidePaneTabID,
		}
	}
	app.sidePaneOwnerKey = ownerKey
	if state, ok := app.sidePaneOwners[ownerKey]; ok {
		app.SidePaneOpen = state.open
		app.SidePaneTabs = append([]*SidePaneTab(nil), state.tabs...)
		app.ActiveSidePaneTabID = state.activeTabID
		return
	}
	// 首次进入该会话：恢复跨启动的辅助对话页签。不自动展开面板——
	// 面板展开态是瞬时 UI 状态，用户点开时看到页签即可。
	if tabs := app.restoreSideChatTabsLocked(ownerKey); len(tabs) > 0 {
		app.SidePaneOpen = false
		app.SidePaneTabs = tabs
		app.ActiveSidePaneTabID = tabs[0].ID
		return
	}
	app.resetSidePaneStateLocked()
}

// knowledgeSidePaneOwnerKey 是知识库主视图的侧栏归属键。
// 知识库不是会话：在知识库里打开的「查看 Chunks / 条目预览」只属于该视图，
// 不能带进对话、自动化、插件市场或新任务草稿的侧栏。
const knowledgeSidePaneOwnerKey = "__knowledge_view__"

// syncSidePaneOwnerForViewLocked 让侧栏工作副本跟随当前主视图。
// 调用方需持有 app.mu。知识库视图有独立所有者；其余视图回到当前会话或草稿。
// 切走再切回知识库时，Chunks 页签按所有者快照原样恢复。
func (app *ChatApp) syncSidePaneOwnerForViewLocked() {
	if app.ActiveTab == 3 {
		app.switchSidePaneOwnerLocked(knowledgeSidePaneOwnerKey)
		return
	}
	if app.sidePaneOwnerKey != knowledgeSidePaneOwnerKey {
		return
	}
	ownerKey := draftKeyNewTask
	if app.CurrentSession != nil && app.CurrentSession.ID != "" {
		ownerKey = app.CurrentSession.ID
	}
	app.switchSidePaneOwnerLocked(ownerKey)
}

// ensureKnowledgeSidePaneOwner 在知识库视图打开面板页签前生效一次归属切换。
// 不依赖「本帧 View 已经跑过」：行菜单可能在切到知识库的同一帧里被点开。
func (app *ChatApp) ensureKnowledgeSidePaneOwner() {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.ActiveTab == 3 {
		app.switchSidePaneOwnerLocked(knowledgeSidePaneOwnerKey)
	}
}

// promoteDraftSidePaneStateLocked 把草稿态的面板状态交给刚创建的会话。
// 只在 CurrentSession 仍为空、草稿是当前所有者时调用；目标会话不会获得
// 其它历史会话的 Tab。
func (app *ChatApp) promoteDraftSidePaneStateLocked(sessionID string) {
	if sessionID == "" {
		return
	}
	app.ensureSidePaneOwnerKeyLocked()
	if app.sidePaneOwnerKey == sessionID {
		return
	}
	if app.sidePaneOwnerKey != draftKeyNewTask {
		app.switchSidePaneOwnerLocked(sessionID)
		return
	}
	if app.sidePaneOwners == nil {
		app.sidePaneOwners = make(map[string]sidePaneOwnerState)
	}
	state := sidePaneOwnerState{
		open:        app.SidePaneOpen,
		tabs:        append([]*SidePaneTab(nil), app.SidePaneTabs...),
		activeTabID: app.ActiveSidePaneTabID,
	}
	delete(app.sidePaneOwners, draftKeyNewTask)
	app.sidePaneOwners[sessionID] = state
	app.sidePaneOwnerKey = sessionID
}

// dropSidePaneOwnerLocked 回收会话的面板快照；若删的是当前所有者，
// 同时清空工作副本与所有者键，避免后续 switchSidePaneOwnerLocked 把已删会话重新存回去。
func (app *ChatApp) dropSidePaneOwnerLocked(sessionID string) {
	if sessionID == "" {
		return
	}
	delete(app.sidePaneOwners, sessionID)
	if app.sidePaneOwnerKey == sessionID {
		app.resetSidePaneStateLocked()
		app.sidePaneOwnerKey = ""
	}
}

// resetSidePaneStateLocked 只清工作副本，不改所有者键与全局宽度偏好。
func (app *ChatApp) resetSidePaneStateLocked() {
	app.SidePaneOpen = false
	app.SidePaneTabs = nil
	app.ActiveSidePaneTabID = ""
}

// SidePaneTab 右侧面板的单个标签页定义
type SidePaneTab struct {
	ID       string          // 唯一标识符，相同资源复用已有 tab
	Kind     SidePaneTabKind // 标签页类型
	Title    string          // 标签标题（如文件名、终端命令等）
	Subtitle string          // 次级路径或描述
	Closable bool            // 是否可关闭（默认为 true）
	Data     any             // 具体载荷数据
}

// TabIcon 获取该类型对应的 Lucide 图标
func (t *SidePaneTab) TabIcon() *ui.SVG {
	switch t.Kind {
	case SidePaneTabChanges:
		return lucide.GitCompare()
	case SidePaneTabDiff:
		return lucide.GitCommit()
	case SidePaneTabFile:
		return lucide.FileCode()
	case SidePaneTabFileManager:
		return lucide.FolderOpen()
	case SidePaneTabTerminal, SidePaneTabBashOutput:
		return lucide.Terminal()
	case SidePaneTabPlan:
		return lucide.ListTodo()
	case SidePaneTabSubagent:
		return lucide.Bot()
	case SidePaneTabBuddyTask:
		return lucide.Bot()
	case SidePaneTabSideChat:
		return lucide.MessagesSquare()
	case SidePaneTabTrace:
		return lucide.Route()
	case SidePaneTabKnowledgeChunks:
		return lucide.Layers()
	case SidePaneTabBrowser:
		return lucide.Globe()
	default:
		return lucide.FileText()
	}
}

// ToggleSidePane 切换右侧面板展开/收起
func (app *ChatApp) ToggleSidePane() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.ensureSidePaneOwnerKeyLocked()
	if app.SidePaneOpen {
		// 收起面板时释放当前文件 Tab 的 WebView（约 130MB/进程）。
		app.destroyActiveSidePaneWebViewsLocked()
	}
	app.SidePaneOpen = !app.SidePaneOpen
	if app.SidePaneOpen {
		app.restoreSidePaneWidthLocked()
	}
}

// OpenSidePane 显式展开右侧面板
func (app *ChatApp) OpenSidePane() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.ensureSidePaneOwnerKeyLocked()
	app.SidePaneOpen = true
	app.restoreSidePaneWidthLocked()
}

// restoreSidePaneWidthLocked 在展开面板时补回默认宽度偏好。
// 这里只处理「偏好值为空/过小」这一种情况；窗口上限由渲染期的
// sidePaneWidth(c) 收敛，因此不需要（也不应该）在这里拿窗口宽度改写偏好。
func (app *ChatApp) restoreSidePaneWidthLocked() {
	if app.SidePaneWidth < SidePaneMinWidth {
		app.SidePaneWidth = SidePaneDefaultWidth
	}
}

// CloseSidePane 显式收起右侧面板
func (app *ChatApp) CloseSidePane() {
	app.mu.Lock()
	defer app.mu.Unlock()
	// 收起面板时释放当前文件 Tab 的 WebView（约 130MB/进程）。
	app.destroyActiveSidePaneWebViewsLocked()
	app.SidePaneOpen = false
}

// OpenSidePaneTab 打开或聚焦指定的标签页。
// 若已存在相同 ID 的 Tab，则激活该 Tab 并更新其数据；否则在末尾新建并激活。
// 同时会自动确保 SidePaneOpen 为 true。
func (app *ChatApp) OpenSidePaneTab(tab *SidePaneTab) {
	app.mu.Lock()
	defer app.mu.Unlock()

	app.ensureSidePaneOwnerKeyLocked()
	app.SidePaneOpen = true
	app.restoreSidePaneWidthLocked()

	// 切到另一个 Tab 时释放旧 Tab 的 WebView；同一 Tab 重开由下面的
	// 替换逻辑处理。一个 web 进程约 130MB，隐藏保留不值得。
	if app.ActiveSidePaneTabID != tab.ID {
		app.destroyActiveSidePaneWebViewsLocked()
	}

	// 查找是否已存在相同 ID 的 Tab
	for _, existing := range app.SidePaneTabs {
		if existing.ID == tab.ID {
			if tab.Data != nil {
				// 同一文件重新打开时旧 WebView 必须销毁，否则每打开一次
				// 就多一个 web 进程；新 Data 会在下一帧按需重建。
				switch old := existing.Data.(type) {
				case *FileTabData:
					destroyFileTabWebViews(old)
				case *BrowserTabData:
					destroyBrowserTabView(old)
				}
				existing.Data = tab.Data
			}
			if tab.Title != "" {
				existing.Title = tab.Title
			}
			if tab.Subtitle != "" {
				existing.Subtitle = tab.Subtitle
			}
			app.ActiveSidePaneTabID = tab.ID
			return
		}
	}

	// 不存在则追加
	tab.Closable = true
	app.SidePaneTabs = append(app.SidePaneTabs, tab)
	app.ActiveSidePaneTabID = tab.ID
}

// ActivateSidePaneTab 激活指定 ID 的标签页
func (app *ChatApp) ActivateSidePaneTab(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.ActiveSidePaneTabID != id {
		// 切走时释放旧文件 Tab 的 WebView；切回按需重建。
		app.destroyActiveSidePaneWebViewsLocked()
	}
	app.ActiveSidePaneTabID = id
}

// CloseSidePaneTab 关闭指定 ID 的标签页。
// 若关闭的是当前激活的 Tab，则平滑激活最近的有效 Tab；
// 若关掉最后一个 Tab，则同时收起面板。
//
// 为什么全关就收起：面板本身没有独立价值，它的唯一用途是承载 Tab。
// 保留一个「已经没有任何 Tab 的空面板」会让用户看到启动页常驻，
// 却以为是自己没关掉（原版也是关到最后一个 Tab 就收起）。
// 想再次打开空态启动页时，点顶栏的面板开关即可（见 ToggleSidePane）。
func (app *ChatApp) CloseSidePaneTab(id string) {
	app.mu.Lock()

	idx := -1
	var closing *SidePaneTab
	for i, t := range app.SidePaneTabs {
		if t.ID == id {
			idx = i
			closing = t
			break
		}
	}
	if idx == -1 {
		app.mu.Unlock()
		return
	}

	app.SidePaneTabs = append(app.SidePaneTabs[:idx], app.SidePaneTabs[idx+1:]...)
	// 页签关了，它的滚动状态也一并回收，避免 map 随开关标签无限增长。
	delete(app.sidePaneScrolls, app.sidePaneOwnerKey+"|"+id)
	delete(app.sidePaneScrolls, app.sidePaneOwnerKey+"|fm-breadcrumb:"+id)

	// 如果关闭的是当前选中的 Tab，重新选定相邻 Tab
	if app.ActiveSidePaneTabID == id {
		if len(app.SidePaneTabs) > 0 {
			newIdx := idx
			if newIdx >= len(app.SidePaneTabs) {
				newIdx = len(app.SidePaneTabs) - 1
			}
			app.ActiveSidePaneTabID = app.SidePaneTabs[newIdx].ID
		} else {
			app.ActiveSidePaneTabID = ""
		}
	}

	// 最后一个 Tab 也没了：面板没有内容可展示，直接收起，不要留一个常驻的空面板。
	if len(app.SidePaneTabs) == 0 {
		app.ActiveSidePaneTabID = ""
		app.SidePaneOpen = false
	}
	app.mu.Unlock()

	// 图片预览标签页关闭后释放解码位图：侧栏预览按窗口尺寸解码，
	// 是几十 MB 量级的常驻内存，不该被一个已经关掉的标签页占着。
	if data, ok := closing.Data.(*FileTabData); ok && data != nil {
		if data.Image != nil {
			data.Image.releasePreview()
		}
		// HTML 预览的 WebView 是独立 web 进程，关 Tab 必须销毁。
		if data.HTMLWebView != nil {
			data.HTMLWebView.Destroy()
			data.HTMLWebView = nil
		}
		// SVG 预览的 WebView 同理。
		if data.SVGWebView != nil {
			data.SVGWebView.Destroy()
			data.SVGWebView = nil
		}
	}
	// 浏览器面板关闭：销毁 web 进程；登录态在持久 session 里，不受影响。
	if data, ok := closing.Data.(*BrowserTabData); ok && data != nil {
		destroyBrowserTabView(data)
	}

	// 辅助对话 tab 关闭：只释放 runtime，不删除 child 会话记录（对齐原版）。
	// 必须在解锁后执行：清理会回调宿主（DropSession/Revoke/Release），
	// 持有 app.mu 时调用会与它们反向加锁形成死锁。
	if data := sideChatTabData(closing); data != nil {
		app.CloseSideChatSession(data.SessionID)
	}
}

// destroyFileTabWebViews 释放文件 Tab 的 HTML/SVG WebView。
//
// 一个 WebKitWebProcess 约 130MB RSS（实测简单页面），隐藏保留不值得：
// 切走 Tab、收起面板、切到源码时销毁，切回时按需重建。
func destroyFileTabWebViews(data *FileTabData) {
	if data == nil {
		return
	}
	if data.HTMLWebView != nil {
		data.HTMLWebView.Destroy()
		data.HTMLWebView = nil
	}
	if data.SVGWebView != nil {
		data.SVGWebView.Destroy()
		data.SVGWebView = nil
	}
}

// destroyBrowserTabView 释放浏览器面板的 WebView。
// 登录态在持久 session 里，重建页面不会丢登录；页面状态会丢，可接受。
func destroyBrowserTabView(data *BrowserTabData) {
	if data == nil {
		return
	}
	if data.View != nil {
		data.View.Destroy()
		data.View = nil
	}
}

// destroyActiveSidePaneWebViewsLocked 释放当前激活 Tab 的 WebView。
// 调用方需持有 app.mu；Destroy 只投递到主线程，不会回调 ChatApp。
func (app *ChatApp) destroyActiveSidePaneWebViewsLocked() {
	for _, tab := range app.SidePaneTabs {
		if tab.ID != app.ActiveSidePaneTabID {
			continue
		}
		switch data := tab.Data.(type) {
		case *FileTabData:
			destroyFileTabWebViews(data)
		case *FileManagerTabData:
			if data.Preview != nil {
				destroyFileTabWebViews(data.Preview)
			}
		case *BrowserTabData:
			destroyBrowserTabView(data)
		}
		return
	}
}

// OpenChangesTab 打开或聚焦会话全量代码变更视图 (Review)
func (app *ChatApp) OpenChangesTab() {
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "sidepane:changes",
		Kind:     SidePaneTabChanges,
		Title:    locales.SidePaneChangesTitle(),
		Subtitle: locales.SidePaneChangesSubtitle(),
		Closable: true,
	})
}

// OpenTurnChangesTab 在右侧面板打开仅包含本轮改动文件的变更审查视图。
func (app *ChatApp) OpenTurnChangesTab(changes []*TurnFileChange) {
	ws := app.resolveCurrentWorkspaceRoot()
	items := make([]*components.ArtifactItem, 0, len(changes))
	for _, change := range changes {
		if change == nil || strings.TrimSpace(change.Path) == "" {
			continue
		}
		title := change.FileName
		if title == "" {
			title = filepath.Base(change.Path)
		}
		diffText := ""
		if isUnifiedDiff(change.Diff) {
			diffText = change.Diff
		} else {
			resolved := resolveTurnChangePath(ws, change.Path)
			if data, err := os.ReadFile(resolved); err == nil && len(data) > 0 {
				diffText = buildNewFileDiff(change.Path, string(data))
			}
		}
		items = append(items, &components.ArtifactItem{
			ID:       "turn-change:" + normalizedTurnChangePath(change.Path),
			Path:     change.Path,
			Title:    title,
			Type:     "diff",
			DiffText: diffText,
		})
	}
	expanded := make(map[string]bool, len(items))
	for i, item := range items {
		if i == 0 || len(items) <= 5 {
			expanded[item.ID] = true
		}
	}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "sidepane:turn-changes",
		Kind:     SidePaneTabChanges,
		Title:    locales.SidePaneTurnChangesTitle(),
		Subtitle: locales.SidePaneTurnChangesSubtitle(),
		Closable: true,
		Data: &ChangesTabData{
			ExpandedFiles: expanded,
			TurnScoped:    true,
			Title:         locales.SidePaneTurnChangesTitle(),
			Items:         items,
		},
	})
}

// sidePaneTabTitle 取路径的尾段作为页签标题，语义照搬原版
// packages/ui/src/lib/path.ts 的 getPathLeaf：先把反斜杠归一化成 `/`、
// 去掉结尾分隔符，再取最后一段。
//
// 为什么不能只按 `/` 切：Windows 路径（C:\Users\...）一个 `/` 都没有，
// 旧实现会直接退化成整条路径，页签标题变成上千 px 的长文本，
// 撑爆 tab 条并把后面的关闭按钮挤出可视区。
func sidePaneTabTitle(path string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(path), `\`, "/")
	normalized = strings.TrimRight(normalized, "/")
	if idx := strings.LastIndex(normalized, "/"); idx >= 0 && idx < len(normalized) {
		if leaf := normalized[idx+1:]; leaf != "" {
			return leaf
		}
	}
	if normalized != "" {
		return normalized
	}
	return path
}

// OpenDiffTab 打开或聚焦单文件 Myers Diff 详情
func (app *ChatApp) OpenDiffTab(path, diffText string) {
	add, del := calcDiffStats(diffText)
	title := sidePaneTabTitle(path)
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "diff:" + path,
		Kind:     SidePaneTabDiff,
		Title:    title,
		Subtitle: path,
		Closable: true,
		Data: &DiffTabData{
			Path:     path,
			DiffText: diffText,
			AddCount: add,
			DelCount: del,
		},
	})
}

// OpenFileTab 打开或聚焦代码文件只读预览
func (app *ChatApp) OpenFileTab(path, content string) {
	title := sidePaneTabTitle(path)

	// 位图先分流：直接把二进制塞进 Content 当源码画出来，就是用户看到的
	// 「点预览打开的是乱码」；这里按磁盘文件解码成位图交给图片视图。
	if isRasterImagePath(path) {
		data := &FileTabData{Path: path, LineCount: 1}
		resolved := app.resolveLocalPath(path)
		if img, err := loadAttachment(resolved); err != nil {
			data.ImageError = err.Error()
		} else if img != nil && img.Kind == AttachmentImage {
			data.Image = img
			if img.Name != "" {
				title = img.Name
			}
		} else {
			data.ImageError = locales.SidePaneNotPreviewableImage()
		}
		app.OpenSidePaneTab(&SidePaneTab{
			ID:       "file:" + path,
			Kind:     SidePaneTabFile,
			Title:    title,
			Subtitle: path,
			Closable: true,
			Data:     data,
		})
		return
	}

	if content == "" && path != "" {
		if data, err := os.ReadFile(path); err == nil {
			content = string(data)
		}
	}
	if content == "" {
		content = locales.SidePaneEmptyFileContent()
	}
	lines := len(strings.Split(content, "\n"))
	data := &FileTabData{
		Path:      path,
		Content:   content,
		LineCount: lines,
	}
	if isSVGPath(path) {
		if raw := app.readSVGSource(path); raw != "" {
			// 查阅工具的 output 带行号，不能直接当 SVG 原文解析；
			// 路径能落到磁盘时优先用磁盘原文，失败再保留调用方内容。
			data.Content = raw
			data.LineCount = len(strings.Split(data.Content, "\n"))
		}
		if svg, err := parseSidePaneSVG(path, data.Content); err == nil {
			data.SVG = svg
		} else {
			data.SVGError = err.Error()
			// WebView 可用时仍允许预览：WebView 能渲染纯 Go 解析失败的 SVG。
			// 只有没有 WebView 时才直接回退源码。
			if !app.svgWebViewEnabled() {
				data.SVGSource = true
			}
		}
	}
	if isHTMLPath(path) {
		// 与 SVG 同理：工具 output 可能带行号，预览优先用磁盘原文。
		if raw := app.readHTMLSource(path); raw != "" {
			data.Content = raw
			data.LineCount = len(strings.Split(data.Content, "\n"))
		}
		data.HTMLPreview = app.htmlPreviewEnabled()
	}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "file:" + path,
		Kind:     SidePaneTabFile,
		Title:    title,
		Subtitle: path,
		Closable: true,
		Data:     data,
	})
}

// resolveLocalPath 把工作区相对路径解析成可读的路径：工作区里有就用它，
// 否则保留原路径（测试与无工作区场景按进程目录解析）。
func (app *ChatApp) resolveLocalPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if root := app.resolveCurrentWorkspaceRoot(); root != "" {
		resolved := filepath.Join(root, path)
		if _, err := os.Stat(resolved); err == nil {
			return resolved
		}
	}
	return path
}

// readSVGSource 读取 SVG 的磁盘原文。
// 有会话工作区时按工作区解析相对路径；草稿/测试没有工作区时保留
// 进程目录的相对路径回退，方便从工具卡直接打开仓库里的图标文件。
func (app *ChatApp) readSVGSource(path string) string {
	resolved := path
	if root := app.resolveCurrentWorkspaceRoot(); root != "" && !filepath.IsAbs(resolved) {
		resolved = filepath.Join(root, resolved)
	}
	raw, err := os.ReadFile(resolved)
	if err != nil && resolved != path {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return ""
	}
	return string(raw)
}

// OpenTerminalTab 打开或聚焦终端执行输出
func (app *ChatApp) OpenTerminalTab(id, cmd, output, status string, exitCode int) {
	title := cmd
	if len(title) > 20 {
		title = title[:18] + "..."
	}
	if title == "" {
		title = locales.SidePaneSurfaceTerminal()
	}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "terminal:" + id,
		Kind:     SidePaneTabTerminal,
		Title:    title,
		Subtitle: cmd,
		Closable: true,
		Data: &TerminalTabData{
			Command:  cmd,
			Output:   output,
			ExitCode: exitCode,
			Status:   status,
		},
	})
}

// OpenBashOutputTab 打开或聚焦一条后台 bash 任务（含前台超时转后台）
// 的实时输出。同一任务复用同一个 tab，重复点击只是切回它。
func (app *ChatApp) OpenBashOutputTab(snap bash.BackgroundTaskSnapshot) {
	title := snap.Description
	if title == "" {
		title = snap.Command
	}
	title = truncateRunes(title, 24)
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "bash:" + snap.ID,
		Kind:     SidePaneTabBashOutput,
		Title:    title,
		Subtitle: snap.Command,
		Closable: true,
		Data: &BashOutputTabData{
			TaskID:      snap.ID,
			Command:     snap.Command,
			Description: snap.Description,
			OutputPath:  snap.OutputPath,
			StartedAt:   snap.StartedAt,
			FinishedAt:  snap.FinishedAt,
			Running:     snap.Running,
			Canceled:    snap.Canceled,
			ExitCode:    snap.ExitCode,
		},
	})
}

// OpenPlanTab 打开或聚焦当前计划模式详情
func (app *ChatApp) OpenPlanTab(planText, status string) {
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "sidepane:plan",
		Kind:     SidePaneTabPlan,
		Title:    locales.SidePanePlanTitle(),
		Subtitle: locales.SidePanePlanSubtitle(),
		Closable: true,
		Data: &PlanTabData{
			Plan:   planText,
			Status: status,
		},
	})
}

// OpenTraceTab 打开指定会话的模型调用轨迹。
// 目标不是当前会话时先切过去：轨迹面板直接读 CurrentSession 与实时消息，
// 只有当前会话才能拿到运行中的增量并自动刷新。
func (app *ChatApp) OpenTraceTab(sessionID, title string) {
	if sessionID == "" {
		return
	}
	if app.CurrentSession == nil || app.CurrentSession.ID != sessionID {
		app.SelectSession(sessionID)
	}
	if app.CurrentSession == nil || app.CurrentSession.ID != sessionID {
		return
	}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "trace:" + sessionID,
		Kind:     SidePaneTabTrace,
		Title:    locales.SidePaneSurfaceTrace(),
		Subtitle: title,
		Closable: true,
		Data:     &TraceTabData{SessionID: sessionID},
	})
}

// OpenCurrentTraceTab 打开当前会话的调用轨迹（空面板入口使用）。
func (app *ChatApp) OpenCurrentTraceTab() {
	if app.CurrentSession == nil {
		return
	}
	app.OpenTraceTab(app.CurrentSession.ID, app.CurrentSession.Title)
}

// GetChangesCount 统计本会话产生的代码变更文件数
func (app *ChatApp) GetChangesCount() int {
	app.mu.Lock()
	defer app.mu.Unlock()
	count := 0
	for _, a := range app.Artifacts {
		if a.Type == "diff" || a.Type == "file" || a.Type == "markdown" {
			count++
		}
	}
	return count
}

// calcDiffStats 统计统一 diff 文本的新增与删除行数
func calcDiffStats(diffText string) (add, del int) {
	lines := strings.Split(diffText, "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
			add++
		} else if strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---") {
			del++
		}
	}
	return
}
