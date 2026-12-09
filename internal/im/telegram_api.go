package im

// telegram_api.go：Telegram Bot HTTP API 的最小客户端。
//
// # 为什么自己写，而不是引一个 SDK
//
// 本项目零外部依赖（CGO_ENABLED=0、无 cgo），而 Telegram Bot API 是「一个
// POST + JSON」的形状：getMe / getUpdates / sendMessage / editMessageText
// 四个方法覆盖了 G4 的全部需求。引 SDK 换来的是几百 KB 依赖和一层要跟着
// 上游升级的抽象，代价远大于收益。
//
// # token 绝不进日志
//
// Bot API 把 token 编在 URL 路径里（/bot<token>/getUpdates），因此**任何**
// 带 URL 的错误都会顺手泄露凭据。本文件的错误一律经过 redactErr 清洗，
// 只保留方法名与底层原因；日志只打平台名与方法名。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// telegramAPIBase 是 Bot API 根地址。测试通过 tgAPI.baseURL 指向 httptest。
const telegramAPIBase = "https://api.telegram.org"

// maxAPIResponse 限制单次响应体大小：getUpdates 正常几十 KB，
// 8MB 足够宽松，又能防止异常上游把内存吃满。
const maxAPIResponse = 8 << 20

// tgAPI 是绑定了一个 bot token 的客户端。并发安全（底层 http.Client 是）。
type tgAPI struct {
	token   string
	baseURL string
	client  *http.Client
}

// newTGAPI 构造客户端。token 只留在内存里，不写日志、不进事件。
func newTGAPI(token string) *tgAPI {
	return &tgAPI{
		token:   token,
		baseURL: telegramAPIBase,
		// 不设 Client.Timeout：长轮询的耗时应由每次调用的 ctx 决定
		// （设了全局超时会把 timeout=50 的 getUpdates 直接掐断）。
		client: &http.Client{},
	}
}

// tgError 是平台返回的业务错误（ok=false）。
//
// 单独成类型而不是 fmt.Errorf，是为了让调用方能区分三件不同的事：
// 409 冲突（别的进程在收同一个 bot）、429 限流（要等 RetryAfter）、
// 以及 401 凭据失效（重试也没用，但退避到 60 秒能避免刷日志）。
type tgError struct {
	// Method 是出错的方法名（不含 token）。
	Method      string
	Code        int
	Description string
	// RetryAfter 是 429 时平台要求的等待秒数；其它错误为 0。
	RetryAfter int
}

func (e *tgError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("telegram %s: %d %s（%ds 后重试）", e.Method, e.Code, e.Description, e.RetryAfter)
	}
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
}

// Code 常量集中放在这里，便于调用方按数字判断。
const (
	tgCodeConflict  = 409
	tgCodeRateLimit = 429
)

// call 调用一个 Bot API 方法，把 result 解码到 out（out 可为 nil）。
func (a *tgAPI) call(ctx context.Context, method string, params, out any) error {
	var body io.Reader
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("telegram %s: 编码请求失败: %w", method, err)
		}
		body = bytes.NewReader(data)
	}
	// 用 POST + JSON body 而不是 query string：message 文本可能很长，
	// query 会被中间代理截断，且 URL 里出现正文不利于排障。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/bot"+a.token+"/"+method, body)
	if err != nil {
		// 原 error 里含完整 URL（即 token），必须丢弃。
		return fmt.Errorf("telegram %s: 构造请求失败", method)
	}
	if params != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := a.client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("telegram %s: %s", method, redactErr(err))
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponse))
	if err != nil {
		return fmt.Errorf("telegram %s: 读取响应失败: %w", method, redactErr(err))
	}

	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		ErrorCode   int             `json:"error_code"`
		Parameters  *struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		// 不解码原文进错误：某些中间层会把请求 URL 回显在 HTML 错误页里。
		return fmt.Errorf("telegram %s: 响应不是 JSON（HTTP %d）", method, resp.StatusCode)
	}
	if !env.OK {
		code := env.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		te := &tgError{Method: method, Code: code, Description: env.Description}
		if env.Parameters != nil {
			te.RetryAfter = env.Parameters.RetryAfter
		}
		return te
	}
	if out == nil || len(env.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Result, out); err != nil {
		return fmt.Errorf("telegram %s: 解码 result 失败: %w", method, err)
	}
	return nil
}

// redactErr 去掉 *url.Error 里的 URL（含 token），只保留操作与底层原因。
//
// 这是本文件唯一的安全关键函数：net/http 的错误默认携带完整请求 URL，
// 而 Telegram 的 URL 里就编着 bot token。一条 `log.Printf("%v", err)`
// 就能把凭据写进日志文件。
func redactErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

