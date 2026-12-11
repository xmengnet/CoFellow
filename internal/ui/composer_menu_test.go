package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/session"
)

func TestMentionCandidatesIncludeFolders(t *testing.T) {
	withTempHome(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root

	app.MentionMenuQuery = ""
	candidates := app.mentionCandidates()
	var sawFolder, sawFile bool
	for _, candidate := range candidates {
		if candidate.Path == "src" && candidate.IsDir {
			sawFolder = true
		}
		if candidate.Path == "src/main.go" && !candidate.IsDir {
			sawFile = true
		}
	}
	if !sawFolder || !sawFile {
		t.Fatalf("expected folder and file candidates, got %+v", candidates)
	}

	app.MentionMenuQuery = "src"
	candidates = app.mentionCandidates()
	if len(candidates) == 0 || candidates[0].Path != "src" || !candidates[0].IsDir {
		t.Fatalf("folder should rank first for src, got %+v", candidates)
	}
}

func TestMentionMenuSelectionInsertsFolderSlash(t *testing.T) {
	withTempHome(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "ui", "view.go"), []byte("package ui"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root
	app.Input = "@src"
	app.composerCaret = 4
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu should open")
	}
	if !app.applyMentionCandidate() {
		t.Fatal("apply mention candidate failed")
	}
	if app.Input != "@src/ " {
		t.Fatalf("folder mention = %q, want %q", app.Input, "@src/ ")
	}
}

func TestSlashMenuSectionsGroupCommandsAndSkills(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "review", Description: "代码审查", Path: "/tmp/review/SKILL.md"}}
	}
	sections := app.slashMenuSections()
	if len(sections) != 2 {
		t.Fatalf("sections = %+v, want commands and skills", sections)
	}
	if sections[0].Title != "命令" || len(sections[0].Items) == 0 {
		t.Fatalf("commands section = %+v", sections[0])
	}
	if sections[1].Title != "技能" || len(sections[1].Items) != 1 || sections[1].Items[0].ID != "slash:review" {
		t.Fatalf("skills section = %+v", sections[1])
	}
}

func TestSkillMenuSelectionInsertsDollarAndExpands(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "review", Description: "代码审查", Path: "/tmp/review/SKILL.md", Content: "# review"}}
	}
	app.Input = "$rev"
	app.composerCaret = 4
	app.refreshComposerMenus()
	if !app.SkillMenuOpen {
		t.Fatal("skill menu should open for $")
	}
	if !app.applySkillCandidate() {
		t.Fatal("apply skill candidate failed")
	}
	if app.Input != "$review " {
		t.Fatalf("skill insertion = %q, want %q", app.Input, "$review ")
	}

	handled, expanded := app.resolveSlashPrompt("$review check auth")
	if !handled || !strings.Contains(expanded, "Load and execute skill") || !strings.Contains(expanded, "# review") {
		t.Fatalf("$ skill expansion handled=%v expanded=%q", handled, expanded)
	}
}

func TestSessionCandidatesFilterAndExcludeCurrent(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	older, err := store.CreateSession(t.TempDir(), "Alpha task")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	newer, err := store.CreateSession(t.TempDir(), "Beta task")
	if err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SessionMenuQuery = ""
	candidates := app.sessionCandidates()
	if len(candidates) != 2 {
		t.Fatalf("session candidates = %+v, want 2", candidates)
	}
	if candidates[0].ID != newer.ID || candidates[1].ID != older.ID {
		t.Fatalf("sessions should be newest first: %+v", candidates)
	}

	app.CurrentSession = newer
	app.sessionMentionCache = nil
	candidates = app.sessionCandidates()
	if len(candidates) != 1 || candidates[0].ID != older.ID {
		t.Fatalf("current session should be excluded: %+v", candidates)
	}

	app.SessionMenuQuery = "alpha"
	candidates = app.sessionCandidates()
	if len(candidates) != 1 || candidates[0].ID != older.ID {
		t.Fatalf("query should match title: %+v", candidates)
	}
}

func TestSessionMenuSelectionInsertsReference(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateSession(t.TempDir(), "参考会话")
	if err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.Input = "#"
	app.composerCaret = 1
	app.refreshComposerMenus()
	if !app.SessionMenuOpen {
		t.Fatal("session menu should open for #")
	}
	if !app.applySessionCandidate() {
		t.Fatal("apply session candidate failed")
	}
	if app.Input != "#"+created.ID+" " {
		t.Fatalf("session insertion = %q, want #%s", app.Input, created.ID)
	}
}

func TestSlashAppCommandSelectionExecutesWithoutInserting(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Input = "/model"
	app.composerCaret = 6
	app.refreshComposerMenus()
	if !app.SlashMenuOpen {
		t.Fatal("slash menu should open")
	}
	if !app.applySlashCandidate() {
		t.Fatal("apply slash candidate failed")
	}
	if app.Input != "" {
		t.Fatalf("app command should not stay in input: %q", app.Input)
	}
	if !app.ModelMenuOpen {
		t.Fatal("app command should execute the model menu action")
	}
}

