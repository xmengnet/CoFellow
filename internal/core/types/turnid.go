package types

import "context"

// turnIDKey 是轮次身份在 ctx 里的键。
//
// 为什么需要它（修复 TurnID 不同源的缺陷）：
//   - SessionSeat 在准入时生成 turnID（`<sessionID>:turn_<ns>`），SubmitResult
//     与落盘用量都拿这个值；
//   - TurnLoop 在 resetUsage 里另生成一个 `turn_<ns>`，轮次生命周期事件用后者。
//
// 于是「提交返回的轮次」与「事件流里的轮次」永远对不上。伙伴的回报/回执、
// 手机端 SSE 续订、用量归集都需要同一个 id。
//
// 由 seat 在执行前注入，loop 优先采用；ctx 里没有时（CLI/测试直接构造 TurnLoop）
// 仍退回自生成，保持旧调用路径行为不变。
type turnIDKey struct{}

// ContextWithTurnID 把轮次身份放进 ctx。空串返回原 ctx。
func ContextWithTurnID(ctx context.Context, turnID string) context.Context {
	if turnID == "" {
		return ctx
	}
	return context.WithValue(ctx, turnIDKey{}, turnID)
}

// TurnIDFromContext 读取 ctx 里的轮次身份；未注入时返回空串。
func TurnIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(turnIDKey{}).(string)
	return id
}