// ---- 平台数据结构（只声明用得到的字段） ----

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// displayName 返回给模型看的可读名（不用 @username：那是平台标识，
// 模型不需要也不该拿到；见 types.MessageOrigin.IMSender 的注释）。
func (u *tgUser) displayName() string {
	if u == nil {
		return ""
	}
	name := u.FirstName
	if name != "" && u.LastName != "" {
		name += " "
	}
	name += u.LastName
	if name == "" {
		name = u.Username
	}
	return name
}

type tgChat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"` // private | group | supergroup | channel
	Title string `json:"title"`
}

// chatTitle 返回群名；私聊返回空串（私聊标题由发送者人名表达）。
func (c tgChat) chatTitle() string {
	return c.Title
}

type tgMessageEntity struct {
	Type   string  `json:"type"`
	Offset int     `json:"offset"` // UTF-16 码元
	Length int     `json:"length"`
	User   *tgUser `json:"user,omitempty"`
}

type tgMessage struct {
	MessageID       int64             `json:"message_id"`
	From            *tgUser           `json:"from"`
	Chat            tgChat            `json:"chat"`
	Date            int64             `json:"date"`
	Text            string            `json:"text"`
	Caption         string            `json:"caption"`
	MessageThreadID int64             `json:"message_thread_id"`
	Entities        []tgMessageEntity `json:"entities"`
	CaptionEntities []tgMessageEntity `json:"caption_entities"`
	ReplyToMessage  *tgMessage        `json:"reply_to_message"`
}

// text 返回本条消息的正文（普通消息取 text，媒体消息取 caption）。
func (m *tgMessage) bodyText() string {
	if m.Text != "" {
		return m.Text
	}
	return m.Caption
}

// entities 返回与正文对应的实体列表。
func (m *tgMessage) bodyEntities() []tgMessageEntity {
	if m.Text != "" {
		return m.Entities
	}
	return m.CaptionEntities
}

type tgUpdate struct {
	UpdateID      int64            `json:"update_id"`
	Message       *tgMessage       `json:"message"`
	EditedMessage *tgMessage       `json:"edited_message"`
	CallbackQuery *tgCallbackQuery `json:"callback_query"`
}

