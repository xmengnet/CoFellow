package loop

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestStopReasonOfRecord 守住「轮次终态能区分截断/拒答」。
//
// finish_reason 只在单步响应里，不落到 StepUsage 上就丢了；这里验证
// 从最后一步推导出的结束原因符合协议层预期。
func TestStopReasonOfRecord(t *testing.T) {
	cases := []struct {
		name  string
		steps []types.StepUsage
		want  string
	}{
		{"没有步骤", nil, ""},
		{"正常结束", []types.StepUsage{{FinishReason: "stop"}}, ""},
		{"空 finish_reason", []types.StepUsage{{}}, ""},
		{"长度截断", []types.StepUsage{{FinishReason: "length"}}, "max_tokens"},
		{"max_tokens", []types.StepUsage{{FinishReason: "max_tokens"}}, "max_tokens"},
		{"max_output_tokens", []types.StepUsage{{FinishReason: "MAX_OUTPUT_TOKENS"}}, "max_tokens"},
		{"拒答", []types.StepUsage{{FinishReason: "refusal"}}, "refusal"},
		{"未知词按正常", []types.StepUsage{{FinishReason: "end_turn"}}, ""},
		{
			// 只看最后一步：前面被截断、最后正常说完，就是正常结束。
			name:  "多步取最后一步",
			steps: []types.StepUsage{{FinishReason: "length"}, {FinishReason: "stop"}},
			want:  "",
		},
	}
	for _, c := range cases {
		got := stopReasonOfRecord(types.TurnUsageRecord{Steps: c.steps})
		if got != c.want {
			t.Errorf("%s: got %q，期望 %q", c.name, got, c.want)
		}
	}
}
