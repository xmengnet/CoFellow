package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestSpecCommand_PutsArgsBeforeCommand 锁定 argv 形状：固定参数在前，命令文本最后。
// 这是 exec.Command("bash", "-c", cmd) 的等价形状，调用方（bash 工具、hooks）
// 依赖它把命令当成 shell 的最后一个参数。
func TestSpecCommand_PutsArgsBeforeCommand(t *testing.T) {
	tests := []struct {
		name    string
		spec    Spec
		command string
		want    []string
	}{
		{
			name:    "POSIX -c",
			spec:    Spec{Path: "/bin/bash", Args: []string{"-c"}},
			command: "echo hi",
			want:    []string{"-c", "echo hi"},
		},
		{
			name:    "PowerShell -Command",
			spec:    Spec{Path: "pwsh.exe", Args: []string{"-NoLogo", "-NoProfile", "-Command"}},
			command: "Get-ChildItem",
			want:    []string{"-NoLogo", "-NoProfile", "-Command", "Get-ChildItem"},
		},
		{
			name:    "cmd /c",
			spec:    Spec{Path: "cmd.exe", Args: []string{"/d", "/s", "/c"}},
			command: "dir",
			want:    []string{"/d", "/s", "/c", "dir"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, got := tc.spec.Command(tc.command)
			if path != tc.spec.Path {
				t.Fatalf("path = %q, want %q", path, tc.spec.Path)
			}
			if strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") {
				t.Fatalf("argv = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSpecCommand_EmptyArgs 只有 Args 为空时才允许命令是唯一参数（如 `sh script.sh`），
// 这里确认不会多塞空串。
func TestSpecCommand_EmptyArgs(t *testing.T) {
	spec := Spec{Path: "sh"}
	path, argv := spec.Command("run.sh")
	if path != "sh" || len(argv) != 1 || argv[0] != "run.sh" {
		t.Fatalf("got %q %q", path, argv)
	}
}

// TestResolve_NonWindowsUsesSHELLOrFallback 非 Windows 上必须给出一个 Posix shell：
// 优先 $SHELL，缺失时也必须是 bash/sh 之类。
func TestResolve_NonWindowsUsesSHELLOrFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX behavior")
	}
	spec, kind := Resolve()
	if kind != POSIX {
		t.Fatalf("kind = %v, want POSIX", kind)
	}
	if spec.Path == "" {
		t.Fatal("empty shell path")
	}
	if len(spec.Args) != 1 || spec.Args[0] != "-c" {
		t.Fatalf("args = %v, want [-c]", spec.Args)
	}
}

// TestResolve_NonWindowsHonorsSHELL 设置了 $SHELL 且可执行时，必须原样使用它。
// 这是用户配置的登录 shell，换成其它 shell 会改变命令语义（zsh 的 glob 等）。
func TestResolve_NonWindowsHonorsSHELL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX behavior")
	}
	// 找一个真实存在的 shell，避免依赖测试机的 $SHELL。
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on this machine")
	}
	t.Setenv("SHELL", sh)

	spec, _ := Resolve()
	if spec.Path != sh {
		t.Fatalf("path = %q, want $SHELL %q", spec.Path, sh)
	}
}

// TestResolvePOSIX_NonWindowsAlwaysAvailable 非 Windows 一定有 POSIX shell，
// 而 Windows 上只有装了 Git Bash 才为 true。
func TestResolvePOSIX_NonWindowsAlwaysAvailable(t *testing.T) {
	spec, ok := ResolvePOSIX()
	if runtime.GOOS != "windows" {
		if !ok || spec.Path == "" {
			t.Fatalf("ok = %v, path = %q", ok, spec.Path)
		}
		return
	}
	// Windows：断言两者一致——找到了 Git Bash 就应该给出 POSIX 方言。
	if ok && spec.Path == "" {
		t.Fatal("ok but empty path")
	}
	if ok && !strings.Contains(strings.ToLower(spec.Path), "bash") {
		t.Fatalf("POSIX resolve returned %q", spec.Path)
	}
}

// TestGitBashPath_EmptyWhenAbsent 机器上没有 Git Bash 时必须返回空串，
// 而不是猜一个不存在的路径——调用方据此回落到 pwsh/cmd。
func TestGitBashPath_EmptyWhenAbsent(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	if p := gitBashPath(); p != "" {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("returned missing path %q: %v", p, err)
		}
	}
}

// TestGitBashPath_IsFile 返回值必须是可用的文件（存在且不是目录），
// 否则上层会拿着目录路径去 spawn。
func TestGitBashPath_IsFile(t *testing.T) {
	if p := gitBashPath(); p != "" {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %q: %v", p, err)
		}
		if info.IsDir() {
			t.Fatalf("%q is a directory", p)
		}
		if filepath.Base(p) != "bash.exe" {
			t.Fatalf("unexpected file name %q", filepath.Base(p))
		}
	}
}
