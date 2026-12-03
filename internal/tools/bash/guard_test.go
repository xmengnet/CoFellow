package bash

import (
	"strings"
	"testing"
)

// TestCheckForegroundSleep 覆盖原版「前台 sleep 拦截」的判定边界：
// 只拦第一个顶层元素、剥掉简单命令重定向、不拦短 sleep 与非 sleep 命令。
func TestCheckForegroundSleep(t *testing.T) {
	blocked := []string{
		"sleep 30",
		"sleep 25",
		"sleep 25.0",
		"sleep 30; echo done",
		"sleep 30 && echo done",
		"sleep 30 > /dev/null",
		"  sleep 30  ",
		"sleep 30\necho done",
	}
	for _, cmd := range blocked {
		if err := checkForegroundSleep(cmd); err == nil {
			t.Errorf("checkForegroundSleep(%q) = nil, want block", cmd)
		} else if !strings.Contains(err.Error(), "Blocked:") {
			t.Errorf("checkForegroundSleep(%q) error = %v, want Blocked prefix", cmd, err)
		}
	}

	allowed := []string{
		"sleep 24",
		"sleep 25s",
		"sleep .5",
		"/bin/sleep 30",
		"timeout 40 sleep 30",
		"echo a; sleep 30",
		"FOO=1 sleep 30",
		"! sleep 30",
		"time sleep 30",
		"echo sleep 30",
		`echo "a;b"; sleep 30`,
		"sleep",
		"sleep abc",
	}
	for _, cmd := range allowed {
		if err := checkForegroundSleep(cmd); err != nil {
			t.Errorf("checkForegroundSleep(%q) = %v, want nil", cmd, err)
		}
	}
}

// TestCheckForegroundSleepReason 覆盖拒绝文案：单独 sleep 与后续命令两种形态。
func TestCheckForegroundSleepReason(t *testing.T) {
	err := checkForegroundSleep("sleep 30")
	if err == nil || !strings.Contains(err.Error(), "standalone sleep 30") {
		t.Fatalf("standalone reason missing: %v", err)
	}
	err = checkForegroundSleep("sleep 25.0; echo done")
	if err == nil || !strings.Contains(err.Error(), "sleep 25 followed by: echo done") {
		t.Fatalf("followed-by reason missing: %v", err)
	}
}

// TestClampForegroundTimeout 覆盖默认值、上限与环境变量覆盖。
func TestClampForegroundTimeout(t *testing.T) {
	t.Setenv(envDefaultTimeout, "")
	t.Setenv(envMaxTimeout, "")
	if got := clampForegroundTimeout(0); got != defaultForegroundTimeoutMs {
		t.Fatalf("default = %d, want %d", got, defaultForegroundTimeoutMs)
	}
	if got := clampForegroundTimeout(1_000_000); got != maxForegroundTimeoutMs {
		t.Fatalf("clamped = %d, want %d", got, maxForegroundTimeoutMs)
	}
	if got := clampForegroundTimeout(90_000); got != 90_000 {
		t.Fatalf("unchanged = %d, want 90000", got)
	}

	t.Setenv(envDefaultTimeout, "30000")
	t.Setenv(envMaxTimeout, "45000")
	if got := clampForegroundTimeout(0); got != 30_000 {
		t.Fatalf("env default = %d, want 30000", got)
	}
	if got := clampForegroundTimeout(60_000); got != 45_000 {
		t.Fatalf("env max = %d, want 45000", got)
	}

	// 上限小于默认值时以默认值为下限，否则每次调用都会被截断。
	t.Setenv(envDefaultTimeout, "90000")
	t.Setenv(envMaxTimeout, "10000")
	if got := clampForegroundTimeout(0); got != 90_000 {
		t.Fatalf("max below default: got %d, want 90000", got)
	}

	// 非法值忽略，回到内置策略。
	t.Setenv(envDefaultTimeout, "abc")
	t.Setenv(envMaxTimeout, "-5")
	if got := clampForegroundTimeout(0); got != defaultForegroundTimeoutMs {
		t.Fatalf("invalid env: got %d, want %d", got, defaultForegroundTimeoutMs)
	}
}

// TestTimeoutAutoBackgroundEligible 对齐原版：只有首个原始 token 是 sleep 才不转后台。
func TestTimeoutAutoBackgroundEligible(t *testing.T) {
	cases := map[string]bool{
		"sleep 1":         false,
		"sleep 1; echo x": false,
		"echo x; sleep 1": true,
		"FOO=1 sleep 1":   true,
		"/bin/sleep 30":   true,
		"go test ./...":   true,
	}
	for cmd, want := range cases {
		if got := timeoutAutoBackgroundEligible(cmd); got != want {
			t.Errorf("timeoutAutoBackgroundEligible(%q) = %v, want %v", cmd, got, want)
		}
	}
}
