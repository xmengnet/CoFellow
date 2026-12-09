package im

// telegram_out.go：出站方向——把 TurnEvent 翻译成 Telegram 消息。
//
// # 为什么订阅是「按会话惰性建」
//
// 适配器在 handleMessage 里已经知道 (sessionID, chatID, threadID) 三者。
// 出站不需要关心别的会话，也不该把用户所有会话的正文都刷进某个群——
// 那是「把桌面里的一切都直播出去」。所以只在某个会话第一次收到 TG 消息时
// 订阅它，并记住它的投递目标。
//
// # 局限（刻意接受）
//
// 目标是存在内存里的：适配器被宿主退避重建、或 CoFellow 重启后，内存表为空。
// 这时如果某一轮恰好由桌面发起，其 turn.finished / 审批事件会因「无目标」
// 被丢弃（记日志）。为什么可以接受：
//   - 桌面端自己在屏幕上展示完整答案，用户不是在等 TG；
//   - 真正要紧的「bot 会话里跑出来的审批」在重启后本来也已被内核取消
//     （seat 关闭时 ctx 取消，审批降级为 Deny），没有可应答的对象；
//   - 反方向的替代方案（把 chat 目标塞进会话持久层）要改会话 schema 且
//     对非 IM 会话是纯冗余字段，收益不足以抵消复杂度。

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
)

const (
	// tgFlushInterval 是流式刷新节流。Telegram 对同一聊天限制约 1 条/秒
	// 的 editMessageText（超了 429，且 429 会连带影响后续消息），
	// 1.2s 留出余量。
	tgFlushInterval = 1200 * time.Millisecond
	// tgMessageLimit 是单条消息正文上限（UTF-8 字节）。
	//
	// 官方限制是 4096 个字符，但按字节切分对 emoji / 中文更安全：
	// 按字符切仍可能把 UTF-8 序列劈开，Telegram 会拒绝整条消息。
	tgMessageLimit = 4096
	// tgTypingInterval 是「正在输入…」的重发间隔。
	// Telegram 的 typing 状态只维持约 5 秒，长任务期间需要续。
	tgTypingInterval = 4 * time.Second
	// tgApprovalTimeout 是交互卡片的作答窗口。
	//
	// 超时不是为了「催用户」，而是为了不让轮次无限悬着：
	// 内核的审批等待没有超时（阻塞等 ctx），如果人走开了，这一轮会一直占着。
	// 到点按拒绝收口，模型能继续走下去（而不是卡死），用户回来也能看到
	// 「已超时」的卡片。
	tgApprovalTimeout = 5 * time.Minute
)

// outTarget 是一个会话的投递目标。
type outTarget struct {
	chatID   int64
	threadID int64
}

// cardRef 记录一张已发出的交互卡片，供 settled 时回写状态。
type cardRef struct {
	target    outTarget
	messageID int64
	// text 是卡片发出时的正文。结算时 Telegram 的 edit 必须带正文，
	// 只清键盘也得重发原文——不记住它就只能发空串，那会把卡片内容抹掉。
	text string
}

// questionCard 记下提问卡的内容，供回调时把「第 idx 个选项」翻回答案。
//
// 为什么要存：Telegram 的回调只带回 callback_data（上限 64 字节），装不下
// 题目原文与选项标签；而 RespondQuestions 需要 map[问题文本]答案。
// 存一份是本适配器唯一的可行解。重启后丢失可接受——重启时内核那一轮的
// 提问已经被 cancel，不存在可应答的对象。
type questionCard struct {
	sessionID string
	question  string
	options   []string
}

// outStream 是一个会话的出站状态机。
//
// 一个会话任何时刻只有一轮在跑（DeliveryStartNow 会打断上一轮），
// 所以「当前轮的草稿」可以放在单实例字段上，不需要按 turnID 分桶。
type outStream struct {
	target outTarget
	turnID string

	// replyMessageID 是本轮回复气泡的平台消息 ID；0 表示还没发出去。
	replyMessageID int64
	// buf 是累计的正文。Telegram 只能整条 edit，不能追加，因此必须自己攒。
	buf strings.Builder
	// dirty 表示 buf 有未刷新的内容。
	dirty bool
	// done 表示本轮已收尾，不再刷新。
	done bool
	// lastFlush 是上次 edit 的时刻（节流用）。
	lastFlush time.Time
	// typingTick 是上次发 typing 的时刻。
	typingTick time.Time
}

