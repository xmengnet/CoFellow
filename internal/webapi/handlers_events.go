package webapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
)

// handleSessionEvents 建立 SSE 长连接，向浏览器实时推送指定会话的 TurnEvent 流
func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported by web server")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/events")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// 支持从 URL 参数 fromSeq 或 Last-Event-ID 恢复历史事件
	var fromSeq uint64
	if qSeq := r.URL.Query().Get("fromSeq"); qSeq != "" {
		if val, err := strconv.ParseUint(qSeq, 10, 64); err == nil {
			fromSeq = val
		}
	} else if lastID := r.Header.Get("Last-Event-ID"); lastID != "" {
		if val, err := strconv.ParseUint(lastID, 10, 64); err == nil {
			fromSeq = val
		}
	}
	turnID := r.URL.Query().Get("turnId")

	// 订阅内核服务层的会话事件流（内含 512 环形缓冲区，支持断线重放）。
	//
	// turnId 是可选的重放作用域：手机端带快照里的最后一轮，只补这一轮的
	// 增量。不带它时保持旧语义（更早的完整轮次也会重放），Web 端不受影响。
	var sub *service.Subscription
	if turnID != "" {
		sub = s.service.SubscribeTurn(id, turnID, fromSeq)
	} else {
		sub = s.service.Subscribe(id, fromSeq)
	}
	defer sub.Close()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// 立即 Flush 首个响应头
	flusher.Flush()

	heartbeatTicker := time.NewTicker(15 * time.Second)
	defer heartbeatTicker.Stop()

	for {
		select {
		case <-r.Context().Done():
			// 客户端主动断开
			return

		case <-heartbeatTicker.C:
			// 定时保活心跳包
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

			// 标准 SSE 消息格式：id, event, data
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Kind, payload); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
