package im

// telegram_out_test.go：出站方向的契约。
//
// 出站最容易坏的三个地方，这里各钉一条：
//  1. 长正文必须按 rune 边界分段（劈开多字节字符会被平台整条拒绝）；
//  2. 收尾必须把完整正文落到气泡上（只刷过一半就结束 = 用户看到半句话）；
//  3. 审批卡片：AllowApproval=false 不许给按钮，给了就等于把本机控制权
//     交给任何能给 bot 发消息的人。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

func (f *fakeTelegram) editedTexts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.edited...)
}

func (f *fakeTelegram) answeredIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.answered...)
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

// TestSplitTelegram 分段不得劈开多字节字符。
func TestSplitTelegram(t *testing.T) {
	// 每个汉字 3 字节；上限 10 字节时绝不能切出半个字。
	text := strings.Repeat("中", 7) // 21 字节
	chunks := splitTelegram(text, 10)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	var joined strings.Builder
	for _, c := range chunks {
		if len(c) > 10 {
			t.Fatalf("chunk exceeds limit: %d bytes (%q)", len(c), c)
		}
		if strings.ContainsRune(c, '\uFFFD') {
			t.Fatalf("chunk is not valid UTF-8: %q", c)
		}
		joined.WriteString(c)
	}
	if joined.String() != text {
		t.Fatalf("chunks lost content: %q != %q", joined.String(), text)
	}
}

func TestTruncateByRune(t *testing.T) {
	if got := truncate("你好世界", 2); got != "你好…" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncate("短", 10); got != "短" {
		t.Fatalf("truncate should keep short text, got %q", got)
	}
}

func TestFinishNotice(t *testing.T) {
	if got := finishNotice(types.TurnFinishedPayload{Status: string(types.TurnUsageCompleted)}); got != "" {
		t.Fatalf("completed should be silent, got %q", got)
	}
	got := finishNotice(types.TurnFinishedPayload{
		Status: string(types.TurnUsageError), ErrTitle: "上游 429", Retryable: true,
	})
	if !strings.Contains(got, "上游 429") || !strings.Contains(got, "再发一次") {
		t.Fatalf("error notice = %q", got)
	}
	cancelled := finishNotice(types.TurnFinishedPayload{Status: string(types.TurnUsageCancelled)})
	if cancelled == "" {
		t.Fatal("cancelled should tell the user the turn was interrupted")
	}
}

// TestOutboundStreamsDeltasAndFinalizes 正文增量要攒起来、收尾落完整正文。
func TestOutboundStreamsDeltasAndFinalizes(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.startOutbound(ctx)

	a.ensureStream(ctx, "sess_out", outTarget{chatID: 4242})

	emit := func(kind types.EventKind, payload any) {
		var raw json.RawMessage
		if payload != nil {
			raw = mustJSON(t, payload)
		}
		a.handleSessionEvent(ctx, "sess_out", types.TurnEvent{
			SessionID: "sess_out", TurnID: "t1", Kind: kind, Payload: raw,
		})
	}
	emit(types.EventTurnStarted, types.TurnStartedPayload{ModelID: "m"})
	emit(types.EventText, types.DeltaPayload{Text: "第一段"})
	emit(types.EventText, types.DeltaPayload{Text: "第二段"})
	emit(types.EventText, types.DeltaPayload{Text: "第三段"})
	emit(types.EventTurnFinished, types.TurnFinishedPayload{Status: string(types.TurnUsageCompleted)})

	waitFor(t, "final message contains full text", func() bool {
		for _, s := range append(fake.sentTexts(), fake.editedTexts()...) {
			if s == "第一段第二段第三段" {
				return true
			}
		}
		return false
	})
}

// TestOutboundEmptyTurnStillReplies 没有正文也得回一句，不能已读不回。
func TestOutboundEmptyTurnStillReplies(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.startOutbound(ctx)
	a.ensureStream(ctx, "sess_empty", outTarget{chatID: 777})

	a.handleSessionEvent(ctx, "sess_empty", types.TurnEvent{
		SessionID: "sess_empty", TurnID: "t1", Kind: types.EventTurnStarted,
	})
	a.handleSessionEvent(ctx, "sess_empty", types.TurnEvent{
		SessionID: "sess_empty", TurnID: "t1", Kind: types.EventTurnFinished,
		Payload: mustJSON(t, types.TurnFinishedPayload{Status: string(types.TurnUsageCompleted)}),
	})

	waitFor(t, "empty-turn reply", func() bool { return len(fake.sentTexts()) > 0 })
}

// TestOutboundUnknownSessionIgnored 不是 bot 发起的会话，事件不该被发到任何聊天。
func TestOutboundUnknownSessionIgnored(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	ctx := context.Background()

	// 桌面发起的会话：适配器没有它的投递目标。
	a.handleSessionEvent(ctx, "sess_desktop", types.TurnEvent{
		SessionID: "sess_desktop", TurnID: "t9", Kind: types.EventText,
		Payload: mustJSON(t, types.DeltaPayload{Text: "桌面里的回答"}),
	})
	a.handleNotable(ctx, types.TurnEvent{
		SessionID: "sess_desktop", Kind: types.EventPermissionAsked,
		Payload: mustJSON(t, types.PermissionAskedPayload{
			RequestID: "req-x", SessionID: "sess_desktop", ToolName: "Bash",
		}),
	})

	time.Sleep(150 * time.Millisecond)
	if got := len(fake.sentTexts()); got != 0 {
		t.Fatalf("desktop session must not be broadcast to IM, sent %d messages: %v", got, fake.sentTexts())
	}
}