// ensureOutMaps 惰性初始化出站簿记表。
//
// 必须惰性：测试与「直接构造适配器」的路径不会走 startOutbound，
// 但 handleMessage 依然会 ensureStream 并写这些表——nil map 写入会 panic。
func (a *tgAdapter) ensureOutMaps() {
	if a.outTargets == nil {
		a.outTargets = make(map[string]outStream)
	}
	if a.cards == nil {
		a.cards = make(map[string]cardRef)
	}
	if a.cardOwner == nil {
		a.cardOwner = make(map[string]string)
	}
	if a.questions == nil {
		a.questions = make(map[string]questionCard)
	}
}

// startOutbound 启动出站事件泵。
//
// 一个适配器实例一个泵；泵随 ctx 结束而退出。它不持有会话级订阅——
// 订阅按会话惰性建立（见 ensureStream）。
func (a *tgAdapter) startOutbound(ctx context.Context) {
	a.outMu.Lock()
	a.ensureOutMaps()
	a.outMu.Unlock()

	notable := a.service.SubscribeNotable()
	go func() {
		defer notable.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-notable.C():
				if !ok {
					return
				}
				a.handleNotable(ctx, ev)
			}
		}
	}()

	// 节流刷新器：按固定间隔扫描「脏」的流并 edit。
	//
	// 为什么不在收到每个 text.delta 时直接 edit：模型的增量可能一秒几十个，
	// 每个都 edit 会立刻撞 429，而 429 会让整条消息链被限流。
	// 统一由这个 ticker 决定「此刻该不该刷」，事件处理只负责攒 buf。
	go a.flushLoop(ctx)
}

// ensureStream 为会话建立（或取回）出站状态，并按需订阅它的会话级事件流。
//
// 若该会话已订阅过就不再订阅——重复订阅会让同一段正文被 edit 两遍，
// 表现是「回答在闪」。
func (a *tgAdapter) ensureStream(ctx context.Context, sessionID string, target outTarget) {
	a.outMu.Lock()
	a.ensureOutMaps()
	_, exists := a.outTargets[sessionID]
	if exists {
		// 已知会话：刷新投递目标（同一会话固定对应一个 chat，这里只是兜底）。
		st := a.outTargets[sessionID]
		st.target = target
		a.outTargets[sessionID] = st
		a.outMu.Unlock()
		return
	}
	st := outStream{target: target}
	a.outTargets[sessionID] = st
	a.outMu.Unlock()

	// 会话级订阅：正文增量、思考增量、工具事件都在这里。
	// fromSeq=0 只要新事件——本轮刚由我们提交，不需要重放历史。
	sub := a.service.Subscribe(sessionID, 0)
	go func() {
		defer sub.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-sub.C():
				if !ok {
					return
				}
				a.handleSessionEvent(ctx, sessionID, ev)
			}
		}
	}()
}

// handleSessionEvent 处理一条会话级事件（正文/思考/工具/轮次结束）。
func (a *tgAdapter) handleSessionEvent(ctx context.Context, sessionID string, ev types.TurnEvent) {
	a.outMu.Lock()
	st, ok := a.outTargets[sessionID]
	a.outMu.Unlock()
	if !ok {
		return
	}

	switch ev.Kind {
	case types.EventTurnStarted:
		a.outMu.Lock()
		st.turnID = ev.TurnID
		st.buf.Reset()
		st.replyMessageID = 0
		st.dirty, st.done = false, false
		st.lastFlush = time.Time{}
		a.outTargets[sessionID] = st
		a.outMu.Unlock()
		// 立刻发 typing：用户按下发送后到第一个 token 之间通常有 1-3 秒，
		// 这段沉默不反馈会被当成「没收到」。
		a.api.sendChatAction(ctx, st.target.tg(), "typing")

	case types.EventText:
		var p types.DeltaPayload
		if json.Unmarshal(ev.Payload, &p) != nil || p.Text == "" {
			return
		}
		a.outMu.Lock()
		st, ok = a.outTargets[sessionID]
		if !ok || st.done {
			a.outMu.Unlock()
			return
		}
		st.buf.WriteString(p.Text)
		st.dirty = true
		a.outTargets[sessionID] = st
		a.outMu.Unlock()

	case types.EventTurnFinished:
		var p types.TurnFinishedPayload
		_ = json.Unmarshal(ev.Payload, &p)
		a.finishTurn(ctx, sessionID, p)

	case types.EventReasoning:
		// 思考增量不发给 IM 用户：那是模型的内心活动，对聊天对象是噪音，
		// 而且会比正文早很久到达，看起来像机器人答非所问。
	}
}

