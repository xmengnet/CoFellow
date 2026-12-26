package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/importer/zcode"
	"liyp.cc/cofellow/internal/memory/store"
)

// TestSettingsMemoryTogglePersistsAndNotifiesRuntime 开关必须点击即写盘并通知运行时，
// 不是草稿态假开关。
func TestSettingsMemoryTogglePersistsAndNotifiesRuntime(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	var notified []bool
	app.OnMemoryEnabledChanged = func(enabled bool) { notified = append(notified, enabled) }
	app.OpenSettings(SettingsSectionMemory)

	if !app.MemoryEnabled {
		t.Fatal("memory should default to enabled")
	}

	app.SetMemoryEnabled(false)
	if app.MemoryEnabled {
		t.Fatal("UI state should follow the saved switch")
	}
	if len(notified) != 1 || notified[0] {
		t.Fatalf("runtime should be notified once with false, got %v", notified)
	}
	if app.SettingsDraft.MemoryManager.Notice != "" {
		t.Fatalf("unexpected error notice: %s", app.SettingsDraft.MemoryManager.Notice)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.MemoryEnabled() {
		t.Fatal("memory.enabled=false should be persisted immediately")
	}

	app.SetMemoryEnabled(true)
	if !app.MemoryEnabled {
		t.Fatal("UI state should re-enable")
	}
	if len(notified) != 2 || !notified[1] {
		t.Fatalf("runtime should be notified with true, got %v", notified)
	}

	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.MemoryEnabled() {
		t.Fatal("memory.enabled=true should be persisted immediately")
	}
}

// TestSettingsMemoryToggleFailureKeepsState 写盘失败时 UI、运行时与磁盘必须保持一致：
// 不翻转 UI，也不通知运行时。
func TestSettingsMemoryToggleFailureKeepsState(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to read-only directories; permission failure cannot be simulated")
	}
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMemory)
	notified := false
	app.OnMemoryEnabledChanged = func(bool) { notified = true }

	home := config.AppHome()
	if err := os.Chmod(home, 0o500); err != nil {
		t.Fatalf("chmod app home: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o700) })

	app.SetMemoryEnabled(false)
	if !app.MemoryEnabled {
		t.Fatal("failed save must not flip the UI state")
	}
	if notified {
		t.Fatal("failed save must not notify the runtime")
	}
	if app.SettingsDraft.MemoryManager.Notice == "" {
		t.Fatal("failed save should surface a section-level error")
	}
}

// TestMemoryCatalogMapsProjectsAndFilters 目录扫描按项目路径哈希映射名称，
// 搜索覆盖文件名/标题/描述。
func TestMemoryCatalogMapsProjectsAndFilters(t *testing.T) {
	withTempHome(t)

	alphaPath := filepath.Join(t.TempDir(), "alpha-project")
	betaPath := filepath.Join(t.TempDir(), "beta-project")
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{
		{ID: "alpha", Name: "Alpha 项目", Path: alphaPath},
		{ID: "beta", Name: "Beta 项目", Path: betaPath},
	}

	alphaStore, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(alphaPath)))
	if err != nil {
		t.Fatalf("NewMemoryStore alpha: %v", err)
	}
	if err := alphaStore.SaveMemory(&store.MemoryEntry{
		Name: "alpha-cgo-rule", Title: "禁止 CGO", Description: "Alpha 项目禁止引入 CGO",
		Type: store.TypeFeedback, Content: "**Why:** 便携。",
	}); err != nil {
		t.Fatalf("SaveMemory alpha: %v", err)
	}

	betaStore, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(betaPath)))
	if err != nil {
		t.Fatalf("NewMemoryStore beta: %v", err)
	}
	if err := betaStore.SaveMemory(&store.MemoryEntry{
		Name: "beta-arch", Title: "Beta 架构", Description: "Beta 使用事件驱动",
		Type: store.TypeProject, Content: "事件驱动。",
	}); err != nil {
		t.Fatalf("SaveMemory beta: %v", err)
	}

	app.OpenSettings(SettingsSectionMemory)
	st := &app.SettingsDraft.MemoryManager
	app.reloadMemoryCatalog(st)

	if len(st.Catalog) != 2 {
		t.Fatalf("expected 2 workspaces with memories, got %d", len(st.Catalog))
	}

	alphaHash := store.ComputeProjectHash(alphaPath)
	alpha, ok := memoryCatalogItem(st.Catalog, alphaHash)
	if !ok {
		t.Fatalf("alpha workspace missing from catalog: %+v", st.Catalog)
	}
	if alpha.Label != "Alpha 项目" || alpha.Path != alphaPath {
		t.Fatalf("workspace should map back to project name/path, got %q / %q", alpha.Label, alpha.Path)
	}
	if len(alpha.Files) != 1 || alpha.Files[0].Filename != "alpha-cgo-rule.md" {
		t.Fatalf("unexpected alpha files: %+v", alpha.Files)
	}

	if got := len(filterMemoryFiles(alpha.Files, "cgo")); got != 1 {
		t.Fatalf("search should match description case-insensitively, got %d", got)
	}
	if got := len(filterMemoryFiles(alpha.Files, "不存在")); got != 0 {
		t.Fatalf("non-matching query should return no files, got %d", got)
	}
	if st.SelectedWorkspace == "" {
		t.Fatal("catalog load should select a workspace")
	}
}

