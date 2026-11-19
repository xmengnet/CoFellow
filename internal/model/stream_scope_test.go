package model

import (
	"context"
	"testing"

	"zcode-go/internal/core/types"
)

// 本文件锁定「流归属」的两条语义（docs/message-stream-rendering-spec.md §3.1）：
//  1. fail-closed：没有显式父轮标记的调用不得写界面；
//  2. 子代理优先：ctx 同时带 agent scope 与父轮标记时，只能走 scoped 通道。
//
// 触发场景：记忆召回选择器复用同一个 client，输出 ["a.md","b.md"] 被当成父轮正文，
// 用户在回复开头看到一串文件名。

// recorder 记录每个通道收到的增量，用来断言「谁收到了什么」。
type recorder struct {
	text    []string
	scopedT []string
	reason  []string
	scopedR []string
	scopes  []string
}

func newRecorder() (*StreamHandler, *recorder) {
	r := &recorder{}
	h := &StreamHandler{
		OnText:      func(chunk string) { r.text = append(r.text, chunk) },
		OnReasoning: func(chunk string) { r.reason = append(r.reason, chunk) },
		OnScopedText: func(scope, chunk string) {
			r.scopedT = append(r.scopedT, chunk)
			r.scopes = append(r.scopes, scope)
		},
		OnScopedReasoning: func(scope, chunk string) {
			r.scopedR = append(r.scopedR, chunk)
			r.scopes = append(r.scopes, scope)
		},
	}
	return h, r
}

// 未打标的 ctx（召回器 / 提炼器 / 连接测试都是这种）必须完全静默。
func TestEmitDropsUnmarkedCalls(t *testing.T) {
	h, r := newRecorder()

	h.emitText(context.Background(), `["user-language-chinese.md","zcode-project-workspace.md"]`)
	h.emitReasoning(context.Background(), "selecting relevant memories")

	if len(r.text) != 0 {
		t.Fatalf("unmarked text leaked into parent channel: %v", r.text)
	}
	if len(r.reason) != 0 {
		t.Fatalf("unmarked reasoning leaked into parent channel: %v", r.reason)
	}
	if len(r.scopedT) != 0 || len(r.scopedR) != 0 {
		t.Fatalf("unmarked call must not fall back to scoped channel: %v %v", r.scopedT, r.scopedR)
	}
}

// 父轮 step 打标后必须正常写入。
func TestEmitDeliversMarkedParentTurn(t *testing.T) {
	h, r := newRecorder()
	ctx := types.WithParentTurn(context.Background())

	h.emitText(ctx, "好，我先建一个测试待办列表")
	h.emitReasoning(ctx, "用户要求并行启动子智能体")

	if len(r.text) != 1 || r.text[0] != "好，我先建一个测试待办列表" {
		t.Fatalf("parent text not delivered: %v", r.text)
	}
	if len(r.reason) != 1 {
		t.Fatalf("parent reasoning not delivered: %v", r.reason)
	}
	if len(r.scopedT) != 0 || len(r.scopedR) != 0 {
		t.Fatalf("parent turn must not use scoped channel: %v %v", r.scopedT, r.scopedR)
	}
}

// 关键回归：子代理 ctx 由父轮 ctx 派生，两者标记同时存在。
// 若判定顺序写反（先判父轮），子代理正文会重新灌进主对话。
func TestEmitPrefersAgentScopeOverParentTurn(t *testing.T) {
	h, r := newRecorder()
	ctx := types.WithParentTurn(context.Background())
	ctx = types.WithStreamScope(ctx, "agent-1")

	h.emitText(ctx, "子代理的正文")
	h.emitReasoning(ctx, "子代理的思考")

	if len(r.text) != 0 || len(r.reason) != 0 {
		t.Fatalf("subagent stream polluted parent channel: text=%v reasoning=%v", r.text, r.reason)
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

	h, r := newRecorder()
	h.emitText(types.WithParentTurn(context.Background()), "")
	if len(r.text) != 0 {
		t.Fatalf("empty chunk should be dropped: %v", r.text)
	}
}
