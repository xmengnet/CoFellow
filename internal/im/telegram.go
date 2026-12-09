package im

// telegram.go：Telegram 入站（getUpdates 长轮询 → Submission）。
//
// # 一条消息的完整链路
//
//	update → Address → RouteKey → LoopGuard → ResolveRoute
//	       → (未绑定则 CreateSession + BindRoute) → Submit(startNow)
//
// 每一步的顺序都不能换，理由写在 dispatch 的注释里。这里只强调一条：
// **去重发生在打断之前**。平台会重投同一条消息（网络抖动、我们 ack 晚了），
// 若先去打断再去重，用户会看到「上一轮被莫名其妙掐断，然后答的还是同一个问题」。
// 服务层的 admit 已经是「幂等 → 打断 → 提交」的顺序（submit.go:249-315），
// 适配器只要保证 IdempotencyKey 稳定即可。
//
// # 为什么 offset 只放内存，不落盘
//
// Telegram 的 getUpdates offset 是**服务端 ack**：传 offset=N 表示「N 之前的
// 更新我已收到，别再给我」。确认是永久的、记在平台侧。因此：
//   - 进程崩溃/重启：offset 归零，但之前确认过的更新平台已经丢弃，只重投
//     「收到了但没确认」的那几条——正是需要补处理的那几条；
//   - 适配器被宿主重启（网络抖动）：同理，只会重投这一小段窗口。
//
// 落盘反而有害：CoFellow 没运行时用户发的消息会被永久跳过，而用户以为机器人
// 收到了。既然平台侧的 ack 语义已经给了正确行为，就不该再叠一层本地游标。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
)

// tgAdapter 是 Telegram 平台的收发循环。
//
// 一个实例对应一次 Run：Run 返回后宿主会重新调工厂建新的，因此这里可以
// 放心把「游标、自身身份」放在字段上，不需要跨实例共享。
type tgAdapter struct {
	spec    AdapterSpec
	api     *tgAPI
	service *service.Service
	guard   *LoopGuard
	logf    func(format string, args ...any)

	// me 是 getMe 的结果，Run 开始时取一次。
	me tgUser
	// offset 是下一次 getUpdates 的游标（= 已确认的最大 update_id + 1）。
	offset int64

	// ---- 出站状态（见 telegram_out.go）----
	//
	// 全部由 outMu 保护：入站 goroutine（建流）、事件泵 goroutine、
	// 节流刷新器 goroutine、卡片超时 goroutine 会并发读写。
	outMu      sync.Mutex
	outTargets map[string]outStream    // sessionID → 该会话的出站状态
	cards      map[string]cardRef      // requestID → 已发出的交互卡片
	cardOwner  map[string]string       // requestID → sessionID（回调时反查会话）
	questions  map[string]questionCard // requestID → 提问卡的题目与选项
}

// newTelegramAdapter 构造 Telegram 适配器。
//
// 构建期就把凭据校验掉：空 token 应当表现为「启动失败 + 明确日志」，
// 而不是每 50 秒打一次 401。
func newTelegramAdapter(spec AdapterSpec) (Adapter, error) {
	token := strings.TrimSpace(spec.Config.Token)
	if token == "" {
		return nil, errors.New("im/telegram: 缺少 bot token")
	}
	logf := spec.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	guard := spec.Guard
	if guard == nil {
		// 单独跑一个适配器（测试、直接构造）时也要有闸；只是它不跨平台共享。
		guard = NewLoopGuard(LoopOptions{})
	}
	return &tgAdapter{
		spec:    spec,
		api:     newTGAPI(token),
		service: spec.Service,
		guard:   guard,
		logf:    func(format string, args ...any) { logf("im/telegram: "+format, args...) },
	}, nil
}

// Platform 实现 Adapter。
func (a *tgAdapter) Platform() string { return PlatformTelegram }

// tgTarget 是一条回复的投递目标（会话 + 话题）。
//
// 单独成一个类型而不是散着传两个 int64：话题（forum 群）必须跟着会话走，
// 漏传会让回复落到群的主话题里，用户找不到。
type tgTarget struct {
	chatID   int64
	threadID int64
}

