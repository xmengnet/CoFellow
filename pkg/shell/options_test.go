package shell

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// baseName 取路径末段，同时认 Windows 与 POSIX 分隔符：
// 测试在 Linux 上构造 Windows 路径时，filepath.Base 不认反斜杠。
func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// fakeFS 给 Options 造一个可控的「本机」：哪些路径存在、哪些命令在 PATH 上。
type fakeFS struct {
	files map[string]bool
	bins  map[string]string
	env   map[string]string
	goos  string
}

func (f fakeFS) options() Options {
	env := make([]string, 0, len(f.env))
	for k, v := range f.env {
		env = append(env, k+"="+v)
	}
	stat := func(p string) (os.FileInfo, error) {
		if f.files[p] {
			return fakeInfo{name: filepath.Base(p)}, nil
		}
		return nil, os.ErrNotExist
	}
	look := func(name string) (string, error) {
		if p, ok := f.bins[name]; ok {
			return p, nil
		}
		return "", errors.New("not found")
	}
	return Options{GOOS: f.goos, Env: env, LookPath: look, Stat: stat}
}

type fakeInfo struct{ name string }

func (i fakeInfo) Name() string       { return i.name }
func (i fakeInfo) Size() int64        { return 0 }
func (i fakeInfo) Mode() os.FileMode  { return 0o755 }
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) IsDir() bool        { return false }
func (i fakeInfo) Sys() any           { return nil }

const winGitBash = `C:\Program Files\Git\bin\bash.exe`

