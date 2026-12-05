package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/session"
)

// TestEditProjectFlow 覆盖编辑项目弹窗的完整链路：
// 「+」打开 → 改名 + 换源文件夹保存 → 会话 cwd 跟随迁移 → 校验失败留在弹窗 →
// 删除需二次确认，且只移除项目、不碰会话与磁盘目录。
func TestEditProjectFlow(t *testing.T) {
	withTempHome(t)

	repoA := t.TempDir()
	repoB := t.TempDir()
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.CreateSessionWithProject(repoA, "任务 A", "CoFellow", "")
	if err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.AddProject(&ProjectItem{ID: "CoFellow", Name: "CoFellow", Path: repoA})
	app.CurrentSession = sess

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("编辑项目"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	tt.Frame()

	// 改名 + 换目录
	app.EditProjectName = "新名字"
	app.EditProjectPath = repoB
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("save: %v", err)
	}
	tt.Frame()

	if app.EditProjectModalOpen {
		t.Fatalf("modal should close after save, err=%q", app.EditProjectError)
	}
	p := app.GetProject("CoFellow")
	if p == nil {
		t.Fatal("project disappeared")
	}
	if p.Name != "新名字" {
		t.Fatalf("name = %q, want 新名字", p.Name)
	}
	if filepath.Clean(p.Path) != filepath.Clean(repoB) {
		t.Fatalf("path = %q, want %q", p.Path, repoB)
	}

	// 指向旧目录的会话应跟随迁移
	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(loaded.WorkspacePath) != filepath.Clean(repoB) {
		t.Fatalf("session cwd = %q, want migrated %q", loaded.WorkspacePath, repoB)
	}

	// 空名/不存在目录都要留在弹窗里
	app.OpenEditProject("CoFellow")
	tt.Frame()
	app.EditProjectName = "   "
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	tt.Frame()
	if !app.EditProjectModalOpen || app.EditProjectError == "" {
		t.Fatalf("empty name should stay open with error, open=%v err=%q", app.EditProjectModalOpen, app.EditProjectError)
	}

	app.EditProjectName = "新名字"
	app.EditProjectPath = filepath.Join(repoB, "missing-subdir")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("save bad path: %v", err)
	}
	tt.Frame()
	if !app.EditProjectModalOpen || app.EditProjectError == "" {
		t.Fatalf("bad path should stay open with error, open=%v err=%q", app.EditProjectModalOpen, app.EditProjectError)
	}

	// 删除：二次确认后才移除
	app.EditProjectPath = repoB
	tt.Frame()
	if err := tt.Click("删除项目"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	tt.Frame()
	if !app.EditProjectConfirmDelete {
		t.Fatal("delete confirm should open")
	}
	if app.GetProject("CoFellow") == nil {
		t.Fatal("project must survive until confirm")
	}
	if !tt.HasText("删除项目？") {
		t.Fatalf("confirm dialog missing; texts=%v", tt.Texts())
	}
	app.ConfirmDeleteEditedProject()
	tt.Frame()
	if app.GetProject("CoFellow") != nil {
		t.Fatal("project should be removed")
	}
	if app.EditProjectModalOpen {
		t.Fatal("editor should close after delete")
	}
	// 会话保留，磁盘目录不受影响
	if _, err := store.LoadSession(sess.ID); err != nil {
		t.Fatalf("session must survive project removal: %v", err)
	}
	if _, err := os.Stat(repoB); err != nil {
		t.Fatalf("project folder must survive removal: %v", err)
	}
}