// Run 实现 Adapter：取自身身份后进入长轮询循环，直到 ctx 被取消。
func (a *tgAdapter) Run(ctx context.Context) error {
	if a.service == nil {
		// 宿主已经在 startLocked 里挡过，这里兜底：没有内核服务就没有会话，
		// 继续跑只会对每条消息打一行错误日志。
		return errors.New("im/telegram: 未接入内核服务")
	}

	me, err := a.api.getMe(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("getMe: %w", err)
	}
	a.me = me
	a.logf("已连接 @%s（id=%d）", me.Username, me.ID)

	// 出站泵：把本轮事件翻译成消息。必须在进入长轮询前启动，
	// 否则第一条消息的正文增量会在订阅建立前就发完（adb 上看是「只回了最后一句话」）。
	a.startOutbound(ctx)

	for {
		if ctx.Err() != nil {
			return nil
		}
		updates, err := a.api.getUpdates(ctx, a.offset)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if backoff, ok := rateLimitWait(err); ok {
				// 429：等平台要求的时长再继续。返回给宿主的退避是 1s→60s 的
				// 指数增长，遇到限流立刻重启会越撞越久。
				a.logf("%v", err)
				if !sleepCtx(ctx, backoff) {
					return nil
				}
				continue
			}
			if errors.Is(err, context.DeadlineExceeded) {
				// 长轮询本身到点返回属于正常（不该发生，但代理层可能提前断），
				// 不值得让宿主退避重启。
				continue
			}
			return fmt.Errorf("getUpdates: %w", err)
		}
		for _, u := range updates {
			if ctx.Err() != nil {
				return nil
			}
			// 游标先行推进：即使这一条处理失败也不重投。
			// 反例（先处理再推进）：一条畸形 update 会让循环原地打转，
			// 后面所有消息都收不到，且日志被同一条错误刷满。
			if u.UpdateID >= a.offset {
				a.offset = u.UpdateID + 1
			}
			a.handleUpdate(ctx, u)
		}
	}
}

// rateLimitWait 把 429 错误翻成需要等待的时长。
func rateLimitWait(err error) (time.Duration, bool) {
	var te *tgError
	if !errors.As(err, &te) || te.Code != tgCodeRateLimit {
		return 0, false
	}
	wait := time.Duration(te.RetryAfter) * time.Second
	if wait <= 0 {
		wait = 3 * time.Second
	}
	return wait, true
}

// handleUpdate 分发一条平台更新。任何错误都只记日志，不中断循环。
func (a *tgAdapter) handleUpdate(ctx context.Context, u tgUpdate) {
	switch {
	case u.Message != nil:
		a.handleMessage(ctx, u.UpdateID, u.Message)
	case u.CallbackQuery != nil:
		a.handleCallback(ctx, u.CallbackQuery)
	default:
		// edited_message 之类我们没订阅的更新：静默丢弃。
	}
}

