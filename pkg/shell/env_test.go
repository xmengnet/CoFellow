package shell

import (
	"strings"
	"testing"
)

// 本文件锁定 Windows 上的宿主环境清洗。
//
// 背景（对齐原版 ZCode 的同一修复）：从 Git Bash / WSL 的终端里启动
// Windows 版 CoFellow 时，环境带着 SHELL=/usr/bin/bash 与 /c/... 形式的
// PATH；MCP 子进程与 Hook 子进程继承后直接找不到解释器与 npx。

// TestSanitizeEnv_NoopOnPOSIX POSIX 平台必须原样返回（这些值在 POSIX 下完全正常）。
func TestSanitizeEnv_NoopOnPOSIX(t *testing.T) {
	env := []string{
		"SHELL=/usr/bin/bash",
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"TERM=xterm-256color",
	}
	got := SanitizeEnvFor("linux", env)
	if strings.Join(got, "\x00") != strings.Join(env, "\x00") {
		t.Fatalf("POSIX env changed: %v", got)
	}
	got = SanitizeEnvFor("darwin", env)
	if strings.Join(got, "\x00") != strings.Join(env, "\x00") {
		t.Fatalf("darwin env changed: %v", got)
	}
}

// TestSanitizeEnv_ReplacesPOSIXShell Windows 上把 POSIX 的 SHELL 换成原生 shell。
func TestSanitizeEnv_ReplacesPOSIXShell(t *testing.T) {
	env := []string{
		"SHELL=/usr/bin/bash",
		"ComSpec=C:\\Windows\\System32\\cmd.exe",
	}
	got := SanitizeEnvFor("windows", env)
	if v := envValue(got, "SHELL"); v != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("SHELL = %q", v)
	}
}

// TestSanitizeEnv_KeepsWindowsShell Windows 上有效的 SHELL 不得被改写。
func TestSanitizeEnv_KeepsWindowsShell(t *testing.T) {
	for _, shell := range []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
		"cmd.exe",
	} {
		env := []string{"SHELL=" + shell}
		got := SanitizeEnvFor("windows", env)
		if v := envValue(got, "SHELL"); v != shell {
			t.Errorf("SHELL %q rewritten to %q", shell, v)
		}
	}
}

// TestSanitizeEnv_FallbackWithoutComSpec 没有 ComSpec 时回落到 cmd.exe。
func TestSanitizeEnv_FallbackWithoutComSpec(t *testing.T) {
	got := SanitizeEnvFor("windows", []string{"SHELL=/bin/bash"})
	if v := envValue(got, "SHELL"); v != "cmd.exe" {
		t.Fatalf("SHELL = %q, want cmd.exe", v)
	}
}

// TestSanitizeEnv_ConvertsMSYSPath Git Bash 的 /c/... 条目要还原成 C:\...。
func TestSanitizeEnv_ConvertsMSYSPath(t *testing.T) {
	env := []string{`PATH=C:\Windows\System32;/c/Users/me/AppData/Local/Programs/nodejs;D:\tools`}
	got := SanitizeEnvFor("windows", env)
	path := envValue(got, "PATH")
	for _, want := range []string{
		`C:\Windows\System32`,
		`C:\Users\me\AppData\Local\Programs\nodejs`,
		`D:\tools`,
	} {
		if !strings.Contains(path, want) {
			t.Errorf("PATH missing %q: %s", want, path)
		}
	}
	if strings.Contains(path, "/c/") {
		t.Errorf("PATH still holds MSYS form: %s", path)
	}
}

// TestSanitizeEnv_ConvertsCygdrive Cygwin 写法同样还原。
func TestSanitizeEnv_ConvertsCygdrive(t *testing.T) {
	got := SanitizeEnvFor("windows", []string{"PATH=/cygdrive/d/Apps"})
	if path := envValue(got, "PATH"); path != `D:\Apps` {
		t.Fatalf("PATH = %q", path)
	}
}

// TestSanitizeEnv_DropsPOSIXOnlyEntries /usr/bin、/mingw64/bin 这类条目必须丢弃，
// 留着只会让 exec.LookPath 多探几个必然失败的目录。
func TestSanitizeEnv_DropsPOSIXOnlyEntries(t *testing.T) {
	got := SanitizeEnvFor("windows", []string{"PATH=/usr/bin:/bin:/mingw64/bin:C:\\Windows"})
	if path := envValue(got, "PATH"); path != `C:\Windows` {
		t.Fatalf("PATH = %q", path)
	}
}

// TestSanitizeEnv_PreservesOtherVars 未涉及的变量原样保留（含大小写不敏感的键）。
func TestSanitizeEnv_PreservesOtherVars(t *testing.T) {
	env := []string{
		"HOME=/c/Users/me",
		"TEMP=C:\\Users\\me\\AppData\\Local\\Temp",
		"NOEQUALS",
	}
	got := SanitizeEnvFor("windows", env)
	if len(got) != len(env) {
		t.Fatalf("len = %d, want %d: %v", len(got), len(env), got)
	}
	for i := range env {
		if got[i] != env[i] {
			t.Errorf("entry %d changed: %q => %q", i, env[i], got[i])
		}
	}
}

// TestSanitizeEnv_CaseInsensitiveKeys Windows 环境变量名大小写不敏感。
func TestSanitizeEnv_CaseInsensitiveKeys(t *testing.T) {
	got := SanitizeEnvFor("windows", []string{"shell=/bin/zsh", "comspec=D:\\cmd.exe"})
	if v := envValue(got, "SHELL"); v != `D:\cmd.exe` {
		t.Fatalf("SHELL = %q", v)
	}
}

// envValue 读取环境列表里某个键的值（大小写不敏感）。
func envValue(env []string, key string) string {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// TestSanitizeEnv_DriveColonIsNotSeparator 冒号分隔的 PATH 里，`C:\` 的盘符冒号
// 不能被当成分隔符（Git Bash 导出的 PATH 就是这种形态）。
func TestSanitizeEnv_DriveColonIsNotSeparator(t *testing.T) {
	got := SanitizeEnvFor("windows", []string{`PATH=C:\Windows\System32:C:\tools`})
	if path := envValue(got, "PATH"); path != `C:\Windows\System32;C:\tools` {
		t.Fatalf("PATH = %q", path)
	}
}

// TestSanitizeEnv_MixedSeparatorsAndMSYS Git Bash 的典型组合：冒号分隔 + /c/ 前缀。
func TestSanitizeEnv_MixedSeparatorsAndMSYS(t *testing.T) {
	got := SanitizeEnvFor("windows", []string{
		"PATH=/c/Users/me/bin:/usr/bin:C:\\Windows\\System32",
	})
	want := `C:\Users\me\bin;C:\Windows\System32`
	if path := envValue(got, "PATH"); path != want {
		t.Fatalf("PATH = %q, want %q", path, want)
	}
}
