package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

func newIsolatedChatApp(t *testing.T) (*ChatApp, *session.SessionStore, string) {
	t.Helper()
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	// 收尾顺序必须显式写在一个 Cleanup 里（t.Cleanup 是后进先出，
	// 拆成两个反而会让「还原 AppHome」先跑，写盘就落到真实目录）：
	//   1. 等后台写盘落完 → 2. 还原 AppHome → 3. t.TempDir 自行清理目录。
	t.Cleanup(func() {
		WaitBackgroundWrites()
		config.SetCustomAppHome(prev)
	})

	store, err := session.NewSessionStore(filepath.Join(home, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	return app, store, home
}

// 项目名称为空时，用源文件夹的最后一级目录名。
func TestCreateProjectDerivesNameFromFolder(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	folder := filepath.Join(t.TempDir(), "lobehub")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}

	app.NewProjectPath = folder
	app.SubmitCreateProject()

	// 已有文件夹要先确认信任，项目尚未创建。
	if !app.TrustFolderModalOpen {
		t.Fatal("expected trust modal for an existing folder")
	}
	if got := app.GetProject("lobehub"); got != nil {
		t.Fatalf("project must not exist before trusting, got %+v", got)
	}

	app.ConfirmTrustFolder()

	p := app.GetProject("lobehub")
	if p == nil {
		t.Fatalf("expected project lobehub, got %+v", app.Projects)
	}
	if p.Path != folder {
		t.Errorf("project path = %q, want %q", p.Path, folder)
	}
}

// 不填源文件夹时，在 ~/.cofellow/workspace 下自动创建内部工作区。
func TestCreateProjectWithoutFolderCreatesInternalWorkspace(t *testing.T) {
	app, _, home := newIsolatedChatApp(t)

	app.NewProjectName = "内部项目"
	app.NewProjectPath = ""
	app.SubmitCreateProject()

	p := app.GetProject("内部项目")
	if p == nil {
		t.Fatalf("expected internal project, got %+v", app.Projects)
	}
	if !strings.HasPrefix(p.Path, filepath.Join(home, "workspace")) {
		t.Errorf("internal workspace path = %q, want under %q", p.Path, filepath.Join(home, "workspace"))
	}
	info, err := os.Stat(p.Path)
	if err != nil || !info.IsDir() {
		t.Fatalf("internal workspace not created: %v", err)
	}
	// 新建的内部目录无需信任确认。
	if app.TrustFolderModalOpen {
		t.Error("fresh internal workspace should not ask for trust")
	}
}

// 同一文件夹不允许登记到两个项目。
func TestCreateProjectRejectsDuplicateFolder(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	folder := filepath.Join(t.TempDir(), "dup")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}

	app.AddProject(&ProjectItem{ID: "dup", Name: "dup", Path: folder})

	app.NewProjectName = "另一个"
	app.NewProjectPath = folder
	app.SubmitCreateProject()

	if app.TrustFolderModalOpen {
		t.Fatal("duplicate folder must not reach the trust step")
	}
	if !strings.Contains(app.ProjectFormError, "已属于项目") {
		t.Errorf("expected duplicate error, got %q", app.ProjectFormError)
	}
}

// 项目清单需要跨重启保留。
func TestProjectsPersistAcrossRestart(t *testing.T) {
	app, store, home := newIsolatedChatApp(t)

	folder := filepath.Join(t.TempDir(), "persisted")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	app.NewProjectPath = folder
	app.SubmitCreateProject()
	app.ConfirmTrustFolder()

	_ = home
	restarted := NewChatApp(nil, store, nil, nil)
	if restarted.GetProject("persisted") == nil {
		t.Fatalf("project not restored after restart: %+v", restarted.Projects)
	}
}

