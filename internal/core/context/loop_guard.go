package context

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// LoopGuard 识别「模型连续用相同参数调用同一个工具」这一死循环信号。
//
// 语义对齐原版 ZCode（model-anomaly-fallbacks.md §四）：重复调用只作为
// 模型可见提醒，不硬停轮次。原版同款实现见
// apps/zcode-cli/packages/core/src/runtime/helpers/model-anomaly.ts:
// 阈值处提醒一次，同一 streak 内不重复提醒。
//
// 为什么不再熔断：探索型任务里「重读同一个文件」是正常行为；
// 熔断会把「模型正在自纠偏」误判成死循环，直接把整轮对话废掉。
type LoopGuard struct {
	maxRepeats   int
	historyCalls []string
	// warnedThisStreak 保证同一 streak 只在首次达到阈值时提醒一次，
	// 否则后续每一步都会往上下文塞同一条警告。
	warnedThisStreak bool
}

// NewLoopGuard 创建重复调用检测器。
func NewLoopGuard(maxRepeats int) *LoopGuard {
	if maxRepeats <= 0 {
		maxRepeats = 3
	}
	return &LoopGuard{
		maxRepeats: maxRepeats,
	}
}

// RecordAndCheck 记录本步工具调用，返回一条需要注入给模型的提醒文本。
// 空字符串表示无需提醒（未达阈值或本 streak 已提醒过）。
//
// 返回值只是文案，调用方不得据此中断轮次——这是与旧「熔断」实现的唯一区别。
func (g *LoopGuard) RecordAndCheck(toolCalls []types.ModelToolCall) string {
	reason := ""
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

		// 被别的调用打断 = 新 streak，提醒闩锁复位。
		if count == 1 {
			g.warnedThisStreak = false
		}

		if count >= g.maxRepeats && !g.warnedThisStreak {
			g.warnedThisStreak = true
			reason = fmt.Sprintf(
				"You have called %s with the same input %d times in a row. "+
					"Use the existing result to take a different next step, explain the blocker, or ask the user for guidance. "+
					"Do not repeat the exact same call again unless the user explicitly asked you to retry it unchanged.",
				tc.Name, count,
			)
		}
	}
	return reason
}

// Reset 清空调用历史（模型不再请求工具时调用：任务已推进，streak 自然结束）。
func (g *LoopGuard) Reset() {
	g.historyCalls = nil
	g.warnedThisStreak = false
}

func toolCallKey(tc types.ModelToolCall) string {
	rawInput := strings.TrimSpace(string(tc.Input))
	h := sha256.Sum256([]byte(rawInput))
	return fmt.Sprintf("%s:%s", tc.Name, hex.EncodeToString(h[:8]))
}
