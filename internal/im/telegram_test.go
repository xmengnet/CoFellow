package im

// telegram_test.go：Telegram 入站的三条硬约束。
//
// 全部用 httptest 假端点 + 真实 tgAPI + 真实 service + SQLite 存储：
// 只替换「平台」这一层，其余全是生产路径。这样能一次锁住三件事：
//  1. 路由键稳定（同一个私聊连发两条 → 同一个会话，不会每条新开）；
//  2. 平台重投不重复起跑（同一 update_id 提交两次只跑一轮）；
//  3. 群聊必须 @ 才响应（没人叫它时不许抢答）。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

// ---- 假 Telegram 服务端 ----

// fakeTelegram 是一个只认识四种方法的 Bot API 端点。
type fakeTelegram struct {
	server *httptest.Server

	mu       sync.Mutex
	sent     []string // 所有 sendMessage 的正文
	edited   []string // 所有 editMessageText 的正文
	answered []string // answerCallbackQuery 的 callback id
	failSend bool     // true 时 sendMessage 返回业务错误（验证失败只记日志不 panic）
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	t.Helper()
	f := &fakeTelegram{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 路径形如 /bot<token>/<method>。这里刻意不校验 token：
		// token 不外泄是 telegram_api.go 里 redactErr 的职责，另有单测覆盖。
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		var result any
		switch method {
		case "getMe":
			result = map[string]any{"id": 424242, "is_bot": true, "first_name": "CoFellow", "username": "cofellow_bot"}
		case "sendMessage":
			var p tgSendMessageParams
			_ = json.NewDecoder(r.Body).Decode(&p)
			f.mu.Lock()
			if f.failSend {
				f.mu.Unlock()
				writeTGError(w, 400, "chat not found")
				return
			}
			f.sent = append(f.sent, p.Text)
			id := len(f.sent)
			f.mu.Unlock()
			result = map[string]any{"message_id": id, "chat": map[string]any{"id": p.ChatID, "type": "private"}}
		case "editMessageText":
			var p tgEditMessageParams
			_ = json.NewDecoder(r.Body).Decode(&p)
			f.mu.Lock()
			f.edited = append(f.edited, p.Text)
			f.mu.Unlock()
			result = map[string]any{"message_id": p.MessageID}
		case "sendChatAction":
			// 「正在输入…」是纯装饰，不统计也不断言。
			result = true
		case "answerCallbackQuery":
			var p struct {
				CallbackQueryID string `json:"callback_query_id"`
				Text            string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&p)
			f.mu.Lock()
			f.answered = append(f.answered, p.CallbackQueryID)
			f.mu.Unlock()
			result = true
		default:
			writeTGError(w, 404, "not found")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(f.server.Close)
	return f
}

// writeTGError 按 Bot API 的约定回 200 + ok=false 表达业务错误。
func writeTGError(w http.ResponseWriter, code int, desc string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok": false, "error_code": code, "description": desc,
	})
}

func (f *fakeTelegram) sentTexts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

func (f *fakeTelegram) setFailSend(v bool) {
	f.mu.Lock()
	f.failSend = v
	f.mu.Unlock()
}

// ---- 测试用 runner ----

// stubTurnRunner 是最小 TurnRunner：只统计起跑次数并留下最后一次输入。
type stubTurnRunner struct {
	started atomic.Int32
	last    atomic.Value // string
}

func (r *stubTurnRunner) ExecuteTurnWithContent(_ context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	r.started.Add(1)
	r.last.Store(content.PlainText())
	return append(history, types.ModelMessage{
		Role:    types.RoleAssistant,
		Content: types.NewTextContent("stub reply"),
	}), nil
}

