package webapi

// handlers_queue.go：远端的排队消息管理（手机「已排队」面板）。
//
// 队列权威在 SessionSeat，本文件只把 ClientRef 转成 HTTP 操作：
//   - GET  /api/sessions/{id}/queue          列出排队项与暂停态；
//   - POST /api/sessions/{id}/queue/remove   删除一条；
//   - POST /api/sessions/{id}/queue/send     立即发送一条（会打断当前轮）；
//   - POST /api/sessions/{id}/queue/resume   恢复被 Stop 暂停的队列。
//
// 队列项正文只回 displayText，不回 Content（可能含图片 base64 与大段附件）。

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

type queueItemPayload struct {
	Ref         string `json:"ref"`
	DisplayText string `json:"displayText"`
	// Origin 是**通道**（desktop/web/mobile/…）。键名沿用 `origin` 是为不破坏
	// 已有客户端契约（mobile/src/api/types.ts 的 QueuedItem.origin），
	// 语义上它对应内核的 Channel。
	Origin string `json:"origin,omitempty"`
	// MessageOrigin 是结构化来源（伙伴派活 / 委派回报）；缺席表示用户亲手输入。
	// 与 Origin 是两个维度：同一通道既可能是用户敲的，也可能是伙伴注入的。
	MessageOrigin *types.MessageOrigin `json:"messageOrigin,omitempty"`
	SubmittedAt   string               `json:"submittedAt,omitempty"`
	Held          bool                 `json:"held"`
	Attachments   []string             `json:"attachments,omitempty"`
}

type queuePayload struct {
	Items  []queueItemPayload `json:"items"`
	Paused bool               `json:"paused"`
}

func (s *Server) queueItemsPayload(id string) queuePayload {
	items := []queueItemPayload{}
	for _, q := range s.service.Queued(id) {
		item := queueItemPayload{
			Ref:           q.ClientRef,
			DisplayText:   q.DisplayText,
			Origin:        q.Channel,
			MessageOrigin: q.Origin,
			Held:          q.Held,
			Attachments:   queueAttachmentNames(q.Content),
		}
		if !q.SubmittedAt.IsZero() {
			item.SubmittedAt = q.SubmittedAt.Format(time.RFC3339Nano)
		}
		items = append(items, item)
	}
	return queuePayload{Items: items}
}

// queueAttachmentNames 从内容块里提取附件展示名，不回传图片 dataUrl。
func queueAttachmentNames(content types.ModelMessageContent) []string {
	if content.IsText || len(content.Blocks) == 0 {
		return nil
	}
	names := make([]string, 0, 4)
	for _, block := range content.Blocks {
		if block.Type != types.BlockImage && block.Type != types.BlockFile {
			continue
		}
		name := strings.TrimSpace(block.Name)
		if name == "" && block.URI != "" {
			name = filepath.Base(block.URI)
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	payload := s.queueItemsPayload(id)
	payload.Paused = s.service.QueuePaused(id)
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleQueueRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, ref, ok := s.queueRequest(w, r)
	if !ok {
		return
	}
	if !s.queueHasRef(id, ref) {
		writeError(w, http.StatusNotFound, "queued item not found")
		return
	}
	if !s.service.CancelQueued(ref) {
		writeError(w, http.StatusConflict, "queued item is being edited or already started")
		return
	}
	s.writeQueue(w, id)
}

func (s *Server) handleQueueSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, ref, ok := s.queueRequest(w, r)
	if !ok {
		return
	}
	if !s.queueHasRef(id, ref) {
		writeError(w, http.StatusNotFound, "queued item not found")
		return
	}
	if !s.service.SendQueuedNow(ref) {
		writeError(w, http.StatusConflict, "queued item cannot be sent now")
		return
	}
	s.writeQueue(w, id)
}

func (s *Server) handleQueueResume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	if !s.service.ResumeQueue(id) {
		writeError(w, http.StatusConflict, "session queue cannot be resumed")
		return
	}
	s.writeQueue(w, id)
}

// queueRequest 解析 session id 与 body 里的 ref。
func (s *Server) queueRequest(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return "", "", false
	}
	var req struct {
		Ref string `json:"ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Ref) == "" {
		writeError(w, http.StatusBadRequest, "ref is required")
		return "", "", false
	}
	return id, strings.TrimSpace(req.Ref), true
}

func (s *Server) queueHasRef(sessionID, ref string) bool {
	for _, q := range s.service.Queued(sessionID) {
		if q.ClientRef == ref {
			return true
		}
	}
	return false
}

func (s *Server) writeQueue(w http.ResponseWriter, id string) {
	payload := s.queueItemsPayload(id)
	payload.Paused = s.service.QueuePaused(id)
	writeJSON(w, http.StatusOK, payload)
}
