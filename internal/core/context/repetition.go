package context

import (
	"bytes"
	"compress/zlib"
	"math"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/core/types"
)

// 单轮回复重复循环检测（对齐原版 ZCode
// docs/design/v2/loop/model-anomaly-fallbacks.md §5）。
//
// 模型偶尔会在一次回复的结尾陷入循环：思考、正文或某个工具参数（最常见是
// Write 的文件内容）里反复写同一段话，一直写到输出上限。这一轮的输出全部
// 作废，用户还要等它写满（128k 输出要十几分钟）。原版评测的结论是**原样重发
// 同一个请求**最有效（重发后再次重复的比例只有 2%~4%），从此前内容接着写反而
// 有三分之一再次跑偏。所以这里的职责只有「尽早判定」；丢弃与重发由 loop 的
// stream recovery 负责。
//
// 阈值是在原版 GLM-5.x 的评测与线上样本上调定的：窗口太短会把规整的表格、
// 长代码误判成重复。改阈值前必须用新样本重新评估召回与误报，不能凭感觉调。

const (
	// RepetitionWindowChars 判定窗口（rune）：每步取最近这么多字符算压缩比。
	RepetitionWindowChars = 4000
	// RepetitionCheckStepChars 检查步长（rune）：每收到这么多新字符检查一次。
	RepetitionCheckStepChars = 256
	// RepetitionCompressionRatio 压缩比阈值：低于它判为陷入重复。
	RepetitionCompressionRatio = 0.08
	// repetitionDeflateLevel 与 Node zlib.deflateSync 的 level 6 对齐。
	repetitionDeflateLevel = 6
	// DuplicateToolCallsInOneResponse 单次响应内相同工具调用的判定次数。
	//
	// 只看「同一次响应」，跨步的连续重复由 LoopGuard（§4.1）负责。
	DuplicateToolCallsInOneResponse = 5
	// repetitionBufferKeepChars / repetitionBufferTrimChars 控制缓冲区上限：
	// 128k 输出不能整段留在检测器里，超过 4 个窗口时裁到 2 个窗口。
	repetitionBufferKeepChars = RepetitionWindowChars * 2
	repetitionBufferTrimChars = RepetitionWindowChars * 4
	// repetitionUnitPreviewChars 重复片段预览长度（只进日志）。
	repetitionUnitPreviewChars = 80
	// DefaultRepetitionLoopMaxResends 同一模型请求最多因重复中断重发几次。
	//
	// 与原版默认值一致：2 次；配置为 0 表示关闭检测。用完后该请求按原样
	// 走完（必要时由输出续写接手），而不是无限截断重发。
	DefaultRepetitionLoopMaxResends = 2
)

// repetitionStreamBuffer 是一路输出（reasoning / 正文 / 某个工具参数）的滚动窗口。
//
// 按 rune 累积而不是字节：原版按 JS 字符计数，中文内容的窗口不能缩水成
// 四分之一（会显著提高误报）。缓冲区上限只有 16000 rune，代价可忽略。
type repetitionStreamBuffer struct {
	chars       []rune
	nextCheckAt int
}

// repetitionDetector 是一次模型请求的检测器，不跨请求复用。
type repetitionDetector struct {
	buffers        map[string]*repetitionStreamBuffer
	toolCallCounts map[string]int
	generatedChars int
}

// newRepetitionDetector 创建一次请求的检测器。
func newRepetitionDetector() *repetitionDetector {
	return &repetitionDetector{
		buffers:        make(map[string]*repetitionStreamBuffer),
		toolCallCounts: make(map[string]int),
	}
}

// ObserveReasoningDelta 观测思考增量。
func (d *repetitionDetector) ObserveReasoningDelta(delta string) error {
	return d.observe(types.RepetitionStreamReasoning, "reasoning", delta)
}

// ObserveTextDelta 观测正文增量。
func (d *repetitionDetector) ObserveTextDelta(delta string) error {
	return d.observe(types.RepetitionStreamText, "text", delta)
}

// ObserveToolInputDelta 观测某个工具调用的参数增量。key 由协议层给出
// （工具调用下标或 ID），同一调用的分片必须落在同一个窗口里。
func (d *repetitionDetector) ObserveToolInputDelta(key, delta string) error {
	return d.observe(types.RepetitionStreamToolInput, key, delta)
}

// ObserveToolCall 观测一个已解析完成的工具调用（同响应内重复计数）。
func (d *repetitionDetector) ObserveToolCall(name, input string) error {
	signature := name + ":" + input
	d.toolCallCounts[signature]++
	if d.toolCallCounts[signature] < DuplicateToolCallsInOneResponse {
		return nil
	}
	return &types.ModelRepetitionLoopError{Detection: types.RepetitionLoopDetection{
		Kind:           types.RepetitionKindDuplicateToolCall,
		Stream:         types.RepetitionStreamToolInput,
		GeneratedChars: d.generatedChars,
		ToolName:       name,
		UnitPreview:    truncateRunes(input, repetitionUnitPreviewChars),
	}}
}

