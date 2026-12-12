package context

import (
	"encoding/json"
	"testing"
)

func settledCall(id, name, input, result string) SettledToolCall {
	return SettledToolCall{
		ToolCallID: id,
		ToolName:   name,
		Input:      json.RawMessage(input),
		Result:     result,
	}
}

func TestRepeatedResultGuard_TriggersOnSecondIdenticalBatch(t *testing.T) {
	g := NewRepeatedResultGuard()
	call := settledCall("c1", "Read", `{"file_path":"a.go"}`, "package main")

	if warnings := g.Observe([]SettledToolCall{call}); len(warnings) != 0 {
		t.Fatalf("第一批不应提醒: %+v", warnings)
	}
	warnings := g.Observe([]SettledToolCall{settledCall("c2", "Read", `{"file_path":"a.go"}`, "package main")})
	if len(warnings) != 1 {
		t.Fatalf("第二批应提醒一次，实际 %d", len(warnings))
	}
	w := warnings[0]
	if w.ObservedCount != 2 || w.Threshold != RepeatedToolResultWarningThreshold {
		t.Fatalf("observed=%d threshold=%d", w.ObservedCount, w.Threshold)
	}
	if !w.WarningInjected {
		t.Fatalf("预算内应注入提醒")
	}
	if w.ToolName != "Read" || w.ToolCallID != "c2" {
		t.Fatalf("工具定位错误: %+v", w)
	}
}

func TestRepeatedResultGuard_DifferentResultNotWarned(t *testing.T) {
	g := NewRepeatedResultGuard()
	g.Observe([]SettledToolCall{settledCall("c1", "Read", `{"file_path":"a.go"}`, "第一版")})
	warnings := g.Observe([]SettledToolCall{settledCall("c2", "Read", `{"file_path":"a.go"}`, "第二版")})
	if len(warnings) != 0 {
		t.Fatalf("结果不同不应提醒: %+v", warnings)
	}
}

func TestRepeatedResultGuard_NonConsecutiveStillWarned(t *testing.T) {
	g := NewRepeatedResultGuard()
	g.Observe([]SettledToolCall{settledCall("c1", "Read", `{"file_path":"a.go"}`, "same")})
	g.Observe([]SettledToolCall{settledCall("c2", "Bash", `{"command":"ls"}`, "a b c")})
	warnings := g.Observe([]SettledToolCall{settledCall("c3", "Read", `{"file_path":"a.go"}`, "same")})
	if len(warnings) != 1 {
		t.Fatalf("非连续重复也应提醒，实际 %d", len(warnings))
	}
}

func TestRepeatedResultGuard_ExemptPollingTools(t *testing.T) {
	g := NewRepeatedResultGuard()
	for i := 0; i < 3; i++ {
		warnings := g.Observe([]SettledToolCall{
			settledCall("c"+string(rune('1'+i)), "TaskOutput", `{"task_id":"t1"}`, "same"),
			settledCall("d"+string(rune('1'+i)), "TodoRead", `{}`, "same"),
		})
		if len(warnings) != 0 {
			t.Fatalf("轮询类工具不应提醒: %+v", warnings)
		}
	}
}

func TestRepeatedResultGuard_WindowDropsOldKeys(t *testing.T) {
	g := NewRepeatedResultGuard()
	g.Observe([]SettledToolCall{settledCall("c1", "Read", `{"file_path":"a.go"}`, "same")})
	// 再塞满一个窗口的其他批次，把第一次挤出窗口。
	for i := 0; i < RepeatedToolResultWindowBatches; i++ {
		g.Observe([]SettledToolCall{
			settledCall("x"+string(rune('a'+i)), "Bash", `{"command":"echo `+string(rune('a'+i))+`"}`, "out"),
		})
	}
	warnings := g.Observe([]SettledToolCall{settledCall("c2", "Read", `{"file_path":"a.go"}`, "same")})
	if len(warnings) != 0 {
		t.Fatalf("超出窗口的旧调用不应再提醒: %+v", warnings)
	}
}

func TestRepeatedResultGuard_InjectionBudget(t *testing.T) {
	g := NewRepeatedResultGuard()
	inputs := []string{`{"file_path":"a"}`, `{"file_path":"b"}`, `{"file_path":"c"}`, `{"file_path":"d"}`}
	first := make([]SettledToolCall, 0, len(inputs))
	second := make([]SettledToolCall, 0, len(inputs))
	for i, in := range inputs {
		first = append(first, settledCall("f"+string(rune('1'+i)), "Read", in, "same"))
		second = append(second, settledCall("s"+string(rune('1'+i)), "Read", in, "same"))
	}
	g.Observe(first)
	warnings := g.Observe(second)
	if len(warnings) != len(inputs) {
		t.Fatalf("warning 数 = %d, want %d", len(warnings), len(inputs))
	}
	injected := 0
	for _, w := range warnings {
		if w.WarningInjected {
			injected++
		}
	}
	if injected != RepeatedToolResultMaxWarningsPerTurn {
		t.Fatalf("注入条数 = %d, want %d", injected, RepeatedToolResultMaxWarningsPerTurn)
	}
}

func TestRepeatedResultGuard_Reset(t *testing.T) {
	g := NewRepeatedResultGuard()
	g.Observe([]SettledToolCall{settledCall("c1", "Read", `{"file_path":"a"}`, "same")})
	g.Observe([]SettledToolCall{settledCall("c2", "Read", `{"file_path":"a"}`, "same")})
	g.Reset()
	if warnings := g.Observe([]SettledToolCall{settledCall("c3", "Read", `{"file_path":"a"}`, "same")}); len(warnings) != 0 {
		t.Fatalf("Reset 后应重新计数: %+v", warnings)
	}
}

func TestRepeatedResultGuard_SameBatchCountedOnce(t *testing.T) {
	g := NewRepeatedResultGuard()
	// 同一批次里两个相同调用只算一次：否则一次并行重复调用就会误报。
	warnings := g.Observe([]SettledToolCall{
		settledCall("c1", "Read", `{"file_path":"a"}`, "same"),
		settledCall("c2", "Read", `{"file_path":"a"}`, "same"),
	})
	if len(warnings) != 0 {
		t.Fatalf("同批次重复不应提醒: %+v", warnings)
	}
}

// 保证 JSON 键序不同但语义相同的参数被视为同一调用。
func TestRepeatedResultGuard_StableInputOrder(t *testing.T) {
	g := NewRepeatedResultGuard()
	g.Observe([]SettledToolCall{settledCall("c1", "Read", `{"a":1,"b":2}`, "same")})
	warnings := g.Observe([]SettledToolCall{settledCall("c2", "Read", `{"b":2,"a":1}`, "same")})
	if len(warnings) != 1 {
		t.Fatalf("键序不同的相同参数应提醒，实际 %d", len(warnings))
	}
}
