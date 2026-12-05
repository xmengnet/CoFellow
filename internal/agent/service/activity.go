package service

// activity.go：会话级别的实时活动信号（列表页画「运行中 / 待确认」用）。
//
// 为什么不做成 SessionMeta 字段：运行态与「等用户交互」都是进程内事实，
// 落盘会在异常退出后留下永远亮着的假运行/假待确认。SessionMeta 是磁盘
// 元数据，列表接口把两者拼在一起返回，客户端拿到的仍是纯 JSON。

import "liyp.cc/cofellow/internal/core/plan"

// SessionActivity 是单个会话的实时活动。
type SessionActivity struct {
	// Running 表示该会话有一个轮次正在执行（seat 的权威状态，不是事件印象）。
	Running bool
	// AwaitingInteraction 表示有审批/提问/方案正在等用户响应。
	//
	// 必须与 Running 分开：方案审批发生在轮末（seat 已空闲），只靠 Running
	// 表达不了「这条任务卡住了、在等人」；反过来等审批时 seat 仍是 running，
	// 只看 Running 又分不出「在跑」和「在等人」。
	AwaitingInteraction bool
}

// Activities 批量报告会话的实时活动，只返回有信号的会话。
//
// 列表接口会被手机端按秒轮询，所以审批请求表只扫描一次再分发，
// 而不是每个会话各扫一遍（O(N*M) → O(N+M)）。
func (s *Service) Activities(ids []string) map[string]SessionActivity {
	if len(ids) == 0 {
		return nil
	}
	awaiting := make(map[string]bool, 4)
	if s.deps.Broker != nil {
		for _, snap := range s.deps.Broker.Pending() {
			if snap.SessionID != "" {
				awaiting[snap.SessionID] = true
			}
		}
	}
	out := make(map[string]SessionActivity, 4)
	for _, id := range ids {
		if id == "" {
			continue
		}
		act := SessionActivity{Running: s.isRunning(id), AwaitingInteraction: awaiting[id]}
		// 提问/方案审批走计划控制器，不经过审批请求表。
		if !act.AwaitingInteraction && s.deps.Plans != nil {
			if ctrl := s.deps.Plans(id); ctrl != nil {
				act.AwaitingInteraction = len(ctrl.GetPendingQuestions()) > 0 ||
					ctrl.GetStatus() == plan.StatusPendingReview
			}
		}
		if act.Running || act.AwaitingInteraction {
			out[id] = act
		}
	}
	return out
}
