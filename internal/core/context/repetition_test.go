package context

import (
	"fmt"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// feedText 按固定块大小把文本喂给检测器，模拟流式增量。
// 返回第一个非 nil 错误（命中即停）。
func feedText(d types.RepetitionObserver, chunkSize int, text string) error {
	runes := []rune(text)
	for start := 0; start < len(runes); start += chunkSize {
		end := start + chunkSize
		if end > len(runes) {
			end = len(runes)
		}
		if err := d.ObserveTextDelta(string(runes[start:end])); err != nil {
			return err
		}
	}
	return nil
}

// diverseText 构造一段内容多样、长度超过检测窗口的文本。
// 用递增编号与唯一标记，避免任何周期性重复。
func diverseText(targetRunes int) string {
	var sb strings.Builder
	for i := 0; sb.Len() < targetRunes*3; i++ {
		fmt.Fprintf(&sb, "第%d行：这是用途各异的说明文字，编号 %d，唯一标记 %x，校验 %d。\n",
			i, i*37+11, i*7919+3, (i*i)%997)
	}
	return sb.String()
}

func TestRepetitionDetector_ObserveText_TriggersOnRepeatedTail(t *testing.T) {
	detector := newRepetitionDetector()
	// 同一句话反复写：压缩比远低于 0.08。
	text := strings.Repeat("Go. Emit. Now. ", 600)

	err := feedText(detector, 32, text)
	if err == nil {
		t.Fatalf("重复文本未触发检测")
	}
	repErr, ok := types.AsModelRepetitionLoopError(err)
	if !ok {
		t.Fatalf("错误类型 = %T, 期望 *types.ModelRepetitionLoopError", err)
	}
	if repErr.Detection.Kind != types.RepetitionKindCompressibleTail {
		t.Fatalf("kind = %q, 期望 %q", repErr.Detection.Kind, types.RepetitionKindCompressibleTail)
	}
	if repErr.Detection.Stream != types.RepetitionStreamText {
		t.Fatalf("stream = %q, 期望 text", repErr.Detection.Stream)
	}
	if repErr.Detection.CompressionRatio >= RepetitionCompressionRatio {
		t.Fatalf("compressionRatio = %v, 期望 < %v", repErr.Detection.CompressionRatio, RepetitionCompressionRatio)
	}
	if repErr.Detection.GeneratedChars == 0 {
		t.Fatalf("generatedChars 未统计")
	}
	if !repErr.StreamRecoverable() {
		t.Fatalf("重复循环错误必须可恢复")
	}
	if got := repErr.StreamRecoveryKind(); got != "repetition_loop" {
		t.Fatalf("StreamRecoveryKind = %q", got)
	}
}

func TestRepetitionDetector_ObserveText_IgnoresDiverseText(t *testing.T) {
	detector := newRepetitionDetector()
	// 内容多样、长度超过一个窗口：不应误报。
	text := diverseText(RepetitionWindowChars + RepetitionCheckStepChars*4)

	if err := feedText(detector, 64, text); err != nil {
		t.Fatalf("正常文本被误判为重复: %v", err)
	}
}

func TestRepetitionDetector_ObserveToolCall_TriggersAtFifthDuplicate(t *testing.T) {
	detector := newRepetitionDetector()
	input := `{"file_path":"a.txt","content":"x"}`

	for i := 1; i < DuplicateToolCallsInOneResponse; i++ {
		if err := detector.ObserveToolCall("Write", input); err != nil {
			t.Fatalf("第 %d 次重复就触发了: %v", i, err)
		}
	}
	err := detector.ObserveToolCall("Write", input)
	if err == nil {
		t.Fatalf("第 %d 次重复未触发", DuplicateToolCallsInOneResponse)
	}
	repErr, ok := types.AsModelRepetitionLoopError(err)
	if !ok {
		t.Fatalf("错误类型 = %T", err)
	}
	if repErr.Detection.Kind != types.RepetitionKindDuplicateToolCall {
		t.Fatalf("kind = %q", repErr.Detection.Kind)
	}
	if repErr.Detection.ToolName != "Write" {
		t.Fatalf("toolName = %q", repErr.Detection.ToolName)
	}
}

func TestRepetitionDetector_ObserveToolCall_DifferentInputNotCounted(t *testing.T) {
	detector := newRepetitionDetector()
	for i := 0; i < DuplicateToolCallsInOneResponse+2; i++ {
		input := fmt.Sprintf(`{"file_path":"a%d.txt"}`, i)
		if err := detector.ObserveToolCall("Read", input); err != nil {
			t.Fatalf("不同输入被当成重复: %v", err)
		}
	}
}

func TestRepetitionDetector_StreamsAreIndependent(t *testing.T) {
	detector := newRepetitionDetector()
	// 思考正常、正文重复：只有正文这一路命中。
	if err := feedText(detector, 64, diverseText(RepetitionWindowChars+RepetitionCheckStepChars*4)); err != nil {
		t.Fatalf("正文正常文本误报: %v", err)
	}
	reasoning := strings.Repeat("hmm, ", 2000)
	err := func() error {
		for _, chunk := range chunkRunes(reasoning, 32) {
			if err := detector.ObserveReasoningDelta(chunk); err != nil {
				return err
			}
		}
		return nil
	}()
	if err == nil {
		t.Fatalf("重复思考未触发")
	}
	repErr, _ := types.AsModelRepetitionLoopError(err)
	if repErr == nil || repErr.Detection.Stream != types.RepetitionStreamReasoning {
		t.Fatalf("stream = %v, 期望 reasoning", repErr)
	}
}

func TestRepetitionGuard_BeginRequest_DisablesAfterBudget(t *testing.T) {
	guard := NewRepetitionGuard(2)
	if guard.BeginRequest() == nil {
		t.Fatalf("预算未用尽时应返回检测器")
	}
	guard.RecordResend()
	if guard.BeginRequest() == nil {
		t.Fatalf("剩余 1 次预算时应返回检测器")
	}
	guard.RecordResend()
	if got := guard.BeginRequest(); got != nil {
		t.Fatalf("预算用尽后应返回 nil，实际 %T", got)
	}
	guard.Reset()
	if guard.BeginRequest() == nil {
		t.Fatalf("Reset 后应恢复检测")
	}
	if got := guard.ResendCount(); got != 0 {
		t.Fatalf("Reset 后 resendCount = %d", got)
	}
}

func TestRepetitionGuard_BeginRequest_ZeroDisables(t *testing.T) {
	guard := NewRepetitionGuard(0)
	if got := guard.BeginRequest(); got != nil {
		t.Fatalf("maxResends=0 表示关闭检测，实际 %T", got)
	}
}

func TestRepetitionGuard_NilSafe(t *testing.T) {
	var guard *RepetitionGuard
	if got := guard.BeginRequest(); got != nil {
		t.Fatalf("nil guard 应返回 nil")
	}
	guard.RecordResend()
	guard.Reset()
	if got := guard.ResendCount(); got != 0 {
		t.Fatalf("nil guard 计数 = %d", got)
	}
}

// chunkRunes 把字符串按 rune 切成块。
func chunkRunes(s string, size int) []string {
	runes := []rune(s)
	out := make([]string, 0, len(runes)/size+1)
	for start := 0; start < len(runes); start += size {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[start:end]))
	}
	return out
}
