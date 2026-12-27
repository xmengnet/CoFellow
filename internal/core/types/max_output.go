package types

import "context"

// maxOutputTokensKey 是 per-request 输出上限覆盖的 ctx key。
type maxOutputTokensKey struct{}

// WithMaxOutputTokens 给本次模型请求设置输出上限覆盖。
//
// 为什么走 ctx 而不是改 ModelClient 接口：Chat 的实现与测试替身很多，
// 扩签名会把改动扩散到所有调用方；ctx 覆盖是 per-request 的，天然并发安全。
// 请求前按「窗口 − 估算占用 − 1000」收缩 max_tokens，避免输入+输出越窗。
func WithMaxOutputTokens(ctx context.Context, n int) context.Context {
	if ctx == nil || n <= 0 {
		return ctx
	}
	return context.WithValue(ctx, maxOutputTokensKey{}, n)
}

// MaxOutputTokensFromContext 读取本次请求的输出上限覆盖。
// 没有覆盖时返回 (0, false)，调用方沿用客户端配置值。
func MaxOutputTokensFromContext(ctx context.Context) (int, bool) {
	if ctx == nil {
		return 0, false
	}
	n, ok := ctx.Value(maxOutputTokensKey{}).(int)
	if !ok || n <= 0 {
		return 0, false
	}
	return n, true
}
