package terminal

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/pkg/shell"
)

// newTestSession 用「最小 shell」启动测试会话，绕开用户的 shell 配置。
//
// 为什么不能直接 New：它起的是 login shell（bash/zsh -l），会 source
// .zshrc / .bashrc。开发者机器上常见 p10k + zinit + nvm + conda，
// 启动时间从毫秒到数秒不等，个别 rc 还会联网拉插件——测试于是偶发
// 「8 秒等不到提示符」，且失败率取决于谁的 dotfiles 更重。
//
// 这里固定成不进交互模式的 sh：
//   - POSIX：sh（无 -l、无 -i），PATH 给最短可用集合；
//   - Windows：cmd /c，ConPTY 下同样能回显。
//
// 环境变量一并收窄：HOME/ZDOTDIR 指到临时目录，即使 shell 意外读了
// rc 也读不到用户那份。
func newTestSession(t *testing.T, cols, rows int) (*Session, error) {
	t.Helper()
	home := t.TempDir()

	var spec shell.Spec
	if runtime.GOOS == "windows" {
		spec = shell.Spec{Path: "cmd.exe"}
	} else {
		sh := "/bin/sh"
		if _, err := os.Stat(sh); err != nil {
			sh = "sh"
		}
		spec = shell.Spec{Path: sh}
	}

	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("ENV", "")
	t.Setenv("BASH_ENV", "")
	t.Setenv("PROMPT_COMMAND", "")
	t.Setenv("PS1", "$ ")
	return newSessionWithSpec(t.TempDir(), cols, rows, spec)
}

