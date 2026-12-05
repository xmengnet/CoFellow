package subagent

import (
	"log"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件负责「子智能体执行过程 → 子会话落盘」的实际写入节奏。

// subagentPersistInterval 是运行中增量落盘的间隔。
//
// 取值 3s（主会话 checkpoint 是 10s）：子智能体单轮通常几十秒到几分钟，
// 用户点开详情时更希望看到「刚刚读的哪个文件」，而不是一段落后的快照。
// 单次写入是整份覆盖，子会话 transcript 通常只有几十条消息，代价可接受。
const subagentPersistInterval = 3 * time.Second

// startSubagentPersist 启动周期性增量落盘，返回停止函数。
//
// 语义（与 internal/agent/session/checkpoint.go 一致）：
//   - 只写稳定前缀：未闭合的工具调用一律不落盘，否则下次加载会带着悬空
//     tool call 直接请求模型（AGENTS.md 铁律 2）；
//   - 没有新消息就不写：子智能体思考期间可能十几秒没有新消息；
//   - 停止函数保证返回后没有在途写入，让终态的全量写一定胜出。
//
// 未配置记录器时返回空实现，调用点不必判空。
func (m *Manager) startSubagentPersist(inst *SubagentInstance) (stop func()) {
	if m == nil || inst == nil {
		return func() {}
	}
	sessionID := m.subagentSessionID(inst.ID)
	if sessionID == "" {
		return func() {}
	}
	rec, _ := m.recorderSnapshot()
	if rec == nil {
		return func() {}
	}

	done := make(chan struct{})
	finished := make(chan struct{})
	lastLen := 0

	go func() {
		defer close(finished)
		ticker := time.NewTicker(subagentPersistInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				inst.mu.RLock()
				history := append([]types.ModelMessage(nil), inst.History...)
				inst.mu.RUnlock()
				if cut := types.StablePrefix(history); cut < len(history) {
					history = history[:cut]
				}
				if len(history) <= lastLen {
					continue
				}
				lastLen = len(history)
				if err := rec.Append(sessionID, history); err != nil {
					// 落盘失败只停用本次记录：不能让磁盘问题打断正在跑的子智能体。
					log.Printf("subagent %s: persist progress failed, stop recording: %v", inst.ID, err)
					return
				}
			}
		}
	}()

	var stopped bool
	return func() {
		if stopped {
			return
		}
		stopped = true
		close(done)
		<-finished
	}
}

// finishSubagentSession 写入终态（全量 transcript + 状态 + 报告）。
//
// 终态写不做稳定前缀裁剪：这一轮已经结束，ToolLoop 保证每个工具调用都有结果。
// 若确实存在悬空调用（例如执行到一半 ctx 被取消），保留原文比裁掉更好——
// 用户点开能看到「它跑到哪一步被打断了」，而裁掉的记录看起来像正常结束。
func (m *Manager) finishSubagentSession(agentID string, inst *SubagentInstance, status SubagentStatus,
	history []types.ModelMessage, report, errText string) {
	if m == nil {
		return
	}
	sessionID := m.subagentSessionID(agentID)
	if sessionID == "" {
		return
	}
	rec, _ := m.recorderSnapshot()
	if rec == nil {
		return
	}
	if err := rec.Finish(sessionID, status, history, report, errText); err != nil {
		log.Printf("subagent %s: persist final transcript failed: %v", agentID, err)
	}
}
