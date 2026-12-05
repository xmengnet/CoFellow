package loop

import (
	"context"
	"sync/atomic"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件采集「首字时间」（TTFT：time to first token）。
//
// 观测点放在 TurnSink 而不是三个协议实现里：openai / responses / anthropic 的
// 正文增量都要经过 ctx 里的 sink，装饰它即可覆盖全部协议，也不会漏掉后续新增的
// provider。粒度是单次模型请求（StepUsage.TTFTMs），整轮取第一次请求的值。

// firstTokenMark 记录一次模型请求里第一个可见增量到达的时刻。
// 增量回调可能来自读流的 goroutine，用原子 CAS 保证只有第一次生效。
type firstTokenMark struct {
	ns atomic.Int64
}

// mark 记录首字时刻；已经记录过则忽略。
func (m *firstTokenMark) mark() {
	if m == nil {
		return
	}
	m.ns.CompareAndSwap(0, time.Now().UnixNano())
}

// duration 返回从 start 到首字的耗时；没有首字时返回 0。
func (m *firstTokenMark) duration(start time.Time) time.Duration {
	if m == nil {
		return 0
	}
	ns := m.ns.Load()
	if ns == 0 {
		return 0
	}
	d := time.Duration(ns - start.UnixNano())
	if d < 0 {
		return 0
	}
	return d
}

// firstTokenSink 观测首字时刻后原样转发事件。
//
// 只认正文与思考增量：tool.start 是整段响应解析完之后才发出的，
// 用它计时等于把「生成完整工具调用 JSON 的时间」算成首字延迟。
type firstTokenSink struct {
	next types.TurnSink
	mark *firstTokenMark
}

func (s *firstTokenSink) Emit(ev types.TurnEvent) {
	switch ev.Kind {
	case types.EventText, types.EventReasoning:
		s.mark.mark()
	}
	if s.next != nil {
		s.next.Emit(ev)
	}
}

// withFirstTokenSink 在 ctx 已挂 TurnSink 时套一层观测装饰。
// 没有 sink（CLI / 自动化 / 内部辅助调用）时原样返回，避免让模型层误以为
// 有人在听而白做事件序列化。
func withFirstTokenSink(ctx context.Context, mark *firstTokenMark) context.Context {
	sink := types.TurnSinkFrom(ctx)
	if sink == nil {
		return ctx
	}
	return types.WithTurnSink(ctx, &firstTokenSink{next: sink, mark: mark})
}
