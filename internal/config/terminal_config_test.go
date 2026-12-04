package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// 本文件锁定「集成终端 Shell」配置项的三件事：
// 归一化规则、JSON 字段名、读写往返。

// TestTerminalConfig_Normalize 归一化只做最小校验：
// 去掉首尾空白、长度截断、"auto" 归一成空串（表示自动选择）。
func TestTerminalConfig_Normalize(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty stays empty", in: "", want: ""},
		{name: "auto becomes empty", in: "auto", want: ""},
		{name: "trim spaces", in: "  pwsh  ", want: "pwsh"},
		{name: "keep id", in: "git-bash", want: "git-bash"},
		// 手改成绝对路径也认：这是旧写法，解析期会判断文件是否存在。
		{name: "keep absolute path", in: `C:\Program Files\Git\bin\bash.exe`,
			want: `C:\Program Files\Git\bin\bash.exe`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := TerminalConfig{Shell: tc.in}
			cfg.Normalize()
			if cfg.Shell != tc.want {
				t.Fatalf("Shell = %q, want %q", cfg.Shell, tc.want)
			}
		})
	}
}

// TestTerminalConfig_NormalizeTruncates 异常长的值要截断，避免配置被手改坏后
// 拖进界面渲染。
func TestTerminalConfig_NormalizeTruncates(t *testing.T) {
	cfg := TerminalConfig{Shell: strings.Repeat("x", 400)}
	cfg.Normalize()
	if len(cfg.Shell) != 260 {
		t.Fatalf("len = %d, want 260", len(cfg.Shell))
	}
}

// TestTerminalConfig_ShellValue Always normalized on read.
func TestTerminalConfig_ShellValue(t *testing.T) {
	cfg := TerminalConfig{Shell: " auto "}
	if got := cfg.ShellValue(); got != "" {
		t.Fatalf("ShellValue = %q, want empty", got)
	}
}

// TestAppConfig_TerminalJSONField 字段名必须是 "terminal"，且 shell 是稳定 ID。
// 这是与外部改写 config.json 的约定（插件/Magpie 直接写这个键）。
func TestAppConfig_TerminalJSONField(t *testing.T) {
	raw := []byte(`{"terminal":{"shell":"git-bash"}}`)
	var cfg AppConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg.Terminal.Shell != "git-bash" {
		t.Fatalf("Shell = %q", cfg.Terminal.Shell)
	}

	out, err := json.Marshal(AppConfig{Terminal: TerminalConfig{Shell: "pwsh"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), `"terminal":{"shell":"pwsh"}`) {
		t.Fatalf("json = %s", out)
	}
}

// TestAppConfig_TerminalAutoRoundTrips 自动选择（空串）写盘后再读回仍是自动选择。
//
// 不要求字段从 JSON 里消失：AppConfig 有自定义 MarshalJSON（磁盘 schema 是
// appConfigWire），空结构体的 omitempty 行为由 wire 决定。用户可观察的契约是
// 「读回来还是自动选择」，这里断言这个。
func TestAppConfig_TerminalAutoRoundTrips(t *testing.T) {
	out, err := json.Marshal(AppConfig{Terminal: TerminalConfig{Shell: ""}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back AppConfig
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Terminal.ShellValue() != "" {
		t.Fatalf("Shell = %q, want auto", back.Terminal.ShellValue())
	}
}

// TestAppConfig_LoadConfigNormalizesTerminal LoadConfig 会把 "auto" 归一成空串。
func TestAppConfig_LoadConfigNormalizesTerminal(t *testing.T) {
	useTempAppHome(t)

	cfg := DefaultConfig()
	cfg.Terminal.Shell = "auto"
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Terminal.ShellValue() != "" {
		t.Fatalf("Shell = %q, want auto", loaded.Terminal.Shell)
	}
}

// TestAppConfig_SaveConfigPersistsTerminal SaveConfig 后能从磁盘读回同一个值。
func TestAppConfig_SaveConfigPersistsTerminal(t *testing.T) {
	useTempAppHome(t)

	cfg := DefaultConfig()
	cfg.Terminal.Shell = "git-bash"
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Terminal.ShellValue() != "git-bash" {
		t.Fatalf("Shell = %q, want git-bash", loaded.Terminal.ShellValue())
	}
}


