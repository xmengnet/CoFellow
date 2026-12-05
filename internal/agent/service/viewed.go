package service

// viewed.go：桌面「真实查看」某会话的进程内信号。
//
// 为什么需要：手机端的完成/等待提醒只知道自己是否在前台看这个会话，
// 不知道 PC 是否已经看过。PC 上刚看完结果，手机照样弹「任务完成」，
// 用户收到的是纯噪音。桌面在「人真的在电脑前且正在看该会话」时调用
// MarkSessionViewed，手机据此撤销提醒并抑制后续推送。
//
// 与 activity.go 一样，这是进程内事实，不进 SessionMeta（落盘会在异常退出后
// 留下假的「已看过」）。列表接口把 ViewedAt 拼进 JSON 返回给手机。

import (
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// viewedBroadcastInterval 是同一会话两次 session.viewed 广播的最小间隔。
//
// 桌面在「正在看」期间会持续调用 MarkSessionViewed（每次真实输入/每秒节流），
// 但没必要每次都广播：手机只需要知道「PC 最近在看」，5 秒足够新鲜，
// 又能避免把关注流刷成高频通道。
const viewedBroadcastInterval = 5 * time.Second

// MarkSessionViewed 记录桌面正在真实查看某会话，并向跨会话关注流广播。
//
// 调用方必须已经判定「人真的在电脑前且正在看这个会话」（见 ChatApp 的
// markViewedIfPresent）：本方法不做在场判断，只负责落状态与广播。
// 广播按 viewedBroadcastInterval 节流；viewedAt 每次都更新（列表接口要最新值）。
func (s *Service) MarkSessionViewed(sessionID string, at time.Time) {
	if s == nil || sessionID == "" {
		return
	}
	s.viewedMu.Lock()
	if s.viewedAt == nil {
		s.viewedAt = make(map[string]time.Time)
		s.viewedEmitted = make(map[string]time.Time)
	}
	s.viewedAt[sessionID] = at
	last := s.viewedEmitted[sessionID]
	emit := last.IsZero() || at.Sub(last) >= viewedBroadcastInterval
	if emit {
		s.viewedEmitted[sessionID] = at
	}
	s.viewedMu.Unlock()

	if !emit {
		return
	}
	s.hub.fanOutNotable(types.TurnEvent{
		SessionID: sessionID,
		At:        at,
		Kind:      types.EventSessionViewed,
	})
}

// ViewedAt 批量返回会话最近一次被桌面查看的时刻，只返回有记录的会话。
//
// 列表接口会被手机端按秒轮询，所以一次加锁批量取，而不是每个会话各锁一次。
func (s *Service) ViewedAt(ids []string) map[string]time.Time {
	if s == nil || len(ids) == 0 {
		return nil
	}
	s.viewedMu.Lock()
	defer s.viewedMu.Unlock()
	out := make(map[string]time.Time, len(ids))
	for _, id := range ids {
		if t, ok := s.viewedAt[id]; ok && !t.IsZero() {
			out[id] = t
		}
	}
	return out
}
