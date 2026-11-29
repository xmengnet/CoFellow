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

func TestGatewayURLHasDefault(t *testing.T) {
	// 默认值必须存在：未注入 ldflags 时程序仍要能生成可用的配对链接。
	// 空值会让二维码指向空地址，手机侧表现为「扫码后没反应」。
	if GatewayURL == "" {
		t.Fatalf("GatewayURL is empty; a default is required so plain `go build` works")
	}
}
