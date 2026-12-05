package project

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/sqliteutil"
)

// withProjectTestHome 隔离 AppHome 并返回目录；收尾还原到调用前的值。
func withProjectTestHome(t *testing.T) string {
	t.Helper()
	prev := config.AppHome()
	dir := t.TempDir()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
	return dir
}

func projectOrder(list []*ProjectItem) []string {
	ids := make([]string, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	return ids
}

// 项目顺序由显式的 sort_order 决定，不再依赖 updated_at：
//   - 新建项目前插；
//   - 改名/换路径（UpdateProject 会刷新 updated_at）不会把项目顶到最前；
//   - 置顶只是浮到置顶区，组内相对顺序保持不变。
func TestProjectStore_PersistsDisplayOrder(t *testing.T) {
	withProjectTestHome(t)
	store := NewStore()

	for _, name := range []string{"A", "B", "C"} {
		if err := store.CreateProject(&ProjectItem{ID: name, Name: name, Path: filepath.Join(t.TempDir(), name)}); err != nil {
			t.Fatalf("CreateProject %s: %v", name, err)
		}
	}

	list, err := store.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if got, want := projectOrder(list), []string{"C", "B", "A"}; !slices.Equal(got, want) {
		t.Fatalf("new projects should be prepended, got %v want %v", got, want)
	}

	// 改名会更新 updated_at；如果排序还看时间，A 会被顶到最前面。
	a := list[2]
	a.Name = "A-renamed"
	if err := store.UpdateProject(a); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	afterRename, _ := store.ListProjects()
	if got, want := projectOrder(afterRename), []string{"C", "B", "A"}; !slices.Equal(got, want) {
		t.Fatalf("rename must not reorder projects, got %v want %v", got, want)
	}

	// 置顶 B：置顶区在前；未置顶的 C/A 仍按 sort_order 排在后面。
	b := afterRename[1]
	b.Pinned = true
	if err := store.UpdateProject(b); err != nil {
		t.Fatalf("UpdateProject pin: %v", err)
	}
	afterPin, _ := store.ListProjects()
	if got, want := projectOrder(afterPin), []string{"B", "C", "A"}; !slices.Equal(got, want) {
		t.Fatalf("pinned project should lead while others keep order, got %v want %v", got, want)
	}
}

// 旧库（没有 sort_order 列）升级后：自动补列，并把升级前的顺序固化为初始
// sort_order。旧实现按内存下标写 now+i，所以 updated_at ASC 才是用户最后
// 一次在运行中看到的顺序（倒序是重启后被翻面的乱序）。
func TestProjectStore_MigratesLegacySortOrder(t *testing.T) {
	withProjectTestHome(t)

	db, err := sql.Open("sqlite", sqliteutil.DSN(config.DBPath()))
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	_, err = db.Exec(`
	CREATE TABLE projects (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		path TEXT NOT NULL,
		pinned INTEGER NOT NULL DEFAULT 0,
		execution_json TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	);`)
	if err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	base := time.Now().Add(-time.Hour)
	rows := []struct {
		id      string
		updated time.Time
	}{
		{"old", base},
		{"mid", base.Add(10 * time.Minute)},
		{"new", base.Add(20 * time.Minute)},
	}
	for _, row := range rows {
		if _, err := db.Exec(`INSERT INTO projects (id, name, path, pinned, execution_json, created_at, updated_at) VALUES (?, ?, ?, 0, '', ?, ?)`,
			row.id, row.id, t.TempDir(), row.updated, row.updated); err != nil {
			t.Fatalf("insert legacy row: %v", err)
		}
	}
	_ = db.Close()

	list, err := NewStore().ListProjects()
	if err != nil {
		t.Fatalf("ListProjects after migration: %v", err)
	}
	if got, want := projectOrder(list), []string{"old", "mid", "new"}; !slices.Equal(got, want) {
		t.Fatalf("legacy order not preserved on migration: got %v want %v", got, want)
	}
}

func TestProjectStore_Lifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	config.SetCustomAppHome(tmpDir)
	defer config.SetCustomAppHome("")

	store := NewStore()

	// 1. 列表初始为空
	list, err := store.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected empty project list, got %d", len(list))
	}

	// 2. 创建新项目
	item := &ProjectItem{
		Name: "Test Project A",
		Path: filepath.Join(tmpDir, "repo-a"),
		Execution: &ProjectExecution{
			ProviderID:     "deepseek",
			ModelID:        "deepseek-chat",
			ReasoningLevel: "low",
		},
	}
	if err := store.CreateProject(item); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}
	if item.ID == "" {
		t.Fatalf("expected non-empty project ID")
	}

	// 3. 查询单项目
	got, err := store.GetProject(item.ID)
	if err != nil {
		t.Fatalf("GetProject failed: %v", err)
	}
	if got.Name != "Test Project A" || got.Execution == nil || got.Execution.ModelID != "deepseek-chat" {
		t.Fatalf("unexpected project content: %+v", got)
	}

	// 4. 更新项目
	got.Name = "Renamed Project"
	got.Pinned = true
	if err := store.UpdateProject(got); err != nil {
		t.Fatalf("UpdateProject failed: %v", err)
	}

	// 5. 校验列表排序与更新
	listAfter, err := store.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects after update failed: %v", err)
	}
	if len(listAfter) != 1 || !listAfter[0].Pinned || listAfter[0].Name != "Renamed Project" {
		t.Fatalf("unexpected updated project list: %+v", listAfter)
	}

	// 6. 删除项目
	if err := store.DeleteProject(item.ID); err != nil {
		t.Fatalf("DeleteProject failed: %v", err)
	}
	if _, err := store.GetProject(item.ID); err == nil {
		t.Fatalf("expected error getting deleted project")
	}
}
