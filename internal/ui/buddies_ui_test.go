package ui

// 伙伴侧栏的渲染与导航验收：分区可见、点击打开主会话、+ 打开创建弹窗。

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	agentservice "zcode-go/internal/agent/service"
	"zcode-go/internal/buddy"
	"zcode-go/internal/config"
	"zcode-go/internal/session"
)

func TestSidebarBuddySectionOpensCanonicalSession(t *testing.T) {
	dir := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	sessions, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	ws := filepath.Join(dir, "buddy-workspace")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	canonical, err := sessions.CreateSessionWithProject(ws, "小满", "", "")
	if err != nil {
		t.Fatalf("canonical: %v", err)
	}

	bstore, err := buddy.OpenStore(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatalf("buddy store: %v", err)
	}
	t.Cleanup(func() { _ = bstore.Close() })
	ctx := context.Background()
	if err := bstore.CreateProfile(ctx, &buddy.Profile{
		ID: "buddy_ui", DisplayName: "小满", Description: "Review a pull request",
		Avatar: "agent:12:1", Status: buddy.StatusActive,
	}); err != nil {
		t.Fatalf("profile: %v", err)
	}
	if err := bstore.LinkSession(ctx, &buddy.Link{
		BuddyID: "buddy_ui", SessionID: canonical.ID, Role: buddy.RoleCanonical,
	}); err != nil {
		t.Fatalf("link: %v", err)
	}

	bsvc, err := buddy.NewService(buddy.Config{
		Store:    bstore,
		Sessions: sessions,
		Agent:    agentservice.New(agentservice.Deps{Store: sessions}),
	})
	if err != nil {
		t.Fatalf("buddy service: %v", err)
	}

	app := NewChatApp(nil, sessions, nil, nil)
	app.BuddyService = bsvc
	app.ReloadBuddies()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("伙伴") {
		t.Fatalf("missing buddy section, texts=%v", tt.Texts())
	}
	if !tt.HasText("小满") {
		t.Fatalf("missing buddy name, texts=%v", tt.Texts())
	}
	if !tt.HasText("Review a pull request") {
		t.Fatalf("buddy card should show its description as the second line, texts=%v", tt.Texts())
	}
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_buddy_card_dark.png"), tt.Image())
	app.SelectSession(canonical.ID)
	selected := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	selected.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_buddy_card_selected.png"), selected.Image())
	light := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{})
	light.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_buddy_card_light.png"), light.Image())
	// 主会话只出现在「伙伴」区，不在任务列表里重复一份。
	nameCount := 0
	for _, text := range tt.Texts() {
		if text == "小满" {
			nameCount++
		}
	}
	if nameCount != 1 {
		t.Fatalf("buddy canonical session should appear once, got %d: %v", nameCount, tt.Texts())
	}

	// 点击伙伴行应打开它的主会话。
	if err := tt.Click("伙伴 小满"); err != nil {
		t.Fatalf("click buddy row: %v", err)
	}
	tt.Frame()
	if app.CurrentSession == nil || app.CurrentSession.ID != canonical.ID {
		t.Fatalf("buddy row should open canonical session, got %+v", app.CurrentSession)
	}

	// 「+」只在悬停分区标题时出现：先把指针移到「伙伴」标题上。
	if rect, ok := tt.Find("伙伴"); ok {
		tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		tt.Frame()
		tt.Frame()
	}
	if err := tt.Click("新建伙伴"); err != nil {
		t.Fatalf("click create buddy: %v", err)
	}
	tt.Frame()
	if !app.CreateBuddyModalOpen {
		t.Fatal("create buddy modal should be open")
	}
}
