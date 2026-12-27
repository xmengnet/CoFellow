package browser

import (
	"context"
	"testing"
	"time"
)

// Manager 必须按名字复用会话，不同名字互相隔离。
func TestManager_SessionIsolation(t *testing.T) {
	m := NewManager(context.Background())
	defer m.Close()

	a := m.Session("a", LaunchOptions{})
	b := m.Session("b", LaunchOptions{})
	if a == b {
		t.Fatal("不同会话名必须返回不同 Session")
	}
	if a.Name() != "a" || b.Name() != "b" {
		t.Fatalf("会话名错误：%q %q", a.Name(), b.Name())
	}
	if again := m.Session("a", LaunchOptions{}); again != a {
		t.Fatal("同名会话必须复用同一个 Session")
	}
	if got := len(m.List()); got != 2 {
		t.Fatalf("List() = %d 个会话，want 2", got)
	}
}

// CloseSession 必须移除会话；Close 必须清空全部。
func TestManager_CloseSession(t *testing.T) {
	m := NewManager(context.Background())
	m.Session("a", LaunchOptions{})
	m.Session("b", LaunchOptions{})
	m.CloseSession("a")
	if m.Get("a") != nil {
		t.Fatal("CloseSession 后会话必须被移除")
	}
	if m.Get("b") == nil {
		t.Fatal("CloseSession 不应影响其它会话")
	}
	m.Close()
	if len(m.List()) != 0 {
		t.Fatal("Close 后必须清空全部会话")
	}
}

// 默认会话目录与其它会话目录必须不同（隔离 cookies/storage）。
func TestManager_ProfileIsolation(t *testing.T) {
	m := NewManager(context.Background())
	defer m.Close()
	def := m.Session("default", LaunchOptions{})
	work := m.Session("work", LaunchOptions{})
	if def.opts.ProfileDir == work.opts.ProfileDir {
		t.Fatalf("不同会话的 profile 目录不能相同：%q", def.opts.ProfileDir)
	}
}

// 空闲回收只对 headless 生效；可见窗口不能被计时器关掉。
func TestSession_IdleReclaimOnlyHeadless(t *testing.T) {
	s := NewSession("t", LaunchOptions{})
	s.SetIdleTimeout(10 * time.Millisecond)
	// 未启动时 scheduleIdleLocked 不应排计时器。
	s.mu.Lock()
	s.scheduleIdleLocked()
	if s.idleTimer != nil {
		t.Fatal("未启动的会话不应排空闲计时器")
	}
	s.mu.Unlock()

	// 模拟 headless 已启动：排计时器后到期应清空句柄。
	s.mu.Lock()
	s.tabCtx = context.Background()
	s.headless = true
	s.scheduleIdleLocked()
	s.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	s.mu.Lock()
	closed := s.tabCtx == nil
	s.mu.Unlock()
	if !closed {
		t.Fatal("headless 会话空闲超时后必须关闭")
	}
}

// 可见窗口不自动回收。
func TestSession_IdleReclaimSkipsHeaded(t *testing.T) {
	s := NewSession("t", LaunchOptions{Headed: true})
	s.SetIdleTimeout(10 * time.Millisecond)
	s.mu.Lock()
	s.tabCtx = context.Background()
	s.headless = false
	s.scheduleIdleLocked()
	hasTimer := s.idleTimer != nil
	s.mu.Unlock()
	if hasTimer {
		t.Fatal("可见窗口不应排空闲计时器")
	}
}

// 未启动/未导航时会话没有 target ID；rememberTarget 只接受有效 ID。
func TestSession_TargetID(t *testing.T) {
	s := NewSession("t", LaunchOptions{})
	if s.TargetID() != "" {
		t.Fatalf("未启动时 TargetID = %q，want 空串", s.TargetID())
	}
	s.mu.Lock()
	s.targetID = "abc"
	s.mu.Unlock()
	if s.TargetID() != "abc" {
		t.Fatalf("TargetID = %q，want abc", s.TargetID())
	}
}

// 非法启动参数必须在启动入口被拒绝：config.json / 工具参数 / CLI
// 三条路径都可能带 launchArgs，任何一条漏校验都会绕过安全边界。
func TestSession_RejectsDangerousLaunchArgs(t *testing.T) {
	s := NewSession("t", LaunchOptions{LaunchArgs: []string{"--no-sandbox"}})
	if _, err := s.Open(context.Background(), "http://127.0.0.1:1/"); err == nil {
		t.Fatal("--no-sandbox 必须在启动前被拒绝")
	}
}