// finishTurn 把本轮收尾成最终消息。
func (a *tgAdapter) finishTurn(ctx context.Context, sessionID string, p types.TurnFinishedPayload) {
	a.outMu.Lock()
	st, ok := a.outTargets[sessionID]
	if !ok {
		a.outMu.Unlock()
		return
	}
	st.done = true
	text := st.buf.String()
	msgID := st.replyMessageID
	target := st.target
	a.outTargets[sessionID] = st
	a.outMu.Unlock()

	if strings.TrimSpace(text) == "" {
		// 本轮没有正文（纯工具调用后直接结束，或模型只回了工具）。
		// 不能什么都不发：用户看到「已读不回」。
		text = "（这一轮没有文字回复）"
	}
	if errMsg := finishNotice(p); errMsg != "" {
		text = strings.TrimSpace(text + "\n\n" + errMsg)
	}

	if msgID == 0 {
		// 全程正文都没刷出去过（回答很短、在一个节流窗口内就结束了）。
		a.sendChunked(ctx, target, text)
		return
	}
	// 已有一条气泡：先 edit 成完整内容；超出单条上限时，第一条截断、
	// 其余作为新消息发出（Telegram 没有「续写同一条」的能力）。
	chunks := splitTelegram(text, tgMessageLimit)
	if err := a.api.editMessageText(ctx, target.tg(), msgID, chunks[0]); err != nil {
		a.logf("收尾 edit 失败（session=%s）：%v", sessionID, err)
		// 失败时退化为新发一条，至少内容和用户见上面。
		a.sendChunked(ctx, target, text)
		return
	}
	for _, extra := range chunks[1:] {
		if _, err := a.sendOne(ctx, target, extra, nil); err != nil {
			a.logf("收尾续发失败（session=%s）：%v", sessionID, err)
			return
		}
	}
}

// flushLoop 是节流刷新器。
func (a *tgAdapter) flushLoop(ctx context.Context) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			a.flushOnce(ctx, now)
		}
	}
}

// flushOnce 扫描所有脏流，按节流规则刷新一次。
func (a *tgAdapter) flushOnce(ctx context.Context, now time.Time) {
	type pending struct {
		sessionID string
		st        outStream
	}
	var todo []pending

	var typings []outTarget

	a.outMu.Lock()
	for sid, st := range a.outTargets {
		if st.done {
			continue
		}
		// 长任务期间续发 typing：Telegram 的该状态约 5 秒消失，
		// 模型跑工具时几十秒不出正文，不续发就像掉线了。
		if st.turnID != "" && (st.typingTick.IsZero() || now.Sub(st.typingTick) >= tgTypingInterval) {
			st.typingTick = now
			a.outTargets[sid] = st
			typings = append(typings, st.target)
		}
		if !st.dirty {
			continue
		}
		if !st.lastFlush.IsZero() && now.Sub(st.lastFlush) < tgFlushInterval {
			continue
		}
		todo = append(todo, pending{sessionID: sid, st: st})
	}
	a.outMu.Unlock()

	for _, tgt := range typings {
		a.api.sendChatAction(ctx, tgt.tg(), "typing")
	}

	for _, it := range todo {
		text := it.st.buf.String()
		if strings.TrimSpace(text) == "" {
			continue
		}
		// 流式中途只发第一段：分页续写留到收尾统一做，否则一边追加一边
		// 分页会让气泡顺序跳动。
		chunks := splitTelegram(text, tgMessageLimit)
		first := chunks[0]

		msgID := it.st.replyMessageID
		if msgID == 0 {
			id, err := a.sendOne(ctx, it.st.target, first, nil)
			if err != nil {
				a.logf("流式首条发送失败（session=%s）：%v", it.sessionID, err)
				continue
			}
			a.outMu.Lock()
			cur := a.outTargets[it.sessionID]
			cur.replyMessageID = id
			cur.lastFlush = now
			a.outTargets[it.sessionID] = cur
			a.outMu.Unlock()
			continue
		}
		if err := a.api.editMessageText(ctx, it.st.target.tg(), msgID, first); err != nil {
			// 「message is not modified」是幂等噪音（buf 没变但我们以为变了），
			// 不该刷日志，也不该重试。
			if !isNotModified(err) {
				a.logf("流式 edit 失败（session=%s）：%v", it.sessionID, err)
			}
			continue
		}
		a.outMu.Lock()
		cur := a.outTargets[it.sessionID]
		cur.lastFlush = now
		a.outTargets[it.sessionID] = cur
		a.outMu.Unlock()
	}
}

