// Package notify 是「内核事件 → 桌面通知」的策略层。
//
// 分层动机：Go 侧内核（core / agent/service / session）零 mygo 依赖，
// 而通知的「弹不弹、弹什么、什么时候别弹」属于产品策略，写成纯函数可表驱动测试；
// 真正把通知交给系统的能力（mygo.NewNotification / d-bus / UNUserNotificationCenter）
// 只在宿主入口出现。宿主实现 Sender 接口即可，Web/CLI 传 nil 就完全静默。
//
// 事实来源（不新建任何状态）：
//   - 轮次终态：types.EventTurnFinished（Status / ErrTitle）
//   - 阻塞等人：types.EventPermissionAsked / EventQuestionAsked / EventPlanApprovalAsked
//   - 交互结算：*Settled 三种（撤掉已答复的审批通知，答复可来自任意 adapter）
//
// 触发点由宿主（或 UI 适配层）转发事件进来；本包只做判定、去重与路由。
package notify

import (
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// DedupeWindow 是一对「去重键」的最短间隔。
//
// 取 3 秒与原版 ZCode 的 TASK_NOTIFICATION_DEDUPE_WINDOW_MS 一致：
// 事件重放、多窗口同时观察同一事实、以及「新轮起跑紧接着上一轮收尾」都会
// 在极短时间内产生重复意图，这个窗口足够覆盖它们而不吞掉真实的第二次任务。
const DedupeWindow = 3 * time.Second

// Topic 区分通知类别，同时进入通知 ID 用于点击路由。
type Topic string

const (
	// TopicTerminal 轮次终态（完成 / 失败）。同一会话复用同一 ID，新终态替换旧通知。
	TopicTerminal Topic = "done"
	// TopicAsk 阻塞等人（审批 / 澄清 / 方案）。按 RequestID 一个通知一条。
	TopicAsk Topic = "ask"
	// TopicAutomation 定时或闲时任务终态（没有轮次事件的执行路径）。
	TopicAutomation Topic = "auto"
)

// Settings 是通知的用户偏好（来自 config.NotificationConfig 的投影）。
type Settings struct {
	// Enabled 是总开关。关闭时任何通知都不弹（包括审批类）。
	Enabled bool
	// Sound 决定系统提示音；false 只把 Silent 置真，不影响是否展示。
	Sound bool
	// OnAsk 决定「需要你确认 / 回复 / 批准」这类阻塞通知是否弹出。
	// 与 Enabled 是「与」关系：总开关关掉后它无能为力。
	OnAsk bool
	// OnAutomation 决定定时任务 / 闲时任务终态是否通知。
	OnAutomation bool
	// AutomationAppliesFocus 决定自动化通知是否也受「窗口在前台」抑制。
	// 默认 false：无人值守任务的完成用户根本看不到，正在前台也可能是别的任务。
	AutomationAppliesFocus bool
}

// Input 是一次判定所需的运行态快照。
//
// 这些字段都必须显式传入而不是由本包去查：判定要保持纯函数（可测），
// 查询窗口焦点与当前会话是宿主的职责。
type Input struct {
	Settings Settings
	// Focused 是应用窗口当前是否持有键盘焦点。
	Focused bool
	// Idle 表示窗口虽有焦点，但最近没有真实用户输入（键/点/滚）。
	//
	// 只看 Focused 会把「电脑放着没人」误判成「人在看」：窗口可能一直挂在
	// 前台，但人已经离开。此时通知应当照发（提醒正是给不在场的人看的）。
	// 零值 false 表示「人在场」，保持既有调用方（测试、无输入跟踪的宿主）语义。
	Idle bool
	// ActiveSessionID 是界面正在显示的会话（草稿态为空）。
	ActiveSessionID string
	// SessionTitle 是事件所属会话的标题，用于通知正文（「任务：{title}」）。
	// 为空时正文回落到工具名等兜底文案，绝不留空。
	//
	// 直接赋值（测试、宿主自建快照）时优先使用；
	// 由 Notifier 取快照时可留空并提供 SessionTitleFor 按事件会话解析。
	SessionTitle string
	// SessionTitleFor 按会话 ID 查标题（宿主注入，通常读内存索引）。
	// 交互请求与终态事件可能来自非当前会话，因此不能只看当前会话。
	SessionTitleFor func(sessionID string) string
}

// TitleFor 取事件所属会话的标题：显式字段优先，否则按会话 ID 解析。
func (in Input) TitleFor(sessionID string) string {
	if strings.TrimSpace(in.SessionTitle) != "" {
		return in.SessionTitle
	}
	if in.SessionTitleFor != nil && sessionID != "" {
		return in.SessionTitleFor(sessionID)
	}
	return ""
}

// Message 是一条待展示通知的纯数据描述。
type Message struct {
	// ID 是系统侧标识：同一 ID 再次展示会替换上一条。
	ID string
	// SessionID / RequestID / AutomationID 供点击时路由（ID 里也有，但解析成本更高）。
	SessionID    string
	RequestID    string
	AutomationID string
	Title        string
	Body         string
	// Silent 表示不出声（用户关掉了提示音）。
	Silent bool

	topic Topic
}

// Sender 是宿主提供的平台能力。
//
// 三个方法都不得阻塞调用方：通知在轮次收尾与工具审批的协程上发起，
// 系统调用慢（macOS 首次授权要等用户点）不能拖住 Agent 执行。
type Sender interface {
	Show(Message)
	// Close 撤销一条通知（用户答复后调用）。
	Close(id string)
	// Clear 清空本应用的全部通知（回到前台时调用）。
	Clear()
}

// Notifier 把事件翻译成通知并负责去重。
//
// 并发安全：轮次事件来自执行协程，ClearAll 来自 UI 线程。
type Notifier struct {
	mu       sync.Mutex
	sender   Sender
	settings Settings
	// input 是运行态快照提供者（焦点 + 当前会话 + 标题查询），可为 nil。
	input func() Input
	// now 可在测试中替换，避免依赖真实时钟。
	now func() time.Time
	// recent 是去重键 → 上次展示时间；settled 是已答复的 RequestID（不复活通知）。
	recent  map[string]time.Time
	settled map[string]bool
	// shownAsk 记录 RequestID → 已展示的审批通知（答复或轮次结束时撤销）。
	shownAsk map[string]shownAskEntry
	// onUnread 是「某会话需要未读标记」的回调（宿主写入 Session.Unread）。
	//
	// 分开注入而不是本包直接写会话存储：notify 包不依赖 session 存储，
	// 未读的持久化与缓存失效是宿主（UI 层）的事。回调不得阻塞。
	onUnread func(sessionID string)
}

// New 创建 Notifier。sender 为 nil 时所有发送都是空操作（平台不支持的正常情况）。
func New(sender Sender) *Notifier {
	return &Notifier{
		sender:   sender,
		now:      time.Now,
		recent:   make(map[string]time.Time),
		settled:  make(map[string]bool),
		shownAsk: make(map[string]shownAskEntry),
	}
}

// SetOnUnread 注入未读标记回调（侧栏蓝点的事实来源）。
//
// 未读与通知是两套机制：用户关掉桌面通知后，蓝点仍要工作。
// 因此这里在消息判定之外单独调用，不受 Settings.Enabled 影响。
func (n *Notifier) SetOnUnread(fn func(sessionID string)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onUnread = fn
}

// SetInput 注入运行态快照提供者。未注入时按「窗口失焦、没有当前会话」处理。
func (n *Notifier) SetInput(fn func() Input) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.input = fn
}

