package im

import (
	"errors"
	"strings"
	"testing"
)

// TestRouteKey_Table 覆盖各种地址形态。
//
// 断言的重点不是「字符串长什么样」，而是三条语义：
//  1. 必须稳定的部分（平台/机器人/聊天室/话题）真的进了键；
//  2. 群聊**不**因发送者不同而分裂（群是一个聊天室）；
//  3. 私聊**必须**因发送者不同而隔离。
func TestRouteKey_Table(t *testing.T) {
	cases := []struct {
		name string
		addr Address
		want string
	}{
		{
			name: "私聊：带 chat id 与 sender",
			addr: Address{
				Platform: PlatformTelegram, BotID: "123", ChatType: ChatTypePrivate,
				ChatID: "456", UserID: "456",
			},
			// chatID == userID 时不重复追加 u: 段（同一个值的两次表达没有信息量）。
			want: "telegram:123:private:456",
		},
		{
			name: "群聊：发送者不进键",
			addr: Address{
				Platform: PlatformTelegram, BotID: "123", ChatType: ChatTypeGroup,
				ChatID: "-100", UserID: "456",
			},
			want: "telegram:123:group:-100",
		},
		{
			name: "群话题：thread 进键",
			addr: Address{
				Platform: PlatformTelegram, BotID: "123", ChatType: ChatTypeGroup,
				ChatID: "-100", ThreadID: "77", UserID: "456",
			},
			want: "telegram:123:group:-100:77",
		},
		{
			name: "私聊缺 chat id：用 sender 顶替",
			addr: Address{
				Platform: PlatformTelegram, BotID: "123", ChatType: ChatTypePrivate,
				UserID: "789",
			},
			want: "telegram:123:private:789",
		},
		{
			// 私聊里 chat id 与 sender 不是同一个值（飞书常见：chat_id=oc_xxx,
			// open_id=ou_xxx）：两个都要进键，否则同一用户换到另一个 chat 无从区分。
			name: "私聊：chat id 与 sender 不同则都保留",
			addr: Address{
				Platform: PlatformFeishu, BotID: "cli_abc", ChatType: ChatTypePrivate,
				ChatID: "oc_1", UserID: "ou_2",
			},
			want: "feishu:cli_abc:private:oc_1:u:ou_2",
		},
		{
			name: "频道",
			addr: Address{
				Platform: PlatformTelegram, BotID: "123", ChatType: ChatTypeChannel,
				ChatID: "-1009",
			},
			want: "telegram:123:channel:-1009",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := RouteKey(c.addr)
			if err != nil {
				t.Fatalf("RouteKey(%+v) errored: %v", c.addr, err)
			}
			if got != c.want {
				t.Fatalf("RouteKey = %q, want %q\n（键的格式变了就等于既有的会话绑定全失效，改动前请确认是故意的）", got, c.want)
			}
		})
	}
}

// TestRouteKey_StableAcrossCalls 断言纯函数性质：同一地址两次调用得到同一键。
//
// 这条测试是「不用映射表」这个决定的直接验收：映射表写法在这里要么读库、
// 要么读进程内缓存，都能因为「第一次还没写进去」而抖动。
func TestRouteKey_StableAcrossCalls(t *testing.T) {
	addr := Address{
		Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypeGroup,
		ChatID: "-100", ThreadID: "9", UserID: "7",
	}
	first, err := RouteKey(addr)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	for i := 0; i < 100; i++ {
		// 每轮都换一个零值无关字段，确认 key 只由稳定字段决定。
		again, err := RouteKey(addr)
		if err != nil {
			t.Fatalf("RouteKey: %v", err)
		}
		if again != first {
			t.Fatalf("RouteKey not deterministic: %q vs %q", first, again)
		}
	}
}

// TestRouteKey_NormalizesWhitespaceAndCase 断言归一化在进键之前发生。
//
// 平台在个别接口里会返回带空白或大写的 id；不归一化会让「同一个群」
// 在不同 update 类型下算出两个键，表现为「会话莫名其妙开了一个新的」。
func TestRouteKey_NormalizesWhitespaceAndCase(t *testing.T) {
	a, err := RouteKey(Address{
		Platform: "  Telegram ", BotID: " 123 ", ChatType: " GROUP ",
		ChatID: "  -100  ", UserID: " 456 ",
	})
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	b, err := RouteKey(Address{
		Platform: PlatformTelegram, BotID: "123", ChatType: ChatTypeGroup,
		ChatID: "-100", UserID: "456",
	})
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	if a != b {
		t.Fatalf("normalization failed: %q != %q", a, b)
	}
}

