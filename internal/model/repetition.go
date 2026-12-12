package model

import (
	"context"
	"encoding/json"
	"strconv"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是「单轮回复重复循环检测」在模型协议层的接入点。
//
// 三个协议（OpenAI Chat / Anthropic / Responses）的流式循环各自独立，
// 但观测规则完全一样：把思考、正文、每个工具参数的增量交给本次请求的
// 观测器（types.RepetitionObserver），命中即返回错误终止读取。
// 抽在这里而不是抄三份：阈值语义与「哪一路算哪一路」必须只有一个实现。
//
// 观测器只装在「本轮模型请求」的 ctx 上（由 TurnLoop 注入）；内部辅助
// 调用（记忆召回/提炼、标题生成）从更外层 ctx 派生，没有观测器，天然不受影响。

// observeReasoningDelta 观测思考增量；命中返回 *types.ModelRepetitionLoopError。
func observeReasoningDelta(ctx context.Context, delta string) error {
	observer := types.RepetitionObserverFrom(ctx)
	if observer == nil || delta == "" {
		return nil
	}
	return observer.ObserveReasoningDelta(delta)
}

// observeTextDelta 观测正文增量。
func observeTextDelta(ctx context.Context, delta string) error {
	observer := types.RepetitionObserverFrom(ctx)
	if observer == nil || delta == "" {
		return nil
	}
	return observer.ObserveTextDelta(delta)
}

// observeToolInputDelta 观测某个工具调用的参数分片。key 用协议里的调用
// 下标（index）字符串：同一次调用的分片必须落进同一个窗口。
func observeToolInputDelta(ctx context.Context, key, delta string) error {
	observer := types.RepetitionObserverFrom(ctx)
	if observer == nil || delta == "" {
		return nil
	}
	return observer.ObserveToolInputDelta(key, delta)
}

// observeToolCalls 观测本响应解析出的全部工具调用（同响应内重复计数）。
//
// 跳过 Provider 端已执行的调用：服务端联网/出图在模型看来是「一次搜索」，
// 同参数重复是端点行为，不是模型退化，把它算进来会造成误报。
func observeToolCalls(ctx context.Context, calls []types.ModelToolCall) error {
	observer := types.RepetitionObserverFrom(ctx)
	if observer == nil {
		return nil
	}
	for _, call := range calls {
		if call.ProviderExecuted != nil && *call.ProviderExecuted {
			continue
		}
		if err := observer.ObserveToolCall(call.Name, stableToolInput(call.Input)); err != nil {
			return err
		}
	}
	return nil
}

// stableToolInput 把工具参数归一化成稳定字符串，供重复调用比对。
// 实现在 types：内核的「相同调用+相同结果」提醒也要用同一份归一化。
func stableToolInput(raw json.RawMessage) string {
	return types.StableToolInput(raw)
}

// toolIndexKey 把协议里的调用下标转成观测窗口的 key。
func toolIndexKey(index int) string {
	return strconv.Itoa(index)
}
