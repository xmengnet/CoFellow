//go:build windows

package im

import (
	"errors"
	"syscall"
)

const (
	// processQueryLimitedInformation 是只读基本信息的最小权限
	// （比 PROCESS_QUERY_INFORMATION 更容易在低权限下成功）。
	processQueryLimitedInformation = 0x1000
	// stillActive 是 GetExitCodeProcess 表示「还没退出」的哨兵值。
	stillActive = 259
)

// processAlive 报告 pid 对应的进程是否存在（Windows 实现）。
//
// # 为什么不用 os.FindProcess + Signal(0)
//
// Go 在 Windows 上对除 SIGKILL 以外的信号一律返回 EWINDOWS，
// 所以 Signal(0) 这条 POSIX 惯用法在这里恒为「失败」——用它判活会把每个
// 活着的锁都当成陈旧锁，直接夺锁（两个进程同时 getUpdates）。
//
// 改用 OpenProcess + GetExitCodeProcess：
//   - ERROR_INVALID_PARAMETER：没有这个 pid，真陈旧；
//   - ERROR_ACCESS_DENIED：进程存在但不是我们的（系统进程/别的用户），
//     与 POSIX 的 EPERM 同理，**算活着**；
//   - 退出码 STILL_ACTIVE：活着。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		// 权限不足说明进程确实存在（我们只是看不到它）。
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)

	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		// 拿不到退出码时保守判活：误判「活着」只让 lock 残留一个 TTL 窗口，
		// 误判「死了」则会让两个进程同时抢同一个 bot。
		return true
	}
	return code == stillActive
}
