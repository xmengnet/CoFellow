package webapi

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 本文件提供「浏览电脑本机目录」的接口，供手机端新建项目时选文件夹。
//
// 为什么不复用 /api/workspace/*：那组接口用 resolveSafePathUnder 把路径
// 锁死在当前工作区内，而新建项目要选的恰恰是工作区之外的新目录。
//
// 为什么不让手机端自己列：手机列的是自己的沙盒目录，用户要的是电脑上的
// 路径。原版 ZCode 的 Web 端也是由 Host 侧 fileService.readdir 代读后回给
// 前端（DirectoryBrowser），这里对齐同一分工。
//
// 安全边界：本接口与 /api/projects 等其余接口同等权限——能调到它的请求
// 已经通过了 capability 鉴权与设备批准（见 authMiddleware），那组凭据在
// 桌面侧本来就等价于「完全控制」。因此这里不做额外的路径白名单，只做
// 「只返回目录名、不返回文件内容」的最小暴露。

// fsDirEntry 是目录浏览的一行（只含目录，不含文件）。
type fsDirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// fsDirsResponse 是 /api/fs/dirs 的响应。
type fsDirsResponse struct {
	// Path 是本次实际列出的绝对路径（入参可为空、相对或 ~ 开头）。
	Path string `json:"path"`
	// Parent 是上一级目录；已到根时为空串。
	Parent string `json:"parent"`
	// Home 是桌面用户家目录，手机端用它显示「~」缩写与回到起点的入口。
	Home string `json:"home"`
	// Entries 只包含子目录，按名称排序。
	Entries []fsDirEntry `json:"entries"`
	// Truncated 表示子目录过多被截断（超大目录不该把手机端列表撑爆）。
	Truncated bool `json:"truncated"`
}

// fsDirsMaxEntries 是一次最多返回的子目录数。
const fsDirsMaxEntries = 500

// handleFSDirs 列出电脑本机某个目录下的子目录。
//
// 查询参数：
//   - path：要列的目录，缺省/空串为家目录；支持 ~ 前缀与相对路径。
//   - hidden=1：同时返回以 . 开头的隐藏目录。
func (s *Server) handleFSDirs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	home, _ := os.UserHomeDir()

	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if reqPath == "" {
		if home == "" {
			writeError(w, http.StatusInternalServerError, "无法确定家目录")
			return
		}
		reqPath = home
	}
	// ~ / ~/xxx 是用户最自然的输入方式，手机端路径栏也照抄这个习惯。
	if reqPath == "~" || strings.HasPrefix(reqPath, "~/") || strings.HasPrefix(reqPath, `~\`) {
		if home == "" {
			writeError(w, http.StatusInternalServerError, "无法确定家目录")
			return
		}
		reqPath = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(reqPath[1:], "/"), `\`))
	}

	absPath, err := filepath.Abs(filepath.Clean(reqPath))
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的路径")
		return
	}

	fi, err := os.Stat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "目录不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !fi.IsDir() {
		writeError(w, http.StatusBadRequest, "不是目录")
		return
	}

	entries, err := os.ReadDir(absPath)
	if err != nil {
		// 权限不足（如 /root）是正常情况，让手机端提示换目录而不是报 500。
		if os.IsPermission(err) {
			writeError(w, http.StatusForbidden, "没有权限读取该目录")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	includeHidden := r.URL.Query().Get("hidden") == "1"
	dirs := make([]fsDirEntry, 0, len(entries))
	truncated := false
	for _, entry := range entries {
		name := entry.Name()
		if !includeHidden && strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(absPath, name)
		// ReadDir 的 IsDir 看的是 lstat 结果：软链目录要额外 Stat 一次才认。
		isDir := entry.IsDir()
		if !isDir && entry.Type()&os.ModeSymlink != 0 {
			if st, statErr := os.Stat(full); statErr == nil && st.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}
		if len(dirs) >= fsDirsMaxEntries {
			truncated = true
			break
		}
		dirs = append(dirs, fsDirEntry{Name: name, Path: full})
	}
	// os.ReadDir 已按文件名排序，但隐藏目录过滤 + 截断后仍显式排一次，
	// 保证客户端拿到的顺序与桌面文件管理器观感一致。
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name < dirs[j].Name })

	parent := filepath.Dir(absPath)
	if parent == absPath {
		parent = ""
	}

	writeJSON(w, http.StatusOK, fsDirsResponse{
		Path:      absPath,
		Parent:    parent,
		Home:      home,
		Entries:   dirs,
		Truncated: truncated,
	})
}