func windowsMachine() fakeFS {
	return fakeFS{
		goos: "windows",
		files: map[string]bool{
			winGitBash:                             true,
			`C:\Windows\System32\cmd.exe`:          true,
			`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`: true,
			`C:\Program Files\PowerShell\7\pwsh.exe`:                    true,
		},
		bins: map[string]string{
			"pwsh.exe":                                            `C:\Program Files\PowerShell\7\pwsh.exe`,
			"powershell.exe":                                      `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
			"cmd.exe":                                             `C:\Windows\System32\cmd.exe`,
			`C:\Windows\System32\cmd.exe`:                         `C:\Windows\System32\cmd.exe`,
			"git":                                                 `C:\Program Files\Git\cmd\git.exe`,
		},
		env: map[string]string{"ComSpec": `C:\Windows\System32\cmd.exe`},
	}
}

// TestResolvePreference_AutoUsesTerminalOrder 空值与 "auto" 都要走自动选择。
func TestResolvePreference_AutoUsesTerminalOrder(t *testing.T) {
	for _, pref := range []string{"", "auto", "  "} {
		spec := resolvePreference(pref, windowsMachine().options())
		if baseName(spec.Path) != "pwsh.exe" {
			t.Fatalf("pref %q => %q, want pwsh", pref, spec.Path)
		}
	}
}

// TestResolvePreference_ExplicitIDWins 指定可用 ID 时必须用它，而不是自动选择。
func TestResolvePreference_ExplicitIDWins(t *testing.T) {
	o := windowsMachine().options()

	cases := map[string]string{
		"git-bash":   "bash.exe",
		"pwsh":       "pwsh.exe",
		"powershell": "powershell.exe",
		"cmd":        "cmd.exe",
	}
	for id, want := range cases {
		spec := resolvePreference(id, o)
		if baseName(spec.Path) != want {
			t.Errorf("%s => %q, want %s", id, spec.Path, want)
		}
	}

	// 参数形状：Git Bash 是 -c（工具/终端都能跑命令），PowerShell 是 -NoLogo -NoProfile。
	gb := resolvePreference("git-bash", o)
	if len(gb.Args) != 1 || gb.Args[0] != "-c" {
		t.Errorf("git-bash args = %v", gb.Args)
	}
	ps := resolvePreference("pwsh", o)
	if len(ps.Args) != 2 || ps.Args[0] != "-NoLogo" || ps.Args[1] != "-NoProfile" {
		t.Errorf("pwsh args = %v", ps.Args)
	}
}

// TestResolvePreference_UnavailableFallsBack 指定了本机没有的 shell 时静默回落，
// 而不是让终端打不开（「绝不设启动门槛」）。
func TestResolvePreference_UnavailableFallsBack(t *testing.T) {
	m := windowsMachine()
	delete(m.bins, "pwsh.exe")
	m.files[`C:\Program Files\PowerShell\7\pwsh.exe`] = false
	o := m.options()

	spec := resolvePreference("pwsh", o)
	if baseName(spec.Path) != "powershell.exe" {
		t.Fatalf("fallback => %q, want powershell.exe", spec.Path)
	}
}

// TestResolvePreference_AbsolutePath 兼容手改配置写的绝对路径。
func TestResolvePreference_AbsolutePath(t *testing.T) {
	o := windowsMachine().options()
	spec := resolvePreference(winGitBash, o)
	if spec.Path != winGitBash {
		t.Fatalf("path => %q", spec.Path)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "-c" {
		t.Fatalf("args => %v", spec.Args)
	}
}

// TestResolvePreference_StaleAbsolutePathFallsBack 路径已失效（卸载/换盘）时回落。
func TestResolvePreference_StaleAbsolutePathFallsBack(t *testing.T) {
	o := windowsMachine().options()
	spec := resolvePreference(`D:\Gone\bash.exe`, o)
	if spec.Path == `D:\Gone\bash.exe` {
		t.Fatal("stale path must not be used")
	}
	if baseName(spec.Path) != "pwsh.exe" {
		t.Fatalf("fallback => %q", spec.Path)
	}
}

// TestList_AutoFirstAndWindowsOrder 「自动选择」必须排第一，Windows 上 Git Bash 第二。
func TestList_AutoFirstAndWindowsOrder(t *testing.T) {
	opts := ListWithOptions(windowsMachine().options())
	if len(opts) < 5 {
		t.Fatalf("options = %d, want at least 5", len(opts))
	}
	if opts[0].ID != AutoID || !opts[0].Supported {
		t.Fatalf("first option = %+v", opts[0])
	}
	if opts[1].ID != "git-bash" || !opts[1].Supported {
		t.Fatalf("second option = %+v", opts[1])
	}
	ids := make([]string, 0, len(opts))
	for _, o := range opts {
		ids = append(ids, o.ID)
	}
	want := []string{AutoID, "git-bash", "pwsh", "powershell", "cmd"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids = %v, want %v", ids, want)
		}
	}
}

// TestList_MissingGitBashStillListed Git Bash 缺失时要列出来并标不可用，
// 让设置页能解释「这台机器没装」，而不是让选项凭空消失。
func TestList_MissingGitBashStillListed(t *testing.T) {
	m := windowsMachine()
	m.files = map[string]bool{}
	m.bins = map[string]string{
		"powershell.exe": `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
		"cmd.exe":        `C:\Windows\System32\cmd.exe`,
	}
	opts := ListWithOptions(m.options())
	var git *Option
	for i := range opts {
		if opts[i].ID == "git-bash" {
			git = &opts[i]
		}
	}
	if git == nil {
		t.Fatal("git-bash must be listed even when missing")
	}
	if git.Supported {
		t.Fatal("git-bash must report unsupported when missing")
	}
	if git.Path != "" {
		t.Fatalf("path = %q, want empty", git.Path)
	}
}

// TestList_POSIXIncludesShellEnv 非 Windows 上 $SHELL 指向的非标准 shell 也要列出。
func TestList_POSIXIncludesShellEnv(t *testing.T) {
	o := fakeFS{
		goos:  "linux",
		files: map[string]bool{"/opt/nu/bin/nu": true},
		bins:  map[string]string{"bash": "/bin/bash", "zsh": "/usr/bin/zsh"},
		env:   map[string]string{"SHELL": "/opt/nu/bin/nu"},
	}.options()

	opts := ListWithOptions(o)
	found := map[string]bool{}
	for _, opt := range opts {
		found[opt.ID] = true
	}
	if !found["bash"] || !found["zsh"] {
		t.Fatalf("missing common shells: %v", found)
	}
	if !found["nu"] {
		t.Fatalf("$SHELL's nu not listed: %v", found)
	}
}

// TestResolvePreference_POSIXIDUsesLogin 非 Windows 上选中的 shell 要以登录 shell 启动。
func TestResolvePreference_POSIXIDUsesLogin(t *testing.T) {
	o := fakeFS{
		goos: "linux",
		bins: map[string]string{"fish": "/usr/bin/fish", "bash": "/bin/bash"},
		env:  map[string]string{},
	}.options()

	spec := resolvePreference("fish", o)
	if spec.Path != "/usr/bin/fish" {
		t.Fatalf("path = %q", spec.Path)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "-l" {
		t.Fatalf("args = %v, want [-l]", spec.Args)
	}
}

// TestResolvePreference_RealMachineSmoke 在真实机器上，偏好解析必须总能给出可执行文件。
func TestResolvePreference_RealMachineSmoke(t *testing.T) {
	spec := ResolvePreference("")
	if spec.Path == "" {
		t.Fatal("empty path on this machine")
	}
	if runtime.GOOS != "windows" {
		// 非 Windows 上 -l 是登录 shell，参数必须存在。
		if len(spec.Args) == 0 || spec.Args[0] != "-l" {
			t.Fatalf("args = %v, want login shell", spec.Args)
		}
	}
}