// handleMessage 处理一条普通消息。
func (a *tgAdapter) handleMessage(ctx context.Context, updateID int64, m *tgMessage) {
	if m.From == nil || m.From.IsBot {
		// 另一个 bot 说的话不当作人类输入。
		//
		// 为什么不直接 return 而是记日志：群里有别的助手 bot 时，用户会
		// 问「为什么我的两个 bot 不互相配合」——日志里能查到「收到了但按
		// 规则忽略」，比无声无息好。
		a.guard.Observe(a.routeKeyOf(m), false)
		if m.From != nil && m.From.IsBot {
			a.logf("忽略来自 bot 的消息（update=%d）", updateID)
		}
		return
	}

	addr := Address{
		Platform: PlatformTelegram,
		BotID:    fmt.Sprintf("%d", a.me.ID),
		ChatType: normalizeChatType(m.Chat.Type),
		ChatID:   fmt.Sprintf("%d", m.Chat.ID),
		ThreadID: threadIDString(m.MessageThreadID),
		UserID:   fmt.Sprintf("%d", m.From.ID),
	}

	// 1) 路由键。算不出来就丢弃——绝不回落到默认会话（routekey.go 的注释）。
	routeKey, err := RouteKey(addr)
	if err != nil {
		a.logf("无法解析会话地址（update=%d）：%v", updateID, err)
		return
	}

	// 2) 群聊必须 @ 提及才处理（gateway spec §7）。私聊每句都是对 bot 说的。
	if addr.ChatType != ChatTypePrivate && !a.mentioned(m) {
		return
	}

	// 3) 回声闸。放在「解析出路由键」之后、「提交」之前：闸是按路由键隔离的，
	// 而提交会真的起跑一轮。
	decision := a.guard.Observe(routeKey, true)
	if decision.Drop {
		if decision.Notify {
			a.replyPlain(ctx, m, decision.Reason)
		}
		return
	}

	text := stripMentions(m.bodyText(), m.bodyEntities())
	text = strings.TrimSpace(text)

	// 4) 内置命令。它们不该变成模型轮次（「/start」当成任务发给模型是浪费
	// 且答得很奇怪），因此在这里拦掉。
	if cmd, ok := parseTelegramCommand(text); ok {
		a.handleCommand(ctx, cmd, routeKey, m)
		return
	}

	if text == "" {
		// 只有 @ 没有内容，或纯媒体消息（附件入站由 S9/后续补齐）。
		// 不提交空输入：那会让模型凭空开一轮，账单与上下文都白花。
		a.replyPlain(ctx, m, "有什么可以帮你？直接把问题发给我就行。")
		return
	}

	// 5) 路由 → 会话。首次消息新建会话并绑定。
	sessionID, err := a.sessionFor(ctx, routeKey, addr, text)
	if err != nil {
		a.logf("准备会话失败（update=%d）：%v", updateID, err)
		a.replyPlain(ctx, m, "暂时无法开始这个对话："+err.Error())
		return
	}

	// 6) 建立出站订阅。必须在 Submit 之前：Submit 会立刻起跑，
	// 慢一步就可能错过 turn.started 与最初几段正文增量，
	// 表现是「机器人只回了最后一句」。
	a.ensureStream(ctx, sessionID, outTarget{
		chatID:   m.Chat.ID,
		threadID: m.MessageThreadID,
	})

	// 7) 提交。startNow = 聊天式：立刻回应，打断正在跑的那一轮
	// （gateway spec §0 的 busy 投递策略表）。
	res, err := a.service.Submit(ctx, service.Submission{
		SessionID:      sessionID,
		Content:        types.NewTextContent(text),
		DisplayText:    text,
		Channel:        Channel(PlatformTelegram),
		Origin:         originFor(addr, sessionID, m),
		Delivery:       agentsession.DeliveryStartNow,
		IdempotencyKey: fmt.Sprintf("telegram:%d", updateID),
		ClientRef:      fmt.Sprintf("tg:%d:%d", m.Chat.ID, m.MessageID),
	})
	if err != nil {
		a.logf("提交失败（update=%d session=%s）：%v", updateID, sessionID, err)
		return
	}
	if res.Duplicate {
		// 平台重投：回复已经发过了，再发一次就是重复回答。
		a.logf("忽略重投（update=%d session=%s）", updateID, sessionID)
		return
	}
	_ = a.service.TouchRoute(routeKey)
}

// sessionFor 返回该路由键上的会话，未绑定时新建并绑定。
//
// 首建是两步（建会话 + 绑定），并发下可能两个 goroutine 都建了会话。
// BindRoute 的「首次为准」语义让输的一方拿到赢家的 ID，随后把自己多建的那个
// 会话删掉会牵扯到删除语义与审计，这里选择留空会话而不是删——列表里多一个
// 空会话是可见的、可手动清理的，比在删除路径上冒险好。
func (a *tgAdapter) sessionFor(ctx context.Context, routeKey string, addr Address, text string) (string, error) {
	if id, ok, err := a.service.ResolveRoute(routeKey); err != nil {
		return "", err
	} else if ok && id != "" {
		return id, nil
	}

	workspace := a.spec.Config.ExpandWorkspace()
	sess, err := a.service.CreateSession(ctx, service.CreateSessionRequest{
		WorkspacePath: workspace,
		Channel:       Channel(PlatformTelegram),
		DisplayText:   text,
	})
	if err != nil {
		return "", err
	}
	finalID, err := a.service.BindRoute(routeKey, sess.ID)
	if err != nil {
		return "", err
	}
	if finalID != sess.ID {
		a.logf("并发首建：改用已绑定的会话 %s（本进程新建的 %s 未使用）", finalID, sess.ID)
	}
	return finalID, nil
}

