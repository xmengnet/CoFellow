package loop

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// providerExecutedStep 构造一次「模型返回正文 + 全部调用都由 Provider 执行」
// 的响应：这正是服务端联网（deepseek_web_search）的形状。
func providerExecutedStep(text string, calls ...types.ModelToolCall) *ModelStepResponse {
	return &ModelStepResponse{Text: text, ToolCalls: calls}
}

func serverSearchCall(id, output string) types.ModelToolCall {
	flag := true
	return types.ModelToolCall{
		ID:               id,
		Name:             "web_search",
		Input:            RawJSON(map[string]any{"kind": "deep_search"}),
		ProviderExecuted: &flag,
		ProviderOutput:   output,
	}
}

// TestTurnLoop_ProviderExecutedCallsFinishTurn 服务端已执行的调用不该让
// 状态机从 executing_tools 直接跳到 completing（非法转换），
// 也不该再向模型发一次请求。
//
// 线上表现：turn.finished 带 errorTitle「本轮执行失败」，
// 错误正文是 invalid turn phase transition from "executing_tools" to "completing"。
func TestTurnLoop_ProviderExecutedCallsFinishTurn(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(noopReadTool{})

	model := &recordingModel{
		steps: []*ModelStepResponse{
			providerExecutedStep("杭州今天有雨。",
				serverSearchCall("srv_1", `Web search results for query: "杭州天气"`),
				serverSearchCall("srv_2", "Fetched page: 杭州天气"),
			),
		},
		final: "unreachable",
	}
	tl := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 20})

	history, err := tl.ExecuteTurn(context.Background(), "搜索", nil)
	if err != nil {
		t.Fatalf("服务端已执行的调用不应让本轮失败：%v", err)
	}
	// 只发一次请求：服务端调用已经在同一次响应里结算完毕。
	if len(model.seen) != 1 {
		t.Fatalf("应只发 1 次请求，实际 %d 次", len(model.seen))
	}
	// 正文在 assistant 消息上；它后面还跟着两条 tool 结果（铁律 2）。
	var text string
	for _, m := range history {
		if m.Role == types.RoleAssistant {
			text += m.Content.PlainText()
		}
	}
	if !strings.Contains(text, "杭州今天有雨") {
		t.Fatalf("正文丢了：history=%+v", history)
	}
	// 历史必须闭合：每个调用都有对应的 tool 结果。
	assertToolResultsClosed(t, history, 2)
}

// TestTurnLoop_ProviderExecutedDoesNotDuplicateToolEvents 服务端工具的卡片
// 由模型客户端在流式过程中上报（EventProviderToolStart），loop 不能再发一次，
// 否则同一次调用会出现两张卡。
func TestTurnLoop_ProviderExecutedEmitsToolEvents(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(noopReadTool{})

	model := &recordingModel{
		steps: []*ModelStepResponse{
			providerExecutedStep("结果如下。",
				serverSearchCall("srv_1", `Web search results for query: "q"`),
			),
		},
	}

	var starts, ends []string
	tl := NewTurnLoop(reg, model, TurnLoopOptions{
		MaxSteps: 20,
		OnToolStart: func(ev ToolEvent) {
			starts = append(starts, ev.CallID)
		},
		OnToolEnd: func(ev ToolEvent) {
			ends = append(ends, ev.CallID)
		},
	})

	if _, err := tl.ExecuteTurn(context.Background(), "搜索", nil); err != nil {
		t.Fatalf("turn: %v", err)
	}
	// start 由客户端在流式过程中上报，loop 不再发（否则双卡）。
	if len(starts) != 0 {
		t.Fatalf("loop 不应重复上报 tool.start：%v", starts)
	}
	// end 仍由 loop 发：它同时是写 tool 结果与统计的闭合点。
	// UI 的 upsertToolEnd 会原地更新已存在的卡片，不会建第二张。
	if len(ends) != 1 || ends[0] != "srv_1" {
		t.Fatalf("loop 应上报 tool.end：%v", ends)
	}
}

// TestTurnLoop_ProviderExecutedToolEndCarriesOutput 结算结果必须写进历史：
// 卡片展开要看它，模型下一步也要靠它闭合（铁律 2）。
func TestTurnLoop_ProviderExecutedToolEndCarriesOutput(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(noopReadTool{})

	const want = `Web search results for query: "q" (via DeepSeek Search)`
	model := &recordingModel{
		steps: []*ModelStepResponse{
			providerExecutedStep("done", serverSearchCall("srv_1", want)),
		},
	}

	tl := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 20})
	history, err := tl.ExecuteTurn(context.Background(), "搜索", nil)
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	var got string
	for _, m := range history {
		if m.Role == types.RoleTool && m.ToolCallID == "srv_1" {
			got = m.Content.PlainText()
		}
	}
	if !strings.Contains(got, "DeepSeek Search") {
		t.Fatalf("tool 结果没有带上内容：%q", got)
	}
}

// assertToolResultsClosed 校验铁律 2：每个 tool call 都有对应结果。
func assertToolResultsClosed(t *testing.T, history []types.ModelMessage, want int) {
	t.Helper()
	pending := make(map[string]bool)
	results := 0
	for _, m := range history {
		switch m.Role {
		case types.RoleAssistant:
			for _, c := range m.ToolCalls {
				pending[c.ID] = true
			}
		case types.RoleTool:
			delete(pending, m.ToolCallID)
			results++
		}
	}
	if len(pending) != 0 {
		t.Fatalf("存在未闭合的工具调用：%v", pending)
	}
	if results != want {
		t.Fatalf("tool 结果数 = %d，want %d", results, want)
	}
}
