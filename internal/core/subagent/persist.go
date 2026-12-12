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

// liveSnapshot 拼出「运行中」子会话的全量视图：已提交历史（含 system）
// + 本轮用户 prompt + 本轮已产生的消息。
//
// 为什么不直接读 inst.History：它只在 ExecuteTurn 返回后才被赋值（见
// runInstance），整个运行期都还是创建时的 [system]。照抄主会话 checkpoint
// 的形状却读这个字段，会让周期落盘的第一个 3s tick 就把 Start 写进去的
// prompt 覆盖成 [system]，之后长度不再增长，详情页整段运行期只剩一条
// system 消息（hydrate 丢弃后即为空，退化成摘要块）。
//
// turnAdded 传 childLoop.TurnAddedMessages：与主会话 checkpoint 同源，
// 返回本轮新产生的 assistant/tool/steer 消息（不含调用方传入的历史）。
func (inst *SubagentInstance) liveSnapshot(prompt string, turnAdded func() []types.ModelMessage) []types.ModelMessage {
	inst.mu.RLock()
	base := append([]types.ModelMessage(nil), inst.History...)
	inst.mu.RUnlock()

	out := make([]types.ModelMessage, 0, len(base)+1+8)
	out = append(out, base...)
	out = append(out, types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent(prompt)})
	if turnAdded != nil {
		out = append(out, turnAdded()...)
	}
	return out
}

// startSubagentPersist 启动周期性增量落盘，返回停止函数。
//
// 语义（与 internal/agent/session/checkpoint.go 一致）：
//   - 只写稳定前缀：未闭合的工具调用一律不落盘，否则下次加载会带着悬空
//     tool call 直接请求模型（AGENTS.md 铁律 2）；
//   - 没有新消息就不写：子智能体思考期间可能十几秒没有新消息；
//   - 停止函数保证返回后没有在途写入，让终态的全量写一定胜出。
//
// snapshot 由调用方提供（runInstance 里用 inst.liveSnapshot），因为真正的
// 运行中历史在 childLoop 内部，只有执行协程能拿到；这里不关心数据从哪来。
//
// 未配置记录器时返回空实现，调用点不必判空。
func (m *Manager) startSubagentPersist(inst *SubagentInstance, snapshot func() []types.ModelMessage) (stop func()) {
	if m == nil || inst == nil || snapshot == nil {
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
				history := snapshot()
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