// UpdateSettings 热更新偏好（设置页保存、外部改写 config.json 都走这里）。
func (n *Notifier) UpdateSettings(s Settings) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.settings = s
}

// Settings 返回当前偏好快照。
func (n *Notifier) Settings() Settings {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.settings
}

// HandleEvent 消费一条轮次事件。未知类型直接忽略（adapter 必须容忍）。
func (n *Notifier) HandleEvent(ev types.TurnEvent) {
	if n == nil {
		return
	}
	switch ev.Kind {
	case types.EventPermissionSettled, types.EventQuestionSettled,
		types.EventPlanApprovalSettled:
		// 撤通知：答复可能来自任何 adapter（桌面卡片、Web、手机、CLI），
		// 统一在结算事件上撤，而不是只挂在某一个按钮的回调里。
		var p types.InteractionSettledPayload
		if err := ev.DecodePayload(&p); err != nil {
			return
		}
		n.ClearAsk(p.RequestID)
		return
	case types.EventTurnFinished, types.EventPermissionAsked,
		types.EventQuestionAsked, types.EventPlanApprovalAsked:
	default:
		return
	}
	// 轮次一旦收尾，该会话的任何待办通知都失效：等待中的审批会随 ctx 退出，
	// 卡片已经消失，通知不能还挂着。
	if ev.Kind == types.EventTurnFinished {
		n.ClearAsksForSession(ev.SessionID)
	}

	in := n.snapshot()
	// 未读标记先于通知判定：它不受通知总开关影响（关掉通知后蓝点仍要工作）。
	if ShouldMarkUnread(ev, in) {
		n.mu.Lock()
		onUnread := n.onUnread
		n.mu.Unlock()
		if onUnread != nil {
			onUnread(ev.SessionID)
		}
	}

	msg := Decide(ev, in)
	if msg == nil {
		return
	}
	n.dispatch(*msg)
}