// TestComposerMentionMenuFolderSnapshot 写出 @ 面板（文件与文件夹分组）快照。
func TestComposerMentionMenuFolderSnapshot(t *testing.T) {
	withTempHome(t)
	root := t.TempDir()
	for _, dir := range []string{"src/ui", "docs"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"README.md", "src/main.go", "src/ui/view.go", "docs/guide.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("@")
	tt.Frame()
	tt.Frame()
	if !app.MentionMenuOpen {
		t.Fatalf("mention menu did not open; input=%q caret=%d", app.Input, app.composerCaret)
	}
	savePNG(t, "/tmp/cofellow-mention-folder.png", tt.Image())
}

// TestComposerSkillMenuSnapshot 写出 $ 技能面板快照。
func TestComposerSkillMenuSnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{Name: "review", Description: "审查当前改动", Path: "/tmp/review/SKILL.md"},
			{Name: "release", Description: "生成发布说明", Path: "/tmp/release/SKILL.md"},
		}
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("$")
	tt.Frame()
	tt.Frame()
	if !app.SkillMenuOpen {
		t.Fatalf("skill menu did not open; input=%q caret=%d", app.Input, app.composerCaret)
	}
	savePNG(t, "/tmp/cofellow-skill-menu.png", tt.Image())
}

// TestBuddyCanonicalHidesAndBlocksNewTask 验证伙伴主会话里的 /new：
// 菜单不展示，手输也拒绝；普通会话不受影响。
func TestBuddyCanonicalHidesAndBlocksNewTask(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_buddy", WorkspacePath: t.TempDir()}
	app.Draft = false
	app.Buddies = []*buddy.Profile{{
		ID:                 "buddy_test",
		DisplayName:        "小满",
		CanonicalSessionID: "sess_buddy",
	}}

	for _, c := range app.slashCandidatesFor("", false) {
		if c.Name == "new" {
			t.Fatal("/new should be hidden in buddy canonical session")
		}
	}
	if handled, _ := app.resolveSlashPrompt("/new"); !handled {
		t.Fatal("/new should be handled")
	}
	if app.Draft || app.CurrentSession == nil || app.CurrentSession.ID != "sess_buddy" {
		t.Fatalf("/new must not leave buddy session: draft=%v session=%+v", app.Draft, app.CurrentSession)
	}

	// 普通任务仍可 /new。
	app.CurrentSession = &session.Session{ID: "sess_normal", WorkspacePath: t.TempDir()}
	app.Draft = false
	found := false
	for _, c := range app.slashCandidatesFor("", false) {
		if c.Name == "new" {
			found = true
		}
	}
	if !found {
		t.Fatal("/new should remain for normal sessions")
	}
	if handled, _ := app.resolveSlashPrompt("/new"); !handled || !app.Draft {
		t.Fatal("/new should enter draft for normal sessions")
	}
}

// TestSlashNewAppCommandCreatesDraft 验证 /new 选中即执行：清空输入并进入新任务草稿。
func TestSlashNewAppCommandCreatesDraft(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Input = "/new"
	app.composerCaret = 4
	app.refreshComposerMenus()
	if !app.SlashMenuOpen {
		t.Fatal("slash menu should open")
	}
	if !app.applySlashCandidate() {
		t.Fatal("apply /new failed")
	}
	if app.Input != "" {
		t.Fatalf("/new should clear the token, got %q", app.Input)
	}
	if !app.Draft {
		t.Fatal("/new should enter a new task draft")
	}
}

// TestMentionSessionsScopeToCurrentWorkspace：@ 面板的「对话」分组只列当前
// 工作区的会话（对齐原版 @ 的 current-workspace 口径），跨工作区留给 #。
func TestMentionSessionsScopeToCurrentWorkspace(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	same, err := store.CreateSession(root, "同工作区任务")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSession(t.TempDir(), "别的项目任务"); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root
	app.MentionMenuQuery = ""

	sessions := app.mentionSessionCandidates()
	if len(sessions) != 1 || sessions[0].ID != same.ID {
		t.Fatalf("@ sessions = %+v, want only %s", sessions, same.ID)
	}
	// # 面板不受工作区限制（原版 # 是 same-authority 范围）。
	if all := app.sessionCandidates(); len(all) != 2 {
		t.Fatalf("# session candidates = %+v, want 2", all)
	}
}

// TestMentionMenuSelectionInsertsSessionReference：在 @ 里选中会话插入
// canonical `#sess_…`，与 # 面板一致，发送侧才知道这是会话引用。
func TestMentionMenuSelectionInsertsSessionReference(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	created, err := store.CreateSession(root, "参考会话")
	if err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root
	app.Input = "@"
	app.composerCaret = 1
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu should open")
	}
	if !app.applyMentionCandidate() {
		t.Fatal("apply mention session candidate failed")
	}
	if app.Input != "#"+created.ID+" " {
		t.Fatalf("session mention insertion = %q, want #%s", app.Input, created.ID)
	}
}

// TestMentionMenuSectionsPutFilesBeforeSessions：@ 的分组顺序对齐原版
// CONTEXT_GROUP_ORDER：文件与文件夹在前，对话在后。
func TestMentionMenuSectionsPutFilesBeforeSessions(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if _, err := store.CreateSession(root, "参考会话"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root
	app.MentionMenuQuery = ""

	sections := app.mentionMenuSections()
	if len(sections) != 2 {
		t.Fatalf("sections = %+v, want files and sessions", sections)
	}
	if sections[0].Title != "文件与文件夹" || len(sections[0].Items) == 0 {
		t.Fatalf("files section = %+v", sections[0])
	}
	if sections[1].Title != "对话" || len(sections[1].Items) != 1 {
		t.Fatalf("sessions section = %+v", sections[1])
	}
	if app.composerMenuCount("mention") != 2 {
		t.Fatalf("mention count = %d, want files+sessions", app.composerMenuCount("mention"))
	}
}
