package webapi

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
)

// TestMaybeGenerateSessionTitle 验证 Web/手机首轮触发链：CAS 写回 generated。
func TestMaybeGenerateSessionTitle(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	sess, err := server.store.CreateSessionWithProject("/tmp/ws", "New Web Session", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}

	prev := titleGenerator
	titleGenerator = func(_, _, _, seed string) string {
		if !strings.Contains(seed, "登录流程") {
			t.Errorf("seed = %q, want original prompt", seed)
		}
		return "修复登录验证码流程"
	}
	t.Cleanup(func() { titleGenerator = prev })

	server.maybeGenerateSessionTitle(sess, "帮我看看登录流程里的验证码问题")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		loaded, err := server.store.LoadSession(sess.ID)
		if err != nil {
			t.Fatalf("LoadSession: %v", err)
		}
		if loaded.Title == "修复登录验证码流程" {
			if loaded.TitleSource != session.TitleSourceGenerated {
				t.Fatalf("TitleSource = %q, want generated", loaded.TitleSource)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("title was not generated")
}

// TestMaybeGenerateSessionTitleRespectsCustom 验证用户重命名后不再写回。
func TestMaybeGenerateSessionTitleRespectsCustom(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	sess, err := server.store.CreateSessionWithProject("/tmp/ws", "New Web Session", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	if err := server.store.RenameSession(sess.ID, "我自己的标题"); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}

	prev := titleGenerator
	titleGenerator = func(_, _, _, _ string) string { return "模型标题" }
	t.Cleanup(func() { titleGenerator = prev })

	server.maybeGenerateSessionTitle(sess, "帮我看看登录流程和验证码")
	time.Sleep(50 * time.Millisecond)

	loaded, err := server.store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.Title != "我自己的标题" {
		t.Fatalf("custom title was overwritten: %q", loaded.Title)
	}
}

// TestMaybeGenerateSessionTitleProjectPrefix 验证项目会话保留「项目 · 」前缀。
func TestMaybeGenerateSessionTitleProjectPrefix(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	proj := &project.ProjectItem{Name: "Proj", Path: "/tmp/proj"}
	if err := server.projects.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	sess, err := server.store.CreateSessionWithProject("/tmp/ws", "New Web Session", proj.ID, "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}

	prev := titleGenerator
	titleGenerator = func(_, _, _, _ string) string { return "生成标题" }
	t.Cleanup(func() { titleGenerator = prev })

	server.maybeGenerateSessionTitle(sess, "帮我看看登录流程里的验证码问题")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		loaded, err := server.store.LoadSession(sess.ID)
		if err != nil {
			t.Fatalf("LoadSession: %v", err)
		}
		if loaded.Title == "Proj · 生成标题" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("project prefix title was not generated")
}
