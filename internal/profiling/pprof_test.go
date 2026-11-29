package profiling

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestAddrFromEnv 覆盖开关的取值与地址安全边界。
//
// 为什么把「0.0.0.0 / 局域网 IP」也作为测试用例：pprof 会暴露堆内容、
// goroutine 栈与命令行，一旦误监听公网/局域网就是信息泄露。默认关闭
// 还不够，显式配错地址时必须报错而不是静默放开。
func TestAddrFromEnv(t *testing.T) {
	cases := []struct {
		name        string
		value       string
		wantAddr    string
		wantEnabled bool
		wantErr     string
	}{
		{name: "unset", value: "", wantEnabled: false},
		{name: "zero", value: "0", wantEnabled: false},
		{name: "false", value: "false", wantEnabled: false},
		{name: "off", value: "OFF", wantEnabled: false},
		{name: "one", value: "1", wantAddr: "127.0.0.1:6060", wantEnabled: true},
		{name: "true", value: "true", wantAddr: "127.0.0.1:6060", wantEnabled: true},
		{name: "loopback", value: "127.0.0.1:6061", wantAddr: "127.0.0.1:6061", wantEnabled: true},
		{name: "empty host", value: ":6062", wantAddr: "127.0.0.1:6062", wantEnabled: true},
		{name: "localhost", value: "localhost:6063", wantAddr: "127.0.0.1:6063", wantEnabled: true},
		{name: "ipv6 loopback", value: "[::1]:6064", wantAddr: "[::1]:6064", wantEnabled: true},
		{name: "ephemeral port", value: "127.0.0.1:0", wantAddr: "127.0.0.1:0", wantEnabled: true},
		{name: "all interfaces", value: "0.0.0.0:6060", wantEnabled: false, wantErr: "回环"},
		{name: "lan address", value: "192.168.1.10:6060", wantEnabled: false, wantErr: "回环"},
		{name: "missing port", value: "127.0.0.1", wantEnabled: false, wantErr: "host:port"},
		{name: "bad port", value: "127.0.0.1:abc", wantEnabled: false, wantErr: "端口"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COFELLOW_PPROF", tc.value)
			addr, enabled, err := addrFromEnv()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("addrFromEnv(%q) error = %v, want containing %q", tc.value, err, tc.wantErr)
				}
				if enabled || addr != "" {
					t.Fatalf("addrFromEnv(%q) = (%q, %v) with error, want disabled", tc.value, addr, enabled)
				}
				return
			}
			if err != nil {
				t.Fatalf("addrFromEnv(%q): %v", tc.value, err)
			}
			if enabled != tc.wantEnabled || addr != tc.wantAddr {
				t.Fatalf("addrFromEnv(%q) = (%q, %v), want (%q, %v)", tc.value, addr, enabled, tc.wantAddr, tc.wantEnabled)
			}
		})
	}
}

// TestStartFromEnv_Disabled 确认默认关闭：未设置环境变量时不建监听器。
func TestStartFromEnv_Disabled(t *testing.T) {
	t.Setenv("COFELLOW_PPROF", "")
	srv, err := StartFromEnv()
	if err != nil {
		t.Fatalf("StartFromEnv: %v", err)
	}
	if srv != nil {
		srv.Close()
		t.Fatalf("StartFromEnv started %q while disabled", srv.Addr)
	}
}

// TestStartFromEnv_Serves 确认开关打开后 /debug/pprof/ 真的可访问。
//
// 端口用 0 交给内核分配，避免测试并行时撞 6060；返回的 Addr 必须是
// 实际监听地址，否则用户无法从日志里复制 URL。
func TestStartFromEnv_Serves(t *testing.T) {
	t.Setenv("COFELLOW_PPROF", "127.0.0.1:0")
	srv, err := StartFromEnv()
	if err != nil {
		t.Fatalf("StartFromEnv: %v", err)
	}
	if srv == nil {
		t.Fatal("StartFromEnv returned nil while enabled")
	}
	defer srv.Close()
	if !strings.HasPrefix(srv.Addr, "127.0.0.1:") || strings.HasSuffix(srv.Addr, ":0") {
		t.Fatalf("unexpected listen address %q", srv.Addr)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + srv.Addr + "/debug/pprof/")
	if err != nil {
		t.Fatalf("GET /debug/pprof/: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /debug/pprof/ status = %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "Types of profiles available") {
		t.Fatalf("GET /debug/pprof/ body did not look like the index:\n%s", body)
	}
}

// TestStartFromEnv_RejectsNonLoopback 确认配错地址时启动失败，而不是放开监听。
func TestStartFromEnv_RejectsNonLoopback(t *testing.T) {
	t.Setenv("COFELLOW_PPROF", "0.0.0.0:6060")
	srv, err := StartFromEnv()
	if err == nil {
		if srv != nil {
			srv.Close()
		}
		t.Fatal("StartFromEnv accepted a non-loopback address")
	}
	if srv != nil {
		t.Fatalf("StartFromEnv returned a server alongside error: %q", srv.Addr)
	}
}
