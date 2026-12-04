package context

import (
	"strings"
	"testing"
)

// 环境块在没有 Platform/Shell 时保持旧行为，不出现多余行。
func TestAssembleSystemPrompt_EnvContextOmitsEmptyPlatformShell(t *testing.T) {
	msg := AssembleSystemPromptWithSections(SystemPromptSections{
		Base:          "base",
		WorkspacePath: "/ws",
	})
	text := msg.Content.Text
	if strings.Contains(text, "- Platform:") || strings.Contains(text, "- Shell:") {
		t.Fatalf("empty Platform/Shell must not emit lines:\n%s", text)
	}
	if !strings.Contains(text, "- Working Directory: /ws") {
		t.Fatalf("working directory line missing:\n%s", text)
	}
}

// Platform 与 Shell 名写入环境块；无规则时 Shell 行只写名字。
func TestAssembleSystemPrompt_EnvContextPlatformAndShellName(t *testing.T) {
	msg := AssembleSystemPromptWithSections(SystemPromptSections{
		Base:          "base",
		WorkspacePath: "/ws",
		Platform:      "linux",
		ShellName:     "zsh",
	})
	text := msg.Content.Text
	if !strings.Contains(text, "- Platform: linux\n") {
		t.Fatalf("platform line missing:\n%s", text)
	}
	if !strings.Contains(text, "- Shell: zsh\n") {
		t.Fatalf("shell line without rule should be plain:\n%s", text)
	}
	if strings.Contains(text, "- Shell: zsh (") {
		t.Fatalf("shell line must not add parentheses without a rule:\n%s", text)
	}
}

// ShellRule 非空时按原版格式写在 Shell 行括号里。
func TestAssembleSystemPrompt_EnvContextShellRuleInParens(t *testing.T) {
	rule := "Bash tool commands are parsed by cmd.exe."
	msg := AssembleSystemPromptWithSections(SystemPromptSections{
		Base:          "base",
		WorkspacePath: `C:\ws`,
		Platform:      "windows",
		ShellName:     "cmd.exe",
		ShellRule:     rule,
	})
	text := msg.Content.Text
	want := "- Shell: cmd.exe (" + rule + ")\n"
	if !strings.Contains(text, want) {
		t.Fatalf("shell rule line not in expected form:\nwant substring: %q\ngot:\n%s", want, text)
	}
	if !strings.Contains(text, "- Platform: windows\n") {
		t.Fatalf("platform line missing:\n%s", text)
	}
}
