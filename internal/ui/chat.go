package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/diag"
	"liyp.cc/cofellow/internal/filecheckpoint"
	"liyp.cc/cofellow/internal/importer/zcode"
	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/model"
	"liyp.cc/cofellow/internal/notify"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/powermgr"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/remotehost"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
	"liyp.cc/cofellow/internal/tools/search"
	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// ToolDisplayItem / SubagentProgress / MessagePart / TurnFileChange 的类型定义
// 与片段推导规则都在 internal/chat/model（原生客户端共用）；这里的同名类型是别名，
// 见 message_parts.go。

// ChatMessageItem 单条消息展示状态
type ChatMessageItem struct {
	ID            int
	Role          types.RoleType
	Text          string
	Reasoning     string
	ReasoningOpen bool
	Tools         []*ToolDisplayItem
	Done          bool
	// Parts 是助手消息的有序片段（思考/正文/工具按真实到达顺序）。
	// 它是顺序的唯一真相；Text/Reasoning/Tools 是 rebuildDerived 产出的派生缓存。
	// 见 message_parts.go 与 docs/ui/message-stream-rendering-spec.md §3.2。
	Parts []MessagePart
	// FoldOpen 是过程折叠区的用户展开态；只有运行中强制展开、忽略此值，
	// 停止/失败与正常完成一样由用户决定是否展开。
	FoldOpen bool
	// WorkGroupOpen 是折叠区内「已执行 N 命令」分组的展开态，key 是组首片段下标。
	// 与 FoldOpen 同一口径：只是展示态，不持久化；切回会话按默认收起重新开始。
	WorkGroupOpen map[int]bool
	// TurnStartedAt / TurnDurationMs 是本轮工时，折叠标题「已工作 N 秒」用。
	// 不读 TurnLoop 内部计时，避免与用量统计形成第二份事实。
	TurnStartedAt  time.Time
	TurnDurationMs time.Duration
	// CreatedAt 记录消息发送或完成时间（零值表示历史缺省，UI 不渲染）。
	CreatedAt time.Time
	// Metrics 记录本轮执行质量与用量指标（工时、TPS、缓存命中率、工具分布等），
	// 由内核层 ComputeTurnMetrics 统一计算，UI 仅做无逻辑直显。
	Metrics *types.TurnMetrics
	// UsageSteps 是本轮每次模型调用的用量明细（来自 TurnUsageRecord.Steps）。
	// 消息指标只需要整轮汇总；调用轨迹面板要靠它展示逐步 IN/OUT、耗时与时间，
	// 因此复用 applyTurnUsagesToMessages 的匹配结果，避免再写一套轮次对齐逻辑。
	UsageSteps []types.StepUsage
	// Attachments 是用户消息携带的图片/文件（历史消息从 ContentBlock 还原）。
	Attachments []*Attachment
	// SideChatQuotes 是辅助对话用户气泡携带的引用胶囊（纯展示态，不单独落盘；
	// 原文已编码在发给模型的 Content 引用块前缀里，回读时从中解析还原）。
	SideChatQuotes   []SideChatQuote
	QuotePopoverOpen bool
	// GeneratedImages 是模型在本轮回复里直接生成的图片（来自 assistant 消息的
	// Artifacts）。它属于回复内容，紧跟正文渲染；工具截图仍走轮末汇总，两者不混。
	GeneratedImages []types.ToolArtifact
	// SourceIndex 指向 CurrentSession.Messages 的下标，用于编辑/重试/分支定位；
	// -1 表示这条消息还没有对应的持久化历史（例如流式中或执行失败后未落盘）。
	//
	// 下标是派生值，会随「请求历史 / 落盘 transcript」两套视图错位漂移；
	// 定位优先用 SourceID（落盘消息的稳定 ID），SourceIndex 只作快速路径。
	SourceIndex int
	// SourceID 是对应 transcript 消息的 ID（types.ModelMessage.ID）。
	// 空串表示暂无持久化历史。它的值在落盘前后不变，是唯一不会漂移的锚点。
	SourceID string
	// Editing / EditText 是用户消息的内联编辑态；只存在于本轮 UI，不持久化。
	Editing  bool
	EditText string
	// TextOpen 是用户气泡正文的「展开全部」状态（仅对超长内容有意义）。
	//
	// 默认 false：贴了整段日志/堆栈的消息先折叠成少量行，避免一条消息占掉
	// 整屏、把上下文挤出视野。它只是展示态，不持久化——切回会话按默认折叠态
	// 重新开始，与 FoldOpen / FileChangesOpen 同一口径。
	TextOpen bool
	// Failed/Error* 是本轮失败时的可读错误卡片；不写入 assistant 正文。
	Failed          bool
	ErrorTitle      string
	ErrorSummary    string
	ErrorDetail     string
	ErrorHTTPStatus int
	ErrorRetryable  bool
	ErrorOpen       bool
	// Stopped 表示本轮是用户主动停止，而不是执行失败。
	// 两者都置 Failed（折叠区强制展开、不给正常操作栏），但标题分别是
	// 「已停止」与「本轮失败」——用户按了停止键却看到「本轮失败」会以为程序出错。
	Stopped bool
	// Notice 是对话流里的状态分隔行（目前用于「上下文已压缩」）。
	// 它不是模型消息，也不写进 Session.Messages：只解释「历史为什么变短了」。
	Notice string
	// NoticeStatus 是压缩时间线的状态（started/completed/failed/skipped）。
	// started 时渲染 spinner，completed/failed 原地替换成结果或错误。
	NoticeStatus string
	// Origin 是这条 user 消息的结构化来源（伙伴派活 / 委派回报）；
	// nil 表示本机用户亲手输入。与 types.ModelMessage.Origin 同源，
	// 只由两条渲染路径从内核复制，不在 UI 侧猜。
	//
	// 带来源的消息**不渲染成右对齐用户气泡**，而是左对齐来源卡：用户的话在右、
	// 别人发来的在左，这是最省认知成本的一条线索（origin spec §5.1）。
	Origin *types.MessageOrigin
	// FileChanges 是本轮工具调用产生的文件变更摘要（按路径去重）。
	// 从本轮 assistant ToolCalls + ToolResult 派生，不持久化；切回历史时按轮重建。
	FileChanges     []*TurnFileChange
	FileChangesOpen bool
	// UndoState 是摘要的撤销态：有写前快照才显示「撤销」，撤销后转为「已撤销」。
	// 只在构建摘要时按快照索引计算，不参与逐帧渲染。
	UndoState TurnUndoState
	// previewCards 是正文反推出的文件预览卡片缓存（见 preview_cards.go）。
	// 惰性计算，只在轮次结束后算一次；nil 表示「还没算过」，空切片表示
	// 「算过但没有可用卡片」——两者必须区分，否则每帧都会重跑正则。
	previewCards []previewCardFor
	// visualizeCache 缓存正文里的 ::visualize 解析结果（见 conversation_parts.go）。
	// 正文每帧重绘，解析是 O(n)；同一段文本只解析一次。
	visualizeCache visualizeCache
}

// TurnFileChange 是一轮对话里单个文件的最终变更摘要。
// TurnFileChange 见 message_parts.go 的类型别名。

// UpdateDispatcher 跨协程 UI 更新派发接口
type UpdateDispatcher func(fn func())

// staleRowKey 是 List 行数比 Messages 短时的占位行身份。
//
// 用独立类型而不是下标数字：mygo 拿它和上一帧存下的真实消息 ID（int）比较，
// 两者永远不会相等，既不会误命中别的行，也保证不做越界读。
type staleRowKey int

