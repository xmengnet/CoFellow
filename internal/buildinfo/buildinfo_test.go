package buildinfo

import "testing"

func TestEffectiveVersion(t *testing.T) {
	prev := Version
	t.Cleanup(func() { Version = prev })

	Version = ""
	if got := EffectiveVersion(); got != "dev" {
		t.Fatalf("EffectiveVersion() = %q with empty Version, want \"dev\"", got)
	}

	Version = "1.2.3"
	if got := EffectiveVersion(); got != "1.2.3" {
		t.Fatalf("EffectiveVersion() = %q, want \"1.2.3\"", got)
	}
}

// TestDisplayVersion 钉住展示口径：ldflags 可能写 "0.2.0" 也可能写 "v0.2.0"，
// 桌面设置页与手机设置页都必须只看到一个 v 前缀；dev 构建显示 "dev"。
func TestDisplayVersion(t *testing.T) {
	prev := Version
	t.Cleanup(func() { Version = prev })

	cases := map[string]string{
		"":       "dev",
		"dev":    "dev",
		"1.2.3":  "v1.2.3",
		"v1.2.3": "v1.2.3",
	}
	for input, want := range cases {
		Version = input
		if got := DisplayVersion(); got != want {
			t.Fatalf("DisplayVersion() with Version %q = %q, want %q", input, got, want)
		}
	}
}

func TestGatewayURLDefaultIsNeutral(t *testing.T) {
	// 公开仓库不能把作者自己的部署地址编进二进制：默认必须为空，
	// 由构建方用 ldflags 注入。空值时界面显示「未配置」、隧道不启动，
	// 不会产生指向错误服务器的配对二维码。
	if GatewayURL != "" {
		t.Fatalf("GatewayURL default = %q, want empty so downstream builds inject their own", GatewayURL)
	}
}
