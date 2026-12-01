package session

import (
	"sync"
	"time"

	"zcode-go/internal/core/types"
)

// checkpoint.go：轮次进行中的中途落盘。
//
// 为什么需要它（用户实测缺陷）：此前一轮的所有输出（assistant 正文、工具结果）
// 只存在 TurnLoop 的内存增量里，唯一的落盘点是轮次收尾的 FinishTurnWith。
// 进程被强杀、崩溃、或用户在任务跑到一半时退出应用，那一整轮就凭空消失了——
// 用户消息已在提交时落盘，回复却一条都没有，看起来像「没保存会话记录」。
//
// 语义边界（三条）：
//  1. 检查点只追加「已完成的稳定前缀」，绝不写出未闭合的工具调用。
//     半批工具结果落盘后，历史里会有「只发出、没结果」的 tool call，
//     下一轮请求会被模型侧直接拒绝（AGENTS.md 铁律 2）。
//  2. 它只是保险：终态仍由 FinishTurnWith 全量覆盖写（先删后插），
//     天然去重；收尾前先停检查点并等它在途写入结束，保证终态一定胜出。
//  3. 没有新消息就不写：长轮次里消息间隙可能十几秒，避免无谓的整份重写。

// DefaultCheckpointInterval 是服务层使用的中途落盘间隔。
//
// 取值权衡：太长会在崩溃时丢更多输出；太短会让长会话（1MB+）反复整份重写。
// 10 秒意味着最坏情况丢最近 10 秒的生成内容，对一次十几分钟的轮次足够。
const DefaultCheckpointInterval = 10 * time.Second

// checkpointLoop 在轮次执行期间周期性把「已产生的新消息」落盘。
//
// 返回的 stop 必须且只能由调用方在 runner 返回后调用一次，随后 wait。
// stop 返回时保证没有在途写入。
func checkpointLoop(interval time.Duration, rec *SessionRecord, runner TurnRunner, repo SessionRepo) (stop func(), wait func()) {
	if interval <= 0 || rec == nil || runner == nil || repo == nil {
		// 关闭态返回空实现：调用点不必到处判空。
		return func() {}, func() {}
	}

	var (
		wg       sync.WaitGroup
		stopOnce sync.Once
		done     = make(chan struct{})
		lastLen  = 0
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				added := runner.TurnAddedMessages()
				if len(added) <= lastLen {
					continue
				}
				lastLen = len(added)
				// 快照必须基于「轮次开始时的 transcript + 本轮新增」：
				// rec.Messages 在本轮收尾前不会被改写（执行协程只有在
				// FinishTurnWith 里才追加），这里读到的是稳定视图。
				messages := make([]types.ModelMessage, 0, len(rec.Messages)+len(added))
				messages = append(messages, rec.Messages...)
				messages = append(messages, added...)
				if cut := StablePrefix(messages); cut < len(messages) {
					messages = messages[:cut]
				}
				// 稳定前缀没有长出「轮次开始时的 transcript」时没有新内容可落：
				// 只发了一条带工具调用的 assistant 就属于这种状态，写一遍等于空转。
				if len(messages) <= len(rec.Messages) {
					continue
				}
				_ = repo.SaveSession(&SessionRecord{ID: rec.ID, Messages: messages})
			}
		}
	}()
	stop = func() { stopOnce.Do(func() { close(done) }) }
	wait = wg.Wait
	return stop, wait
}

// StablePrefix 返回可安全落盘的前缀长度（不含未闭合的工具调用）。
//
// 与 internal/session.StableForkBoundary 同一条规则，但不跨包依赖：
// seat 属于内核编排层，只认识 types 里的协议结构；复制这十几行
// 比让 seat 依赖具体存储包更便宜。返回 0 表示整段都不稳定（调用方跳过本次检查点）。
func StablePrefix(messages []types.ModelMessage) int {
	pending := make(map[string]struct{})
	last := 0
	for i, m := range messages {
		switch m.Role {
		case types.RoleAssistant:
			for _, call := range m.ToolCalls {
				// Provider 端已经执行完的调用永远不会补 tool 消息，
				// 把它们算作「未闭合」会让前缀永远停在这一条之前。
				if call.ProviderExecuted != nil && *call.ProviderExecuted {
					continue
				}
				pending[call.ID] = struct{}{}
			}
		case types.RoleTool:
			delete(pending, m.ToolCallID)
		}
		if len(pending) == 0 {
			last = i + 1
		}
	}
	return last
}