// snapshot 取判定所需的运行态快照。
//
// 关键：input 回调**不能**在持有 n.mu 时调用——它会取宿主的 UI 锁，
// 而宿主的保存路径是「UI 锁 → n.mu」，在锁内回调就构成 ABBA 死锁。
// 因此这里先取回调与设置、放锁，再调用。
func (n *Notifier) snapshot() Input {
	n.mu.Lock()
	fn := n.input
	settings := n.settings
	n.mu.Unlock()

	in := Input{}
	if fn != nil {
		in = fn()
	}
	in.Settings = settings
	return in
}

// dispatch 做去重后交宿主导出。去重键由消息的主题与身份决定：
// 终态按「状态+会话」（同一会话的完成与失败是两件事，都要报），
// 交互类按 RequestID（同一会话连续两次审批是两次独立阻塞）。
func (n *Notifier) dispatch(msg Message) {
	key := dedupeKey(msg)

	n.mu.Lock()
	now := n.now()
	// 顺带清理过期键，避免长命进程里 map 无限增长。
	for k, at := range n.recent {
		if now.Sub(at) > DedupeWindow {
			delete(n.recent, k)
		}
	}
	if at, ok := n.recent[key]; ok && now.Sub(at) < DedupeWindow {
		n.mu.Unlock()
		return
	}
	n.recent[key] = now
	if msg.Topic() == TopicAsk && msg.RequestID != "" {
		if n.settled[msg.RequestID] {
			n.mu.Unlock()
			return
		}
		n.shownAsk[msg.RequestID] = shownAskEntry{id: msg.ID, sessionID: msg.SessionID}
	}
	sender := n.sender
	n.mu.Unlock()

	if sender != nil {
		sender.Show(msg)
	}
}

// dedupeKey 生成去重键。身份按主题取：
// 交互类用 RequestID（同一会话的两次审批是两次独立阻塞），
// 自动化用任务 ID，终态用会话 ID（done 与 failed 靠 Title 区分）。
// 末尾带 Title，是为了让「同一会话的完成与失败」成为两个不同的键。
func dedupeKey(msg Message) string {
	id := msg.SessionID
	switch msg.Topic() {
	case TopicAsk:
		if msg.RequestID != "" {
			id = msg.RequestID
		}
	case TopicAutomation:
		id = msg.AutomationID
	}
	return string(msg.Topic()) + ":" + id + ":" + msg.Title
}

// shownAskEntry 是一条已展示的审批通知（ID + 所属会话）。
//
// 记录会话是为了支持「轮次结束时清掉该会话的所有待办通知」：
// 轮次一收尾，任何还挂着的审批都不再有效（等待者已经随 ctx 一起退出）。
type shownAskEntry struct {
	id        string
	sessionID string
}

// ClearAsksForSession 撤销某会话的全部审批/提问通知（轮次结束时调用）。
//
// 为什么需要：轮次被中断或异常收尾时，等待中的 AskPermission / 提问会随
// ctx 取消一起退出，对应的卡片也消失——但系统通知还挂在通知中心，
// 点进去只会看到一个没有待办的任务。
func (n *Notifier) ClearAsksForSession(sessionID string) {
	if n == nil || sessionID == "" {
		return
	}
	n.mu.Lock()
	ids := make([]string, 0, len(n.shownAsk))
	for reqID, entry := range n.shownAsk {
		if entry.sessionID != sessionID {
			continue
		}
		ids = append(ids, entry.id)
		delete(n.shownAsk, reqID)
	}
	sender := n.sender
	n.mu.Unlock()

	if sender == nil {
		return
	}
	for _, id := range ids {
		sender.Close(id)
	}
}

// ClearAsk 撤销某次交互请求对应的通知（用户答复或请求被取消后调用）。
// 幂等：同一个 RequestID 重复清理不报错。
func (n *Notifier) ClearAsk(requestID string) {
	if n == nil || requestID == "" {
		return
	}
	n.mu.Lock()
	n.settled[requestID] = true
	entry, ok := n.shownAsk[requestID]
	delete(n.shownAsk, requestID)
	id := entry.id
	sender := n.sender
	n.mu.Unlock()

	if ok && sender != nil {
		sender.Close(id)
	}
}

// ClearAll 清空全部通知（窗口重新获得焦点时调用，避免用户看过的还挂在通知中心）。
func (n *Notifier) ClearAll() {
	if n == nil {
		return
	}
	n.mu.Lock()
	n.shownAsk = make(map[string]shownAskEntry)
	sender := n.sender
	n.mu.Unlock()
	if sender != nil {
		sender.Clear()
	}
}

// topicOf 返回消息主题，供 policy.go 生成 ID 时复用。
func (n *Notifier) topicOf(m Message) Topic { return m.Topic() }

// Topic 返回消息主题（ID 前缀由它决定）。
func (m Message) Topic() Topic {
	if m.topic != "" {
		return m.topic
	}
	// 兼容直接构造的 Message（测试与宿主自建）：按 ID 前缀推断。
	p, ok := ParseNotificationID(m.ID)
	if !ok {
		return TopicTerminal
	}
	return p.topic
}
