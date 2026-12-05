package notify

// policy.go：纯判定层——「这条事件要不要弹、弹成什么样」。
//
// 这里刻意不做任何 IO、不读时钟、不查窗口状态：所有运行态由 Input 传入。
// 通知的真假错误几乎都在策略层（该静默的时机弹了、该弹的时候被吞了），
// 做成纯函数才能用表驱动测试覆盖，而不是靠手动点几次。

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// notificationIDPrefix 是所有通知 ID 的前缀。
//
// 带前缀的原因：通知 ID 会跨进程存活（macOS 通知中心保留上次运行的通知，
// 点击可以重新启动应用），解析时必须能明确区分「本应用的通知」与任何
// 其它来源的 ID，绝不能把未知 ID 当成自己的路由信息。
const notificationIDPrefix = "cof:"

// ParsedNotificationID 是通知 ID 反解出的路由信息。
type ParsedNotificationID struct {
	SessionID    string
	RequestID    string
	AutomationID string
	topic        Topic
}

// Topic 返回通知类别（点击路由据此决定切会话还是打开自动化页）。
func (p ParsedNotificationID) Topic() Topic { return p.topic }

// NotificationID 生成系统侧通知 ID。
//
// 命名规则保证两件语义：
//   - 同一会话的终态通知共用一个 ID（系统侧重写而不是堆叠）；
//   - 交互请求按 RequestID 独立成条（同一会话连续两次审批是两条待办）。
func NotificationID(m Message) string {
	switch m.Topic() {
	case TopicAsk:
		return notificationIDPrefix + string(TopicAsk) + ":" + m.SessionID + ":" + m.RequestID
	case TopicAutomation:
		return notificationIDPrefix + string(TopicAutomation) + ":" + m.AutomationID
	default:
		return notificationIDPrefix + string(TopicTerminal) + ":" + m.SessionID
	}
}

// ParseNotificationID 反解通知 ID。非本应用格式返回 ok=false。
func ParseNotificationID(id string) (ParsedNotificationID, bool) {
	if !strings.HasPrefix(id, notificationIDPrefix) {
		return ParsedNotificationID{}, false
	}
	parts := strings.Split(strings.TrimPrefix(id, notificationIDPrefix), ":")
	if len(parts) < 2 {
		return ParsedNotificationID{}, false
	}
	out := ParsedNotificationID{topic: Topic(parts[0])}
	switch out.topic {
	case TopicTerminal:
		out.SessionID = parts[1]
		if out.SessionID == "" {
			return ParsedNotificationID{}, false
		}
	case TopicAsk:
		if len(parts) < 3 {
			return ParsedNotificationID{}, false
		}
		out.SessionID, out.RequestID = parts[1], parts[2]
		if out.RequestID == "" {
			return ParsedNotificationID{}, false
		}
	case TopicAutomation:
		// 自动化身份里可能含冒号，剩余部分整体当作身份。
		out.AutomationID = strings.Join(parts[1:], ":")
		if out.AutomationID == "" {
			return ParsedNotificationID{}, false
		}
	default:
		return ParsedNotificationID{}, false
	}
	return out, true
}

// AutomationResult 是一次定时/闲时任务的执行结果（没有轮次事件可消费）。
type AutomationResult struct {
	// ID 是任务身份（Automation.ID / OffPeakTask.ID）。
	ID string
	// Title 是任务名，用于通知正文。
	Title string
	// Err 非 nil 表示本次执行失败。
	Err error
}

// Decide 是通知策略的唯一定义：返回 nil 表示这条事件不该打扰用户。
//
// 规则（对照原版 ZCode 的 desktopNotifications.ts）：
//  1. 总开关关闭 → 全部静默；
//  2. 用户主动停止（cancelled）→ 不打扰，那是用户自己的动作；
//  3. 终态通知在应用持有焦点时静默（用户就在看）；
//  4. 交互请求（审批/提问/方案）在应用有焦点、且正是当前显示会话时静默
//     （卡片就在眼前）；其它会话的阻塞即使窗口在前台也要弹，否则那一轮会一直空等；
//  5. 提示音关闭只置 Silent，不改变是否展示。
func Decide(ev types.TurnEvent, in Input) *Message {
	if !in.Settings.Enabled {
		return nil
	}
	switch ev.Kind {
	case types.EventTurnFinished:
		return decideTerminal(ev, in)
	case types.EventPermissionAsked:
		return decidePermission(ev, in)
	case types.EventQuestionAsked:
		return decideQuestion(ev, in)
	case types.EventPlanApprovalAsked:
		return decidePlanApproval(ev, in)
	}
	return nil
}

