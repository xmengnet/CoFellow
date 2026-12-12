package context

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"liyp.cc/cofellow/internal/core/types"
)

// 「相同调用拿到相同结果」的提醒（对齐原版 ZCode
// docs/design/v2/loop/model-anomaly-fallbacks.md §4.3）。
//
// 与 LoopGuard（§4.1）的分工：
//   - LoopGuard 看「连续 streak」——参数相同、结果可能一直在变（轮询）；
//   - 这里看「结果」——同一个调用拿到了和之前完全一样的结果，再调一次
//     不会带来任何新信息。这类重复常常不是连续的（中间夹着读文件、改代码），
//     等连续 3 次才提醒往往已经浪费了好几轮，所以第一次重复就提醒。
//
// 只提醒、不中断：模型可能确实在等外部状态变化，硬停会毁掉正常任务。
const (
	// RepeatedToolResultWindowBatches 观察窗口：最近多少个已结算工具批次。
	RepeatedToolResultWindowBatches = 10
	// RepeatedToolResultWarningThreshold 同 key 在窗口内出现多少个批次即提醒。
	//
	// 默认 2：第一次重复就提醒（原版评测结论）。
	RepeatedToolResultWarningThreshold = 2
	// RepeatedToolResultMaxWarningsPerTurn 每轮最多注入多少条提醒。
	// 超出后仍返回 warning（供发事件/观测），但不再写进模型上下文。
	RepeatedToolResultMaxWarningsPerTurn = 3
)

// repeatedToolResultExemptTools 是「重复调用 + 相同结果本来就是正常用法」的工具。
//
// 轮询后台任务、看待办、查定时任务列表，返回一样的结果是常态；
// 把它们算进来只会往上下文里塞噪音。§4.1 的连续 streak 规则不受影响。
var repeatedToolResultExemptTools = map[string]bool{
	"TaskOutput":        true,
	"TaskStop":          true,
	"TodoRead":          true,
	"TodoWrite":         true,
	"CronList":          true,
	"OffPeakList":       true,
	"GetWorkflowRun":    true,
	"ListWorkflowRuns":  true,
	"WaitForMcpServers": true,
}

// SettledToolCall 是一个已结算工具调用的检测输入。
type SettledToolCall struct {
	// ToolCallID / ToolName 用于定位与事件。
	ToolCallID string
	ToolName   string
	// Input 是模型给的原始参数；Result 是模型可见的结果内容。
	Input  json.RawMessage
	Result string
}

// RepeatedToolResultWarning 是一次命中的提醒事实。
type RepeatedToolResultWarning struct {
	ToolCallID string
	ToolName   string
	// ObservedCount 窗口内该「调用+结果」出现的批次数。
	ObservedCount int
	Threshold     int
	// WarningInjected 是否真的注入给模型（受每轮条数预算限制）。
	WarningInjected bool
}

// RepeatedResultGuard 管理跨批次的观察窗口；生命周期是一轮。
type RepeatedResultGuard struct {
	// history 每个元素是一个批次里出现过的 key 列表（已去重）。
	history [][]string
	// warned 保证同一 key 只提醒一次。
	warned map[string]bool
	// injected 本轮已注入的提醒条数。
	injected int
}

// NewRepeatedResultGuard 创建检测器。
func NewRepeatedResultGuard() *RepeatedResultGuard {
	return &RepeatedResultGuard{warned: make(map[string]bool)}
}

// Observe 记录一个已结算工具批次，返回本次命中需要提醒的项。
//
// 必须在工具结果**结算之后**调用：规则看的是「调用+结果」的联合指纹，
// 没有结果就无法判断是不是白跑。
func (g *RepeatedResultGuard) Observe(settled []SettledToolCall) []RepeatedToolResultWarning {
	if g == nil || len(settled) == 0 {
		return nil
	}
	batchKeys := make([]string, 0, len(settled))
	keyedCalls := make([]struct {
		key  string
		call SettledToolCall
	}, 0, len(settled))
	for _, call := range settled {
		if repeatedToolResultExemptTools[call.ToolName] {
			continue
		}
		key := repeatedToolResultKey(call)
		if repeatedKeyInBatch(batchKeys, key) {
			continue
		}
		batchKeys = append(batchKeys, key)
		keyedCalls = append(keyedCalls, struct {
			key  string
			call SettledToolCall
		}{key: key, call: call})
	}

	g.history = append(g.history, batchKeys)
	if len(g.history) > RepeatedToolResultWindowBatches {
		g.history = g.history[len(g.history)-RepeatedToolResultWindowBatches:]
	}

	var warnings []RepeatedToolResultWarning
	for _, item := range keyedCalls {
		if g.warned[item.key] {
			continue
		}
		observed := 0
		for _, batch := range g.history {
			if repeatedKeyInBatch(batch, item.key) {
				observed++
			}
		}
		if observed < RepeatedToolResultWarningThreshold {
			continue
		}
		g.warned[item.key] = true
		injected := g.injected < RepeatedToolResultMaxWarningsPerTurn
		if injected {
			g.injected++
		}
		warnings = append(warnings, RepeatedToolResultWarning{
			ToolCallID:      item.call.ToolCallID,
			ToolName:        item.call.ToolName,
			ObservedCount:   observed,
			Threshold:       RepeatedToolResultWarningThreshold,
			WarningInjected: injected,
		})
	}
	return warnings
}

// Reset 清空窗口与已提醒集合（用户新输入进入一轮时调用）。
func (g *RepeatedResultGuard) Reset() {
	if g == nil {
		return
	}
	g.history = nil
	g.warned = make(map[string]bool)
	g.injected = 0
}

// repeatedToolResultKey 是「工具名 + 归一化参数 + 结果指纹」的联合键。
//
// 结果只取 sha256 前 8 字节：窗口里最多 10 个批次、每批几十个调用，
// 全存结果正文会把一轮的记忆放大到不可控；指纹足以判断「完全一样」。
func repeatedToolResultKey(call SettledToolCall) string {
	digest := sha256.Sum256([]byte(call.Result))
	return call.ToolName + ":" + types.StableToolInput(call.Input) + "#" + hex.EncodeToString(digest[:8])
}

// repeatedKeyInBatch 判断 key 是否已在当前批次里（同批次重复只算一次）。
func repeatedKeyInBatch(keys []string, key string) bool {
	for _, existing := range keys {
		if existing == key {
			return true
		}
	}
	return false
}
