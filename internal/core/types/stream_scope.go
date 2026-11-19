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

// parentTurnKey 是「这次调用属于主对话父轮次」的私有 context 键。
type parentTurnKey struct{}

// WithParentTurn 把一次模型调用标记为父轮次的正文来源。
//
// 为什么需要：主对话客户端被不止一个调用方共用——TurnLoop 的每个 step 是父轮正文，
// 而记忆召回选择器、记忆提炼器也复用同一个 client，它们的输出（例如召回器返回的
// ["a.md","b.md"]）原本没有任何 scope，于是被 emitText 当成父轮正文追加到界面上，
// 表现为回复开头凭空出现一串文件名。
//
// 改成 fail-closed：只有显式打了本标记的调用才能写界面。新增任何内部辅助调用
// （召回、提炼、连接测试…）都不必记得「关掉输出」，默认就是静默的。
func WithParentTurn(ctx context.Context) context.Context {
	if ctx == nil {
		return nil
	}
	return context.WithValue(ctx, parentTurnKey{}, true)
}

// IsParentTurn 报告本次调用是否被显式标记为父轮正文来源。
func IsParentTurn(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	ok, _ := ctx.Value(parentTurnKey{}).(bool)
	return ok
}
