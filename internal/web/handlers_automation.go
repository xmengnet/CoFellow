package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"zcode-go/internal/automation"
)

// handleAutomations 处理自动化任务列表与创建
func (s *Server) handleAutomations(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler is not available")
		return
	}

	switch r.Method {
	case http.MethodGet:
		tasks, err := s.runtime.Scheduler.ListTasks()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if tasks == nil {
			tasks = []*automation.Automation{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"automations": tasks,
			"count":       len(tasks),
		})

	case http.MethodPost:
		var req automation.CreateOptions
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		auto, err := s.runtime.Scheduler.CreateAutomation(req)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, auto)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleAutomationByID 处理单项自动化任务的启停切换与删除
func (s *Server) handleAutomationByID(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler is not available")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/automations/")
	parts := strings.Split(path, "/")
	id := parts[0]
	if id == "" {
		writeError(w, http.StatusBadRequest, "automation id required")
		return
	}

	// 支持 /api/automations/{id}/toggle
	if len(parts) >= 2 && parts[1] == "toggle" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		newStatus, err := s.runtime.Scheduler.TogglePause(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":     id,
			"status": newStatus,
		})
		return
	}

	switch r.Method {
	case http.MethodGet:
		store := s.runtime.Scheduler.Store()
		if store == nil {
			writeError(w, http.StatusNotFound, "automation store not found")
			return
		}
		item, ok := store.Get(id)
		if !ok {
			writeError(w, http.StatusNotFound, "automation not found")
			return
		}
		writeJSON(w, http.StatusOK, item)

	case http.MethodDelete:
		store := s.runtime.Scheduler.Store()
		if store == nil {
			writeError(w, http.StatusNotFound, "automation store not found")
			return
		}
		if err := store.Delete(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