// decideTerminal 轮次终态。
func decideTerminal(ev types.TurnEvent, in Input) *Message {
	var p types.TurnFinishedPayload
	if err := ev.DecodePayload(&p); err != nil {
		return nil
	}
	switch p.Status {
	case string(types.TurnUsageCompleted), string(types.TurnUsageError):
	default:
		// cancelled 与未知状态都不打扰：用户自己停的不该反过来打扰用户。
		return nil
	}
	// 窗口在前台且人真的在场才静默；电脑放着没人（Idle）时照发。
	if in.Focused && !in.Idle {
		return nil
	}

	msg := Message{
		SessionID: ev.SessionID,
		Silent:    !in.Settings.Sound,
		topic:     TopicTerminal,
	}
	if p.Status == string(types.TurnUsageError) {
		msg.Title = "任务出错"
		msg.Body = bodyWithFallback(in.TitleFor(ev.SessionID), p.ErrTitle, "任务出错")
	} else {
		msg.Title = "任务已完成"
		msg.Body = "任务：" + firstNonEmpty(in.TitleFor(ev.SessionID), "任务已完成")
	}
	msg.ID = NotificationID(msg)
	return &msg
}

// decidePermission 工具审批。正文优先「会话名 · 原因」，无原因时用工具名兜底。
func decidePermission(ev types.TurnEvent, in Input) *Message {
	var p types.PermissionAskedPayload
	if err := ev.DecodePayload(&p); err != nil {
		return nil
	}
	sessionID := firstNonEmpty(p.SessionID, ev.SessionID)
	if !in.Settings.OnAsk || suppressedAsk(in, sessionID) {
		return nil
	}
	// 正文按「会话名 · 原因」组织；原因缺失时退回工具名，
	// 两者都没有才用标题兜底（不能出现「会话名 · 需要你的确认」这种怪句）。
	aid := p.Reason
	if strings.TrimSpace(aid) == "" {
		aid = p.ToolName
	}
	msg := Message{
		SessionID: sessionID,
		RequestID: p.RequestID,
		Title:     "需要你的确认",
		Body:      bodyWithFallback(in.TitleFor(sessionID), aid, "需要你的确认"),
		Silent:    !in.Settings.Sound,
		topic:     TopicAsk,
	}
	msg.ID = NotificationID(msg)
	return &msg
}

// decideQuestion 澄清提问。正文带第一道题干，用户能直接从通知判断要不要现在处理。
func decideQuestion(ev types.TurnEvent, in Input) *Message {
	var p types.QuestionAskedPayload
	if err := ev.DecodePayload(&p); err != nil {
		return nil
	}
	sessionID := firstNonEmpty(p.SessionID, ev.SessionID)
	if !in.Settings.OnAsk || suppressedAsk(in, sessionID) {
		return nil
	}
	first := ""
	if len(p.Questions) > 0 {
		first = p.Questions[0].Question
	}
	msg := Message{
		SessionID: sessionID,
		RequestID: p.RequestID,
		Title:     "需要你的回复",
		Body:      bodyWithFallback(in.TitleFor(sessionID), first, "需要你的回复"),
		Silent:    !in.Settings.Sound,
		topic:     TopicAsk,
	}
	msg.ID = NotificationID(msg)
	return &msg
}

