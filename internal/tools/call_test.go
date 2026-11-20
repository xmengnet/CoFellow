package tools

import (
	"context"
	"testing"
)

// 会话归属必须由 ctx 承载，不能来自工具入参——否则模型可以把结果
// 写进任意对话（kernel-ui-decoupling-spec.md §4.1.1）。

func TestContextWithSessionRoundTrip(t *testing.T) {
	ctx := ContextWithSession(context.Background(), "sess_a")
	if got := SessionFromContext(ctx); got != "sess_a" {
		t.Fatalf("SessionFromContext = %q, want sess_a", got)
	}
}

func TestSessionFromContextEmptyWhenUnset(t *testing.T) {
	if got := SessionFromContext(context.Background()); got != "" {
		t.Fatalf("unset session should be empty, got %q", got)
	}
	if got := SessionFromContext(nil); got != "" {
		t.Fatalf("nil ctx should be empty, got %q", got)
	}
}

// 空会话 ID 不写入 ctx：避免把「无归属」写成空字符串值后被误判为已设置。
func TestContextWithEmptySessionIsNoop(t *testing.T) {
	base := context.Background()
	if got := ContextWithSession(base, ""); got != base {
		t.Fatal("empty session id should return the original ctx unchanged")
	}
}

// 子代理从父 ctx 派生，会话归属自然继承——这是定时任务回投的前提。
func TestSessionInheritedByDerivedContext(t *testing.T) {
	parent := ContextWithSession(context.Background(), "sess_parent")
	child, cancel := context.WithCancel(parent)
	defer cancel()
	if got := SessionFromContext(child); got != "sess_parent" {
		t.Fatalf("derived ctx lost session: %q", got)
	}
	if id := CallIDFromContext(ContextWithCallID(child, "call_1")); id != "call_1" {
		t.Fatalf("call id should coexist with session id, got %q", id)
	}
	if got := SessionFromContext(ContextWithCallID(child, "call_1")); got != "sess_parent" {
		t.Fatalf("call id must not shadow session id, got %q", got)
	}
}
