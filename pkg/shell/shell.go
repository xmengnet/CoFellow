// Package shell picks the shell to run a command text with, per platform.
//
// It is a leaf package: the Agent's bash tool and the Hook runner both need
// to run command text, and the kernel may not import internal/tools, so this
// lives in pkg/ where both can reach it.
//
// The problem it solves: running command text used to be hardcoded to
// exec.Command("bash", "-c", …). On Windows without Git Bash installed that
// fails at start — the very first tool call of a session errors with
// "executable file not found", which makes the app unusable there.
package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"liyp.cc/cofellow/pkg/sysproc"
)

// Spec describes the program and the arguments before a command text.
type Spec struct {
	// Path is the shell's executable.
	Path string
	// Args are the fixed arguments that precede the command text
	// ("-c", or "-NoLogo -NoProfile -Command" for PowerShell).
	Args []string
}

// Spec.Command returns the argv that runs command with this shell.
func (s Spec) Command(command string) (path string, args []string) {
	argv := make([]string, 0, len(s.Args)+1)
	argv = append(argv, s.Args...)
	argv = append(argv, command)
	return s.Path, argv
}

// Cmd returns an *exec.Cmd that runs command with this shell, marked to run
// without a console window.
//
// Use this instead of building exec.Command(path, argv...) by hand: on
// Windows the desktop app is built with -H=windowsgui and has no console, so
// a child that is not marked otherwise gets a visible console window.
func (s Spec) Cmd(command string) *exec.Cmd {
	path, argv := s.Command(command)
	return sysproc.HideConsole(exec.Command(path, argv...))
}

// CmdContext is Cmd bound to ctx.
func (s Spec) CmdContext(ctx context.Context, command string) *exec.Cmd {
	path, argv := s.Command(command)
	return sysproc.HideConsole(exec.CommandContext(ctx, path, argv...))
}

// Kind names what dialect the spec runs, for callers that need to pick a
// command syntax (or skip a POSIX-only command) rather than run one.
type Kind int

const (
	// POSIX is sh-compatible: bash, Git Bash, /bin/sh.
	POSIX Kind = iota
	// PowerShell is pwsh or Windows PowerShell.
	PowerShell
	// Cmd is Windows' cmd.exe.
	Cmd
)

// Resolve returns the shell to run command text with, its Kind, and the
// picked spec.
//
// On Windows the order is Git Bash, then pwsh, then cmd: the bash tool's
// command text is written in POSIX syntax, so a POSIX shell is the only one
// that runs it as written. Callers that show which shell a *terminal* runs
// should use ResolveTerminal instead — those follow the terminal's own
// choice, which prefers PowerShell.
func Resolve() (Spec, Kind) {
	if runtime.GOOS == "windows" {
		return resolveWindows()
	}
	return resolvePOSIX(), POSIX
}

// ResolveTerminal returns the shell an interactive terminal starts, which is
// not necessarily the one that runs tool command text.
//
// The desktop terminal is the mygo plugin, which on Windows prefers
// pwsh.exe / powershell.exe and falls back to ComSpec / cmd.exe (see its
// `command` in plugins/terminal/terminal.go). The web terminal
// (internal/terminal) starts whatever this returns, so it must match, or the
// header would claim a shell the grid is not running.
func ResolveTerminal() Spec { return resolveTerminalWith(Options{}) }

// ResolvePOSIX returns the POSIX shell to run command text with, for
// callers that require POSIX semantics (shell scripts, hooks written in sh)
// and cannot fall back to PowerShell or cmd.
//
// On Windows the returned path is the Git Bash found on this machine, or ""
// when none is installed: the caller should then report that the feature
// needs Git Bash rather than run the command in the wrong dialect.
func ResolvePOSIX() (Spec, bool) {
	if runtime.GOOS == "windows" {
		if p := gitBashPath(); p != "" {
			return Spec{Path: p, Args: []string{"-c"}}, true
		}
		return Spec{}, false
	}
	return resolvePOSIX(), true
}

// NewCommand returns an *exec.Cmd that runs command with the platform's
// shell: the direct replacement for exec.Command("bash", "-c", command).
//
// The returned command is already marked to run without a console window:
// the desktop app is built with -H=windowsgui, so it has no console of its
// own and Windows would otherwise give every shell it starts a visible one.
// Callers in the desktop host must not clear that setting.
func NewCommand(command string) *exec.Cmd {
	spec, _ := Resolve()
	return spec.Cmd(command)
}

// NewCommandContext is NewCommand bound to ctx, for callers that kill the
// command when it is cancelled.
func NewCommandContext(ctx context.Context, command string) *exec.Cmd {
	spec, _ := Resolve()
	return spec.CmdContext(ctx, command)
}

// resolvePOSIX returns the POSIX shell that runs command text: -c.
func resolvePOSIX() Spec { return resolvePOSIXWith("-c") }

