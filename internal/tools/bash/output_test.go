package bash

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func outputFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(path, ".log") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk output dir: %v", err)
	}
	return files
}

// 小输出完整进入结果后删除文件：普通命令不应该每次都在磁盘留一份日志。
func TestBashTool_ForegroundInlinesSmallOutputAndDeletesFile(t *testing.T) {
	root := t.TempDir()
	m := NewBackgroundManager(root)
	defer m.Close()

	tool := &BashTool{WorkDir: t.TempDir(), Background: m}
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"command":"printf ok","timeout":5000}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "ok" {
		t.Fatalf("output = %q, want ok", out)
	}
	if files := outputFiles(t, root); len(files) != 0 {
		t.Fatalf("small output left %d file(s): %v", len(files), files)
	}
}

// 超过调度器上限的中等输出：正文完整返回，并在末尾附上完整文件路径供模型按需读取。
func TestBashTool_ForegroundMediumOutputKeepsFileWithPath(t *testing.T) {
	root := t.TempDir()
	m := NewBackgroundManager(root)
	defer m.Close()

	tool := &BashTool{WorkDir: t.TempDir(), Background: m}
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"command":"seq 1 3000","timeout":10000}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(out) <= contextInlineBytes {
		t.Fatalf("medium output = %d bytes, want > %d", len(out), contextInlineBytes)
	}
	if !strings.Contains(out, "完整输出见") {
		t.Fatalf("medium output missing file hint:\n%s", out)
	}
	files := outputFiles(t, root)
	if len(files) != 1 {
		t.Fatalf("got %d output file(s), want 1", len(files))
	}
}

// 超过 30KB 的输出只回读头部，完整内容留在文件里。
func TestBashTool_ForegroundBoundsLargeOutputAndKeepsFile(t *testing.T) {
	root := t.TempDir()
	m := NewBackgroundManager(root)
	defer m.Close()

	tool := &BashTool{WorkDir: t.TempDir(), Background: m}
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"command":"seq 1 20000","timeout":10000}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(out) > inlineOutputBytes+1024 {
		t.Fatalf("output = %d bytes, want bounded near %d", len(out), inlineOutputBytes)
	}
	if !strings.Contains(out, "完整输出见") {
		t.Fatalf("large output missing file hint:\n%s", out[:min(len(out), 200)])
	}

	files := outputFiles(t, root)
	if len(files) != 1 {
		t.Fatalf("got %d output file(s), want 1", len(files))
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read full output: %v", err)
	}
	if len(data) <= inlineOutputBytes {
		t.Fatalf("retained file = %d bytes, want full output", len(data))
	}
	if !bytes.HasPrefix(data, []byte("1\n2\n")) {
		t.Fatalf("retained file does not start with command output: %q", data[:16])
	}
}

// watchdog 严格超过阈值时终止进程；检查失败/未超限时不误杀。
func TestWatchOutputFile_KillsWhenOverLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.log")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 64), 0o600); err != nil {
		t.Fatalf("write output file: %v", err)
	}

	cmd := exec.Command("sleep", "30")
	configureBackgroundProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}

	done := make(chan struct{})
	hit := make(chan struct{}, 1)
	go watchOutputFile(path, cmd, done, 20*time.Millisecond, 32, func() {
		hit <- struct{}{}
	})

	select {
	case <-hit:
	case <-time.After(2 * time.Second):
		close(done)
		_ = cmd.Process.Kill()
		t.Fatal("watchdog did not fire on over-limit file")
	}
	close(done)

	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case <-wait:
	case <-time.After(3 * time.Second):
		t.Fatal("process was not terminated by watchdog")
	}
}

