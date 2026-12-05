package webapi

import (
	"bytes"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/pkg/sysproc"
)

// newGitCmd 构造只读 git 命令。
//
// Web 端进程可能是无控制台的桌面宿主（Windows 用 `-H=windowsgui`），
// 不给子进程加 CREATE_NO_WINDOW 就会在每次状态轮询时闪出控制台窗口。
func newGitCmd(args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	sysproc.HideConsole(cmd)
	return cmd
}

type GitFileStatus struct {
	Path   string `json:"path"`
	Status string `json:"status"` // "modified" | "added" | "deleted" | "untracked" | "renamed"
	Staged bool   `json:"staged"`
}

type GitStatusResponse struct {
	IsRepo        bool            `json:"isRepo"`
	Branch        string          `json:"branch"`
	Clean         bool            `json:"clean"`
	Files         []GitFileStatus `json:"files"`
	Summary       map[string]int  `json:"summary"`
	WorkspacePath string          `json:"workspacePath,omitempty"`
}

// handleGitStatus 查询工作区 Git 仓库的状态与文件变更汇总
func (s *Server) handleGitStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	wsDir := s.resolveRequestWorkspace(r)

	// 1. 检查是否为 git 仓库
	checkCmd := newGitCmd("-C", wsDir, "rev-parse", "--is-inside-work-tree")
	if out, err := checkCmd.Output(); err != nil || strings.TrimSpace(string(out)) != "true" {
		writeJSON(w, http.StatusOK, GitStatusResponse{
			IsRepo:        false,
			Clean:         true,
			Files:         []GitFileStatus{},
			Summary:       map[string]int{},
			WorkspacePath: wsDir,
		})
		return
	}

	// 2. 获取当前分支名称
	branch := ""
	branchCmd := newGitCmd("-C", wsDir, "branch", "--show-current")
	if bOut, err := branchCmd.Output(); err == nil {
		branch = strings.TrimSpace(string(bOut))
	}
	if branch == "" {
		// detached HEAD
		headCmd := newGitCmd("-C", wsDir, "rev-parse", "--short", "HEAD")
		if hOut, err := headCmd.Output(); err == nil {
			branch = strings.TrimSpace(string(hOut))
		}
	}

	// 3. 读取 git status --porcelain
	statusCmd := newGitCmd("-C", wsDir, "status", "--porcelain")
	statusOut, err := statusCmd.Output()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git status command failed")
		return
	}

	files := make([]GitFileStatus, 0)
	summary := map[string]int{
		"modified":  0,
		"added":     0,
		"deleted":   0,
		"untracked": 0,
		"renamed":   0,
	}

	lines := strings.Split(string(statusOut), "\n")
	for _, line := range lines {
		if len(line) < 4 {
			continue
		}
		x := line[0] // 暂存区状态
		y := line[1] // 工作区状态
		filePath := strings.TrimSpace(line[3:])

		if strings.Contains(filePath, " -> ") {
			parts := strings.Split(filePath, " -> ")
			filePath = parts[len(parts)-1]
		}

		staged := x != ' ' && x != '?'
		var status string
		switch {
		case x == '?' && y == '?':
			status = "untracked"
			summary["untracked"]++
		case x == 'A' || y == 'A':
			status = "added"
			summary["added"]++
		case x == 'D' || y == 'D':
			status = "deleted"
			summary["deleted"]++
		case x == 'R' || y == 'R':
			status = "renamed"
			summary["renamed"]++
		default:
			status = "modified"
			summary["modified"]++
		}

		files = append(files, GitFileStatus{
			Path:   filePath,
			Status: status,
			Staged: staged,
		})
	}

	writeJSON(w, http.StatusOK, GitStatusResponse{
		IsRepo:        true,
		Branch:        branch,
		Clean:         len(files) == 0,
		Files:         files,
		Summary:       summary,
		WorkspacePath: wsDir,
	})
}

// handleGitDiff 获取工作区或特定文件的差异 (Diff)
func (s *Server) handleGitDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	wsDir := s.resolveRequestWorkspace(r)
	reqPath := r.URL.Query().Get("path")
	staged := r.URL.Query().Get("staged") == "true"

	args := []string{"-C", wsDir, "diff"}
	if staged {
		args = append(args, "--staged")
	}

	if reqPath != "" {
		safePath, err := resolveSafePathUnder(wsDir, reqPath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rel, _ := filepath.Rel(wsDir, safePath)
		args = append(args, "--", filepath.ToSlash(rel))
	}

	diffCmd := newGitCmd(args...)
	var stdout, stderr bytes.Buffer
	diffCmd.Stdout = &stdout
	diffCmd.Stderr = &stderr

	if err := diffCmd.Run(); err != nil {
		writeError(w, http.StatusInternalServerError, stderr.String())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":   reqPath,
		"staged": staged,
		"diff":   stdout.String(),
	})
}