// observe 把一段增量追加到对应窗口，并在跨过检查点时计算压缩比。
//
// 命中后调用方会立刻终止请求，因此这里不需要「已命中」状态；
// 同一次请求里对同一路继续喂增量不会重复报错（上层已经停了流）。
func (d *repetitionDetector) observe(stream types.RepetitionStreamKind, key, delta string) error {
	if delta == "" {
		return nil
	}
	d.generatedChars += utf8.RuneCountInString(delta)
	bufferKey := string(stream) + ":" + key
	buffer := d.buffers[bufferKey]
	if buffer == nil {
		buffer = &repetitionStreamBuffer{nextCheckAt: RepetitionWindowChars}
		d.buffers[bufferKey] = buffer
	}
	buffer.chars = append(buffer.chars, []rune(delta)...)

	// 超限时丢掉前段，并把检查点一起平移，保证窗口始终是「最近 N 个字符」。
	if len(buffer.chars) > repetitionBufferTrimChars {
		dropped := len(buffer.chars) - repetitionBufferKeepChars
		buffer.chars = append([]rune(nil), buffer.chars[dropped:]...)
		buffer.nextCheckAt -= dropped
		if buffer.nextCheckAt < RepetitionWindowChars {
			buffer.nextCheckAt = RepetitionWindowChars
		}
	}

	for len(buffer.chars) >= buffer.nextCheckAt {
		end := buffer.nextCheckAt
		buffer.nextCheckAt += RepetitionCheckStepChars
		start := end - RepetitionWindowChars
		if start < 0 {
			start = 0
		}
		window := string(buffer.chars[start:end])
		ratio := repetitionCompressionRatio(window)
		if ratio < RepetitionCompressionRatio {
			return &types.ModelRepetitionLoopError{Detection: types.RepetitionLoopDetection{
				Kind:             types.RepetitionKindCompressibleTail,
				Stream:           stream,
				CompressionRatio: math.Round(ratio*10000) / 10000,
				GeneratedChars:   d.generatedChars,
				UnitPreview:      tailRunes(window, repetitionUnitPreviewChars),
			}}
		}
	}
	return nil
}

// repetitionCompressionRatio 返回窗口的 zlib 压缩比。
//
// 分母用 UTF-8 字节数（与原版 Buffer.from(window, "utf8") 一致），不用
// rune 数：压缩器看到的是字节，中文窗口按 rune 当分母会让比值虚高、漏报。
func repetitionCompressionRatio(window string) float64 {
	if window == "" {
		return 1
	}
	raw := []byte(window)
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, repetitionDeflateLevel)
	if err != nil {
		return 1
	}
	if _, err := zw.Write(raw); err != nil {
		return 1
	}
	if err := zw.Close(); err != nil {
		return 1
	}
	return float64(buf.Len()) / float64(len(raw))
}

// truncateRunes 保留前 n 个 rune。
func truncateRunes(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n])
}

// tailRunes 保留最后 n 个 rune。
func tailRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}

// RepetitionGuard 是一次轮次里的重复循环闸门：管重发预算，按请求发检测器。
//
// 预算按「请求链」累计：命中一次 +1，重发；达到上限后 BeginRequest 返回
// nil（该请求不再检测，按原样走完）；任一步正常结束后 Reset 清零。
// 与原版 state.repetitionLoopResendCount 的语义一致。
type RepetitionGuard struct {
	maxResends  int
	resendCount int
}

// NewRepetitionGuard 创建闸门；maxResends <= 0 表示关闭检测。
func NewRepetitionGuard(maxResends int) *RepetitionGuard {
	if maxResends < 0 {
		maxResends = 0
	}
	return &RepetitionGuard{maxResends: maxResends}
}

// BeginRequest 为一次模型请求创建检测器；预算用尽或关闭时返回 nil。
func (g *RepetitionGuard) BeginRequest() types.RepetitionObserver {
	if g == nil || g.maxResends <= 0 || g.resendCount >= g.maxResends {
		return nil
	}
	return newRepetitionDetector()
}

// RecordResend 记一次因重复而重发，返回当前已重发次数。
func (g *RepetitionGuard) RecordResend() int {
	if g == nil {
		return 0
	}
	g.resendCount++
	return g.resendCount
}

// Reset 在一步模型请求正常结束后清零预算。
func (g *RepetitionGuard) Reset() {
	if g == nil {
		return
	}
	g.resendCount = 0
}

// ResendCount 返回当前请求链已重发次数（只读，供测试与日志）。
func (g *RepetitionGuard) ResendCount() int {
	if g == nil {
		return 0
	}
	return g.resendCount
}
