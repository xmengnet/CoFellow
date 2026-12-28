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
	"liyp.cc/cofellow/internal/session"
)

// 本文件验证首启引导与「导入 ZCode 数据」设置分区。
// 对齐 docs/status/zcode-import-onboarding-spec.md §5 的验收场景。

// TestOnboardingHiddenByDefault 验证普通构造（含全部 headless 测试）不会出现引导页。
// 引导由宿主 EnableOnboarding 显式开启，避免全屏覆盖层挡住其它交互。
func TestOnboardingHiddenByDefault(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("欢迎使用 CoFellow"); ok {
		t.Fatal("onboarding must not show unless the host enables it")
	}
	if app.OnboardingVisible() {
		t.Error("OnboardingVisible should be false without EnableOnboarding")
	}
}

// TestOnboardingShowsOnFirstLaunch 验证首次启动出现引导，并且跳过之后不再出现。
//
// 必须用隔离的 AppHome：这个用例断言「首次启动」，而 NewChatApp 会读
// ui-state.json 里的 onboardingDone。跑在真实 ~/.cofellow 上时，只要本机
// 已经引导过（onboardingDone:true），用例就必然失败——实测就是这样红的。
func TestOnboardingShowsOnFirstLaunch(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.EnableOnboarding()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("欢迎使用 CoFellow"); !ok {
		t.Fatal("expected onboarding on first launch")
	}
	if _, ok := tt.Find("跳过引导"); !ok {
		t.Fatal("expected skip button on onboarding")
	}

	if err := tt.Click("跳过引导"); err != nil {
		t.Fatalf("failed to click skip: %v", err)
	}
	tt.Frame()

	if !app.onboardingDone {
		t.Fatal("skip should mark onboarding done")
	}
	if _, ok := tt.Find("欢迎使用 CoFellow"); ok {
		t.Error("onboarding must disappear after skip")
	}

	// 落盘：重建 ChatApp 后仍不再显示。
	app2 := NewChatApp(nil, nil, nil, nil)
	app2.EnableOnboarding()
	tt2 := ui.NewTesterWith(app2.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt2.Frame()
	if _, ok := tt2.Find("欢迎使用 CoFellow"); ok {
		t.Error("onboarding must stay dismissed across restarts")
	}
}

// TestOnboardingDetectsZCode 验证检测到本机数据时展示数量与勾选项。
//
// 检测值直接注入 ImportDetect + ImportDetectAt（TTL 内不重算），
// 避免依赖跑测试的机器上是否真的装了 ZCode。
func TestOnboardingDetectsZCode(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()
	// ui-state.json 在同一次 go test 的多个用例间共享，先前的用例可能已写入
	// onboardingDone=true；这里显式复位，保证本用例从「首次启动」开始。
	app.onboardingDone = false
	det := zcode.Detection{
		Found:        true,
		MemoryCount:  5,
		SessionCount: 3,
		Projects: []zcode.ProjectBucket{
			{Key: "proj-a-aaaa", Name: "proj-a", Path: "/tmp/proj-a", SessionCount: 3, MemoryCount: 5},
		},
	}
	app.importDetectFn = func() zcode.Detection { return det }
	app.ImportSelection = defaultImportSelection(det)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("发现 ZCode 数据") {
		t.Fatalf("expected detection summary, texts=%v", tt.Texts())
	}
	if !tt.HasText("导入全部记忆") {
		t.Error("expected memories toggle")
	}
	if !tt.HasText("导入全部任务") {
		t.Error("expected sessions toggle")
	}
	// 记忆默认勾选、任务默认不勾（spec §2.4）。
	if len(app.ImportSelection.MemoryBuckets) == 0 {
		t.Error("memories should be selected by default")
	}
	if len(app.ImportSelection.Sessions) != 0 {
		t.Error("sessions should not be selected by default")
	}
}

// TestOnboardingWithoutZCode 验证未检测到本机数据时只给说明与跳过。
func TestOnboardingWithoutZCode(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()
	app.onboardingDone = false
	app.importDetectFn = func() zcode.Detection { return zcode.Detection{Found: false} }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("未检测到本机 ZCode") {
		t.Fatalf("expected not-found notice, texts=%v", tt.Texts())
	}
	// 没有可导入项时按钮是「开始使用」，不是「导入并开始使用」。
	if _, ok := tt.Find("开始使用"); !ok {
		t.Error("expected start button when nothing to import")
	}
}

// TestSettingsImportSectionRenders 验证设置页「导入 ZCode 数据」分区可打开并渲染。
func TestSettingsImportSectionRenders(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()
	app.onboardingDone = true // 引导已结束，直接看设置页
	app.OpenSettings(SettingsSectionImport)
	app.importDetectFn = func() zcode.Detection { return zcode.Detection{Found: false} }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("开始导入"); !ok {
		t.Errorf("expected import action in settings section, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("重新检测"); !ok {
		t.Error("expected re-detect button in settings section")
	}
}

// TestImportResultCard 验证导入结果摘要展示（成功数与跳过数）。
func TestImportResultCard(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.ImportResult = &zcode.ImportResult{
		MemoriesImported: 2,
		SessionsImported: 1,
		MemoriesSkipped:  3,
		SessionsSkipped:  4,
		Errors:           []string{"bad.md: 解析失败"},
	}
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	app.ActiveSettingsSection = SettingsSectionImport
	app.SettingsOpen = true
	tt.Frame()

	if !tt.HasText("上次导入结果") {
		t.Fatalf("expected result card, texts=%v", tt.Texts())
	}
	if !tt.HasText("bad.md") {
		t.Error("expected error detail in result card")
	}
}

// TestImportSkippedWithoutSelection 验证一项都没勾时给出提示而不是跑空导入。
func TestImportSkippedWithoutSelection(t *testing.T) {
	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := NewChatApp(nil, sessStore, nil, nil)
	det := zcode.Detection{Found: true, MemoryCount: 2, SessionCount: 1}
	app.importDetectFn = func() zcode.Detection { return det }
	// StartZCodeImport 直接读 ImportDetect 生成提示文案，这里模拟「检测已跑过」。
	app.ImportDetect = det

	app.StartZCodeImport(zcode.ImportSelection{})
	if app.ImportRunning {
		t.Fatal("import must not start without a selection")
	}
	if app.StatusMessage == "" || !contains(app.StatusMessage, "至少勾选") {
		t.Errorf("expected selection hint, got %q", app.StatusMessage)
	}
}

// TestSettingsImportShowsBucketTree 验证设置页渲染按项目分层的勾选树：
// 项目行、该项目的记忆开关、以及每条任务行都要出现。
func TestSettingsImportShowsBucketTree(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.onboardingDone = true
	det := zcode.Detection{
		Found:        true,
		MemoryCount:  3,
		SessionCount: 2,
		Projects: []zcode.ProjectBucket{{
			Key: "proj-a-aaaa", Name: "proj-a", Path: "/tmp/proj-a", MemoryCount: 3,
			MemoryKeys:   []string{"proj-a-aaaa/a.md"},
			SessionCount: 2,
			Sessions: []zcode.SessionItem{
				{ID: "s1", Title: "第一个任务", UpdatedAt: time.Now()},
				{ID: "s2", Title: "第二个任务", UpdatedAt: time.Now()},
			},
		}},
	}
	app.importDetectFn = func() zcode.Detection { return det }
	app.ImportSelection = defaultImportSelection(det)
	app.ImportExpandedBuckets = map[string]bool{"proj-a-aaaa": true}
	app.OpenSettings(SettingsSectionImport)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("按项目选择") {
		t.Fatalf("expected bucket tree header, texts=%v", tt.Texts())
	}
	if !tt.HasText("proj-a") {
		t.Error("expected project name in tree")
	}
	if !tt.HasText("记忆 3 条") {
		t.Error("expected per-project memory toggle")
	}
	if !tt.HasText("第一个任务") || !tt.HasText("第二个任务") {
		t.Error("expected task rows under the project")
	}
}

// TestSettingsImportTreeHeightCapped 回归：项目很多时（实测 105 个），
// 项目树必须在自己内部滚动，而不是把设置页拉成几屏、把「开始导入」推出窗口。
func TestSettingsImportTreeHeightCapped(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.onboardingDone = true
	const projects = 40
	buckets := make([]zcode.ProjectBucket, 0, projects)
	for i := 0; i < projects; i++ {
		buckets = append(buckets, zcode.ProjectBucket{
			Key:          fmt.Sprintf("proj-%02d", i),
			Name:         fmt.Sprintf("项目 %02d", i),
			Path:         fmt.Sprintf("/tmp/proj-%02d", i),
			SessionCount: 1,
			Sessions:     []zcode.SessionItem{{ID: "s", Title: "任务", UpdatedAt: time.Now()}},
		})
	}
	det := zcode.Detection{Found: true, SessionCount: projects, Projects: buckets}
	app.importDetectFn = func() zcode.Detection { return det }
	app.ImportSelection = defaultImportSelection(det)
	app.OpenSettings(SettingsSectionImport)

	const height = 900
	tt := ui.NewTesterWith(app.View, 1180, height, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	// 项目树的滚动视口封顶后，页尾的「开始导入」仍在窗口内。
	btn, ok := tt.Find("开始导入")
	if !ok {
		t.Fatalf("expected import action button, texts=%v", tt.Texts())
	}
	if btn.Y+btn.H > height {
		t.Fatalf("import button pushed below the window: %+v (window height %d)", btn, height)
	}

	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_settings_import_tree.png")
		savePNG(t, p, img)
		t.Logf("✨ Settings import tree snapshot: %s", p)
	}
}

// TestImportSelectionSummary 验证勾选汇总：任务按条计数、记忆按条计数。
func TestImportSelectionSummary(t *testing.T) {
	det := zcode.Detection{Projects: []zcode.ProjectBucket{
		{
			Key: "a", Name: "a", MemoryCount: 3,
			MemoryKeys:   []string{"a/1.md", "a/2.md", "a/3.md"},
			SessionCount: 2,
			Sessions: []zcode.SessionItem{
				{ID: "s1", Title: "1"}, {ID: "s2", Title: "2"},
			},
		},
		{
			Key: "b", Name: "b", MemoryCount: 1,
			MemoryKeys:   []string{"b/1.md"},
			SessionCount: 1,
			Sessions:     []zcode.SessionItem{{ID: "s3", Title: "3"}},
		},
	}}

	var sel importSelectionState = newImportSelection()
	// 只勾项目 a 的记忆 + 项目 b 的 1 个任务。
	sel.setMemory(det.Projects[0], true)
	sel.Sessions["s3"] = true

	sessions, memories := sel.summary(det)
	if sessions != 1 {
		t.Errorf("sessions = %d, want 1", sessions)
	}
	if memories != 3 {
		t.Errorf("memories = %d, want 3（只统计勾选项目的记忆）", memories)
	}

	// 转成 importer 选择：白名单必须精确对应勾选项。
	out := sel.toImportSelection(det)
	if !out.Sessions || !out.Memories {
		t.Fatalf("selection flags = %+v, want both true", out)
	}
	if len(out.SessionIDs) != 1 || out.SessionIDs[0] != "s3" {
		t.Errorf("session ids = %v, want [s3]", out.SessionIDs)
	}
	if len(out.MemoryKeys) != 3 {
		t.Errorf("memory keys = %v, want 3 条（项目 a）", out.MemoryKeys)
	}
}

// TestBucketSessionStateTriState 验证项目行三态：全选 On / 部分 Mixed / 无 Off。
func TestBucketSessionStateTriState(t *testing.T) {
	b := zcode.ProjectBucket{Sessions: []zcode.SessionItem{
		{ID: "s1"}, {ID: "s2"}, {ID: "imported", Imported: true},
	}}
	var sel importSelectionState = newImportSelection()

	if got := sel.bucketSessionState(b); got != ui.CheckOff {
		t.Errorf("empty = %v, want Off", got)
	}
	sel.Sessions["s1"] = true
	if got := sel.bucketSessionState(b); got != ui.CheckMixed {
		t.Errorf("partial = %v, want Mixed", got)
	}
	sel.toggleBucketSessions(b, true)
	if got := sel.bucketSessionState(b); got != ui.CheckOn {
		t.Errorf("all = %v, want On（已导入项不参与三态）", got)
	}
	if sel.Sessions["imported"] {
		t.Error("已导入的会话不应被全选写入")
	}
}

// TestImportProjectResolver 验证会话归属解析：
// 已登记项目按路径命中、内部工作区归兜底项目、其余按源目录新建项目。
func TestImportProjectResolver(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{
		{ID: "known", Name: "known", Path: "/tmp/known/"},
	}
	resolve := app.importProjectResolver()

	if id := resolve("/tmp/known"); id != "known" {
		t.Errorf("known project = %q, want known（尾斜杠应归一化）", id)
	}
	if app.GetProject(importedSessionsProject) != nil {
		t.Error("命真实项目时不得预先登记兜底项目（旧实现会留下空壳项目）")
	}
	if id := resolve("/home/u/.zcode/workspace/default"); id != importedSessionsProject {
		t.Errorf("internal workspace = %q, want %q", id, importedSessionsProject)
	}
	if app.GetProject(importedSessionsProject) == nil {
		t.Error("命中内部工作区时必须登记兜底项目，否则侧栏看不见导入的会话")
	}
	fresh := resolve("/tmp/brand-new")
	if fresh == "" || fresh == importedSessionsProject {
		t.Fatalf("new project id = %q, want 新建项目", fresh)
	}
	if app.GetProject(fresh) == nil {
		t.Error("新建项目必须登记进 app.Projects，否则侧栏看不见导入的会话")
	}
	// 同一路径再次解析必须稳定，不能重复建项目。
	if again := resolve("/tmp/brand-new"); again != fresh {
		t.Errorf("repeat resolve = %q, want %q", again, fresh)
	}
	count := 0
	for _, p := range app.Projects {
		if p.ID == fresh {
			count++
		}
	}
	if count != 1 {
		t.Errorf("同一源路径登记了 %d 个项目，want 1", count)
	}
}

// TestEnsureImportFallbackProject 验证兜底项目真的会被登记（阶段一的漏登记缺陷）。
func TestEnsureImportFallbackProject(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.ensureImportFallbackProject()
	if app.GetProject(importedSessionsProject) == nil {
		t.Fatal("fallback project must be registered")
	}
	app.ensureImportFallbackProject()
	n := 0
	for _, p := range app.Projects {
		if p.ID == importedSessionsProject {
			n++
		}
	}
	if n != 1 {
		t.Errorf("fallback project registered %d times, want 1", n)
	}
}

// TestPruneEmptyImportFallbackProject 验证历史遗留的空兜底项目被清理，
// 而名下确实有会话的兜底项目保持不动。
func TestPruneEmptyImportFallbackProject(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	defer config.SetCustomAppHome(prev)

	store, err := session.NewSqliteSessionStore(filepath.Join(home, "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	newApp := func() *ChatApp {
		app := NewChatApp(nil, store, nil, nil)
		app.SessionStore = store
		app.Projects = []*ProjectItem{{
			ID: importedSessionsProject, Name: "已导入的 ZCode 会话", Path: ".",
		}}
		return app
	}

	empty := newApp()
	empty.pruneEmptyImportFallbackProject()
	if empty.GetProject(importedSessionsProject) != nil {
		t.Fatal("没有会话的兜底项目应被清理")
	}

	// 兜底项目名下真有会话时不能动：那是导入的内部工作区会话。
	if _, err := store.CreateSessionWithProject(
		"/home/u/.zcode/workspace/default", "内部任务", importedSessionsProject, ""); err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	kept := newApp()
	kept.pruneEmptyImportFallbackProject()
	if kept.GetProject(importedSessionsProject) == nil {
		t.Fatal("有会话的兜底项目不能被清理")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
