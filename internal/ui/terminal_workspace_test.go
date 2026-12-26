package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/session"
)

func testTerminalSession(id, ws string) *session.Session {
	return &session.Session{ID: id, WorkspacePath: ws}
}

func TestTerminalWorkspace_SwitchProjectDoesNotLeakTerminals(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(root, "projA")
	wsB := filepath.Join(root, "projB")

	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.CurrentSession = testTerminalSession("s1", wsA)
	app.Draft = false
	app.mu.Lock()
	tabA := &TerminalTab{ID: "term-a1", Title: "projA"}
	app.Terminals = []*TerminalTab{tabA}
	app.ActiveTerminalID = tabA.ID
	app.TerminalDrawerOpen = true
	app.syncTerminalWorkspaceLocked()
	app.mu.Unlock()

	// 切到另一个项目的会话：不能看到 projA 的终端，抽屉也不应带过来。
	app.CurrentSession = testTerminalSession("s2", wsB)
	app.Draft = false
	app.syncTerminalWorkspace()
	if len(app.Terminals) != 0 {
		t.Fatalf("expected no terminals in projB, got %d", len(app.Terminals))
	}
	if app.TerminalDrawerOpen {
		t.Errorf("drawer open state must not leak from projA to projB")
	}

	// 切回 projA：恢复原来的终端标签与抽屉展开态。
	app.CurrentSession = testTerminalSession("s3", wsA)
	app.Draft = false
	app.syncTerminalWorkspace()
	if len(app.Terminals) != 1 || app.Terminals[0].ID != tabA.ID {
		t.Fatalf("expected projA terminal restored, got %+v", app.Terminals)
	}
	if !app.TerminalDrawerOpen || app.ActiveTerminalID != tabA.ID {
		t.Errorf("projA drawer state not restored: open=%v active=%q", app.TerminalDrawerOpen, app.ActiveTerminalID)
	}
}

func TestTerminalWorkspace_SameWorkspaceSharesAcrossSessions(t *testing.T) {
	ws := t.TempDir()
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.CurrentSession = testTerminalSession("s1", ws)
	app.Draft = false
	app.mu.Lock()
	app.Terminals = []*TerminalTab{{ID: "term-1", Title: "shared"}}
	app.ActiveTerminalID = "term-1"
	app.TerminalDrawerOpen = true
	app.mu.Unlock()

	// 同项目的另一个会话：共享同一批终端标签与抽屉状态。
	app.CurrentSession = testTerminalSession("s2", ws)
	app.Draft = false
	app.syncTerminalWorkspace()
	if len(app.Terminals) != 1 || !app.TerminalDrawerOpen {
		t.Fatalf("same-workspace session should share terminals, got len=%d open=%v", len(app.Terminals), app.TerminalDrawerOpen)
	}
}

func TestTerminalWorkspace_DraftUsesDraftWorkspacePath(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(root, "projA")
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	// 无当前会话的草稿态：终端归属到 DraftWorkspacePath 而不是 "."（当前进程目录）。
	app.DraftWorkspacePath = wsA
	app.mu.Lock()
	app.Terminals = []*TerminalTab{{ID: "term-draft", Title: "draft"}}
	app.ActiveTerminalID = "term-draft"
	app.TerminalDrawerOpen = true
	app.mu.Unlock()
	app.syncTerminalWorkspace()

	if got := app.terminalWorkdir(); got != wsA {
		t.Errorf("draft terminalWorkdir = %q, want %q", got, wsA)
	}

	// 草稿转正到同一工作区：key 不变，终端不丢。
	app.CurrentSession = testTerminalSession("s_new", wsA)
	app.Draft = false
	app.syncTerminalWorkspace()
	if len(app.Terminals) != 1 || app.Terminals[0].ID != "term-draft" {
		t.Fatalf("draft terminal lost on promotion: %+v", app.Terminals)
	}

	// 切到一个没有草稿归属的新任务草稿：不带走 projA 的终端。
	app.CurrentSession = nil
	app.DraftWorkspacePath = ""
	app.DraftProjectID = ""
	app.syncTerminalWorkspace()
	if len(app.Terminals) != 0 || app.TerminalDrawerOpen {
		t.Fatalf("fresh draft must not inherit projA terminals")
	}
}

