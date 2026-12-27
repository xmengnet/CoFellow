package main

import (
	"testing"
	"time"
)

// 参数解析：会话、headed、cdp、launch-arg、no-mute-audio、full、submit。
func TestParseBrowserOptions(t *testing.T) {
	opts, err := parseBrowserOptions([]string{
		"--session", "work",
		"--headed",
		"--cdp", "9222",
		"--launch-arg", "--autoplay-policy=no-user-gesture-required",
		"--launch-arg=--use-angle=swiftshader",
		"--no-mute-audio",
		"--full",
		"--submit",
		"https://example.com",
	})
	if err != nil {
		t.Fatalf("parseBrowserOptions: %v", err)
	}
	if opts.Session != "work" || !opts.Headed || opts.CDP != "9222" ||
		!opts.NoMuteAudio || !opts.Full || !opts.Submit {
		t.Fatalf("解析结果错误：%+v", opts)
	}
	if len(opts.LaunchArgs) != 2 {
		t.Fatalf("LaunchArgs = %v", opts.LaunchArgs)
	}
	if len(opts.Positional) != 1 || opts.Positional[0] != "https://example.com" {
		t.Fatalf("Positional = %v", opts.Positional)
	}
}

// 默认会话名是 default。
func TestParseBrowserOptions_DefaultSession(t *testing.T) {
	opts, err := parseBrowserOptions(nil)
	if err != nil {
		t.Fatalf("parseBrowserOptions: %v", err)
	}
	if opts.Session != "default" {
		t.Fatalf("默认会话 = %q，want default", opts.Session)
	}
}

// 未知选项必须报错，而不是被当成位置参数。
func TestParseBrowserOptions_UnknownFlag(t *testing.T) {
	if _, err := parseBrowserOptions([]string{"--bogus"}); err == nil {
		t.Fatal("未知选项必须报错")
	}
}

// 端口号补成 http://127.0.0.1:<port>；完整 URL 原样保留。
func TestNormalizeCDP(t *testing.T) {
	cases := map[string]string{
		"9222":                              "http://127.0.0.1:9222",
		"http://127.0.0.1:9222":             "http://127.0.0.1:9222",
		"ws://127.0.0.1:9222/devtools/browser/abc": "ws://127.0.0.1:9222/devtools/browser/abc",
		"":                                  "",
	}
	for in, want := range cases {
		if got := normalizeCDP(in); got != want {
			t.Errorf("normalizeCDP(%q) = %q, want %q", in, got, want)
		}
	}
}

// watchdog 子命令由 StartWatchdog 以 `browser watchdog <session> <timeout>`
// 拉起：会话名与空闲时长都是位置参数。若误读 --session（默认 default），
// 命名会话的 watchdog 会去盯 default，命名会话永远不会被空闲回收。
func TestWatchdogTarget(t *testing.T) {
	opts, err := parseBrowserOptions([]string{"work", "90s"})
	if err != nil {
		t.Fatalf("parseBrowserOptions: %v", err)
	}
	session, timeout := watchdogTarget(opts)
	if session != "work" {
		t.Fatalf("watchdog session = %q, want work", session)
	}
	if timeout != 90*time.Second {
		t.Fatalf("watchdog timeout = %v, want 90s", timeout)
	}

	// 只给会话名时，空闲时长退回默认值。
	opts, err = parseBrowserOptions([]string{"work"})
	if err != nil {
		t.Fatalf("parseBrowserOptions: %v", err)
	}
	session, timeout = watchdogTarget(opts)
	if session != "work" || timeout != browserIdleTimeout {
		t.Fatalf("watchdog target = (%q, %v), want (work, %v)", session, timeout, browserIdleTimeout)
	}
}