// sendOne 发一条消息（可带键盘），返回消息 ID。
func (a *tgAdapter) sendOne(ctx context.Context, target outTarget, text string, markup *tgReplyMarkup) (int64, error) {
	return a.api.sendMessageMarkup(ctx, target.tg(), text, markup)
}

// sendChunked 把长文本按上限切成多条发出。
func (a *tgAdapter) sendChunked(ctx context.Context, target outTarget, text string) {
	for _, chunk := range splitTelegram(text, tgMessageLimit) {
		if _, err := a.sendOne(ctx, target, chunk, nil); err != nil {
			a.logf("发送失败：%v", err)
			return
		}
	}
}

// handleNotable 处理跨会话关注事件（交互请求与结算）。
func (a *tgAdapter) handleNotable(ctx context.Context, ev types.TurnEvent) {
	switch ev.Kind {
	case types.EventPermissionAsked:
		var p types.PermissionAskedPayload
		if json.Unmarshal(ev.Payload, &p) != nil {
			return
		}
		a.askPermission(ctx, p)
	case types.EventQuestionAsked:
		var p types.QuestionAskedPayload
		if json.Unmarshal(ev.Payload, &p) != nil {
			return
		}
		a.askQuestions(ctx, p)
	case types.EventPlanApprovalAsked:
		var p types.PlanApprovalAskedPayload
		if json.Unmarshal(ev.Payload, &p) != nil {
			return
		}
		a.askPlanApproval(ctx, p)
	case types.EventPermissionSettled, types.EventQuestionSettled, types.EventPlanApprovalSettled:
		var p types.InteractionSettledPayload
		if json.Unmarshal(ev.Payload, &p) != nil {
			return
		}
		a.settleCard(ctx, p)
	}
}

// askPermission 发权限审批卡片。
func (a *tgAdapter) askPermission(ctx context.Context, p types.PermissionAskedPayload) {
	target, ok := a.targetFor(p.SessionID)
	if !ok {
		return
	}
	// AllowApproval=false：卡片只作告知，不给按钮。
	//
	// 这是「bot 不能在本机执行任意命令」的默认保险：一条被伪造的群消息
	// 若能点「允许」，就等于把本机控制权交出去。
	if !a.spec.Config.AllowApproval {
		text := "【需要授权】" + p.ToolName + "\n" + truncate(p.Reason, 800) +
			"\n\n出于安全考虑，IM 里不能批准这类操作。请到电脑前在 CoFellow 桌面端确认。"
		msgID, err := a.sendOne(ctx, target, text, nil)
		if err != nil {
			a.logf("发送审批提示失败：%v", err)
			return
		}
		a.rememberCard(p.RequestID, p.SessionID, cardRef{target: target, messageID: msgID, text: text})
		return
	}
	text := "【需要授权】" + p.ToolName + "\n" + truncate(p.Reason, 800)
	if p.Input != "" {
		text += "\n\n参数：\n" + truncate(p.Input, 600)
	}
	markup := &tgReplyMarkup{InlineKeyboard: [][]tgInlineButton{{
		{Text: "允许一次", CallbackData: "pm:allow:" + p.RequestID},
		{Text: "拒绝", CallbackData: "pm:deny:" + p.RequestID},
	}}}
	msgID, err := a.sendOne(ctx, target, text, markup)
	if err != nil {
		a.logf("发送审批卡失败：%v", err)
		return
	}
	a.rememberCard(p.RequestID, p.SessionID, cardRef{target: target, messageID: msgID, text: text})
	a.startCardTimer(ctx, "pm", p.RequestID)
}

