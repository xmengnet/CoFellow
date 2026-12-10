package webapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/project"
)

// handleProjects 处理项目列表与新建项目
func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.projects.ListProjects()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"projects": list,
			"count":    len(list),
		})

	case http.MethodPost:
		var req struct {
			Name      string                    `json:"name"`
			Path      string                    `json:"path"`
			Pinned    bool                      `json:"pinned"`
			Execution *project.ProjectExecution `json:"execution,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		name := strings.TrimSpace(req.Name)
		path := strings.TrimSpace(req.Path)
		if path == "" {
			path = s.cfg.WorkspacePath
		}
		if name == "" {
			name = filepath.Base(path)
			if name == "" || name == "." || name == "/" {
				name = "未命名项目"
			}
		}

		// 确保路径为绝对路径
		absPath, err := filepath.Abs(path)
		if err == nil {
			path = absPath
		}
		_ = os.MkdirAll(path, 0755)

		item := &project.ProjectItem{
			Name:      name,
			Path:      path,
			Pinned:    req.Pinned,
			Execution: req.Execution,
		}

		if err := s.projects.CreateProject(item); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// 通知宿主重读项目清单：桌面侧栏是启动时读一次的内存快照。
		s.notifyProjectsChanged()

		writeJSON(w, http.StatusCreated, item)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleProjectByID 处理单个项目的查询、修改与删除
func (s *Server) handleProjectByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/projects/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "project id required")
		return
	}

	switch r.Method {
	case http.MethodGet:
		item, err := s.projects.GetProject(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		writeJSON(w, http.StatusOK, item)

	case http.MethodPatch:
		item, err := s.projects.GetProject(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}

		var req struct {
			Name      *string                   `json:"name"`
			Path      *string                   `json:"path"`
			Pinned    *bool                     `json:"pinned"`
			Execution *project.ProjectExecution `json:"execution"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
			item.Name = strings.TrimSpace(*req.Name)
		}
		if req.Path != nil && strings.TrimSpace(*req.Path) != "" {
			item.Path = strings.TrimSpace(*req.Path)
		}
		if req.Pinned != nil {
			item.Pinned = *req.Pinned
		}
		if req.Execution != nil {
			item.Execution = req.Execution
		}

		if err := s.projects.UpdateProject(item); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.notifyProjectsChanged()

		writeJSON(w, http.StatusOK, item)

	case http.MethodDelete:
		if err := s.projects.DeleteProject(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.notifyProjectsChanged()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