// ChatApp 原生自绘 UI 核心状态与控制器
type ChatApp struct {
	mu sync.Mutex
	// termTitleMu 只保护 TerminalTab.Title：它由终端插件的 OnTitle 回调
	// 经 Dispatcher 写入，而渲染线程每帧都要读。生产里 Dispatcher 是
	// win.Update（回到 UI 线程），测试里是同步直通，写入就落在插件 goroutine
	// 上——不单独加锁，-race 会把它报成数据竞争。
	termTitleMu sync.Mutex
	Messages    []*ChatMessageItem
	Input       string
	// paneRenderWidth / suppressSelectionAsk 是侧栏面板复用主对话渲染时的
	// 帧内覆盖：正文 Markdown 用面板宽度排块级内容（主对话列宽在侧栏里会多
	// 算出一倍），选区菜单也不提供「在辅助对话中提问」（辅助对话不能再开
	// 辅助对话，对齐原版）。只在一帧的同步构建期间由 withPaneRenderWidth
	// 设置并恢复，绝不跨帧持有。
	paneRenderWidth      float32
	suppressSelectionAsk bool
	// persistedSideChats 是辅助对话页签的跨启动基线：新建/关闭/删除父会话时
	// 维护，captureSidebarState 原样落盘。消息不在这里存——child 会话历史
	// 才是唯一事实来源，恢复时按 ForkBoundaryCount 重建（见 side_chat.go）。
	persistedSideChats []persistedSideChatTab
	// pendingCompactionNotices 按会话缓存「压缩提示」：事件到达时会话未显示，
	// 等用户切回该会话再补进对话流，避免提示丢失或被画到别的会话上。
	pendingCompactionNotices map[string][]string
	// compactingNotices 按 operationId 跟踪「正在压缩」的分隔行：
	// started 插入，completed/failed/skipped 原地替换，避免同一操作堆出多行。
	compactingNotices map[string]*ChatMessageItem
	// undoTurn 是「撤销本轮文件修改」的待确认请求；只在确认弹窗展示期间非空。
	undoTurn undoTurnTarget
	// InputDrafts 按 sessionId 保存 Composer 草稿；新任务草稿态使用 draftKeyNewTask。
	// 唯一写入口是 stash/restore/clear helper，切换会话与窗口关闭时随 ui-state.json 落盘。
	InputDrafts map[string]string
	// PendingAttachments 是当前 Composer 的待发送附件；AttachmentDrafts 按会话 key 暂存，
	// 与 InputDrafts 一样，切换会话不会丢失。
	PendingAttachments []*Attachment
	AttachmentDrafts   map[string][]*Attachment
	// QueuedPrompts 按会话 key 保存流式期间的待发送消息；唯一写入入口是 enqueue helper。
	QueuedPrompts map[string][]QueuedPrompt
	nextQueueID   int
	// QueueEdit 是「排队消息原位编辑」的 UI 状态；nil 表示没有编辑中的项。
	// 队列项本身仍留在内核队列里（被 HoldQueued 冻结），提交时原地替换。
	QueueEdit *QueueEditState
	// pendingQueueEditRestore 保存「编辑目标已失效、发送作为普通新消息」时要
	// 恢复的原草稿；正常编辑提交不走这条路径。
	pendingQueueEditRestore *queueEditRestore

	// Composer 弹出面板状态：/ 命令/技能、$ 技能、@ 文件/文件夹、# 对话、+ 附件菜单。
	PlusMenuOpen     bool
	SlashMenuOpen    bool
	SlashMenuIndex   int
	SlashMenuQuery   string
	SkillMenuOpen    bool
	SkillMenuIndex   int
	SkillMenuQuery   string
	MentionMenuOpen  bool
	MentionMenuIndex int
	MentionMenuQuery string
	SessionMenuOpen  bool
	SessionMenuIndex int
	SessionMenuQuery string
	// menuSignature 是当前活动 token 的 trigger:query；menuDismissedSignature
	// 记录按 Esc/点外部时的签名，签名变化后菜单可重新出现。
	menuSignature          string
	menuDismissedSignature string
	// composerMenuReveal 在选中项变化时让面板把该行 ScrollIntoView 一次，
	// 避免键盘移动到可视区外后高亮消失。
	composerMenuReveal bool
	composerCaret      int
	// composerTokenSnap 在文本未变、光标仍在 token 内时复用 query，
	// 避免方向键移动光标导致候选面板反复重过滤。
	composerTokenSnap *composerTokenState
	pendingCaret      int
	pendingCaretSet   bool
	// focusComposerFrames 在接下来几帧把焦点交还输入框（0 表示不处理）。
	//
	// 为什么需要：发送按钮与停止按钮在同一个树位置渲染，鼠标点发送会把
	// 焦点留在按钮上；流式开始后按钮变成停止按钮，此时按 Enter/Space
	// 会被 mygo 当成「点击聚焦按钮」直接停掉本轮，用户看到的是
	// 「没插手却被中断」（TurnUsageRecord.InterruptReason=desktop-stop）。
	// 用帧计数而不是布尔：发送会改变树结构（草稿→会话），输入框 id 随
	// 父节点变化，只聚焦一帧会在下一帧丢失，需要连续两帧确认。
	focusComposerFrames   int
	mentionCacheRoot      string
	mentionCacheAt        time.Time
	mentionCache          []search.WorkspaceEntry
	sessionMentionCache   []sessionCandidate
	sessionMentionCacheAt time.Time

	ListState ui.ListState
	// conversationScroll 按会话保存主对话列表的滚动位置（首行 + 是否贴底）。
	// 切走再切回时恢复阅读进度，而不是无条件跳到底部。
	conversationScroll map[string]conversationScrollPos
	// scrollRestorePending 表示下一帧的智能吸底要让位给刚恢复的阅读进度。
	scrollRestorePending bool
	// sidePaneScrolls 按「所有者会话 + 页签 ID」保存右侧面板滚动位置；
	// 切会话/切页签再回来不丢进度。sidePaneScrollTabID 是帧内正在渲染的页签。
	sidePaneScrolls     map[string]*ui.ScrollState
	sidePaneScrollTabID string
	// fileManagerNavPrefs 按工作区根目录缓存「文件」页签目录栏的显隐/宽度偏好（跨启动持久化）。
	fileManagerNavPrefs       map[string]fileManagerPrefEntry
	fileManagerNavPrefsLoaded bool
	// turnNavigator 是左缘问题导航轨的运行时状态（悬停格/活动格/轨道自身滚动）。
	// 它只属于「当前显示的会话」，切会话时 reset，避免悬停与高亮跨会话继承。
	turnNavigator turnNavigatorState
	MdOptions     markdown.Options
	// IsStreaming 是「**当前显示的**会话是否正在执行一轮」的派生快照。
	//
	// 唯一事实是 RunningSessionID：轮次属于哪个会话由它记录，而不是一个
	// 不带身份的布尔值。改造前它是一个全局 bool，用户中途切走会话后：
	//   - 新会话的消息被误判为「流式中」，内联编辑/重试/分支全部禁用；
	//   - 输入框显示停止按钮而不是发送按钮；
	//   - 侧栏无法表达「哪个任务在跑」——它只知道「有东西在跑」。
	// 现在 IsStreaming 只在帧首/访问器里由 RunningSessionID 与当前会话推导，
	// 不参与任何写入，见 syncStreamingFlagsLocked。
	IsStreaming bool
	// Seats 是**运行态的唯一所有者**（agent/session.Registry）。
	//
	// 为什么不在 UI 里自己维护一份 runningSessions：那会和 Seat 形成两份状态，
	// 违反「避免重复状态和多条写入路径」。UI 只做投影：isSessionRunningLocked
	// 查 seat 状态，取消走 seat.Interrupt，收尾走 seat.FinishTurn。
	//
	// 为 nil 时（极简测试构造）退化为「无会话在跑」，不 panic。
	Seats *agentsession.Registry
	// RunningSessionID 保留为「最近一次发起轮次的会话」，仅供诊断与既有测试读取。
	// 判断某会话是否在跑一律走 isSessionRunningLocked。
	RunningSessionID string
	// Runner 是「跑一轮」的接口，而不是具体的 *loop.TurnLoop。
	// 抽成接口是 P1 的第一步（docs/kernel/p1-session-seat-steps.md S1）。
	//
	// 多会话并行后它退化为「默认 runner」：真正执行时按会话工作区从
	// RunnerFactory 取独立实例（见 runnerForWorkspace），因为共用实例会
	// 卡在 TurnLoop.turnMu 上，第二个会话排队且界面无提示。
	Runner agentsession.TurnRunner
	// RunnerFactory 按（会话 ID, 工作区）取该会话专属的 runner。
	// 共用实例会让第二个会话阻塞在 TurnLoop.turnMu 上，因此并行必须每会话一个。
	RunnerFactory func(sessionID, workspacePath string) agentsession.TurnRunner
	// RevokeSessionGrants 由宿主注入：删除会话时回收它的会话级授权。
	// 不在这里直接 import permission，是为了让 UI 不依赖内核实现细节。
	RevokeSessionGrants func(sessionID string)
	// ReleaseRunner 由宿主注入：删除会话时丢弃它专属的 TurnRunner。
	ReleaseRunner func(sessionID string)
	SessionStore  session.Store
	// sessionMeta* 是侧栏与搜索共用的会话元数据缓存。
	//
	// 为什么必须缓存：View 每帧都要把会话列表交给侧栏与搜索；SQLite 的
	// ListSessions 每次都会跑一条全表 SELECT 并扫描十几列，每帧调用等于
	// 在 UI 线程上做 60 次/秒的数据库查询与字符串分配（pprof 实测约
	// 150–220KB/次）。这里按 TTL 复用，会话增删改后再显式失效。
	sessionMetaMu    sync.Mutex
	sessionMetaCache []session.SessionMeta
	sessionMetaAt    time.Time
	// buddyFilter* 缓存「剔除伙伴主会话后」的任务列表。
	//
	// 侧栏每帧都要这份过滤结果，而输入在 500ms TTL 内是同一份切片；此前
	// 每帧重建 hidden map + 复制整个列表，pprof 里 filterBuddyCanonical
	// 两分钟累计分配 460MB。命中条件：同一底层数组（首元素指针 + 长度）
	// 且伙伴集合摘要不变——测试里传进来的临时切片自然不命中。
	buddyFilterBuddies string
	buddyFilterIn      *session.SessionMeta
	buddyFilterInLen   int
	buddyFilterOut     []session.SessionMeta
	// sidebarModelCache 是侧栏派生数据的缓存（见 sidebar_model.go）：项目聚类、
	// 独立任务、分组/时间线/未读列表在同一次构建后由一个短窗口复用，避免每帧
	// 重排 305 个会话。
	//
	// sidebarRunningRev 是这个缓存的运行态失效键：轮次起止时递增
	// （bumpSidebarRunningRev），让「运行中置顶」的顺序立刻跟上，短窗口只作兜底。
	// 两者与上面的会话元数据缓存共用 sessionMetaMu，不新增锁对象。
	sidebarModelCache *sidebarModel
	sidebarRunningRev uint64
	ProjectStore      project.Store
	// BuddyService 是伙伴领域服务（列表/创建/身份文件）。nil 表示宿主没有伙伴能力。
	BuddyService *buddy.Service
	// Buddies / BuddyTaskOwners 是侧栏渲染投影，由 ReloadBuddies 从服务重算。
	// 不要每帧查库：TaskOwners 是全量 join，逐帧重算没有必要。
	Buddies              []*buddy.Profile
	BuddyTaskOwners      map[string]string
	BuddySectionExpanded bool
	// 伙伴任务进度（见 buddy_task_progress.go）：
	//   - buddyTaskLive 是进程内的实时 fold（唯一写入口 observeBuddyTaskEvent）；
	//   - buddyTaskIgnored 缓存「不是委派任务」的会话，避免每个会话都反查 link 表；
	//   - buddyTaskCache* 是持久化任务清单/快照的渲染缓存（按 TTL 刷新）。
	buddyTaskLive       map[string]*buddyTaskLive
	buddyTaskIgnored    map[string]bool
	buddyTaskCacheIDs   []string
	buddyTaskCacheRuns  map[string]*buddy.TaskRun
	buddyTaskCacheAt    time.Time
	buddyTaskCacheBuddy string
	buddyTaskCacheDirty bool
	// buddyTaskWriteCh 是任务进度落盘的单写通道：事件线程只投递，不阻塞执行路径。
	buddyTaskWriteCh     chan buddy.TaskRun
	buddyTaskWriterOnce  sync.Once
	CreateBuddyModalOpen bool
	NewBuddyName         string
	NewBuddyDescription  string
	// 创建弹窗的头像与模型草稿。
	NewBuddyAvatar        string
	NewBuddyProviderID    string
	NewBuddyModelID       string
	NewBuddyReasoning     string
	NewBuddyModelMenuOpen bool
	// 自定义头像：用户选图后先进入圆形裁剪弹窗，确认后把 256×256 的
	// PNG data URL 写回 NewBuddyAvatar。位图与原始字节只在弹窗打开期间持有。
	BuddyAvatarCropOpen  bool
	BuddyAvatarCropZoom  float64
	BuddyAvatarCropPanX  float32
	BuddyAvatarCropPanY  float32
	buddyAvatarCropBmp   *ui.Bitmap
	buddyAvatarCropRaw   []byte
	buddyAvatarCropName  string
	buddyAvatarCropDrag  bool
	buddyAvatarCropDragX float32
	buddyAvatarCropDragY float32
	buddyAvatarBitmaps   map[string]*ui.Bitmap
	// 伙伴身份编辑弹窗（SOUL / 用户画像 / overlay）。
	BuddySettingsOpen   bool
	BuddySettingsID     string
	BuddySettingsName   string
	BuddySettingsStatus buddy.Status
	BuddySoul           string
	BuddyUserProfile    string
	BuddyOverlay        string
	BuddySkills         []buddy.SkillInfo
	// 删除伙伴二次确认（Home 与工作区保留，这里删的是 Profile 与关联）。
	DeleteBuddyConfirmOpen bool
	DeleteBuddyID          string
	DeleteBuddyName        string
	boundWorkspacePath     string
	// boundProjectPath 是运行时当前绑定的项目主目录（worktree 会话为源仓库），
	// 用于判断设置页选中的项目是否就是当前运行时投影的项目。
	boundProjectPath string
	CurrentSession   *session.Session
	// 草稿态：新建任务时先不落盘，只在首条 Prompt 提交时才真正创建会话，
	// 避免点一次「新建任务」就留下一个空任务（原版新建只切到草稿视图）。
	Draft              bool
	DraftProjectID     string
	DraftProjectName   string
	DraftWorkspacePath string
	// draftPromptRecorded 标记首条 Prompt 已在创建会话时写入历史，避免 SubmitPrompt 重复追加。
	draftPromptRecorded bool
	MemoryStore         *store.MemoryStore
	PlanCtrl            *plan.Controller
	PlanReg             *plan.Registry
	PlanExpanded        bool
	// PlanFeedbackText 是计划审批卡反馈输入框的跨帧缓冲（TextInput 持有指针）。
	// 批准/驳回/忽略、切会话、退出计划模式时必须清空，避免上一份方案的意见
	// 泄漏到下一份方案。PlanFeedbackRequestID 记录缓冲归属，远端答复/新方案
	// 换 RequestID 时也能自动清空。
	PlanFeedbackText      string
	PlanFeedbackRequestID string
	Scheduler             *automation.Scheduler
	OffPeakQueue          *automation.OffPeakQueue
	// automationPage 是自动化主视图（列表 / 编辑 / 运行历史）的全部页面状态。
	// 业务事实仍以 automation.Store 为准，这里只存视图与草稿。
	automationPage automationPageState
	// RunNextOffPeak 由宿主注入：手动消费队首闲时任务（真实执行在 Runtime）。
	// UI 不直接持有 Runtime，避免反向依赖。
	RunNextOffPeak func(ctx context.Context) (*automation.OffPeakTask, error)
	// BackgroundTasks 由宿主注入（Runtime.Background）：状态胶囊行据此展示
	// 运行中的后台 bash 任务（对齐原版「活跃」胶囊）。nil 时只显示子代理。
	BackgroundTasks    *bash.BackgroundManager
	Artifacts          []*components.ArtifactItem
	SelectedArtifactID string
	ActiveTab          int // 0: 💬 Chat, 1: ⏱ Automations, 2: 🧩 Plugins, 3: 📚 Knowledge（原「文件与变更」Tab 已并入状态胶囊与侧栏 Review）
	SelectedAnswers    map[string]string
	// QuestionCustomAnswers 是澄清提问的手输答案（题面 → 文本）。
	// 与 SelectedAnswers 分开存：单选题里「输入」会清掉已选选项，两者互斥但不互相覆盖。
	QuestionCustomAnswers map[string]string
	// QuestionCustomText 是末行输入框的绑定缓冲。必须跨帧稳定（TextInput 把指针
	// 存在 editor 上并跨帧写入），因此挂在 ChatApp 上而不是每次渲染新建局部变量。
	QuestionCustomText string
	// QuestionCustomFor 标识缓冲当前归属（requestID + 题面），换题/换批时用它
	// 判断是否要把缓冲同步成该题已存的手输答案。
	QuestionCustomFor string
	QuestionFlow      QuestionFlowState
	Dispatcher        UpdateDispatcher
	// asyncDispatcher 报告 Dispatcher 是否真的会把闭包投递到 UI 线程（宿主注入了
	// win.Update / postMain）。为 false 时构造期填入的是同步兜底实现：此时若在
	// 后台协程里写 UI 状态，就会与渲染线程竞争，只能同步执行。
	asyncDispatcher bool
	StatusMessage   string
	// toasts 是待展示的一次性轻提示队列（见 toast.go），每帧 View 末尾交给 ToastHost。
	// 后台协程也会投递，故由 toastsMu 保护。
	toasts   []uiToast
	toastsMu sync.Mutex
	// pendingRetry 记录「用户点了重试，但当前会话仍在收尾」的待重放请求。
	// 键是会话 ID。停止/提交后到收尾落定之间有个短暂窗口（收尾闭包经
	// Dispatcher 异步执行），此时点重试若直接丢弃，用户会觉得「点了没反应」。
	// 这里改为记下来，在本轮收尾时自动重放一次（见 service_adapters.go）。
	pendingRetry map[string]bool
	// pendingEdit 记录「用户在本轮运行中点了保存并重新生成」的待执行编辑。
	// 键是会话 ID。运行中正在跑的那条用户提问还没写进 CurrentSession.Messages
	// （SourceID 尚未回填），此刻无法定位截断；先停当前轮，收尾落定后再截断重发
	// （对齐原版 ZCode 的 preemptActiveTurnAndWait 语义，见 message_actions.go）。
	pendingEdit map[string]*pendingMessageEdit
	// awaitingSessions 是「正在等用户确认/回答」的会话集合（见 interaction_badge.go）。
	// 每帧 View 帧首重算一次，侧栏任务行只做 map 查询，不再逐行扫请求表。
	awaitingSessions awaitingSessions

	// 外壳状态：原版侧栏 264px（默认=最小），可收起至 0。
	// 所有者是 ChatApp 自身；view 只用 sidebarWidth(c) 读换算后的渲染宽度，
	// 拖拽/键盘/双击复位的写入统一走 setSidebarWidth（sidebar_resize.go）。
	SidebarOpen      bool
	SidebarWidth     float32
	ProjectsExpanded bool
	TasksExpanded    bool
	ShowMoreTasks    bool
	ExpandedProjects map[string]bool
	// ProjectTasksShowAll 记录哪些项目节点下的任务列表已「显示更多」展开到全部。
	// 仅内存态：重启后回到默认的 sidebarTaskPreviewLimit 条预览，与列表默认折叠一致。
	ProjectTasksShowAll map[string]bool
	Projects            []*ProjectItem // 项目实体列表（包含绑定物理路径）

	// 任务列表标题行的两个入口（见 sidebar_search.go）：
	// SidebarSearchState 是搜索弹窗的瞬时状态（不落盘），
	// SidebarFilter 的 View 是侧栏视图的唯一事实并落盘 ui-state.json。
	SidebarSearchState SidebarSearchState
	SidebarFilter      SidebarFilterState
	// sidebarGroupNames 是任务「移动到分组」子菜单的可选分组（去重排序）。
	// 它是渲染投影：每帧由 sidebarRenderTaskViews 从会话元数据重建，
	// 分组事实仍在 Session.GroupID（见 docs/ui/sidebar-task-groups-spec.md §3）。
	sidebarGroupNames []string
	// SearchIndex 是会话正文的只读搜索索引（internal/session/search_index.go），
	// 按文件 mtime 增量刷新，不参与会话事实。
	SearchIndex *session.SearchIndex

	// 侧栏拖拽的瞬时状态：overshoot 记录指针拖过宽度上下限的距离，回拖时
	// 先抵消它再移动把手，避免在边界处抖动（对齐 mygo ui.Split 的处理）。
	sidebarDragging  bool
	sidebarOvershoot float32

	// 会话视图状态
	ShowBackToBottom bool

	// 顶栏前进/后退历史（nav_history.go）。
	// navIndex 指向当前位置；navSuppressSync 在 goBack/goForward 恢复位置后抑制一次入栈；
	// navReplaceDraft 在草稿提交成会话的那一帧把栈顶草稿原地替换为会话。
	navHistory      []navRoute
	navIndex        int
	navSuppressSync bool
	navReplaceDraft bool

	// Side Pane 右侧面板状态（P0-6）
	// SidePaneWidth 是用户偏好的面板宽度（唯一写入口 setSidePaneWidth）；
	// 渲染宽度走 sidePaneWidth(c)，窗口变窄时只收敛不改写偏好。
	SidePaneOpen        bool
	SidePaneWidth       float32
	SidePaneTabs        []*SidePaneTab
	ActiveSidePaneTabID string
	// 右侧面板的展开态 / Tab 列表 / 激活项是会话级 UI 状态：
	// sidePaneOwners 保存非当前会话（或草稿）离开时的快照，
	// sidePaneOwnerKey 显式记录当前工作副本属于哪个所有者。
	// 宽度仍是全局偏好，不放进快照。规范见 docs/ui/ui-shell-spec.md §18。
	sidePaneOwners   map[string]sidePaneOwnerState
	sidePaneOwnerKey string

	// 右侧面板拖拽的瞬时状态，与侧栏同一套越界记账（见 side_pane_resize.go）。
	sidePaneDragging  bool
	sidePaneOvershoot float32

	// 窗口控制回调（无边框客户端自绘）
	OnMinimize       func()
	OnMaximize       func()
	OnClose          func()
	WindowMaximized  bool
	WindowFullScreen bool
	// WindowFocused 是窗口焦点快照，供通知策略判定「用户是不是就在看」。
	// 写入方是宿主（win.OnFocus/OnBlur），UI 只读；启动时由宿主播种一次。
	WindowFocused bool
	// WebViewWindow 是宿主注入的窗口，用于创建 HTML/SVG/浏览器 WebView。
	// nil 表示无 WebView 能力（测试、CLI、无头环境）；所有 WebView 入口
	// 必须先检查 WebViewAvailable 与 WebViewWindow，失败回退源码/纯 Go。
	WebViewWindow *mygo.Window
	// WebViewAvailable 是启动时 mygo.WebViewAvailable() 的探测结果。
	// 设置页据此决定是否显示 WebView 相关开关；不可用时隐藏，不出现假选项。
	WebViewAvailable bool
	// PreviewHTMLBackend / PreviewSVGBackend 是启动时从 config.preview 读取的
	// 规范化后端（webview / source / native）。设置页修改后同步更新；
	// 渲染层只读这两个字段，避免每帧读盘。
	PreviewHTMLBackend string
	PreviewSVGBackend  string
	// expandedVisualize 是当前内联展开的交互视图（全局唯一）。
	// 同一时间只展开一个；收起/切会话时销毁 WebView，释放 web 进程。
	expandedVisualize *expandedVisualizeState
	// lastInputAt 是最近一次真实用户输入（按键/文本/指针按下）的时刻。
	//
	// 通知策略不能只看 WindowFocused：电脑放着没人时窗口可能一直挂在前台，
	// 只看焦点会把「人不在」误判成「人在看」，于是既不弹通知也不标未读。
	// 用「最近有没有真实输入」判断人是否在场，才符合「通知是给不在场的人看的」。
	// 写入方是根容器的 ObserveInput（noteUserInput），受 mu 保护。
	lastInputAt time.Time
	// lastViewedMark 是上一次向手机广播 session.viewed 的时刻（节流用）。
	lastViewedMark time.Time
	// CloseBehavior 是「关闭主窗口时」的行为（未设置 / 最小化 / 退出）。
	// 事实在 config.json 的 behavior 段；这里只是投影，HandleCloseRequest 读它。
	CloseBehavior config.BehaviorConfig
	// closeConfirm 是首次关闭询问弹窗的状态（宿主线程置位、UI 线程渲染）。
	closeConfirm closeConfirmState
	// OnCloseChoiceResolved 在用户于询问弹窗里做出选择后回调宿主，
	// 由宿主执行「隐藏到托盘」或「真正退出」。取值见 config.CloseAction*。
	OnCloseChoiceResolved func(action string)

	// PowerMgr 是「保持电脑唤醒」的行为服务（internal/powermgr）。
	// 由宿主注入（真正阻止休眠的平台能力在入口处装配）；Web / CLI / 无头测试
	// 传 nil 时整体惰性。UI 只负责把设置项投影进去。
	PowerMgr *powermgr.Manager
	// KeepAwake 是「保持电脑唤醒」的界面投影，事实在 config.json 的 behavior 段。
	KeepAwake bool
	// ShowEditorSessions 是「在任务列表显示编辑器会话」的界面投影，
	// 事实在 config.json 的 behavior 段。
	ShowEditorSessions bool
	// CtrlEnterSend / SendMode 是「消息输入」两项偏好的界面投影。
	// 事实同样在 config.json；发送链路读它们决定 Enter 的语义。
	CtrlEnterSend bool
	SendMode      string

	// TitleGenerationEnabled 由桌面宿主开启「首轮标题模型命名」（见 session_title_gen.go）。
	// 默认关闭：Web/CLI/Bot 不经过 ChatApp，测试与无头场景也不应发起额外模型请求。
	TitleGenerationEnabled bool

	// 顶栏右侧抽屉/面板控制状态（对齐图二、四、五）。
	// 任务详情浮层已移除：改为 composer 上方常驻状态胶囊行（composer_status.go）。
	TerminalDrawerOpen   bool    // 按钮二：底部终端抽屉开关（图四 Toggle terminal drawer）
	TerminalDrawerHeight float32 // 底部终端抽屉高度（默认见 defaultTerminalDrawerHeight）

	// 状态胶囊的展开态（composer_status.go）。同一时刻最多展开一个，
	// 由 toggleStatusCapsule 互斥保证；详情浮层用 PopoverBase，点外部/Escape 自动收起。
	StatusTodoOpen       bool
	StatusFilesOpen      bool
	StatusActivityOpen   bool
	StatusBuddyTasksOpen bool

	// 终端抽屉拖拽的瞬时状态（与侧栏同一套越界记账）。
	terminalDragging  bool
	terminalOvershoot float32
	// terminalPressY 是拖拽条上最近一次按下的纵向位置（元素本地坐标）。
	terminalPressY float32
	// composerBottom 是上一帧输入卡的底边（窗口坐标）。草稿态用它给抽屉封顶：
	// 上拉时输入框不动，终端最多拉到输入卡下沿。
	composerBottom float32

	// TerminalShell 是「集成终端 Shell」偏好的界面投影（唯一事实在
	// config.json 的 terminal.shell 段）。空串表示自动选择。
	// 新建终端时按它解析实际 shell；已在跑的会话不重启（与真实终端一致）。
	TerminalShell string

	// 终端会话（真实 PTY）：每个标签一个 shell 进程。
	// Terminals / ActiveTerminalID / TerminalDrawerOpen 是「当前工作区」的工作副本，
	// 切到其它工作区时暂存进 terminalWorkspaces（PTY 保活不杀，对齐原版）。
	Terminals          []*TerminalTab
	ActiveTerminalID   string
	terminalWorkspace  string
	terminalWorkspaces map[string]terminalWorkspaceState
	nextTerminalSeq    int
	// terminalAdv 缓存等宽字符宽度（DIP），避免每帧测量
	terminalAdv float32

	// PermissionMode 是 config.PermissionConfig.Mode 的界面投影（唯一事实在配置文件）。
	// 取值见 config.PermissionMode* 常量（**不含 plan**），由 syncPermissionModeFromConfig
	// 启动读盘、selectPermissionMode 切换写盘，不做独立的界面默认值。
	PermissionMode string
	// PlanEnabled 是 config.PermissionConfig.PlanEnabled 的界面投影。
	// 与 PermissionMode 是两个独立事实：它只表示「下一个任务是否从计划开始」，
	// 不参与权限判定；批准方案后闸门随 plan.Controller 状态失效，与这个开关无关。
	PlanEnabled     bool
	ModeMenuOpen    bool
	ContextMenuOpen bool
	ModelMenuOpen   bool
	// 草稿态 context header 的两个下拉：项目选择与 Git 分支信息
	ComposerProjectMenuOpen bool
	BranchMenuOpen          bool
	BranchChoices           []string
	BranchTargetPath        string
	BranchChoicesAt         time.Time

	// 消息操作栏「分支」下拉（当前目录 / 新 worktree）。
	// 每轮一个按钮，所以用 MsgID 记录是哪条消息的菜单，不能共用一个 bool。
	// MsgID 是 ChatMessageItem.ID（从 1 开始），0 表示没有打开任何菜单。
	MessageBranchMenuOpen  bool
	MessageBranchMenuMsgID int
	// MessageBranchWorktreeAvailable 是打开菜单时探测的「能否在新 worktree 中分叉」：
	// 点击时算一次（git 探测约几毫秒），避免每帧每轮都跑 git。
	MessageBranchWorktreeAvailable bool

	// 分支切换受阻时的提交引导（对齐原版 GitBranchSwitcher 的 blocked/commit 两步）。
	// 只有「本地改动会被覆盖」两类失败进入这里，其余失败直接 toast。
	BranchAssistOpen   bool // 受阻对话框：列出会被覆盖的文件
	BranchCommitOpen   bool // 提交对话框：填提交信息、显示更改合计
	BranchAssistPath   string
	BranchAssistTarget string
	BranchAssistIssue  gitBranchIssue
	// BranchAssistFiles 是受影响文件的 +/- 预览；git 报错里有路径但没有行数时，
	// 以此为准补足（找不到明细的路径也会出现，行数记 0）。
	BranchAssistFiles []workspaceFileChange
	// BranchCommitMessage 是提交对话框里的草稿信息，留空则用自动生成的文案。
	BranchCommitMessage string
	BranchCommitError   string
	BranchBusy          bool
	// BranchCommitIdentityMissing 为真时在提交对话框顶部显示身份告警。
	BranchCommitIdentityMissing bool

	// 新建项目弹窗（源文件夹可原生选择，也可手填）
	CreateProjectModalOpen bool
	// 编辑项目弹窗：重命名、换源文件夹（单根，与项目模型一致）、删除项目。
	// 与新建共用同一个来源：草稿输入卡头部或侧栏项目右键菜单点进来。
	EditProjectModalOpen bool
	// EditProjectID 是被编辑项目的 ID；在弹窗关闭前保持不变，避免列表变化时改错项目。
	EditProjectID string
	// EditProjectName / EditProjectPath 是弹窗里的草稿值，点「保存」才写回项目。
	EditProjectName string
	EditProjectPath string
	// EditProjectError 是编辑弹窗的行内错误。
	EditProjectError string
	// EditProjectConfirmDelete 打开「删除项目」的二次确认。
	EditProjectConfirmDelete bool
	// GitGraphOpen 是 Git 图谱弹窗的开关；gitGraph 持有该弹窗的全部状态。
	// 走弹窗而不是右侧面板：原版就是居中弹窗，面板默认宽度装不下四列表格。
	GitGraphOpen bool
	gitGraph     *gitGraphState
	// DraftWorktreeOpen 是草稿态「在新 worktree 中运行」的勾选。
	// 纯内存：与正文草稿一样，切走再切回来不强制保留（避免用户忘了自己勾过）。
	DraftWorktree bool
	// DraftWorktreeUsed 记录本次草稿提交是否真的创建了 worktree（首条消息建会话时用）。
	// 与 DraftWorktree 分开是因为后者在提交时立刻被清空。
	DraftWorktreeUsed bool
	// WorktreeManagerOpen 是设备级 Worktrees 管理弹窗的开关。
	//
	// 列表按受管根统一扫描（含归属项目已不存在的遗留 worktree），异步加载：
	// 受管根下可能积压几十个 worktree，不能每帧跑 git。
	WorktreeManagerOpen        bool
	WorktreeManagerLoading     bool
	WorktreeManagerLoaded      bool
	WorktreeManagerDeleting    bool
	WorktreeManagerErr         string
	WorktreeManagerEntries     []WorktreeEntry
	WorktreeManagerConfirmPath string
	// WorktreeCardCollapsed 是会话开头「已创建 worktree」卡片的折叠态（默认展开）。
	// 会话级 UI 状态：切换任务时复位，保证每段对话第一次看到的是完整创建记录。
	WorktreeCardCollapsed bool
	NewProjectName        string
	NewProjectPath        string
	ProjectFormError      string
	// 信任文件夹确认弹窗
	TrustFolderModalOpen bool
	TrustFolderName      string
	TrustFolderPath      string
	// OnPickFolder 由桌面入口注入：打开系统文件夹选择器并返回所选目录（取消返回空）。
	// 测试与无头环境为 nil，此时只能手填源文件夹路径。
	OnPickFolder func() (string, error)
	// OnPickFiles 由桌面入口注入：多选文件作为附件；取消返回空。
	OnPickFiles func() ([]string, error)
	// OnPickImage 由桌面入口注入：单选一张图片（自定义伙伴头像）；取消返回空。
	OnPickImage func() (string, error)
	// OnSaveImage 由桌面入口注入：弹出系统保存对话框并把图片写盘，
	// 返回保存路径；用户取消时返回空路径。写入的是原图字节，不是重新编码的结果。
	OnSaveImage func(name string, data []byte) (string, error)
	// OnCopyImage 由桌面入口注入：把 PNG 图片写进剪贴板（mygo.Clipboard.WriteImage）。
	// 与 OnSaveImage 分开：一个是「另存为文件」，一个是「直接粘贴到别处」。
	OnCopyImage func(data []byte) error
	// OnPasteImage 由桌面入口注入：读取剪贴板图片（PNG）；无图片返回空。
	OnPasteImage func() ([]byte, error)
	// OnPasteFiles 由桌面入口注入：读取剪贴板里的文件/URI 列表（在文件管理器里
	// 「复制」得到的路径）。GNOME 系只给 text/uri-list，Ctrl+V 拿到的文本是空串，
	// 位图也读不到，只能靠它认出「粘贴的是一批文件」。
	OnPasteFiles func() ([]string, error)
	// SkillCatalog 返回当前工作区技能快照，供 / 菜单展示与展开。
	SkillCatalog func() []SkillItem
	// PluginCommandCatalog 返回已启用插件提供的斜杠命令快照。
	// 由宿主注入（Runtime.PluginCommands）；未接线时 / 菜单只有内置命令与技能。
	PluginCommandCatalog func() []plugin.ProjectedCommand
	// BuiltinToolCatalog 返回运行时注册的内置工具元数据列表，供设置页动态展示与反射。
	BuiltinToolCatalog func() []tools.ToolMetadata
	// LastPromptTokens 是最近一轮最后一个模型步骤的输入 token 数，用于上下文占用展示。
	// 运行中由 model.step 事件逐步刷新（单步口径），整轮收尾由 onSubmissionFinished 定稿。
	LastPromptTokens int
	// LastStepCachedTokens / LastStepInputTokens 是最近一次模型调用的缓存命中与
	// 输入（单步口径）。为什么单独存：LastCachedTokens/LastTotalInputTokens 是
	// 整轮累加口径，收尾后缓存命中率要恢复成整轮平均；运行中则按单步刷新，
	// 两个口径并存互不覆盖（见 cachedRatio）。
	LastStepCachedTokens int
	LastStepInputTokens  int
	// LastTotalInputTokens 是最近一轮所有步骤累加的总输入 token 数（用于准确计算整轮平均缓存命中率）。
	LastTotalInputTokens int
	LastCachedTokens     int
	// LastMetrics 记录最近一轮内核统一计算的执行指标快照。
	LastMetrics   *types.TurnMetrics
	LastBreakdown loop.ContextBreakdown
	CurrentModel  string
	// CurrentModelLabel 是模型展示名（目录里的 Name，缺省回落到 ID）。
	CurrentModelLabel string
	ThoughtLevel      string

	// 聊天页模型胶囊的供应商上下文（由保存的模型选择同步而来）
	// MenuProviders 模型菜单缓存的供应商目录（打开菜单时刷新一次）
	MenuProviders   []config.ProviderConfig
	modelMenuLoaded bool
	// ModelMenuProviderID 是模型面板里选中的供应商筛选（空串 = 全部）。
	// 它只影响展示范围，不改当前模型选择——选择仍由模型行决定。
	ModelMenuProviderID string
	// ModelProviderScroll 是供应商胶囊行的横向滚动偏移（面板重新打开时保留）。
	ModelProviderScroll ui.ScrollState
	// modelTriggerWidth 缓存模型触发器展开前的宽度，用于展开态锁宽（避免开合抖动）。
	modelTriggerWidth float32
	// composerCompact 表示工具栏处于压缩态：卡片过窄时只留图标，
	// 避免触发器被挤成零宽（实测 <520 卡片宽时模型触发器已不可点击）。
	composerCompact bool

	CurrentProviderID      string
	CurrentProviderName    string
	CurrentProviderLogo    string
	CurrentProtocol        string
	CurrentContextWindow   int
	CurrentVision          bool
	CurrentReasoningLevels []string

	// 弹窗状态 (Modal)
	RenameModalOpen   bool
	RenamingTaskID    string
	RenamingTaskTitle string
	// 新建分组弹窗：从任务右键「移动到分组 → 新建分组…」打开。
	// GroupTargetSessionID 是创建成功后要被移进新分组的任务。
	CreateGroupModalOpen bool
	NewGroupName         string
	GroupTargetSessionID string
	// YoloConfirmOpen 是「完全访问」的二次确认弹窗。
	// 切到 yolo 会放开文件、终端与网络三类高风险操作，必须先让用户确认一次。
	YoloConfirmOpen bool
	// yoloConfirmMode 是确认通过后要落到的档位（当前恒为 yolo，
	// 保留字段是为了未来其它高权限档位复用同一弹窗）。
	yoloConfirmMode string
	// yoloConfirmSessionID 是「完全访问」确认弹窗确认后要改的会话 ID（空表示主会话原逻辑）。
	yoloConfirmSessionID string
	// PreviewImage 是正在预览的图片附件；nil 表示没有打开预览弹窗。
	// 存附件而不是 bitmap：弹窗每帧渲染都复用同一份惰性解码结果。
	PreviewImage *Attachment
	// shareImage 是「分享为图片」弹窗状态（见 share_image.go）。
	shareImage shareImageState
	// lastDarkTheme 记录最近一帧窗口实际生效的是不是深色主题。
	// 外观跟随系统时没法从配置读出真值，分享图默认明暗要跟用户此刻看到的界面一致。
	lastDarkTheme bool
	// PreviewZoom 是预览缩放倍率：previewZoomFit（1）表示适应窗口。
	// PreviewPanX/Y 是图片中心相对视口中心的位移（DIP），由拖拽与缩放维护。
	PreviewZoom     float32
	PreviewPanX     float32
	PreviewPanY     float32
	previewDragging bool
	previewDragX    float32
	previewDragY    float32
	// 行内二次确认：归档需要再点一次「确认」，删除走弹窗确认。
	ArchiveConfirmID string
	// sessionUndo 是侧栏置顶/归档操作的内存撤销栈（上限 5 条，重启清空）。
	sessionUndo *session.SessionUndoHistory
	// composerFocusedHandle 绑定主输入框，用于全局 Ctrl/Cmd+Z 焦点豁免（文本输入原生撤销优先）。
	composerFocusedHandle ui.Handle
	DeleteConfirmID       string
	// DeleteMessageConfirmOpen 是「删除这条消息及其后续」的确认弹窗；
	// deleteMessageTarget 是待删除的 UI 消息（按 SourceIndex 截断会话）。
	// deleteMessageWholeSession 表示目标正是会话第一条消息：删除它等于删掉整个
	// 会话，确认框要换成「删除任务」的措辞，避免用户以为只是清空对话。
	DeleteMessageConfirmOpen  bool
	deleteMessageTarget       *ChatMessageItem
	deleteMessageWholeSession bool
	// 长标题悬停跑马灯状态（按会话 ID 记录偏移与上一帧时间）。
	TitleMarquees map[string]*titleMarquee

	// voice 是输入框语音输入的状态（录音/转写/失败原因）与「是否显示麦克风」。
	// Enabled 为 nil 表示还没读过配置：首次渲染前由宿主或设置页保存后刷新。
	voice voiceState

	// 设置弹窗状态 (Settings Modal)
	SettingsOpen          bool
	ActiveSettingsSection SettingsSectionID
	SettingsDraft         SettingsDraft
	// 设置 → 插件页的 Scope：用户或某个项目。只影响本页查看与启停写入目标，
	// 不改变插件市场（安装/卸载始终是本机级）。
	pluginScopeKind        string // "" / "user" / "project"
	pluginScopeProjectID   string
	pluginScopeProjectName string
	pluginScopeProjectPath string
	pluginScopeMenuOpen    bool
	pluginScopeSearch      string
	// SettingsAddProviderOpen 模型分区右栏是否处于「添加供应商」选择态
	SettingsAddProviderOpen bool
	// SettingsProviderRename / SettingsProviderMenuOpen 是供应商页头「⋯」菜单与
	// 名称就地编辑的开关；切换供应商时一起复位（见 settings_model_provider.go）。
	SettingsProviderRename   bool
	SettingsProviderMenuOpen bool
	// SettingsPanelWidth / SettingsPanelHeight 是用户拖拽后的面板尺寸；
	// 0 表示还没拖过，按当次窗口尺寸推导（见 settings_geometry.go）。
	// 只存在内存里，不写 config.json：4K 上拖出的宽度不该带到小窗口。
	SettingsPanelWidth  float32
	SettingsPanelHeight float32
	// settingsPanelDrag 记录拖拽过程中的瞬时状态（越界记账与是否正在拖）。
	settingsPanelDrag settingsPanelDragState

	// ZCode 数据导入（引导页与设置页共用）。
	// 检测结果只在打开引导/导入分区时算一次并缓存，避免每帧扫描记忆目录与 SQLite 库。
	ImportDetect    zcode.Detection
	ImportDetectAt  time.Time
	ImportDetectErr string
	// importDetectFn 允许测试注入固定的检测结果。
	//
	// 生产路径为 nil（走真实探测）。测试必须注入：否则「本机恰好有 ZCode 数据」
	// 的机器上，1 秒 TTL 一过就会重新探测到真实数据，把夹具顶掉——
	// 表现为测试只在干净机器上通过。
	importDetectFn func() zcode.Detection
	// ImportSelection 是导入范围的勾选树：会话按任务逐条、记忆按源项目分桶。
	// 不持久化——它是一次操作的草稿，重开设置页按默认值重新勾选。
	ImportSelection importSelectionState
	// ImportExpandedBuckets 是导入树里已展开的源项目（桶键 → 是否展开）。
	// 纯浏览偏好，不参与导入内容；与 ImportSelection 分开以免勾选被折叠影响。
	ImportExpandedBuckets map[string]bool
	// ImportResult 是最近一次导入的结果摘要，nil 表示还没导入过。
	ImportResult *zcode.ImportResult
	// ImportRunning 表示导入正在后台执行，用于禁用按钮并展示进度文案。
	ImportRunning bool
	// importFallbackPruned 表示已执行过一次「空兜底项目」清理。
	// 只在 UI 线程（View 首帧）读写，不需要额外加锁。
	importFallbackPruned bool
	// OnImportFinished 通知宿主导入完成后刷新侧栏会话列表。
	OnImportFinished func()
	// onboardingDone 是首启引导的完成标记，唯一写入口是 completeOnboarding。
	// 它随 ui-state.json 持久化，重启后不再显示引导页。
	onboardingDone bool
	// onboardingEnabled 由真实应用入口（main.go）显式打开。
	//
	// 为什么不在 NewChatApp 里默认开启：引导页是全屏覆盖层，一旦默认出现，
	// 所有直接构造 ChatApp 的 headless 测试都会被它挡住（点击落不到顶栏按钮）。
	// 引导属于「应用级」行为，由宿主声明，而不是每个测试实例都要处理。
	onboardingEnabled bool

	// Personalization 是「设置 → 个性化」的编辑态（基线/草稿/读取失败/文件路径）。
	// 所有者是 ChatApp 而不是 SettingsDraft：切换分区与关闭设置都不丢未保存草稿。
	Personalization PersonalizationState
	// personalizationReload 在打开设置或点击「个性化」导航时置位，
	// 渲染一帧并重读文件后复位，避免每帧读盘。
	personalizationReload bool
	// OnUserInstructionsChanged 通知宿主保存后热更新 Agent 系统提示词。
	OnUserInstructionsChanged func()
	// Appearance 当前生效的外观偏好（保存设置后更新，View 每帧据此切主题/字号）。
	Appearance config.AppearanceConfig
	// Shortcuts 当前生效的快捷键映射（保存设置后更新，支持热更新）。
	Shortcuts map[string]string
	// Skills 回调与界面状态
	skillsCacheValid     bool
	cachedCustomSkills   []SkillItem
	cachedPluginCommands []slashCandidate
	cachedCustomCommands []slashCandidate
	OnSkillsReload       func()
	// OnSkillOverridesChanged 在设置页切换技能开关并写盘后回调宿主。
	// 带 cfg 是为了让 Runtime 立即采用新覆盖，不必等配置文件监听器刷新指针。
	OnSkillOverridesChanged func(cfg *config.AppConfig)
	OnSkillDelete           func(name, path string) error
	SkillFilterScope        string
	SkillSearchQuery        string
	OnModelConfigUpdated    func(cfg config.ModelConfig)
	// OnExternalConfigApplied 由宿主在「配置文件被外部改写并已热应用」后调用，
	// 把新配置投影到界面（模型胶囊/思考档位/权限档位/外观/快捷键）。
	//
	// 与 OnModelConfigUpdated 方向相反：那个是 UI 改了配置通知宿主，
	// 这个是宿主发现盘上变了通知 UI。两条路径互不调用，避免回环
	// （UI 收到投影后不再触发写盘与 OnModelConfigUpdated）。
	OnExternalConfigApplied func(cfg *config.AppConfig)
	// OnWebSearchConfigUpdated 通知宿主把 WebSearch 来源与凭证热应用到 Runtime。
	// 与模型配置分开：搜索配置变化不应触发模型客户端重建。
	OnWebSearchConfigUpdated func(cfg config.WebSearchConfig)
	// OnWebFetchConfigUpdated 通知宿主把 web_fetch 抓取来源热应用到 Runtime。
	// 与 WebSearch 分开：关闭搜索不应影响网页抓取。
	OnWebFetchConfigUpdated func(cfg config.WebFetchConfig)
	// ModelClientFactory 由宿主注入：UI 需要重建模型客户端做本地热替换，
	// 但子代理的 scoped 流通道要挂在客户端上，而 subagent.Manager 只有 Runtime 有。
	// 不注入时（无头测试）退化为无 scoped 通道的客户端：父轮正文仍走 TurnSink，不受影响。
	ModelClientFactory func(cfg config.ModelConfig) loop.ModelClient
	// SubagentReload 由宿主注入：设置页保存子智能体模型覆盖后，
	// 让 Runtime 的 Manager 重新载入规格，否则覆盖要到下次启动才生效。
	SubagentReload func()
	// SubagentCancel 由宿主注入：活跃胶囊里的停止按钮据此终止运行中的子代理。
	// UI 不持有 subagent.Manager（它只在 Runtime 手里），所以停止动作走回调；
	// 返回错误表示这一下没停到（通常是对手已经跑完），由 UI 提示给用户。
	// 未注入时（无头测试）点击不产生效果，但按钮仍渲染，布局不受影响。
	SubagentCancel func(agentID string) error
	// MemoryEnabled 是记忆总开关的 UI 事实；启动时由宿主从 Runtime 注入，
	// 用户在设置里切换时由 SetMemoryEnabled 先写盘、再更新此字段并回调运行时。
	MemoryEnabled bool
	// OnMemoryEnabledChanged 通知宿主把开关热应用到 Runtime（停止/恢复召回与提炼）。
	OnMemoryEnabledChanged func(enabled bool)
	// OnToolLoadingChanged 通知宿主把「工具加载」策略热应用到 Runtime。
	// 参数是 deferred（按需加载）；只有策略真的变化时才回调，避免每帧写盘。
	OnToolLoadingChanged func(deferred bool)
	// OnReplyLanguageChanged 通知宿主把回复语言热应用到 Runtime；
	// 空串表示清除语言公告。
	OnReplyLanguageChanged func(language string)
	// OnUILanguageChanged 通知宿主切换界面语言（mygo.App.SetLocale）；
	// 空串表示跟随系统。只影响 UI 文案，不影响 Agent 回复语言。
	OnUILanguageChanged func(language string)
	// OnAskAutoContinueChanged 通知宿主切换「提问自动继续」；
	// 关闭时必须立即撤销运行中提问的计时器。
	OnAskAutoContinueChanged func(enabled bool)
	// OnAgentAlwaysBackgroundChanged 通知宿主切换「子智能体总在后台运行」；
	// 只影响下一次 Agent 调用，已派发的子代理按原形态跑完。
	OnAgentAlwaysBackgroundChanged func(enabled bool)
	// Notifier 是桌面通知策略层（internal/notify）。由宿主注入（含平台 Sender），
	// UI 只负责把轮次事件转发进去，并在需要静默/清空时告知它。
	// 为 nil 时通知整体关闭（CLI、Web 与全部无头测试都是这种情况）。
	Notifier *notify.Notifier
	// OnNotificationPreferencesChanged 在设置页保存通知开关后通知宿主写盘热应用；
	// 参数是「总开关 / 提示音 / 审批提醒 / 自动化提醒」的最新值。
	OnNotificationPreferencesChanged func(cfg config.NotificationSettingsView)
	// OnUnreadCountChanged 在上报未读总数变化时回调宿主，用于更新应用角标
	// （Dock badge / 任务栏数字）。与通知开关无关：关掉通知后角标仍要工作。
	OnUnreadCountChanged func(count int)
	// OnPermissionModeChanged 通知宿主把执行档位热应用到 Runtime（权限服务与配置）。
	// 用户切换档位时由 selectPermissionMode 先写盘、再更新 PermissionMode 并回调这里。
	OnPermissionModeChanged func(mode string)
	// OnSessionPermissionModeChanged 通知宿主把执行档位热应用到指定会话（多会话隔离）。
	OnSessionPermissionModeChanged func(sessionID, mode string)
	// OnPlanEnabledChanged 通知宿主把计划模式开关热应用（只影响下次是否进入计划态，
	// 不改变权限档位）。与 OnPermissionModeChanged 分开，禁止互相兼职。
	OnPlanEnabledChanged func(enabled bool)
	// PendingPermissions 是**所有**等待用户审批的请求，键为 requestID。
	// 多会话并行时可能同时有多条：A 会话在等 bash 授权，B 会话在等 write 授权。
	// 单槽会让后到的覆盖先到的，先到的执行协程永远等不到回答。
	PendingPermissions map[string]*PermissionPromptState
	// PendingPermission 是当前展示的那张卡（渲染用），始终指向请求表里的一条。
	// 由 Agent 执行协程的 AskPermission 登记，审批卡按钮经 SubmitPermission 应答。
	PendingPermission *PermissionPromptState
	// PermissionRisk 是宿主注入的 bash AST 风险分类器，只用于审批卡展示风险等级；
	// 决策仍由内核 permission.Service 负责，UI 不能用它改变判定结果。
	PermissionRisk func(tool string, input json.RawMessage) permission.Risk
	// Requests 是内核审批请求表（permission.RequestBroker）：
	// 请求表 / RequestID / permission.asked 事件都在内核，任何前端不实现 Broker。
	// UI 的 PendingPermissions 只是它的展示投影（经 OnAsked / OnSettled 同步）。
	Requests *permission.RequestBroker
	// Service 是内核服务层（agent/service）：轮次编排、准入排队、落盘收尾的唯一入口。
	// submitContent 只组装 Submission；展示定稿经 OnStarted / OnFinished（service_adapters.go）。
	Service *agentservice.Service
	// pendingByRef 按 ClientRef 关联每条提交的展示上下文（附件缩略图/消息项）。
	pendingByRef map[string]*pendingTurnUI
	// pendingSideChatByRef 是辅助对话提交的展示上下文，与主对话分开路由。
	pendingSideChatByRef map[string]*pendingSideChatTurn
	// sideChatKindCache 缓存 sessionID -> 是否辅助对话会话（TaskType 创建后不可变，可永久缓存）。
	sideChatKindCache map[string]bool
	// clientRefSeq 生成 ClientRef 的进程内自增序号。
	clientRefSeq int

	// RemoteCtrl 是手机远控控制器（由宿主入口注入；nil 表示该宿主不支持远控，
	// 例如 CLI 或未接线的桌面）。UI 侧所有远控入口都先判 nil。
	RemoteCtrl *remotehost.Controller
	// RemoteStatus 是远控状态的最近一次快照。
	//
	// 为什么要缓存而不是每次渲染都调 ctrl.Status()：Status 会加锁读 state
	// 与 manager，而渲染在每帧都会跑；缓存 + 显式刷新（remoteRefreshNow）
	// 让渲染路径保持无锁无 IO。
	RemoteStatus remotehost.Status
	// RemotePairing 是缓存的二维码与配对 URL（按 URL 变化才重算，见 remotePairingStale）。
	RemotePairing remotehost.Pairing
	// remotePairingAt 是上一次「完整远控刷新」的时间（面板/设置页刷新节流）。
	remotePairingAt time.Time
	// remotePresenceAt 是上一次「手机在线状态」刷新的时间。
	// 侧栏手机图标始终可见，不能只在面板打开时才更新这个位。
	remotePresenceAt time.Time
	// RemoteDevices 是设备列表的展示快照（含人读的最后活跃文案）。
	RemoteDevices []remoteDeviceView
	// RemotePanelOpen 是轻量远控浮层是否打开（侧栏图标点开）。
	RemotePanelOpen bool
	// RemoteBusy 表示开关动作正在进行（起停服务需要几秒，期间禁用按钮防连点）。
	RemoteBusy bool
	// RemoteError 是最近一次远控操作的错误文案；空串表示无错误。
	RemoteError string
	// RemoteGatewayDraft 是设置页「网关地址」输入框的绑定缓冲。
	//
	// 为什么不放进 SettingsDraft：网关地址存在 remote.json（远控自己的状态），
	// 不属于 config.json 的偏好项，且保存后要立刻重启隧道——它是「立即生效」
	// 而不是「等保存并生效」的表单字段。放在 ChatApp 上也满足 TextInput
	// 必须跨帧稳定持有指针的要求（同类注释见 components/question.go）。
	RemoteGatewayDraft string
	// remoteGatewayDraftFor 记录输入框内容当前对应的「已保存地址」。
	// 用它区分「用户没动过（可以用磁盘值刷新）」与「用户正在编辑（不能覆盖）」。
	remoteGatewayDraftFor string
	// RemoteGatewayBusy 表示正在保存网关地址（会重启隧道，可能几秒）。
	RemoteGatewayBusy bool
	// RemoteGatewayError 是最近一次保存网关地址的错误文案。
	RemoteGatewayError string
	// SubagentOwners 把 agent ID 映射到「它挂在哪条消息的哪张 Agent 工具卡」。
	// 唯一写入路径是 ApplySubagentEvent（subagent_card.go）；它是 UI 派生状态，
	// 与 Runtime 里的子代理实例表分开——切会话时清空，不影响后台实例。
	SubagentOwners map[string]subagentCardOwner
	// subagentDir 是当前会话子智能体目录（running + ended）的缓存，
	// 来源是 Service.ListSubagents（持久化子会话元数据）。
	// 用于冷加载时把终态/摘要回填到 Agent 卡（原版 projectSessionSubagents 口径），
	// 以及活跃胶囊列出已结束但仍可查看的子智能体。只在切会话/轮次收尾时刷新，
	// 不在渲染每帧查库。
	subagentDir     []agentservice.SubagentSummary
	subagentDirSess string
	// OnWorkspaceChanged 会话/项目切换时回调宿主，把工具根、系统提示词与记忆库
	// 绑到新工作区；返回切换后的记忆库，供 UI 侧引用（导入/设置页展示）。
	//
	// projectRoot 是项目主目录：worktree 任务下 executionDir 是 worktree cwd，
	// projectRoot 仍是源仓库。两者相同时（普通任务）传同一个值。
	OnWorkspaceChanged func(executionDir, projectRoot string) *store.MemoryStore
	// OnPluginsChanged 插件安装/启停/卸载后回调，宿主用它重建运行时投影
	// （skills 注册表 + MCP 工具）。纯 UI 层不直接持有 Agent 运行时。
	OnPluginsChanged func()
	// MCPStatusProvider 读取运行时 MCP 连接状态快照（真实连接结果，不是配置里的 Disabled）。
	// 未接线时（无头测试/CLI）返回 nil，设置页只显示配置与「未连接」。
	MCPStatusProvider func() []MCPStatusItem
	// OnMCPReconnect 让宿主重连单个 MCP server；实现方必须异步执行，不能阻塞 UI 线程。
	OnMCPReconnect func(name string)
	// PluginDiagnostics 读取运行时插件投影的诊断快照；由宿主注入，未接线时为空。
	// 返回值必须已复制，UI 渲染期间不能与后台重投影共享底层切片。
	PluginDiagnostics func() []plugin.DiagnosticItem

	// 插件市场状态 (Plugin Marketplace)
	PluginStore      *plugin.Store
	PluginStoreState PluginStoreState

	// Knowledge 是知识库服务（用户主动导入、可检索的资料库）。
	// 与 MemStore 的自动记忆相互独立；nil 表示宿主未启用知识库。
	Knowledge     *knowledge.Service
	KnowledgePage knowledgePageState
	// OnPickKnowledgeFiles 由桌面入口注入：多选知识库文件；取消返回空。
	OnPickKnowledgeFiles func() ([]string, error)
	// OnKnowledgeEmbeddingChanged 由宿主注入：嵌入模型配置保存后重建 Runtime 的嵌入器。
	// 未注入时页面直接设置到 Knowledge 服务（无头测试）。
	OnKnowledgeEmbeddingChanged func()
	// OnKnowledgeScopeChanged 由宿主注入：会话启用项变化后刷新 Runtime 作用域。
	OnKnowledgeScopeChanged func()

	// HooksRunner 全局生命周期与工具执行钩子执行器
	HooksRunner *hooks.Runner
	// OnHooksChanged 用户级 hooks 保存后回调宿主，让它按各项目重建执行器
	// （插件 hooks 带项目级启停，运行时持有的是按工作区的多份）。
	OnHooksChanged func()

	// activeAssist 是「每个会话当前正在接收流式增量的那条 assistant 消息」。
	//
	// 改造前是单个 activeAssistMsg。多会话并行后必须按会话分开，否则 A 会话的
	// 正文会被追加到 B 会话正在看的那条消息上——这是并行最容易出的串台缺陷。
	// 键是 sessionID；值在该轮结束（或用户切走且不再回来）时清除。
	//
	// activeAssistMsg 保留为「当前显示会话」的快捷访问，仅供渲染与既有测试；
	// 写入路径一律按 sessionID 走 activeAssistFor。
	activeAssist    map[string]*ChatMessageItem
	activeAssistMsg *ChatMessageItem
	nextMsgID       int
}