// askQuestions 发澄清提问卡片。
func (a *tgAdapter) askQuestions(ctx context.Context, p types.QuestionAskedPayload) {
	target, ok := a.targetFor(p.SessionID)
	if !ok {
		return
	}
	if len(p.Questions) == 0 {
		return
	}
	// 只渲染第一道题的选项按钮：Telegram 内联键盘没法表达「多题分步」，
	// 而把多题拼成一组按钮会让 callback_data 无法区分是哪道题。
	// 其余题目以文字列出，用户可自由输入回答（走普通消息）。
	q := p.Questions[0]
	text := "【想确认一下】" + q.Question
	if q.Header != "" {
		text = "【" + q.Header + "】" + q.Question
	}
	if len(p.Questions) > 1 {
		text += "\n\n（还有其他问题："
		for _, extra := range p.Questions[1:] {
			text += "\n· " + extra.Question
		}
		text += "）"
	}

	var markup *tgReplyMarkup
	if len(q.Options) > 0 {
		// 一行一个按钮，最多 8 个：再多用户要滑很久，且 callback_data 长度受限。
		var rows [][]tgInlineButton
		for i, opt := range q.Options {
			if i >= 8 {
				break
			}
			rows = append(rows, []tgInlineButton{{
				Text:         truncate(opt.Label, 40),
				CallbackData: "qs:pick:" + p.RequestID + ":" + itoa(i),
			}})
		}
		markup = &tgReplyMarkup{InlineKeyboard: rows}
	}
	text += "\n\n也可以直接回一条消息说明你的选择。"

	msgID, err := a.sendOne(ctx, target, text, markup)
	if err != nil {
		a.logf("发送提问卡失败：%v", err)
		return
	}
	// 记下题目与选项标签：回调只带索引，答复时需要原文。
	opts := make([]string, 0, len(q.Options))
	for _, o := range q.Options {
		opts = append(opts, o.Label)
	}
	a.outMu.Lock()
	if a.questions == nil {
		a.questions = make(map[string]questionCard)
	}
	a.questions[p.RequestID] = questionCard{sessionID: p.SessionID, question: q.Question, options: opts}
	a.outMu.Unlock()
	a.rememberCard(p.RequestID, p.SessionID, cardRef{target: target, messageID: msgID, text: text})
	a.startCardTimer(ctx, "qs", p.RequestID)
}

// askPlanApproval 发方案审批卡片。
func (a *tgAdapter) askPlanApproval(ctx context.Context, p types.PlanApprovalAskedPayload) {
	target, ok := a.targetFor(p.SessionID)
	if !ok {
		return
	}
	text := "【方案待确认】\n" + truncate(p.Plan, 3000)
	if !a.spec.Config.AllowApproval {
		text += "\n\n出于安全考虑，IM 里不能批准方案。请到电脑前在 CoFellow 桌面端确认。"
		msgID, err := a.sendOne(ctx, target, text, nil)
		if err != nil {
			a.logf("发送方案提示失败：%v", err)
			return
		}
		a.rememberCard(p.RequestID, p.SessionID, cardRef{target: target, messageID: msgID, text: text})
		return
	}
	markup := &tgReplyMarkup{InlineKeyboard: [][]tgInlineButton{{
		{Text: "开始执行", CallbackData: "pl:ok:" + p.RequestID},
		{Text: "驳回", CallbackData: "pl:no:" + p.RequestID},
	}}}
	msgID, err := a.sendOne(ctx, target, text, markup)
	if err != nil {
		a.logf("发送方案卡失败：%v", err)
		return
	}
	a.rememberCard(p.RequestID, p.SessionID, cardRef{target: target, messageID: msgID, text: text})
	a.startCardTimer(ctx, "pl", p.RequestID)
}