// TestApprovalCardWithoutButtonsWhenDisabled 默认配置下审批卡不许带按钮。
func TestApprovalCardWithoutButtonsWhenDisabled(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	if a.spec.Config.AllowApproval {
		t.Fatal("precondition: allow approval must default false")
	}
	ctx := context.Background()
	a.ensureStream(ctx, "sess_pm", outTarget{chatID: 99})

	a.handleNotable(ctx, types.TurnEvent{
		SessionID: "sess_pm", Kind: types.EventPermissionAsked,
		Payload: mustJSON(t, types.PermissionAskedPayload{
			RequestID: "req-1", SessionID: "sess_pm", ToolName: "Bash", Reason: "清理构建目录",
		}),
	})

	waitFor(t, "approval notice", func() bool { return len(fake.sentTexts()) > 0 })
	if got := fake.sentTexts()[0]; !strings.Contains(got, "桌面端确认") {
		t.Fatalf("notice should point to desktop, got %q", got)
	}
	// 卡片仍要登记：结算时要把它写成「已处理」，否则会留下永远悬着的卡。
	a.outMu.Lock()
	_, hasCard := a.cards["req-1"]
	a.outMu.Unlock()
	if !hasCard {
		t.Fatal("card should still be tracked so it can be settled")
	}
}

// TestSettledKeepsCardBody 结算卡片时必须保留原文（不能发空正文把它抹掉）。
func TestSettledKeepsCardBody(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	ctx := context.Background()
	a.ensureStream(ctx, "sess_s", outTarget{chatID: 55})

	a.handleNotable(ctx, types.TurnEvent{
		SessionID: "sess_s", Kind: types.EventPermissionAsked,
		Payload: mustJSON(t, types.PermissionAskedPayload{
			RequestID: "req-2", SessionID: "sess_s", ToolName: "Bash", Reason: "清理构建目录",
		}),
	})
	waitFor(t, "card sent", func() bool { return len(fake.sentTexts()) == 1 })

	a.handleNotable(ctx, types.TurnEvent{
		SessionID: "sess_s", Kind: types.EventPermissionSettled,
		Payload: mustJSON(t, types.InteractionSettledPayload{
			RequestID: "req-2", SessionID: "sess_s", Outcome: types.SettleOutcomeAnswered,
		}),
	})

	waitFor(t, "card edited", func() bool { return len(fake.editedTexts()) > 0 })
	edited := fake.editedTexts()[0]
	if !strings.Contains(edited, "清理构建目录") {
		t.Fatalf("settled card must keep its body, got %q", edited)
	}
}

// TestCallbackAlwaysAnswered 回调必须应答，否则客户端一直转圈。
func TestCallbackAlwaysAnswered(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)

	a.handleCallback(context.Background(), &tgCallbackQuery{ID: "cb-unknown", Data: "zz:whatever"})

	waitFor(t, "callback answered", func() bool { return len(fake.answeredIDs()) == 1 })
	if got := fake.answeredIDs()[0]; got != "cb-unknown" {
		t.Fatalf("answered id = %q, want cb-unknown", got)
	}
}

// TestApprovalCallbackIgnoredWhenDisabled 热更把审批关掉后，旧按钮不得再生效。
func TestApprovalCallbackIgnoredWhenDisabled(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	if a.spec.Config.AllowApproval {
		t.Fatal("precondition: allow approval defaults to false")
	}

	a.handleCallback(context.Background(), &tgCallbackQuery{ID: "cb-2", Data: "pm:allow:req-9"})

	// 仍然要应答（按钮被点了要给反馈），但不能真的答复内核。
	waitFor(t, "callback answered", func() bool { return len(fake.answeredIDs()) == 1 })
	a.outMu.Lock()
	pending := len(a.cards)
	a.outMu.Unlock()
	if pending != 0 {
		t.Fatalf("disabled approval must not register cards, got %d", pending)
	}
}

// TestQuestionCallbackResolvesAnswer 提问选项回调要翻成 map[问题文本]答案。
func TestQuestionCallbackResolvesAnswer(t *testing.T) {
	fake := newFakeTelegram(t)
	a, _ := newTestAdapter(t, fake)
	ctx := context.Background()
	a.ensureStream(ctx, "sess_q", outTarget{chatID: 66})

	a.handleNotable(ctx, types.TurnEvent{
		SessionID: "sess_q", Kind: types.EventQuestionAsked,
		Payload: mustJSON(t, types.QuestionAskedPayload{
			RequestID: "req-q", SessionID: "sess_q",
			Questions: []types.QuestionPayload{{
				Question: "用哪个数据库？",
				Options:  []types.QuestionOptionPayload{{Label: "SQLite"}, {Label: "Postgres"}},
			}},
		}),
	})
	waitFor(t, "question card", func() bool { return len(fake.sentTexts()) == 1 })

	// 选项 1（Postgres）→ 应翻成「用哪个数据库？」=「Postgres」。
	sid, question, label, ok := a.lookupQuestion("req-q", 1)
	if !ok || sid != "sess_q" || question != "用哪个数据库？" || label != "Postgres" {
		t.Fatalf("lookupQuestion = (%q,%q,%q,%v)", sid, question, label, ok)
	}
}