// runnerFor 取本次轮次要用的 TurnRunner。
//
// 优先按工作区取独立实例（多会话并行的前提），拿不到时回退到注入的默认
// runner——无头测试与 CLI 路径没有工厂，行为与改造前一致。
func (app *ChatApp) runnerFor(sessionID, workspacePath string) agentsession.TurnRunner {
	if app.RunnerFactory != nil {
		if runner := app.RunnerFactory(sessionID, workspacePath); runner != nil {
			return runner
		}
	}
	return app.Runner
}

// sessionWorkspacePath 取会话实际使用的工作区。
//
// 用会话自己的 WorkspacePath 而不是当前显示的工作区：用户切走会话后，
// 本轮仍属于原会话的工作区，按新会话取 runner 会把文件写到别处。
// 会话没有记录工作区时回退到空串（由 Runtime 用默认工作区）。
func sessionWorkspacePath(sess *session.Session) string {
	if sess == nil {
		return ""
	}
	return sess.WorkspacePath
}

// activeAssistFor 取指定会话正在接收增量的消息。
// 调用方需持有 app.mu。sessionID 为空时退化为「当前显示会话」的消息，
// 保证草稿态与旧调用路径仍然可用。
func (app *ChatApp) activeAssistFor(sessionID string) *ChatMessageItem {
	if sessionID == "" {
		return app.activeAssistMsg
	}
	return app.activeAssist[sessionID]
}

// withActiveAssistFor 在事件发出时解析目标消息，再切回 UI 线程写入。
//
// 为什么在发出时解析：OnFinished 的收尾闭包是异步投递的（win.Update 只入队
// 不等待），而 service 在 OnFinished 返回后立刻同步起跑队首。闭包执行时
// activeAssist 可能已经指向下一轮；旧轮的增量必须写回旧消息，不能落进
// 新一轮（否则新一轮开头会带上上一轮的尾巴）。投递是 FIFO 的，旧轮增量
// 一定先于收尾闭包执行，不会写进已定稿的消息。
func (app *ChatApp) withActiveAssistFor(sessionID string, fn func(*ChatMessageItem)) {
	app.mu.Lock()
	msg := app.activeAssistFor(sessionID)
	app.mu.Unlock()
	if msg == nil {
		return
	}
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()
		fn(msg)
	})
}

// setActiveAssistLocked 登记某会话的活跃 assistant 消息。
// 调用方需持有 app.mu。
func (app *ChatApp) setActiveAssistLocked(sessionID string, msg *ChatMessageItem) {
	if app.activeAssist == nil {
		app.activeAssist = make(map[string]*ChatMessageItem)
	}
	if sessionID != "" {
		if msg == nil {
			delete(app.activeAssist, sessionID)
		} else {
			app.activeAssist[sessionID] = msg
		}
	}
	// 当前显示会话的快捷字段同步更新，渲染与既有断言继续可用。
	if sessionID == "" || (app.CurrentSession != nil && app.CurrentSession.ID == sessionID) {
		app.activeAssistMsg = msg
	}
}

// syncActiveAssistForCurrentLocked 在切换会话后，把快捷字段指向新会话的活跃消息。
// 调用方需持有 app.mu。
func (app *ChatApp) syncActiveAssistForCurrentLocked() {
	if app.CurrentSession == nil {
		app.activeAssistMsg = nil
		return
	}
	app.activeAssistMsg = app.activeAssist[app.CurrentSession.ID]
}

// currentPlanCtrlLocked 获取当前会话专属的 plan.Controller。
// 调用方需持有 app.mu，或处于主渲染单协程内。
func (app *ChatApp) currentPlanCtrlLocked() *plan.Controller {
	if app.PlanReg != nil {
		sid := ""
		if app.CurrentSession != nil {
			sid = app.CurrentSession.ID
		}
		return app.PlanReg.For(sid)
	}
	return app.PlanCtrl
}

// NewChatApp 创建 ChatApp
func NewChatApp(runner agentsession.TurnRunner, sessStore session.Store, memStore *store.MemoryStore, dispatcher UpdateDispatcher) *ChatApp {
	asyncDispatcher := dispatcher != nil
	if dispatcher == nil {
		dispatcher = func(fn func()) { fn() }
	}
	app := &ChatApp{
		Runner:                   runner,
		SessionStore:             sessStore,
		ProjectStore:             project.NewStore(),
		MemoryStore:              memStore,
		Dispatcher:               dispatcher,
		asyncDispatcher:          asyncDispatcher,
		StatusMessage:            "Ready",
		SelectedAnswers:          make(map[string]string),
		PlanExpanded:             true,
		InputDrafts:              make(map[string]string),
		AttachmentDrafts:         make(map[string][]*Attachment),
		QueuedPrompts:            make(map[string][]QueuedPrompt),
		pendingCompactionNotices: make(map[string][]string),
		compactingNotices:        make(map[string]*ChatMessageItem),
		// 运行态由 seat 持有；不初始化会让所有「是否在跑」判断恒为 false
		// （表现为停止按钮不出、编辑不禁用、侧栏 spinner 不显示）。
		Seats:                agentsession.NewRegistry(0),
		SidebarOpen:          true,
		BuddySectionExpanded: true,
		SidebarWidth:         SidebarDefaultWidth,
		SidePaneOpen:         false,
		SidePaneWidth:        SidePaneDefaultWidth,
		sidePaneOwners:       make(map[string]sidePaneOwnerState),
		sidePaneOwnerKey:     draftKeyNewTask,
		sidePaneScrolls:      make(map[string]*ui.ScrollState),
		conversationScroll:   make(map[string]conversationScrollPos),
		TerminalDrawerHeight: defaultTerminalDrawerHeight,
		ProjectsExpanded:     false,
		TasksExpanded:        true,
		ExpandedProjects:     make(map[string]bool),
		Projects:             LoadProjects(),
		// 默认进入常规设置（对齐快捷键 mod+, 与状态栏齿轮入口）
		ActiveSettingsSection: SettingsSectionGeneral,
	}
	if hooksCfg, err := hooks.LoadHooks(); err == nil && hooksCfg != nil {
		app.HooksRunner = hooks.NewRunner(hooksCfg)
	}

	// 启动时把已保存的权限档位、记忆开关与供应商/模型选择投影到界面。
	// 三者唯一事实都在 config.json，界面字段只是投影，不另设默认值。
	app.syncPermissionModeFromConfig()
	app.SyncSelectionToComposer()

	// 内核审批请求表（kernel-ui-decoupling-spec.md §10.2）：
	// UI 只登记/回收展示态，回答通道与事件发射都在 RequestBroker 里。
	// 风险分级每次问时读 app.PermissionRisk（宿主稍后注入，构造期不可捕获）。
	app.Requests = permission.NewRequestBroker()
	app.Requests.SetOnAsked(app.applyPermissionAsked)
	app.Requests.SetOnSettled(app.settlePermissionDisplay)
	app.Requests.SetRiskClassifier(func(tool string, input json.RawMessage) permission.Risk {
		if app.PermissionRisk != nil {
			return app.PermissionRisk(tool, input)
		}
		return permission.RiskDangerous
	})

	// 内核服务层（§10.3 K2.5）：轮次编排唯一入口。
	// RunnerFactory / ModelClientFactory 由宿主稍后注入，闭包在执行期读取。
	app.pendingByRef = make(map[string]*pendingTurnUI)
	app.pendingSideChatByRef = make(map[string]*pendingSideChatTurn)
	app.Service = agentservice.New(agentservice.Deps{
		Seats: app.Seats,
		Runners: func(sessionID, workspacePath string) agentsession.TurnRunner {
			return app.runnerFor(sessionID, workspacePath)
		},
		Store:  sessStore,
		Broker: app.Requests,
		Plans:  app.planControllerFor,
		// 手机/Web 经内嵌 webapi 提交的轮次：按会话计划开关在起跑时切
		// PlanCtrl 运行态；桌面本机提交（Origin=desktop）不走这条路径。
		PlanEnabledFor: func(sess *session.Session) bool {
			if sess.PlanEnabled != nil {
				return *sess.PlanEnabled
			}
			if cfg, err := config.LoadConfig(); err == nil && cfg != nil {
				return cfg.Permission.PlanModeEnabled()
			}
			return config.DefaultPlanEnabled
		},
		OnStarted:  app.onSubmissionStarted,
		OnFinished: app.onSubmissionFinished,
		OnEvent:    app.applyTurnEvent,
		// 子会话（子智能体）事件：实时画进已打开的子代理侧栏 tab。
		OnChildSessionEvent: app.applyChildSessionTurnEvent,
		PrepareRunner:       app.prepareRunner,
	})

	// 写前镜像：桌面端启用轮次撤销。只配置在 UI 持有的 seat 注册表上，
	// CLI / Web 端没有撤销入口，不产生额外读写。
	app.Seats.SetPreImageSink(filecheckpoint.Default())

	// 语音输入是否可用决定输入框是否显示麦克风按钮。这里读一次配置，
	// 之后的变更由设置页保存与外部热更新刷新（不在渲染循环里读盘）。
	app.refreshVoiceEnabled()

	// 侧栏视图默认「按项目」：零值空串会让筛选菜单里没有任何一项打勾。
	// 随后 loadSidebarState 覆盖为用户上次的选择。
	app.SidebarFilter.View = SidebarViewProjects

	// 恢复上次退出时的侧栏折叠状态（项目分区 / 任务分区 / 各项目展开态）。
	if st := loadSidebarState(); st != nil {
		app.ProjectsExpanded = st.ProjectsExpanded
		app.TasksExpanded = st.TasksExpanded
		app.ShowMoreTasks = st.ShowMoreTasks
		app.onboardingDone = st.OnboardingDone
		// 视图偏好缺失或损坏时回落到「按项目」（见 NormalizeSidebarView）。
		app.SidebarFilter.View = NormalizeSidebarView(st.SidebarView)
		if st.ExpandedProjects != nil {
			app.ExpandedProjects = st.ExpandedProjects
		}
		if st.Drafts != nil {
			app.InputDrafts = st.Drafts
		}
	}
	// 辅助对话页签跨启动恢复：与侧栏偏好分开读，侧栏偏好缺省不影响页签。
	app.persistedSideChats = loadPersistedSideChatTabs()

	// 会话正文的 Markdown 主题不再预置成固定的深色调色板：
	// 留空时 MyGo 的 markdown 用 DefaultTheme(c.Theme())，跟随当前明暗主题；
	// 外观设置里的字号/代码主题由 markdown_render.go 的 markdownOptions 负责。
	app.MdOptions.Reveal = &markdown.Reveal{Unit: markdown.ByWord}

	// 启动时默认进入空页面（新任务草稿态），不自动恢复上次打开的历史会话；
	// 用户可随时从左侧侧边栏点击历史任务进行查看与继续。
	app.Draft = true
	app.DraftWorkspacePath = config.DefaultWorkspaceDir()
	app.CurrentSession = nil
	app.Messages = nil
	if app.InputDrafts != nil {
		app.Input = app.InputDrafts[draftKeyNewTask]
	}

	// 发送偏好投影：Enter 的语义由它决定，必须在第一次收键盘前就有值。
	app.applyComposerPreferences()

	return app
}

// IsStreamingSnapshot 带锁读取「当前会话是否正在执行一轮」。
//
// 写者是执行协程的 defer（经 Dispatcher 切回 UI 线程），而轮询方可能在别的
// goroutine 上（测试等待、诊断输出），裸读字段就是 known-issues-2026-11-19.md §1
// 记录的数据竞态。UI 内部在 UI 线程上可以直读字段，跨 goroutine 一律走这里。
func (app *ChatApp) IsStreamingSnapshot() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.isStreamingLocked()
}

// anonymousTurnKey 是「没有会话身份」的轮次占用的槽位键。
// 只出现于无头测试（ChatApp 没有 CurrentSession 时直接跑一轮）。
const anonymousTurnKey = "__anonymous__"