// 超时可转后台的命令：前台立即返回，进程脱离原 timeout 继续运行。
func TestBashTool_TimeoutPromotesEligibleCommandToBackground(t *testing.T) {
	root := t.TempDir()
	m := NewBackgroundManager(root)
	defer m.Close()
	tool := &BashTool{WorkDir: t.TempDir(), Background: m}

	start := time.Now()
	out, err := tool.Execute(context.Background(), json.RawMessage(
		`{"command":"printf start; sleep 2; printf done","timeout":100}`,
	))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("promotion blocked for %v", elapsed)
	}
	if !strings.Contains(out, "now running in background") {
		t.Fatalf("startup message missing promotion hint:\n%s", out)
	}

	snaps := m.Snapshot("")
	if len(snaps) != 1 {
		t.Fatalf("got %d background task(s), want 1", len(snaps))
	}
	task := snaps[0]
	if !task.Running {
		t.Fatal("promoted task should still be running")
	}

	// 原 timeout 已过：进程必须仍然存活，说明 deadline 已被解除。
	time.Sleep(300 * time.Millisecond)
	snaps = m.Snapshot("")
	if len(snaps) != 1 || !snaps[0].Running {
		t.Fatalf("promoted task killed by original timeout: %+v", snaps)
	}

	if err := m.Stop(task.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s := m.Snapshot("")
		if len(s) == 1 && !s[0].Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	data, err := os.ReadFile(task.OutputPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !strings.Contains(string(data), "start") {
		t.Fatalf("output file missing early output: %q", data)
	}
}

// sleep 开头的命令不转后台：超时仍然终止并返回超时错误。
func TestBashTool_TimeoutDoesNotPromoteSleepCommand(t *testing.T) {
	root := t.TempDir()
	m := NewBackgroundManager(root)
	defer m.Close()
	tool := &BashTool{WorkDir: t.TempDir(), Background: m}

	start := time.Now()
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"command":"sleep 5","timeout":100}`))
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("want timeout error, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("sleep command was not terminated promptly: %v", elapsed)
	}
	if snaps := m.Snapshot(""); len(snaps) != 0 {
		t.Fatalf("sleep command must not be promoted: %+v", snaps)
	}
}

// 父轮次取消走终止路径，而不是转后台继续运行。
func TestBashTool_ParentCancelDoesNotPromote(t *testing.T) {
	root := t.TempDir()
	m := NewBackgroundManager(root)
	defer m.Close()
	tool := &BashTool{WorkDir: t.TempDir(), Background: m}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	_, err := tool.Execute(ctx, json.RawMessage(`{"command":"printf start; sleep 5","timeout":10000}`))
	if err == nil {
		t.Fatal("cancelled command should return an error")
	}
	if snaps := m.Snapshot(""); len(snaps) != 0 {
		t.Fatalf("cancelled command must not be promoted: %+v", snaps)
	}
}

// 输出面板只读尾部：小文件全量返回，大文件从 rune 边界截取最后一段。
func TestReadOutputTail(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "small.log")
	if err := os.WriteFile(small, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write small: %v", err)
	}
	text, size, truncated, err := ReadOutputTail(small, 32)
	if err != nil {
		t.Fatalf("ReadOutputTail small: %v", err)
	}
	if text != "hello" || size != 5 || truncated {
		t.Fatalf("small = (%q, %d, %v), want (hello, 5, false)", text, size, truncated)
	}

	large := filepath.Join(dir, "large.log")
	// 前缀 100 字节 ASCII + 中文尾部：按字节切必须回退到字符边界。
	content := strings.Repeat("x", 100) + "结尾内容"
	if err := os.WriteFile(large, []byte(content), 0o600); err != nil {
		t.Fatalf("write large: %v", err)
	}
	text, size, truncated, err = ReadOutputTail(large, 10)
	if err != nil {
		t.Fatalf("ReadOutputTail large: %v", err)
	}
	if !truncated || size != int64(len(content)) {
		t.Fatalf("large = (%v, %d), want truncated at %d bytes", truncated, size, len(content))
	}
	if !utf8.ValidString(text) {
		t.Fatalf("tail is not valid UTF-8: %q", text)
	}
	if !strings.HasSuffix(content, text) {
		t.Fatalf("tail %q is not a suffix of the file", text)
	}

	if _, _, _, err := ReadOutputTail(filepath.Join(dir, "missing.log"), 16); err == nil {
		t.Fatal("missing file should return an error")
	}
}

// 超限终态要进入模型可见摘要，而不是落成普通失败或静默取消。
func TestBackgroundTask_SummaryReportsOutputLimit(t *testing.T) {
	task := &BackgroundTask{
		ID:          "bg_1",
		Command:     "yes",
		Description: "write forever",
		finished:    true,
		outputLimit: true,
		exitCode:    -1,
	}
	if got := task.Summary(); !strings.Contains(got, "exceeded 5GB") {
		t.Fatalf("summary = %q, want output limit reason", got)
	}
}
