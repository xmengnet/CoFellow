package service

import (
	"sort"
	"strings"
)

// subagents.go：子智能体列表（供 UI 展示「有哪些子智能体、点哪个进去看」）。
//
// 数据来源是存储层（子会话元数据），不是进程内的实例表：
//   - 实例表只保留最近 maxRetainedInstances 个，且进程退出即丢；
//   - 子会话随父会话一起持久化，历史轮次里的子智能体也能点开。
//
// 运行态（running/awaiting）仍要叠加实例信号，否则刚派发、尚未写入
// 任何消息的子智能体会显示成「已结束」。

// SubagentSummary 是列表里的一条子智能体。
//
// 字段命名对齐原版 ZCode 的 listSessionSubagents：UI 只需要
// childSessionId（点开详情的会话 ID）+ 展示用的类型/标题/状态。
type SubagentSummary struct {
	// AgentID 是内核实例 ID（agent_xxx）；工具卡与 TaskOutput 用它。
	// 历史记录里可能缺失（旧数据），此时 UI 只能靠 ChildSessionID 打开。
	AgentID string `json:"agentId,omitempty"`
	// ChildSessionID 是只读子会话 ID：详情页直接 /chat/{id}?readOnly=1。
	ChildSessionID string `json:"childSessionId"`
	SubagentType   string `json:"subagentType,omitempty"`
	Title          string `json:"title,omitempty"`
	// Status 取值 completed / failed / killed / running / pending。
	Status string `json:"status"`
	// Summary 是给列表第二行用的短描述（最终报告的首行）。
	Summary string `json:"summary,omitempty"`
	// StartedAt / EndedAt 是 ISO 时间字符串，列表按 StartedAt 正序。
	StartedAt string `json:"startedAt,omitempty"`
	EndedAt   string `json:"endedAt,omitempty"`
	// ParentToolCallID 让工具卡能反查回自己的子会话。
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	// Running 是实时信号：为真时 UI 显示「运行中」，详情页走 SSE 增量。
	Running bool `json:"running"`
}

// ListSubagents 返回某个父会话派生的全部子智能体（按启动时间正序）。
//
// 实现分两步：
//  1. 从存储层取子会话元数据（持久、跨重启）；
//  2. 叠加实例表的实时状态（让刚派发、还没写消息的子智能体也出现）。
//
// 两步合并按 AgentID 去重：实例表是权威运行态，存储层是权威历史。
func (s *Service) ListSubagents(parentSessionID string) ([]SubagentSummary, error) {
	parentSessionID = strings.TrimSpace(parentSessionID)
	if parentSessionID == "" {
		return nil, nil
	}

	live := s.liveSubagentStatus()
	out := make([]SubagentSummary, 0, len(live)+4)
	seen := make(map[string]struct{}, len(live))

	if s.deps.Store != nil {
		metas, err := s.deps.Store.ListSubagentSessions(parentSessionID)
		if err != nil {
			return nil, err
		}
		for _, m := range metas {
			// 终态由记录器随子会话落盘；旧数据没有该字段时按 completed 处理
			// （引入字段前的行为）。运行中的以实例表为准，见下方覆盖。
			status := m.SubagentStatus
			if status == "" {
				status = "completed"
			}
			item := SubagentSummary{
				AgentID:          m.SubagentID,
				ChildSessionID:   m.ID,
				SubagentType:     m.SubagentType,
				Title:            m.Title,
				Status:           status,
				ParentToolCallID: m.ParentToolCallID,
				StartedAt:        m.CreatedAt.UTC().Format(timeLayout),
				EndedAt:          m.UpdatedAt.UTC().Format(timeLayout),
			}
			if liveStatus, ok := live[m.SubagentID]; ok {
				// 进程内实例的终态比存储层更准确（failed / 仍 running 只有它知道）。
				item.Status = liveStatus
				item.Running = liveStatus == "running" || liveStatus == "pending"
			}
			if m.SubagentID != "" {
				seen[m.SubagentID] = struct{}{}
			}
			out = append(out, item)
		}
	}

	// 实例表里还没落盘的子智能体（Spawn 后立刻查询、或落盘失败）也要列出：
	// 否则用户刚派发就打开列表会看到空的，误以为没派发成功。
	for _, inst := range s.liveSubagentInstances(parentSessionID) {
		if _, ok := seen[inst.AgentID]; ok {
			continue
		}
		out = append(out, inst)
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].StartedAt < out[j].StartedAt
	})
	return out, nil
}

// timeLayout 是列表里时间字段的序列化格式（RFC3339，前端直接 new Date()）。
const timeLayout = "2006-01-02T15:04:05Z"

// liveSubagentStatus 返回 agentID → 状态（来自运行中的实例表）。
// 由 Runtime 注入（service 不依赖 core/subagent）。
func (s *Service) liveSubagentStatus() map[string]string {
	s.mu.Lock()
	src := s.subagentLister
	s.mu.Unlock()
	if src == nil {
		return nil
	}
	instances := src.ListSubagentInstances()
	status := make(map[string]string, len(instances))
	for _, inst := range instances {
		status[inst.AgentID] = inst.Status
	}
	return status
}

// liveSubagentInstances 返回实例表里尚未落盘、且属于该父会话的子智能体。
func (s *Service) liveSubagentInstances(parentSessionID string) []SubagentSummary {
	s.mu.Lock()
	src := s.subagentLister
	s.mu.Unlock()
	if src == nil {
		return nil
	}
	instances := src.ListSubagentInstances()
	out := make([]SubagentSummary, 0, len(instances))
	for _, inst := range instances {
		if inst.ParentSessionID != parentSessionID {
			continue
		}
		// 已落盘的由存储层提供（带 childSessionId），这里只补漏网的。
		if inst.SessionID != "" {
			continue
		}
		out = append(out, SubagentSummary{
			AgentID:          inst.AgentID,
			SubagentType:     inst.SubagentType,
			Title:            inst.Title,
			Status:           inst.Status,
			Summary:          inst.Summary,
			StartedAt:        inst.StartedAt,
			ParentToolCallID: inst.ParentToolCallID,
			Running:          inst.Status == "running" || inst.Status == "pending",
		})
	}
	return out
}

// LiveSubagentInstance 是实例表暴露给服务层的只读快照。
//
// 不用 subagent.InstanceSnapshot：那份快照没有归属字段（父会话 / 工具调用），
// 而这里正需要按父会话过滤。SessionID 为空表示尚未落盘。
type LiveSubagentInstance struct {
	AgentID          string
	SubagentType     string
	Title            string
	Status           string
	Summary          string
	StartedAt        string
	ParentSessionID  string
	ParentToolCallID string
	SessionID        string
}

// SubagentInstanceSource 提供实例表的只读视图（由 Runtime 注入）。
//
// 抽成接口而不是直接依赖 core/subagent：服务层只关心「有哪些、什么状态」，
// 不关心子智能体怎么执行；这样 CLI / 测试可以给空实现。
type SubagentInstanceSource interface {
	ListSubagentInstances() []LiveSubagentInstance
}

// SetSubagentInstanceSource 注入实例表来源（Runtime.SetTurnService 里完成）。
func (s *Service) SetSubagentInstanceSource(src SubagentInstanceSource) {
	s.mu.Lock()
	s.subagentLister = src
	s.mu.Unlock()
}
