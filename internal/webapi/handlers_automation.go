package webapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
)

// createAutomationRequest 是 Web 创建定时任务的入参。
//
// 刻意**不接受** permission_mode 与 origin_session_id：
// 权限与归属是授权边界，只能由宿主按已认证的会话上下文注入
// （automation-parity-spec §4.5 / A7 / A22）。JSON 里带这两个字段会被忽略，
// 不会影响实际创建结果。
type createAutomationRequest struct {
	Title          string `json:"title"`
	Prompt         string `json:"prompt"`
	Recurring      bool   `json:"recurring"`
	DelayMinutes   int    `json:"delay_minutes,omitempty"`
	IntervalUnit   string `json:"interval_unit,omitempty"`
	Interval       int    `json:"interval,omitempty"`
	Cron           string `json:"cron,omitempty"`
	MaxRuns        int    `json:"max_runs,omitempty"`
	WorkspacePath  string `json:"workspace_path,omitempty"`
	TimeoutMinutes int    `json:"timeout_minutes,omitempty"`
	// Template 是内置任务模板；memory-maintenance 必须带已登记项目的 workspace_path。
	Template string `json:"template,omitempty"`
	// SessionID 是可选的目标会话：带上时结果回投该会话，且归属由宿主校验。
	SessionID string `json:"session_id,omitempty"`
}

type updateAutomationRequest struct {
	Title        *string `json:"title"`
	Prompt       *string `json:"prompt"`
	Cron         *string `json:"cron"`
	IntervalUnit *string `json:"interval_unit"`
	Interval     *int    `json:"interval"`
	Recurring    *bool   `json:"recurring"`
	MaxRuns      *int    `json:"max_runs"`
}

// handleAutomations 处理 /api/automations 的列表与创建。
func (s *Server) handleAutomations(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler is not available")
		return
	}
	store := s.runtime.Scheduler.Store()

	switch r.Method {
	case http.MethodGet:
		scope := r.URL.Query().Get("workspace_path")
		list := store.ListByWorkspace(scope)
		if list == nil {
			list = []*automation.Automation{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"automations": list,
			"count":       len(list),
		})

	case http.MethodPost:
		var req createAutomationRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		ws := strings.TrimSpace(req.WorkspacePath)
		if ws == "" {
			ws = s.cfg.WorkspacePath
		}

		// 归属与权限由宿主注入：绑定会话存在且未归档才允许回投。
		originSession := strings.TrimSpace(req.SessionID)
		var origin *session.Session
		permMode := ""
		var modelSel *automation.ModelSelection
		if originSession != "" {
			sess, err := s.store.LoadSession(originSession)
			if err != nil || sess == nil {
				writeError(w, http.StatusBadRequest, "target session not found: "+originSession)
				return
			}
			if sess.Archived {
				writeError(w, http.StatusConflict, "target session is archived")
				return
			}
			origin = sess
			if ws == "" || ws == "." {
				ws = sess.WorkspacePath
			}
			permMode = sess.PermissionMode
			if sess.ProviderID != "" && sess.ModelID != "" {
				modelSel = &automation.ModelSelection{
					ProviderID:     sess.ProviderID,
					ModelID:        sess.ModelID,
					ReasoningLevel: sess.ReasoningLevel,
				}
			}
		}

		template := automation.NormalizeTemplate(req.Template)
		if strings.TrimSpace(req.Template) != "" && template == "" {
			writeError(w, http.StatusBadRequest, "unknown automation template: "+req.Template)
			return
		}

		// 项目归属：先按目标工作区解析，再退到创建会话已有的项目。
		// 项目任务的权限/模型必须来自目标项目，不能继承创建会话的 yolo。
		target := s.projectTargetForWorkspace(ws)
		if target == nil && origin != nil {
			target = s.projectTargetForID(origin.ProjectID)
		}
		projectID := ""
		if target != nil {
			projectID = target.ID
		} else if origin != nil {
			projectID = strings.TrimSpace(origin.ProjectID)
		}
		scope := automation.ExecutionScopeSession
		if template != "" {
			if target == nil {
				writeError(w, http.StatusBadRequest, "template "+template+" requires a registered project")
				return
			}
			scope = automation.ExecutionScopeProject
		} else if target != nil {
			sameWorkspace := origin != nil && sameWorkspacePath(origin.WorkspacePath, ws)
			if !sameWorkspace {
				scope = automation.ExecutionScopeProject
			}
		}
		if scope == automation.ExecutionScopeProject && target != nil {
			if target.PermissionMode != "" {
				permMode = target.PermissionMode
			} else if s.runtime.Config != nil {
				permMode = s.runtime.Config.Permission.Mode
			}
			modelSel = target.Model.Clone()
		}
		if permMode == "" && s.runtime.Config != nil {
			permMode = s.runtime.Config.Permission.Mode
		}

		opts := automation.CreateOptions{
			Title:           req.Title,
			Prompt:          req.Prompt,
			ExecutionScope:  scope,
			Template:        template,
			Recurring:       req.Recurring,
			DelayMinutes:    req.DelayMinutes,
			IntervalUnit:    automation.ScheduleUnit(strings.TrimSpace(req.IntervalUnit)),
			Interval:        req.Interval,
			Cron:            req.Cron,
			MaxRuns:         req.MaxRuns,
			TimeoutMinutes:  req.TimeoutMinutes,
			PermissionMode:  permMode,
			ModelSelection:  modelSel,
			WorkspacePath:   ws,
			ProjectID:       projectID,
			OriginSessionID: originSession,
		}
		auto, err := s.runtime.Scheduler.CreateAutomation(opts)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, automation.ErrAutomationCreateLimit) {
				status = http.StatusConflict
			}
			writeError(w, status, err.Error())
			return
		}
		s.runtime.Scheduler.Wake()
		writeJSON(w, http.StatusCreated, auto)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleAutomationByID 处理 /api/automations/{id} 及其子动作。
