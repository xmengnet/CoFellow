package ui

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/session"
)

// TestMaybeStartSessionTitleGeneration 验证首轮触发链：长输入 → 模型标题 →
// 保留项目前缀 → CAS 写回存储并刷新当前会话；短输入不触发。
func TestMaybeStartSessionTitleGeneration(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.TitleGenerationEnabled = true

	sess, err := store.CreateSessionWithProject("/tmp/ws", "Proj · 帮我看看登录流程", "proj", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	app.CurrentSession = sess

	// 替换生成桩：不发起真实网络请求。
	prev := titleGenerator
	var calls atomic.Int32
	titleGenerator = func(_, _, _, seed string) string {
		calls.Add(1)
		if !strings.Contains(seed, "登录流程") {
			t.Errorf("seed = %q, want original prompt", seed)
		}
		return "修复登录验证码流程"
	}
	t.Cleanup(func() { titleGenerator = prev })

	app.maybeStartSessionTitleGeneration(sess, "帮我看看登录流程里的验证码问题", "Proj · ")

	const wantTitle = "Proj · 修复登录验证码流程"
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		currentTitle := ""
		if app.CurrentSession != nil {
			currentTitle = app.CurrentSession.Title
		}
		app.mu.Unlock()
		if currentTitle == wantTitle {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.Title != wantTitle {
		t.Fatalf("persisted title = %q, want generated title with prefix", loaded.Title)
	}
	if loaded.TitleSource != session.TitleSourceGenerated {
		t.Fatalf("TitleSource = %q, want generated", loaded.TitleSource)
	}
	app.mu.Lock()
	currentTitle := ""
	if app.CurrentSession != nil {
		currentTitle = app.CurrentSession.Title
	}
	app.mu.Unlock()
	if currentTitle != wantTitle {
		t.Fatalf("current session title = %q, want refreshed to generated title", currentTitle)
	}

	// 短输入：不触发模型调用。
	before := calls.Load()
	app.maybeStartSessionTitleGeneration(sess, "看看这个", "")
	time.Sleep(30 * time.Millisecond)
	if calls.Load() != before {
		t.Fatalf("short seed must not trigger title generation")
	}
}

// TestMaybeStartSessionTitleGenerationRespectsRename 验证用户已重命名时不写回。
func TestMaybeStartSessionTitleGenerationRespectsRename(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.TitleGenerationEnabled = true

	sess, err := store.CreateSessionWithProject("/tmp/ws", "检查登录流程", "proj", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	if err := store.RenameSession(sess.ID, "我自己的标题"); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}

	prev := titleGenerator
	titleGenerator = func(_, _, _, _ string) string { return "模型标题" }
	t.Cleanup(func() { titleGenerator = prev })

	app.maybeStartSessionTitleGeneration(sess, "帮我看看登录流程和验证码", "")
	time.Sleep(50 * time.Millisecond)

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.Title != "我自己的标题" {
		t.Fatalf("renamed title was overwritten: %q", loaded.Title)
	}
}
