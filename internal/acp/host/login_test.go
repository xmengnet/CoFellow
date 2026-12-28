package host

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// isolateConfig 把配置目录指到临时目录，避免测试写真实 ~/.cofellow。
func isolateConfig(t *testing.T) {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
}

// scriptedSecret 返回预设的密钥，不读终端。
func scriptedSecret(key string) func(string, *bufio.Reader) (string, error) {
	return func(string, *bufio.Reader) (string, error) { return key, nil }
}

func TestRunLogin_SelectsBuiltinProviderAndSaves(t *testing.T) {
	isolateConfig(t)

	// 输入：选第 1 个供应商（内置目录第一个），模型选第 1 个。
	var out bytes.Buffer
	lio := newLoginIO(strings.NewReader("1\n1\n"), &out, scriptedSecret("sk-test"))

	if err := runLogin(lio); err != nil {
		t.Fatalf("runLogin: %v\n输出：%s", err, out.String())
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Selection.ProviderID == "" || cfg.Selection.ModelID == "" {
		t.Fatalf("未写入选择：%+v", cfg.Selection)
	}
	p, ok := cfg.FindProvider(cfg.Selection.ProviderID)
	if !ok {
		t.Fatalf("选中的供应商不存在：%s", cfg.Selection.ProviderID)
	}
	if p.APIKey != "sk-test" {
		t.Fatalf("API Key 未保存：%q", p.APIKey)
	}
	if _, ok := cfg.ResolveSelection(); !ok {
		t.Fatal("保存后仍解析不出模型")
	}
	if !strings.Contains(out.String(), "已保存") {
		t.Fatalf("缺少成功提示：%s", out.String())
	}
}

func TestRunLogin_LocalEndpointSkipsAPIKey(t *testing.T) {
	isolateConfig(t)

	// 自定义端点 + 本机地址：不应要求 API Key。
	// 输入：0（自定义）→ Base URL → 模型 ID → 名称 → 模型选择（只有一个，不提示）
	in := strings.NewReader("0\nhttp://localhost:11434/v1\nqwen2.5-coder\nOllama 本地\n")
	var out bytes.Buffer
	lio := newLoginIO(in, &out, func(string, *bufio.Reader) (string, error) {
		t.Fatal("本地端点不应要求 API Key")
		return "", nil
	})

	if err := runLogin(lio); err != nil {
		t.Fatalf("runLogin: %v\n输出：%s", err, out.String())
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	p, ok := cfg.FindProvider(cfg.Selection.ProviderID)
	if !ok {
		t.Fatalf("自定义供应商未保存：%s", cfg.Selection.ProviderID)
	}
	if p.BaseURL != "http://localhost:11434/v1" {
		t.Fatalf("BaseURL = %q", p.BaseURL)
	}
	if p.APIKey != "" {
		t.Fatalf("本地端点不应有 API Key：%q", p.APIKey)
	}
	if cfg.Selection.ModelID != "qwen2.5-coder" {
		t.Fatalf("模型 = %q", cfg.Selection.ModelID)
	}
}

func TestRunLogin_RejectsEmptyAPIKey(t *testing.T) {
	isolateConfig(t)

	var out bytes.Buffer
	lio := newLoginIO(strings.NewReader("1\n1\n"), &out, scriptedSecret("   "))
	err := runLogin(lio)
	if err == nil || !strings.Contains(err.Error(), "API Key 不能为空") {
		t.Fatalf("空密钥应报错，实际 %v", err)
	}
}

func TestRunLogin_RejectsOutOfRangeChoice(t *testing.T) {
	isolateConfig(t)

	var out bytes.Buffer
	lio := newLoginIO(strings.NewReader("99\n"), &out, scriptedSecret("k"))
	err := runLogin(lio)
	if err == nil || !strings.Contains(err.Error(), "之间的数字") {
		t.Fatalf("越界选择应报错，实际 %v", err)
	}
}

func TestSanitizeID(t *testing.T) {
	cases := map[string]string{
		"https://api.example.com/v1": "httpsapi.example.comv1",
		"":                           "endpoint",
		"!!!":                        "endpoint",
	}
	for in, want := range cases {
		if got := sanitizeID(in); got != want {
			t.Errorf("sanitizeID(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestIsLocalEndpoint(t *testing.T) {
	local := []string{"http://localhost:11434/v1", "http://127.0.0.1:8080", "HTTP://LOCALHOST/x"}
	for _, u := range local {
		if !isLocalEndpoint(u) {
			t.Errorf("%q 应判为本地", u)
		}
	}
	remote := []string{"https://api.deepseek.com/v1", "http://example.com", ""}
	for _, u := range remote {
		if isLocalEndpoint(u) {
			t.Errorf("%q 不应判为本地", u)
		}
	}
}
