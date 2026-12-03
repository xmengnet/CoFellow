//go:build !windows

package bash

import "syscall"

// diskStats 读取输出目录所在文件系统的可用字节与 inode。
// syscall.Statfs 在各 POSIX 平台都是纯 Go 系统调用，不引入 CGO。
func diskStats(path string) (freeBytes uint64, freeInodes uint64, hasInodes bool, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), uint64(st.Ffree), true, nil
}
