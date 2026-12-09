package config

import (
	"os"
	"path/filepath"
	"testing"
)

// bots_test.go：IM 平台接入配置段（bots.go）的读盘/收敛/热更契约。

// TestBots_DefaultConfigHasNoPlatform 缺省配置不得自带任何启用平台。
//
// 这条断言保护的是「新装用户不会因为升级突然冒出一个能操作本机的机器人」：
// BotsConfig 只要默认 Enabled 为真，宿主就会拉起 adapter。
func TestBots_DefaultConfigHasNoPlatform(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Bots.AnyReady() {
		t.Fatalf("default config must not enable any bot platform: %+v", cfg.Bots)
	}
	if got := cfg.Bots.EnabledPlatforms(); len(got) != 0 {
		t.Fatalf("EnabledPlatforms = %v, want empty", got)
	}
	// 审批默认关闭：这是「bot 不能在本机执行任意命令」的默认保险。
	if cfg.Bots.Telegram.AllowApproval || cfg.Bots.Feishu.AllowApproval {
		t.Fatal("allow approval must default to false")
	}
}

// TestBots_LoadConfigPicksUpExternalJSON 外部改写 config.json 后 LoadConfig
// 必须读到新值（热重载的读盘侧契约）。
func TestBots_LoadConfigPicksUpExternalJSON(t *testing.T) {
	dir := useTempAppHome(t)
	raw := `{
  "bots": {
    "telegram": {
      "enabled": true,
      "token": "  123:abc  ",
      "workspacePath": "~/proj",
      "allowApproval": true
    },
    "feishu": {
      "enabled": true,
      "appId": "cli_x",
      "appSecret": "sec"
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.Bots.TelegramReady() {
		t.Fatal("telegram should be ready after loading credentials")
	}
	// 首尾空白必须在收敛时去掉：带着空格打平台接口会得到 401，
	// 而用户从设置页复制 token 时经常连着换行一起复制。
	if cfg.Bots.Telegram.Token != "123:abc" {
		t.Fatalf("token = %q, want trimmed", cfg.Bots.Telegram.Token)
	}
	if !filepath.IsAbs(cfg.Bots.Telegram.WorkspacePath) {
		t.Fatalf("workspace path not expanded: %q", cfg.Bots.Telegram.WorkspacePath)
	}
	if !cfg.Bots.FeishuReady() {
		t.Fatal("feishu should be ready with appId + appSecret")
	}
	got := cfg.Bots.EnabledPlatforms()
	if len(got) != 2 || got[0] != "telegram" || got[1] != "feishu" {
		t.Fatalf("EnabledPlatforms = %v", got)
	}
}

// TestBots_EnabledWithoutCredentialsIsDisabled 开关打开但凭据为空时收敛为关闭。
//
// 不收敛的后果：宿主每 50 秒拿空 token 打一次 getUpdates，被 401 反复拒绝，
// 日志刷满却什么都做不了。
func TestBots_EnabledWithoutCredentialsIsDisabled(t *testing.T) {
	cfg := BotsConfig{
		Telegram: BotPlatformConfig{Enabled: true, Token: "   "},
		Feishu:   BotPlatformConfig{Enabled: true, AppID: "cli_x"}, // 缺 secret
	}
	cfg.Normalize()
	if cfg.Telegram.Enabled {
		t.Fatal("telegram enabled=true with blank token must be normalized to false")
	}
	if cfg.Feishu.Enabled {
		t.Fatal("feishu enabled=true with appSecret missing must be normalized to false")
	}
	if cfg.AnyReady() {
		t.Fatal("no platform should be ready")
	}
}

// TestBots_NormalizeKeepsExplicitChoices 收敛不得改写用户的显式选择。
func TestBots_NormalizeKeepsExplicitChoices(t *testing.T) {
	cfg := BotsConfig{
		Telegram: BotPlatformConfig{
			Enabled: true, Token: "t", WorkspacePath: "/tmp/proj", AllowApproval: true,
		},
	}
	cfg.Normalize()
	if !cfg.TelegramReady() || !cfg.Telegram.AllowApproval {
		t.Fatalf("explicit choices were overwritten: %+v", cfg.Telegram)
	}
	if cfg.Telegram.WorkspacePath != "/tmp/proj" {
		t.Fatalf("absolute path was rewritten: %q", cfg.Telegram.WorkspacePath)
	}
}

// TestBots_ExpandWorkspaceEmptyStaysEmpty 未配置工作区要能区分出来。
//
// 返回空串而不是 "."：调用方（会话创建）自己决定默认工作区；
// 这里替它决定会把「没配置」和「显式配置为当前目录」混为一谈。
func TestBots_ExpandWorkspaceEmptyStaysEmpty(t *testing.T) {
	var b BotPlatformConfig
	if got := b.ExpandWorkspace(); got != "" {
		t.Fatalf("ExpandWorkspace() = %q, want empty", got)
	}
	b.WorkspacePath = "  "
	if got := b.ExpandWorkspace(); got != "" {
		t.Fatalf("blank path = %q, want empty", got)
	}
}

// TestBots_IntentHashTracksCredentialsAndSwitch 改 token / 开关必须触发热更。
//
// 不进指纹的后果：用户改完 config.json 得重启整个应用，机器人才能上线
// ——而这恰好是「插件式配置」最需要的能力（见 watch.go 顶部背景）。
func TestBots_IntentHashTracksCredentialsAndSwitch(t *testing.T) {
	base := DefaultConfig()
	baseHash := intentHash(base)

	withToken := DefaultConfig()
	withToken.Bots.Telegram = BotPlatformConfig{Enabled: true, Token: "123:abc"}
	if intentHash(withToken) == baseHash {
		t.Fatal("enabling telegram must change the runtime intent hash")
	}
	tokenHash := intentHash(withToken)

	// 仅换 token 也要算变更：换 bot 等于换一个行为主体。
	rotated := DefaultConfig()
	rotated.Bots.Telegram = BotPlatformConfig{Enabled: true, Token: "456:def"}
	if intentHash(rotated) == tokenHash {
		t.Fatal("rotating the token must change the runtime intent hash")
	}

	// 审批开关改变的是「谁能批准本机执行」，同样属于运行时意图。
	approval := DefaultConfig()
	approval.Bots.Telegram = BotPlatformConfig{Enabled: true, Token: "123:abc", AllowApproval: true}
	if intentHash(approval) == tokenHash {
		t.Fatal("toggling allowApproval must change the runtime intent hash")
	}
}

// TestBots_SaveLoadRoundTrip 保存后重新读盘不能丢字段（磁盘 schema 同步）。
func TestBots_SaveLoadRoundTrip(t *testing.T) {
	useTempAppHome(t)

	cfg := DefaultConfig()
	cfg.Bots.Telegram = BotPlatformConfig{
		Enabled:       true,
		Token:         "123:abc",
		WorkspacePath: "/tmp/proj",
		AllowApproval: true,
	}
	cfg.Bots.Feishu = BotPlatformConfig{
		Enabled: true, AppID: "cli_x", AppSecret: "sec", VerificationToken: "vt",
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	reloaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if reloaded.Bots.Telegram.Token != "123:abc" ||
		reloaded.Bots.Telegram.WorkspacePath != "/tmp/proj" ||
		!reloaded.Bots.Telegram.AllowApproval {
		t.Fatalf("telegram roundtrip lost fields: %+v", reloaded.Bots.Telegram)
	}
	if reloaded.Bots.Feishu.AppID != "cli_x" ||
		reloaded.Bots.Feishu.AppSecret != "sec" ||
		reloaded.Bots.Feishu.VerificationToken != "vt" {
		t.Fatalf("feishu roundtrip lost fields: %+v", reloaded.Bots.Feishu)
	}
}
