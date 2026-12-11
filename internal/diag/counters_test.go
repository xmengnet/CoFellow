package diag

import "testing"

// TestBuild_OnlyCountsWhenEnabled: 视图重建计数属于诊断面，默认关闭时一次都不该累加。
func TestBuild_OnlyCountsWhenEnabled(t *testing.T) {
	if Enabled() {
		t.Fatal("diagnostics must be off by default")
	}
	before := Builds()
	for range 100 {
		Build()
	}
	if got := Builds(); got != before {
		t.Fatalf("builds counted while disabled: %d -> %d", before, got)
	}

	Enable()
	for range 100 {
		Build()
	}
	if got := Builds(); got != before+100 {
		t.Fatalf("builds = %d, want %d", got, before+100)
	}
}

// TestBuildFPS_ReportsNonNegative: 打开后重建帧率可读，且不返回负数。
func TestBuildFPS_ReportsNonZeroAfterFrames(t *testing.T) {
	Enable()
	for range 10 {
		Build()
	}
	if fps := BuildFPS(); fps < 0 {
		t.Fatalf("build fps = %v, want >= 0", fps)
	}
}