// isStreamingLocked 判断当前显示的会话是否正在执行轮次。
// 调用方需持有 app.mu。
//
// 刻意不用 IsStreaming 字段：那个值是派生快照，只在帧首刷新，
// 而这里被 Dispatcher 回调与多 goroutine 读取，必须每次按事实重算。
func (app *ChatApp) isStreamingLocked() bool {
	if app.CurrentSession == nil {
		// 草稿态还没有会话 ID：ensureSessionForSubmitContent 会在发起前落盘，
		// 因此这里恒为「没有在当前会话上跑」。
		return false
	}
	return app.isSessionRunningLocked(app.CurrentSession.ID)
}

// isSessionRunningLocked 判断任意会话是否正在执行轮次（侧栏据此显示运行中）。
// 调用方需持有 app.mu。
func (app *ChatApp) isSessionRunningLocked(sessionID string) bool {
	if app.Seats == nil {
		return false
	}
	key := sessionID
	if key == "" {
		key = anonymousTurnKey
	}
	seat := app.Seats.Get(key)
	return seat != nil && seat.State() == agentsession.SeatRunning
}

// isEngineBusyLocked 判断执行引擎是否被占用（**任意**会话正在跑）。
//
// 多会话并行落地后引擎上限不再固定为 1；这个判定保留给「必须独占」的场景
// （例如切换工作区、重投影插件）。准入已改为按会话判定（isSessionRunningLocked）。
//
// 与 isStreamingLocked 是两个不同的问题，不能合并：
//   - isStreamingLocked：当前显示的会话有没有在跑 → 决定「界面是否该显示运行态」
//     （编辑/重试/分支是否可用、输入框显示发送还是停止）。
//   - isEngineBusyLocked：内核还能不能再接一轮 → 决定「准入」（排队还是开跑）。
//
// 现阶段 ChatApp 只持有一个 TurnLoop，turnMu 串行化轮次，所以引擎上限是 1。
// 若把准入也按「当前会话是否在跑」判断，用户在 A 正在跑时切到 B 发消息，
// 会误判为空闲而直接起跑，然后卡在 turnMu 上——界面停在 Thinking...
// 直到 A 结束，且没有任何提示。P1 的 SessionSeat 落地后这里会变成
// 「该会话的 seat 是否空闲」，准入与展示才会真正统一。
// 调用方需持有 app.mu。
func (app *ChatApp) isEngineBusyLocked() bool {
	return app.runningCountLocked() > 0
}

// runningCountLocked 返回正在跑的会话数（诊断/测试用）。
func (app *ChatApp) runningCountLocked() int {
	if app.Seats == nil {
		return 0
	}
	return app.Seats.RunningCount()
}

// cancelForCurrentLocked 返回当前显示会话的轮次取消函数；没有在跑时返回 nil。
// 调用方需持有 app.mu。
func (app *ChatApp) cancelForCurrentLocked() context.CancelCauseFunc {
	if app.CurrentSession == nil {
		return app.cancelForSessionLocked(anonymousTurnKey)
	}
	return app.cancelForSessionLocked(app.CurrentSession.ID)
}

// syncStreamingFlagsLocked 从 runningSessions 重算 IsStreaming 派生快照。
// 每个可能改变 RunningSessionID 或 CurrentSession 的地方都要调用它。
// 调用方需持有 app.mu。
func (app *ChatApp) syncStreamingFlagsLocked() {
	app.IsStreaming = app.isStreamingLocked()
}

// setRunningTurnLocked 声明「会话 sessionID 开始执行一轮」。
// 调用方需持有 app.mu。
func (app *ChatApp) setRunningTurnLocked(sessionID string, cancel context.CancelCauseFunc) {
	key := sessionID
	if key == "" {
		// 无会话身份的轮次（无头测试）单独占一个槽，避免与真实会话互相覆盖。
		key = anonymousTurnKey
	}
	if app.Seats != nil {
		seat, err := app.Seats.Seat(key)
		if err == nil {
			// 已在 running（例如恢复状态）时 Submit 会走排队分支，
			// 因此先看状态再决定是否需要 Submit。
			if seat.State() != agentsession.SeatRunning {
				if _, serr := seat.Submit(agentsession.Submission{
					SessionID: key,
					Delivery:  agentsession.DeliveryQueue,
				}); serr != nil {
					// Submit 失败（seat 已回收、参数非法）时不能让运行态丢失：
					// 界面会显示「在跑」但实际上停不了，因为 cancel 没登记。
					// 这种情况只应出现在 shutdown 竞态里，明确记录后再继续——
					// 轮次仍会执行，cancel 由下面的 SetCancel 兜底（若状态允许）。
					app.StatusMessage = locales.ChatSessionStateAbnormal()
				}
			}
			seat.SetCancel(cancel)
		} else {
			// Registry 不可用（已 CloseAll）：运行态退化到内存标记，
			// 至少 StopCurrentTurn 还能通过 fallback 取消本轮。
			app.StatusMessage = locales.ChatSessionRegistryUnavailable()
		}
	}
	app.RunningSessionID = sessionID
	app.syncStreamingFlagsLocked()
	// 侧栏按「是否在跑」排序（运行中置顶），运行态一变就要让派生模型重算。
	app.bumpSidebarRunningRev()
}

// clearRunningTurnLocked 声明「会话 sessionID 的这一轮结束」。
//
// 只有当前归属者才能清除：并发场景下新一轮可能已经在别的会话上开始，
// 旧轮次的 defer 迟到一步不能把新轮次的状态抹掉。
// 调用方需持有 app.mu。
func (app *ChatApp) clearRunningTurnLocked(sessionID string) {
	key := sessionID
	if key == "" {
		key = anonymousTurnKey
	}
	if app.Seats != nil {
		if seat := app.Seats.Get(key); seat != nil {
			// FinishTurn 拒绝迟到的收尾（turnID 不匹配时返回 false），
			// 所以这里不需要额外判断「是不是当前归属者」。
			seat.FinishTurn(seat.TurnID())
		}
	}
	if app.RunningSessionID == sessionID {
		app.RunningSessionID = ""
	}
	app.syncStreamingFlagsLocked()
	// 收尾同样改变「谁在跑」，派生模型的运行中置顶顺序要跟着重排。
	app.bumpSidebarRunningRev()
}

// sessionMetaCacheTTL 是会话元数据缓存的复用窗口。
//
// 侧栏的置顶/未读/消息数需要及时反映，但没必要每帧查库；500ms 足够
// 让「刚跑完一轮」「刚改名」在一个交互帧内出现，又把查询次数从
// 60 次/秒压到 2 次/秒。显式写操作仍会立即失效缓存。
const sessionMetaCacheTTL = 500 * time.Millisecond

// sessionMetasCached 返回侧栏与搜索使用的会话元数据。
//
// 调用方（View）不得直接查库：SQLite 的 ListSessions 每次都会执行全表
// SELECT。查询失败时保留上一份快照，侧栏短暂显示旧数据好过整列消失。
// filterEditorSessions 按设置过滤编辑器（ACP）创建的会话。
//
// 默认隐藏：桌面侧栏是「我的任务」，编辑器线程属于编辑器自己的历史。
// 打开「在任务列表显示编辑器会话」后可以跨端继续同一个对话。
func (app *ChatApp) filterEditorSessions(list []session.SessionMeta) []session.SessionMeta {
	if app.ShowEditorSessions {
		return list
	}
	out := make([]session.SessionMeta, 0, len(list))
	for _, m := range list {
		if m.Origin == session.OriginACP {
			continue
		}
		out = append(out, m)
	}
	return out
}

func (app *ChatApp) sessionMetasCached() []session.SessionMeta {
	app.sessionMetaMu.Lock()
	if !app.sessionMetaAt.IsZero() && time.Since(app.sessionMetaAt) < sessionMetaCacheTTL {
		list := app.sessionMetaCache
		app.sessionMetaMu.Unlock()
		return list
	}
	stale := app.sessionMetaCache
	app.sessionMetaMu.Unlock()

	if app.SessionStore == nil {
		return stale
	}
	list, err := app.SessionStore.ListSessions()
	if err != nil {
		// 查询失败也进入 TTL 冷却：数据库短暂不可用时不能变成每帧重试。
		app.sessionMetaMu.Lock()
		app.sessionMetaAt = time.Now()
		app.sessionMetaMu.Unlock()
		return stale
	}
	app.sessionMetaMu.Lock()
	app.sessionMetaCache = list
	app.sessionMetaAt = time.Now()
	app.sessionMetaMu.Unlock()
	return list
}

// invalidateSessionMetaCache 让下一次读取重新查库。
//
// 使用独立 mutex，允许在已持有 app.mu 的会话写路径里调用，不会重入死锁。
func (app *ChatApp) invalidateSessionMetaCache() {
	app.sessionMetaMu.Lock()
	app.sessionMetaAt = time.Time{}
	app.sessionMetaMu.Unlock()
}

// View 顶层界面构建函数。
// 外层按原版 docs/ui-reference/01-app-shell.md 复刻：自绘标题栏 → 横向分栏
// （264px 侧栏 | 会话列）。窗口顶部没有工作区 tab 条；Chat/Files/Automations
// 的切换移到会话区 48px Header 右侧（原版 Side Pane 之外的唯一 tab 语义在 Header 动作区）。
func (app *ChatApp) View(c *ui.Context) {
	// 视图重建计数：与绘制分开统计，重绘循环在 builds 上是 0 增长。
	diag.Build()
	app.applyTheme(c)
	// 记录本帧真实生效的明暗：外观跟随系统时配置读不出真值，
	// 分享图的默认配色要跟用户此刻看到的一致（见 share_image.go）。
	app.lastDarkTheme = c.Theme().Dark
	// 消息被删除/重试/编辑截断后，收起挂在已不存在消息上的内联交互视图。
	app.pruneExpandedVisualize()
	// 首帧一次性清理旧版本遗留的空「已导入的 ZCode 会话」兜底项目。
	// 放在帧首而不是加载项目时：这里会话存储已就绪，能判断项目下是否真有会话。
	app.pruneEmptyImportFallbackProject()
	// 帧首记录导航位置：所有能改变「会话/草稿/视图 tab」的入口都会被集中捕获。
	app.syncNavigationHistory()
	// 底部终端跟随工作区隔离：切项目后只展示当前工作区的终端标签与抽屉开关，
	// 后台工作区的 PTY 继续保活（对齐原版）。
	app.syncTerminalWorkspace()
	// 侧栏归属跟随主视图：知识库里打开的 Chunks/预览页签不能带进对话或草稿，
	// 切回知识库时再按快照恢复。
	app.mu.Lock()
	app.syncSidePaneOwnerForViewLocked()
	app.mu.Unlock()

	// 输入区工具条热键：Ctrl+M 开模型面板、Ctrl+T 循环思考档位、Ctrl+Shift+M 循环权限档位。
	// 放在 View 帧首而不是输入框内：三个都是工具栏级动作，焦点在别处时也应生效。
	// 有弹窗（如完全访问确认）时让位，避免快捷键盖住确认流程。
	app.handleComposerShortcuts(c)
	// 全局应用级快捷键：Mod+N 新建任务、Mod+B 切换侧栏、Mod+J 切换终端、Mod+Alt+B 切换面板、Mod+, 打开设置、Esc 关闭等。
	app.handleGlobalShortcuts(c)

	// 手机远控状态刷新（节流到 1s，且只在面板/设置页可见时轮询）。
	// 放在帧首而不是各渲染点：状态是「同一份事实、多个展示面」，
	// 分散刷新会让两处看到的 Enabled 短暂不一致。
	app.TickRemoteControl()

	// 桌面「真实查看」信号：人真的在电脑前且正在看某会话时，向手机广播
	// session.viewed，让手机撤掉该会话的完成/等待提醒（PC 已看过就别再推）。
	// 放在帧首：每帧都判一次，广播节流在 service 层（5s）。
	app.markViewedIfPresent()

	// 行身份是消息 ID。不要把这里写成 app.Messages[i].ID：错误卡上的「重试」与
	// 气泡里的「保存并重新生成」都在 View 内直接截断 Messages（即时模式），而本帧
	// List 已按截断前的长度建好，mygo 之后仍会用旧下标回调 Key（focusedRow），
	// 越界读会让整个进程 panic。行数变短时返回占位身份，下一帧按新长度重建。
	//
	// 身份必须带上会话 ID：各会话的消息 ID 都从 1 开始，只按消息 ID 会让
	// mygo 把换会话后的另一批消息当成同一批行，沿用上一个会话的滚动/焦点状态。
	rowSessionID := ""
	if app.CurrentSession != nil {
		rowSessionID = app.CurrentSession.ID
	}
	app.ListState.Key = func(i int) any {
		if i < 0 || i >= len(app.Messages) {
			return staleRowKey(i)
		}
		return messageRowKey{sessionID: rowSessionID, msgID: app.Messages[i].ID}
	}
	// 帧首从 RunningSessionID 重算派生快照：IsStreaming 的写入方是执行协程的
	// defer（经 Dispatcher 切回 UI 线程），而 View 可能与它不在同一 goroutine
	// （known-issues-2026-11-19.md §1）。这里统一在同一把锁内重算，顺带
	// 保证「切走会话后新会话不被误判为流式中」。
	app.mu.Lock()
	app.syncStreamingFlagsLocked()
	// 审批卡展示槽也按当前会话重算：会话删除、切走等路径可能刚刚
	// 改变了 CurrentSession，而侧栏搜索等非渲染读者依赖这个镜像。
	app.refreshPendingPermissionLocked()
	isStreaming := app.IsStreaming
	app.mu.Unlock()

	// 侧栏「等待确认」胶囊：帧首集中算一次，行渲染只查集合。
	app.awaitingSessions = app.refreshAwaitingInteractions()

	// 智能吸底：流式中如果用户没有向上翻动（仍处于底部），跟随最新输出吸底；
	// 如果用户主动向上翻动查看历史（!AtEnd()），立即停止强制吸底并呈现「回到底部」悬浮按钮，
	// 避免每一帧吐字把用户的视线强行拽回底部。点击「回到底部」或发送新消息时重新吸底。
	if app.scrollRestorePending {
		// 刚切回一个停在中间的会话：这一帧要让 List 消费恢复的 ScrollTo，
		// 不能被「上一帧在底部」的吸底判断拽回末尾。
		app.scrollRestorePending = false
		app.ListState.FollowEnd = false
	} else if isStreaming {
		if app.ListState.AtEnd() {
			app.ListState.FollowEnd = true
		} else {
			app.ListState.FollowEnd = false
		}
	} else if app.ListState.AtEnd() {
		app.ListState.FollowEnd = true
	}
	app.ListState.FollowAnimation = &ui.Smooth

	var sessions []session.SessionMeta
	if app.SessionStore != nil {
		// 伙伴主会话由「伙伴」区承载，不在普通任务列表里重复出现。
		// 缓存的是过滤前的原始列表，伙伴过滤仍每帧做，伙伴变化立即生效。
		sessions = app.filterBuddyCanonical(app.sessionMetasCached())
		// 编辑器（ACP）创建的线程默认不进任务列表：编辑器每开一个线程就
		// 建一条会话，混进来会变成噪音。设置里可以打开。
		sessions = app.filterEditorSessions(sessions)
	}

	currID := ""
	sessTitle := "New Task"
	if app.CurrentSession != nil {
		currID = app.CurrentSession.ID
		if app.CurrentSession.Title != "" {
			// 顶栏标题与侧栏同源：剥掉落盘时拼的「<项目名> · 」前缀，
			// 否则同一会话在侧栏和顶栏会显示成两个不同的名字。
			sessTitle = app.displaySessionTitle(sessionMetaOf(app.CurrentSession))
		}
	} else if app.Draft {
		// 草稿态尚未落盘：标题显示「所在项目 · 新任务」，但会话 ID 保持为空。
		sessTitle = locales.ChatNewTaskTitle()
		if app.DraftProjectName != "" {
			sessTitle = locales.ChatDraftTitleWithProject(app.DraftProjectName)
		}
	}

	tk := Tokens(c)
	// 无边框窗口以自绘圆角外壳作为唯一可见边界。原生根节点保持透明，
	// 否则圆角外仍会铺满主题底色，透明窗口与 vibrancy 都会被它挡住。
	c.Root().Background(ui.Transparent)
	radius := app.windowShellRadius()
	root := ui.Column(c).Fill().Radius(radius).Clip().
		// 观察子树里的真实输入（键/文本/指针按下），用于判断「人是否在电脑前」。
		// 不消费事件（ObserveInput 是捕获阶段旁听），不影响任何控件行为。
		ObserveInput(func(ev ui.InputEvent) { app.noteUserInput(ev.Time) })
	if !c.Vibrancy() {
		root.Background(tk.BgLayout)
	}
	root.Children(func() {
		// 单行通栏顶栏：融合品牌区、会话标题、面板开关与自绘窗口控制，
		// 无边框窗口下不再有独立的系统标题栏（对齐原版 ZCode 观感）。
		app.topBar(c, sessTitle, currID)

		ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			app.sidebar(c, sessions, currID)

			// 会话列最小宽度：三栏并排时保留 360px 下限；窗口本身已经窄到
			// 放不下「侧栏 + 360px」时，继续保留下限只会把会话列挤出窗口右侧
			// （表现为输入框右半边被裁掉）。此时按真实可用宽度渲染。
			minColWidth := ConversationMinWidth
			if w, _ := c.Size(); w < conversationUltraNarrowBreakpt {
				minColWidth = 0
			}

			// 会话列：内容区 + 底部终端抽屉（抽屉可往上拖拽改高）。
			ui.Column(c).Grow(1).Basis(0).MinWidth(minColWidth).FillHeight().
				Background(tk.BgContainer).Children(func() {
				content := func() {
					if app.ActiveTab == 2 {
						// Tab 2: 插件市场主视图（自包含 48px 面包屑与 896px 限宽）
						app.renderPluginStoreMainView(c)
						return
					}
					if app.ActiveTab == 3 {
						// Tab 3: 知识库主视图（列表 / 条目 / 召回测试）
						app.renderKnowledgeMainView(c)
						return
					}

					switch app.ActiveTab {
					case 1:
						// Tab 1: 自动化主视图（列表 / 编辑 / 运行历史三态）。
						app.renderAutomationMainView(c)

					default:
						// Tab 0: 核心交互工作流 (Chat, Plan Card, Question Card, Message Stream, Input Box)
						app.renderChatWorkflow(c)
					}
				}

				app.syncTerminalWorkspace()
				app.mu.Lock()
				drawerOpen := app.TerminalDrawerOpen
				app.mu.Unlock()
				if !drawerOpen {
					content()
					return
				}

				h := app.terminalDrawerHeight(c)
				if app.terminalDraftLayout() {
					// 草稿态：欢迎区 + 居中的输入卡照常铺满整个会话列，抽屉以覆盖层
					// 贴底出现（不参与布局），上拉时输入框不动；高度由 cap 封顶到
					// 输入卡下沿（见 terminalDrawerCap）。
					content()
					app.terminalDrawerOverlay(c, h)
				} else {
					// 会话态：抽屉占位，往上拖会把消息区和输入框一起顶上去。
					ui.Column(c).Grow(1).Basis(0).MinHeight(0).Clip().Children(content)
					app.terminalDock(c, h)
				}
			})

			// 三栏中的第三栏：右侧面板 (Side Pane)，承载 Diff 审查、代码预览、终端输出与计划详情
			app.sidePane(c)
		})

		// 挂载重命名、移动分组、自动化新建、项目创建/信任与设置模态弹窗
		app.renderRenameModal(c)
		app.renderCreateGroupModal(c)
		app.renderYoloConfirmModal(c)
		// 工具执行前的审批卡必须最后挂：它阻塞整个轮次，优先级高于其它弹窗。
		app.renderPermissionModal(c)
		app.renderImagePreviewModal(c)
		// 「分享为图片」弹窗：与图片预览同层级，都是消息派生的临时浮层。
		app.renderShareImageModal(c)
		app.renderCreateProjectModal(c)
		app.renderCreateBuddyModal(c)
		app.renderBuddyAvatarCropModal(c)
		app.renderBuddySettingsModal(c)
		app.renderDeleteBuddyConfirm(c)
		// Git 图谱弹窗：从分支菜单或详情浮层的 Git 工具区打开。
		app.renderGitGraphDialog(c)
		// 分支切换受阻的两步引导：切分支被本地改动挡住时弹出，
		// 提交成功后自动继续切换（对齐原版 GitBranchSwitcher）。
		app.renderBranchAssistDialogs(c)
		app.renderEditProjectModal(c)
		app.renderTrustFolderModal(c)
		app.renderDeleteSessionModal(c)
		// 消息删除确认：删除该条及其后续全部对话，先二次确认再截断。
		app.renderDeleteMessageConfirm(c)
		// 撤销本轮文件修改：破坏性覆盖磁盘内容，必须先确认。
		app.renderUndoTurnConfirm(c)
		// Worktrees 管理弹窗：从项目右键菜单打开，与其它模态同一层级。
		app.renderWorktreeManager(c, themeutil.Of(c))
		// 「关闭主窗口时」首次询问：位置在设置弹窗之前，避免被设置页盖住。
		app.renderCloseBehaviorConfirm(c)
		// 手机远控浮层：同样在设置弹窗之前，避免两层模态互相遮挡。
		app.renderRemotePanel(c)
		app.renderSettingsModal(c)
		app.renderPluginUserConfigModal(c)
		// 侧栏任务搜索：弹窗未打开时只注册 Ctrl/Cmd+K。
		app.renderSidebarSearch(c, sessions)

		// 统一轻提示：保存结果、连接测试等一次性反馈都走同一个小弹窗，避免挤动底栏按钮。
		app.flushToasts(c)
		feedback.ToastHost(c, feedback.ToastHostProps{Placement: feedback.ToastTop})

		// 首启引导覆盖在最上层：它只在第一次启动出现，之后由 onboardingDone 关闭。
		// 放在最后挂载，确保它盖住底下的全部界面（包括已挂的模态）。
		if app.onboardingEnabled && !app.onboardingDone {
			app.renderOnboarding(c)
		}

		// 透明窗口没有系统描绘的边界，普通态补一条清晰但克制的 1px 轮廓。
		// 轮廓必须是最后绘制的绝对定位覆盖层：直接给 root 加 Border 会占用
		// 1px 布局，导致侧栏/面板拖拽命中线整体偏移；PassThrough 保证它只负责
		// 绘制，不拦截下面的鼠标事件。最大化/全屏贴住屏幕时不画。
		if radius > 0 {
			ui.Box(c).Absolute().Top(0).Right(0).Bottom(0).Left(0).
				Radius(radius).Border(1, windowShellOutline(tk)).PassThrough()
		}
	})
}

// renderChatWorkflow 渲染主对话工作流
func (app *ChatApp) renderChatWorkflow(c *ui.Context) {
	contentWidth := app.conversationWidth(c)

	// 1. 主消息流或草稿态欢迎区
	isDraft := len(app.Messages) == 0 && !app.isStreamingLocked()
	if isDraft {
		// 草稿态：问候语 + 输入卡整体垂直居中（对齐原版 29dvh 上方留白的观感）。
		app.renderDraftCenter(c, contentWidth)
	} else {
		ui.List(c, &app.ListState, len(app.Messages), func(i int) {
			// 伙伴任务卡挂在最后一条消息下方（会话流末尾）：进行中/刚结束的任务
			// 与消息一起滚动，不需要为它改列表行模型（见 buddy_task_ui.go）。
			isLastRow := i == len(app.Messages)-1
			// 「已创建 worktree」卡片属于会话，但必须跟消息流一起滚动，
			// 所以挂在第 0 行的内容列里；其余行保持原结构不动。
			if i == 0 && app.worktreeCardVisible() {
				ui.Column(c).Gap(12).Children(func() {
					ui.Row(c).Children(func() {
						ui.Spacer(c)
						ui.Column(c).Width(contentWidth).Children(func() {
							app.renderWorktreeCard(c)
						})
						ui.Spacer(c)
					})
					ui.Row(c).Children(func() {
						ui.Spacer(c)
						ui.Column(c).Width(contentWidth).Gap(12).Children(func() {
							app.renderMessageAt(c, i, contentWidth)
							if isLastRow {
								app.renderBuddyTaskCards(c, contentWidth)
							}
						})
						ui.Spacer(c)
					})
				})
				return
			}
			if isLastRow {
				ui.Row(c).Children(func() {
					ui.Spacer(c)
					ui.Column(c).Width(contentWidth).Gap(12).Children(func() {
						app.renderMessageAt(c, i, contentWidth)
						app.renderBuddyTaskCards(c, contentWidth)
					})
					ui.Spacer(c)
				})
				return
			}
			ui.Row(c).Children(func() {
				ui.Spacer(c)
				app.renderMessageAt(c, i, contentWidth)
				ui.Spacer(c)
			})
		}).Grow(1).Padding(16, 8).Gap(16)

		// 左缘问题导航轨：绝对定位在会话列内，纵向居中，贴着消息区左缘。
		// 它必须挂在「会话列」而不是 List 上：Absolute 是相对父级 padding box 布局的，
		// 挂在 List 里会被滚动一起吃走。这里用一个零高度的包装 Box 承接它。
		app.renderTurnNavigator(c)

		// 2. 输入框正上方统一交互 Dock：方案审批、工具权限审批、澄清提问统一呈现
		// 3. 会话态：输入卡贴底（草稿态已在居中块内渲染，不重复挂载）。
		// 提问卡出现时不挂输入卡：卡片自带「输入你的回答...」行，
		// 两张输入框上下并列既抢焦点也让人不知道该往哪写（对齐原版
		// ConversationComposer 在 blockingRequestId 时隐藏编辑器的做法）。
		//
		// Dock 与输入卡包进同一个 Column：「回到底部」浮层以 BottomPercent(100)
		// 挂在整块底部区域上方，既不吃布局高度，也不会压住 Dock 卡片。
		ui.Column(c).Children(func() {
			dock := app.renderInteractionDock(c, contentWidth)
			app.renderBackToBottomButton(c)
			if dock == dockQuestion {
				return
			}
			app.renderComposer(c, contentWidth, false)
		})
	}
}

// interactionDockKind 是交互坞本帧实际渲染的卡片种类。
//
// 为什么要回报种类：提问卡按原版语义要**取代**输入框（卡片自带手输行），
// 而权限卡与计划卡仍与输入框并存。渲染方据此决定是否挂载 Composer。
type interactionDockKind int

const (
	dockNone interactionDockKind = iota
	dockPermission
	dockQuestion
	dockPlan
)

