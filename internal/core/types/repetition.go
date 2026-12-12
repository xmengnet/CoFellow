package types

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// 本文件定义「单轮回复重复循环检测」的内核契约（对齐原版 ZCode
// docs/design/v2/loop/model-anomaly-fallbacks.md §5）。
//
// 为什么把接口放在 types：检测器由 kernel loop 创建（预算与事件归它管），
// 增量观测点在最底层的模型客户端（openai/anthropic/responses 三个协议）。
// 模型层若直接依赖 core/context 会把「协议实现」和「轮次策略」绑在一起；
// 这里只暴露一个按请求的观测接口，模型层看到的只是「这几段流是否已经退化」。

// RepetitionStreamKind 标识重复出现在哪一路输出上。
//
// 三路必须分开检测：思考、正文、工具参数的生成节奏与内容形态完全不同，
// 合在一起算压缩比会把「正文正常复述思考」误判成循环。
type RepetitionStreamKind string

const (
	RepetitionStreamReasoning RepetitionStreamKind = "reasoning"
	RepetitionStreamText      RepetitionStreamKind = "text"
	RepetitionStreamToolInput RepetitionStreamKind = "tool_input"
)

// RepetitionLoopDetection 是一次命中检测的完整事实，供日志与事件使用。
type RepetitionLoopDetection struct {
	// Kind 是命中规则的类别：compressible_tail（压缩比过低）或
	// duplicate_tool_calls（单响应内相同工具调用过多）。
	Kind string
	// Stream 是命中的输出路。
	Stream RepetitionStreamKind
	// CompressionRatio 最近窗口的压缩比；重复工具调用规则没有该值。
	CompressionRatio float64
	// GeneratedChars 本次响应到命中为止已生成的字符数（各路合计）。
	GeneratedChars int
	// UnitPreview 重复片段预览（截断到 80 字符），只进日志，不进模型上下文。
	UnitPreview string
	// ToolName 重复调用的工具名（仅 duplicate_tool_calls）。
	ToolName string
}

// 检测规则类别。
const (
	RepetitionKindCompressibleTail  = "compressible_tail"
	RepetitionKindDuplicateToolCall = "duplicate_tool_calls"
)

// ModelRepetitionLoopError 表示本次回复已退化成重复循环，必须丢弃并原样重发。
//
// 它显式声明可恢复：loop 的流恢复分支（stream recovery）据此把它当作
// 「主动中断的流」处理——丢弃尚未提交的助手尾巴、从安全锚点重发同一请求。
// 与普通断流的区别只体现在事件与日志（category=repetition_loop）。
type ModelRepetitionLoopError struct {
	Detection RepetitionLoopDetection
}

// Error 实现 error。
func (e *ModelRepetitionLoopError) Error() string {
	return "model output degenerated into a repetition loop in " + string(e.Detection.Stream) +
		"; the response is discarded and the request re-issued"
}

// StreamRecoverable 让 loop 的 isRetryableStreamError 把它判为可恢复。
func (e *ModelRepetitionLoopError) StreamRecoverable() bool { return true }

// StreamRecoveryKind 是日志/事件里的稳定类别。
func (e *ModelRepetitionLoopError) StreamRecoveryKind() string { return "repetition_loop" }

// AsModelRepetitionLoopError 提取重复循环错误；ok=false 表示是别的错误。
//
// 用 errors.As 而不是类型断言：模型层可能把它包进协议层的错误链（如
// "read stream: %w"），类型断言会漏掉。
func AsModelRepetitionLoopError(err error) (*ModelRepetitionLoopError, bool) {
	var target *ModelRepetitionLoopError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// RepetitionObserver 是一次模型请求的流式观测器。
//
// 生命周期严格是「一次请求」：loop 在每次 Chat 前创建，命中即随错误返回；
// 重发时创建新的实例。它不持有跨请求状态——重发预算在 loop 侧计。
//
// 方法返回非 nil 表示本次回复已被判定为重复循环，调用方必须立刻停止
// 读取上游流并返回该错误。
type RepetitionObserver interface {
	ObserveReasoningDelta(delta string) error
	ObserveTextDelta(delta string) error
	ObserveToolInputDelta(key, delta string) error
	ObserveToolCall(name, input string) error
}

// repetitionObserverKey 是观测器的私有 context 键。
type repetitionObserverKey struct{}

// WithRepetitionObserver 把观测器放进 ctx。
//
// 只装在「本轮模型请求」的 ctx 上（loop 的 callCtx），内部辅助调用
// （记忆召回/提炼、标题生成）的 ctx 从更外层派生，不会带上它。
// 子代理有自己的 child TurnLoop，会装自己的观测器，互不串台。
func WithRepetitionObserver(ctx context.Context, observer RepetitionObserver) context.Context {
	if ctx == nil || observer == nil {
		return ctx
	}
	return context.WithValue(ctx, repetitionObserverKey{}, observer)
}

// RepetitionObserverFrom 读取观测器；nil 表示本次调用不检测。
func RepetitionObserverFrom(ctx context.Context) RepetitionObserver {
	if ctx == nil {
		return nil
	}
	observer, _ := ctx.Value(repetitionObserverKey{}).(RepetitionObserver)
	return observer
}

// StableToolInput 把工具参数归一化成稳定字符串，供「相同调用」比对。
//
// 不能直接比原始字节：同一组参数在不同响应里可能有空白、键序差异
// （{"a":1,"b":2} 与 {"b":2,"a":1}），会让「完全相同的调用」漏判。
// 解析失败时回退原文——畸形参数由工具层报错，不该在这里吞掉。
//
// 放在 types 而不是某个实现包：模型层（重复循环检测）与内核
// （相同调用+相同结果提醒）都要用，且两边不能互相 import。
func StableToolInput(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "{}"
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return text
	}
	normalized, err := json.Marshal(value)
	if err != nil {
		return text
	}
	return string(normalized)
}
