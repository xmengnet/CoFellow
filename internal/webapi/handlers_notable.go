package webapi

// handlers_notable.go：跨会话「值得关注」事件的 SSE 通道。
//
// 为什么需要独立端点：前端现有 /api/sessions/{id}/events 只覆盖当前显示会话，
// 但「哪个会话跑完了」「哪个会话在等我审批」这类事实必须跨会话可见
// （浏览器通知、未读蓝点、角标）。内核 side 用 Service.SubscribeNotable 扇出。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// handleNotableEvents 推送所有会话的终态与交互请求事件。
//
// 不做 fromSeq 重放：跨会话事件没有统一的序号基准（seq 在会话内单调、换轮归零）。
// 客户端重连后需要的「现在有哪些未读/待办」从 /api/sessions 与 Snapshot 取，
// 这条流只负责「刚刚发生了什么」。
func (s *Server) handleNotableEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported by web server")
		return
	}
	if s.service == nil {
		writeError(w, http.StatusServiceUnavailable, "service is not initialized")
		return
	}

	sub := s.service.SubscribeNotable()
	defer sub.Close()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprintf(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, ok := <-sub.C():
			if !ok {
				return
			}
			payload, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			// 事件名带前缀，避免与 /api/sessions/{id}/events 的事件名混用后
			// 客户端注册了同名监听导致重复处理。
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Kind, payload); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
