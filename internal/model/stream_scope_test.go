package model

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定「流归属」的两条语义（kernel-ui-decoupling-spec.md §3、
// docs/ui/message-stream-rendering-spec.md §3.1）：
//  1. fail-closed：ctx 里没有 TurnSink 的调用不得产生任何事件；
//  2. 子代理优先：ctx 同时带 agent scope 与 sink 时，只能走 scoped 通道。
//
// 触发场景：记忆召回选择器复用同一个 client，输出 ["a.md","b.md"] 被当成父轮正文，
// 用户在回复开头看到一串文件名。

// recorder 记录每个通道收到的增量，用来断言「谁收到了什么」。
type recorder struct {
	events  []types.TurnEvent
	scopedT []string
	scopedR []string
	scopes  []string
}

// text / reasoning 便捷取父轮通道收到的正文，让断言读起来与改造前一致。
func (r *recorder) text() []string {
	var out []string
	for _, ev := range r.events {
		if ev.Kind != types.EventText {
			continue
		}
		var p types.DeltaPayload
		if ev.DecodePayload(&p) == nil {
			out = append(out, p.Text)
		}
	}
	return out
}

func (r *recorder) reason() []string {
	var out []string
	for _, ev := range r.events {
		if ev.Kind != types.EventReasoning {
			continue
		}
		var p types.DeltaPayload
		if ev.DecodePayload(&p) == nil {
			out = append(out, p.Text)
		}
	}
	return out
}

func newRecorder() (*StreamHandler, *recorder, *types.SeqSink) {
	r := &recorder{}
	sink := &types.SeqSink{OnEvent: func(ev types.TurnEvent) {
		r.events = append(r.events, ev)
	}}
	h := &StreamHandler{
		OnScopedText: func(scope, chunk string) {
			r.scopedT = append(r.scopedT, chunk)
			r.scopes = append(r.scopes, scope)
		},
		OnScopedReasoning: func(scope, chunk string) {
			r.scopedR = append(r.scopedR, chunk)
			r.scopes = append(r.scopes, scope)
		},
	}
	return h, r, sink
}

// 没有 sink 的 ctx（召回器 / 提炼器 / 连接测试 / 定时任务都是这种）必须完全静默。
func TestEmitDropsCallsWithoutSink(t *testing.T) {
	h, r, _ := newRecorder()

	h.emitText(context.Background(), `["user-language-chinese.md","zcode-project-workspace.md"]`)
	h.emitReasoning(context.Background(), "selecting relevant memories")

	if len(r.events) != 0 {
		t.Fatalf("call without sink leaked into parent channel: %v", r.events)
	}
	if len(r.scopedT) != 0 || len(r.scopedR) != 0 {
		t.Fatalf("call without sink must not fall back to scoped channel: %v %v", r.scopedT, r.scopedR)
	}
}

// ctx 带 sink 后必须正常投递，且事件类型区分正文与思考。
func TestEmitDeliversToSink(t *testing.T) {
	h, r, sink := newRecorder()
	ctx := types.WithTurnSink(context.Background(), sink)

	h.emitText(ctx, "好，我先建一个测试待办列表")
	h.emitReasoning(ctx, "用户要求并行启动子智能体")

	text := r.text()
	if len(text) != 1 || text[0] != "好，我先建一个测试待办列表" {
		t.Fatalf("parent text not delivered: %v", r.events)
	}
	reason := r.reason()
	if len(reason) != 1 || reason[0] != "用户要求并行启动子智能体" {
		t.Fatalf("parent reasoning not delivered: %v", r.events)
	}
	if len(r.scopedT) != 0 || len(r.scopedR) != 0 {
		t.Fatalf("parent turn must not use scoped channel: %v %v", r.scopedT, r.scopedR)
	}
}

// 关键回归：子代理 ctx 由父轮 ctx 派生，两者同时带 scope 与 sink。
// 若判定顺序写反（先判 sink），子代理正文会重新灌进主对话。
func TestEmitPrefersAgentScopeOverSink(t *testing.T) {
	h, r, sink := newRecorder()
	ctx := types.WithTurnSink(context.Background(), sink)
	ctx = types.WithStreamScope(ctx, "agent-1")

	h.emitText(ctx, "子代理的正文")
	h.emitReasoning(ctx, "子代理的思考")

	if len(r.events) != 0 {
		t.Fatalf("subagent stream polluted parent channel: %v", r.events)
	}
	if len(r.scopedT) != 1 || r.scopedT[0] != "子代理的正文" {
		t.Fatalf("subagent text missing from scoped channel: %v", r.scopedT)
	}
	if len(r.scopedR) != 1 {
		t.Fatalf("subagent reasoning missing from scoped channel: %v", r.scopedR)
	}
	for _, scope := range r.scopes {
		if scope != "agent-1" {
			t.Fatalf("unexpected scope %q", scope)
		}
	}
}

// 空增量与 nil handler 不能 panic，也不能惊动任何通道。
func TestEmitHandlesEmptyChunkAndNilHandler(t *testing.T) {
	var nilHandler *StreamHandler
	nilHandler.emitText(context.Background(), "x")
	nilHandler.emitReasoning(context.Background(), "x")

	h, r, sink := newRecorder()
	h.emitText(types.WithTurnSink(context.Background(), sink), "")
	if len(r.events) != 0 {
		t.Fatalf("empty chunk should be dropped: %v", r.events)
	}
}
