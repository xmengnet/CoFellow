package ui

import (
	"os"
	"path/filepath"
	"testing"

	"zcode-go/internal/config"
)

// 项目清单没有出厂种子：全新配置（或用户删掉 ~/.cofellow 后）项目区必须为空。
// 回归背景：旧实现 LoadProjects 在文件缺失/清单为空时回填开发者本机的 9 个绝对路径，
// 导致用户既看不到空白初始状态，也无法把项目清空（删完重启又被播种回来）。
func TestProjectsStartEmptyWithoutSeed(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	if len(app.Projects) != 0 {
		t.Fatalf("fresh profile should have no projects, got %d", len(app.Projects))
	}
}

// 用户把项目全部移除后重启，项目区仍为空（空清单不能被当成「未初始化」再播种）。
func TestProjectsStayEmptyAfterRemovingAll(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.AddProject(&ProjectItem{ID: "only", Name: "only", Path: t.TempDir()})
	app.RemoveProject("only")

	restarted := NewChatApp(nil, nil, nil, nil)
	if len(restarted.Projects) != 0 {
		t.Fatalf("projects came back after restart: %+v", restarted.Projects)
	}
}

// 项目清单文件损坏时按空处理，不覆盖用户原文件，也不回填种子。
func TestLoadProjectsIgnoresCorruptFile(t *testing.T) {
	useTempAppHome(t)

	path := filepath.Join(config.AppHome(), "projects.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	if got := LoadProjects(); len(got) != 0 {
		t.Fatalf("corrupt file should load no projects, got %d", len(got))
	}
	// 原文件必须保留，交给用户自己判断，而不是被静默改写成种子数据。
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("corrupt projects.json must not be deleted: %v", err)
	}
}
