package webapi

// handlers_context.go：/clear 与 /compact 的远端入口。
//
// 桌面由 internal/ui/session_commands.go 直接调服务层；手机没有本地会话存储，
// 必须由 webapi 代跑同一套内核动作。两者都不新建会话、不改工作区：
//   - /clear 清空消息、逐轮用量与投影，保留 ID/标题/项目归属；
//   - /compact 用摘要器压成 summary + 最近一轮，transcript 仍完整保留。
//
// /compact 的摘要是一次模型调用，可能几十秒；而手机经网关的连接只有 15s
// 响应头超时。因此 POST 只登记并启动后台任务，GET 轮询结果，避免网关把
// 长请求掐断后客户端以为失败（内核其实还在压）。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
)

// compactJob 是一次手动压缩的后台状态；会话内串行，重复 POST 会被拒绝。
type compactJob struct {
	running     bool
	err         string
	preTokens   int
	postTokens  int
	completedAt time.Time
}

// handleClearSession 原地清空会话上下文（POST /api/sessions/{id}/clear）。
func (s *Server) handleClearSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	if err := s.service.ClearSession(r.Context(), id); err != nil {
		writeContextError(w, err)
		return
	}
	s.writeSessionSnapshot(w, id)
}

// handleCompactSession 管理手动压缩任务：
//   - POST /api/sessions/{id}/compact 启动任务，立即返回 202；
//   - GET  /api/sessions/{id}/compact 查询进度/结果。
func (s *Server) handleCompactSession(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.startCompactSession(w, r)
	case http.MethodGet:
		s.getCompactSession(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) startCompactSession(w http.ResponseWriter, r *http.Request) {
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// 先查快照：会话不存在给 404，正在跑给 409，避免先建任务再报错。
	snap, err := s.service.Snapshot(id)
	if err != nil {
		writeContextError(w, err)
		return
	}
	if snap.Running {
		writeError(w, http.StatusConflict, "请先停止当前响应再压缩上下文")
		return
	}

	s.compactMu.Lock()
	if s.compacts == nil {
		s.compacts = make(map[string]*compactJob)
	}
	s.pruneCompactJobsLocked(time.Now())
	if job := s.compacts[id]; job != nil && job.running {
		s.compactMu.Unlock()
		writeError(w, http.StatusConflict, "正在压缩上下文，请稍候")
		return
	}
	s.compacts[id] = &compactJob{running: true}
	s.compactMu.Unlock()

	// instructions 是 /compact 后面的自定义摘要要求（可选）。
	// 手机端走 body：{"instructions": "..."}；GET 轮询不带。
	var body struct {
		Instructions string `json:"instructions"`
	}
	if r.Body != nil {
		// 空 body 是合法请求（无自定义指令），解析失败不当成错误。
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	instructions := strings.TrimSpace(body.Instructions)

	// 不能用请求 ctx：POST 立即返回后它会取消，压缩必须继续跑完。
	go func() {
		res, err := s.service.CompactSession(context.Background(), id, instructions)
		s.compactMu.Lock()
		defer s.compactMu.Unlock()
		job := s.compacts[id]
		if job == nil {
			return
		}
		job.running = false
		job.completedAt = time.Now()
		if err != nil {
			job.err = err.Error()
			return
		}
		job.preTokens = res.PreTokens
		job.postTokens = res.PostTokens
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{"running": true})
}

func (s *Server) getCompactSession(w http.ResponseWriter, r *http.Request) {
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	s.compactMu.Lock()
	job := s.compacts[id]
	if job == nil {
		s.compactMu.Unlock()
		writeError(w, http.StatusNotFound, "没有正在进行的上下文压缩")
		return
	}
	if job.running {
		s.compactMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"running": true})
		return
	}
	jobErr, pre, post := job.err, job.preTokens, job.postTokens
	s.compactMu.Unlock()

	if jobErr != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"running": false,
			"error":   jobErr,
		})
		return
	}
	snap, err := s.service.Snapshot(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"running":    false,
		"snapshot":   snap,
		"preTokens":  pre,
		"postTokens": post,
	})
}

// pruneCompactJobsLocked 清掉十分钟前的完成记录；调用方必须持有 compactMu。
func (s *Server) pruneCompactJobsLocked(now time.Time) {
	for id, job := range s.compacts {
		if job == nil || job.running {
			continue
		}
		if now.Sub(job.completedAt) > 10*time.Minute {
			delete(s.compacts, id)
		}
	}
}

// writeSessionSnapshot 返回最新快照，客户端可以整份替换本地投影。
func (s *Server) writeSessionSnapshot(w http.ResponseWriter, id string) {
	snap, err := s.service.Snapshot(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// writeContextError 把内核错误映射成 HTTP 状态：
// 运行中 → 409（客户端提示先停止），会话不存在 → 404，其余按 400。
func writeContextError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrSessionBusy):
		writeError(w, http.StatusConflict, err.Error())
	case strings.Contains(err.Error(), "not found"):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}
