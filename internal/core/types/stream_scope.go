package types

import "context"

// 本文件定义「一条模型流属于哪个执行者」的上下文标记。
//
// 为什么需要：父轮次与子代理共用同一个 model 客户端实例，而客户端上的
// StreamHandler.OnText 直连父界面。子代理执行时若不做区分，它流出的每个
// token 都会被当成主对话的正文追加到 activeAssistMsg——表现为主界面凭空
// 冒出子代理的思考内容，且输出与子代理报告重复。用 ctx 标记归属是最小
// 侵入的做法：客户端只读 ctx，不需要为每次 Spawn 重新构造连接器。

// StreamScopeKey 是流归属的私有 context 键。
type streamScopeKey struct{}

// WithStreamScope 把本次调用标记为某个子代理（scope = agent ID）。
// 父轮次不标记，保持零值语义。
func WithStreamScope(ctx context.Context, scope string) context.Context {
	if scope == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, streamScopeKey{}, scope)
}

// StreamScope 读取流归属；空串表示父轮次。
func StreamScope(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if scope, ok := ctx.Value(streamScopeKey{}).(string); ok {
		return scope
	}
	return ""
}

// 父轮正文归属不再是本文件的事：它已由 events.go 的 TurnSink 承载。
//
// 旧实现用 WithParentTurn 布尔标记回答「这次调用是不是父轮」，能做的只有
// 「写界面 / 不写界面」二元判定，无法支撑多订阅者与断线重放，且与
// 「这条流属于哪个会话哪一轮」是两回事（kernel-ui-decoupling-spec.md §3）。
// 现在 fail-closed 语义不变，判据换成「ctx 里有没有 TurnSink」。
//
// 本文件只剩子代理 scope：它回答的是另一个问题——同一次父轮上下文里，
// 这段流是子代理产出的还是父轮产出的。两者正交，因此 scope 仍然必要。
