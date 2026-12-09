// Package im 承载即时通讯平台（Telegram / 飞书）与内核之间的那一层胶水。
//
// # 它只做两件事
//
//  1. 上游：把「平台事件」解析成「哪个会话」（本文件的 RouteKey）；
//  2. 下游：把 Submission 交给 service.Service，把 TurnEvent 翻译回平台消息。
//
// 轮次编排、准入排队、落盘、工具执行全在内核里（见 internal/agent/service 的
// 包注释：「所有前端（桌面 UI、CLI、Bot、手机远控）的唯一业务入口」）。
// 本包**不持有** Runtime，也不自己建会话世界——那会让机器人进程与桌面
// 进程同时写 ~/.cofellow（internal/session 只有进程内互斥，结果就是
// last-write-wins 静默丢数据，见 cmd/remote/main.go 的包注释）。
package im

import (
	"errors"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// 平台标识。取值同时用于 Channel（"bot:telegram"）与 Origin.IMPlatform。
const (
	PlatformTelegram = "telegram"
	PlatformFeishu   = "feishu"
)

// 会话类型。平台的叫法各不相同（TG 用 chat.type，飞书用 chat_type），
// 归一化到这三个值是 RouteKey 的职责。
const (
	ChatTypePrivate = "private"
	ChatTypeGroup   = "group"
	ChatTypeChannel = "channel"
)

// Address 是一条入站平台事件的稳定地址。
//
// 「稳定」是全部要点：它只包含**长期不变**的标识（谁在哪个群/哪个话题里
// 跟哪个 bot 说话），不包含 message id、update id、context token 这类
// 一次性值。一次性值属于 Submission.IdempotencyKey，混进来会让每次
// 消息都算出不同的会话。
type Address struct {
	// Platform 必填，见上方常量。
	Platform string
	// BotID 是平台侧的 bot 标识（TG: getMe 返回的数字 id；飞书: app_id）。
	//
	// 为什么必须进 key：同一个用户可能在同一个 TG 群里 @ 两个不同的助手
	// bot（例如一个写代码、一个查资料）。若 key 不含 bot，两者会落到
	// 同一个会话里，两个 bot 的回答互相污染。
	BotID string
	// ChatType 必填，取值见上方常量。
	ChatType string
	// ChatID 是平台会话 ID（TG: chat.id；飞书: chat_id）。
	//
	// 私聊允许为空：部分平台（以及部分 update 类型）不上报私聊的 chat id。
	// 群聊/频道为空则是错误——见 RouteKey。
	ChatID string
	// ThreadID 是话题/帖子 ID（TG: message_thread_id；飞书: thread_id）。可空。
	//
	// 进 key 的理由：TG 的 forum 群每个话题是一个独立的对话上下文。
	// 不进 key 会让同一群的所有话题挤进一个会话，上下文互相打断。
	ThreadID string
	// UserID 是发送者的平台 ID。
	UserID string
}

// 路由键的错误。调用方（适配器）据此**丢弃事件并记日志**，
// 绝不回落到默认会话——见 RouteKey 的注释。
var (
	ErrMissingPlatform = errors.New("im: address has no platform")
	ErrMissingBotID    = errors.New("im: address has no bot id")
	ErrBadChatType     = errors.New("im: address has an unsupported chat type")
	ErrMissingChatID   = errors.New("im: group/channel address has no chat id")
)

// RouteKey 把平台地址算成确定性的会话键。
//
// # 为什么是纯函数，而不是一张 chat_id → session_id 的映射表
//
// 映射表有个绕不开的悬挂态：建会话与写映射是两步，「建了但没写进去」
// 的那一瞬间无论怎么加锁都存在（进程恰好在这里崩）。纯函数让 key 本身
// 成为唯一事实，绑定表只是「这个 key 上挂着哪个会话 ID」的备忘录，
// 丢了重算还是一样的 key，最坏结果只是新开一个会话，不会串会话。
//
// 另外纯函数能被表驱动测到「同一地址重启前后 key 完全一致」，这类断言
// 用映射表表达不出来。
//
// # 失效关闭（fail-closed）
//
// 算不出 key 就返回错误，由调用方丢弃事件。**不许**回落到「默认会话」
// 「最近活跃会话」或「顺手新建一个」：
//   - 回落默认会话 = 群消息混进用户的私人会话（docs/kernel/gateway-multi-device-spec.md §9 明确不做）；
//   - 回落最近活跃会话 = 同一 token 被多个群使用时，消息随机进入别人的对话；
//   - 静默新建 = 一次异常 payload 就在列表里堆一个空会话。
//
// 这三种后果都比「这条消息没处理」严重：用户看得见丢失，看不见串会话。
//
// # 格式
//
//	<platform>:<botID>:<chatType>:<chatID>[:<threadID>][:u:<userID>]
//
// chatID 段在私聊缺 chat id 时用 userID 顶替（那是唯一能区分两个私聊的值）。
// 该段带 "u:" 前缀的只出现在末尾的 user 段，因此不会与顶替情形混淆：
// 段数是固定的 4 段 + 0/1 个 thread + 0/1 个 user。
func RouteKey(a Address) (string, error) {
	platform := strings.ToLower(strings.TrimSpace(a.Platform))
	if platform == "" {
		return "", ErrMissingPlatform
	}
	botID := normalizeID(a.BotID)
	if botID == "" {
		return "", ErrMissingBotID
	}
	chatType := strings.ToLower(strings.TrimSpace(a.ChatType))
	switch chatType {
	case ChatTypePrivate, ChatTypeGroup, ChatTypeChannel:
	default:
		// 不认识的类型直接拒绝：新平台可能带来 "supergroup" 之类的叫法，
		// 猜测它等价于 group 会让「本该隔离的两个群」共用一个键。
		return "", fmt.Errorf("%w: %q", ErrBadChatType, a.ChatType)
	}

	chatID := normalizeID(a.ChatID)
	userID := normalizeID(a.UserID)
	if chatID == "" {
		if chatType != ChatTypePrivate {
			return "", fmt.Errorf("%w (chat_type=%s)", ErrMissingChatID, chatType)
		}
		// 私聊且平台没给 chat id：用发送者当 chat 段。
		//
		// 这一段不带 "u:" 前缀，与末尾可选的 user 段区分。
		chatID = userID
		if chatID == "" {
			// 既没有 chat id 也没有发送者：没有任何可区分的事实，
			// 猜一个值只会让两条不同的私聊合并。
			return "", fmt.Errorf("%w: private address needs chat id or user id", ErrMissingChatID)
		}
	}

	var b strings.Builder
	b.WriteString(platform)
	b.WriteByte(':')
	b.WriteString(botID)
	b.WriteByte(':')
	b.WriteString(chatType)
	b.WriteByte(':')
	b.WriteString(chatID)
	if thread := normalizeID(a.ThreadID); thread != "" {
		b.WriteByte(':')
		b.WriteString(thread)
	}
	// 群聊**不**把发送者带进键：群是一个聊天室，群成员的对话应当汇到同一个
	// 会话里，否则「@bot 问一句、别人接着说」会被拆成互不相干的会话，
	// 上下文完全接不上。私聊才带——同一个 bot 的不同私聊用户天然要隔离。
	//
	// 这与 docs/kernel/gateway-multi-device-spec.md §7 的字面口径
	// `(provider, botID, providerUserID, chatID[, threadID])` 有一处有意偏离：
	// 那份口径描述的是「绑定表的主键」，群聊带上 user 是为了给每个成员
	// 记一份投递目标；而会话归属应当按聊天室算。若将来要严格对齐，
	// 把下面这行改成无条件追加即可，仅需同步改一个测试。
	if chatType == ChatTypePrivate && userID != "" && userID != chatID {
		b.WriteString(":u:")
		b.WriteString(userID)
	}
	return b.String(), nil
}

// normalizeID 归一化平台标识：去首尾空白并转小写。
//
// 转小写的依据：飞书的 chat_id / open_id 是大小写敏感的小写串（oc_xxx / ou_xxx），
// 平台在个别接口里会返回大写形式；TG 的数字 ID 不受影响。
// 统一小写能让「同一个群」在任何路径下都算出同一个键。
func normalizeID(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// Channel 返回该平台在 Submission.Channel / CreateSessionRequest.Channel 里
// 使用的通道名（"bot:telegram"）。与 Origin.IMPlatform 分开：
// Channel 回答「从哪进来」，Origin 回答「谁写的」。
func Channel(platform string) string {
	return "bot:" + strings.ToLower(strings.TrimSpace(platform))
}

// OriginKind 返回该地址对应的来源类别（私聊 / 群广播）。
//
// 语义区别不在措辞上：模型从群聊里收到的是一群人在说话，口吻与结论的
// 收敛度都该更保守；私聊则是对着一个具体的人在答话。这个差别写进
// MessageOrigin.Kind 后由 WireNote 传达给模型。
func (a Address) OriginKind() string {
	if strings.ToLower(strings.TrimSpace(a.ChatType)) == ChatTypePrivate {
		return types.OriginKindIMPrivate
	}
	return types.OriginKindIMBroadcast
}
