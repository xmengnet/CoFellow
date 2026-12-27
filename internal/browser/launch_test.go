package browser

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// 默认启动参数必须静音：headless 播放音频时用户无法手动静音。
func TestDefaultLaunchOptions_MuteAudio(t *testing.T) {
	opts := DefaultLaunchOptions()
	if !opts.MuteAudio {
		t.Fatal("默认必须静音（--mute-audio）")
	}
}

// 白名单参数必须放行；危险参数必须拒绝。
func TestValidateLaunchArgs(t *testing.T) {
	allowed := []string{
		"--autoplay-policy=no-user-gesture-required",
		"--use-angle=swiftshader",
		"--use-gl=angle",
		"--enable-unsafe-swiftshader",
		"--ignore-gpu-blocklist",
		"--disable-gpu",
		"--window-size=1280,720",
		"--lang=zh-CN",
		"--proxy-server=http://127.0.0.1:7890",
	}
	if err := ValidateLaunchArgs(allowed); err != nil {
		t.Fatalf("白名单参数被拒绝：%v", err)
	}

	denied := []string{
		"--user-data-dir=/tmp/x",
		"--remote-debugging-port=9222",
		"--headless",
		"--mute-audio",
		"--no-sandbox",
		"--disable-web-security",
		"--ignore-certificate-errors",
		"--allow-running-insecure-content",
	}
	for _, arg := range denied {
		if err := ValidateLaunchArgs([]string{arg}); err == nil {
			t.Errorf("危险参数 %q 必须被拒绝", arg)
		}
	}
}

// 会话名必须被限制在安全字符集内，避免路径穿越。
func TestSanitizeSessionName(t *testing.T) {
	cases := map[string]string{
		"default":       "default",
		"my-session":    "my-session",
		"a/b":           "a-b",
		"../etc/passwd": "etc-passwd",
		"":              "default",
		"...":           "default",
	}
	for in, want := range cases {
		if got := sanitizeSessionName(in); got != want {
			t.Errorf("sanitizeSessionName(%q) = %q, want %q", in, got, want)
		}
	}
}

// 默认会话沿用历史 browser-profile；其它会话隔离到 browser-sessions/<name>。
func TestDefaultProfileDir(t *testing.T) {
	dir := t.TempDir()
	config.SetCustomAppHome(dir)
	defer config.ResetAppHome()
	def := DefaultProfileDir("default")
	if !strings.HasSuffix(def, "browser-profile") {
		t.Errorf("默认会话目录 = %q，应以 browser-profile 结尾", def)
	}
	other := DefaultProfileDir("work")
	if !strings.Contains(other, "browser-sessions") || !strings.HasSuffix(other, "work") {
		t.Errorf("其它会话目录 = %q，应在 browser-sessions/work", other)
	}
}

// 无图形环境时必须强制 headless。
func TestEffectiveHeaded_NoDisplay(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	opts := LaunchOptions{Headed: true}
	if opts.EffectiveHeaded() {
		t.Fatal("无图形环境时必须强制 headless")
	}
}
