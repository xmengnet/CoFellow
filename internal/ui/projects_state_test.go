package ui

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/project"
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

// TestProjectsMigrateFromJSONToSqliteAndSurviveWithoutJSON 验证：
// 1. 首次读取时自动从 legacy projects.json 迁入 SQLite；
// 2. 原 projects.json 被移走或不可读后，纯 SQLite 依然能完整读取所有项目与执行偏好；
// 3. 软件代码内不会自动删除原 projects.json。
func TestProjectsMigrateFromJSONToSqliteAndSurviveWithoutJSON(t *testing.T) {
	useTempAppHome(t)

	// 准备旧版 projects.json
	path := filepath.Join(config.AppHome(), "projects.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	legacyJSON := `{
		"projects": [
			{
				"id": "my-project",
				"name": "My Project",
				"path": "/tmp/my-project",
				"pinned": true,
				"execution": {
					"providerId": "zai",
					"modelId": "glm-4.6",
					"permissionMode": "plan"
				}
			}
		]
	}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy json: %v", err)
	}

	// 首次读取：触发自动迁移
	projects := LoadProjects()
	if len(projects) != 1 || projects[0].ID != "my-project" {
		t.Fatalf("expected 1 migrated project, got %+v", projects)
	}
	if !projects[0].Pinned || projects[0].Execution == nil || projects[0].Execution.ProviderID != "zai" {
		t.Fatalf("execution preference not migrated properly: %+v", projects[0])
	}

	// 验证原文件未被删除
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("software must NOT delete original projects.json: %v", err)
	}

	// 模拟手动将原 projects.json 移走
	backupPath := path + ".bak"
	if err := os.Rename(path, backupPath); err != nil {
		t.Fatalf("rename legacy json: %v", err)
	}

	// 再次读取：完全在没有 projects.json 的情况下从 SQLite 读取
	survived := LoadProjects()
	if len(survived) != 1 || survived[0].ID != "my-project" {
		t.Fatalf("expected project to survive from SQLite without JSON file, got %+v", survived)
	}
	if survived[0].Execution.ModelID != "glm-4.6" {
		t.Fatalf("modelId mismatch from SQLite: %+v", survived[0].Execution)
	}
}

// 项目顺序是显式的展示偏好：新建项目前插，跨重启与任意一次整表保存都不能翻面。
// 回归背景：旧实现每次保存都把 updated_at 改写成 now+i，读取端再按时间倒序，
// 于是每保存一次/重启一次顺序就反一次，用户看到的就是「乱」。
func TestProjectsKeepDisplayOrderAcrossRestart(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.AddProject(&ProjectItem{ID: "a", Name: "A", Path: t.TempDir()})
	app.AddProject(&ProjectItem{ID: "b", Name: "B", Path: t.TempDir()})

	sameOrder := func(label string, got []*ProjectItem, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %d projects %v, want %v", label, len(got), projectIDs(got), want)
		}
		for i, id := range want {
			if got[i].ID != id {
				t.Fatalf("%s: got %v, want %v", label, projectIDs(got), want)
			}
		}
	}

	sameOrder("after add", app.Projects, "b", "a")

	restarted := NewChatApp(nil, nil, nil, nil)
	sameOrder("after restart", restarted.Projects, "b", "a")

	// 再来一轮「新建 + 重写整表」：顺序仍然稳定，不会因为保存而反转。
	restarted.AddProject(&ProjectItem{ID: "c", Name: "C", Path: t.TempDir()})
	if err := SaveProjects(append([]*ProjectItem(nil), restarted.Projects...)); err != nil {
		t.Fatalf("SaveProjects: %v", err)
	}
	again := NewChatApp(nil, nil, nil, nil)
	sameOrder("after second restart", again.Projects, "c", "b", "a")
}

// 置顶项目排在置顶区最前；取消置顶后回到自己的显式位置。置顶状态必须落盘。
func TestPinnedProjectLeadsAndPersists(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.AddProject(&ProjectItem{ID: "a", Name: "A", Path: t.TempDir()})
	app.AddProject(&ProjectItem{ID: "b", Name: "B", Path: t.TempDir()})
	app.AddProject(&ProjectItem{ID: "c", Name: "C", Path: t.TempDir()})

	// 置顶当前排在最后的 A。
	if p := app.GetProject("a"); p != nil {
		p.Pinned = true
	}
	if err := SaveProjects(append([]*ProjectItem(nil), app.Projects...)); err != nil {
		t.Fatalf("SaveProjects: %v", err)
	}

	restarted := NewChatApp(nil, nil, nil, nil)
	sameOrder := func(label string, got []*ProjectItem, want ...string) {
		t.Helper()
		ids := projectIDs(got)
		if len(ids) != len(want) {
			t.Fatalf("%s: got %v, want %v", label, ids, want)
		}
		for i := range want {
			if ids[i] != want[i] {
				t.Fatalf("%s: got %v, want %v", label, ids, want)
			}
		}
	}
	// 置顶只在展示层浮到顶部；基础顺序（ChatApp.Projects）仍是 c/b/a，
	// 这样取消置顶后 A 才能回到原位。
	if got := projectIDs(restarted.Projects); len(got) != 3 || got[0] != "c" || got[1] != "b" || got[2] != "a" {
		t.Fatalf("base order should stay c/b/a, got %v", got)
	}
	sameOrder("sidebar projection", restarted.projectsWithOrphansLocked(nil), "a", "c", "b")

	// 取消置顶后 A 回到原来的显式位置（最后，因为它是第一个创建的项目）。
	if p := restarted.GetProject("a"); p != nil {
		p.Pinned = false
	}
	if err := SaveProjects(append([]*ProjectItem(nil), restarted.Projects...)); err != nil {
		t.Fatalf("SaveProjects unpin: %v", err)
	}
	third := NewChatApp(nil, nil, nil, nil)
	sameOrder("unpinned after restart", third.Projects, "c", "b", "a")
	sameOrder("unpinned sidebar", third.projectsWithOrphansLocked(nil), "c", "b", "a")
}

func projectIDs(projects []*ProjectItem) []string {
	ids := make([]string, 0, len(projects))
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	return ids
}

// ReloadProjects 必须把「别的入口写进库的项目」读回内存投影。
// 回归背景：手机经内嵌 webapi 新建项目只写 SQLite，桌面 app.Projects 是启动时的
// 旧快照，侧栏看不到、要重启。webapi 写成功后回调到 ReloadProjects 修掉这条。
func TestReloadProjectsPicksUpExternalWrite(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	if len(app.Projects) != 0 {
		t.Fatalf("fresh app should start with no projects, got %d", len(app.Projects))
	}

	// 模拟「另一个入口」（手机 / 另一个进程的 webapi）直接写库：
	// 用 Store 直插，绕开 app.AddProject 的内存更新。
	store := project.NewStore()
	if err := store.CreateProject(&project.ProjectItem{Name: "手机建的", Path: t.TempDir()}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// 回调前：桌面内存投影仍是旧的（这正是用户反馈「要等几分钟/重启」的现象）。
	if len(app.Projects) != 0 {
		t.Fatalf("app.Projects should still be stale before reload, got %d", len(app.Projects))
	}

	app.ReloadProjects()

	if len(app.Projects) != 1 || app.Projects[0].Name != "手机建的" {
		t.Fatalf("ReloadProjects should surface externally-written project, got %+v", app.Projects)
	}
}
