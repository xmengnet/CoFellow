//go:build !windows

package bash

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// sigtermToSigkillDelay 是 SIGTERM 与 SIGKILL 之间的宽限期。
// 与原版 ZCode 的 BASH_SIGTERM_TO_SIGKILL_MS 一致。
const sigtermToSigkillDelay = 1500 * time.Millisecond

// posixProcessLookupTimeout 限制 `ps` 快照的等待时间；查表卡住时不能
// 让清理流程一起卡住（退化为只按进程组发信号）。
const posixProcessLookupTimeout = 500 * time.Millisecond

// configureBackgroundProcess 把命令放进独立进程组。
//
// 后台命令结束时只杀「根 shell」不够：它可能拉起 npm dev、vite 等
// 长跑子进程。独立进程组允许用 -pid 一次性终止整棵组。
func configureBackgroundProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killBackgroundProcess 终止整棵进程树。
//
// 只对 -pid 发一个 SIGKILL 不够：bash 的 job control、pipeline、xargs、
// PTY 都能把 worker 放进**另一个**进程组（Gradle / Kotlin daemon、
// `npm run` 里自带 setsid 的脚本都是例子），这些孤儿会继续写文件、占端口，
// 用户看到的就是「点了停止，任务还在跑」。
//
// 两阶段（对齐原版 process-tree.ts）：
//  1. 对根进程组与当时的 PPID 后代各发一次 SIGTERM，给命令收尾的机会；
//  2. 宽限期后仍在的（组或后代）改发 SIGKILL。
//
// 两个阶段各自重新取 PPID 快照，不跨阶段记忆进程身份——pid 可能已被复用。
func killBackgroundProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	rootPid := cmd.Process.Pid
	signalProcessTree(rootPid, syscall.SIGTERM)
	go func() {
		time.Sleep(sigtermToSigkillDelay)
		signalProcessTree(rootPid, syscall.SIGKILL)
	}()
}

// signalProcessTree 向 rootPid 的进程组与它的 PPID 后代发送信号。
func signalProcessTree(rootPid int, signal syscall.Signal) {
	if rootPid <= 1 {
		return
	}
	// 快照必须先取：根进程一退，后代会被 init 收养，PPID 链就断了。
	descendants := posixDescendantPids(rootPid)
	if processGroupAlive(rootPid) {
		_ = syscall.Kill(-rootPid, signal)
	} else {
		// 组已空（组长退出且没有留下成员）：至少命中可能仍活着的根进程。
		_ = syscall.Kill(rootPid, signal)
	}
	for _, pid := range descendants {
		// 后代可能已自然退出，或已被同组信号回收。
		_ = syscall.Kill(pid, signal)
	}
}

// processGroupAlive 报告进程组是否还有成员。
// kill(-pgid, 0) 的 EPERM 同样说明组存在，只是没有权限（同机其它用户的进程）。
func processGroupAlive(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || err == syscall.EPERM
}

// posixDescendantPids 用一次 `ps` 快照收集 rootPid 的全部后代 pid。
//
// 查表失败（没有 ps、超时）时退化为空集合：根进程组信号仍会发出，
// 只是少了「跨进程组的孤儿」这一层保障。
func posixDescendantPids(rootPid int) []int {
	ctx, cancel := context.WithTimeout(context.Background(), posixProcessLookupTimeout)
	defer cancel()
	// cwd 固定为 "/"：命令可能删掉了自己的工作目录，会让 ps 启动失败。
	cmd := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=", "-o", "ppid=")
	cmd.Dir = "/"
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	childrenByParent := make(map[int][]int, 64)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		pid, pidErr := strconv.Atoi(fields[0])
		parentPid, ppidErr := strconv.Atoi(fields[1])
		if pidErr != nil || ppidErr != nil {
			continue
		}
		childrenByParent[parentPid] = append(childrenByParent[parentPid], pid)
	}

	var descendants []int
	seen := map[int]bool{rootPid: true}
	queue := []int{rootPid}
	for len(queue) > 0 {
		parentPid := queue[0]
		queue = queue[1:]
		for _, child := range childrenByParent[parentPid] {
			if child <= 1 || seen[child] {
				continue
			}
			seen[child] = true
			descendants = append(descendants, child)
			queue = append(queue, child)
		}
	}
	return descendants
}
