package adapter

import (
	"liyp.cc/cofellow/internal/acp"
)

// sendCommands 把可用斜杠命令推给客户端。
//
// 时机：会话就绪后（session/new 与 session/load 之后各一次）。
// 规范允许随时重发，客户端按最后一次全量替换。
func (a *Agent) sendCommands(st *sessionState) {
	if a.cfg.Commands == nil {
		return
	}
	cmds := a.cfg.Commands()
	if len(cmds) == 0 {
		return
	}
	a.sendUpdate(st, acp.NewAvailableCommandsUpdate(cmds))
}