// decidePlanApproval 方案待批准。正文用固定文案：方案内容可能很长，
// 塞进通知既读不完也容易被系统截断。
func decidePlanApproval(ev types.TurnEvent, in Input) *Message {
	var p types.PlanApprovalAskedPayload
	if err := ev.DecodePayload(&p); err != nil {
		return nil
	}
	sessionID := firstNonEmpty(p.SessionID, ev.SessionID)
	if !in.Settings.OnAsk || suppressedAsk(in, sessionID) {
		return nil
	}
	msg := Message{
		SessionID: sessionID,
		RequestID: p.RequestID,
		Title:     "计划等待确认",
		Body:      "请确认计划后继续执行",
		Silent:    !in.Settings.Sound,
		topic:     TopicAsk,
	}
	msg.ID = NotificationID(msg)
	return &msg
}

// suppressedAsk 交互类是否该静默：应用有焦点、人真的在场、且正是这个会话——
// 卡片就在用户眼前。电脑放着没人（Idle）时不能静默，否则那一轮会一直空等。
func suppressedAsk(in Input, sessionID string) bool {
	return in.Focused && !in.Idle && sessionID != "" && sessionID == in.ActiveSessionID
}

// AutomationFinished 上报一次定时/闲时任务的终态。
//
// 目前只有定时任务（automation.Scheduler）接了这个入口：闲时队列还没有
// 自动消费（automation-parity-spec A10），只在用户点「运行下一个」时执行，
// 那时用户在场，不需要系统通知。等闲时派发落地后，同一个入口即可复用。
func (n *Notifier) AutomationFinished(res AutomationResult) {
	if n == nil {
		return
	}
	in := n.snapshot()

	if !in.Settings.Enabled || !in.Settings.OnAutomation {
		return
	}
	// 无人值守任务默认不看焦点：用户不在场，窗口在前台也可能是在做别的事。
	if in.Settings.AutomationAppliesFocus && in.Focused {
		return
	}

	msg := Message{
		AutomationID: res.ID,
		Silent:       !in.Settings.Sound,
		topic:        TopicAutomation,
	}
	if res.Err != nil {
		msg.Title = "定时任务失败"
		msg.Body = bodyWithFallback(res.Title, res.Err.Error(), "定时任务失败")
	} else {
		msg.Title = "定时任务完成"
		msg.Body = bodyWithFallback(res.Title, "定时任务完成")
	}
	msg.ID = NotificationID(msg)
	n.dispatch(msg)
}

// bodyWithFallback 把非空片段用「 · 」拼接；全部为空时退回最后一个候选（兜底文案）。
//
// 最后一个候选被当作兜底：只有前面全空才单独使用，避免通知正文出现
// 「任务名 · 需要你的确认」这类把兜底文案当细节的怪句子。
func bodyWithFallback(candidates ...string) string {
	if len(candidates) == 0 {
		return ""
	}
	fallback := candidates[len(candidates)-1]
	head := candidates[:len(candidates)-1]
	parts := make([]string, 0, len(head))
	for _, c := range head {
		if v := strings.TrimSpace(c); v != "" {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return strings.TrimSpace(fallback)
	}
	return strings.Join(parts, " · ")
}

// firstNonEmpty 返回第一个非空白值；全空时返回空串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ShouldMarkUnread 决定一轮结束是否要给会话打未读标记（侧栏蓝点）。
//
// 与通知策略刻意分开：未读标记是「不打扰的注意力机制」——用户关掉桌面通知后
// 它仍要工作，窗口在前台时也要工作（只要用户没在看那个会话）。
// 这是原版 unreadAt 的语义：打开任务即清除未读，没打开就留着。
//
// 只有完成与失败算「有产出需要用户看」；cancelled 是用户自己的动作，不标。
func ShouldMarkUnread(ev types.TurnEvent, in Input) bool {
	if ev.Kind != types.EventTurnFinished || ev.SessionID == "" {
		return false
	}
	var p types.TurnFinishedPayload
	if err := ev.DecodePayload(&p); err != nil {
		return false
	}
	switch p.Status {
	case string(types.TurnUsageCompleted), string(types.TurnUsageError):
	default:
		return false
	}
	// 用户正在看着这个会话、窗口在前台、且人真的在场：产出已经看到了。
	// 电脑放着没人（Idle）时仍要标未读，否则用户回来会以为没有新产出。
	if in.Focused && !in.Idle && in.ActiveSessionID == ev.SessionID {
		return false
	}
	return true
}
