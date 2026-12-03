package subagent

import (
	"context"
	"strings"
	"time"
)

// 本文件实现后台子代理的停滞提醒（对齐原版 background-stall.ts）。
//
// 为什么需要：后台子代理不阻塞父轮，用户很容易「派发完就忘了」。
// 它可能死等一个永远不返回的命令、陷入循环，或者模型长时间不产出；
// 没有提醒时，父会话会一直以为任务在正常推进。
//
// 节奏：首次 15 分钟无进度提醒，之后每次翻倍（30m / 1h / 2h），上限 4 小时；
// 任何真实进度（模型步完成 / 工具开始或结束）都会把节奏重置回 15 分钟。
// 等用户审批期间不发提醒——用户还没答复，那不是子代理的错。
//
// 投递复用后台通知队列（父轮运行中在下一步前注入，空闲时唤醒一个合成轮），
// 并在出队时重新校验实例仍在运行，避免把过时提醒送给模型。

const (
	// stallInitialDelay 是首次停滞提醒前的空闲时长。
	stallInitialDelay = 15 * time.Minute
	// stallMaxDelay 是退避上限：跑了几小时的子代理仍值得每隔 4 小时提醒一次。
	stallMaxDelay = 4 * time.Hour
	// stallPollInterval 是检查进度的粒度。30 秒足够及时，也几乎不耗资源。
	stallPollInterval = 30 * time.Second
)

// watchStall 监听一个后台实例的空闲时长，按退避节奏向父会话投递停滞提醒。
func (m *Manager) watchStall(ctx context.Context, inst *SubagentInstance) {
	m.watchStallWith(ctx, inst, stallInitialDelay, stallPollInterval, stallMaxDelay)
}

// watchStallWith 是 watchStall 的可测试版本：参数化时长，便于用毫秒级用例覆盖。
func (m *Manager) watchStallWith(ctx context.Context, inst *SubagentInstance, initial, poll, maxDelay time.Duration) {
	if inst == nil || inst.ParentSessionID == "" {
		// 没有父会话就没有投递目标（CLI 直接调用 Manager 等场景）。
		return
	}
	if initial <= 0 || poll <= 0 || maxDelay < initial {
		return
	}

	interval := initial
	lastProgress := inst.lastProgress()
	next := lastProgress.Add(interval)

	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-inst.Done():
			return
		case now := <-ticker.C:
			current := inst.lastProgress()
			if current.After(lastProgress) {
				// 有真实进度：重置节奏，从最后一次进度重新计时。
				lastProgress = current
				interval = initial
				next = current.Add(interval)
			}
			if now.Before(next) {
				continue
			}
			if inst.GetStatus() != StatusRunning {
				return
			}
			if inst.isPermissionWaiting() {
				// 等用户审批不算停滞，不计入退避；下一拍再看。
				next = now.Add(poll)
				continue
			}

			idle := now.Sub(current)
			desc := inst.Description
			m.enqueueValidatedNotification(
				inst.ParentSessionID,
				formatStallNotification(inst.ID, desc, idle),
				func() bool { return inst.GetStatus() == StatusRunning },
			)

			if interval < maxDelay {
				interval *= 2
				if interval > maxDelay {
					interval = maxDelay
				}
			}
			next = now.Add(interval)
		}
	}
}

// formatStallNotification 生成模型可见的停滞提醒。
//
// 用 XML 包裹并明确给出下一步动作：模型看到提醒后应当用 TaskOutput 查看
// 子代理到底做到哪一步，再决定继续等还是 TaskStop。
func formatStallNotification(agentID, description string, idle time.Duration) string {
	description = strings.TrimSpace(description)
	if description == "" {
		description = "subagent task"
	}
	var sb strings.Builder
	sb.WriteString("<background-agent-stall>\n")
	sb.WriteString("<task-id>" + agentID + "</task-id>\n")
	sb.WriteString("<summary>" + escapeNotificationText(description) + "</summary>\n")
	sb.WriteString("<idle>" + subagentIdleLabel(idle) + "</idle>\n")
	sb.WriteString("<next-action>Use TaskOutput with agent_id " + agentID +
		" to inspect its progress, or TaskStop to stop it if it is stuck.</next-action>\n")
	sb.WriteString("</background-agent-stall>")
	return sb.String()
}