// renderInteractionDock 在输入框正上方渲染统一交互条（对齐原版 v4 底部交互坞）。
// 单槽互斥展示：同一时刻只渲染最优先的一张阻塞卡片，审批或提交后再展示下一张，
// 避免权限确认、澄清提问与方案审批上下叠放在输入框上方：
//  1. 工具执行权限审批（build/guarded 模式确认）
//  2. 方案澄清多轮问答（AskUserQuestion 阻塞等待作答）
//  3. 方案审批卡片（ExitPlanMode 阻塞等待或计划预览）
func (app *ChatApp) renderInteractionDock(c *ui.Context, contentWidth float32) interactionDockKind {
	// 1. 工具调用权限确认条（build 模式变更确认或 guarded 敏感命令）
	if app.renderPermissionPromptDock(c, contentWidth) {
		return dockPermission
	}

	ctrl := app.currentPlanCtrlLocked()

	// 2. 交互式多轮澄清问题卡片 (当 Agent 阻塞并提问时，紧贴输入栏上方展示聚焦交互)。
	// 多题不整批铺开：prepareQuestionFlow 按 RequestID 维护当前题号，
	// QuestionCard 只渲染其中的当前题。
	if ctrl != nil {
		requestID := ctrl.CurrentAskRequestID()
		questions := app.prepareQuestionFlow(requestID, ctrl.GetPendingQuestions())
		if len(questions) > 0 {
			app.syncQuestionCustomBuffer(requestID, questions)
			ui.Row(c).FillWidth().Children(func() {
				ui.Spacer(c)
				ui.Column(c).Width(contentWidth).Padding(4, 16, 16, 16).Gap(6).Children(func() {
					// 自动继续倒计时提示：只在计时器真实存在时显示，
					// 关闭开关后 Controller 会撤掉 deadline，提示随之消失。
					if deadline, ok := ctrl.PendingAskAutoResolveAt(); ok {
						hint := locales.ChatAutoContinueSoon()
						if remaining := time.Until(deadline); remaining > 0 {
							minutes := int((remaining + time.Minute - 1) / time.Minute)
							if minutes < 1 {
								minutes = 1
							}
							hint = locales.ChatAutoContinueInMinutes(minutes)
						}
						display.Text(c, hint, display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					}
					components.QuestionCard(c, components.QuestionCardProps{
						Questions:   questions,
						Index:       app.QuestionFlow.Index,
						Selected:    app.SelectedAnswers,
						Custom:      app.QuestionCustomAnswers,
						CustomDraft: &app.QuestionCustomText,
						OnSelect: func(qText, label string, multi bool) {
							if app.SelectedAnswers == nil {
								app.SelectedAnswers = make(map[string]string)
							}
							if multi {
								app.SelectedAnswers[qText] = toggleMultiAnswer(app.SelectedAnswers[qText], label)
								return
							}
							// 单选：点选项即放弃同题的手输答案（对齐原版 updateDraftForOption）。
							app.SelectedAnswers[qText] = label
							app.clearQuestionCustomLocked(qText)
						},
						OnCustomChange: func(qText, text string, multi bool) {
							app.applyQuestionCustomChange(qText, text, multi)
						},
						OnIndexChange: func(next int) {
							if next < 0 || next >= len(questions) {
								return
							}
							app.QuestionFlow.Index = next
						},
						OnSubmit: func() {
							answers := composeQuestionAnswers(questions, app.SelectedAnswers, app.QuestionCustomAnswers)
							// 撤回提问的通知：卡片已经应答，通知还挂着会让用户点进无待办的任务。
							askID := ctrl.CurrentAskRequestID()
							if app.Service != nil && app.CurrentSession != nil {
								_ = app.Service.RespondQuestions(app.CurrentSession.ID, askID, answers)
							} else if ctrl != nil {
								ctrl.SubmitAnswers(answers)
							}
							app.NotifyAskSettled(askID)
							// 清空已提交的选择，避免下一轮提问复用上一轮的答案。
							app.resetQuestionAnswers()
							app.StatusMessage = "Answers submitted"
						},
						OnDismiss: func() {
							// 「忽略」是 decline，不是提交空答案：模型要能区分
							// 「用户看过但不答」与「用户答了但没选」。
							askID := ctrl.CurrentAskRequestID()
							if app.Service != nil && app.CurrentSession != nil {
								_ = app.Service.DeclineQuestions(app.CurrentSession.ID, askID)
							} else if ctrl != nil {
								ctrl.DeclineAnswersByID(askID)
							}
							app.NotifyAskSettled(askID)
							app.resetQuestionAnswers()
							app.StatusMessage = "Question dismissed"
						},
					})
				})
				ui.Spacer(c)
			})
			return dockQuestion
		}
	}

	// 3. 计划审批卡：只在 pending_review 挂载（对齐原版 pendingInteraction 生命周期）。
	//
	// 不能继续用 IsInPlanMode()：驳回后 ExitPlanMode 工具会调用 ReturnToPlanning
	// 把状态扳回 in_plan_mode，卡片会以“制定中”常驻。计划正文在“查看计划”
	// 侧栏/入口仍可见，不会因为这里不渲染而丢失。
	if ctrl != nil {
		planContent, prompts, status := ctrl.GetPlan()
		if status == plan.StatusPendingReview {
			// 新 RequestID 代表一份新方案：上一次反馈可能是在别的端答完后
			// 留下的草稿，不能带进新方案。正常本端提交时 callbacks 也会清空。
			if currentApprovalID := ctrl.CurrentApprovalRequestID(); app.PlanFeedbackRequestID != currentApprovalID {
				app.PlanFeedbackText = ""
				app.PlanFeedbackRequestID = currentApprovalID
			}
			ui.Row(c).FillWidth().Children(func() {
				ui.Spacer(c)
				ui.Column(c).Width(contentWidth).Padding(4, 0).Children(func() {
					components.PlanCard(c, components.PlanCardProps{
						PlanContent:   planContent,
						Status:        string(status),
						Prompts:       prompts,
						FeedbackDraft: &app.PlanFeedbackText,
						Expanded:      &app.PlanExpanded,
						OnApprove: func() {
							approvalID := ctrl.CurrentApprovalRequestID()
							if app.Service != nil && app.CurrentSession != nil {
								_ = app.Service.RespondPlanApproval(app.CurrentSession.ID, approvalID, true, "")
							} else {
								_ = ctrl.ApprovePlan()
							}
							app.NotifyAskSettled(approvalID)
							app.PlanFeedbackText = ""
							app.PlanFeedbackRequestID = ""
							app.StatusMessage = "Plan approved"
						},
						OnReject: func(reason string) {
							rejectID := ctrl.CurrentApprovalRequestID()
							if app.Service != nil && app.CurrentSession != nil {
								_ = app.Service.RespondPlanApproval(app.CurrentSession.ID, rejectID, false, reason)
							} else {
								_ = ctrl.RejectPlan(reason)
							}
							app.NotifyAskSettled(rejectID)
							app.PlanFeedbackText = ""
							app.PlanFeedbackRequestID = ""
							app.StatusMessage = "Plan rejected"
						},
						OnDecline: func() {
							approvalID := ctrl.CurrentApprovalRequestID()
							if app.Service != nil && app.CurrentSession != nil {
								_ = app.Service.DeclinePlanApproval(app.CurrentSession.ID, approvalID)
							} else {
								_ = ctrl.DeclinePlan()
							}
							app.NotifyAskSettled(approvalID)
							app.PlanFeedbackText = ""
							app.PlanFeedbackRequestID = ""
							app.StatusMessage = "Plan declined"
						},
					})
				})
				ui.Spacer(c)
			})
			return dockPlan
		}
	}
	return dockNone
}

// toggleMultiAnswer 精确切换逗号分隔的多选答案，避免子串误删或残留多余逗号。
func toggleMultiAnswer(curr, label string) string {
	parts := strings.Split(curr, ",")
	kept := make([]string, 0, len(parts)+1)
	found := false
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if trimmed == label {
			found = true
			continue
		}
		kept = append(kept, trimmed)
	}
	if !found {
		kept = append(kept, label)
	}
	return strings.Join(kept, ", ")
}

// renderBackToBottomButton 渲染「回到底部」悬浮胶囊。
//
// 必须挂在输入区 Column 的绝对层里（renderComposer 调用），BottomPercent(100)
// 让胶囊底边贴着输入区顶沿：它是浮层，不参与布局。改造前它是一条 FillWidth
// 的普通行，虽然只有胶囊有背景，但整行都占掉 38px，消息区被白白顶高。
func (app *ChatApp) renderBackToBottomButton(c *ui.Context) {
	if len(app.Messages) == 0 {
		return
	}
	// 默认当未在底部时展示；或由测试/手动标志位控制
	if app.ListState.AtEnd() && !app.ShowBackToBottom {
		return
	}
	tk := themeutil.Of(c)
	ui.Row(c).Absolute().Left(0).Right(0).BottomPercent(100).
		Margin(0, 0, 8, 0).Justify(ui.Center).Children(func() {
		btn := ui.ButtonBase(c).Height(30).Radius(15).Padding(0, 12).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary).
			AlignItems(ui.Center).Justify(ui.Center).Gap(4).
			Cursor(ui.CursorPointer).Label("Back to bottom")
		if btn.Hovered() {
			btn.Background(tk.FillSecondary)
		}
		btn.Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.08))
		btn.Children(func() {
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, locales.ChatBackToBottom(), display.TextProps{
				Type:     display.TextSecondary,
				FontSize: FontCaption,
			})
		})
		if btn.Clicked() {
			app.ListState.FollowEnd = true
			app.ListState.ScrollToEnd()
			app.ShowBackToBottom = false
			app.StatusMessage = "Scrolled to bottom"
		}
	})
}

// renderMessageAt 渲染第 index 条消息，自动计算轮次首尾聚合上下文
func (app *ChatApp) renderMessageAt(c *ui.Context, index int, contentWidth float32) {
	if index < 0 || index >= len(app.Messages) {
		return
	}
	m := app.Messages[index]
	isFirstAssistant := (index == 0 || app.Messages[index-1].Role != types.RoleAssistant)
	isLastAssistant := (index == len(app.Messages)-1 || app.Messages[index+1].Role != types.RoleAssistant)
	app.renderConversationRow(c, m, contentWidth, isFirstAssistant, isLastAssistant)
}

func (app *ChatApp) renderMessage(c *ui.Context, m *ChatMessageItem, contentWidth float32) {
	app.renderConversationRow(c, m, contentWidth, true, true)
}

// conversationWidth 消息列宽度：侧栏与右侧面板都按当前渲染宽度扣减。
func (app *ChatApp) conversationWidth(c *ui.Context) float32 {
	return conversationContentWidth(c, app.sidebarWidth(c), app.sidePaneWidth(c))
}

// AddArtifact 手动添加代码文件产物或修改对比
func (app *ChatApp) AddArtifact(item *components.ArtifactItem) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.Artifacts = append(app.Artifacts, item)
	if app.SelectedArtifactID == "" {
		app.SelectedArtifactID = item.ID
	}
}

// SelectSession 切换到指定会话
func (app *ChatApp) SelectSession(id string) {
	// 切会话时收起内联交互视图，释放它的 web 进程。
	app.collapseExpandedVisualize()
	app.mu.Lock()

	if app.SessionStore == nil {
		app.mu.Unlock()
		return
	}

	sess, err := app.SessionStore.LoadSession(id)
	if err != nil {
		app.StatusMessage = fmt.Sprintf("Load session failed: %v", err)
		app.mu.Unlock()
		return
	}
	if sess != nil && sess.IsSideChat() {
		app.rememberSideChatKindLocked(sess.ID, true)
		parentID := sess.ParentSessionID
		app.mu.Unlock()
		// 辅助对话不能作为主会话画进正文：跳转到其父会话并在右侧打开/激活该辅助对话页签。
		if parentID != "" {
			app.mu.Lock()
			curID := ""
			if app.CurrentSession != nil {
				curID = app.CurrentSession.ID
			}
			app.mu.Unlock()
			if curID != parentID {
				app.SelectSession(parentID)
			}
		}
		app.openSideChatTabForExistingChild(sess)
		return
	}

	// 打开任务即视为已读（原版打开任务清除 unreadAt）。
	// 角标要跟着减：未读数是应用级注意力指标，打开后必须即时反映。
	clearedUnread := false
	if sess.Unread {
		_ = app.SessionStore.SetSessionUnread(sess.ID, false)
		sess.Unread = false
		clearedUnread = true
		app.invalidateSessionMetaCache()
	}
	if app.ArchiveConfirmID != "" {
		app.ArchiveConfirmID = ""
	}
	// 切换前把当前 Composer 内容存进上一个会话的草稿槽，切完再恢复目标会话的草稿。
	app.activateSessionLocked(sess, true)
	app.StatusMessage = fmt.Sprintf("Active: %s", id)
	var unreadCount int
	if clearedUnread {
		unreadCount = app.refreshUnreadBadgeLocked()
	}
	app.KnowledgePage.EnabledBaseIDs = append([]string(nil), sess.KnowledgeBaseIDs...)
	app.mu.Unlock()
	if clearedUnread {
		app.notifyUnreadCount(unreadCount)
	}
	app.RefreshKnowledgeEnabledNames()

	// 异步持久化侧栏与草稿状态，杜绝阻塞 UI 会话切换主链路。
	app.saveSidebarStateAsync()
	// 排队消息的自动续发由内核 service 负责（本轮结束即续跑，与视图无关）；
	// 展示行在起跑时经 OnStarted 按 ClientRef 移除。
}

// NewTask 进入草稿态的新任务视图（不落盘）。
// 原版点击「新建任务」只切到干净的草稿视图，真正的会话在首条 Prompt 提交时创建，
// 因此这里不写 SessionStore，避免留下没有内容的任务。
func (app *ChatApp) NewTask() {
	app.enterDraft("", "", config.DefaultWorkspaceDir())
}

// NewTaskWithProject 在指定项目下进入草稿态的新任务视图（不落盘）。
func (app *ChatApp) NewTaskWithProject(projectID, projectName, projectPath string) {
	ws := projectPath
	if ws == "" {
		if p := app.GetProject(projectID); p != nil {
			ws = p.Path
		}
	}
	if ws == "" {
		ws = config.DefaultWorkspaceDir()
	}
	app.enterDraft(projectID, projectName, ws)
}

// enterDraft 重置界面进入草稿态，记录提交时要写入的项目归属与工作区。
func (app *ChatApp) enterDraft(projectID, projectName, workspacePath string) {
	// 进入新任务时收起内联交互视图，释放它的 web 进程。
	app.collapseExpandedVisualize()
	app.mu.Lock()
	// 新任务沿用当前启用项：Cherry Studio 的知识库绑定在「助手」上，新话题继承；
	// CoFellow 没有助手概念，按用户直觉处理——勾过一次就常驻，直到手动取消。
	// 启用项随首条提交写入新会话，因此每个任务仍有自己的快照。

	// 离开当前会话前先暂存它的 Composer 草稿；新任务态使用独立草稿键，
	// 这样从「新任务」切到历史会话再点回来不会丢用户已经写的内容。
	// 阅读进度同理：切去草稿再切回来，不应把历史会话甩到最新消息。
	app.stashInputLocked()
	app.stashAttachmentsLocked()
	app.stashConversationScrollLocked()
	// 新任务有独立的面板所有者：不能把上一个会话打开的文件带进草稿。
	// 草稿首次提交时会把这组状态转交给新会话（promoteDraftSidePaneStateLocked）。
	app.switchSidePaneOwnerLocked(draftKeyNewTask)
	app.ActiveTab = 0 // 新建任务时自动切回对话主视图
	app.resetPlanStateLocked()
	app.Messages = nil
	app.Artifacts = nil
	app.SelectedArtifactID = ""
	if app.ArchiveConfirmID != "" {
		app.ArchiveConfirmID = ""
	}
	// 进入草稿态只改变「当前显示哪个会话」，不改变轮次归属：
	// 别的会话可能仍在执行，那个轮次由它自己的 defer 收尾。
	app.CurrentSession = nil
	// 草稿页不属于任何会话：别的会话的审批卡不能浮在这片空白上方。
	app.refreshPendingPermissionLocked()
	app.syncStreamingFlagsLocked()
	app.Draft = true
	app.DraftProjectID = projectID
	app.DraftProjectName = projectName
	app.DraftWorkspacePath = workspacePath
	app.ShowBackToBottom = false
	// 草稿态没有 query，轨道整条消失；清空悬停与活动格避免下次进入时残留。
	app.turnNavigator.reset()
	app.LastPromptTokens = 0
	app.LastTotalInputTokens = 0
	app.LastCachedTokens = 0
	app.clearStepUsageLocked()
	app.LastMetrics = nil
	app.LastBreakdown = loop.ContextBreakdown{}
	// 项目内新建任务时继承该项目的执行偏好（模型/档位）；未归类任务沿用全局配置。
	// 回调宿主必须在解锁后进行，否则宿主反向加锁会死锁。
	after := app.applyProjectExecutionLocked(projectID)
	app.restoreInputLocked()
	app.restoreAttachmentsLocked()
	app.saveSidebarState()
	if projectName != "" {
		app.StatusMessage = locales.ChatNewTaskInProject(projectName)
	} else {
		app.StatusMessage = locales.ChatNewTask()
	}
	app.mu.Unlock()

	for _, fn := range after {
		fn()
	}
}

// ensureSessionForSubmit 在首条 Prompt 提交时按草稿归属真正创建会话。
// 已有会话（非草稿态）直接返回；创建失败时回退为内存会话，保证本轮仍可执行。
func (app *ChatApp) ensureSessionForSubmitContent(content types.ModelMessageContent, titleSource string) {
	// 有会话就提交给它，绝不在提交路径上新建/替换会话。
	// 旧判定 `!Draft && CurrentSession != nil` 会在「Draft=true 但已有会话」
	// （切会话与草稿态交叉的瞬态）把用户的消息提交进凭空新建的会话（K2.5 实测缺陷）。
	// 草稿态的定义就是 CurrentSession == nil（enterDraft 会清空）。
	if app.CurrentSession != nil {
		return
	}

	title := deriveTaskTitle(titleSource)
	titlePrefix := ""
	if app.DraftProjectName != "" {
		titlePrefix = app.DraftProjectName + " · "
		title = titlePrefix + title
	}
	wsPath := app.DraftWorkspacePath
	if app.DraftProjectID == "" && (wsPath == "" || wsPath == "." || wsPath == config.DefaultWorkspaceDir()) {
		// 未归类独立任务：在 ~/.cofellow/workspace 下为该任务生成专属独立子文件夹，
		// 避免多条任务共享同一目录导致文件冲突与污染。
		wsPath = config.NewTaskWorkspaceDir()
	} else if wsPath == "" || wsPath == "." {
		wsPath = config.DefaultWorkspaceDir()
	}
	_ = os.MkdirAll(wsPath, 0755)

	// worktree 草稿：先把 worktree 建好再创建会话（cwd 一次确定，原版 §3.2 同一语义）。
	// git 检出可能几十秒，因此必须在持锁路径之外做——外面调用方已释放 app.mu。
	projectPath := wsPath
	worktreeUsed := false
	// worktreeLog 是 git 创建输出，随会话落盘回放「已创建 worktree」卡片。
	worktreeLog := ""
	if app.DraftWorktree {
		app.DraftWorktree = false // 勾选只对这一次发送有效（原版不记住上次选择）
		app.mu.Unlock()
		created, err := app.CreateDraftWorktree(projectPath, "")
		app.mu.Lock()
		if err != nil {
			app.StatusMessage = locales.ChatCreateWorktreeFailed(err.Error())
			app.mu.Unlock()
			app.dispatchUI(func() {})
			return
		}
		wsPath = created.Path
		worktreeLog = worktreeCreationLog(created)
		worktreeUsed = true
	}
	app.DraftWorktreeUsed = worktreeUsed

	// 真正落盘/复用会话前先把运行时的工具根、提示词与记忆库切到该任务的工作区，
	// 否则仍会写启动目录。worktree 任务同时带上项目主目录：记忆与项目设置跟源仓库。
	app.rebindWorkspaceForLocked(wsPath, projectPath)

	if app.SessionStore != nil {
		// 新任务默认不分组：分组由用户在任务右键菜单里显式指定，
		// 不能再把「已有分组的第一个」当默认值凭空写进会话（见 docs/ui/sidebar-task-groups-spec.md §2.2）。
		sess, err := app.SessionStore.CreateSessionWithProject(wsPath, title, app.DraftProjectID, "")
		if err == nil {
			app.invalidateSessionMetaCache()
			// worktree 会话：WorkspacePath 已是 worktree cwd，项目主目录仍是源仓库。
			if app.DraftWorktreeUsed {
				app.ApplyWorktreeToSession(sess, projectPath, wsPath, worktreeLog)
				_ = app.SessionStore.SaveSession(sess)
			}
			// 执行偏好与权限档位先写进会话对象，再交给 promoteDraftSessionLocked：
			// 后者会按会话对象重绑运行时（applySessionExecutionLocked），
			// 顺序反了会把旧档位重新套到新会话上。
			if app.CurrentProviderID != "" && app.CurrentModel != "" {
				sess.ProviderID = app.CurrentProviderID
				sess.ModelID = app.CurrentModel
				cfg, _ := config.LoadConfig()
				if cfg != nil && cfg.Selection.ProviderID == app.CurrentProviderID && cfg.Selection.ModelID == app.CurrentModel {
					sess.ReasoningLevel = cfg.Selection.ReasoningLevel
				}
			}
			if app.PermissionMode != "" {
				sess.PermissionMode = app.PermissionMode
			}
			// 草稿态里勾选的知识库随首条提交写入会话：作用域是会话级状态，
			// 不能在创建时丢掉，否则用户勾了却检索不到。
			sess.KnowledgeBaseIDs = append([]string(nil), app.KnowledgePage.EnabledBaseIDs...)
			// 草稿里的右侧面板属于「尚未落盘的任务」：会话创建成功后转交给它，
			// 既保留用户刚打开的文件，又不把状态留在草稿槽供下个新任务复用。
			app.promoteDraftSidePaneStateLocked(sess.ID)
			// 与「切换会话」走同一套收尾：hydrate（含 nextMsgID 归零）、
			// 计划状态复位、运行态重算、审批卡刷新、执行偏好重绑。
			// 旧实现直接 CurrentSession = sess 就完事，导致新会话带着
			// 上一个会话的消息 ID 计数、计划横幅与任何残留审批卡。
			app.promoteDraftSessionLocked(sess)
			if app.OnSessionPermissionModeChanged != nil && app.PermissionMode != "" {
				app.OnSessionPermissionModeChanged(sess.ID, app.PermissionMode)
			}
			app.CurrentSession = sess
			app.CurrentSession.Messages = append(app.CurrentSession.Messages, types.ModelMessage{
				Role:      types.RoleUser,
				Content:   content,
				CreatedAt: time.Now(),
			})
			_ = app.SessionStore.SaveSession(app.CurrentSession)
			// 首轮落盘后异步生成正式标题（仅桌面端；用户手动重命名后不会被覆盖）。
			app.maybeStartSessionTitleGeneration(app.CurrentSession, titleSource, titlePrefix)
			app.Draft = false
			// 草稿已消费成会话：让下一帧导航同步替换栈顶草稿，后退不再回到空草稿。
			app.navReplaceDraft = true
			app.draftPromptRecorded = true
			return
		}
	}

	now := time.Now()
	fallbackSession := &session.Session{
		ID:             fmt.Sprintf("sess_%d", now.UnixNano()),
		Title:          title,
		WorkspacePath:  wsPath,
		ProjectID:      app.DraftProjectID,
		CreatedAt:      now,
		UpdatedAt:      now,
		ProviderID:     app.CurrentProviderID,
		ModelID:        app.CurrentModel,
		PermissionMode: app.PermissionMode,
		// 无 SessionStore 的兜底会话也要写入首条内容：否则 SourceIndex 为 -1，
		// 本轮结束后无法编辑/重试，历史也与 UI 不一致。
		Messages: []types.ModelMessage{{
			Role:      types.RoleUser,
			Content:   content,
			CreatedAt: now,
		}},
	}
	app.promoteDraftSidePaneStateLocked(fallbackSession.ID)
	// 兜底会话同样走完整收尾：它是内存会话，但 hydrate/计划复位/运行态
	// 重算这些视图状态与是否落盘无关。
	app.promoteDraftSessionLocked(fallbackSession)
	if app.OnSessionPermissionModeChanged != nil && app.PermissionMode != "" {
		app.OnSessionPermissionModeChanged(fallbackSession.ID, app.PermissionMode)
	}
	app.Draft = false
	app.navReplaceDraft = true
	app.draftPromptRecorded = true
}

// isPlaceholderTitle 判断会话标题是否仍是占位名（首条 Prompt 后应自动替换）。
func isPlaceholderTitle(title string) bool {
	t := strings.TrimSpace(title)
	switch {
	case t == "", t == "Default Working Session", t == "新任务", t == "New session",
		t == locales.ChatNewTaskTitle():
		return true
	}
	return strings.HasPrefix(t, "New Task") || strings.HasPrefix(t, "新任务 ") ||
		strings.HasPrefix(t, locales.ChatNewTaskTitle()+" ")
}

// deriveTaskTitle 从首条 Prompt 生成任务标题。
// 派生规则已下沉内核（agentservice.DeriveTitle，§10.1 A 表 #4）：
// Bot / CLI / 手机的会话命名与桌面一致，UI 只保留委托入口。
func deriveTaskTitle(prompt string) string {
	return agentservice.DeriveTitle(prompt)
}

// ArchiveSession 归档任务（软归档）：只从列表隐藏，会话数据保留。
func (app *ChatApp) ArchiveSession(id string) {
	if app.SessionStore == nil {
		return
	}
	changed, err := app.applySessionOrgWithUndo(id, session.SessionOrgArchive, true)
	if err != nil {
		app.StatusMessage = locales.ChatArchiveFailed(err.Error())
		return
	}
	app.mu.Lock()
	if app.ArchiveConfirmID == id {
		app.ArchiveConfirmID = ""
	}
	app.mu.Unlock()
	app.refreshUnreadBadge()
	app.StatusMessage = locales.ChatArchived()
	if !changed && app.sessionOrgStore() == nil {
		_ = app.SessionStore.SetSessionArchived(id, true)
	}
}

// RequestDeleteSession 物理删除：先设置待确认状态，由确认弹窗执行。
func (app *ChatApp) RequestDeleteSession(id string) {
	app.mu.Lock()
	app.DeleteConfirmID = id
	app.mu.Unlock()
}

