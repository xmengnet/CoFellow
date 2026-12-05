package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// withUserInstructionsHome 隔离 ~/.cofellow，避免测试读写开发者本机的 AGENTS.md。
func withUserInstructionsHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
	return dir
}

func writeUserInstructions(t *testing.T, home, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, config.UserInstructionsFileName), []byte(content), 0o600); err != nil {
		t.Fatalf("write user instructions: %v", err)
	}
}

func TestRuntimeSystemPromptIncludesUserInstructions(t *testing.T) {
	home := withUserInstructionsHome(t)
	writeUserInstructions(t, home, "- 始终使用中文回复")

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)

	prompt := rt.TurnLoop.SystemPrompt()
	if !strings.Contains(prompt, "始终使用中文回复") {
		t.Fatalf("system prompt missing user instructions: %q", prompt)
	}
	if !strings.Contains(prompt, "## User Instructions") {
		t.Fatalf("system prompt missing user instructions section: %q", prompt)
	}
	if !strings.HasPrefix(prompt, strings.TrimSpace(defaultSystemPrompt)) {
		t.Fatalf("user instructions must be appended after the base prompt: %q", prompt)
	}
}

func TestRuntimeSystemPromptWithoutUserInstructions(t *testing.T) {
	withUserInstructionsHome(t)

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)

	if strings.Contains(rt.TurnLoop.SystemPrompt(), "## User Instructions") {
		t.Fatalf("missing file must not add an empty instructions section: %q", rt.TurnLoop.SystemPrompt())
	}
}

func TestReloadUserInstructionsHotUpdatesTurnLoop(t *testing.T) {
	home := withUserInstructionsHome(t)

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)

	writeUserInstructions(t, home, "- 回答前先给结论")
	rt.ReloadUserInstructions()

	prompt := rt.TurnLoop.SystemPrompt()
	if !strings.Contains(prompt, "回答前先给结论") {
		t.Fatalf("reload did not update TurnLoop prompt: %q", prompt)
	}
	if !strings.Contains(rt.systemPrompt, "回答前先给结论") {
		t.Fatalf("reload did not update runtime prompt: %q", rt.systemPrompt)
	}
}

func TestComposeSystemPromptIgnoresUnreadableInstructions(t *testing.T) {
	home := withUserInstructionsHome(t)
	// 目录占用 AGENTS.md 路径会让读取失败；此时必须退回基础提示词而不是启动失败。
	if err := os.Mkdir(filepath.Join(home, config.UserInstructionsFileName), 0o755); err != nil {
		t.Fatalf("mkdir AGENTS.md: %v", err)
	}

	got := composeSystemPrompt(defaultSystemPrompt)
	if got != strings.TrimSpace(defaultSystemPrompt) {
		t.Fatalf("unreadable instructions changed the base prompt: %q", got)
	}
}

func TestDetachedTurnUsesUserInstructions(t *testing.T) {
	home := withUserInstructionsHome(t)
	writeUserInstructions(t, home, "- 闲时任务也要遵守偏好")

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)

	if got := rt.currentSystemPrompt(); !strings.Contains(got, "闲时任务也要遵守偏好") {
		t.Fatalf("detached turn prompt missing user instructions: %q", got)
	}
}
