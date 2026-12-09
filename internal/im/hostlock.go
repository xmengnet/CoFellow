package im

// hostlock.go：IM 适配器的单实例锁（~/.cofellow/bots.lock）。
//
// # 为什么需要
//
// Telegram 的 getUpdates 是**单消费者**语义：两个进程同时 long-poll，平台会
// 对其中一个返回 409 Conflict，取到的消息还会在两进程间随机分配。桌面版虽然
// 有 mygo 的进程级单实例锁，但用户可能同时跑桌面版与 cmd/remote、或残留一个
// 没退干净的旧进程——那时两台「宿主」各启动一份适配器，表现是
// 「机器人时不时不回话」，日志里全是 409，很难联想到是双开。
//
// 这里用文件锁把「谁在跑适配器」变成可判定的：抢不到就明确记一条日志退出，
// 而不是让两个进程互相踩。
//
// # 为什么用 PID 判活而不是单纯 TTL
//
// 只靠 TTL 意味着「进程活着但超过 TTL」时会被夺锁，那是必然发生的正常场景
// （用户开了两天的桌面）。PID 判活给出的是确切事实：那个进程没了才算陈旧。
// TTL 只兜住「锁文件写了半截就被杀掉」的极端情况（内容解析不出 PID）。

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BotLockFileName 是单实例锁文件名，位于 AppHome 下。
const BotLockFileName = "bots.lock"

// lockGarbageTTL 是「锁文件内容不可解析」时的判陈旧窗口。
//
// 文件是 O_EXCL 创建后立刻写入 PID，读到半截说明写入过程中进程崩了
// （或磁盘满）。此时没有 PID 可判活，只能按时间兜底；
// 10 分钟远超「创建 + 写几十字节」，正常路径绝不会误判。
const lockGarbageTTL = 10 * time.Minute

// ErrHostBusy 表示已有另一个进程持着适配器锁。
//
// 宿主应当把它当作可预期的「跳过一次」而不是致命错误：记一条日志，
// 然后正常启动自己的其余功能（桌面 UI 不受影响）。
var ErrHostBusy = errors.New("im: 另一个 CoFellow 进程正在运行 IM 适配器")

// instanceLock 是本进程持有的适配器锁。
type instanceLock struct {
	path string
	pid  int
}

// acquireInstanceLock 抢锁。path 为空表示不启用锁（测试/单机调试用）。
//
// 抢不到时返回包装了 ErrHostBusy 的错误，调用方可用 errors.Is 判定。
func acquireInstanceLock(path string) (*instanceLock, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		// 0700：锁文件只对当前用户可见，避免把「谁在用 bot」暴露给同机其他账号。
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("im: 创建锁目录 %q: %w", dir, err)
		}
	}

	// 两次尝试：第一次被陈旧锁挡住时，清掉陈旧锁后再试一次。
	// 不做循环重试——真的被别人持着时，重试只会变成忙等。
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			content := fmt.Sprintf("%d\n%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
			if _, werr := f.WriteString(content); werr != nil {
				_ = f.Close()
				_ = os.Remove(path)
				return nil, fmt.Errorf("im: 写锁文件 %q: %w", path, werr)
			}
			if cerr := f.Close(); cerr != nil {
				_ = os.Remove(path)
				return nil, fmt.Errorf("im: 关闭锁文件 %q: %w", path, cerr)
			}
			return &instanceLock{path: path, pid: os.Getpid()}, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("im: 创建锁文件 %q: %w", path, err)
		}

		pid, stale := lockIsStale(path)
		if !stale {
			return nil, fmt.Errorf("%w（锁文件 %s，持有者 pid=%d）", ErrHostBusy, path, pid)
		}
		// 陈旧锁：删掉重试。删除失败（权限/并发）就让下一次 O_EXCL 报错。
		_ = os.Remove(path)
		lastErr = fmt.Errorf("%w（锁文件 %s，持有者 pid=%d）", ErrHostBusy, path, pid)
	}
	return nil, lastErr
}

// lockIsStale 判定现有锁是否可夺，并返回其中记录的 pid（读不到时为 0）。
func lockIsStale(path string) (pid int, stale bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		// 读不到就当陈旧：下一步 O_EXCL 会给出真实结论（要么成功建新的，
		// 要么再报已存在），不会因为这里猜错而把活着的锁抢掉。
		return 0, true
	}
	if p, ok := parseLockPID(data); ok && p > 0 {
		return p, !processAlive(p)
	}
	// 内容不可解析：按写入时间兜底。
	info, statErr := os.Stat(path)
	if statErr != nil {
		return 0, true
	}
	return 0, time.Since(info.ModTime()) > lockGarbageTTL
}

// parseLockPID 从锁文件内容里取第一行的 PID。
func parseLockPID(data []byte) (int, bool) {
	line := string(data)
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	p, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || p <= 0 {
		return 0, false
	}
	return p, true
}

// release 释放锁。只删自己写的那个文件：进程被夺锁后不能把新持有者的锁删掉。
func (l *instanceLock) release() {
	if l == nil || l.path == "" {
		return
	}
	if pid, _ := lockIsStale(l.path); pid != 0 && pid != l.pid {
		// 锁已换主（自己的锁被判陈旧夺走，或本进程已重启换 PID）：不动它。
		return
	}
	_ = os.Remove(l.path)
}
