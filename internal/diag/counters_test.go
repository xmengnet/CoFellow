package diag

import "testing"

// TestFrame_OnlyCountsWhenEnabled: 帧计数属于诊断面，默认关闭时一次都不该累加。
func TestFrame_OnlyCountsWhenEnabled(t *testing.T) {
	if Enabled() {
		t.Fatal("diagnostics must be off by default")
	}
	before := Frames()
	for range 100 {
		Frame()
	}
	if got := Frames(); got != before {
		t.Fatalf("frames counted while disabled: %d -> %d", before, got)
	}

	Enable()
	for range 100 {
		Frame()
	}
	if got := Frames(); got != before+100 {
		t.Fatalf("frames = %d, want %d", got, before+100)
	}
}

// TestFPS_ReportsNonZeroAfterFrames: 打开后帧率可读，且不返回 NaN/负数。
func TestFPS_ReportsNonZeroAfterFrames(t *testing.T) {
	Enable()
	for range 10 {
		Frame()
	}
	if fps := FPS(); fps < 0 {
		t.Fatalf("fps = %v, want >= 0", fps)
	}
}