// ConfirmDeleteSession 用户确认后物理删除会话文件（不可恢复）。
func (app *ChatApp) ConfirmDeleteSession() {
	app.mu.Lock()
	id := app.DeleteConfirmID
	app.DeleteConfirmID = ""
	app.mu.Unlock()
	if id == "" {
		return
	}
	app.DeleteSession(id)
	app.StatusMessage = locales.ChatDeletedPermanently()
}

// DeleteSession 删除指定会话并维持活跃会话有效
func (app *ChatApp) DeleteSession(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()

	if app.SessionStore == nil {
		return
	}
	_ = app.SessionStore.DeleteSession(id)
	app.forgetSideChatKindCacheLocked(id)
	app.invalidateSessionMetaCache()
	// 会话删除后不能再把它的右侧面板状态留给同 ID 重建的会话。
	app.dropSidePaneOwnerLocked(id)
	// 父会话的辅助对话 child 已由 store 级联删除；跨启动页签基线同步清掉。
	app.forgetSideChatTabsForParentLocked(id)
	// 会话被删后统计页快照失真，下次进入重扫。
	app.SettingsDraft.UsageStats.invalidate()
	// 会话级授权随会话生命周期：删掉会话必须回收它的 always-allow 与方案授权，
	// 否则同一 workspace 重建会话时会继承旧授权（「本次会话本次运行」语义）。
	if app.RevokeSessionGrants != nil {
		app.RevokeSessionGrants(id)
	}
	if app.ReleaseRunner != nil {
		app.ReleaseRunner(id)
	}
	// 该会话若仍在跑，其运行态与活跃消息也一并清理（执行协程的 defer 会因键已删而成为空操作）。
	app.clearRunningTurnLocked(id)
	app.setActiveAssistLocked(id, nil)
	// 会话没了，它的草稿也不应该继续占着 ui-state.json。
	delete(app.InputDrafts, id)
	if app.CurrentSession != nil && app.CurrentSession.ID == id {
		app.CurrentSession = nil
		app.Messages = nil
		app.ActiveTab = 0
		app.Input = "" // 被删会话的输入直接丢弃，不能落到下一个会话
		list, _ := app.SessionStore.ListSessions()
		activated := false
		for _, item := range list {
			if next, err := app.SessionStore.LoadSession(item.ID); err == nil {
				// 不暂存当前输入：它属于已被删除的会话。
				app.activateSessionLocked(next, false)
				activated = true
				break
			}
		}
		if !activated {
			app.switchSidePaneOwnerLocked(draftKeyNewTask)
			app.Draft = true
			app.DraftProjectID = ""
			app.DraftProjectName = ""
			app.DraftWorkspacePath = config.DefaultWorkspaceDir()
			app.ShowBackToBottom = false
			app.restoreInputLocked()
		}
	}
	app.saveSidebarState()
	app.StatusMessage = fmt.Sprintf("Deleted session: %s", id)
}

// MarkSessionUnread 把任务标记为未读（侧栏行首显示蓝点，打开任务后自动清除）。
func (app *ChatApp) MarkSessionUnread(id string) {
	if app.SessionStore == nil {
		return
	}
	if err := app.SessionStore.SetSessionUnread(id, true); err != nil {
		app.StatusMessage = locales.ChatMarkUnreadFailed(err.Error())
		return
	}
	app.invalidateSessionMetaCache()
	app.refreshUnreadBadge()
	app.StatusMessage = locales.ChatMarkedUnread()
}

// TogglePinSession 切换会话置顶状态（支持撤销/重做）。
func (app *ChatApp) TogglePinSession(id string) {
	if app.SessionStore == nil {
		return
	}
	target := true
	if st := app.sessionOrgStore(); st != nil {
		if pinned, _, _, err := st.GetSessionOrganizationState(id); err == nil {
			target = !pinned
		}
	} else {
		pinned, err := app.SessionStore.TogglePinSession(id)
		if err == nil {
			app.invalidateSessionMetaCache()
		}
		if !pinned {
			app.StatusMessage = "Session unpinned"
		} else {
			app.StatusMessage = "Session pinned"
		}
		return
	}
	if _, err := app.applySessionOrgWithUndo(id, session.SessionOrgPin, target); err != nil {
		return
	}
	if target {
		app.StatusMessage = locales.SessionPinnedToast()
	} else {
		app.StatusMessage = locales.SessionUnpinnedToast()
	}
}

// RenameSession 重命名会话
func (app *ChatApp) RenameSession(id, newTitle string) {
	app.mu.Lock()
	defer app.mu.Unlock()

	if app.SessionStore == nil {
		return
	}
	if err := app.SessionStore.RenameSession(id, newTitle); err == nil {
		app.invalidateSessionMetaCache()
		if app.CurrentSession != nil && app.CurrentSession.ID == id {
			app.CurrentSession.Title = newTitle
			app.CurrentSession.TitleSource = session.TitleSourceCustom
		}
		app.StatusMessage = "Session renamed"
	}
}

// TriggerImportZCode 执行 ZCode 历史与会话的只读安全迁移。
//
// 已废弃的旧实现只导记忆、且写死 "global"：既不落当前项目分桶，也没有会话。
// 保留此方法名作为「引导页/设置页导入按钮」的唯一入口，内部按当前勾选树
// 转换成显式 Selection（见 zcode_import_selection.go）。
func (app *ChatApp) TriggerImportZCode() {
	app.ImportSelection.ready()
	// 兜底项目「已导入的 ZCode 会话」由 importProjectResolver 在真正命中
	// ZCode 内部工作区时按需登记，这里不再无条件预登记（否则会话全部归到
	// 真实项目的导入也会留下一个空壳项目）。
	app.StartZCodeImport(app.ImportSelection.toImportSelection(app.ImportDetect))
}

// SubmitSteerOrPrompt 在流式运行期间由 Composer 提交。
//
// 语义由「设置 → 常规 → 运行中发送方式」决定，不能一律 Steer：
//   - 排队（config.SendModeQueue，默认）：走正常提交，内核把消息排进会话队列，
//     本轮结束后自动续发；界面只在输入框上方显示待发送 chip，不往对话流里插气泡。
//   - 插话（config.SendModeSteer）：把输入注入正在运行的当前轮次，下一步模型推理生效；
//     注入失败（轮次刚好结束）时优雅回退到排队提交。
//
// 旧实现无视这项设置、运行中永远先 Steer，用户选了「排队」也会被当成实时引导
// 立刻追加一条用户消息（2026-11-27 报障）。
func (app *ChatApp) SubmitSteerOrPrompt(prompt string) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return
	}

	app.mu.Lock()
	sess := app.CurrentSession
	isStreaming := app.isStreamingLocked()
	sendMode := app.SendMode
	editingQueued := app.queueEditForCurrentLocked() != nil
	app.mu.Unlock()

	if editingQueued {
		// 正在原位编辑排队消息：发送必须回到 editQueueItem，不能被当成实时引导。
		app.SubmitPrompt(prompt)
		return
	}
	if !isStreaming || sendMode != config.SendModeSteer || sess == nil {
		app.SubmitPrompt(prompt)
		return
	}

	content := types.NewTextContent(prompt)
	var steerErr error
	if app.Service != nil {
		steerErr = app.Service.Steer(sess.ID, content)
	} else if runner := app.runnerFor(sess.ID, sessionWorkspacePath(sess)); runner != nil {
		steerErr = runner.Steer(content)
	} else {
		steerErr = errors.New("cannot steer: no service or runner")
	}

	if steerErr == nil {
		app.mu.Lock()
		app.nextMsgID++
		app.Messages = append(app.Messages, &ChatMessageItem{
			ID:        app.nextMsgID,
			Role:      types.RoleUser,
			Text:      prompt,
			Done:      true,
			CreatedAt: time.Now(),
		})
		app.Input = ""
		app.StatusMessage = locales.ChatSteerInjected()
		app.mu.Unlock()
		app.toast(feedback.ToastSuccess, locales.ChatSteerSent(), locales.ChatSteerSentDetail())
		app.dispatchUI(func() {})
		return
	}

	// 引导注入失败（轮次刚好收尾、runner 未就绪等）：退回排队，别把输入丢掉。
	app.SubmitPrompt(prompt)
}

// SubmitPrompt 提交用户问题并启动后台 Agent 轮次（Composer 入口）。
func (app *ChatApp) SubmitPrompt(prompt string) {
	// 发送意图先收起内联编辑：纯命令（/new、/settings 等）不会走到
	// submitContent，若不在这里清，返回旧会话时编辑气泡还挂在编辑态。
	app.mu.Lock()
	app.cancelAllMessageEditsLocked()
	app.mu.Unlock()
	// 命令先于附件消费处理：/new 等命令不应把待发送附件一起清掉。
	if handled, expanded := app.resolveSlashPrompt(prompt); handled {
		if expanded != "" {
			// 技能正文/插件模板是给模型看的；气泡与标题保留用户敲的那一行
			// `/name args`，否则一轮消息就是整份 SKILL.md。
			app.submitPrompt(expanded, prompt, true)
		}
		return
	}
	app.submitPromptWithAttachments(prompt, prompt, app.takePendingAttachments(), true, false)
}

// submitPrompt 是技能展开后的纯文本提交入口（不再重复解析 / 命令）。
// displayText 是用户实际提交的原文，只用于气泡/标题回显。
func (app *ChatApp) submitPrompt(prompt, displayText string, fromComposer bool) {
	app.submitPromptWithAttachments(prompt, displayText, nil, fromComposer, true)
}

// submitPromptWithAttachments 展开 @ 提及、处理 / 命令，再进入统一提交路径。
// preExpanded=true 表示调用方已经处理过 / 命令（技能展开），只需展开 @ 提及。
func (app *ChatApp) submitPromptWithAttachments(prompt, displayText string, attachments []*Attachment, fromComposer, preExpanded bool) {
	if displayText == "" {
		displayText = prompt
	}
	if !preExpanded {
		// / 命令与技能在执行前处理：纯命令不创建会话，也不发模型请求。
		if handled, expanded := app.resolveSlashPrompt(prompt); handled {
			if expanded != "" {
				app.submitPrompt(expanded, prompt, fromComposer)
			}
			return
		}
	}
	// @path 读取工作区文件作为上下文附件；读取失败仍保留原始文本提及。
	attachments = mergeAttachments(attachments, attachmentsFromMentions(app.composerWorkspaceRoot(), prompt))
	app.submitContent(contentWithAttachments(prompt, attachments), displayText, attachments, fromComposer)
}

// submitContent 是所有发送路径的唯一实现：
// 草稿态创建会话 → 组装 Submission → 内核 service.Submit。
// 准入排队、轮次执行、落盘收尾全部在 service（kernel-ui-decoupling-spec.md §10.3），
// UI 只做展示定稿（service_adapters.go 的 OnStarted / OnFinished）。
//
// busy 判定由 service 按「本会话是否在跑」决定：别的会话正在执行不影响这里，
// 用户可以边跑一个任务边在另一个任务里提问。
func (app *ChatApp) submitContent(content types.ModelMessageContent, displayText string, attachments []*Attachment, fromComposer bool) {
	if strings.TrimSpace(displayText) == "" && len(attachments) == 0 && !content.HasBlocks() {
		return
	}

	// 排队消息原位编辑：提交先走 editQueueItem 的原地替换，不产生新用户气泡。
	// 目标已失效时继续普通发送，并在返回后恢复编辑前的草稿。
	if fromComposer {
		if app.trySubmitQueueEdit(content, displayText, attachments) {
			return
		}
		defer app.restorePendingQueueEdit()
	}

	// 草稿态：首条 Prompt 才真正创建会话，避免空任务。
	titleSource := displayText
	if strings.TrimSpace(titleSource) == "" {
		names := make([]string, 0, len(attachments))
		for _, a := range attachments {
			if a != nil {
				names = append(names, a.Name)
			}
		}
		titleSource = strings.Join(names, ", ")
	}

	app.mu.Lock()
	// 任何真实发送都意味着放弃正在编辑的内联草稿：从底部输入框直接发送时，
	// 原先点开的编辑气泡必须同步退出编辑态，不能继续挂在对话里。
	app.cancelAllMessageEditsLocked()
	// 队列消息出队时可能仍处于草稿态（用户还没发送过首条），同样要创建会话。
	app.ensureSessionForSubmitContent(content, titleSource)
	sessionAtStart := app.CurrentSession
	runSessionID := ""
	if sessionAtStart != nil {
		runSessionID = sessionAtStart.ID
	}
	app.draftPromptRecorded = false
	if fromComposer {
		// 按会话草稿：Composer 发送成功即清空当前会话与新任务态的草稿；
		// 编辑/重试走 fromComposer=false，底部未发送的草稿保持原样。
		if app.InputDrafts != nil {
			delete(app.InputDrafts, app.currentDraftKeyLocked())
			delete(app.InputDrafts, draftKeyNewTask)
		}
		if app.AttachmentDrafts != nil {
			delete(app.AttachmentDrafts, app.currentDraftKeyLocked())
			delete(app.AttachmentDrafts, draftKeyNewTask)
		}
		app.PendingAttachments = nil
		app.Input = ""
	}
	app.mu.Unlock()
	if fromComposer {
		app.saveSidebarState()
	}
	if runSessionID == "" {
		return
	}

	// ClientRef 把 UI 展示数据（附件缩略图/消息项）关联到这条提交，
	// 随 OnStarted/OnFinished 原样带回，不按内容猜。
	clientRef := app.nextClientRef()
	app.mu.Lock()
	if app.pendingByRef == nil {
		app.pendingByRef = make(map[string]*pendingTurnUI)
	}
	app.pendingByRef[clientRef] = &pendingTurnUI{attachments: attachments}
	app.mu.Unlock()

	sub := agentservice.Submission{
		SessionID:   runSessionID,
		Content:     content,
		DisplayText: displayText,
		Channel:     "desktop",
		Delivery:    agentsession.DeliveryQueue,
		ClientRef:   clientRef,
	}
	res, err := app.Service.Submit(context.Background(), sub)
	if err != nil {
		app.mu.Lock()
		delete(app.pendingByRef, clientRef)
		app.StatusMessage = locales.ChatSubmitFailed(err.Error())
		app.mu.Unlock()
		app.dispatchUI(func() {})
		return
	}
	if res.Queued {
		// 会话正忙：只加排队展示行。真正的续发由 service 在本轮收尾后负责，
		// 起跑时 OnStarted 会移除展示行并渲染用户消息与占位。
		app.mu.Lock()
		// 展示行按**提交目标会话**登记：用户在别的会话里提交时不能挂到当前视图。
		app.enqueuePromptLocked(runSessionID, clientRef, displayText, attachments)
		app.mu.Unlock()
		// 排队中的输入不往对话流插气泡，只在输入框上方显示 chip；
		// 给一条 toast 明确「不会立刻执行」，避免用户以为消息丢了。
		app.toast(feedback.ToastSuccess, locales.ChatQueued(), locales.ChatQueuedDetail())
		app.dispatchUI(func() {})
	}
}

// 中断标记已统一到内核常量 session.InterruptNotice（收尾追加由 Seat.ExecuteTurn 负责），
// UI 不再持有副本——双定义曾在 §10.1 A 表 #5 列为卫生债。

// StopCurrentTurn 终止当前轮次。
//
// 只对「当前显示的会话」生效：RunningSessionID 指向别的会话时，
// 这个按钮属于那边正在跑的轮次，不能在这里被停掉（用户看的是另一个会话）。
func (app *ChatApp) StopCurrentTurn() {
	// cancel() 必须在**释放 app.mu 之后**调用。
	//
	// 原因：cancel 会立刻让执行协程的 ctx 结束，它的 defer 通过 Dispatcher
	// 回到 UI 线程并取 app.mu。若这里持锁调用 cancel：
	//   - Dispatcher 同步实现（测试、无头）→ 立刻死锁，停止按钮永久卡住；
	//   - Dispatcher 异步实现（postMain）→ 不死锁，但回调堆积在队列里，
	//     界面看起来「点了停止没反应」。
	// 两种表现用户都报过。
	app.mu.Lock()
	if !app.isStreamingLocked() {
		app.mu.Unlock()
		return
	}
	cancel := app.cancelForCurrentLocked()
	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	hasLocalQueue := len(app.queuedForCurrentLocked()) > 0
	// 只取消信号，不清运行态：执行协程的 defer 会走完整收尾
	// （落盘半轮、追加中断标记、清 activeAssist、续发队首）。
	// 提前清掉归属会让收尾时的 clearRunningTurnLocked 变成空操作，
	// 也会让界面在落盘完成前就显示「可编辑」。
	app.StatusMessage = "Stopped"
	app.mu.Unlock()

	// Stop 走 service：除了取消信号，还要暂停自动续发（原版 setAutoDrain(false)）。
	// 只有本端确实有排队项时才暂停：内核队列可能还有手机端的提交，
	// 那些项在桌面没有面板，暂停后用户找不到恢复入口。
	if app.Service != nil && sessionID != "" &&
		app.Service.StopTurnWithReason(sessionID, hasLocalQueue, agentsession.InterruptReasonDesktopStop) {
		return
	}
	if cancel != nil {
		cancel(errors.New(agentsession.InterruptReasonDesktopStop))
	}
}

// AppendMemoryRecall 记录本轮参考的记忆摘要（当前显示会话兼容入口）。
func (app *ChatApp) AppendMemoryRecall(items []types.RecalledMemoryItem) {
	app.AppendMemoryRecallFor("", items)
}

// AppendMemoryRecallFor 把本轮召回的记忆摘要写入指定会话的活跃 assistant 消息。
// sessionID 为空表示「当前显示会话」。
func (app *ChatApp) AppendMemoryRecallFor(sessionID string, items []types.RecalledMemoryItem) {
	if len(items) == 0 {
		return
	}
	app.withActiveAssistFor(sessionID, func(msg *ChatMessageItem) {
		appendMemoryRecall(msg, items)
	})
}

// AppendReasoningStream 实时追加接收到的深度思考 Token。
// 写入 parts（顺序真相），再刷新派生字段；见 message_parts.go。
//
// 这是「当前显示会话」的兼容入口；事件驱动的写入必须带 sessionID
// （见 AppendReasoningStreamFor）：多会话并行时只能按会话路由。
func (app *ChatApp) AppendReasoningStream(chunk string) {
	app.AppendReasoningStreamFor("", chunk)
}

// AppendReasoningStreamFor 把思考增量写入指定会话的活跃 assistant 消息。
// sessionID 为空表示「当前显示会话」。
func (app *ChatApp) AppendReasoningStreamFor(sessionID, chunk string) {
	app.withActiveAssistFor(sessionID, func(msg *ChatMessageItem) {
		appendReasoningDelta(msg, chunk)
	})
}

// AppendTextStream 实时追加接收到的流式文本 Token。
// 写入 parts（顺序真相），再同步派生字段；见 message_parts.go。
func (app *ChatApp) AppendTextStream(chunk string) {
	app.AppendTextStreamFor("", chunk)
}

// AppendTextStreamFor 把正文增量写入指定会话的活跃 assistant 消息。
// sessionID 为空表示「当前显示会话」。
func (app *ChatApp) AppendTextStreamFor(sessionID, chunk string) {
	app.withActiveAssistFor(sessionID, func(msg *ChatMessageItem) {
		appendTextDelta(msg, chunk)
	})
}

// AppendCitationsFor 把一步模型调用返回的引用角标挂到该会话正在生成的正文上。
//
// 与 AppendTextStreamFor 同一路由口径：按 sessionID 找 activeAssist，
// 多会话并行时不会把 A 会话的角标画到 B 上。
func (app *ChatApp) AppendCitationsFor(sessionID string, citations []types.Citation) {
	app.withActiveAssistFor(sessionID, func(msg *ChatMessageItem) {
		attachCitationsToTailText(msg, citations)
	})
}

// SetRetryingFor 在状态栏显示「正在重试 / 正在恢复」。
//
// 只对当前显示的会话生效：后台会话（伙伴派活、自动化）的重试不该盖掉
// 用户眼前这一轮的状态文案。这与 onSubmissionFinished 里 onScreen 的口径一致。
func (app *ChatApp) SetRetryingFor(sessionID string, p types.RetryingPayload) {
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()
		if app.CurrentSession == nil || app.CurrentSession.ID != sessionID {
			return
		}
		msg := locales.ChatRetryingModelRequest()
		if p.Kind == "stream_recovery" {
			msg = locales.ChatRecoveringModelStream()
		}
		if p.Attempt > 0 && p.MaxAttempts > 0 {
			msg += fmt.Sprintf("（%d/%d）", p.Attempt, p.MaxAttempts)
		}
		// 等待时长只在有意义时显示：429 的 Retry-After 可能长达几十秒，
		// 明确告诉用户在等多久，比一个静止的「重试中」更不焦虑。
		if p.WaitMs >= 1000 {
			msg += locales.ChatRetryInSeconds(int(p.WaitMs / 1000))
		}
		app.StatusMessage = msg
	})
}

// DiscardTurnTailFor 丢弃指定会话本轮尚未提交的流式尾巴。
//
// 断流恢复（stream.discarded）专用：内核即将从安全锚点重发同一个请求，
// 新流会从头开始吐。不先撕掉界面上已画出的半截，用户会看到
// 「断掉的前半段 + 重来的完整内容」拼在一起。
// 正文与思考各按内核统计的字符数倒摘，工具卡不受影响（半截工具调用从未结算）。
func (app *ChatApp) DiscardTurnTailFor(sessionID string, textChars, reasoningChars int) {
	if textChars <= 0 && reasoningChars <= 0 {
		return
	}
	app.withActiveAssistFor(sessionID, func(msg *ChatMessageItem) {
		discardTurnTail(msg, textChars, reasoningChars)
	})
}

// AppendModelStepFor 把一次模型调用的结算挂到该会话运行中的 assistant 消息上。
// 调用轨迹据此在 turn.finished 之前显示逐次 IN/OUT、模型与真实耗时。
func (app *ChatApp) AppendModelStepFor(sessionID string, step types.StepUsage) {
	app.withActiveAssistFor(sessionID, func(msg *ChatMessageItem) {
		msg.UsageSteps = append(msg.UsageSteps, step)
	})
}

// IsProjectExpanded 查询指定项目当前是否展开
func (app *ChatApp) IsProjectExpanded(name string) bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.ExpandedProjects == nil {
		return name == "ZCode"
	}
	return app.ExpandedProjects[name]
}

// IsProjectTasksShowAll 返回某项目节点下的任务列表是否已展开到全部
// （默认只显示前 sidebarTaskPreviewLimit 条）。
func (app *ChatApp) IsProjectTasksShowAll(id string) bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.ProjectTasksShowAll[id]
}

// SetProjectTasksShowAll 记录某项目任务列表的「显示更多 / 收起」。
// 仅内存态，不写盘：重启后回到默认预览条数。
func (app *ChatApp) SetProjectTasksShowAll(id string, showAll bool) {
	app.mu.Lock()
	if app.ProjectTasksShowAll == nil {
		app.ProjectTasksShowAll = make(map[string]bool)
	}
	app.ProjectTasksShowAll[id] = showAll
	app.mu.Unlock()
}

// GetProject 查询指定名称或 ID 的项目实体
func (app *ChatApp) GetProject(idOrName string) *ProjectItem {
	for _, p := range app.Projects {
		if p.ID == idOrName || p.Name == idOrName {
			return p
		}
	}
	return nil
}

// sessionMetaOf 把完整会话转换成列表用的轻量元数据（路径/项目解析复用同一套规则）。
func sessionMetaOf(s *session.Session) session.SessionMeta {
	if s == nil {
		return session.SessionMeta{}
	}
	return session.SessionMeta{
		ID:              s.ID,
		Title:           s.Title,
		WorkspacePath:   s.WorkspacePath,
		ProjectID:       s.ProjectID,
		GroupID:         s.GroupID,
		ParentSessionID: s.ParentSessionID,
		TaskType:        s.TaskType,
		ProjectRoot:     s.ProjectRoot,
		WorktreeRoot:    s.WorktreeRoot,
		Pinned:          s.Pinned,
		UpdatedAt:       s.UpdatedAt,
	}
}

// SetDraftProject 在草稿态切换归属项目（不落盘，提交时按新归属创建会话）。
func (app *ChatApp) SetDraftProject(projectID string) {
	app.mu.Lock()

	app.DraftProjectID = projectID
	if projectID == "" {
		app.DraftProjectName = ""
		app.DraftWorkspacePath = config.DefaultWorkspaceDir()
	} else if p := app.GetProject(projectID); p != nil {
		app.DraftProjectName = p.Name
		app.DraftWorkspacePath = p.Path
	}
	app.StatusMessage = locales.ChatDraftProjectSwitched(app.DraftProjectName)
	after := app.applyProjectExecutionLocked(projectID)
	app.mu.Unlock()

	for _, fn := range after {
		fn()
	}
}

// InvalidateSkillsCache 清空技能相关的 UI 快照缓存，促使下次渲染重新发现与装配
func (app *ChatApp) InvalidateSkillsCache() {
	if app == nil {
		return
	}
	app.skillsCacheValid = false
	app.cachedCustomSkills = nil
	app.cachedPluginCommands = nil
	app.cachedCustomCommands = nil
}

// OpenSettings 打开设置面板并初始化配置草稿
func (app *ChatApp) OpenSettings(section SettingsSectionID) {
	app.InvalidateSkillsCache()
	app.mu.Lock()
	defer app.mu.Unlock()

	app.pluginScopeMenuOpen = false
	if section == "" {
		// 默认进入常规设置（对齐快捷键 mod+, 与状态栏入口），仅定向入口才进入特定分区
		section = SettingsSectionGeneral
	}
	app.ActiveSettingsSection = section
	app.SettingsAddProviderOpen = false
	app.SettingsDraft = app.loadSettingsDraftLocked()
	// 个性化内容不在 config.json 里，每次打开设置都重新读一次文件；
	// 草稿仍在 ChatApp.Personalization，未被外部修改时由载入逻辑保留。
	app.personalizationReload = true
	// 主题文件会被用户手改：每次打开设置都重扫一遍，改动无需重启即可看到。
	app.reloadThemes()
	// 远程设备的网关地址输入框同理：每次打开都从 remote.json 重灌，
	// 丢弃上次未保存的编辑（见 syncRemoteGatewayDraft 的哨兵说明）。
	app.remoteGatewayDraftFor = gatewayDraftResync
	// Worktrees 列表是缓存：每次打开设置都重新扫描，避免刚创建/删除过的
	// worktree 在设置页里还是旧状态。
	app.WorktreeManagerLoaded = false
	app.SettingsOpen = true
}