// Git 分支列表要包含当前分支，且不需要调用 git 可执行文件。
func TestWorkspaceBranchesListsCurrentBranch(t *testing.T) {
	repo := t.TempDir()
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(filepath.Join(gitDir, "refs", "heads", "feature"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 当前分支 feature/demo
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/feature/demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "refs", "heads", "feature", "demo"), []byte("0f1e2d3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "refs", "heads", "main"), []byte("abcdef0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// packed-refs 里的分支也要列出来
	if err := os.WriteFile(filepath.Join(gitDir, "packed-refs"), []byte("# pack-refs\nabcdef0 refs/heads/packed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := workspaceRepoBranch(repo); got != "feature/demo" {
		t.Fatalf("branch = %q, want feature/demo", got)
	}

	branches := workspaceBranches(repo)
	if len(branches) < 3 {
		t.Fatalf("branches = %v, want demo/main/packed", branches)
	}
	if branches[0] != "feature/demo" {
		t.Errorf("current branch should come first, got %v", branches)
	}
	found := map[string]bool{}
	for _, b := range branches {
		found[b] = true
	}
	for _, want := range []string{"feature/demo", "main", "packed"} {
		if !found[want] {
			t.Errorf("missing branch %q in %v", want, branches)
		}
	}
}

// Git 分支切换走系统 git（检出会改工作树）；这里在临时仓库里验证成功与失败路径。
// 机器没有 git 时跳过，避免 CI 环境误报。
func TestSwitchWorkspaceBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("commit", "--allow-empty", "-m", "init")
	run("branch", "feature/demo")

	if got := workspaceRepoBranch(repo); got != "main" {
		t.Fatalf("branch = %q, want main", got)
	}

	if err := switchWorkspaceBranch(repo, "feature/demo"); err != nil {
		t.Fatalf("switch failed: %v", err)
	}
	if got := workspaceRepoBranch(repo); got != "feature/demo" {
		t.Fatalf("branch after switch = %q, want feature/demo", got)
	}

	// 切到不存在的分支要返回可展示的错误，而不是静默失败。
	err := switchWorkspaceBranch(repo, "missing-branch")
	if err == nil {
		t.Fatal("expected error for a missing branch")
	}
}

// 取消信任只退回「创建项目」页，整条流程仍可继续。
func TestCancelTrustReturnsToCreateForm(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	folder := filepath.Join(t.TempDir(), "keep")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	app.NewProjectName = "保留名"
	app.NewProjectPath = folder

	app.SubmitCreateProject()
	if !app.TrustFolderModalOpen || app.CreateProjectModalOpen {
		t.Fatalf("expected trust modal only, trust=%v create=%v", app.TrustFolderModalOpen, app.CreateProjectModalOpen)
	}

	app.CancelTrustFolder()
	if app.TrustFolderModalOpen {
		t.Error("trust modal should be closed after cancel")
	}
	if !app.CreateProjectModalOpen {
		t.Error("create project form should be back after canceling trust")
	}
	if app.NewProjectPath != folder || app.NewProjectName != "保留名" {
		t.Errorf("form fields should be preserved, got name=%q path=%q", app.NewProjectName, app.NewProjectPath)
	}
}

// 新建项目放在列表最前面。
func TestNewProjectPrepends(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	before := len(app.Projects)
	app.AddProject(&ProjectItem{ID: "newest", Name: "newest", Path: t.TempDir()})
	if len(app.Projects) != before+1 {
		t.Fatalf("expected %d projects, got %d", before+1, len(app.Projects))
	}
	if app.Projects[0].ID != "newest" {
		t.Errorf("new project should be first, got %q", app.Projects[0].ID)
	}
}

// 标记未读：列表显示未读，打开任务后清除。
func TestMarkUnreadThenClearOnOpen(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSessionWithProject("/tmp/ws", "未读任务", "ZCode", "对话")
	if err != nil {
		t.Fatal(err)
	}

	app.MarkSessionUnread(sess.ID)
	metas, _ := store.ListSessions()
	if len(metas) != 1 || !metas[0].Unread {
		t.Fatalf("expected unread session, got %+v", metas)
	}

	app.SelectSession(sess.ID)
	metas, _ = store.ListSessions()
	if len(metas) != 1 || metas[0].Unread {
		t.Fatalf("expected unread cleared after opening, got %+v", metas)
	}
	time.Sleep(25 * time.Millisecond)
}

// 归档是软隐藏：会话文件仍保留，只在列表过滤；物理删除才移除文件。
func TestArchiveIsSoftAndDeleteIsPhysical(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "可归档任务")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(store.BaseDir(), sess.ID+".json")

	app.ArchiveSession(sess.ID)
	metas, _ := store.ListSessions()
	if len(metas) != 1 || !metas[0].Archived {
		t.Fatalf("expected archived session, got %+v", metas)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("archive must keep the session file, stat err: %v", err)
	}

	// 物理删除：请求 → 确认
	app.RequestDeleteSession(sess.ID)
	app.ConfirmDeleteSession()
	metas, _ = store.ListSessions()
	if len(metas) != 0 {
		t.Fatalf("expected session removed, got %+v", metas)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("delete should remove the session file, stat err: %v", err)
	}
}

// 长标题悬停时应产生滚动偏移（跑马灯），离开悬停复位。
func TestMarqueeScrollsLongTitleOnHover(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	long := strings.Repeat("超长任务标题", 6)
	if _, err := store.CreateSession(".", long); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	rect, ok := tt.Find(long)
	if !ok {
		// 未悬停时标题可能被截断，按行位置悬停
		rect = ui.Rect{X: 20, Y: 210, W: 200, H: 28}
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Advance(800 * time.Millisecond)
	tt.Frame()

	metas, _ := store.ListSessions()
	if len(metas) == 0 {
		t.Fatal("no session")
	}
	app.mu.Lock()
	st := app.TitleMarquees[metas[0].ID]
	var offset float32
	if st != nil {
		offset = st.offset
	}
	app.mu.Unlock()
	if offset <= 0 {
		t.Fatalf("expected marquee offset > 0 when hovering a long title, got %v", offset)
	}
}