// handleCommand 处理内置斜杠命令。
func (a *tgAdapter) handleCommand(ctx context.Context, cmd string, routeKey string, m *tgMessage) {
	switch cmd {
	case "start", "help":
		a.replyPlain(ctx, m, telegramHelpText)
	case "new", "reset":
		// 解绑后下一条消息会新建会话。不立刻建：用户可能只是想清掉上下文，
		// 真的发了消息再建，避免列表里堆一个空会话。
		if err := a.service.UnbindRoute(routeKey); err != nil {
			a.logf("解绑路由失败：%v", err)
			a.replyPlain(ctx, m, "重置失败，请稍后再试。")
			return
		}
		a.replyPlain(ctx, m, "好，已开启新对话。之前的内容不会带进下一轮。")
	default:
		a.replyPlain(ctx, m, "不认识这个命令。发 /help 看用法。")
	}
}

// telegramHelpText 是 /start 与 /help 的回复。
//
// 刻意不提「权限审批」「工作区路径」这类配置项：用户在聊天窗口里改不了它们，
// 提了只会引出一串「怎么改」的追问。
const telegramHelpText = `我是运行在你电脑上的 CoFellow，收到的消息会直接交给本地 Agent 处理，用的就是桌面端那份会话与工具。

· 直接发问题即可开始，我会在当前对话里保持上下文
· /new 开启新对话（丢弃上文）
· 群聊里需要 @我 才会回应

提醒：我能在你的电脑上读写文件、执行命令。请只在你自己的群里使用。`

// mention 判定 ----

// mentioned 报告本条消息是否 @ 了本 bot。
//
// 用实体而不是「文本里包含 @username」：后者会把 `@mybot` 出现在代码块、
// 引用的他人消息、或 `@mybot2` 里都算命中，导致没有任何人叫它时它也抢答。
func (a *tgAdapter) mentioned(m *tgMessage) bool {
	if a.me.Username == "" {
		// getMe 没给 username：无法判定被提及，宁可让用户发现「群里不回应」
		// 也不要让它对所有群消息都抢答。
		return false
	}
	body := m.bodyText()
	for _, e := range m.bodyEntities() {
		switch e.Type {
		case "mention":
			name := strings.TrimPrefix(utf16Slice(body, e.Offset, e.Length), "@")
			if strings.EqualFold(name, a.me.Username) {
				return true
			}
		case "text_mention":
			// 没有 @username 的用户（老客户端）走这条，带的是 User 对象。
			if e.User != nil && e.User.ID == a.me.ID {
				return true
			}
		}
	}
	return false
}

// stripMentions 去掉正文里的 @ 提及片段。
//
// 目的只有一个：让会话标题与模型输入干净。`@mybot 看下这个报错` 派生的标题
// 会是「@mybot 看下这个报错」，列表里一排都以 @mybot 开头，认不出是哪件事。
// 只剥 mention / text_mention，不动代码块里的 @xxx 文本（那些没有实体）。
func stripMentions(text string, entities []tgMessageEntity) string {
	var spans [][2]int // UTF-16 区间
	for _, e := range entities {
		if e.Type == "mention" || e.Type == "text_mention" {
			spans = append(spans, [2]int{e.Offset, e.Offset + e.Length})
		}
	}
	if len(spans) == 0 {
		return text
	}
	// 按 UTF-16 下标重建：边走 rune 边累加 utf16 宽度，落在任一区间内的跳过。
	var b strings.Builder
	pos := 0
	for _, r := range text {
		width := len(utf16.Encode([]rune{r}))
		if !inSpans(pos, pos+width, spans) {
			b.WriteRune(r)
		}
		pos += width
	}
	return b.String()
}

