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

func TestGatewayURLHasDefault(t *testing.T) {
	// 默认值必须存在：未注入 ldflags 时程序仍要能生成可用的配对链接。
	// 空值会让二维码指向空地址，手机侧表现为「扫码后没反应」。
	if GatewayURL == "" {
		t.Fatalf("GatewayURL is empty; a default is required so plain `go build` works")
	}
}
