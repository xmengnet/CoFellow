package context

// microcompact_test.go：微压缩必须只清「安全的旧工具输出」。
//
// 每条规则都对应一种真实的坏结果：
//   - 按条数保留 -> 同一批并行调用被拆开，模型以为自己没读过某个文件；
//   - 清白名单外工具 -> 清掉 TodoWrite/ToolSearch 的输出，模型丢失计划与工具面；
//   - 清错误结果 -> 模型反复重试同一个失败调用；
//   - 清带媒体的结果 -> 图片被占位文本替换，视觉内容永久消失；
//   - 收益太小仍执行 -> 改一排消息只为省几十 token，破坏前缀缓存。

import (
	"fmt"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

func toolCallMsg(id string, calls ...types.ModelToolCall) types.ModelMessage {
	return types.ModelMessage{ID: id, Role: types.RoleAssistant, ToolCalls: calls}
}

func toolResultMsg(id, callID, text string) types.ModelMessage {
	return types.ModelMessage{
		ID:         id,
		Role:       types.RoleTool,
		ToolCallID: callID,
		Content:    types.NewTextContent(text),
	}
}

func bigOutput(label string) string { return strings.Repeat(label+"\n", 400) }

// 按批次组保留：最近 N 组不动，更早的整组清掉。
func TestMicrocompact_KeepsRecentGroupsAndClearsOlderOnes(t *testing.T) {
	var msgs []types.ModelMessage
	// 6 个批次组，每组 2 个并行读取。
	for g := 0; g < 6; g++ {
		msgs = append(msgs, toolCallMsg(fmt.Sprintf("a%d", g),
			types.ModelToolCall{ID: fmt.Sprintf("c%d-0", g), Name: "read"},
			types.ModelToolCall{ID: fmt.Sprintf("c%d-1", g), Name: "read"},
		))
		msgs = append(msgs,
			toolResultMsg(fmt.Sprintf("t%d-0", g), fmt.Sprintf("c%d-0", g), bigOutput(fmt.Sprintf("group%d-fileA", g))),
			toolResultMsg(fmt.Sprintf("t%d-1", g), fmt.Sprintf("c%d-1", g), bigOutput(fmt.Sprintf("group%d-fileB", g))),
		)
	}

	next, modified := Microcompact(msgs, MicrocompactOptions{
		Enabled:          true,
		ThresholdTokens:  1, // 强制触发，专注验证分组逻辑
		KeepRecentGroups: 2,
		MinTokenSavings:  1,
	})
	if !modified {
		t.Fatalf("expected microcompact to apply")
	}

	// 前 4 组（index 0..3）清空，后 2 组（4、5）保留。
	for g := 0; g < 4; g++ {
		for _, m := range next {
			if strings.Contains(m.Content.Text, fmt.Sprintf("group%d-", g)) {
				t.Fatalf("group %d should be cleared: %+v", g, m.Content.Text[:40])
			}
		}
	}
	for g := 4; g < 6; g++ {
		found := false
		for _, m := range next {
			if strings.Contains(m.Content.Text, fmt.Sprintf("group%d-", g)) {
				found = true
			}
		}
		if !found {
			t.Fatalf("group %d must be preserved", g)
		}
	}
	// 结构拓扑不变：ToolCallID 与 ToolCalls 一律保留（铁律 2）。
	if len(next) != len(msgs) {
		t.Fatalf("message count changed: %d -> %d", len(msgs), len(next))
	}
	for i := range next {
		if next[i].ToolCallID != msgs[i].ToolCallID {
			t.Fatalf("ToolCallID changed at %d", i)
		}
		if len(next[i].ToolCalls) != len(msgs[i].ToolCalls) {
			t.Fatalf("ToolCalls changed at %d", i)
		}
	}
}

// 同一批并行调用不能被拆开：一组里只要有一条不可清，整组都不清。
func TestMicrocompact_DoesNotSplitBatch(t *testing.T) {
	msgs := []types.ModelMessage{
		toolCallMsg("a0",
			types.ModelToolCall{ID: "c0", Name: "read"},
			types.ModelToolCall{ID: "c1", Name: "TodoWrite"}, // 白名单外
		),
		toolResultMsg("t0", "c0", bigOutput("big-read-output")),
		toolResultMsg("t1", "c1", bigOutput("todo-state")),
		toolCallMsg("a1", types.ModelToolCall{ID: "c2", Name: "read"}),
		toolResultMsg("t2", "c2", bigOutput("recent")),
	}
	next, modified := Microcompact(msgs, MicrocompactOptions{
		Enabled:          true,
		ThresholdTokens:  1,
		KeepRecentGroups: 1,
		MinTokenSavings:  1,
	})
	if modified {
		t.Fatalf("batch containing a non-whitelisted tool must not be cleared: %+v", next)
	}
}

// 白名单外工具不清（TodoWrite / ToolSearch 是模型维持状态与工具面的依据）。
func TestMicrocompact_SkipsNonWhitelistedTools(t *testing.T) {
	msgs := []types.ModelMessage{
		toolCallMsg("a0", types.ModelToolCall{ID: "c0", Name: "ToolSearch"}),
		toolResultMsg("t0", "c0", bigOutput("tool-catalog")),
		toolCallMsg("a1", types.ModelToolCall{ID: "c1", Name: "read"}),
		toolResultMsg("t1", "c1", bigOutput("recent")),
	}
	for _, name := range []string{"TodoWrite", "ToolSearch", "write", "edit", "kb_search"} {
		msgs[0].ToolCalls[0].Name = name
		next, modified := Microcompact(msgs, MicrocompactOptions{
			Enabled: true, ThresholdTokens: 1, KeepRecentGroups: 1, MinTokenSavings: 1,
		})
		if modified {
			t.Fatalf("%s must not be cleared: %+v", name, next)
		}
	}
}

// 失败结果默认保留：错误文本是「别再这样做」的唯一证据。
func TestMicrocompact_KeepsErrorResultsByDefault(t *testing.T) {
	msgs := []types.ModelMessage{
		toolCallMsg("a0", types.ModelToolCall{ID: "c0", Name: "bash"}),
		toolResultMsg("t0", "c0", "Error: command not found: rg\n"+bigOutput("noise")),
		toolCallMsg("a1", types.ModelToolCall{ID: "c1", Name: "read"}),
		toolResultMsg("t1", "c1", bigOutput("recent")),
	}
	next, modified := Microcompact(msgs, MicrocompactOptions{
		Enabled: true, ThresholdTokens: 1, KeepRecentGroups: 1, MinTokenSavings: 1,
	})
	if modified {
		t.Fatalf("error result must be preserved by default: %+v", next)
	}

	// 显式开启后才清。
	if _, modified := Microcompact(msgs, MicrocompactOptions{
		Enabled: true, ThresholdTokens: 1, KeepRecentGroups: 1, MinTokenSavings: 1,
		ClearErrorResults: true,
	}); !modified {
		t.Fatalf("error result should be cleared when ClearErrorResults is set")
	}
}

// 带媒体块的结果一律跳过：占位文本会抹掉图片/文件内容。
func TestMicrocompact_SkipsMediaResults(t *testing.T) {
	msgs := []types.ModelMessage{
		toolCallMsg("a0", types.ModelToolCall{ID: "c0", Name: "read"}),
		{
			ID: "t0", Role: types.RoleTool, ToolCallID: "c0",
			Content: types.ModelMessageContent{
				IsText: false,
				Blocks: []types.ContentBlock{{Type: types.BlockImage, URI: "shot.png"}},
			},
		},
		toolCallMsg("a1", types.ModelToolCall{ID: "c1", Name: "read"}),
		toolResultMsg("t1", "c1", bigOutput("recent")),
	}
	if _, modified := Microcompact(msgs, MicrocompactOptions{
		Enabled: true, ThresholdTokens: 1, KeepRecentGroups: 1, MinTokenSavings: 1,
	}); modified {
		t.Fatalf("media result must never be cleared")
	}
}

// 收益不足就整体回滚：不为几十个 token 改一排消息。
func TestMicrocompact_RollsBackBelowMinSavings(t *testing.T) {
	msgs := []types.ModelMessage{
		toolCallMsg("a0", types.ModelToolCall{ID: "c0", Name: "read"}),
		toolResultMsg("t0", "c0", "short output"),
		toolCallMsg("a1", types.ModelToolCall{ID: "c1", Name: "read"}),
		toolResultMsg("t1", "c1", "recent output"),
	}
	next, modified := Microcompact(msgs, MicrocompactOptions{
		Enabled: true, ThresholdTokens: 1, KeepRecentGroups: 1,
		MinTokenSavings: 100000, // 不可能达标
	})
	if modified {
		t.Fatalf("must roll back when savings are below the minimum: %+v", next)
	}
}

// 未达到阈值不触发。
func TestMicrocompact_NotTriggeredBelowThreshold(t *testing.T) {
	var msgs []types.ModelMessage
	for g := 0; g < 3; g++ {
		msgs = append(msgs, toolCallMsg(fmt.Sprintf("a%d", g),
			types.ModelToolCall{ID: fmt.Sprintf("c%d", g), Name: "read"}))
		msgs = append(msgs, toolResultMsg(fmt.Sprintf("t%d", g), fmt.Sprintf("c%d", g), bigOutput("x")))
	}
	if _, modified := Microcompact(msgs, MicrocompactOptions{
		Enabled: true, ThresholdTokens: 10_000_000, KeepRecentGroups: 1, MinTokenSavings: 1,
	}); modified {
		t.Fatalf("must not trigger below threshold")
	}
}

// 默认阈值应比全量压缩阈值更早触发（原版 min(0.9x, x-2000)）。
func TestDefaultMicrocompactThreshold(t *testing.T) {
	cases := []struct{ auto, want int }{
		{100_000, 90_000},              // 0.9 占比更小
		{20_000, 18_000},               // 0.9 = 18000，x-2000 = 18000，取等
		{10_000, 8_000},                // x-2000 更小
		{1_000, 0},                     // x-2000 < 0 -> 0（不触发）
		{0, 0},
	}
	for _, tc := range cases {
		if got := DefaultMicrocompactThreshold(tc.auto); got != tc.want {
			t.Errorf("DefaultMicrocompactThreshold(%d) = %d, want %d", tc.auto, got, tc.want)
		}
	}
}

// 已清过的组重复运行时不应再"赚到"收益（避免无限重复事件）。
func TestMicrocompact_IdempotentOnClearedHistory(t *testing.T) {
	var msgs []types.ModelMessage
	for g := 0; g < 4; g++ {
		msgs = append(msgs, toolCallMsg(fmt.Sprintf("a%d", g),
			types.ModelToolCall{ID: fmt.Sprintf("c%d", g), Name: "read"}))
		msgs = append(msgs, toolResultMsg(fmt.Sprintf("t%d", g), fmt.Sprintf("c%d", g), bigOutput("x")))
	}
	opts := MicrocompactOptions{Enabled: true, ThresholdTokens: 1, KeepRecentGroups: 1, MinTokenSavings: 1}
	first, modified := Microcompact(msgs, opts)
	if !modified {
		t.Fatalf("first pass should clear")
	}
	if _, modified := Microcompact(first, opts); modified {
		t.Fatalf("second pass must be a no-op (nothing left to clear)")
	}
}
