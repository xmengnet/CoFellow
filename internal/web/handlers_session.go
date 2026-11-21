package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"zcode-go/internal/agent/service"
	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
)

// writeJSON 统一输出 JSON 格式响应
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

// writeError 统一输出标准错误
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// handleSessions 处理会话列表与创建
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListSessions()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if list == nil {
			list = []session.SessionMeta{}
		}

		// 支持按项目过滤: ?projectId=proj_xxx
		projID := r.URL.Query().Get("projectId")
		if projID != "" {
			filtered := make([]session.SessionMeta, 0)
			for _, m := range list {
				if m.ProjectID == projID {
					filtered = append(filtered, m)
				}
			}
			list = filtered
		}

		// 支持按归档状态过滤: ?archived=true|false
		archivedParam := r.URL.Query().Get("archived")
		if archivedParam != "" {
			wantArchived := archivedParam == "true"
			filtered := make([]session.SessionMeta, 0)
			for _, m := range list {
				if m.Archived == wantArchived {
					filtered = append(filtered, m)
				}
			}
			list = filtered
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"sessions": list,
			"count":    len(list),
		})

	case http.MethodPost:
		var req struct {
			Title         string `json:"title"`
			WorkspacePath string `json:"workspacePath"`
			ProjectID     string `json:"projectId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		ws := req.WorkspacePath
		if ws == "" {
			ws = s.cfg.WorkspacePath
		}

		// 若指定了 projectId，尝试继承项目的物理工作区根目录
		if req.ProjectID != "" {
			if proj, err := s.projects.GetProject(req.ProjectID); err == nil && proj != nil {
				if req.WorkspacePath == "" && proj.Path != "" {
					ws = proj.Path
				}
			}
		}

		title := req.Title
		if title == "" {
			title = "New Web Session"
		}

		sess, err := s.service.CreateSession(r.Context(), service.CreateSessionRequest{
			WorkspacePath: ws,
			Title:         title,
			Origin:        "web",
			ProjectID:     req.ProjectID,
			DisplayText:   title,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		// 若该项目定义了专属执行偏好，自动继承写入新会话
		if req.ProjectID != "" {
			if proj, err := s.projects.GetProject(req.ProjectID); err == nil && proj != nil && proj.Execution != nil {
				exec := proj.Execution
				loaded, lErr := s.store.LoadSession(sess.ID)
				if lErr == nil && loaded != nil {
					loaded.ProviderID = exec.ProviderID
					loaded.ModelID = exec.ModelID
					loaded.ReasoningLevel = exec.ReasoningLevel
					loaded.PermissionMode = exec.PermissionMode
					loaded.PlanEnabled = exec.PlanEnabled
					_ = s.store.SaveSession(loaded)
					sess = loaded
				}
			}
		}

		writeJSON(w, http.StatusCreated, sess)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleSessionByID 处理单会话的获取、更新与删除
func (s *Server) handleSessionByID(w http.ResponseWriter, r *http.Request) {
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	switch r.Method {
	case http.MethodGet:
		snap, err := s.service.Snapshot(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeJSON(w, http.StatusOK, snap)

	case http.MethodDelete:
		s.service.DropSession(id)
		s.runtime.ReleaseSessionRunner(id)
		if err := s.store.DeleteSession(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case http.MethodPatch:
		var req struct {
			Title          *string `json:"title"`
			Pinned         *bool   `json:"pinned"`
			Archived       *bool   `json:"archived"`
			ProviderID     *string `json:"providerId"`
			ModelID        *string `json:"modelId"`
			ReasoningLevel *string `json:"reasoningLevel"`
			PermissionMode *string `json:"permissionMode"`
			PlanEnabled    *bool   `json:"planEnabled"`
			// ProjectID 是「移动到项目」的唯一入口（side bar 分组规范 §4.2）：
			// 传空串表示移入「任务」组（未归类），不伪造项目实体。
			ProjectID *string `json:"projectId"`
			GroupID   *string `json:"groupId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		// 移动前先校验目标项目存在：拼错 id 不该静默把会话变成孤儿。
		// 置空（移入「任务」组）始终允许。
		if req.ProjectID != nil && strings.TrimSpace(*req.ProjectID) != "" {
			if _, err := s.projects.GetProject(strings.TrimSpace(*req.ProjectID)); err != nil {
				writeError(w, http.StatusBadRequest, "target project not found: "+*req.ProjectID)
				return
			}
		}

		sess, err := s.store.LoadSession(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}

		modified := false
		if req.Title != nil {
			sess.Title = *req.Title
			modified = true
		}
		if req.Pinned != nil {
			sess.Pinned = *req.Pinned
			modified = true
		}
		if req.Archived != nil {
			sess.Archived = *req.Archived
			modified = true
		}
		if req.ProviderID != nil {
			sess.ProviderID = *req.ProviderID
			modified = true
		}
		if req.ModelID != nil {
			sess.ModelID = *req.ModelID
			modified = true
		}
		if req.ReasoningLevel != nil {
			sess.ReasoningLevel = *req.ReasoningLevel
			modified = true
		}
		if req.PermissionMode != nil {
			sess.PermissionMode = *req.PermissionMode
			modified = true
		}
		if req.PlanEnabled != nil {
			sess.PlanEnabled = req.PlanEnabled
			modified = true
		}
		if req.ProjectID != nil {
			sess.ProjectID = strings.TrimSpace(*req.ProjectID)
			modified = true
		}
		if req.GroupID != nil {
			sess.GroupID = strings.TrimSpace(*req.GroupID)
			modified = true
		}

		if modified {
			if err := s.store.SaveSession(sess); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}

		snap, err := s.service.Snapshot(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeJSON(w, http.StatusOK, snap)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleSubmit 向指定会话提交新的提问或指令
func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/submit")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		Text           string `json:"text"`
		ClientRef      string `json:"clientRef"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, "text content is required")
		return
	}

	sub := service.Submission{
		SessionID:      id,
		Content:        types.NewTextContent(req.Text),
		DisplayText:    req.Text,
		Origin:         "web",
		Delivery:       agentsession.DeliveryQueue,
		IdempotencyKey: req.IdempotencyKey,
		ClientRef:      req.ClientRef,
	}

	res, err := s.service.Submit(r.Context(), sub)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleInterrupt 中断会话的当前运行轮次
func (s *Server) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/interrupt")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	if err := s.service.Interrupt(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"interrupted": true})
}

// handleRetry 重试最后一条提问
func (s *Server) handleRetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/retry")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	res, err := s.service.Retry(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleFork 从指定会话分叉产生新的会话分支
func (s *Server) handleFork(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/fork")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		ThroughMessage *int   `json:"throughMessage"`
		Title          string `json:"title"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	sess, err := s.store.LoadSession(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	if len(sess.Messages) == 0 {
		now := time.Now()
		branchTitle := strings.TrimSpace(req.Title)
		if branchTitle == "" {
			base := strings.TrimSpace(sess.Title)
			if base == "" {
				base = "未命名任务"
			}
			branchTitle = "分支 · " + base
		}
		branch := &session.Session{
			ID:              fmt.Sprintf("sess_%d", now.UnixNano()),
			Title:           branchTitle,
			WorkspacePath:   sess.WorkspacePath,
			ProjectID:       sess.ProjectID,
			GroupID:         sess.GroupID,
			ParentSessionID: sess.ID,
			CreatedAt:       now,
			UpdatedAt:       now,
			ProviderID:      sess.ProviderID,
			ModelID:         sess.ModelID,
			ReasoningLevel:  sess.ReasoningLevel,
			PermissionMode:  sess.PermissionMode,
			PlanEnabled:     sess.PlanEnabled,
		}
		if err := s.store.SaveSession(branch); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, branch)
		return
	}

	through := len(sess.Messages) - 1
	if req.ThroughMessage != nil {
		through = *req.ThroughMessage
	}

	forked, err := s.store.ForkSession(id, through, req.Title)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, forked)
}

// extractSessionID 从 URL 路径中安全解析出 session id
func extractSessionID(path, prefix string) string {
	raw := strings.TrimPrefix(path, prefix)
	parts := strings.Split(raw, "/")
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}
