package ui

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件覆盖 parity spec P0-1 §2.7 的 UI 侧验收：
// Broker 必须把 Ask 变成真实用户决策，且在没有应答/取消时把控制权交回执行层。

// newBrokerTestApp 构造一个无头 ChatApp：Dispatcher 直接执行，View 由调用方按需渲染。
func newBrokerTestApp(t *testing.T) *ChatApp {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	return app
}

// waitPendingPermission 轮询等待审批请求被登记（AskPermission 在协程里登记）。
func waitPendingPermission(t *testing.T, app *ChatApp) *PermissionPromptState {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		state := app.PendingPermission
		app.mu.Unlock()
		if state != nil {
			return state
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("审批请求在超时内没有被登记到 ChatApp.PendingPermission")
	return nil
}

// TestAskPermissionBlocksUntilUserAnswers 验证 Broker 阻塞语义与四种按钮的决策映射。
func TestAskPermissionBlocksUntilUserAnswers(t *testing.T) {
	app := newBrokerTestApp(t)

	req := permission.Request{
		ToolName: "write",
		Input:    json.RawMessage(`{"file_path":"/tmp/x.go","content":"package main"}`),
		Meta:     tools.ToolMetadata{Description: "写入文件"},
	}

	type result struct {
		d   permission.Decision
		err error
	}
	done := make(chan result, 1)
	go func() {
		d, err := app.AskPermission(context.Background(), req)
		done <- result{d: d, err: err}
	}()

	waitPendingPermission(t, app)

	// 卡片必须携带可读的工具名与输入摘要。
	app.mu.Lock()
	prompt := app.PendingPermission.prompt
	app.mu.Unlock()
	if prompt.ToolName != "write" {
		t.Fatalf("prompt tool = %q, want write", prompt.ToolName)
	}
	if prompt.Input == "" {
		t.Fatal("prompt input summary should not be empty")
	}

	app.SubmitPermission(permission.Allow, permission.ScopeOnce, "ok", false)

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("AskPermission returned error: %v", r.err)
		}
		if r.d.Kind != permission.Allow || r.d.Scope != permission.ScopeOnce {
			t.Fatalf("decision = %+v, want allow/once", r.d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskPermission 没有在用户应答后返回")
	}

	// 决策提交后必须清空等待态，否则弹窗会一直挂着。
	app.mu.Lock()
	remaining := app.PendingPermission
	app.mu.Unlock()
	if remaining != nil {
		t.Fatal("SubmitPermission 之后 PendingPermission 应为 nil")
	}
}

// TestAskPermissionDenyCarriesReason 验证拒绝原因会回传给内核（模型可读到拒绝理由）。
func TestAskPermissionDenyCarriesReason(t *testing.T) {
	app := newBrokerTestApp(t)

	done := make(chan permission.Decision, 1)
	go func() {
		d, err := app.AskPermission(context.Background(), permission.Request{
			ToolName: "bash",
			Input:    json.RawMessage(`{"command":"npm install"}`),
		})
		if err != nil {
			done <- permission.Decision{Reason: "error: " + err.Error()}
			return
		}
		done <- d
	}()

	waitPendingPermission(t, app)
	app.SubmitPermission(permission.Deny, "", "用户拒绝了安装依赖", false)

	select {
	case d := <-done:
		if d.Kind != permission.Deny {
			t.Fatalf("decision kind = %q, want deny", d.Kind)
		}
		if d.Reason != "用户拒绝了安装依赖" {
			t.Fatalf("decision reason = %q, want the user supplied reason", d.Reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskPermission 没有在拒绝后返回")
	}
}

// TestAskPermissionCancelUnblocks 验证「停止本轮」把控制权交回执行层：
// ctx 取消后 Broker 返回 ctx.Err()，loop 据此补齐剩余 ToolResult。
func TestAskPermissionCancelUnblocks(t *testing.T) {
	app := newBrokerTestApp(t)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := app.AskPermission(ctx, permission.Request{ToolName: "edit"})
		done <- err
	}()

	waitPendingPermission(t, app)
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancel 之后 AskPermission 应返回 ctx.Err()")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel 没有解除 AskPermission 的阻塞")
	}

	app.mu.Lock()
	remaining := app.PendingPermission
	app.mu.Unlock()
	if remaining != nil {
		t.Fatal("ctx 取消后必须清空等待态，否则审批卡会残留")
	}
}

// TestSubmitPermissionWithoutPendingIsNoop 验证过期点击不会写坏状态。
func TestSubmitPermissionWithoutPendingIsNoop(t *testing.T) {
	app := newBrokerTestApp(t)
	app.SubmitPermission(permission.Allow, permission.ScopeSession, "", false)
	app.mu.Lock()
	deferred := app.PendingPermission
	app.mu.Unlock()
	if deferred != nil {
		t.Fatal("没有等待中的请求时 SubmitPermission 不应创建等待态")
	}
}

// TestCompactToolInput 覆盖审批卡输入摘要：bash 只显示命令，长输入被截断为单行。
func TestCompactToolInput(t *testing.T) {
	if got := compactToolInput(json.RawMessage(`{"command":"  npm   install  "}`)); got != "npm install" {
		t.Fatalf("bash summary = %q, want %q", got, "npm install")
	}

	long := json.RawMessage(`{"file_path":"a.go","content":"` + repeatForTest("x", 900) + `"}`)
	got := compactToolInput(long)
	if len([]rune(got)) > 420 {
		t.Fatalf("summary too long: %d runes", len([]rune(got)))
	}
	if containsNewline(got) {
		t.Fatal("summary must be a single line")
	}
}

// TestAskPermissionClearsPendingUnderConcurrency 用 -race 跑：并发登记/应答不应竞态。
func TestAskPermissionClearsPendingUnderConcurrency(t *testing.T) {
	app := newBrokerTestApp(t)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = app.AskPermission(context.Background(), permission.Request{ToolName: "write"})
	}()
	waitPendingPermission(t, app)
	app.SubmitPermission(permission.Allow, permission.ScopeOnce, "", false)
	wg.Wait()

	app.mu.Lock()
	defer app.mu.Unlock()
	if app.PendingPermission != nil {
		t.Fatal("并发场景下等待态没有清空")
	}
}

// --- 测试辅助 ---

func repeatForTest(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}

func containsNewline(s string) bool {
	for _, r := range s {
		if r == '\n' || r == '\r' {
			return true
		}
	}
	return false
}