// settleCard 把卡片回写成「已处理」状态并清掉键盘。
func (a *tgAdapter) settleCard(ctx context.Context, p types.InteractionSettledPayload) {
	ref, ok := a.forgetCard(p.RequestID)
	if !ok {
		return
	}
	body := appendNote(ref.text, settleNote(p.Outcome))
	_ = a.api.editMessageTextMarkup(ctx, ref.target.tg(), ref.messageID, truncate(body, tgMessageLimit/4), clearInlineKeyboard())
}

// handleCallback 处理内联键盘回调（审批 / 提问 / 方案）。
func (a *tgAdapter) handleCallback(ctx context.Context, cq *tgCallbackQuery) {
	// 先应答，无论后面能否处理：不应答客户端会一直转圈。
	defer func() { _ = a.api.answerCallbackQuery(context.WithoutCancel(ctx), cq.ID, "") }()

	data := cq.Data
	switch {
	case strings.HasPrefix(data, "pm:"):
		a.onPermissionCallback(ctx, cq, strings.TrimPrefix(data, "pm:"))
	case strings.HasPrefix(data, "qs:"):
		a.onQuestionCallback(ctx, cq, strings.TrimPrefix(data, "qs:"))
	case strings.HasPrefix(data, "pl:"):
		a.onPlanCallback(ctx, cq, strings.TrimPrefix(data, "pl:"))
	default:
		a.logf("未知回调数据：%q", truncate(data, 60))
	}
}

// onPermissionCallback 处理审批按钮。
func (a *tgAdapter) onPermissionCallback(ctx context.Context, cq *tgCallbackQuery, rest string) {
	// rest 形如 "allow:req-12" / "deny:req-12"
	verb, requestID, ok := split2(rest)
	if !ok {
		return
	}
	if !a.spec.Config.AllowApproval {
		// 配置可能在中途被改掉（热更），此时按钮已经不该生效。
		a.logf("忽略审批回调：AllowApproval 已关闭（req=%s）", requestID)
		return
	}
	var d permission.Decision
	switch verb {
	case "allow":
		d = permission.Decision{Kind: permission.Allow, Scope: permission.ScopeOnce, Reason: "approved via Telegram"}
	case "deny":
		d = permission.Decision{Kind: permission.Deny, Scope: permission.ScopeOnce, Reason: "denied via Telegram"}
	default:
		return
	}
	if err := a.service.RespondPermission(requestID, d); err != nil {
		a.logf("答复审批失败（req=%s）：%v", requestID, err)
		_ = a.api.answerCallbackQuery(ctx, cq.ID, "这个请求已失效")
		return
	}
	a.noteSettled(requestID, map[string]string{"allow": "已允许", "deny": "已拒绝"}[verb])
}

// onQuestionCallback 处理提问选项按钮。
func (a *tgAdapter) onQuestionCallback(ctx context.Context, cq *tgCallbackQuery, rest string) {
	// rest 形如 "pick:req-12:2"
	verb, remainder, ok := split2(rest)
	if !ok || verb != "pick" {
		return
	}
	requestID, idxStr, ok := split2(remainder)
	if !ok {
		return
	}
	idx := atoi(idxStr)

	// 需要知道题目原文与选项标签才能组出 answers（map[问题文本]答案）。
	sessionID, question, label, ok := a.lookupQuestion(requestID, idx)
	if !ok {
		a.logf("提问回调找不到题目（req=%s idx=%d）", requestID, idx)
		return
	}
	answers := map[string]string{question: label}
	if err := a.service.RespondQuestions(sessionID, requestID, answers); err != nil {
		a.logf("答复提问失败（req=%s）：%v", requestID, err)
		_ = a.api.answerCallbackQuery(ctx, cq.ID, "这个提问已失效")
		return
	}
	a.noteSettled(requestID, "已选择："+label)
}