// TestSessionRunsShellAndEchoes 验证真实 PTY 会话：能启动 shell、执行命令、
// 拿到带颜色的输出，并能把按键写回去。
func TestSessionRunsShellAndEchoes(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	sess, err := newTestSession(t, 100, 24)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer sess.Close()

	updated := make(chan struct{}, 1)
	sess.OnUpdate = func() {
		select {
		case updated <- struct{}{}:
		default:
		}
	}

	// 等 shell 打印首个提示符。
	waitFor(t, sess, "prompt", 8*time.Second, func(snap Snapshot) bool {
		return strings.TrimSpace(snapshotText(snap)) != ""
	})

	// 发一条带颜色的命令：printf 输出绿色 OK。
	if err := sess.Write([]byte("printf '\\033[32mOK_COLOR\\033[0m\\n'\r")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// 注意：shell 会把命令本身回显到屏幕上，所以不能只等文本出现——
	// 要等到「带绿色样式的 OK_COLOR」真正渲染出来，才说明命令执行完。
	hasGreen := func(snap Snapshot) bool {
		for _, line := range snap.Lines {
			for i, cell := range line {
				if cell.Ch != 'O' {
					continue
				}
				if i+8 <= len(line) && line[i].Style.Fg == 2 && !line[i].Style.DefaultFg {
					return true
				}
			}
		}
		return false
	}
	waitFor(t, sess, "green command output", 8*time.Second, func(snap Snapshot) bool {
		return strings.Contains(snapshotText(snap), "OK_COLOR") && hasGreen(snap)
	})

	snap := sess.Snapshot()
	if !hasGreen(snap) {
		t.Errorf("expected OK_COLOR to carry ANSI green (2), snapshot text:\n%s", snapshotText(snap))
	}

	if strings.Contains(snapshotText(snap), "\x1b[32m") {
		t.Errorf("escape sequence leaked into the grid")
	}

	if snap.Cols != 100 || snap.Rows != 24 {
		t.Errorf("expected 100x24 grid, got %dx%d", snap.Cols, snap.Rows)
	}
}

// TestSessionResize 验证 Resize 会同步 VT 网格尺寸。
func TestSessionResize(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	sess, err := newTestSession(t, 80, 20)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer sess.Close()

	sess.Resize(120, 40)
	snap := sess.Snapshot()
	if snap.Cols != 120 || snap.Rows != 40 {
		t.Fatalf("expected 120x40 after resize, got %dx%d", snap.Cols, snap.Rows)
	}
}

// TestSessionOutputListener 验证输出监听器能准确收到终端下发的原始流。
func TestSessionOutputListener(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	sess, err := newTestSession(t, 80, 20)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer sess.Close()

	var received strings.Builder
	var mu sync.Mutex
	cancel := sess.AddOutputListener(func(data []byte) {
		mu.Lock()
		defer mu.Unlock()
		received.Write(data)
	})

	_ = sess.Write([]byte("echo HELLO_PTY_STREAM\r"))
	deadline := time.Now().Add(5 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		mu.Lock()
		got := received.String()
		mu.Unlock()
		if strings.Contains(got, "HELLO_PTY_STREAM") {
			found = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !found {
		t.Fatal("did not receive HELLO_PTY_STREAM from listener")
	}

	// 验证注销后不再接收新输出
	cancel()
	mu.Lock()
	beforeLen := received.Len()
	mu.Unlock()

	_ = sess.Write([]byte("echo SHOULD_NOT_RECEIVE\r"))
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	afterLen := received.Len()
	mu.Unlock()
	if afterLen != beforeLen {
		t.Errorf("listener received data after cancel: was %d, now %d", beforeLen, afterLen)
	}
}

// TestShellName 覆盖 shell 短名的解析。
func TestShellName(t *testing.T) {
	cases := map[string]string{
		"/bin/zsh":            "zsh",
		"/usr/bin/bash":       "bash",
		"/bin/sh":             "sh",
		"/usr/local/bin/fish": "fish",
	}
	for in, want := range cases {
		if got := ShellName(in); got != want {
			t.Errorf("ShellName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSessionCloseIsIdempotent 验证重复 Close 不会 panic 或卡住。
func TestSessionCloseIsIdempotent(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	sess, err := newTestSession(t, 80, 20)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sess.Close()
	sess.Close()

	if err := sess.Write([]byte("echo hi\r")); err != nil {
		t.Errorf("Write after close should be a no-op, got %v", err)
	}
}

func snapshotText(snap Snapshot) string {
	var b strings.Builder
	for _, line := range snap.Lines {
		for _, cell := range line {
			b.WriteRune(cell.Ch)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func waitFor(t *testing.T, sess *Session, what string, timeout time.Duration, ok func(Snapshot) bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok(sess.Snapshot()) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; screen:\n%s", what, snapshotText(sess.Snapshot()))
}

// TestScrollbackKeepsScrolledLines 验证滚出屏幕的行会进入历史，
// 且 SnapshotAt(offset) 能翻回去看到它们（滚轮回看的数据源）。
func TestScrollbackKeepsScrolledLines(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	sess, err := newTestSession(t, 80, 10)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer sess.Close()

	waitFor(t, sess, "prompt", 8*time.Second, func(snap Snapshot) bool {
		return strings.TrimSpace(snapshotText(snap)) != ""
	})

	// 打印 60 行带编号的内容，足以把首个屏幕滚出去。
	if err := sess.Write([]byte("for i in $(seq 1 60); do echo LINE_$i; done\r")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	waitFor(t, sess, "tail of output", 10*time.Second, func(snap Snapshot) bool {
		return strings.Contains(snapshotText(snap), "LINE_60")
	})

	// 稍等一拍，让最后几帧快照把历史补齐（滚动检测按帧进行）。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && sess.Scrollback() < 40 {
		time.Sleep(20 * time.Millisecond)
	}
	if back := sess.Scrollback(); back < 40 {
		t.Fatalf("scrollback = %d lines, want at least 40 (60 lines printed on a 10-row screen)", back)
	}

	// 回看 30 行：窗口里应当是更早的编号，而不是实时屏幕上的 LINE_60。
	liveMax := maxLineNo(snapshotText(sess.Snapshot()))
	olderMax := maxLineNo(snapshotText(sess.SnapshotAt(30)))
	if olderMax < 0 {
		t.Fatalf("scrolled-back window has no numbered line:\n%s", snapshotText(sess.SnapshotAt(30)))
	}
	if olderMax >= liveMax {
		t.Fatalf("scrolled-back window should show older lines: older max=%d live max=%d", olderMax, liveMax)
	}
	if liveMax-olderMax < 10 {
		t.Fatalf("scrolling up 30 lines should go back far more than %d lines", liveMax-olderMax)
	}
	// 回看态隐藏光标。
	if snap := sess.SnapshotAt(5); snap.CursorVisible {
		t.Error("cursor must be hidden while scrolled back")
	}
}

// maxLineNo 从 "LINE_<n>" 文本里取出最大编号；没有返回 -1。
func maxLineNo(text string) int {
	best := -1
	for {
		i := strings.Index(text, "LINE_")
		if i < 0 {
			break
		}
		text = text[i+len("LINE_"):]
		n := 0
		j := 0
		for j < len(text) && text[j] >= '0' && text[j] <= '9' {
			n = n*10 + int(text[j]-'0')
			j++
		}
		if j > 0 && n > best {
			best = n
		}
	}
	return best
}