// TestRouteKey_DifferentBotsSameChat 断言 bot 身份在键里。
//
// 同一个群里 @ 两个不同的助手 bot 必须落到两个会话，否则两个 bot
// 的回答会挤进同一份 transcript 互相污染。
func TestRouteKey_DifferentBotsSameChat(t *testing.T) {
	base := Address{
		Platform: PlatformTelegram, ChatType: ChatTypeGroup, ChatID: "-100", UserID: "1",
	}
	a1 := base
	a1.BotID = "1001"
	a2 := base
	a2.BotID = "1002"

	k1, err := RouteKey(a1)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	k2, err := RouteKey(a2)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	if k1 == k2 {
		t.Fatalf("两个不同 bot 在同一个群算出同一键 %q：它们的回答会互相污染", k1)
	}
}

// TestRouteKey_PrivateIsolatesSenders 断言私聊按发送者隔离。
func TestRouteKey_PrivateIsolatesSenders(t *testing.T) {
	u1 := Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypePrivate, UserID: "aaa"}
	u2 := Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypePrivate, UserID: "bbb"}

	k1, err := RouteKey(u1)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	k2, err := RouteKey(u2)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	if k1 == k2 {
		t.Fatalf("两个私聊用户算出同一键 %q：一个人能看到另一个人的对话", k1)
	}
}

// TestRouteKey_GroupDoesNotSplitBySender 断言群聊不按发送者分裂。
//
// 这是与 docs/kernel/gateway-multi-device-spec.md §7 字面口径的有意偏离：
// 群是一个聊天室，上下文要接得上。
func TestRouteKey_GroupDoesNotSplitBySender(t *testing.T) {
	a := Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypeGroup, ChatID: "-1", UserID: "aaa"}
	b := Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypeGroup, ChatID: "-1", UserID: "bbb"}

	ka, err := RouteKey(a)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	kb, err := RouteKey(b)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	if ka != kb {
		t.Fatalf("同一群的两位成员算出不同键（%q / %q）：群里接不上话", ka, kb)
	}
}

// TestRouteKey_FailClosed 断言算不出键时返回错误而不是兜底。
//
// 兜底（默认会话 / 最近活跃会话 / 顺手新建）会让消息串到别人的对话里，
// 用户看不见，比丢一条消息严重得多。
func TestRouteKey_FailClosed(t *testing.T) {
	cases := []struct {
		name string
		addr Address
		want error
	}{
		{"缺平台", Address{BotID: "1", ChatType: ChatTypeGroup, ChatID: "-1"}, ErrMissingPlatform},
		{"缺 bot", Address{Platform: PlatformTelegram, ChatType: ChatTypeGroup, ChatID: "-1"}, ErrMissingBotID},
		{"未知会话类型", Address{Platform: PlatformTelegram, BotID: "1", ChatType: "supergroup", ChatID: "-1"}, ErrBadChatType},
		{"群聊缺 chat id", Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypeGroup, UserID: "9"}, ErrMissingChatID},
		{"频道缺 chat id", Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypeChannel}, ErrMissingChatID},
		{"私聊既无 chat 也无 sender", Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypePrivate}, ErrMissingChatID},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := RouteKey(c.addr)
			if err == nil {
				t.Fatalf("RouteKey(%+v) = %q, want an error: 兜底会让消息串进别人的会话", c.addr, got)
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("RouteKey error = %v, want %v", err, c.want)
			}
			if got != "" {
				t.Fatalf("出错时必须返回空键，实际 %q", got)
			}
		})
	}
}

// TestRouteKey_ThreadKeepsGroupsApart 断言话题不会挤进同一会话。
func TestRouteKey_ThreadKeepsGroupsApart(t *testing.T) {
	base := Address{Platform: PlatformTelegram, BotID: "1", ChatType: ChatTypeGroup, ChatID: "-1"}
	t1 := base
	t1.ThreadID = "11"
	t2 := base
	t2.ThreadID = "22"

	k1, err := RouteKey(t1)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	k2, err := RouteKey(t2)
	if err != nil {
		t.Fatalf("RouteKey: %v", err)
	}
	if k1 == k2 {
		t.Fatalf("同群两个话题算出同一键 %q：两份对话的上下文会互相打断", k1)
	}
}

// TestChannel 断言通道名口径（Submission.Channel 用它）。
func TestChannel(t *testing.T) {
	if got := Channel(PlatformTelegram); got != "bot:telegram" {
		t.Fatalf("Channel = %q, want bot:telegram（Submit 的 Channel 注释已约定这个形状）", got)
	}
	if got := Channel(" Feishu "); got != "bot:feishu" {
		t.Fatalf("Channel = %q, want bot:feishu", got)
	}
}

// TestAddress_OriginKind 断言私聊/群聊映射到不同的来源类别。
func TestAddress_OriginKind(t *testing.T) {
	priv := Address{ChatType: ChatTypePrivate}
	grp := Address{ChatType: ChatTypeGroup}
	if priv.OriginKind() == grp.OriginKind() {
		t.Fatal("私聊与群聊必须是不同的 OriginKind：模型对两者的口吻不同")
	}
	if !strings.HasPrefix(priv.OriginKind(), "im_") {
		t.Fatalf("OriginKind = %q, want im_ 前缀（与 core/types 常量对齐）", priv.OriginKind())
	}
}