// onPlanCallback 处理方案审批按钮。
func (a *tgAdapter) onPlanCallback(ctx context.Context, cq *tgCallbackQuery, rest string) {
	verb, requestID, ok := split2(rest)
	if !ok {
		return
	}
	if !a.spec.Config.AllowApproval {
		a.logf("忽略方案回调：AllowApproval 已关闭（req=%s）", requestID)
		return
	}
	sessionID, ok := a.sessionOfCard(requestID)
	if !ok {
		return
	}
	var approved bool
	switch verb {
	case "ok":
		approved = true
	case "no":
		approved = false
	default:
		return
	}
	if err := a.service.RespondPlanApproval(sessionID, requestID, approved, "decided via Telegram"); err != nil {
		a.logf("答复方案失败（req=%s）：%v", requestID, err)
		_ = a.api.answerCallbackQuery(ctx, cq.ID, "这个请求已失效")
		return
	}
	if approved {
		a.noteSettled(requestID, "已批准，开始执行")
	} else {
		a.noteSettled(requestID, "已驳回")
	}
}

// ---- 卡片簿记 ----

// forgetCard 取出并清除卡片及其附属记录（question/owner）。
func (a *tgAdapter) forgetCard(requestID string) (cardRef, bool) {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	ref, ok := a.cards[requestID]
	if ok {
		delete(a.cards, requestID)
	}
	delete(a.cardOwner, requestID)
	delete(a.questions, requestID)
	return ref, ok
}

func (a *tgAdapter) rememberCard(requestID, sessionID string, ref cardRef) {
	a.outMu.Lock()
	if a.cards == nil {
		a.cards = make(map[string]cardRef)
	}
	if a.cardOwner == nil {
		a.cardOwner = make(map[string]string)
	}
	a.cards[requestID] = ref
	a.cardOwner[requestID] = sessionID
	a.outMu.Unlock()
}

// startCardTimer 启动卡片超时：到点按拒绝收口。
//
// 用 service 的答复接口而不是直接改卡片的观感：只有真的把请求答复掉，
// 内核那一轮的阻塞才会解除，模型才能继续走。
func (a *tgAdapter) startCardTimer(ctx context.Context, kind, requestID string) {
	go func() {
		t := time.NewTimer(tgApprovalTimeout)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		// 卡片已经结算过就不再处理（settle 时会从 cards 里删掉）。
		if !a.cardPending(requestID) {
			return
		}
		tctx := context.WithoutCancel(ctx)
		switch kind {
		case "pm":
			_ = a.service.RespondPermission(requestID, permission.Decision{
				Kind: permission.Deny, Scope: permission.ScopeOnce,
				Reason: "超时未在 IM 中处理，按拒绝继续",
			})
		case "qs":
			if sid, ok := a.sessionOfCard(requestID); ok {
				_ = a.service.DeclineQuestions(sid, requestID)
			}
		case "pl":
			if sid, ok := a.sessionOfCard(requestID); ok {
				_ = a.service.RespondPlanApproval(sid, requestID, false, "超时未在 IM 中处理")
			}
		}
		a.noteSettled(requestID, "已超时，按未处理继续")
		_ = tctx
	}()
}

func (a *tgAdapter) cardPending(requestID string) bool {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	_, ok := a.cards[requestID]
	return ok
}

// noteSettled 是「本地已经答复，先一步把卡片写成结果」的快路径。
//
// 为什么不只依赖 settled 事件：那是异步扇出的，卡片会先闪一下空白
// edit（settleCard 清键盘时传了空正文）。这里主动写结果，用户点完立刻看到反馈。
func (a *tgAdapter) noteSettled(requestID, note string) {
	ref, ok := a.forgetCard(requestID)
	if !ok {
		return
	}
	body := appendNote(ref.text, note)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = a.api.editMessageTextMarkup(ctx, ref.target.tg(), ref.messageID, truncate(body, tgMessageLimit/4), clearInlineKeyboard())
}

// targetFor 返回某会话的投递目标。
func (a *tgAdapter) targetFor(sessionID string) (outTarget, bool) {
	if sessionID == "" {
		return outTarget{}, false
	}
	a.outMu.Lock()
	defer a.outMu.Unlock()
	st, ok := a.outTargets[sessionID]
	return st.target, ok
}