// inSpans 报告 [start,end) 是否与任一区间相交。
//
// 用相交而不是包含：实体区间理论上与 rune 边界对齐，但平台对 emoji 的处理
// 偶尔会切在代理对中间，相交判定至少不会漏剥也不会 panic。
func inSpans(start, end int, spans [][2]int) bool {
	for _, s := range spans {
		if start < s[1] && end > s[0] {
			return true
		}
	}
	return false
}

// utf16Slice 按 UTF-16 码元下标截取子串（Telegram 实体用的就是这个单位）。
func utf16Slice(text string, offset, length int) string {
	if offset < 0 || length <= 0 {
		return ""
	}
	units := utf16.Encode([]rune(text))
	if offset >= len(units) {
		return ""
	}
	end := offset + length
	if end > len(units) {
		end = len(units)
	}
	return string(utf16.Decode(units[offset:end]))
}

// parseTelegramCommand 识别 `/cmd` 与 `/cmd@botname`。
//
// 私聊里平台只发 `/help`，群里会带上 `@botname` 后缀，两种都要认。
func parseTelegramCommand(text string) (string, bool) {
	if !strings.HasPrefix(text, "/") {
		return "", false
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return "", false
	}
	cmd := strings.TrimPrefix(fields[0], "/")
	if i := strings.IndexByte(cmd, '@'); i >= 0 {
		cmd = cmd[:i]
	}
	if cmd == "" {
		return "", false
	}
	return strings.ToLower(cmd), true
}

// 小工具 ----

// normalizeChatType 把平台的 chat.type 归一到三个取值。
//
// 认不出的类型按群聊处理（更保守：要求 @ 提及，宁可少答也不抢答）。
func normalizeChatType(platformType string) string {
	switch strings.ToLower(strings.TrimSpace(platformType)) {
	case "private":
		return ChatTypePrivate
	case "channel":
		return ChatTypeChannel
	default:
		return ChatTypeGroup
	}
}

// threadIDString 把话题 ID 转成路由键用的字符串（0 表示不在话题里）。
func threadIDString(id int64) string {
	if id <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", id)
}

// routeKeyOf 尽力算出路由键（诊断用；算不出来返回空串）。
func (a *tgAdapter) routeKeyOf(m *tgMessage) string {
	if m == nil {
		return ""
	}
	addr := Address{
		Platform: PlatformTelegram,
		BotID:    fmt.Sprintf("%d", a.me.ID),
		ChatType: normalizeChatType(m.Chat.Type),
		ChatID:   fmt.Sprintf("%d", m.Chat.ID),
		ThreadID: threadIDString(m.MessageThreadID),
	}
	if m.From != nil {
		addr.UserID = fmt.Sprintf("%d", m.From.ID)
	}
	key, err := RouteKey(addr)
	if err != nil {
		return ""
	}
	return key
}

// originFor 构造写给模型的来源事实。
//
// IMPlatform / IMChat / IMSender 存**可读名**而不是平台数字 ID：
// 这三个字段只用于 WireNote 的事实陈述，模型不需要也不该拿到平台 ID
// （见 types.MessageOrigin 的字段注释）。归属判定早就由路由键决定了。
func originFor(addr Address, sessionID string, m *tgMessage) *types.MessageOrigin {
	origin := &types.MessageOrigin{
		Kind:       addr.OriginKind(),
		SessionID:  sessionID,
		IMPlatform: PlatformTelegram,
	}
	if m != nil {
		origin.IMChat = m.Chat.chatTitle()
		origin.IMSender = m.From.displayName()
	}
	return origin
}

// replyPlain 直接发一条纯文本（不经过轮次）。
//
// 用于命令确认、闸门提示、失败说明：这些都不是模型的输出，走 Submit 会
// 凭空开一轮。发送失败只记日志——用户至少能看到自己发的消息没回复。
func (a *tgAdapter) replyPlain(ctx context.Context, m *tgMessage, text string) {
	if m == nil || text == "" {
		return
	}
	target := tgTarget{chatID: m.Chat.ID, threadID: m.MessageThreadID}
	if _, err := a.api.sendMessage(ctx, target, text); err != nil {
		a.logf("发送提示消息失败：%v", err)
	}
}
