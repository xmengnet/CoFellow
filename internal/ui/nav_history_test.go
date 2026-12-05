package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// newNavTestApp 构造一个带真实会话存储的 ChatApp，返回两个已落盘会话。
func newNavTestApp(t *testing.T) (*ChatApp, *session.Session, *session.Session) {
	t.Helper()

	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	s1, err := store.CreateSession(".", "会话 A")
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	s2, err := store.CreateSession(".", "会话 B")
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}
	// 明确时间顺序：启动时应加载 B。
	s1.UpdatedAt = time.Now().Add(-time.Hour)
	s2.UpdatedAt = time.Now()
	if err := store.SaveSession(s1); err != nil {
		t.Fatalf("SaveSession A: %v", err)
	}
	if err := store.SaveSession(s2); err != nil {
		t.Fatalf("SaveSession B: %v", err)
	}
	return NewChatApp(nil, store, nil, nil), s1, s2
}

// TestNavigationHistoryBackForward 验证会话切换可以被前进/后退恢复，
// 且从历史中间发起新导航会截断前进历史。
func TestNavigationHistoryBackForward(t *testing.T) {
	app, s1, s2 := newNavTestApp(t)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	initialID := ""
	if app.CurrentSession != nil {
		initialID = app.CurrentSession.ID
	}
	if app.canGoBack() {
		t.Fatalf("back must be disabled on first frame")
	}
	if app.canGoForward() {
		t.Fatalf("forward must be disabled on first frame")
	}

	app.SelectSession(s1.ID)
	tt.Frame()
	app.SelectSession(s2.ID)
	tt.Frame()
	if !app.canGoBack() {
		t.Fatalf("expected back to become available after session switches")
	}

	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	tt.Frame()
	if app.CurrentSession == nil || app.CurrentSession.ID != s1.ID {
		t.Fatalf("back should restore session A, got %+v", app.CurrentSession)
	}

	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back again: %v", err)
	}
	tt.Frame()
	if initialID != "" {
		if app.CurrentSession == nil || app.CurrentSession.ID != initialID {
			t.Fatalf("second back should restore startup session %q, got %+v", initialID, app.CurrentSession)
		}
	} else {
		if !app.Draft || app.CurrentSession != nil {
			t.Fatalf("second back should restore startup draft state, got draft=%v session=%+v", app.Draft, app.CurrentSession)
		}
	}
	if app.canGoBack() {
		t.Fatalf("back must be disabled at history start")
	}

	if err := tt.Click("Forward"); err != nil {
		t.Fatalf("click Forward: %v", err)
	}
	tt.Frame()
	if app.CurrentSession == nil || app.CurrentSession.ID != s1.ID {
		t.Fatalf("forward should restore session A, got %+v", app.CurrentSession)
	}

	// 从历史中间切到 B：A 之后的前进历史应被丢弃。
	app.SelectSession(s2.ID)
	tt.Frame()
	if app.canGoForward() {
		t.Fatalf("new navigation must truncate forward history")
	}
}

