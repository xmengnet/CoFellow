//go:build windows

package bash

import (
	"syscall"
	"unsafe"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceEx = kernel32.NewProc("GetDiskFreeSpaceExW")
)

// diskStats 通过 kernel32!GetDiskFreeSpaceExW 读取可用空间。
// Windows 没有 inode 概念，hasInodes 固定为 false。
func diskStats(path string) (freeBytes uint64, freeInodes uint64, hasInodes bool, err error) {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false, err
	}
	var available, total, totalFree uint64
	ok, _, callErr := procGetDiskFreeSpaceEx.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&available)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if ok == 0 {
		return 0, 0, false, callErr
	}
	return available, 0, false, nil
}
