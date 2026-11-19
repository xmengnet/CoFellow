package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeFile 是测试用的小工具：写一个文件，失败直接 Fatal。
func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0644)
}

// nodePathForTest 返回可用的 node 路径；测试机没有 node 时跳过用例。
func nodePathForTest(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available on this machine")
	}
	return p
}

// processAlive 判断 pid 是否仍存活（僵尸算不存活：它已经退出，只等回收）。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "State:") {
			fields := strings.Fields(line)
			// Z 态已退出，只是还没被 Wait 收尸。
			if len(fields) >= 2 && fields[1] == "Z" {
				return false
			}
			return true
		}
	}
	return false
}

// waitFor 轮询等待条件成立；超时直接 Fatal。
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", timeout)
}