// sessionOfCard 从卡片反查所属会话（回调只带 requestID，不带会话）。
func (a *tgAdapter) sessionOfCard(requestID string) (string, bool) {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	sid, ok := a.cardOwner[requestID]
	return sid, ok && sid != ""
}

// lookupQuestion 取提问卡的题目原文与第 idx 个选项的标签。
func (a *tgAdapter) lookupQuestion(requestID string, idx int) (sessionID, question, label string, ok bool) {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	q, exists := a.questions[requestID]
	if !exists || idx < 0 || idx >= len(q.options) {
		return "", "", "", false
	}
	return q.sessionID, q.question, q.options[idx], true
}

// ---- 小工具 ----

// tg 把 outTarget 转成 API 层的投递目标。
func (t outTarget) tg() tgTarget {
	return tgTarget{chatID: t.chatID, threadID: t.threadID}
}

// split2 在第一个冒号处切成两段。
func split2(s string) (string, string, bool) {
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// itoa / atoi 是极小的整数转换，避免为两处调用引入 strconv 的噪音（
// 本文件已有 strings/json/utf8，strconv 只在这里用）。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// finishNotice 把轮次终态翻译成面向用户的一句话。
//
// 只对「用户需要知道」的终态说话：完成不必解释，取消往往是用户自己按的。
func finishNotice(p types.TurnFinishedPayload) string {
	switch types.TurnUsageStatus(p.Status) {
	case types.TurnUsageError:
		title := p.ErrTitle
		if title == "" {
			title = p.ErrMessage
		}
		if title == "" {
			title = "这一轮出错了"
		}
		if p.Retryable {
			title += "（可以直接再发一次试试）"
		}
		return "⚠️ " + truncate(title, 400)
	case types.TurnUsageCancelled:
		return "（这一轮被中断了）"
	}
	return ""
}

// settleNote 把结算结局翻成卡片上的一行字。
func settleNote(outcome string) string {
	switch outcome {
	case types.SettleOutcomeAnswered:
		return "" // 由 noteSettled 写具体结果；这里不覆盖
	case types.SettleOutcomeDeclined:
		return "已忽略"
	case types.SettleOutcomeAuto:
		return "超时未处理，已自动继续"
	}
	return ""
}

// appendNote 在保留原文的前提下追加一行结果。
//
// 为什么不直接覆盖成结论：审批卡片上的「要执行什么、参数是什么」在用户
// 点完之后仍是有用上下文（他可能想回头确认自己批了什么）。
func appendNote(text, note string) string {
	if note == "" {
		return text
	}
	if text == "" {
		return note
	}
	return text + "\n\n" + note
}

// isNotModified 判断是否是「内容没变化」的幂等错误。
func isNotModified(err error) bool {
	return err != nil && strings.Contains(err.Error(), "message is not modified")
}

// truncate 按 rune 截断，避免劈开多字节字符。
func truncate(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes]) + "…"
}

// splitTelegram 把长文本切成不超过 limit 字节的多段。
//
// 切点优先取换行，否则取最后一个能装下的完整 rune 边界——按字节硬切会把
// 一个中文字的 UTF-8 序列劈成两半，Telegram 直接 400。
func splitTelegram(text string, limit int) []string {
	if limit <= 0 {
		limit = tgMessageLimit
	}
	if len(text) <= limit {
		return []string{text}
	}
	var out []string
	rest := text
	for len(rest) > limit {
		cut := limit
		// 回退到 rune 边界。
		for cut > 0 && !utf8.RuneStart(rest[cut]) {
			cut--
		}
		// 在这个窗口内尽量找换行。
		if nl := strings.LastIndexByte(rest[:cut], '\n'); nl > cut/2 {
			cut = nl + 1
		}
		if cut <= 0 {
			cut = limit
			for cut > 0 && !utf8.RuneStart(rest[cut]) {
				cut--
			}
			if cut == 0 {
				cut = limit
			}
		}
		out = append(out, strings.TrimRight(rest[:cut], "\n"))
		rest = rest[cut:]
	}
	if rest != "" {
		out = append(out, rest)
	}
	return out
}