//
// 子路由：
//
//	GET    /api/automations/{id}            详情
//	PATCH  /api/automations/{id}            编辑定义（重算下次时间）
//	DELETE /api/automations/{id}            删除
//	POST   /api/automations/{id}/toggle     暂停/恢复（终态拒绝）
//	POST   /api/automations/{id}/run        立即运行（独立 manual run）
//	POST   /api/automations/{id}/restart    失败任务重排
//	GET    /api/automations/{id}/runs       运行历史
func (s *Server) handleAutomationByID(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler is not available")
		return
	}
	store := s.runtime.Scheduler.Store()

	path := strings.TrimPrefix(r.URL.Path, "/api/automations/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	id := parts[0]
	if id == "" {
		writeError(w, http.StatusBadRequest, "automation id required")
		return
	}
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch action {
	case "toggle":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		status, err := s.runtime.Scheduler.TogglePause(id)
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		s.runtime.Scheduler.Wake()
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": status})

	case "run":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if err := s.runtime.Scheduler.Trigger(r.Context(), id); err != nil {
			writeAutomationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})

	case "restart":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		auto, err := store.Restart(id, "", time.Now())
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		s.runtime.Scheduler.Wake()
		writeJSON(w, http.StatusOK, auto)

	case "runs":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		runs, err := store.ListRuns(id, 50)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if runs == nil {
			runs = []*automation.AutomationRun{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "count": len(runs)})

	case "":
		switch r.Method {
		case http.MethodGet:
			item, ok := store.Get(id)
			if !ok {
				writeError(w, http.StatusNotFound, "automation not found")
				return
			}
			writeJSON(w, http.StatusOK, item)

		case http.MethodPatch:
			var req updateAutomationRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid request body")
				return
			}
			opts := automation.UpdateOptions{
				Title:     req.Title,
				Prompt:    req.Prompt,
				Cron:      req.Cron,
				Recurring: req.Recurring,
				MaxRuns:   req.MaxRuns,
			}
			if req.IntervalUnit != nil {
				unit := automation.ScheduleUnit(strings.TrimSpace(*req.IntervalUnit))
				opts.IntervalUnit = &unit
			}
			opts.Interval = req.Interval

			updated, err := store.UpdateDefinition(id, "", opts, time.Now())
			if err != nil {
				writeAutomationError(w, err)
				return
			}
			s.runtime.Scheduler.Wake()
			writeJSON(w, http.StatusOK, updated)

		case http.MethodDelete:
			if err := store.Delete(id); err != nil {
				writeAutomationError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})

		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}

	default:
		writeError(w, http.StatusNotFound, "unknown automation action: "+action)
	}
}

