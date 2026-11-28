package webapi

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
)

// resolveRequestWorkspace 根据 HTTP 请求智能推导生效的工作区物理路径：
// 优先级：路径/参数中的会话绑定的工作区 > 参数中的项目物理路径 > query dir/workspace > 服务默认工作区
func (s *Server) resolveRequestWorkspace(r *http.Request) string {
	if r == nil {
		if s.cfg.WorkspacePath != "" {
			return s.cfg.WorkspacePath
		}
		return "."
	}

	// 1. 优先尝试从 URL 路径中提取 sessionId，例如 /api/sessions/{id}/...
	path := r.URL.Path
	if strings.HasPrefix(path, "/api/sessions/") {
		sub := strings.TrimPrefix(path, "/api/sessions/")
		parts := strings.Split(sub, "/")
		if len(parts) > 0 && parts[0] != "" && parts[0] != "search" {
			sessID := parts[0]
			if sess, err := s.store.LoadSession(sessID); err == nil && sess != nil && strings.TrimSpace(sess.WorkspacePath) != "" {
				return sess.WorkspacePath
			}
		}
	}

	// 2. 尝试从 Query 参数中读取 sessionId
	if sessID := strings.TrimSpace(r.URL.Query().Get("sessionId")); sessID != "" {
		if sess, err := s.store.LoadSession(sessID); err == nil && sess != nil && strings.TrimSpace(sess.WorkspacePath) != "" {
			return sess.WorkspacePath
		}
	}

	// 3. 尝试从 Query 参数中读取 projectId
	if projID := strings.TrimSpace(r.URL.Query().Get("projectId")); projID != "" {
		if proj, err := s.projects.GetProject(projID); err == nil && proj != nil && strings.TrimSpace(proj.Path) != "" {
			return proj.Path
		}
	}

	// 4. 尝试从 Query 参数中读取 dir 或 workspace
	customDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if customDir == "" {
		customDir = strings.TrimSpace(r.URL.Query().Get("workspace"))
	}
	if customDir != "" {
		clean := filepath.Clean(customDir)
		if filepath.IsAbs(clean) {
			return clean
		}
	}

	// 5. 回退到服务启动时配置的默认工作区根目录
	if strings.TrimSpace(s.cfg.WorkspacePath) != "" {
		return s.cfg.WorkspacePath
	}
	return "."
}

// resolveSafePathUnder 校验目标路径，确保其必须严格位于指定的工作区根目录以内，坚决防止目录逃逸
func resolveSafePathUnder(baseDir, userPath string) (string, error) {
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("invalid base workspace root: %w", err)
	}

	cleaned := filepath.Clean(userPath)
	var fullPath string
	if filepath.IsAbs(cleaned) {
		fullPath = cleaned
	} else {
		fullPath = filepath.Join(baseAbs, cleaned)
	}

	rel, err := filepath.Rel(baseAbs, fullPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("access denied: path escapes workspace boundary")
	}

	return fullPath, nil
}
