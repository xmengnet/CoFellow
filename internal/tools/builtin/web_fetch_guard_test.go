package builtin

import (
	"net"
	"testing"
)

func TestValidateWebFetchURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		// 合法公网地址
		{name: "valid https", url: "https://example.com/page", wantErr: false},
		{name: "valid http", url: "http://news.ycombinator.com", wantErr: false},
		{name: "valid public ip", url: "https://8.8.8.8/dns", wantErr: false},
		{name: "valid domain with port", url: "https://example.org:8443/api", wantErr: false},

		// 非法协议
		{name: "file protocol", url: "file:///etc/passwd", wantErr: true},
		{name: "data protocol", url: "data:text/plain;base64,SGVsbG8=", wantErr: true},
		{name: "ftp protocol", url: "ftp://ftp.example.com", wantErr: true},
		{name: "empty url", url: "", wantErr: true},
		{name: "invalid url scheme", url: "example.com", wantErr: true},

		// 本地与私有主机名
		{name: "localhost", url: "http://localhost:8080", wantErr: true},
		{name: "subdomain localhost", url: "http://api.localhost", wantErr: true},
		{name: "no-dot intranet hostname", url: "http://intranethost/secret", wantErr: true},

		// 私有 IPv4 地址
		{name: "loopback 127.0.0.1", url: "http://127.0.0.1:3000", wantErr: true},
		{name: "loopback 127.1.2.3", url: "http://127.1.2.3:80", wantErr: true},
		{name: "private 10.x", url: "http://10.0.1.5/admin", wantErr: true},
		{name: "private 172.16.x", url: "http://172.16.0.1", wantErr: true},
		{name: "private 192.168.x", url: "http://192.168.1.1", wantErr: true},
		{name: "cloud metadata 169.254.169.254", url: "http://169.254.169.254/latest/meta-data/", wantErr: true},
		{name: "zero address 0.0.0.0", url: "http://0.0.0.0", wantErr: true},

		// IPv6 私有与特殊地址
		{name: "ipv6 loopback", url: "http://[::1]:8080", wantErr: true},
		{name: "ipv6 ula", url: "http://[fd12:3456:789a::1]", wantErr: true},
		{name: "ipv6 link-local", url: "http://[fe80::1]", wantErr: true},
		{name: "ipv4 mapped ipv6 private", url: "http://[::ffff:127.0.0.1]", wantErr: true},
		{name: "ipv4 mapped ipv6 metadata", url: "http://[::ffff:169.254.169.254]", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := ValidateWebFetchURL(tt.url)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateWebFetchURL(%q) err = %v, wantErr = %v", tt.url, err, tt.wantErr)
			}
			if err == nil && parsed == nil {
				t.Errorf("ValidateWebFetchURL(%q) returned nil parsed url without error", tt.url)
			}
		})
	}
}

func TestIsPublicIP(t *testing.T) {
	tests := []struct {
		ip       string
		isPublic bool
	}{
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"127.0.0.1", false},
		{"10.254.0.1", false},
		{"172.20.1.1", false},
		{"192.168.0.100", false},
		{"169.254.169.254", false},
		{"::1", false},
		{"fe80::1", false},
		{"fc00::1", false},
		{"::ffff:127.0.0.1", false},
		{"2607:f8b0:4005:808::200e", true}, // Google public IPv6
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			ip := net.ParseIP(tt.ip)
			if ip == nil {
				t.Fatalf("failed to parse IP: %s", tt.ip)
			}
			got := IsPublicIP(ip)
			if got != tt.isPublic {
				t.Errorf("IsPublicIP(%s) = %v, want %v", tt.ip, got, tt.isPublic)
			}
		})
	}
}

// TestIsPublicOrFakeIP 只对 DNS 解析结果放行 fake-IP 段；
// URL 字面量仍必须由 TestValidateWebFetchURL 的严格分支拒绝。
func TestIsPublicOrFakeIP(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"198.18.0.1", true},
		{"198.18.2.131", true},
		{"198.19.255.254", true},
		{"8.8.8.8", true},
		{"10.0.0.1", false},
		{"192.168.1.1", false},
		{"127.0.0.1", false},
		{"169.254.169.254", false},
		{"::1", false},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("failed to parse IP: %s", tc.ip)
		}
		if got := IsPublicOrFakeIP(ip); got != tc.want {
			t.Errorf("IsPublicOrFakeIP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

// TestValidateWebFetchURL_FakeIPLiteralStillBlocked 明确边界：
// fake-IP 只在 DNS 结果层放行，字面量地址不许绕过 SSRF 校验。
func TestValidateWebFetchURL_FakeIPLiteralStillBlocked(t *testing.T) {
	if _, err := ValidateWebFetchURL("http://198.18.2.131/blog"); err == nil {
		t.Fatal("fake-IP literal must remain blocked")
	}
}
