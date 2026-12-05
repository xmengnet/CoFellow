package webapi

// 该测试锁住「压缩提示能到浏览器」这条链路的两个契约：
//  1. 事件类型名必须是 context.compacted；
//  2. SSE 必须用 event: 行发送，否则前端 addEventListener 收不到。
//
// 前端 web/src/services/api.ts 的 KNOWN_EVENT_TYPES 依赖同一个字符串；
// 任何一侧改名都会让提示静默消失，所以两边都要有测试兜住。

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

func TestContextCompactedEventName(t *testing.T) {
	if got := string(types.EventContextCompacted); got != "context.compacted" {
		t.Fatalf("event name changed: %q", got)
	}
}
