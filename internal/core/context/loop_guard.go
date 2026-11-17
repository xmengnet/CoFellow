package context

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"zcode-go/internal/core/types"
)

// LoopGuard 监测并熔断死循环调用 (例如连续多次执行相同参数的相同工具未取得任何进展)
type LoopGuard struct {
	maxRepeats   int
	historyCalls []string
}

// NewLoopGuard 创建死循环熔断保护器
func NewLoopGuard(maxRepeats int) *LoopGuard {
	if maxRepeats <= 0 {
		maxRepeats = 3
	}
	return &LoopGuard{
		maxRepeats: maxRepeats,
	}
}

// RecordAndCheck 记录本轮工具调用并检查是否触发死循环熔断
// 返回 (是否熔断, 熔断告警原因)
func (g *LoopGuard) RecordAndCheck(toolCalls []types.ModelToolCall) (bool, string) {
	for _, tc := range toolCalls {
		key := toolCallKey(tc)
		g.historyCalls = append(g.historyCalls, key)

		// 检查尾部连续相同调用的次数
		count := 0
		for i := len(g.historyCalls) - 1; i >= 0; i-- {
			if g.historyCalls[i] == key {
				count++
			} else {
				break
			}
		}

		if count >= g.maxRepeats {
			return true, fmt.Sprintf("Loop guard circuit breaker triggered: tool %q called %d times consecutively with identical arguments without state progression. Halted to prevent infinite loop.", tc.Name, count)
		}
	}
	return false, ""
}

// Reset 重置循环计数器
func (g *LoopGuard) Reset() {
	g.historyCalls = nil
}

func toolCallKey(tc types.ModelToolCall) string {
	rawInput := strings.TrimSpace(string(tc.Input))
	h := sha256.Sum256([]byte(rawInput))
	return fmt.Sprintf("%s:%s", tc.Name, hex.EncodeToString(h[:8]))
}
