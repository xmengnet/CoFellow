package model

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件回归「OpenAI 兼容端点的 tool_calls index 不连续」。
//
// 旧实现用 `for idx := 0; idx < len(toolMap); idx++` 拼装，隐含
// 「index 从 0 开始且连续」的假设。部分兼容端点（自建中转、某些国产模型）
// 会从 1 开始编号或跳号，那样遍历上界小于最大 index，调用被静默丢弃，
// 进而破坏 ToolCall/ToolResult 的数量闭合（铁律 2）。

// TestOpenAIToolCallsWithNonContiguousIndex 覆盖「index 从 1 开始」与「跳号」两种形态。
func TestOpenAIToolCallsWithNonContiguousIndex(t *testing.T) {
	cases := []struct {
		name    string
		indexes []int
	}{
		{"index starts at 1", []int{1, 2}},
		{"index skips 1", []int{0, 2}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for i, idx := range tc.indexes {
					name := fmt.Sprintf("tool_%d", i)
					args := fmt.Sprintf(`{"n":%d}`, i)
					// 首片带 id/name，其余片只带 arguments，模拟真实分片。
					fmt.Fprintf(w, "data: %s\n\n", fmt.Sprintf(
						`{"choices":[{"delta":{"tool_calls":[{"index":%d,"id":"call_%d","type":"function","function":{"name":%q,"arguments":%q}}]}}]}`,
						idx, i, name, args))
				}
				fmt.Fprintf(w, "data: [DONE]\n\n")
			}))
			defer server.Close()

			client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
			resp, err := client.Chat(context.Background(), []types.ModelMessage{
				{Role: types.RoleUser, Content: types.NewTextContent("run tools")},
			}, nil)
			if err != nil {
				t.Fatalf("chat failed: %v", err)
			}
			if len(resp.ToolCalls) != len(tc.indexes) {
				t.Fatalf("got %d tool calls, want %d (non-contiguous index must not drop calls)",
					len(resp.ToolCalls), len(tc.indexes))
			}
			// 顺序必须按 index 升序，与流里出现顺序一致。
			for i := range tc.indexes {
				want := fmt.Sprintf("tool_%d", i)
				if resp.ToolCalls[i].Name != want {
					t.Errorf("tool call #%d = %q, want %q", i, resp.ToolCalls[i].Name, want)
				}
				if len(resp.ToolCalls[i].Input) == 0 {
					t.Errorf("tool call #%d has empty input", i)
				}
			}
		})
	}
}