// loadSettingsDraftLocked 从磁盘配置装配设置草稿（调用方需持有锁）
func (app *ChatApp) loadSettingsDraftLocked() SettingsDraft {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}

	// 档位以配置为准（与启动时的 syncPermissionModeFromConfig 同一来源）。
	permission := normalizePermissionMode(cfg.Permission.Mode)

	return SettingsFromConfig(cfg, app.resolveCurrentWorkspaceRoot(), permission)
}

// ReloadSettingsDraft 重新从磁盘读回配置，丢弃未保存的编辑
func (app *ChatApp) ReloadSettingsDraft() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SettingsDraft = app.loadSettingsDraftLocked()
	app.SettingsAddProviderOpen = false
	app.StatusMessage = locales.ChatConfigReloaded()
}

// CloseSettings 关闭设置面板
func (app *ChatApp) CloseSettings() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SettingsOpen = false
	// 测试麦克风是「设置页里的临时动作」：页面关掉就必须释放设备，
	// 否则麦克风会在后台一直开着、界面上却没有任何指示。
	app.stopVoiceMicTestLocked()
}

// TestModelConnection 在后台测试当前草稿中的模型握手与网络连接
// TestModelConnection 在后台测试单个模型的连接。
//
// providerID / modelID 为草稿里的组合；同一模型可以重复点，正在测时直接返回。
// 状态写进 SettingsDraft.TestingModels / ModelTestResults，由模型卡片读取渲染。
//
// 为什么不再沿用 `IsTestingConnection` 单布尔：测试入口下放到每一行之后，
// 多行可以同时测，单布尔会让「A 测完」把「B 还在测」的状态一起清掉。
func (app *ChatApp) TestModelConnection(providerID, modelID string) {
	app.mu.Lock()
	key := modelTestKey(providerID, modelID)
	if app.SettingsDraft.TestingModels == nil {
		app.SettingsDraft.TestingModels = map[string]bool{}
	}
	if app.SettingsDraft.TestingModels[key] {
		app.mu.Unlock()
		return
	}

	draftCfg, ok := app.draftModelConfigForLocked(providerID, modelID)
	if !ok {
		app.mu.Unlock()
		app.toast(feedback.ToastWarning, locales.ChatCannotTestConnection(), locales.ChatModelNotInDraft())
		return
	}
	// 没有 API Key 时 NewProvider 会退回本地引导实现（不发起网络请求），
	// 直接测试会假成功，这里显式拦截。
	isLocal := strings.Contains(draftCfg.BaseURL, "localhost") || strings.Contains(draftCfg.BaseURL, "127.0.0.1")
	if strings.TrimSpace(draftCfg.APIKey) == "" && !isLocal {
		app.mu.Unlock()
		app.toast(feedback.ToastWarning, locales.ChatCannotTestConnection(), locales.ChatProviderMissingAPIKey())
		return
	}

	// 纯图片模型没有对话接口，拿 Chat 探测只会得到一个误导性的失败。
	// 直接提示用户改用提示词验证，避免"连接测试失败"被误判成密钥/地址错误。
	if draftCfg.ImageGeneration {
		app.mu.Unlock()
		app.toast(feedback.ToastWarning, locales.ChatImageOnlyModel(), locales.ChatImageOnlyModelDetail())
		return
	}

	app.SettingsDraft.TestingModels[key] = true
	delete(app.SettingsDraft.ModelTestResults, key)
	app.mu.Unlock()

	go func() {
		start := time.Now()
		testClient := model.NewProvider(draftCfg, nil)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		testMsgs := []types.ModelMessage{
			{
				Role: types.RoleUser,
				Content: types.ModelMessageContent{
					IsText: true,
					Text:   "Hello! Reply with 'OK' if you can read this.",
				},
			},
		}

		resp, err := testClient.Chat(ctx, testMsgs, nil)
		elapsed := time.Since(start).Milliseconds()

		app.Dispatcher(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			if app.SettingsDraft.ModelTestResults == nil {
				app.SettingsDraft.ModelTestResults = map[string]ModelTestResult{}
			}
			delete(app.SettingsDraft.TestingModels, key)
			if err != nil {
				app.SettingsDraft.ModelTestResults[key] = ModelTestResult{
					Success: false,
					Message: fmt.Sprintf("%dms · %v", elapsed, err),
				}
				return
			}
			replySnippet := strings.TrimSpace(resp.Text)
			if len(replySnippet) > 30 {
				replySnippet = replySnippet[:30] + "..."
			}
			if replySnippet == "" && resp.Reasoning != "" {
				replySnippet = "Thinking..."
			}
			app.SettingsDraft.ModelTestResults[key] = ModelTestResult{
				Success: true,
				Message: fmt.Sprintf("%dms · %s", elapsed, replySnippet),
			}
		})
	}()
}

// draftModelConfigForLocked 按 provider/model ID 取草稿里的运行时配置。
//
// 与 draftModelConfigLocked 的差别：那个读「当前选中的」模型（用于旧的单按钮
// 测试），这个读调用方指定的组合（用于逐行测试）。测试用的 MaxTokens 取小值，
// 探测只需一个 token 就能证明连通。
func (app *ChatApp) draftModelConfigForLocked(providerID, modelID string) (config.ModelConfig, bool) {
	p := app.SettingsDraft.ProviderByID(providerID)
	if p == nil {
		return config.ModelConfig{}, false
	}
	m, ok := p.ModelByID(modelID)
	if !ok {
		return config.ModelConfig{}, false
	}
	return config.ModelConfig{
		BaseURL:             strings.TrimSpace(p.BaseURL),
		APIKey:              strings.TrimSpace(p.APIKey),
		Protocol:            p.Protocol,
		ModelName:           m.ID,
		Temperature:         0.1,
		MaxTokens:           64,
		ContextWindow:       m.ContextWindow,
		MaxOutputTokens:     m.MaxOutputTokens,
		SupportsVision:      m.SupportsVision,
		SupportsImageOutput: m.SupportsImageOutput,
		ImageGeneration:     m.ImageGeneration,
		SupportsTools:       m.SupportsTools,
		ReasoningLevels:     m.ReasoningLevels,
		ReasoningLevel:      app.SettingsDraft.Selection.ReasoningLevel,
		ReasoningMap:        m.ReasoningMap,
	}, true
}

// clearProtocolProbeState 清掉协议探测的提示与建议。
//
// 切换供应商 / 新增供应商时必须清：探测结果是「这个地址支持什么」，
// 换了地址还留着旧建议，用户会按上一条地址的结论去改新地址。
func (app *ChatApp) clearProtocolProbeState() {
	app.SettingsDraft.ProtocolProbeMessage = ""
	app.SettingsDraft.ProtocolProbeSuggest = ""
}

// ProbeProviderProtocol 探测当前供应商地址支持的接口协议。
//
// 结果不自动写入配置：命中后在界面上给出「检测到 X，是否切换？」的确认条，
// 由用户点确认才改 protocol。理由见 SettingsDraft.ProtocolProbeSuggest 的注释。
func (app *ChatApp) ProbeProviderProtocol(providerID string) {
	app.mu.Lock()
	if app.SettingsDraft.IsProbingProtocol {
		app.mu.Unlock()
		return
	}
	p := app.SettingsDraft.ProviderByID(providerID)
	if p == nil {
		app.mu.Unlock()
		return
	}
	baseURL := strings.TrimSpace(p.BaseURL)
	apiKey := strings.TrimSpace(p.APIKey)
	// 模型 ID 只用于探测请求的 model 字段：多数中转不校验它，
	// 但个别会（返回 404 model_not_found），所以优先用第一个已配置模型。
	modelID := ""
	if enabled := p.EnabledModels(); len(enabled) > 0 {
		modelID = enabled[0].ID
	} else if len(p.Models) > 0 {
		modelID = p.Models[0].ID
	}

	app.SettingsDraft.IsProbingProtocol = true
	app.SettingsDraft.ProtocolProbeMessage = ""
	app.SettingsDraft.ProtocolProbeSuggest = ""
	app.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		result := model.ProbeProtocol(ctx, baseURL, apiKey, modelID)
		summary := result.ProbeSummary()

		app.Dispatcher(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			app.SettingsDraft.IsProbingProtocol = false
			app.SettingsDraft.ProtocolProbeMessage = summary
			// 命中的协议与当前设置不同才提示切换；相同则只报「已验证」。
			if result.Protocol != "" && config.NormalizeProtocol(p.Protocol) != result.Protocol {
				app.SettingsDraft.ProtocolProbeSuggest = result.Protocol
			}
		})
	}()
}

// ApplyProbedProtocol 采纳探测结果，把当前供应商的协议改成探测命中的值。
func (app *ChatApp) ApplyProbedProtocol(providerID string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	p := app.SettingsDraft.ProviderByID(providerID)
	if p == nil || app.SettingsDraft.ProtocolProbeSuggest == "" {
		return
	}
	p.Protocol = app.SettingsDraft.ProtocolProbeSuggest
	app.SettingsDraft.ProtocolProbeSuggest = ""
}

// SaveSettings 将草稿持久化写入配置文件并动态热更新运行时
func (app *ChatApp) SaveSettings() {
	app.mu.Lock()
	defer app.mu.Unlock()

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}

	cfg.Providers = append([]config.ProviderConfig(nil), app.SettingsDraft.Providers...)
	cfg.Selection = app.SettingsDraft.Selection
	// 设置页保存是「全局默认 + 当前会话」的显式修改。只写全局配置时，
	// 当前会话记录仍指向旧模型，下一轮 prepareRunner 会按会话旧值把 Runner
	// 切回去（UI 显示新模型、实际请求仍是旧模型）。这里同步会话与项目偏好，
	// 但不触碰其他会话：它们各自保留自己的模型记忆。
	// 先只做校验，写盘成功后才改会话/项目，避免保存失败留下悬空选择。
	_, _ = app.validateSelectionLocked(cfg)
	// 外观偏好与模型配置一起原子写盘；SaveConfig 内部会 Normalize。
	cfg.Appearance = app.SettingsDraft.Appearance
	if app.SettingsDraft.Shortcuts != nil {
		cfg.Shortcuts = config.NormalizeShortcuts(app.SettingsDraft.Shortcuts)
	}
	if app.SettingsDraft.MCPServers != nil {
		cfg.MCPServers = make(map[string]config.MCPServerConfig, len(app.SettingsDraft.MCPServers))
		for k, v := range app.SettingsDraft.MCPServers {
			cfg.MCPServers[k] = v
		}
	}
	cfg.WebSearch = app.SettingsDraft.WebSearch
	cfg.WebSearch.Normalize()
	cfg.WebFetch = app.SettingsDraft.WebFetch
	cfg.WebFetch.Normalize()

	if err := config.SaveConfig(cfg); err != nil {
		app.SettingsDraft.SaveResultMessage = locales.ChatSaveFailedDetail(err.Error())
		app.toast(feedback.ToastError, locales.ChatSaveFailed(), err.Error())
		return
	}
	// SaveConfig 已按 EnsureProviders/ResolveSelection 收敛了选择，
	// 这里以落盘后的 cfg.Selection 为准同步会话，不能再用保存前的草稿值覆盖。
	app.commitSelectionToContextLocked(cfg)
	// 保存成功后立刻投影到当前界面（主题/字号/快捷键下一帧生效）。
	app.Appearance = cfg.Appearance
	app.Shortcuts = cfg.Shortcuts

	// 动态更新 TurnLoop 模型客户端：先本地热替换，保证无宿主回调时也立即生效；
	// 再通知 Runtime，由它同步记忆召回/提炼客户端与上下文预算。
	if app.Runner != nil {
		// 父轮正文走 ctx 里的 TurnSink，与客户端实例无关；但子代理的 scoped 通道
		// 必须挂在客户端上。UI 不知道 subagent.Manager，所以由宿主注入工厂。
		// 没有工厂时（无头测试）退回一个只有 scoped 通道为空的客户端：
		// 父轮正文仍正常，子代理流被丢弃——不会污染主对话，只是看不到进度。
		var client loop.ModelClient
		if app.ModelClientFactory != nil {
			client = app.ModelClientFactory(cfg.Model)
		} else {
			client = model.NewProvider(cfg.Model, nil)
		}
		app.Runner.SetModel(client)
		// 身份与客户端成对更新：用量统计按步骤记录模型归属，缺身份就归不了档。
		app.Runner.SetModelInfo(cfg.Selection.ProviderID, cfg.Selection.ModelID)
		SetModelFingerprint(app.Runner, cfg.Model)
		SetModelFollowsGlobal(app.Runner, false)
		SetModelReasoningLevel(app.Runner, cfg.Selection.ReasoningLevel)
		agentsession.SetBudgetForModel(app.Runner, cfg, cfg.Model)
	}
	if app.OnModelConfigUpdated != nil {
		app.OnModelConfigUpdated(cfg.Model)
	}
	if app.OnWebSearchConfigUpdated != nil {
		app.OnWebSearchConfigUpdated(cfg.WebSearch)
	}
	if app.OnWebFetchConfigUpdated != nil {
		app.OnWebFetchConfigUpdated(cfg.WebFetch)
	}

	app.applySelectionToState(cfg, cfg.Selection.ProviderID, cfg.Selection.ModelID, cfg.Selection.ReasoningLevel)
	app.StatusMessage = locales.ChatModelUpdated(cfg.Selection.ModelID)
	app.SettingsDraft.SaveResultMessage = locales.ChatSavedAndApplied()
	app.toast(feedback.ToastSuccess, locales.ChatSettingsSaved(),
		locales.ChatSettingsSavedDetail())
}

// SaveAppearance 持久化外观配置并即时同步到当前界面。
//
// 顺序与 SetMemoryEnabled 一致：先读盘上最新配置（只改 appearance 段，避免覆盖供应商/密钥），
// 写盘成功后同步到 app.Appearance 与草稿，保证关闭设置面板返回工作区后不会回退。
func (app *ChatApp) SaveAppearance(appr config.AppearanceConfig) {
	app.mu.Lock()
	defer app.mu.Unlock()

	appr.Normalize()
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	cfg.Appearance = appr
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.ChatSaveAppearanceFailed(), err.Error())
		return
	}
	app.Appearance = cfg.Appearance
	app.SettingsDraft.Appearance = cfg.Appearance
}

// SetMemoryEnabled 持久化记忆总开关并热应用到运行时。
//
// 顺序与设置页其它保存一致：先读盘上最新配置（只改 memory 段，避免覆盖供应商/密钥），
// 写盘成功后才更新 UI 事实并通知宿主；失败时三者都保持原状，不出现
// 「界面显示已关闭、运行时仍在召回」的分裂状态。
func (app *ChatApp) SetMemoryEnabled(enabled bool) {
	app.mu.Lock()
	defer app.mu.Unlock()

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	cfg.Memory.Enabled = &enabled
	if err := config.SaveConfig(cfg); err != nil {
		app.SettingsDraft.MemoryManager.Notice = locales.ChatSaveMemoryToggleFailedDetail(err.Error())
		app.toast(feedback.ToastError, locales.ChatSaveMemoryToggleFailed(), err.Error())
		return
	}

	app.MemoryEnabled = enabled
	app.SettingsDraft.MemoryManager.Notice = ""
	// 开关状态变了，浏览目录需要按新状态重新加载（关闭时清空，开启时重扫）。
	app.SettingsDraft.MemoryManager.Loaded = false
	app.SettingsDraft.MemoryManager.Catalog = nil
	if app.OnMemoryEnabledChanged != nil {
		app.OnMemoryEnabledChanged(enabled)
	}

	if enabled {
		app.toast(feedback.ToastSuccess, locales.ChatMemoryEnabled(), locales.ChatMemoryEnabledDetail())
	} else {
		app.toast(feedback.ToastWarning, locales.ChatMemoryDisabled(), locales.ChatMemoryDisabledDetail())
	}
}

// draftModelConfigLocked 用草稿里选中的供应商 + 模型拼出运行时配置（调用方需持有锁）
func (app *ChatApp) draftModelConfigLocked() (config.ModelConfig, bool) {
	p := app.SettingsDraft.ActiveProvider()
	if p == nil {
		return config.ModelConfig{}, false
	}
	model, hasModel := app.SettingsDraft.ActiveModel()
	if !hasModel {
		return config.ModelConfig{}, false
	}
	return config.ModelConfig{
		BaseURL:         strings.TrimSpace(p.BaseURL),
		APIKey:          strings.TrimSpace(p.APIKey),
		Protocol:        p.Protocol,
		ModelName:       model.ID,
		Temperature:     0.1,
		MaxTokens:       64,
		ContextWindow:   model.ContextWindow,
		MaxOutputTokens: model.MaxOutputTokens,
		SupportsVision:  model.SupportsVision,
		SupportsTools:   model.SupportsTools,
		ReasoningLevels: model.ReasoningLevels,
		ReasoningLevel:  app.SettingsDraft.Selection.ReasoningLevel,
	}, true
}

// AddProviderFromPreset 把内置预设加入草稿供应商列表并选中
func (app *ChatApp) AddProviderFromPreset(presetID string) {
	app.mu.Lock()
	defer app.mu.Unlock()

	p, ok := app.SettingsDraft.ProviderByID(presetID), false
	if p != nil {
		// 已存在：直接选中，不重复添加
		ok = true
	}
	if !ok {
		preset, found := config.BuiltinPresetByID(presetID)
		if !found {
			return
		}
		app.SettingsDraft.Providers = append(app.SettingsDraft.Providers,
			config.ProviderFromPreset(preset))
	}
	app.SettingsDraft.SelectProvider(presetID)
	app.SettingsAddProviderOpen = false
	app.clearProtocolProbeState()
	app.SettingsDraft.SaveResultMessage = ""
}

// ToggleProviderEnabled 开关某个供应商（关闭后不出现在聊天页模型菜单）
func (app *ChatApp) ToggleProviderEnabled(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	p := app.SettingsDraft.ProviderByID(id)
	if p == nil {
		return
	}
	p.Disabled = !p.Disabled
	app.SettingsDraft.FetchResultMessage = ""
	if !p.Disabled && len(p.Models) > 0 && app.SettingsDraft.Selection.ProviderID == "" {
		app.SettingsDraft.SelectProvider(id)
	} else if p.Disabled && app.SettingsDraft.Selection.ProviderID == id {
		// 当前选中的供应商被停用：自动回落到第一个可用且就绪的供应商
		app.SettingsDraft.Selection = config.Selection{}
		for _, other := range app.SettingsDraft.Providers {
			if !other.Disabled && other.Ready() && len(other.EnabledModels()) > 0 {
				app.SettingsDraft.Selection = config.Selection{
					ProviderID: other.ID,
					ModelID:    other.EnabledModels()[0].ID,
				}
				break
			}
		}
		if app.SettingsDraft.Selection.ProviderID == "" {
			for _, other := range app.SettingsDraft.Providers {
				if !other.Disabled && len(other.EnabledModels()) > 0 {
					app.SettingsDraft.Selection = config.Selection{
						ProviderID: other.ID,
						ModelID:    other.EnabledModels()[0].ID,
					}
					break
				}
			}
		}
	}
}

// ToggleModelEnabled 开关单个模型（关闭后不参与模型选择与菜单展示）
func (app *ChatApp) ToggleModelEnabled(providerID, modelID string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	p := app.SettingsDraft.ProviderByID(providerID)
	if p == nil {
		return
	}
	for i := range p.Models {
		if p.Models[i].ID != modelID {
			continue
		}
		p.Models[i].Disabled = !p.Models[i].Disabled
		// 被关掉的正好是当前选择：回落到第一个可用模型
		if p.Models[i].Disabled && app.SettingsDraft.Selection.ModelID == modelID {
			app.SettingsDraft.Selection.ModelID = ""
			if enabled := p.EnabledModels(); len(enabled) > 0 {
				app.SettingsDraft.Selection.ModelID = enabled[0].ID
			}
		}
		return
	}
}

// SettingsFetchState 读取当前模型拉取状态（供测试与外部观察使用，避免直接读未加锁字段）
func (app *ChatApp) SettingsFetchState() (loading bool, success bool, message string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.SettingsDraft.IsFetchingModels, app.SettingsDraft.FetchSuccess, app.SettingsDraft.FetchResultMessage
}

// FetchProviderModels 在线拉取供应商的模型列表，并以远端目录为准全量对齐草稿。
// 已存在的模型保留原有元数据（上下文/输出/视觉/思考档位），新增项按远端顺序插入，
// 远端已下架的条目从本地移除。
func (app *ChatApp) FetchProviderModels(providerID string) {
	app.mu.Lock()
	if app.SettingsDraft.IsFetchingModels {
		app.mu.Unlock()
		return
	}
	p := app.SettingsDraft.ProviderByID(providerID)
	if p == nil {
		app.mu.Unlock()
		return
	}
	app.SettingsDraft.IsFetchingModels = true
	app.SettingsDraft.FetchSuccess = false
	app.SettingsDraft.FetchResultMessage = locales.ChatFetchingModels()

	cfg := config.ModelConfig{
		BaseURL:  strings.TrimSpace(p.BaseURL),
		APIKey:   strings.TrimSpace(p.APIKey),
		Protocol: p.Protocol,
	}
	app.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		remote, err := model.ListRemoteModels(ctx, cfg)

		app.Dispatcher(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			app.SettingsDraft.IsFetchingModels = false

			if err != nil {
				app.SettingsDraft.FetchSuccess = false
				app.SettingsDraft.FetchResultMessage = locales.ChatFetchModelsFailedDetail(err.Error())
				app.toast(feedback.ToastError, locales.ChatFetchModelsFailed(), err.Error())
				return
			}
			p := app.SettingsDraft.ProviderByID(providerID)
			if p == nil {
				return
			}

			// 远端目录是权威来源：按远端顺序重建模型清单。已存在的模型沿用本地
			// 元数据（不覆盖用户手改的值），新模型按远端顺序插入，本地独有的条目
			// 视为上游已下架并移除。
			remoteSeen := make(map[string]bool, len(remote))
			next := make([]config.ModelSpec, 0, len(remote))
			added, enriched := 0, 0
			for _, remote := range remote {
				remoteSeen[remote.ID] = true
				if local, ok := p.ModelByID(remote.ID); ok {
					// 已存在的模型：只补本地还空着的字段，不覆盖用户手改过的值。
					if fillMissingModelMeta(p.ID, &local, remote) {
						enriched++
					}
					next = append(next, local)
					continue
				}
				// 新增模型：远端没给档位时用目录/规则补全，避免「刚拉进来就是空档位」。
				// 这一步必须在这里做，而不是等下次加载配置——用户点完「获取模型列表」
				// 就想立刻看到档位，重启才算补全等于没补。
				config.EnrichModelReasoning(p.ID, &remote)
				next = append(next, remote)
				added++
			}
			// 嵌入模型不随远端目录增删：网关的 /models 未必列出它们（部分端点
			// 不认 kind 过滤），而嵌入模型是用户手工标记/探测出来的长期配置。
			// 把它们留在列表尾部，否则每次「获取列表」都会把知识库依赖的嵌入
			// 模型删掉，表现为「配置好的嵌入模型突然消失」。
			removed := 0
			keptEmbedding := 0
			for _, m := range p.Models {
				if remoteSeen[m.ID] {
					continue
				}
				// 嵌入/语音模型不随远端目录增删：网关的 /models 常常不列它们，
				// 删掉会让知识库嵌入或语音入口莫名失效。
				if !m.IsChatModel() {
					next = append(next, m)
					keptEmbedding++
					continue
				}
				removed++
			}
			p.Models = next

			// 选择可能指向已被移除的模型，或档位集合已随远端变化（例如历史只存了
			// high，远端改成 low/high/max 且用户原来选的是被折叠前的 max）。
			// 前者回落到第一个模型，后者统一走 ClampReasoningLevel：它会在档位
			// 失效时回落到最接近中档的值，而不是静默拉满到最高档。
			if app.SettingsDraft.Selection.ProviderID == p.ID {
				if m, ok := p.ModelByID(app.SettingsDraft.Selection.ModelID); !ok || !m.IsChatModel() {
					app.SettingsDraft.Selection.ModelID = ""
					if enabled := p.EnabledModels(); len(enabled) > 0 {
						app.SettingsDraft.Selection.ModelID = enabled[0].ID
					}
				}
				if m, ok := p.ModelByID(app.SettingsDraft.Selection.ModelID); ok &&
					len(m.ReasoningLevels) > 0 {
					app.SettingsDraft.Selection.ReasoningLevel = config.ClampReasoningLevel(
						m.ReasoningLevels, app.SettingsDraft.Selection.ReasoningLevel)
				}
			}
			app.SettingsDraft.FetchSuccess = true
			msg := locales.ChatFetchModelsSuccess(len(remote), added)
			if removed > 0 {
				msg += locales.ChatFetchModelsRemoved(removed)
			}
			if enriched > 0 {
				msg += locales.ChatFetchModelsEnriched(enriched)
			}
			if keptEmbedding > 0 {
				msg += locales.ChatFetchModelsKeptEmbedding(keptEmbedding)
			}
			if missing := missingModelMetaCount(p.Models); missing > 0 {
				msg += locales.ChatFetchModelsMissingMeta(missing)
			}
			app.SettingsDraft.FetchResultMessage = msg
			app.toast(feedback.ToastSuccess, locales.ChatFetchModelsSuccessTitle(), msg)
		})
	}()
}

// AddCustomProvider 新建一个空白的自定义供应商（兼容 OneAPI / NewAPI / OpenRouter 中转）
func (app *ChatApp) AddCustomProvider() {
	app.mu.Lock()
	defer app.mu.Unlock()

	idx := 1
	for {
		id := fmt.Sprintf("custom-%d", idx)
		if app.SettingsDraft.ProviderByID(id) == nil {
			break
		}
		idx++
	}
	// 名称不再一律叫「自定义供应商」：多个自定义供应商时在左栏完全分不出来。
	// 用序号给出可区分的默认名，用户在详情页可以随时改成真实服务名
	// （OneAPI / NewAPI / OpenRouter 中转等）。
	name := locales.ChatCustomProvider()
	if idx > 1 {
		name = locales.ChatCustomProviderNumbered(idx)
	}
	provider := config.ProviderConfig{
		ID:       fmt.Sprintf("custom-%d", idx),
		Name:     name,
		Logo:     "custom",
		Protocol: "openai",
		Models:   nil,
	}
	app.SettingsDraft.Providers = append(app.SettingsDraft.Providers, provider)
	app.SettingsDraft.SelectedProviderID = provider.ID
	app.SettingsDraft.Selection = config.Selection{ProviderID: provider.ID}
	app.SettingsAddProviderOpen = false
	app.clearProtocolProbeState()
	app.SettingsDraft.SaveResultMessage = ""
}

