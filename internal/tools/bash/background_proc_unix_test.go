//go:build !windows

package bash

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

// 停止必须杀掉整棵进程树：setsid 会把子孙放进另一个进程组，
// 只对原进程组发信号会留下孤儿（用户看到「任务没有实际关闭」）。
func TestBackgroundManager_StopKillsDetachedDescendants(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	pidFile := filepath.Join(t.TempDir(), "child.pid")
	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	// 子 shell 用 setsid 自建会话/进程组，再把 pid 写进文件，最后长睡。
	command := fmt.Sprintf(`setsid bash -c 'echo $$ > %s; exec sleep 300' & sleep 300`, pidFile)
	task, err := m.Start(ctx, command, "detached child", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	childPid := waitForPidFile(t, pidFile)
	if err := m.Stop(task.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitBackgroundDone(t, task)

	// SIGTERM 之后还有 SIGKILL 宽限期，写成轮询而不是一次性断言。
	deadline := time.Now().Add(6 * time.Second)
	for processAlive(childPid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(childPid, syscall.SIGKILL)
			t.Fatalf("detached descendant %d survived Stop", childPid)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitForPidFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(path); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(data))); convErr == nil && pid > 1 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid file %s never appeared", path)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// processAlive 把「已退出但尚未回收的僵尸」也算作不再运行。
func processAlive(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(stat))
	return len(fields) > 2 && fields[2] != "Z"
}
