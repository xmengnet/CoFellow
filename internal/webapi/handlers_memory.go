package webapi

import (
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/memory/store"
)

// handleMemory 处理记忆列表与搜索
func (s *Server) handleMemory(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.MemStore == nil {
		writeError(w, http.StatusServiceUnavailable, "memory store is not available")
		return
	}

	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	files, err := s.runtime.MemStore.ListFiles()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("query"))
	if query != "" {
		lowerQ := strings.ToLower(query)
		filtered := make([]store.MemoryFileInfo, 0)
		for _, f := range files {
			if strings.Contains(strings.ToLower(f.Title), lowerQ) ||
				strings.Contains(strings.ToLower(f.Description), lowerQ) ||
				strings.Contains(strings.ToLower(f.Name), lowerQ) ||
				strings.Contains(strings.ToLower(string(f.Type)), lowerQ) {
				filtered = append(filtered, f)
			}
		}
		files = filtered
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"memories": files,
		"count":    len(files),
	})
}

// handleMemoryByName 处理单条记忆的详情获取与遗忘删除
func (s *Server) handleMemoryByName(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil || s.runtime.MemStore == nil {
		writeError(w, http.StatusServiceUnavailable, "memory store is not available")
		return
	}

	name := strings.TrimPrefix(r.URL.Path, "/api/memory/")
	name = strings.TrimSpace(name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "memory name/filename required")
		return
	}
	if !strings.HasSuffix(name, ".md") {
		name += ".md"
	}

	switch r.Method {
	case http.MethodGet:
		entry, err := s.runtime.MemStore.LoadMemory(name)
		if err != nil {
			writeError(w, http.StatusNotFound, "memory not found")
			return
		}
		writeJSON(w, http.StatusOK, entry)

	case http.MethodDelete:
		if err := s.runtime.MemStore.DeleteMemory(name); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