// RemoveDraftProvider 从草稿里删除/禁用供应商
func (app *ChatApp) RemoveDraftProvider(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	for i := range app.SettingsDraft.Providers {
		if app.SettingsDraft.Providers[i].ID != id {
			continue
		}
		if app.SettingsDraft.Providers[i].Builtin {
			app.SettingsDraft.Providers[i].Disabled = true
			app.SettingsDraft.Providers[i].APIKey = ""
		} else {
			app.SettingsDraft.Providers = append(app.SettingsDraft.Providers[:i], app.SettingsDraft.Providers[i+1:]...)
		}
		break
	}
	if app.SettingsDraft.SelectedProviderID == id {
		app.SettingsDraft.SelectedProviderID = ""
		app.SettingsDraft.Selection.ProviderID = ""
		app.SettingsDraft.Selection.ModelID = ""
	}
}

// SelectDraftModel 在当前供应商内切换模型
func (app *ChatApp) SelectDraftModel(providerID, modelID string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	// 嵌入/语音模型不是对话模型：即便调用方误点，也不能被设为当前选择。
	if p := app.SettingsDraft.ProviderByID(providerID); p != nil {
		if m, ok := p.ModelByID(modelID); ok && !m.IsChatModel() {
			return
		}
	}
	app.SettingsDraft.Selection.ProviderID = providerID
	app.SettingsDraft.Selection.ModelID = modelID
	if p := app.SettingsDraft.ProviderByID(providerID); p != nil {
		if m, ok := p.ModelByID(modelID); ok {
			app.SettingsDraft.Selection.ReasoningLevel = config.ClampReasoningLevel(
				m.ReasoningLevels, app.SettingsDraft.Selection.ReasoningLevel)
		}
	}
	app.SettingsDraft.SelectedProviderID = providerID
	app.clearProtocolProbeState()
	app.SettingsDraft.SaveResultMessage = ""
}

// OpenModelDialog 打开新增/编辑模型弹窗
func (app *ChatApp) OpenModelDialog(providerID, editingModelID string) {
	app.mu.Lock()
	defer app.mu.Unlock()

	draft := SettingsModelDraft{Open: true, Provider: providerID, Editing: editingModelID,
		Tools: true, Context: 131072, Output: 8192,
		// EditingLevelIndex 的零值是 0，会误判成「正在编辑第一个档位」；
		// 必须显式置为「不在编辑」。
		EditingLevelIndex: levelEditNone}
	if p := app.SettingsDraft.ProviderByID(providerID); p != nil && editingModelID != "" {
		if m, ok := p.ModelByID(editingModelID); ok {
			draft.ID = m.ID
			draft.Name = m.Name
			draft.Context = m.ContextWindow
			draft.Output = m.MaxOutputTokens
			draft.Vision = m.SupportsVision
			draft.ImageOutput = m.SupportsImageOutput
			draft.ImageGeneration = m.ImageGeneration
			draft.Tools = m.SupportsTools
			draft.Embedding = m.IsEmbedding()
			draft.Transcription = m.IsTranscription()
			draft.Reasoning = len(m.ReasoningLevels) > 0
			draft.ReasoningLevels = append([]string(nil), m.ReasoningLevels...)
			draft.editingLevels = append([]string(nil), m.ReasoningLevels...)
			draft.ReasoningSource = m.ReasoningSource
			draft.ReasoningMode = m.ReasoningMode
			draft.ReasoningMap = m.ReasoningMap
			draft.CustomHeaders = append([]config.CustomHeader(nil), m.CustomHeaders...)
			draft.CustomBody = append([]config.CustomBody(nil), m.CustomBody...)
			for _, item := range m.CustomBody {
				draft.BodyDraft = append(draft.BodyDraft, string(item.Value))
			}
			draft.BuiltinTools = append([]string(nil), m.BuiltinTools...)
		}
	}
	// 浮点镜像必须在这里初始化：InputNumber 直接绑定它，
	// 不投影的话打开弹窗会显示 0 而不是已有的上下文/输出上限。
	draft.syncModelDialogNumbers()
	app.SettingsDraft.ModelDialog = draft
}

// CloseModelDialog 关闭模型编辑弹窗
func (app *ChatApp) CloseModelDialog() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SettingsDraft.ModelDialog = SettingsModelDraft{}
}

// CommitModelDialog 校验并写入模型目录
func (app *ChatApp) CommitModelDialog() {
	app.mu.Lock()
	defer app.mu.Unlock()

	d := &app.SettingsDraft.ModelDialog
	// 先把 InputNumber 的浮点镜像写回 int 字段，后续校验与落盘都读 Context/Output。
	d.commitModelDialogNumbers()
	p := app.SettingsDraft.ProviderByID(d.Provider)
	if p == nil {
		d.Error = locales.ChatProviderNotFound()
		return
	}
	id := strings.TrimSpace(d.ID)
	if id == "" {
		d.Error = locales.ChatModelIDRequired()
		return
	}
	if d.Context < 0 || d.Output < 0 {
		d.Error = locales.ChatModelLimitsNegative()
		return
	}

	spec := config.ModelSpec{
		ID:                  id,
		Name:                strings.TrimSpace(d.Name),
		ContextWindow:       d.Context,
		MaxOutputTokens:     d.Output,
		SupportsVision:      d.Vision,
		SupportsImageOutput: d.ImageOutput,
		ImageGeneration:     d.ImageGeneration,
		SupportsTools:       d.Tools,
		ReasoningMap:        d.ReasoningMap,
		CustomHeaders:       config.ValidCustomHeaders(d.CustomHeaders),
		CustomBody:          config.ValidCustomBody(d.CustomBody),
		BuiltinTools:        append([]string(nil), d.BuiltinTools...),
	}
	// 用途三选一：对话（空）/ 嵌入 / 语音转写。两个勾选互斥，
	// 若旧状态里同时为真，以嵌入优先（知识库对维度更敏感，误判代价更大）。
	if d.Embedding {
		spec.Kind = config.ModelKindEmbedding
	} else if d.Transcription {
		spec.Kind = config.ModelKindTranscription
	}
	// 档位列表是唯一事实：勾选框与 chip 列表绑定，清空所有 chip 才是「不支持」。
	//
	// 不再把「勾选框未勾」直接当成 nil：旧实现在编辑模型时取消勾选会把磁盘上
	// 真实声明的档位整段抹掉（比如四档模型被改成不可调档），而用户往往只是想
	// 临时关掉。现在只有 chip 真的空了才写 nil，否则以列表为准。
	spec.ReasoningLevels = config.MergeReasoningLevels(d.ReasoningLevels)
	// 形态与来源只在「档位真的变了」时重算/改写：
	//   - 用户只改了名字或上下文时，来源仍应是 catalog/rule/provider，
	//     否则一次无关保存就会把「来自 models.dev」洗成「手动」；
	//   - 档位变了则旧形态可能与新列表矛盾（列表变成 none/enabled 而形态还是
	//     levels），必须按新列表重算，并把来源归为 manual（这组值不再代表
	//     目录或供应商结论）。
	if len(spec.ReasoningLevels) > 0 && levelsDiffer(d.ReasoningLevels, d.EditingLevelsSnapshot()) {
		spec.ReasoningMode = config.EffectiveReasoningMode(config.ModelSpec{
			ReasoningLevels: spec.ReasoningLevels,
		})
		spec.ReasoningSource = config.ReasoningSourceManual
	} else {
		// 档位没变：沿用原形态，只在形态缺失时按档位回推。
		spec.ReasoningMode = d.ReasoningMode
		spec.ReasoningSource = d.ReasoningSource
		if spec.ReasoningMode == "" && len(spec.ReasoningLevels) > 0 {
			spec.ReasoningMode = config.EffectiveReasoningMode(spec)
		}
	}

	if d.Editing != "" {
		for i := range p.Models {
			if p.Models[i].ID == d.Editing {
				p.Models[i] = spec
				app.SettingsDraft.ModelDialog = SettingsModelDraft{}
				// 嵌入/语音模型不能成为对话选择：编到这类模型上时保持原选择不变。
				if spec.IsChatModel() {
					app.SettingsDraft.Selection.ProviderID = p.ID
					app.SettingsDraft.Selection.ModelID = spec.ID
					app.SettingsDraft.Selection.ReasoningLevel = config.ClampReasoningLevel(
						spec.ReasoningLevels, app.SettingsDraft.Selection.ReasoningLevel)
				}
				return
			}
		}
	}
	// 新增：同 ID 视为覆盖
	if _, exists := p.ModelByID(id); exists {
		for i := range p.Models {
			if p.Models[i].ID == id {
				p.Models[i] = spec
			}
		}
	} else {
		p.Models = append(p.Models, spec)
	}
	app.SettingsDraft.ModelDialog = SettingsModelDraft{}
	if !spec.IsChatModel() {
		// 嵌入/语音模型只进目录，不抢占对话选择。
		return
	}
	app.SettingsDraft.Selection.ProviderID = p.ID
	app.SettingsDraft.Selection.ModelID = spec.ID
	app.SettingsDraft.Selection.ReasoningLevel = config.ClampReasoningLevel(
		spec.ReasoningLevels, app.SettingsDraft.Selection.ReasoningLevel)
}

// DeleteDraftModel 从供应商目录里删除模型
func (app *ChatApp) DeleteDraftModel(providerID, modelID string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	p := app.SettingsDraft.ProviderByID(providerID)
	if p == nil {
		return
	}
	for i := range p.Models {
		if p.Models[i].ID == modelID {
			p.Models = append(p.Models[:i], p.Models[i+1:]...)
			break
		}
	}
	if app.SettingsDraft.Selection.ProviderID == providerID && app.SettingsDraft.Selection.ModelID == modelID {
		app.SettingsDraft.Selection.ModelID = ""
		if enabled := p.EnabledModels(); len(enabled) > 0 {
			app.SettingsDraft.Selection.ModelID = enabled[0].ID
		}
	}
}

// RefreshMenuProviders 重新读取供应商目录，供聊天页模型菜单使用
func (app *ChatApp) RefreshMenuProviders() {
	cfg, err := config.LoadConfig()
	if err != nil {
		return
	}
	app.MenuProviders = cfg.Providers
	app.modelMenuLoaded = true
}

// ApplyModelSelection 聊天页直接切换模型/思考档位：写盘 + 热替换运行时客户端
func (app *ChatApp) ApplyModelSelection(providerID, modelID, reasoningLevel string) {
	app.applyModelSelectionForTarget("", providerID, modelID, reasoningLevel)
}

// applyModelSelectionForTarget 应用模型/思考档位选择：targetSessionID 为空时作用于主会话原逻辑，
// 非空时只写该辅助对话 child 会话（供侧栏模型弹层回调闭包捕获，绝不依赖事件派发时机读取临时状态）。
func (app *ChatApp) applyModelSelectionForTarget(targetSessionID, providerID, modelID, reasoningLevel string) {
	if targetSessionID != "" {
		if err := app.applySideChatModelSelection(targetSessionID, providerID, modelID, reasoningLevel); err != nil {
			app.mu.Lock()
			app.StatusMessage = locales.ChatModelSwitchFailed(err.Error())
			app.mu.Unlock()
		}
		return
	}
	app.mu.Lock()
	defer app.mu.Unlock()

	cfg, err := config.LoadConfig()
	if err != nil {
		return
	}
	// 嵌入/语音模型不能成为会话的对话模型；菜单不会列出它们，
	// 这里防的是旧状态/外部数据。
	if p, ok := cfg.FindProvider(providerID); ok {
		if m, ok := p.ModelByID(modelID); ok && !m.IsChatModel() {
			return
		}
	}
	reasoningLevel = resolveReasoningLevelForModel(cfg, providerID, modelID, reasoningLevel)
	cfg.Selection = config.Selection{
		ProviderID:     providerID,
		ModelID:        modelID,
		ReasoningLevel: reasoningLevel,
	}
	if resolved, ok := cfg.ResolveSelection(); ok {
		cfg.Model = resolved
	}

	// 区分草稿态与已有会话：
	// 已有会话切换模型只保存在该会话中，不污染全局配置或项目默认偏好；
	// 草稿态切换模型才写盘作为下次新建任务的继承基准。
	isExistingSession := app.CurrentSession != nil && !app.Draft
	if isExistingSession {
		app.CurrentSession.ProviderID = providerID
		app.CurrentSession.ModelID = modelID
		app.CurrentSession.ReasoningLevel = reasoningLevel
		if app.SessionStore != nil {
			_ = app.SessionStore.SaveSession(app.CurrentSession)
		}
	} else {
		if err := config.SaveConfig(cfg); err != nil {
			app.StatusMessage = locales.ChatModelSwitchFailed(err.Error())
			return
		}
		// 项目内切换模型时同步记到项目偏好，下次在该项目新建任务可直接继承。
		app.rememberProjectExecutionLocked(app.currentProjectIDLocked())
	}

	// 本地热替换客户端：只更新默认 Runner 与当前会话专属 Runner。
	// 其他会话的 Runner 保留各自模型，不能在这里全局覆盖。
	if app.ModelClientFactory != nil {
		client := app.ModelClientFactory(cfg.Model)
		if app.Runner != nil {
			app.Runner.SetModel(client)
			app.Runner.SetModelInfo(cfg.Selection.ProviderID, cfg.Selection.ModelID)
			SetModelFingerprint(app.Runner, cfg.Model)
			SetModelFollowsGlobal(app.Runner, false)
			SetModelReasoningLevel(app.Runner, cfg.Selection.ReasoningLevel)
			agentsession.SetBudgetForModel(app.Runner, cfg, cfg.Model)
		}
		if app.CurrentSession != nil && app.CurrentSession.ID != "" {
			sessRunner := app.runnerFor(app.CurrentSession.ID, sessionWorkspacePath(app.CurrentSession))
			if sessRunner != nil && sessRunner != app.Runner {
				sessRunner.SetModel(client)
				sessRunner.SetModelInfo(cfg.Selection.ProviderID, cfg.Selection.ModelID)
				SetModelFingerprint(sessRunner, cfg.Model)
				SetModelFollowsGlobal(sessRunner, false)
				SetModelReasoningLevel(sessRunner, cfg.Selection.ReasoningLevel)
				agentsession.SetBudgetForModel(sessRunner, cfg, cfg.Model)
			}
		}
	} else {
		if app.Runner != nil {
			app.Runner.SetModelInfo(cfg.Selection.ProviderID, cfg.Selection.ModelID)
		}
		if app.CurrentSession != nil && app.CurrentSession.ID != "" {
			sessRunner := app.runnerFor(app.CurrentSession.ID, sessionWorkspacePath(app.CurrentSession))
			if sessRunner != nil && sessRunner != app.Runner {
				sessRunner.SetModelInfo(cfg.Selection.ProviderID, cfg.Selection.ModelID)
			}
		}
	}

	// 已有会话的切换不应写全局配置或覆盖其他会话：全局回调会持久化 Selection
	// 并重建全部会话 Runner，正是串扰来源。只有草稿态（全局基准）才通知宿主。
	if !isExistingSession && app.OnModelConfigUpdated != nil {
		app.OnModelConfigUpdated(cfg.Model)
	}

	app.applySelectionToState(cfg, providerID, modelID, reasoningLevel)
	app.StatusMessage = locales.ShellModelSwitched(modelID)
}

// applySelectionToState 把选择投影到聊天页模型胶囊（调用方需持有锁）
func (app *ChatApp) applySelectionToState(cfg *config.AppConfig, providerID, modelID, reasoningLevel string) {
	p, ok := cfg.FindProvider(providerID)
	if !ok || p.Disabled {
		// 供应商不存在或已停用：重置胶囊展示，防止显示幽灵模型
		app.CurrentProviderID = ""
		app.CurrentProviderName = ""
		app.CurrentProviderLogo = ""
		app.CurrentProtocol = ""
		app.CurrentModel = ""
		app.CurrentModelLabel = ""
		app.CurrentContextWindow = 0
		app.CurrentVision = false
		app.CurrentReasoningLevels = nil
		app.ThoughtLevel = "—"
		return
	}
	app.CurrentProviderID = p.ID
	app.CurrentProviderName = p.Name
	app.CurrentProviderLogo = p.Logo
	if strings.HasPrefix(p.ID, "custom-") || !p.Builtin {
		app.CurrentProviderLogo = "custom"
	}
	app.CurrentProtocol = p.Protocol
	app.CurrentModel = modelID
	app.CurrentModelLabel = modelID
	if m, found := p.ModelByID(modelID); found {
		app.CurrentModelLabel = m.DisplayName()
		app.CurrentContextWindow = m.ContextWindow
		app.CurrentVision = m.SupportsVision
		app.CurrentReasoningLevels = m.ReasoningLevels
	}
	// 同名模型（如 zai/glm-4.6 与 zhipu/glm-4.6 都叫 "glm-4.6"）光靠展示名分不出来，
	// 胶囊会显示成完全一样的文字。改用「可唯一辨识」的标签，与模型列表同一口径。
	app.CurrentModelLabel = uniqueModelLabel(cfg, providerID, modelID, app.CurrentModelLabel)
	if reasoningLevel == "" && len(app.CurrentReasoningLevels) > 0 {
		// 配置里的档位未按强度排序（例如供应商返回 max 在前），
		// 直接取末项会把 low 当成默认最高档；统一按真实强度排序后取最高。
		levels := config.ReasoningLevelsSorted(app.CurrentReasoningLevels)
		reasoningLevel = levels[len(levels)-1]
	}
	if reasoningLevel != "" && len(app.CurrentReasoningLevels) == 0 {
		// 模型不支持思考档位：胶囊显示「—」，不能保留上一个模型的档位标签。
		app.ThoughtLevel = "—"
		return
	}
	app.ThoughtLevel = reasoningLevel
}

// resolveReasoningLevelForModel 把档位收敛到模型声明的列表内。
func resolveReasoningLevelForModel(cfg *config.AppConfig, providerID, modelID, reasoningLevel string) string {
	if cfg == nil {
		return reasoningLevel
	}
	p, ok := cfg.FindProvider(providerID)
	if !ok {
		return reasoningLevel
	}
	m, ok := p.ModelByID(modelID)
	if !ok {
		return reasoningLevel
	}
	return config.ClampReasoningLevel(m.ReasoningLevels, reasoningLevel)
}

// validateSelectionLocked 校验设置草稿里的选择并收敛思考档位
// （调用方需持有 app.mu）。返回规范化后的选择，false 表示供应商或模型不存在。
func (app *ChatApp) validateSelectionLocked(cfg *config.AppConfig) (config.Selection, bool) {
	selection := app.SettingsDraft.Selection
	if cfg == nil {
		return selection, false
	}
	p, ok := cfg.FindProvider(selection.ProviderID)
	if !ok {
		return selection, false
	}
	m, found := p.ModelByID(selection.ModelID)
	if !found {
		return selection, false
	}
	selection.ReasoningLevel = config.ClampReasoningLevel(m.ReasoningLevels, selection.ReasoningLevel)
	app.SettingsDraft.Selection.ReasoningLevel = selection.ReasoningLevel
	return selection, true
}

// commitSelectionToContextLocked 写盘成功后把选择同步到当前会话与项目偏好
// （调用方需持有 app.mu）。
func (app *ChatApp) commitSelectionToContextLocked(cfg *config.AppConfig) {
	if cfg == nil {
		return
	}
	selection := cfg.Selection
	if app.CurrentSession == nil || app.Draft {
		if app.Draft {
			// 草稿态是「新建任务」的继承基准：项目内保存模型要同步到项目偏好，
			// 否则下次在该项目新建任务仍会继承旧模型。
			// rememberProjectExecutionLocked 读的是界面投影字段，
			// 因此先把新选择投影过去，避免把旧模型记进项目。
			app.applySelectionToState(cfg, selection.ProviderID, selection.ModelID, selection.ReasoningLevel)
			app.rememberProjectExecutionLocked(app.currentProjectIDLocked())
		}
		return
	}
	app.CurrentSession.ProviderID = selection.ProviderID
	app.CurrentSession.ModelID = selection.ModelID
	app.CurrentSession.ReasoningLevel = selection.ReasoningLevel
	if app.SessionStore != nil && app.CurrentSession.ID != "" {
		_ = app.SessionStore.SaveSession(app.CurrentSession)
	}
}

// SyncSelectionToComposer 把已保存的选择同步到聊天页模型胶囊
func (app *ChatApp) SyncSelectionToComposer() {
	app.mu.Lock()
	defer app.mu.Unlock()

	cfg, err := config.LoadConfig()
	if err != nil {
		return
	}
	app.applySelectionToState(cfg, cfg.Selection.ProviderID, cfg.Selection.ModelID, cfg.Selection.ReasoningLevel)
}

// ApplyExternalConfig 把「外部改写并已热应用」的配置投影到界面。
//
// 由宿主的 config watcher 在 Runtime.ApplyConfig 成功后调用。
// 只做**投影**，不做三件事：
//   - 不写盘（盘上的内容就是这次变化的来源，写回会破坏外部工具的格式与注释）；
//   - 不调用 OnModelConfigUpdated / OnPermissionModeChanged 等宿主回调
//     （它们会再触发一次 Runtime 热更新与写盘，形成回环）；
//   - 不改当前会话已记录的模型偏好（那是用户在该会话里的显式选择，除非它已经失效）。
func (app *ChatApp) ApplyExternalConfig(cfg *config.AppConfig) {
	if cfg == nil {
		return
	}
	nextUILanguage := cfg.UILanguageValue()
	app.mu.Lock()

	// 1. 供应商目录与模型胶囊：菜单要能立刻列出新加的供应商/模型。
	app.MenuProviders = cfg.Providers
	app.modelMenuLoaded = true
	app.applySelectionToState(cfg, cfg.Selection.ProviderID, cfg.Selection.ModelID, cfg.Selection.ReasoningLevel)

	// 2. 外观与快捷键：下一帧生效（与设置页保存后的投影同一条路径）。
	app.Appearance = cfg.Appearance
	app.Shortcuts = cfg.Shortcuts

	// 2.1 界面语言：外部改写 config.json 后立刻切换，不等重启。
	uiLanguageChanged := app.SettingsDraft.UILanguage != nextUILanguage
	app.SettingsDraft.UILanguage = nextUILanguage
	onUILanguageChanged := app.OnUILanguageChanged

	// 3. 权限档位：只在「当前会话没有自己的档位」时跟随全局，
	//    否则外部改全局会悄悄覆盖用户在该会话里的选择。
	if app.CurrentSession == nil || strings.TrimSpace(app.CurrentSession.PermissionMode) == "" {
		app.PermissionMode = normalizePermissionMode(cfg.Permission.Mode)
	}

	// 4. 记忆开关投影（浏览器目录的显隐依赖它）。
	app.MemoryEnabled = cfg.MemoryEnabled()

	// 5. 通知偏好投影：设置页草稿与策略层都要跟着外部改写走，
	//    否则插件改 config.json 的通知开关在当前进程里不会生效。
	app.SettingsDraft.Notifications = notificationDraftFromConfig(cfg)
	if app.Notifier != nil {
		app.Notifier.UpdateSettings(app.SettingsDraft.Notifications.Settings())
	}

	// 6. 应用行为偏好投影：关闭行为、保持唤醒与消息输入同样是即时生效项，
	//    外部改写后必须同步，否则设置页显示旧值。
	app.SettingsDraft.WebSearch = cfg.WebSearch
	app.SettingsDraft.WebSearch.Normalize()
	app.SettingsDraft.WebFetch = cfg.WebFetch
	app.SettingsDraft.WebFetch.Normalize()
	app.CloseBehavior = cfg.Behavior
	app.SettingsDraft.CloseAction = cfg.Behavior.CloseAction
	app.SettingsDraft.KeepAwake = cfg.Behavior.IsKeepAwake()
	app.SettingsDraft.ShowEditorSessions = cfg.Behavior.IsShowEditorSessions()
	app.SettingsDraft.CtrlEnterSend = cfg.Behavior.IsCtrlEnterSend()
	app.SettingsDraft.SendMode = cfg.Behavior.SendMode()
	app.KeepAwake = cfg.Behavior.IsKeepAwake()
	app.ShowEditorSessions = cfg.Behavior.IsShowEditorSessions()
	app.CtrlEnterSend = cfg.Behavior.IsCtrlEnterSend()
	app.SendMode = cfg.Behavior.SendMode()
	// 终端 shell 偏好：只影响下一次新建的终端，已在跑的 shell 不重启
	// （真实终端也不会在设置变化时杀掉正在运行的会话）。
	app.TerminalShell = cfg.Terminal.ShellValue()
	app.SettingsDraft.TerminalShell = cfg.Terminal.ShellValue()
	powerMgr, keepAwake := app.PowerMgr, cfg.Behavior.IsKeepAwake()

	// 语音模型是外部工具（例如 Magpie 插件）可能改写的字段：
	// 不刷新投影，输入框的麦克风按钮会一直停在启动时的状态。
	voiceEnabled := cfg.Voice.Enabled()
	app.voice.Enabled = &voiceEnabled

	app.StatusMessage = locales.ChatConfigHotReloaded()
	app.mu.Unlock()

	// 底层持锁状态必须在锁外应用：Keeper 的实现可能同步回调宿主，
	// 反向取 app.mu 会死锁（与 StopCurrentTurn 的 cancel 同一类问题）。
	powerMgr.SetEnabled(keepAwake)
	if uiLanguageChanged && onUILanguageChanged != nil {
		onUILanguageChanged(nextUILanguage)
	}
}

func (app *ChatApp) resolveCurrentWorkspaceRoot() string {
	if app.CurrentSession != nil && app.CurrentSession.WorkspacePath != "" {
		return app.workspacePathForSession(sessionMetaOf(app.CurrentSession))
	}
	return app.workspacePathForSession(session.SessionMeta{})
}

// resolveCurrentProjectRoot 返回当前会话的项目主目录（记忆与项目设置的归属）。
// 与 resolveCurrentWorkspaceRoot 的区别只在 worktree 任务：执行目录是 worktree，
// 项目主目录仍是源仓库。
func (app *ChatApp) resolveCurrentProjectRoot() string {
	if app.CurrentSession != nil && app.CurrentSession.WorkspacePath != "" {
		meta := sessionMetaOf(app.CurrentSession)
		meta.ProjectRoot = app.CurrentSession.ProjectRoot
		meta.WorktreeRoot = app.CurrentSession.WorktreeRoot
		return app.projectPathForSession(meta)
	}
	return app.projectPathForSession(session.SessionMeta{})
}