// TestSettingsMemorySectionRendersRealControls 渲染记忆分区，确认开关与浏览区真实出现，
// 且首次渲染会自动加载目录快照。
func TestSettingsMemorySectionRendersRealControls(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{
		{ID: "render", Name: "渲染项目", Path: filepath.Join(t.TempDir(), "render-project")},
	}
	seed, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(app.Projects[0].Path)))
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}
	if err := seed.SaveMemory(&store.MemoryEntry{
		Name: "render-rule", Description: "渲染项目的一条记忆", Type: store.TypeUser, Content: "内容",
	}); err != nil {
		t.Fatalf("SaveMemory: %v", err)
	}

	app.OpenSettings(SettingsSectionMemory)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("记忆开关"); !ok {
		t.Fatal("expected a real memory switch in the memory section")
	}
	if _, ok := tt.Find("已保存的工作区记忆"); !ok {
		t.Fatal("expected the memory viewer heading when memory is enabled")
	}
	if _, ok := tt.Find("刷新"); !ok {
		t.Fatal("expected a refresh control for the catalog snapshot")
	}
	if !app.SettingsDraft.MemoryManager.Loaded {
		t.Fatal("first render should load the memory catalog")
	}
	if got := len(app.SettingsDraft.MemoryManager.Catalog); got != 1 {
		t.Fatalf("expected 1 seeded workspace, got %d", got)
	}
}

// TestMemorySectionSnapshot 导出记忆分区快照，用于检查开关、项目选择器与文件列表版式。
func TestMemorySectionSnapshot(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{
		{ID: "snap-a", Name: "内存项目", Path: filepath.Join(t.TempDir(), "snap-a")},
		{ID: "snap-b", Name: "渲染项目", Path: filepath.Join(t.TempDir(), "snap-b")},
	}
	for idx, p := range app.Projects {
		s, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(p.Path)))
		if err != nil {
			t.Fatalf("NewMemoryStore: %v", err)
		}
		for i, typ := range []store.MemoryType{store.TypeFeedback, store.TypeProject, store.TypeUser} {
			entry := &store.MemoryEntry{
				Name:        "rule-" + string(rune('a'+idx)) + string(rune('0'+i)),
				Description: "这是 " + p.Name + " 的一条长期记忆",
				Type:        typ,
				Content:     "内容",
			}
			if err := s.SaveMemory(entry); err != nil {
				t.Fatalf("SaveMemory: %v", err)
			}
		}
	}

	app.OpenSettings(SettingsSectionMemory)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil framebuffer image")
	}
	path := filepath.Join(os.TempDir(), "cofellow_settings_memory.png")
	savePNG(t, path, img)
	t.Logf("memory section snapshot: %s", path)
}