// resolvePOSIXLogin returns the POSIX shell an interactive terminal starts:
// -l, a login shell, which reads the user's profile as terminal apps do.
func resolvePOSIXLogin() Spec { return resolvePOSIXWith("-l") }

// resolvePOSIXWith 是两处 POSIX 查找的共同实现，只有尾部参数不同：
// 执行命令文本传 -c，交互终端传 -l。合在一起是为了避免两套查找顺序
// 随着时间漂移（曾经 $SHELL 在一边生效、另一边不生效）。
func resolvePOSIXWith(flag string) Spec {
	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" {
		if p, err := exec.LookPath(sh); err == nil {
			return Spec{Path: p, Args: []string{flag}}
		}
	}
	for _, name := range []string{"/bin/zsh", "zsh", "/bin/bash", "bash", "sh", "/bin/sh"} {
		if p, err := exec.LookPath(name); err == nil {
			return Spec{Path: p, Args: []string{flag}}
		}
	}
	return Spec{Path: "sh", Args: []string{flag}}
}

// resolveWindows picks a shell on Windows. The order follows the original
// ZCode's baseline:
//
//  1. Git Bash: the model writes POSIX commands (&&, pipes, $(…)), and only
//     Git Bash runs them as written;
//  2. pwsh / Windows PowerShell: the native choice, whose pipelines are
//     close enough, and better supported under ConPTY than cmd.exe;
//  3. ComSpec / cmd.exe: always present, so a machine with nothing
//     installed still starts.
//
// The original's rule is never to gate startup: a missing Git Bash falls
// back silently instead of failing.
func resolveWindows() (Spec, Kind) {
	if p := gitBashPath(); p != "" {
		return Spec{Path: p, Args: []string{"-c"}}, POSIX
	}
	for _, name := range []string{"pwsh.exe", "powershell.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			return Spec{Path: p, Args: []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command"}}, PowerShell
		}
	}
	if comspec := strings.TrimSpace(os.Getenv("ComSpec")); comspec != "" {
		if p, err := exec.LookPath(comspec); err == nil {
			return Spec{Path: p, Args: []string{"/d", "/s", "/c"}}, Cmd
		}
	}
	if p, err := exec.LookPath("cmd.exe"); err == nil {
		return Spec{Path: p, Args: []string{"/d", "/s", "/c"}}, Cmd
	}
	// cmd.exe ships with Windows, so this is unreachable in practice; keep
	// the error at the caller instead of inventing one here.
	return Spec{Path: "cmd.exe", Args: []string{"/d", "/s", "/c"}}, Cmd
}

// gitBashPath locates Git Bash on Windows, in the order installs are common:
//
//  1. the fixed install directories under Program Files;
//  2. <Git>\bin\bash.exe derived from git.exe on PATH, which covers Scoop
//     shims and non-standard installs;
//  3. the Program Files environment variables, for Git on another drive;
//  4. GIT_INSTALL_ROOT, which the Git for Windows installer writes.
//
// The original ZCode also reads the registry, Scoop's config and
// Chocolatey's roots. That is deliberately left out here: those cover a
// minority of package-manager installs, and probing the registry on every
// command costs more than it saves, while pwsh/cmd still run the command.
func gitBashPath() string { return gitBashPathWith(Options{}) }

// gitBashPathWith 是可注入版本的 gitBashPath（测试用）。
func gitBashPathWith(o Options) string {
	for _, p := range []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	} {
		if isFileWith(p, o) {
			return p
		}
	}

	// git.exe on PATH lives in <Git>\cmd\git.exe; Bash is in <Git>\bin.
	if gitPath, err := o.lookPath()("git"); err == nil && gitPath != "" {
		dir := filepath.Dir(gitPath)
		for _, root := range []string{dir, filepath.Dir(dir)} {
			bash := filepath.Join(root, "bin", "bash.exe")
			if isFileWith(bash, o) {
				return bash
			}
		}
	}

	for _, env := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
		root := strings.TrimSpace(o.env(env))
		if root == "" {
			continue
		}
		bash := filepath.Join(root, "Git", "bin", "bash.exe")
		if isFileWith(bash, o) {
			return bash
		}
	}

	if root := strings.TrimSpace(o.env("GIT_INSTALL_ROOT")); root != "" {
		bash := filepath.Join(root, "bin", "bash.exe")
		if isFileWith(bash, o) {
			return bash
		}
	}
	return ""
}

// isFileWith 判断路径存在且不是目录（可注入）。
func isFileWith(path string, o Options) bool {
	info, err := o.stat()(path)
	return err == nil && info != nil && !info.IsDir()
}

// defaultLookPath 是 exec.LookPath 的默认实现，抽成变量便于测试替换。
var defaultLookPath = exec.LookPath

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
