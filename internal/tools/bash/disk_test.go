package bash

import (
	"strings"
	"testing"
)

// TestDiskLossDiagnostic 覆盖空间/inode 两类阈值的判定与文案。
func TestDiskLossDiagnostic(t *testing.T) {
	enough := uint64(1 << 30)
	if got := diskLossDiagnostic(enough, 100_000, true); got != "" {
		t.Fatalf("healthy disk produced diagnostic: %q", got)
	}
	// 恰好等于阈值不算不足（与原版严格小于一致）。
	if got := diskLossDiagnostic(lowDiskFreeBytes, lowDiskFreeInodes, true); got != "" {
		t.Fatalf("threshold equality produced diagnostic: %q", got)
	}

	lowBytes := diskLossDiagnostic(1<<20, 100_000, true)
	if !strings.Contains(lowBytes, "可用空间仅 1.0 MiB") {
		t.Fatalf("low space text = %q", lowBytes)
	}
	lowInodes := diskLossDiagnostic(enough, 12, true)
	if !strings.Contains(lowInodes, "剩余 inode 仅 12") {
		t.Fatalf("low inode text = %q", lowInodes)
	}
	both := diskLossDiagnostic(1<<20, 12, true)
	if !strings.Contains(both, "可用空间仅") || !strings.Contains(both, "inode") {
		t.Fatalf("combined text = %q", both)
	}
	// Windows 没有 inode：即使传 0 也不能误报。
	if got := diskLossDiagnostic(enough, 0, false); got != "" {
		t.Fatalf("platform without inodes produced diagnostic: %q", got)
	}
}