func (r *stubTurnRunner) TurnAddedMessages() []types.ModelMessage {
	return []types.ModelMessage{{Role: types.RoleAssistant, Content: types.NewTextContent("stub reply")}}
}
func (r *stubTurnRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }
func (r *stubTurnRunner) Steer(types.ModelMessageContent) error       { return nil }
func (r *stubTurnRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (r *stubTurnRunner) LastTurnUsage() types.TokenUsage { return types.TokenUsage{} }
func (r *stubTurnRunner) LastPromptTokens() int           { return 0 }
func (r *stubTurnRunner) LastContextBreakdown() types.ContextBreakdown {
	return types.ContextBreakdown{}
}
func (r *stubTurnRunner) SetModel(loop.ModelClient)                            {}
func (r *stubTurnRunner) SetModelInfo(string, string)                          {}
func (r *stubTurnRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (r *stubTurnRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (r *stubTurnRunner) HasMemory() bool                                      { return false }
func (r *stubTurnRunner) ModelIdentity() (string, string)                      { return "", "" }
func (r *stubTurnRunner) ResetMachine()                                        {}

var _ agentsession.TurnRunner = (*stubTurnRunner)(nil)

// ---- 装配 ----

// newTestAdapter 造一个「真实客户端 + 真实服务 + SQLite 持久层」的适配器。
//
// 刻意用 SQLite 而不是内存桩：幂等表与路由表都是**存储可选接口**，
// 用内存桩测不到「进程重启后仍能去重/仍记得路由」这条真正要紧的性质。
func newTestAdapter(t *testing.T, fake *fakeTelegram) (*tgAdapter, *stubTurnRunner) {
	t.Helper()
	dir := t.TempDir()
	store, err := sessionstore.NewSqliteSessionStore(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatalf("sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	runner := &stubTurnRunner{}
	svc := service.New(service.Deps{
		Store: store,
		Runners: func(string, string) agentsession.TurnRunner {
			return runner
		},
		// 关掉中途检查点：ticker 会干扰「跑了几轮」的断言。
		CheckpointInterval: -1,
	})

	built, err := newTelegramAdapter(AdapterSpec{
		Platform: PlatformTelegram,
		Config:   config.BotPlatformConfig{Enabled: true, Token: "test-token", WorkspacePath: dir},
		Service:  svc,
	})
	if err != nil {
		t.Fatalf("newTelegramAdapter: %v", err)
	}
	a := built.(*tgAdapter)
	a.api.baseURL = fake.server.URL
	// getMe 的真实往返走假端点，与 Run 的顺序一致（先取身份再收消息）。
	me, err := a.api.getMe(context.Background())
	if err != nil {
		t.Fatalf("getMe: %v", err)
	}
	a.me = me
	return a, runner
}

// tgMsg 造一条私聊消息。
func tgMsg(updateID, chatID int64, text string) tgUpdate {
	return tgUpdate{
		UpdateID: updateID,
		Message: &tgMessage{
			MessageID: updateID,
			From:      &tgUser{ID: chatID, FirstName: "张三", Username: "zhangsan"},
			Chat:      tgChat{ID: chatID, Type: "private"},
			Date:      1700000000,
			Text:      text,
		},
	}
}

// waitStarted 等 runner 起跑至少 n 次（Submit 是异步的）。
func waitStarted(t *testing.T, runner *stubTurnRunner, n int32) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runner.started.Load() >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("runner started %d times, want at least %d", runner.started.Load(), n)
}

// ---- 行为断言 ----

// TestTelegramReusesSessionForSameChat 同一私聊连发两条 → 同一个会话。
//
// 这是「路由键是纯函数」的直接验收：若每条都新建会话，用户在 TG 里就会
// 得到一串互不相干的单句对话，上下文完全接不上。
func TestTelegramReusesSessionForSameChat(t *testing.T) {
	fake := newFakeTelegram(t)
	a, runner := newTestAdapter(t, fake)
	ctx := context.Background()

	a.handleUpdate(ctx, tgMsg(1, 777, "第一句话"))
	waitStarted(t, runner, 1)
	a.handleUpdate(ctx, tgMsg(2, 777, "第二句话"))
	waitStarted(t, runner, 2)

	key, err := RouteKey(Address{
		Platform: PlatformTelegram, BotID: "424242", ChatType: ChatTypePrivate,
		ChatID: "777", UserID: "777",
	})
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	sessionID, ok, err := a.service.ResolveRoute(key)
	if err != nil || !ok || sessionID == "" {
		t.Fatalf("route not bound: ok=%v id=%q err=%v", ok, sessionID, err)
	}

	// 两条消息都在同一个会话里：会话历史应当有两个用户提问。
	sess, err := a.service.LoadSession(sessionID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	userTurns := 0
	for _, m := range sess.Messages {
		if m.Role == types.RoleUser && !m.Synthetic {
			userTurns++
		}
	}
	if userTurns != 2 {
		t.Fatalf("session has %d user messages, want 2 (messages: %v)", userTurns, sess.Messages)
	}
}

// TestTelegramDuplicateUpdateRunsOnce 平台重投同一 update_id 时只跑一轮。
//
// 这条是 gateway spec §7 的硬要求：去重必须发生在打断之前。
// 适配器层能保证的就是 IdempotencyKey 稳定，因此这里断言「第二次不增加起跑数」。
func TestTelegramDuplicateUpdateRunsOnce(t *testing.T) {
	fake := newFakeTelegram(t)
	a, runner := newTestAdapter(t, fake)
	ctx := context.Background()

	update := tgMsg(10, 888, "只该跑一次")
	a.handleUpdate(ctx, update)
	waitStarted(t, runner, 1)
	// 等这一轮收尾：进程内幂等记录会随收尾回收，第二次提交因此落到
	// 持久幂等表——正是「重启后仍能去重」的同一条路径。
	time.Sleep(200 * time.Millisecond)

	a.handleUpdate(ctx, update)
	time.Sleep(300 * time.Millisecond)

	if got := runner.started.Load(); got != 1 {
		t.Fatalf("duplicate update started %d turns, want 1", got)
	}
}

// TestTelegramGroupRequiresMention 群里没 @ 就不响应；@ 了才提交，且提及被剥掉。
func TestTelegramGroupRequiresMention(t *testing.T) {
	fake := newFakeTelegram(t)
	a, runner := newTestAdapter(t, fake)
	ctx := context.Background()

	group := func(updateID int64, text string, entities []tgMessageEntity) tgUpdate {
		return tgUpdate{UpdateID: updateID, Message: &tgMessage{
			MessageID: updateID,
			From:      &tgUser{ID: 555, FirstName: "李四"},
			Chat:      tgChat{ID: -1001, Type: "supergroup", Title: "测试群"},
			Text:      text,
			Entities:  entities,
		}}
	}

	a.handleUpdate(ctx, group(20, "大家好，随便聊聊", nil))
	time.Sleep(200 * time.Millisecond)
	if got := runner.started.Load(); got != 0 {
		t.Fatalf("un-mentioned group message started %d turns, want 0", got)
	}

	// "@cofellow_bot 看下这个报错"：mention 实体覆盖前 13 个 UTF-16 码元
	// （"@cofellow_bot" = 13 个字符）。
	mention := tgMessageEntity{Type: "mention", Offset: 0, Length: 13}
	a.handleUpdate(ctx, group(21, "@cofellow_bot 看下这个报错", []tgMessageEntity{mention}))
	waitStarted(t, runner, 1)

	if got, _ := runner.last.Load().(string); got != "看下这个报错" {
		t.Fatalf("model got %q, want the mention stripped", got)
	}
}

// TestTelegramBotMessageIgnored 别的 bot 说的话不当作人类输入。
func TestTelegramBotMessageIgnored(t *testing.T) {
	fake := newFakeTelegram(t)
	a, runner := newTestAdapter(t, fake)
	ctx := context.Background()

	update := tgMsg(25, 321, "我是另一个 bot")
	update.Message.From.IsBot = true
	a.handleUpdate(ctx, update)
	time.Sleep(200 * time.Millisecond)

	if got := runner.started.Load(); got != 0 {
		t.Fatalf("bot message started %d turns, want 0", got)
	}
}

// TestTelegramCommandDoesNotStartTurn 内置命令不产生模型轮次。
func TestTelegramCommandDoesNotStartTurn(t *testing.T) {
	fake := newFakeTelegram(t)
	a, runner := newTestAdapter(t, fake)
	ctx := context.Background()

	a.handleUpdate(ctx, tgMsg(30, 999, "/help"))
	time.Sleep(200 * time.Millisecond)

	if got := runner.started.Load(); got != 0 {
		t.Fatalf("/help started %d turns, want 0", got)
	}
	if texts := fake.sentTexts(); len(texts) != 1 {
		t.Fatalf("expected exactly 1 help reply, got %d (%v)", len(texts), texts)
	}
}

// TestTelegramNewUnbindsRoute /new 解绑后，下一条消息会落到新会话。
func TestTelegramNewUnbindsRoute(t *testing.T) {
	fake := newFakeTelegram(t)
	a, runner := newTestAdapter(t, fake)
	ctx := context.Background()

	a.handleUpdate(ctx, tgMsg(50, 4242, "第一个话题"))
	waitStarted(t, runner, 1)

	key, err := RouteKey(Address{
		Platform: PlatformTelegram, BotID: "424242", ChatType: ChatTypePrivate,
		ChatID: "4242", UserID: "4242",
	})
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	first, ok, _ := a.service.ResolveRoute(key)
	if !ok {
		t.Fatal("route not bound after first message")
	}

	a.handleUpdate(ctx, tgMsg(51, 4242, "/new"))
	time.Sleep(100 * time.Millisecond)
	if _, bound, _ := a.service.ResolveRoute(key); bound {
		t.Fatal("/new 之后路由仍然绑定着")
	}

	a.handleUpdate(ctx, tgMsg(52, 4242, "第二个话题"))
	waitStarted(t, runner, 2)
	second, ok, _ := a.service.ResolveRoute(key)
	if !ok || second == first {
		t.Fatalf("/new 之后应落到新会话：first=%q second=%q ok=%v", first, second, ok)
	}
}

// TestTelegramSendFailureIsLogged 发送失败不得中断分发（只记日志）。
func TestTelegramSendFailureIsLogged(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	fake.setFailSend(true)

	// 不该 panic，也不该阻塞。
	a.handleUpdate(context.Background(), tgMsg(40, 1234, "/help"))
}

// ---- 纯函数 ----

func TestParseTelegramCommand(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"/help", "help", true},
		{"/HELP", "help", true},
		{"/new@cofellow_bot", "new", true},
		{"/start extra args", "start", true},
		{"普通消息", "", false},
		{" /help", "", false}, // 前导空格不算命令（TG 也不会这样发）
		{"/", "", false},
	}
	for _, c := range cases {
		got, ok := parseTelegramCommand(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("parseTelegramCommand(%q) = (%q,%v), want (%q,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestStripMentions(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		entities []tgMessageEntity
		want     string
	}{
		{"无实体", "@notamention 你好", nil, "@notamention 你好"},
		{"前缀提及", "@bot 看下报错", []tgMessageEntity{{Type: "mention", Offset: 0, Length: 4}}, " 看下报错"},
		{"中间提及", "麻烦 @bot 看下", []tgMessageEntity{{Type: "mention", Offset: 3, Length: 4}}, "麻烦  看下"},
		{"text_mention", "@某人 看下", []tgMessageEntity{{Type: "text_mention", Offset: 0, Length: 3}}, " 看下"},
		// 代码块里的 @xxx 没有实体，必须原样保留。
		{"无实体的 at", "```\n@scope/pkg\n```", nil, "```\n@scope/pkg\n```"},
		// emoji 占两个 UTF-16 码元：偏移按码元算，剥完不该吃掉 emoji。
		{"emoji 前后", "🙂 @bot 你好", []tgMessageEntity{{Type: "mention", Offset: 3, Length: 4}}, "🙂  你好"},
	}
	for _, c := range cases {
		if got := stripMentions(c.text, c.entities); got != c.want {
			t.Errorf("%s: stripMentions = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestUTF16Slice(t *testing.T) {
	// "🙂ab"：emoji 占 [0,2)，a=[2,3)，b=[3,4)。
	cases := []struct {
		offset, length int
		want           string
	}{
		{0, 2, "🙂"},
		{2, 1, "a"},
		{0, 4, "🙂ab"},
		{0, 0, ""},
		{-1, 2, ""},
		{10, 2, ""},
	}
	for _, c := range cases {
		if got := utf16Slice("🙂ab", c.offset, c.length); got != c.want {
			t.Errorf("utf16Slice(offset=%d,len=%d) = %q, want %q", c.offset, c.length, got, c.want)
		}
	}
}

func TestNormalizeChatType(t *testing.T) {
	cases := map[string]string{
		"private":    ChatTypePrivate,
		"group":      ChatTypeGroup,
		"supergroup": ChatTypeGroup,
		"channel":    ChatTypeChannel,
		"unknown":    ChatTypeGroup, // 认不出的按群聊处理：更保守
		"":           ChatTypeGroup,
	}
	for in, want := range cases {
		if got := normalizeChatType(in); got != want {
			t.Errorf("normalizeChatType(%q) = %q, want %q", in, got, want)
		}
	}
}

// ---- 构建期与注册表 ----

// TestTelegramAdapterMissingTokenFailsAtBuild 空 token 在构建期就失败，
// 否则表现是每 50 秒一次 401，而不是一条明确的启动日志。
func TestTelegramAdapterMissingTokenFailsAtBuild(t *testing.T) {
	if _, err := newTelegramAdapter(AdapterSpec{Platform: PlatformTelegram}); err == nil {
		t.Fatal("empty token must fail at build time")
	}
}

// TestTelegramAdapterNilServiceFails 没有内核服务时 Run 应明确报错，
// 而不是每条消息打一行「提交失败」。
func TestTelegramAdapterNilServiceFails(t *testing.T) {
	built, err := newTelegramAdapter(AdapterSpec{
		Platform: PlatformTelegram,
		Config:   config.BotPlatformConfig{Enabled: true, Token: "x"},
	})
	if err != nil {
		t.Fatalf("build should succeed (validation is at Run): %v", err)
	}
	err = built.Run(context.Background())
	if err == nil {
		t.Fatal("Run without service must return an error")
	}
	if !strings.Contains(err.Error(), "未接入内核服务") {
		t.Fatalf("error = %q, want it to mention 未接入内核服务", err)
	}
}

// TestBuiltinAdaptersHasTelegram 确认注册表真的接上了。
// 漏接线（例如把 init() 注册删掉）的表现是「机器人静默不上线」，必须有用例兜住。
func TestBuiltinAdaptersHasTelegram(t *testing.T) {
	if _, err := builtinAdapters(AdapterSpec{
		Platform: PlatformTelegram,
		Config:   config.BotPlatformConfig{Enabled: true, Token: "x"},
	}); err != nil {
		t.Fatalf("builtin telegram adapter not registered: %v", err)
	}
	if _, err := builtinAdapters(AdapterSpec{Platform: PlatformFeishu}); err == nil {
		t.Fatal("feishu 尚未实现，应当返回明确错误而不是静默成功")
	}
}

// TestRedactErrDropsToken 是凭据安全的关键回归：任何错误都不得带出 URL。
//
// Telegram 的 bot token 就编在请求 URL 路径里，一条
// `log.Printf("%v", err)` 就能把凭据写进日志文件。
func TestRedactErrDropsToken(t *testing.T) {
	secret := "123456:AAE-super-secret-token"
	err := &url.Error{
		Op:  "Post",
		URL: "https://api.telegram.org/bot" + secret + "/getUpdates",
		Err: errors.New("EOF"),
	}
	out := redactErr(err).Error()
	if strings.Contains(out, secret) {
		t.Fatalf("redacted error still contains the token: %q", out)
	}
	if !strings.Contains(out, "Post") {
		t.Fatalf("redacted error should keep the operation: %q", out)
	}
}
