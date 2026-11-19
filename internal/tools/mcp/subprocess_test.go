package mcp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 子进程必须继承宿主环境：只带声明变量会让任何调用 npx 或读 $HOME 的插件失败。
// 断言方式见 TestStartSubprocessClientSpec_AppliesEnvAndCwd（本用例只做冒烟）。
func TestStartSubprocessClientSpec_InheritsHostEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX env semantics")
	}
	t.Setenv("COFELLOW_MCP_TEST_HOST", "host-value")

	client, err := StartSubprocessClientSpec(SubprocessSpec{
		Command: "sh",
		Args:    []string{"-c", "exit 0"},
		Env:     map[string]string{"DECLARED": "declared-value"},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	_ = client.Close()
}

// 用临时文件断言环境与 cwd，避免依赖 MCP 协议。
func TestStartSubprocessClientSpec_AppliesEnvAndCwd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "probe.txt")

	t.Setenv("COFELLOW_MCP_TEST_HOST", "host-value")
	client, err := StartSubprocessClientSpec(SubprocessSpec{
		Command: "sh",
		Args: []string{"-c",
			`printf '%s|%s|%s' "$COFELLOW_MCP_TEST_HOST" "$DECLARED" "$PWD" > ` + out},
		Env: map[string]string{"DECLARED": "declared-value"},
		Cwd: dir,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer client.Close()

	// 等子进程写完文件（Close 会等它退出，但断言要在这里读）。
	waitFile(t, out, 2*time.Second)
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read probe: %v", err)
	}
	parts := strings.Split(strings.TrimSpace(string(raw)), "|")
	if len(parts) != 3 {
		t.Fatalf("probe output = %q", raw)
	}
	if parts[0] != "host-value" {
		t.Errorf("host env not inherited: %q", parts[0])
	}
	if parts[1] != "declared-value" {
		t.Errorf("declared env missing: %q", parts[1])
	}
	// macOS 的 /tmp 是符号链接，用 EvalSymlinks 比较才稳定。
	wantDir := dir
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		wantDir = resolved
	}
	gotDir := parts[2]
	if resolved, err := filepath.EvalSymlinks(gotDir); err == nil {
		gotDir = resolved
	}
	if gotDir != wantDir {
		t.Errorf("cwd = %q, want %q", gotDir, wantDir)
	}
}

// 关闭子进程后必须立刻被 Wait 收尸，不能留 Z 态僵尸。
func TestClientClose_ReapsProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process states")
	}
	client, err := StartSubprocessClientSpec(SubprocessSpec{
		Command: "sh",
		Args:    []string{"-c", "sleep 30"},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	pid := client.cmd.Process.Pid

	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	got := processState(t, pid)
	if got != "" && got != "gone" {
		t.Fatalf("process %d still present in state %q after Close (zombie?)", pid, got)
	}
}

// stdin 关闭后正常退出的路径不应触发强杀等待，Close 必须很快返回。
func TestClientClose_StdinEOFExitsQuickly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX")
	}
	client, err := StartSubprocessClientSpec(SubprocessSpec{
		Command: "sh",
		Args:    []string{"-c", "cat"}, // stdin EOF 即退出
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	start := time.Now()
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > closeGrace {
		t.Errorf("Close took %v; stdin EOF should exit well before the kill grace", elapsed)
	}
}

// ProcessID 必须反映真实子进程，供诊断与内存排查使用。
func TestClientProcessID(t *testing.T) {
	client, err := StartSubprocessClientSpec(SubprocessSpec{Command: "sh", Args: []string{"-c", "sleep 30"}})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer client.Close()

	if pid := client.ProcessID(); pid <= 0 {
		t.Fatalf("ProcessID = %d, want real pid", pid)
	}
	// 非 stdio 客户端没有子进程，必须返回 0 而不是 panic。
	if pid := NewHTTPClient("http://example.invalid").ProcessID(); pid != 0 {
		t.Errorf("http client ProcessID = %d, want 0", pid)
	}
}

func waitFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("file %s not created within %v", path, timeout)
}

// processState 返回 /proc/<pid>/status 的 State 字母；进程已消失返回 "gone"。
func processState(t *testing.T, pid int) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("/proc", itoa(pid), "status"))
	if err != nil {
		return "gone"
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "State:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				return fields[1]
			}
		}
	}
	return ""
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var digits []byte
	for v > 0 {
		digits = append([]byte{byte('0' + v%10)}, digits...)
		v /= 10
	}
	return string(digits)
}