// TestNavigationHistoryTabSwitch 验证视图 tab 也属于导航历史。
func TestNavigationHistoryTabSwitch(t *testing.T) {
	app, s1, _ := newNavTestApp(t)
	app.SelectSession(s1.ID)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	app.ActiveTab = 1
	tt.Frame()
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 0 {
		t.Fatalf("back should restore chat tab, got %d", app.ActiveTab)
	}

	if err := tt.Click("Forward"); err != nil {
		t.Fatalf("click Forward: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 1 {
		t.Fatalf("forward should restore automations tab, got %d", app.ActiveTab)
	}
}

// TestNavigationHistoryReplacesConsumedDraft 验证草稿提交成会话后，
// 历史栈顶被替换成会话，后退回到上一个会话而不是空草稿。
func TestNavigationHistoryReplacesConsumedDraft(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	s1, err := store.CreateSession(".", "起始会话")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	// 启动默认进入草稿态；先选中起始会话，再新建任务切入草稿
	app.SelectSession(s1.ID)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	app.SelectSession(s1.ID)
	tt.Frame()

	app.NewTask()
	tt.Frame()
	if !app.Draft {
		t.Fatalf("expected draft after NewTask")
	}
	if n := len(app.navHistory); n != 2 || !app.navHistory[n-1].Draft {
		t.Fatalf("expected draft at top of history, got %+v", app.navHistory)
	}

	// 模拟首条 Prompt 提交：草稿落盘成会话。
	app.ensureSessionForSubmitContent(types.ModelMessageContent{IsText: true, Text: "你好"}, "你好")
	if app.CurrentSession == nil {
		t.Fatalf("expected session created from draft")
	}
	newID := app.CurrentSession.ID
	tt.Frame()

	if n := len(app.navHistory); n != 2 {
		t.Fatalf("draft route should be replaced, not appended: %+v", app.navHistory)
	}
	if top := app.navHistory[len(app.navHistory)-1]; top.Draft || top.SessionID != newID {
		t.Fatalf("top route should be the new session, got %+v", top)
	}

	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	tt.Frame()
	if app.CurrentSession == nil || app.CurrentSession.ID != s1.ID {
		t.Fatalf("back should restore the previous session, got draft=%v session=%+v", app.Draft, app.CurrentSession)
	}
}

// TestDraftContextHeaderHiddenForStandaloneTask 验证独立任务不展示项目名与 Git 信息，
// 项目内任务仍然展示。
func TestDraftContextHeaderHiddenForStandaloneTask(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	// 独立任务：即使工作区是真实 Git 仓库，也不应展示项目/Git chip。
	app.NewTask()
	app.DraftWorkspacePath = "/tmp/standalone-task-xyz"
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if tt.HasText("Git 分支") || tt.HasText("未初始化 Git") {
		t.Fatalf("standalone task must not render git context chips")
	}
	if tt.HasText("standalone-task-xyz") {
		t.Fatalf("standalone task must not render workspace name as project")
	}

	// 项目任务：构造一个带 .git/HEAD 的工作区，context header 应恢复。
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}
	app.NewTaskWithProject("ZCode", "ZCode", repo)
	tt.Frame()
	if !tt.HasText("ZCode") {
		t.Fatalf("project draft should render project name")
	}
	if !tt.HasText("Git 分支") || !tt.HasText("main") {
		t.Fatalf("project draft should render git branch, got texts=%v", tt.Texts())
	}
}

// TestBuddyCanonicalHidesContextHeader 验证伙伴主会话不展示项目/Git 上下文条。
//
// 伙伴的 workspace 是它自己的 Home 区，Service 会自动建一个 proj_<id> 项目
// 并绑定到主会话；若不做特判，输入框上方就会出现「项目 chip + 未初始化 Git」，
// 看起来像让用户在这里挑项目（2026-12-05 用户报的缺陷）。
func TestBuddyCanonicalHidesContextHeader(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{
		ID:            "sess_buddy_canonical",
		Title:         "小O",
		ProjectID:     "proj_buddy_1",
		WorkspacePath: "/tmp/buddy-home-xyz",
	}
	// 模拟侧栏投影：当前会话是某个伙伴的主会话。
	app.Buddies = []*buddy.Profile{{
		ID:                 "buddy_1",
		DisplayName:        "小O",
		CanonicalSessionID: "sess_buddy_canonical",
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if tt.HasText("未初始化 Git") || tt.HasText("Git 分支") {
		t.Fatalf("buddy canonical session must not render git context chips, texts=%v", tt.Texts())
	}
	if tt.HasText("buddy-home-xyz") {
		t.Fatalf("buddy canonical session must not render its home as a project")
	}
}

// TestStandaloneEmptySessionHidesContextHeader 验证不属于项目的空会话
// 走居中草稿布局时同样不展示项目/Git 信息。
func TestStandaloneEmptySessionHidesContextHeader(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	sess, err := store.CreateSession("/tmp/standalone-empty-xyz", "独立空任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.CurrentSession = sess
	app.Messages = nil
	app.Draft = false

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if tt.HasText("Git 分支") || tt.HasText("未初始化 Git") {
		t.Fatalf("standalone empty session must not render git context chips")
	}
	if tt.HasText("standalone-empty-xyz") {
		t.Fatalf("standalone empty session must not render workspace name as project")
	}
}

// TestDetailsPopoverStandaloneName 验证独立任务在状态胶囊行所在区域
// 不拿目录名冒充项目名（原详情浮层的项目名规则延续到会话标题展示）。
func TestDetailsPopoverStandaloneName(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{
		ID:            "sess_standalone",
		Title:         "独立任务",
		WorkspacePath: "/tmp/standalone-details-xyz",
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if tt.HasText("standalone-details-xyz") {
		t.Fatalf("standalone session must not show workspace basename as project name")
	}
}