// tgCallbackQuery 是内联键盘按钮的回调（S9 的交互卡片用）。
type tgCallbackQuery struct {
	ID      string     `json:"id"`
	From    *tgUser    `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

// ---- 请求参数 ----

type tgGetUpdatesParams struct {
	Offset         int64    `json:"offset,omitempty"`
	Limit          int      `json:"limit,omitempty"`
	Timeout        int      `json:"timeout,omitempty"`
	AllowedUpdates []string `json:"allowed_updates,omitempty"`
}

type tgSendMessageParams struct {
	ChatID          int64  `json:"chat_id"`
	MessageThreadID int64  `json:"message_thread_id,omitempty"`
	Text            string `json:"text"`
	// 不设 ParseMode：Markdown/HTML 需要转义模型输出里的任意字符，
	// 漏一处就是 400 或显示错乱。纯文本在聊天窗口里同样可读。
	ReplyToMessageID int64          `json:"reply_to_message_id,omitempty"`
	ReplyMarkup      *tgReplyMarkup `json:"reply_markup,omitempty"`
}

type tgEditMessageParams struct {
	ChatID    int64  `json:"chat_id"`
	MessageID int64  `json:"message_id"`
	Text      string `json:"text"`
	// ReplyMarkup 传 nil 表示「不动键盘」；要移除键盘必须显式传一空数组
	// 内联键盘（tgReplyMarkup.Clear）——这是 Telegram 少有的反直觉之处：
	// 省略字段 = 保留原键盘，空数组 = 清除。
	ReplyMarkup *tgReplyMarkup `json:"reply_markup,omitempty"`
}

// tgReplyMarkup 是内联键盘容器。
//
// 只实现 inline_keyboard：reply_keyboard 会替换掉用户的系统键盘，
// 对「问答卡片」这种一次性交互是打扰，且它不会自动消失。
type tgReplyMarkup struct {
	InlineKeyboard [][]tgInlineButton `json:"inline_keyboard"`
}

// tgInlineButton 一个内联按钮。
//
// CallbackData 上限 64 字节，超出会被平台整条拒绝，所以卡片只放
// requestId（形如 "req-12"，很短），不把会话 ID 或参数塞进来。
type tgInlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

// clearInlineKeyboard 返回一个「清空键盘」的 markup。
//
// 为什么是空数组而不是 nil：见 tgEditMessageParams.ReplyMarkup 的注释。
// 用 `[][]tgInlineButton{{}}` 会得到一个「仅含一个空行」的键盘，Telegram 会
// 报 400；必须是零行。
func clearInlineKeyboard() *tgReplyMarkup {
	return &tgReplyMarkup{InlineKeyboard: [][]tgInlineButton{}}
}

type tgChatActionParams struct {
	ChatID          int64  `json:"chat_id"`
	MessageThreadID int64  `json:"message_thread_id,omitempty"`
	Action          string `json:"action"`
}

// ---- 具体方法 ----

// getMe 取自身身份。返回的 ID 是 RouteKey 的 BotID 段，Username 是群聊
// @ 提及的判定依据——两者缺一不可，因此每次 Run 开始都取一次。
func (a *tgAPI) getMe(ctx context.Context) (tgUser, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var me tgUser
	err := a.call(ctx, "getMe", nil, &me)
	return me, err
}

// getUpdates 长轮询取更新。timeout 秒内没有新消息则返回空列表。
func (a *tgAPI) getUpdates(ctx context.Context, offset int64) ([]tgUpdate, error) {
	params := tgGetUpdatesParams{
		Offset: offset,
		Limit:  100,
		// 50 秒：小于各层代理常见的 60 秒空闲断开阈值。再长会被中间层
		// 掐断，表现为「每分钟一次莫名的连接错误」。
		Timeout: 50,
		// 只订阅用得到的两类：不订阅 edited_message 可以避免
		// 「用户改个错字就重跑一轮」这种又贵又意外的行为。
		AllowedUpdates: []string{"message", "callback_query"},
	}
	// 客户端超时留 15 秒余量：长轮询返回后还要走网络与解析。
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	var updates []tgUpdate
	err := a.call(ctx, "getUpdates", params, &updates)
	return updates, err
}

// sendMessage 发一条纯文本消息，返回平台消息 ID（后续 edit 需要它）。
func (a *tgAPI) sendMessage(ctx context.Context, target tgTarget, text string) (int64, error) {
	return a.sendMessageMarkup(ctx, target, text, nil)
}

// sendMessageMarkup 发一条带内联键盘的消息。markup 为 nil 即普通文本消息。
func (a *tgAPI) sendMessageMarkup(ctx context.Context, target tgTarget, text string, markup *tgReplyMarkup) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	params := tgSendMessageParams{
		ChatID:          target.chatID,
		MessageThreadID: target.threadID,
		Text:            text,
		ReplyMarkup:     markup,
	}
	var msg tgMessage
	if err := a.call(ctx, "sendMessage", params, &msg); err != nil {
		return 0, err
	}
	return msg.MessageID, nil
}

// editMessageText 改写已发出的一条消息（流式刷新用）。
func (a *tgAPI) editMessageText(ctx context.Context, target tgTarget, messageID int64, text string) error {
	return a.editMessageTextMarkup(ctx, target, messageID, text, nil)
}

// editMessageTextMarkup 改写消息并可同时更新/清除内联键盘。
//
// markup 为 nil 表示「不动键盘」；要清除必须传 clearInlineKeyboard()。
func (a *tgAPI) editMessageTextMarkup(ctx context.Context, target tgTarget, messageID int64, text string, markup *tgReplyMarkup) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return a.call(ctx, "editMessageText", tgEditMessageParams{
		ChatID:      target.chatID,
		MessageID:   messageID,
		Text:        text,
		ReplyMarkup: markup,
	}, nil)
}

// answerCallbackQuery 应答按钮回调。
//
// 必须调用：不调用时用户点完按钮，客户端会一直转加载圈（Telegram 的
// 「callback 未确认」状态），看起来像按钮坏了。
func (a *tgAPI) answerCallbackQuery(ctx context.Context, callbackID, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	params := struct {
		CallbackQueryID string `json:"callback_query_id"`
		Text            string `json:"text,omitempty"`
	}{CallbackQueryID: callbackID, Text: text}
	return a.call(ctx, "answerCallbackQuery", params, nil)
}

// sendChatAction 发「正在输入…」状态，让长任务期间用户知道机器人还活着。
// 失败一律忽略：这是纯装饰，不该影响任何业务结论。
func (a *tgAPI) sendChatAction(ctx context.Context, target tgTarget, action string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_ = a.call(ctx, "sendChatAction", tgChatActionParams{
		ChatID:          target.chatID,
		MessageThreadID: target.threadID,
		Action:          action,
	}, nil)
}
