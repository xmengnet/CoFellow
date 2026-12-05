package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定「工具卡实时状态」的 UI 契约：
// AppendToolStart 先建卡（Running），AppendToolEnd 原地结算（Success/Failed），
// 同一个 ToolCallID 重复事件不会堆出多张卡。

func newToolEventTestApp(t *testing.T) (*ChatApp, *ChatMessageItem) {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	msg := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	app.mu.Lock()
	app.activeAssistMsg = msg
	app.mu.Unlock()
	return app, msg
}

func TestAppendToolStartShowsRunningCard(t *testing.T) {
	app, msg := newToolEventTestApp(t)

	app.AppendToolStart("call_1", "bash", `{"command":"ls"}`)

	if len(msg.Tools) != 1 {
		t.Fatalf("want 1 tool card, got %d", len(msg.Tools))
	}
	got := msg.Tools[0]
	if got.ToolCallID != "call_1" || got.ToolName != "bash" {
		t.Errorf("tool identity = %q/%q, want call_1/bash", got.ToolCallID, got.ToolName)
	}
	if got.State != types.ToolStateRunning {
		t.Errorf("state = %q, want running", got.State)
	}
	if got.Input == "" {
		t.Error("input should be recorded so the card can show the command")
	}
}

func TestAppendToolEndSettlesCardInPlace(t *testing.T) {
	app, msg := newToolEventTestApp(t)

	app.AppendToolStart("call_2", "read", `{"file_path":"a.go"}`)
	app.AppendToolEnd("call_2", "read", "package main", false)

	if len(msg.Tools) != 1 {
		t.Fatalf("end must not add a second card, got %d", len(msg.Tools))
	}
	got := msg.Tools[0]
	if got.State != types.ToolStateCompleted {
		t.Errorf("state = %q, want completed", got.State)
	}
	if got.Output != "package main" {
		t.Errorf("output = %q, want tool output attached", got.Output)
	}
}

func TestAppendToolEndMarksFailure(t *testing.T) {
	app, msg := newToolEventTestApp(t)

	app.AppendToolStart("call_3", "edit", `{"file_path":"a.go"}`)
	app.AppendToolEnd("call_3", "edit", "pre-read violation", true)

	if len(msg.Tools) != 1 {
		t.Fatalf("want 1 card, got %d", len(msg.Tools))
	}
	if got := msg.Tools[0]; got.State != types.ToolStateError {
		t.Errorf("state = %q, want error", got.State)
	}
}

// TestAppendToolStartIsIdempotent 同一 ToolCallID 重复 start 必须复用同一张卡，
// 否则流式重试或多步轮次会画出重复工具卡。
func TestAppendToolStartIsIdempotent(t *testing.T) {
	app, msg := newToolEventTestApp(t)

	app.AppendToolStart("call_4", "bash", `{"command":"go build"}`)
	app.AppendToolStart("call_4", "bash", `{"command":"go build"}`)

	if len(msg.Tools) != 1 {
		t.Fatalf("want 1 card after duplicate start, got %d", len(msg.Tools))
	}
}

// TestAppendToolEndWithoutStartStillShowsResult 兜底：start 丢失时 end 也不能吞掉结果。
func TestAppendToolEndWithoutStartStillShowsResult(t *testing.T) {
	app, msg := newToolEventTestApp(t)

	app.AppendToolEnd("call_5", "glob", "main.go", false)

	if len(msg.Tools) != 1 {
		t.Fatalf("want fallback card, got %d", len(msg.Tools))
	}
	if got := msg.Tools[0]; got.State != types.ToolStateCompleted || got.Output != "main.go" {
		t.Errorf("fallback card = %+v, want completed with output", got)
	}
}
