package agent

import (
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/session"
)

// subagentSessionLoader 从持久化子会话冷恢复子智能体实例。
//
// 为什么按「全量元数据扫描」查找：Store 目前只有按父会话筛选子会话的接口，
// 而冷恢复是低频路径（进程重启后对历史子智能体的第一次追问），一次列表扫描
// 比给两种存储实现各加一个索引方法更划算。命中后再 LoadSession 取完整 transcript。
type subagentSessionLoader struct {
	store session.Store
}

// compile-time 断言：接口契约变化时在编译期暴露。
var _ subagent.SessionLoader = (*subagentSessionLoader)(nil)

// newSubagentSessionLoader 创建冷恢复加载器；store 为 nil 时返回 nil（不恢复）。
func newSubagentSessionLoader(store session.Store) subagent.SessionLoader {
	if store == nil {
		return nil
	}
	return &subagentSessionLoader{store: store}
}

// LoadSubagentInstance 按 agentID 查找子会话并返回冷恢复所需的事实。
func (l *subagentSessionLoader) LoadSubagentInstance(agentID string) (subagent.ColdSubagent, bool, error) {
	if l == nil || l.store == nil || strings.TrimSpace(agentID) == "" {
		return subagent.ColdSubagent{}, false, nil
	}

	metas, err := l.store.ListSessionsIncludingSideChats()
	if err != nil {
		return subagent.ColdSubagent{}, false, fmt.Errorf("list sessions: %w", err)
	}
	for _, meta := range metas {
		if meta.SubagentID != agentID {
			continue
		}
		sess, err := l.store.LoadSession(meta.ID)
		if err != nil {
			return subagent.ColdSubagent{}, false, fmt.Errorf("load subagent session %q: %w", meta.ID, err)
		}
		return subagent.ColdSubagent{
			SessionID:       sess.ID,
			AgentID:         sess.SubagentID,
			SubagentType:    subagent.SubagentType(sess.SubagentType),
			Description:     sess.Title,
			ParentSessionID: sess.ParentSessionID,
			ParentCallID:    sess.ParentToolCallID,
			Status:          subagent.SubagentStatus(sess.SubagentStatus),
			WorkspacePath:   sess.WorkspacePath,
			ProjectRoot:     sess.ProjectRoot,
			History:         sess.Messages,
		}, true, nil
	}
	return subagent.ColdSubagent{}, false, nil
}