// handleOffPeakTasks 处理 /api/offpeak/tasks 的列表、创建与立即消费。
func (s *Server) handleOffPeakTasks(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.OffPeakQueue == nil {
		writeError(w, http.StatusServiceUnavailable, "off-peak queue is not available")
		return
	}
	q := s.runtime.OffPeakQueue

	switch r.Method {
	case http.MethodGet:
		scope := r.URL.Query().Get("workspace_path")
		list := q.ListByWorkspace(scope)
		if list == nil {
			list = []*automation.OffPeakTask{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"tasks": list, "count": len(list)})

	case http.MethodPost:
		var req struct {
			Title      string `json:"title"`
			Prompt     string `json:"prompt"`
			SessionID  string `json:"session_id,omitempty"`
			Workspace  string `json:"workspace_path,omitempty"`
			Permission string `json:"permission_mode,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		ws := strings.TrimSpace(req.Workspace)
		if ws == "" {
			ws = s.cfg.WorkspacePath
		}
		origin := strings.TrimSpace(req.SessionID)
		permMode := strings.TrimSpace(req.Permission)
		var modelSel *automation.ModelSelection
		if origin != "" {
			sess, err := s.store.LoadSession(origin)
			if err != nil || sess == nil {
				writeError(w, http.StatusBadRequest, "target session not found: "+origin)
				return
			}
			if sess.Archived {
				writeError(w, http.StatusConflict, "target session is archived")
				return
			}
			if sess.PermissionMode != "" {
				permMode = sess.PermissionMode
			}
			if sess.ProviderID != "" && sess.ModelID != "" {
				modelSel = &automation.ModelSelection{
					ProviderID:     sess.ProviderID,
					ModelID:        sess.ModelID,
					ReasoningLevel: sess.ReasoningLevel,
				}
			}
		}
		task, pos, err := q.EnqueueWithOptions(automation.OffPeakEnqueueOptions{
			Title:           req.Title,
			Prompt:          req.Prompt,
			PermissionMode:  permMode,
			ModelSelection:  modelSel,
			WorkspacePath:   ws,
			OriginSessionID: origin,
		})
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"task": task, "queuePosition": pos})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleOffPeakByID 处理 /api/offpeak/tasks/{id} 与 /run-next 等动作。
func (s *Server) handleOffPeakByID(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.OffPeakQueue == nil {
		writeError(w, http.StatusServiceUnavailable, "off-peak queue is not available")
		return
	}
	q := s.runtime.OffPeakQueue

	path := strings.TrimPrefix(r.URL.Path, "/api/offpeak/tasks/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	id := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	// /api/offpeak/tasks/run-next：手动消费一个排队任务（UI/CLI 的「运行下一个」）。
	if id == "run-next" && action == "" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		task, err := s.runtime.RunNextOffPeak(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if task == nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": nil, "message": "queue is empty"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": task})
		return
	}

	switch action {
	case "cancel":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !q.Cancel(id) {
			writeError(w, http.StatusConflict, "off-peak task is not cancellable (already running or finished)")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	case "toggle":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		status, err := q.TogglePause(id)
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": status})

	case "":
		switch r.Method {
		case http.MethodGet:
			task, ok := q.Get(id)
			if !ok {
				writeError(w, http.StatusNotFound, "off-peak task not found")
				return
			}
			writeJSON(w, http.StatusOK, task)

		case http.MethodDelete:
			if err := q.Delete(id); err != nil {
				writeAutomationError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})

		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}

	default:
		writeError(w, http.StatusNotFound, "unknown off-peak action: "+action)
	}
}

// writeAutomationError 把领域错误映射为合适的 HTTP 状态码。
func writeAutomationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, automation.ErrAutomationNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, automation.ErrAutomationRunning),
		errors.Is(err, automation.ErrInvalidLifecycle):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, automation.ErrAutomationCreateLimit):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

// projectTargetForWorkspace 把工作区路径解析成已登记项目；未登记返回 nil。
func (s *Server) projectTargetForWorkspace(path string) *automation.ProjectTarget {
	if s.projects == nil {
		return nil
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	abs = filepath.Clean(abs)
	list, err := s.projects.ListProjects()
	if err != nil {
		return nil
	}
	for _, item := range list {
		if item == nil || strings.TrimSpace(item.Path) == "" {
			continue
		}
		itemAbs, err := filepath.Abs(item.Path)
		if err != nil {
			itemAbs = item.Path
		}
		if filepath.Clean(itemAbs) == abs {
			return projectTargetOf(item)
		}
	}
	return nil
}

// projectTargetForID 按项目 ID 解析目标；未登记返回 nil。
func (s *Server) projectTargetForID(projectID string) *automation.ProjectTarget {
	if s.projects == nil {
		return nil
	}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil
	}
	item, err := s.projects.GetProject(projectID)
	if err != nil || item == nil {
		return nil
	}
	return projectTargetOf(item)
}

func projectTargetOf(item *project.ProjectItem) *automation.ProjectTarget {
	if item == nil || strings.TrimSpace(item.ID) == "" {
		return nil
	}
	target := &automation.ProjectTarget{
		ID:   strings.TrimSpace(item.ID),
		Path: strings.TrimSpace(item.Path),
	}
	if item.Execution != nil {
		target.PermissionMode = strings.TrimSpace(item.Execution.PermissionMode)
		if strings.TrimSpace(item.Execution.ProviderID) != "" && strings.TrimSpace(item.Execution.ModelID) != "" {
			target.Model = &automation.ModelSelection{
				ProviderID:     strings.TrimSpace(item.Execution.ProviderID),
				ModelID:        strings.TrimSpace(item.Execution.ModelID),
				ReasoningLevel: strings.TrimSpace(item.Execution.ReasoningLevel),
			}
		}
	}
	return target
}

func sameWorkspacePath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	absA, errA := filepath.Abs(a)
	if errA != nil {
		absA = a
	}
	absB, errB := filepath.Abs(b)
	if errB != nil {
		absB = b
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}
