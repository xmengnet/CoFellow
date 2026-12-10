package webapi

// handlers_worktree_test.go：手机/Web 通过 POST /api/sessions 创建 worktree 会话。
//
// 契约（与桌面草稿同一语义）：
//   - worktree 必须绑定带路径的项目；
//   - 会话 WorkspacePath = worktree 目录，ProjectRoot = 源仓库；
//   - WorktreeRoot/WorktreeLog 落盘，会话列表与开头卡片据此识别。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
)

func initGitRepoForTest(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=CoFellow Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=CoFellow Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "init")
}

func TestCreateSessionWithWorktree(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	repo := t.TempDir()
	initGitRepoForTest(t, repo)
	proj := &project.ProjectItem{Name: "repo", Path: repo}
	if err := server.projects.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	body, _ := json.Marshal(map[string]any{
		"title":     "worktree task",
		"projectId": proj.ID,
		"worktree":  true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.mux.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("create session: code=%d body=%s", w.Code, w.Body.String())
	}
	var sess session.Session
	if err := json.Unmarshal(w.Body.Bytes(), &sess); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if sess.WorkspacePath == repo {
		t.Fatalf("workspacePath should be the worktree, got repo root %q", sess.WorkspacePath)
	}
	if sess.ProjectRoot != repo {
		t.Fatalf("projectRoot = %q, want %q", sess.ProjectRoot, repo)
	}
	if sess.WorktreeRoot != sess.WorkspacePath {
		t.Fatalf("worktreeRoot = %q, workspacePath = %q", sess.WorktreeRoot, sess.WorkspacePath)
	}
	if !strings.Contains(sess.WorktreeLog, "Worktree created at "+sess.WorkspacePath) {
		t.Fatalf("worktreeLog missing created marker:\n%s", sess.WorktreeLog)
	}
	if _, err := os.Stat(filepath.Join(sess.WorkspacePath, "README.md")); err != nil {
		t.Fatalf("worktree checkout missing file: %v", err)
	}

	// 落盘后重新读一次：手机列表/快照走的是存储，不只是创建响应。
	stored, err := server.store.LoadSession(sess.ID)
	if err != nil || stored == nil {
		t.Fatalf("LoadSession: %v %v", stored, err)
	}
	if stored.WorktreeRoot != sess.WorkspacePath || stored.ProjectRoot != repo {
		t.Fatalf("stored placement mismatch: %+v", stored)
	}
}

func TestCreateSessionWorktreeRequiresProjectRepo(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	// 未绑定项目：拒绝。
	body, _ := json.Marshal(map[string]any{"title": "no project", "worktree": true})
	req := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.mux.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("without project: code=%d body=%s", w.Code, w.Body.String())
	}

	// 项目路径不是 Git 仓库：拒绝，且不创建会话。
	dir := t.TempDir()
	proj := &project.ProjectItem{Name: "plain", Path: dir}
	if err := server.projects.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	body, _ = json.Marshal(map[string]any{
		"title":     "not a repo",
		"projectId": proj.ID,
		"worktree":  true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(body))
	w = httptest.NewRecorder()
	server.mux.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("non-repo: code=%d body=%s", w.Code, w.Body.String())
	}

	list, err := server.store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for _, item := range list {
		if item.Title == "not a repo" {
			t.Fatalf("failed worktree creation should not leave a session: %+v", item)
		}
	}
}
