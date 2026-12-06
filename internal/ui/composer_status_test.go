package ui

import (
	"strings"
	"testing"
	"time"
)

// TestBackgroundElapsedLabel 覆盖活跃任务行的紧凑时长文案。
// 回归点：文案不允许出现空格（「1 分 25 秒」会在 300px 面板的窄列里
// 折成两行），且整分钟/整小时不补零。
func TestBackgroundElapsedLabel(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{500 * time.Millisecond, "<1秒"},
		{10 * time.Second, "10秒"},
		{60 * time.Second, "1分"},
		{85 * time.Second, "1分25秒"},
		{3600 * time.Second, "1时"},
		{3725 * time.Second, "1时2分"},
	}
	for _, tt := range cases {
		got := backgroundElapsedLabel(tt.d)
		if got != tt.want {
			t.Errorf("backgroundElapsedLabel(%v) = %q, want %q", tt.d, got, tt.want)
		}
		if strings.Contains(got, " ") {
			t.Errorf("backgroundElapsedLabel(%v) = %q, must not contain spaces", tt.d, got)
		}
	}
}
