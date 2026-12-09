package webapi

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/tools/search"
)

// workspaceFileCacheTTL 是扁平索引的缓存时长。桌面端 @ 菜单也有 3 秒缓存，
// 两端保持一致的口径。
const workspaceFileCacheTTL = 3 * time.Second

type workspaceFileCache struct {
	entries []search.WorkspaceEntry
	at      time.Time
}

type FileNode struct {
	Name     string      `json:"name"`
	Path     string      `json:"path"` // 相对工作区的规范化相对路径
	IsDir    bool        `json:"isDir"`
	Size     int64       `json:"size,omitempty"`
	Children []*FileNode `json:"children,omitempty"`
}

// 常见大型或构建缓存目录白名单过滤
var ignoredDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".next":        true,
	".output":      true,
	"dist":         true,
	"build":        true,
	"target":       true,
	"vendor":       true,
	".venv":        true,
	"__pycache__":  true,
}

// handleWorkspaceTree 递归获取工作区目录树
func (s *Server) handleWorkspaceTree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	wsDir := s.resolveRequestWorkspace(r)
	subPath := r.URL.Query().Get("path")
	maxDepth := 3
	dStr := r.URL.Query().Get("maxDepth")
	if dStr == "" {
		dStr = r.URL.Query().Get("depth") // 前端参数别名兼容
	}
	if dStr != "" {
		if d, err := strconv.Atoi(dStr); err == nil && d > 0 && d <= 6 {
			maxDepth = d
		}
	}

	rootPath, err := resolveSafePathUnder(wsDir, subPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	tree, err := s.buildTreeUnder(wsDir, rootPath, 0, maxDepth)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"root":          tree,
		"workspacePath": wsDir,
	})
}

// handleWorkspaceFile 读取工作区内的指定文件内容 (受路径安全防护)
func (s *Server) handleWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	wsDir := s.resolveRequestWorkspace(r)
	reqPath := r.URL.Query().Get("path")
	if strings.TrimSpace(reqPath) == "" {
		writeError(w, http.StatusBadRequest, "path parameter is required")
		return
	}

	safePath, err := resolveSafePathUnder(wsDir, reqPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	fi, err := os.Stat(safePath)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if fi.IsDir() {
		writeError(w, http.StatusBadRequest, "path is a directory, not a file")
		return
	}

	// raw=1：直接回原始字节流，供 <img src> 这类不能解析 JSON 的场景使用。
	//
	// 为什么不另开一条路由：路径安全校验（resolveSafePathUnder）是这里
	// 唯一的价值，复制一份到新 handler 迟早漂移；加个参数最省事。
	// Content-Type 按扩展名推断，取不到时用 octet-stream（浏览器会下载）。
	if r.URL.Query().Get("raw") == "1" {
		w.Header().Set("Content-Type", mimeByExtension(safePath))
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, safePath)
		return
	}

	f, err := os.Open(safePath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()

	// 最多读取 2MB
	const maxReadSize = 2 * 1024 * 1024
	buf := make([]byte, maxReadSize)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	truncated := false
	if fi.Size() > maxReadSize {
		truncated = true
	}

	relPath, _ := filepath.Rel(wsDir, safePath)
	writeJSON(w, http.StatusOK, map[string]any{
		"path":      filepath.ToSlash(relPath),
		"name":      fi.Name(),
		"size":      fi.Size(),
		"content":   string(buf[:n]),
		"truncated": truncated,
	})
}

// mimeByExtension 按扩展名推断图片的 Content-Type。
//
// 只覆盖浏览器能直接显示的图片格式：其余文件走 octet-stream 让浏览器下载，
// 而不是瞎猜一个类型让浏览器尝试渲染（把可执行文件当文本显示更糟）。
func mimeByExtension(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".bmp":
		return "image/bmp"
	case ".avif":
		return "image/avif"
	default:
		return "application/octet-stream"
	}
}

// resolveSafePath 严格校验并保证目标绝对路径位于工作区以内，坚决防止穿越
func (s *Server) resolveSafePath(userPath string) (string, error) {
	return resolveSafePathUnder(s.cfg.WorkspacePath, userPath)
}

// buildTree 遍历文件树 (默认根目录)
func (s *Server) buildTree(dirPath string, currentDepth, maxDepth int) (*FileNode, error) {
	return s.buildTreeUnder(s.cfg.WorkspacePath, dirPath, currentDepth, maxDepth)
}

// buildTreeUnder 遍历指定根目录下的文件树
func (s *Server) buildTreeUnder(wsDir, dirPath string, currentDepth, maxDepth int) (*FileNode, error) {
	fi, err := os.Stat(dirPath)
	if err != nil {
		return nil, err
	}

	rel, _ := filepath.Rel(wsDir, dirPath)
	if rel == "." {
		rel = ""
	}

	node := &FileNode{
		Name:  fi.Name(),
		Path:  filepath.ToSlash(rel),
		IsDir: fi.IsDir(),
		Size:  fi.Size(),
	}

	if !fi.IsDir() || currentDepth >= maxDepth {
		return node, nil
	}

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return node, nil
	}

	node.Children = make([]*FileNode, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if ignoredDirs[name] {
			continue
		}
		// 忽略顶层非必要的 . 隐藏文件/文件夹
		if strings.HasPrefix(name, ".") && name != ".env.example" {
			continue
		}

		childPath := filepath.Join(dirPath, name)
		childNode, err := s.buildTree(childPath, currentDepth+1, maxDepth)
		if err == nil && childNode != nil {
			node.Children = append(node.Children, childNode)
		}
	}

	return node, nil
}

// handleWorkspaceFiles 返回 @ 提及用的扁平文件/文件夹索引。
//
// 与递归 tree 分开：手机每次输入都只查这个接口，服务端按工作区缓存 3 秒，
// 避免每个按键都遍历整棵目录树。query 为空时文件优先、按路径排序。
func (s *Server) handleWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	wsDir := s.resolveRequestWorkspace(r)
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	limit := 50
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = v
	}
	if limit > 200 {
		limit = 200
	}

	entries := search.FilterWorkspaceEntries(s.workspaceFileEntries(wsDir), query, limit)
	files := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		files = append(files, map[string]any{
			"path":  entry.Path,
			"isDir": entry.IsDir,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"files":         files,
		"count":         len(files),
		"workspacePath": wsDir,
	})
}

// workspaceFileEntries 返回带 3 秒缓存的工作区扁平索引。
func (s *Server) workspaceFileEntries(root string) []search.WorkspaceEntry {
	s.fileCacheMu.Lock()
	defer s.fileCacheMu.Unlock()

	now := time.Now()
	if s.fileCache == nil {
		s.fileCache = make(map[string]workspaceFileCache)
	}
	if cached, ok := s.fileCache[root]; ok && now.Sub(cached.at) < workspaceFileCacheTTL {
		return cached.entries
	}

	entries := search.ListWorkspaceEntries(root, search.DefaultFileListLimit)
	if entries == nil {
		entries = []search.WorkspaceEntry{}
	}
	s.fileCache[root] = workspaceFileCache{entries: entries, at: now}
	return entries
}