func TestTerminalWorkspace_StopExitedTerminalFromInactiveWorkspace(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(root, "projA")
	wsB := filepath.Join(root, "projB")
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.CurrentSession = testTerminalSession("s1", wsA)
	app.Draft = false
	app.mu.Lock()
	app.Terminals = []*TerminalTab{{ID: "term-a1", Title: "a1"}, {ID: "term-a2", Title: "a2"}}
	app.ActiveTerminalID = "term-a1"
	app.TerminalDrawerOpen = true
	app.mu.Unlock()
	app.syncTerminalWorkspace()

	// 切到 B 后，A 中隐藏的后台终端退出：只清 A 的快照，不能影响 B。
	app.CurrentSession = testTerminalSession("s2", wsB)
	app.Draft = false
	app.syncTerminalWorkspace()
	app.StopTerminalSession("term-a1")

	app.mu.Lock()
	storedA := app.terminalWorkspaces[app.terminalWorkspaceKeyForPath(wsA)]
	app.mu.Unlock()
	if len(storedA.tabs) != 1 || storedA.tabs[0].ID != "term-a2" {
		t.Errorf("inactive workspace terminal not removed from snapshot: %+v", storedA.tabs)
	}
}

func TestTerminalWorkspace_TerminalIDsDoNotCollideAcrossWorkspaces(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(root, "projA")
	wsB := filepath.Join(root, "projB")
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.CurrentSession = testTerminalSession("s1", wsA)
	app.Draft = false
	app.mu.Lock()
	app.Terminals = []*TerminalTab{{ID: "term-1", Title: "a"}}
	app.mu.Unlock()

	app.CurrentSession = testTerminalSession("s2", wsB)
	app.Draft = false
	app.syncTerminalWorkspace()
	if got := app.nextTerminalID(); got == "term-1" {
		t.Errorf("terminal ID must not collide with hidden workspace tab: %q", got)
	}
}

// TestTerminalWorkspace_RealShellSurvivesProjectSwitch 验证切到别的项目后，
// 原项目的终端 PTY 仍在后台运行，切回来屏幕缓冲原样恢复。
func TestTerminalWorkspace_RealShellSurvivesProjectSwitch(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	root := t.TempDir()
	wsA := filepath.Join(root, "projA")
	wsB := filepath.Join(root, "projB")
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.CurrentSession = testTerminalSession("s1", wsA)
	app.Draft = false
	app.mu.Lock()
	app.TerminalDrawerOpen = true
	app.mu.Unlock()
	tabA := app.StartTerminalSession()
	if tabA == nil {
		t.Fatalf("failed to start shell in projA")
	}
	waitTerminalText(t, tabA, terminalTestTimeout, func(s string) bool {
		return strings.TrimSpace(strings.ReplaceAll(s, "\n", "")) != ""
	})

	// 切到 projB：看不到 A 的终端，新建的是 projB 目录下的终端。
	app.CurrentSession = testTerminalSession("s2", wsB)
	app.Draft = false
	app.syncTerminalWorkspace()
	if app.TerminalDrawerOpen || app.ActiveTerminalSession() != nil {
		t.Fatalf("projB must not show projA terminals")
	}
	app.TerminalDrawerOpen = true
	tabB := app.StartTerminalSession()
	if tabB == nil {
		t.Fatalf("failed to start shell in projB")
	}
	waitTerminalText(t, tabB, terminalTestTimeout, func(s string) bool {
		return strings.TrimSpace(strings.ReplaceAll(s, "\n", "")) != ""
	})

	// 切回 projA：仍是同一个 *TerminalTab（同一 PTY），且继续接受输入。
	app.CurrentSession = testTerminalSession("s3", wsA)
	app.Draft = false
	app.syncTerminalWorkspace()
	if got := app.ActiveTerminalSession(); got != tabA {
		t.Fatalf("expected original projA terminal pointer back, got %v want %v", got, tabA)
	}
	if !app.TerminalDrawerOpen {
		t.Errorf("projA drawer should reopen on switch back")
	}
	tabB.Term.Send([]byte("pwd -P\r"))
	if out := waitTerminalText(t, tabB, terminalTestTimeout, func(s string) bool {
		return strings.Contains(s, "\n"+wsB+"\r\n") || strings.Contains(s, "\n"+wsB+"\n")
	}); !strings.Contains(out, wsB) {
		t.Errorf("projB shell pwd did not report %q:\n%s", wsB, out)
	}
	tabA.Term.Send([]byte("pwd -P\r"))
	if out := waitTerminalText(t, tabA, terminalTestTimeout, func(s string) bool {
		return strings.Contains(s, "\n"+wsA+"\r\n") || strings.Contains(s, "\n"+wsA+"\n")
	}); !strings.Contains(out, wsA) {
		t.Errorf("projA shell pwd did not report %q:\n%s", wsA, out)
	}
	// 切到 projB 期间 A 的 shell 依然活着（未发 exit）。
	tabA.Term.Send([]byte("echo STILL_ALIVE_A\r"))
	waitTerminalText(t, tabA, terminalTestTimeout, func(s string) bool {
		return strings.Contains(s, "STILL_ALIVE_A")
	})
}
