package bash

import "fmt"

// 输出丢失的磁盘空间诊断阈值（对齐原版 ZCode）：
// 命令非零退出却完全没有输出时，先别急着说「命令没打印任何东西」——
// ENOSPC 会让 write 失败而进程仍以业务错误码退出，输出文件因此是空的。
const (
	lowDiskFreeBytes  = uint64(10 << 20) // 10 MiB
	lowDiskFreeInodes = uint64(1000)
)

// outputLossDiagnostic 在输出目录空间/inode 不足时返回诊断文案，否则空串。
// 任何探测失败都静默返回空串：诊断是附加信息，不能覆盖真实退出结果。
func outputLossDiagnostic(dir string) string {
	freeBytes, freeInodes, hasInodes, err := diskStats(dir)
	if err != nil {
		return ""
	}
	return diskLossDiagnostic(freeBytes, freeInodes, hasInodes)
}

// diskLossDiagnostic 是纯判定+文案：单独拆出来便于覆盖「空间不足」
// 这种无法在测试机上真实构造的分支。
func diskLossDiagnostic(freeBytes, freeInodes uint64, hasInodes bool) string {
	lowBytes := freeBytes < lowDiskFreeBytes
	lowInodes := hasInodes && freeInodes < lowDiskFreeInodes
	if !lowBytes && !lowInodes {
		return ""
	}
	reason := ""
	switch {
	case lowBytes && lowInodes:
		reason = fmt.Sprintf("可用空间仅 %.1f MiB、剩余 inode 仅 %d", float64(freeBytes)/(1<<20), freeInodes)
	case lowBytes:
		reason = fmt.Sprintf("可用空间仅 %.1f MiB", float64(freeBytes)/(1<<20))
	default:
		reason = fmt.Sprintf("剩余 inode 仅 %d", freeInodes)
	}
	return fmt.Sprintf(
		"\n\n[输出为空可能因磁盘空间不足：%s（阈值 %d MiB / %d inode）。请清理磁盘后重试。]",
		reason, lowDiskFreeBytes>>20, lowDiskFreeInodes,
	)
}
