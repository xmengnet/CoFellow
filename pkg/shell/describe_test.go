package shell

import (
	"strings"
	"testing"
)

// Windows + Git Bash（POSIX 方言）：显示名 Git Bash，无方言规则。
func TestDescribeWith_WindowsGitBashNoRule(t *testing.T) {
	got := DescribeWith(Spec{Path: `C:\Program Files\Git\bin\bash.exe`}, POSIX, true)
	if got.Name != "Git Bash" {
		t.Fatalf("name = %q, want Git Bash", got.Name)
	}
	if got.Rule != "" {
		t.Fatalf("Git Bash should carry no dialect rule, got %q", got.Rule)
	}
}

// Windows + cmd：显示名 cmd.exe，规则里点名 dir/type/findstr。
func TestDescribeWith_WindowsCmdHasRule(t *testing.T) {
	got := DescribeWith(Spec{Path: `C:\Windows\System32\cmd.exe`}, Cmd, true)
	if got.Name != "cmd.exe" {
		t.Fatalf("name = %q, want cmd.exe", got.Name)
	}
	for _, want := range []string{"cmd.exe", "ls", "cat", "dir", "type", "findstr"} {
		if !strings.Contains(got.Rule, want) {
			t.Errorf("cmd rule missing %q: %s", want, got.Rule)
		}
	}
}

// Windows + PowerShell：显示名 PowerShell，规则里提到 PowerShell 与替代命令。
func TestDescribeWith_WindowsPowerShellHasRule(t *testing.T) {
	got := DescribeWith(Spec{Path: `C:\Program Files\PowerShell\7\pwsh.exe`}, PowerShell, true)
	if got.Name != "PowerShell" {
		t.Fatalf("name = %q, want PowerShell", got.Name)
	}
	for _, want := range []string{"PowerShell", "Get-ChildItem", "Get-Content"} {
		if !strings.Contains(got.Rule, want) {
			t.Errorf("powershell rule missing %q: %s", want, got.Rule)
		}
	}
}

// 非 Windows 平台：显示名取可执行文件名（zsh/bash），无方言规则。
func TestDescribeWith_POSIXPlatformUsesBaseName(t *testing.T) {
	got := DescribeWith(Spec{Path: "/bin/zsh"}, POSIX, false)
	if got.Name != "zsh" {
		t.Fatalf("name = %q, want zsh", got.Name)
	}
	if got.Rule != "" {
		t.Fatalf("POSIX platform should carry no rule, got %q", got.Rule)
	}
}