// TestFormatMemoryUpdatedAt 锁定与原版一致的相对时间展示。
func TestFormatMemoryUpdatedAt(t *testing.T) {
	now := time.Date(2026, 11, 18, 15, 30, 0, 0, time.Local)
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"just now", now.Add(-30 * time.Second), "刚刚"},
		{"minutes", now.Add(-5 * time.Minute), "5 分钟前"},
		{"today", now.Add(-3 * time.Hour), "今天 12:30"},
		{"yesterday", time.Date(2026, 11, 17, 9, 5, 0, 0, time.Local), "昨天 09:05"},
		{"weekday", time.Date(2026, 11, 15, 8, 0, 0, 0, time.Local), "周日 08:00"},
		{"same year", time.Date(2026, 3, 5, 7, 8, 0, 0, time.Local), "3 月 5 日 07:08"},
		{"previous year", time.Date(2025, 12, 31, 23, 59, 0, 0, time.Local), "2025 年 12 月 31 日 23:59"},
	}
	for _, tc := range cases {
		if got := formatMemoryUpdatedAt(tc.at, now); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestMemoryCatalogResolvesImportedNames 回归：从 ZCode 导入的记忆目录没有登记成项目，
// 名称仍必须能从源记忆目录名 / 导入记录还原，而不是整片显示成「未关联项目 · 哈希」。
//
// 2026-11-26 报障：下拉里 36 个项目有 25 个是裸哈希，根因是名称映射来源只有
// app.Projects 一处，而导入只搬了记忆目录、没有登记项目。
func TestMemoryCatalogResolvesImportedNames(t *testing.T) {
	withTempHome(t)

	// 假家目录：源记忆目录放在 <home>/.zcode/cli/memories/projects 下。
	home := t.TempDir()
	zcode.SetUserHomeDir(func() (string, error) { return home, nil })
	t.Cleanup(func() { zcode.SetUserHomeDir(nil) })

	// 1) 源目录还在：名字来自 <slug>-<hash> 目录名。
	livePath := filepath.Join(home, "VSCode", "myclash")
	liveHash := store.ComputeProjectHash(livePath)
	liveDir := filepath.Join(home, ".zcode", "cli", "memories", "projects", "myclash-"+liveHash)
	if err := os.MkdirAll(liveDir, 0o755); err != nil {
		t.Fatalf("mkdir live zcode dir: %v", err)
	}

	// 2) 源目录已被删：名字只能来自导入记录。
	goneHash := "0123456789abcdef"
	importsDir := filepath.Join(config.AppHome(), "imports")
	if err := os.MkdirAll(importsDir, 0o755); err != nil {
		t.Fatalf("mkdir imports: %v", err)
	}
	record := `{"memories":{"bookorbit-` + goneHash + `/notes.md":true}}`
	if err := os.WriteFile(filepath.Join(importsDir, "zcode.json"), []byte(record), 0o600); err != nil {
		t.Fatalf("write import record: %v", err)
	}

	for _, hash := range []string{liveHash, goneHash} {
		s, err := store.NewMemoryStore(config.ProjectMemoryDir(hash))
		if err != nil {
			t.Fatalf("NewMemoryStore %s: %v", hash, err)
		}
		if err := s.SaveMemory(&store.MemoryEntry{
			Name: "note", Description: "从 ZCode 导入的一条记忆", Type: store.TypeProject, Content: "内容",
		}); err != nil {
			t.Fatalf("SaveMemory %s: %v", hash, err)
		}
	}

	app := NewChatApp(nil, nil, nil, nil)
	st := &app.SettingsDraft.MemoryManager
	app.reloadMemoryCatalog(st)

	byHash := map[string]memoryWorkspace{}
	for _, ws := range st.Catalog {
		byHash[ws.Hash] = ws
	}
	if got := byHash[liveHash].Label; got != "myclash" {
		t.Fatalf("源记忆目录名应还原成 myclash，got %q", got)
	}
	if got := byHash[goneHash].Label; got != "bookorbit" {
		t.Fatalf("导入记录应还原成 bookorbit，got %q", got)
	}
}

// TestMemoryWorkspaceNameFromPath 独立任务的内部工作区要翻译成人能读的名字，
// 而不是把 task-20261121-094558 当项目名直接摆出来。
func TestMemoryWorkspaceNameFromPath(t *testing.T) {
	taskDir := filepath.Join(config.DefaultWorkspaceDir(), "task-20261121-094558")
	if got, want := memoryWorkspaceNameFromPath(taskDir), "独立任务 · 2026-11-21 09:45"; got != want {
		t.Fatalf("task workspace name = %q, want %q", got, want)
	}
	if got, want := memoryWorkspaceNameFromPath(config.DefaultWorkspaceDir()), "独立任务"; got != want {
		t.Fatalf("bare workspace root name = %q, want %q", got, want)
	}
	if got, want := memoryWorkspaceNameFromPath("/home/dev/VSCode/CoFellow"), "CoFellow"; got != want {
		t.Fatalf("normal project name = %q, want %q", got, want)
	}
	// 名字相似但不在内部工作区根下：不能被误判成独立任务。
	if got, want := memoryWorkspaceNameFromPath("/tmp/x/workspace/task-20260101-000000"), "task-20260101-000000"; got != want {
		t.Fatalf("external look-alike name = %q, want %q", got, want)
	}
}

// TestMemoryWorkspacePickerStaysInsideWindow 回归：项目多时选择弹层必须有高度上限
// 与滚动，不能溢出面板。
//
// 2026-11-26 报障：36 个项目时 field.Select 的弹层没有滚动容器，
// 21 个选项落到窗口外、盖住了下方「存储位置」整块。
func TestMemoryWorkspacePickerStaysInsideWindow(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	base := t.TempDir()
	const projectCount = 36
	for i := 0; i < projectCount; i++ {
		path := filepath.Join(base, fmt.Sprintf("project-%02d", i))
		app.Projects = append(app.Projects, &ProjectItem{
			ID: fmt.Sprintf("p%02d", i), Name: fmt.Sprintf("项目 %02d", i), Path: path,
		})
		s, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(path)))
		if err != nil {
			t.Fatalf("NewMemoryStore: %v", err)
		}
		if err := s.SaveMemory(&store.MemoryEntry{
			Name: "rule", Description: "描述", Type: store.TypeUser, Content: "内容",
		}); err != nil {
			t.Fatalf("SaveMemory: %v", err)
		}
	}

	app.OpenSettings(SettingsSectionMemory)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	st := &app.SettingsDraft.MemoryManager
	selected := st.selectedWorkspace()
	if selected == nil {
		t.Fatal("catalog should have a selection after the first frame")
	}
	if err := tt.Click(selected.Label); err != nil {
		t.Fatalf("open workspace picker: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	const viewportHeight = 800
	for _, ws := range st.Catalog {
		rect, ok := tt.Find(ws.Label)
		if !ok || rect.W == 0 || rect.H == 0 {
			continue // 被滚动区裁掉的选项不会绘制，属正常
		}
		if rect.Y < 0 || rect.Y+rect.H > viewportHeight {
			t.Fatalf("option %q at %+v falls outside the %dpx window", ws.Label, rect, viewportHeight)
		}
	}

	// 弹层里必须有搜索框：项目多到要滚时，滚动本身不够用。
	if _, ok := tt.Find("搜索记忆项目"); !ok {
		t.Fatal("workspace picker should offer a search field")
	}

	// 最后一项必须靠滚动可达：只断言「没溢出」会漏掉「大部分选项压根没绘制」。
	// 被滚动区裁掉的选项 tt.Find 找得到，但矩形为零宽高。
	visible := func(label string) bool {
		rect, ok := tt.Find(label)
		return ok && rect.W > 0 && rect.H > 0
	}
	last := st.Catalog[len(st.Catalog)-1]
	if visible(last.Label) {
		t.Fatalf("last option %q should be below the fold, not drawn up front", last.Label)
	}
	picker, ok := tt.Find(selected.Label)
	if !ok {
		t.Fatal("trigger should still be visible")
	}
	// 滚轮先给位移，再推进时钟让滚动"滑行"到位（mygo 的滚动是带动画的）。
	tt.Wheel(picker.X+picker.W/2, picker.Y+picker.H+80, 0, 2000)
	for i := 0; i < 12 && !visible(last.Label); i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if !visible(last.Label) {
		t.Fatalf("option %q should be reachable by scrolling the picker", last.Label)
	}
}

func TestMemoryWorkspaceResolver_ResolvesSlugHashDirAndOrdersKnownProjects(t *testing.T) {
	projPath := "/tmp/alpha-project"
	hash := store.ComputeProjectHash(projPath)
	r := &memoryWorkspaceResolver{byKey: map[string]memoryWorkspaceRef{
		hash: {Label: "Alpha", Path: projPath},
	}}
	label, path, ok := r.resolve("alpha-project-" + hash)
	if !ok || label != "Alpha" || path != projPath {
		t.Fatalf("slug-hash dir must resolve via pure hash: label=%q path=%q ok=%v", label, path, ok)
	}
	if memoryDirPureHash("alpha-project-"+hash) != hash {
		t.Fatal("memoryDirPureHash failed")
	}
}
