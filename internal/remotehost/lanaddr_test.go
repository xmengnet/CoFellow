package remotehost

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/remote"
)

func TestLANIPv4Addrs_NoLoopbackNoLinkLocal(t *testing.T) {
	addrs := LANIPv4Addrs()
	for _, addr := range addrs {
		if addr == "127.0.0.1" || strings.HasPrefix(addr, "127.") {
			t.Errorf("回环地址不该出现在候选里: %s", addr)
		}
		if strings.HasPrefix(addr, "169.254.") {
			t.Errorf("链路本地地址（DHCP 失败占位）不该出现: %s", addr)
		}
	}
}

func TestLANIPv4Addrs_StableOrder(t *testing.T) {
	// 网卡枚举顺序在不同系统/不同次调用上可能不同；不排序会让
	// 设置页每次打开的顺序都不一样。
	first := LANIPv4Addrs()
	second := LANIPv4Addrs()
	if len(first) != len(second) {
		t.Skip("网卡状态在两次调用间变化了，跳过")
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("候选地址顺序不稳定: %v vs %v", first, second)
		}
	}
}

func TestLANPairingURL_Shape(t *testing.T) {
	if len(LANIPv4Addrs()) == 0 {
		t.Skip("本机没有可用的局域网地址")
	}
	cap, err := remote.GenerateCapability()
	if err != nil {
		t.Fatalf("生成 capability: %v", err)
	}
	st := remote.State{LANPort: 5735}
	url := LANPairingURL(st, cap)
	if !strings.HasPrefix(url, "http://") {
		t.Fatalf("应使用明文 http 前缀，得到 %q", url)
	}
	// 与网关模式同一形态：/c/<cap>/ 让手机端的链接解析能复用。
	if !strings.Contains(url, "/c/"+cap+"/") {
		t.Fatalf("链接应带 capability 路径段，得到 %q", url)
	}
	if !strings.HasSuffix(url, ":5735/c/") && !strings.Contains(url, ":5735/") {
		t.Fatalf("端口应使用 LANPort，得到 %q", url)
	}
}

func TestLANPairingURL_EmptyCapability(t *testing.T) {
	if got := LANPairingURL(remote.State{}, ""); got != "" {
		t.Fatalf("没有 capability 时不该生成链接，得到 %q", got)
	}
}

func TestLANPairingURL_DefaultPortWhenUnset(t *testing.T) {
	if len(LANIPv4Addrs()) == 0 {
		t.Skip("本机没有可用的局域网地址")
	}
	cap, _ := remote.GenerateCapability()
	url := LANPairingURL(remote.State{LANPort: 0}, cap)
	if !strings.Contains(url, ":5735/") {
		t.Fatalf("LANPort 为 0 时应回落到默认端口，得到 %q", url)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	cases := map[string]bool{
		"":          true,
		"localhost": true,
		"127.0.0.1": true,
		"::1":       true,
		"0.0.0.0":   false,
		"::":        false,
		"192.168.1.5": false,
		"10.0.0.1":    false,
	}
	for host, want := range cases {
		if got := IsLoopbackHost(host); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v，期望 %v", host, got, want)
		}
	}
}

// 局域网模式缺少设备表必须直接报错：没有它就没有凭据源，
// webapi 会拒绝一切请求，等于开了个连不上的端口。
func TestManager_LANRequiresDevAuth(t *testing.T) {
	m := New(Config{LANAccess: true})
	if _, err := m.Start(); err == nil {
		t.Fatal("局域网模式缺少 DevAuth 应报错")
	} else if !strings.Contains(err.Error(), "DevAuth") {
		t.Fatalf("错误文案应指明缺什么，得到 %v", err)
	}
}
