package dream

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LockTTL 锁过期时间（默认 1 小时，防止异常崩溃导致永久死锁）
const LockTTL = 1 * time.Hour

// ConsolidateLock 跨进程/跨窗口原子文件锁
type ConsolidateLock struct {
	lockPath string
}

// NewConsolidateLock 创建文件锁句柄
func NewConsolidateLock(baseDir string) *ConsolidateLock {
	return &ConsolidateLock{
		lockPath: filepath.Join(baseDir, ".consolidate-lock"),
	}
}

// TryLock 尝试获取文件锁，返回是否成功
func (l *ConsolidateLock) TryLock() (bool, error) {
	now := time.Now()
	content := fmt.Sprintf("%d\n%d\n", os.Getpid(), now.Unix())

	// 使用 O_CREATE|O_EXCL 原子创建
	file, err := os.OpenFile(l.lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err == nil {
		_, writeErr := file.WriteString(content)
		_ = file.Close()
		return writeErr == nil, writeErr
	}

	// 锁已存在，检查是否已过期 (Stale Lock)
	if os.IsExist(err) {
		info, statErr := os.Stat(l.lockPath)
		if statErr != nil {
			return false, statErr
		}

		if now.Sub(info.ModTime()) > LockTTL {
			// 锁超时，安全强制接管
			_ = os.Remove(l.lockPath)
			return l.TryLock()
		}

		// 锁仍有效且被其他进程持有
		return false, nil
	}

	return false, err
}

// Unlock 释放文件锁
func (l *ConsolidateLock) Unlock() error {
	data, err := os.ReadFile(l.lockPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	// 校验锁所有者是否为当前进程
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 0 {
		pid, _ := strconv.Atoi(lines[0])
		if pid != os.Getpid() {
			// 不是自己的锁，不能删除
			return nil
		}
	}

	return os.Remove(l.lockPath)
}
