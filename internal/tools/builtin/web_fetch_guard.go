package builtin

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// fakeIPCIDR 是 Clash/Mihomo fake-IP 模式使用的 RFC 2544 保留段。
// 它只出现在 DNS 解析结果里，URL 字面量仍按私网拒绝。
var fakeIPCIDR = mustParseCIDR("198.18.0.0/15")

// 私有 IPv4 CIDR 列表
var privateIPv4CIDRs = []*net.IPNet{
	mustParseCIDR("0.0.0.0/8"),          // Current network (RFC 1122)
	mustParseCIDR("10.0.0.0/8"),         // Private network (RFC 1918)
	mustParseCIDR("100.64.0.0/10"),      // Shared address space (RFC 6598)
	mustParseCIDR("127.0.0.0/8"),        // Loopback (RFC 1122)
	mustParseCIDR("169.254.0.0/16"),     // Link local & cloud metadata (RFC 3927)
	mustParseCIDR("172.16.0.0/12"),      // Private network (RFC 1918)
	mustParseCIDR("192.0.0.0/24"),       // IETF Protocol Assignments (RFC 6890)
	mustParseCIDR("192.0.2.0/24"),       // Documentation (RFC 5737)
	mustParseCIDR("192.88.99.0/24"),     // 6to4 relay anycast (RFC 7526)
	mustParseCIDR("192.168.0.0/16"),     // Private network (RFC 1918)
	mustParseCIDR("198.18.0.0/15"),      // Network benchmark tests (RFC 2544)
	mustParseCIDR("198.51.100.0/24"),    // Documentation (RFC 5737)
	mustParseCIDR("203.0.113.0/24"),     // Documentation (RFC 5737)
	mustParseCIDR("224.0.0.0/4"),        // Multicast (RFC 5771)
	mustParseCIDR("240.0.0.0/4"),        // Reserved (RFC 1112)
	mustParseCIDR("255.255.255.255/32"), // Broadcast
}

// 私有与特殊用途 IPv6 CIDR 列表
var privateIPv6CIDRs = []*net.IPNet{
	mustParseCIDR("::/128"),        // Unspecified
	mustParseCIDR("::1/128"),       // Loopback
	mustParseCIDR("100::/64"),      // Discard prefix (RFC 6666)
	mustParseCIDR("2001:2::/48"),   // Benchmarking
	mustParseCIDR("2001:db8::/32"), // Documentation (RFC 3849)
	mustParseCIDR("fc00::/7"),      // Unique local address (ULA, RFC 4193)
	mustParseCIDR("fe80::/10"),     // Link-local unicast (RFC 4291)
	mustParseCIDR("ff00::/8"),      // Multicast (RFC 4291)
}

// DNS64 Well-Known Prefix (RFC 6052): 64:ff9b::/96
var dns64WellKnownPrefix = []byte{0x00, 0x64, 0xff, 0x9b, 0, 0, 0, 0, 0, 0, 0, 0}

func mustParseCIDR(s string) *net.IPNet {
	_, ipnet, err := net.ParseCIDR(s)
	if err != nil {
		panic(fmt.Sprintf("invalid CIDR %q: %v", s, err))
	}
	return ipnet
}

// ValidateWebFetchURL 验证并解析用于 WebFetch 的 URL，阻断内部/私有地址与非法协议。
func ValidateWebFetchURL(rawURL string) (*url.URL, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, fmt.Errorf("url cannot be empty")
	}

	parsed, err := url.ParseRequestURI(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid URL format: %w", err)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported protocol %q: only http and https are allowed", parsed.Scheme)
	}

	hostname := parsed.Hostname()
	if hostname == "" {
		return nil, fmt.Errorf("URL missing hostname")
	}

	normHost := normalizeHostname(hostname)

	// 1. 检查是否为本地主机名
	if normHost == "localhost" || strings.HasSuffix(normHost, ".localhost") {
		return nil, fmt.Errorf("egress blocked: cannot access localhost or private host %q", hostname)
	}

	// 2. 检查是否为 IP 地址
	ip := net.ParseIP(normHost)
	if ip != nil {
		if !IsPublicIP(ip) {
			return nil, fmt.Errorf("egress blocked: cannot access private or internal IP %q", hostname)
		}
		return parsed, nil
	}

	// 3. 检查单段无点的主机名（如 intranet, server1 等内部局域网域名）
	if !strings.Contains(normHost, ".") {
		return nil, fmt.Errorf("egress blocked: cannot access single-label local/private hostname %q", hostname)
	}

	return parsed, nil
}

// IsPublicIP 判断给定的 IP 地址是否属于合法的公网单播 IP。
func IsPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}

	// 解开 IPv4-mapped IPv6 地址 (如 ::ffff:192.168.1.1)
	if v4 := ip.To4(); v4 != nil {
		for _, cidr := range privateIPv4CIDRs {
			if cidr.Contains(v4) {
				return false
			}
		}
		return true
	}

	// 检查 NAT64/DNS64 嵌入的 IPv4 地址 (64:ff9b::/96)
	if isNAT64IPv4(ip) {
		v4 := net.IPv4(ip[12], ip[13], ip[14], ip[15])
		for _, cidr := range privateIPv4CIDRs {
			if cidr.Contains(v4) {
				return false
			}
		}
		return true
	}

	// 检查 IPv6 私网与特殊地址段
	for _, cidr := range privateIPv6CIDRs {
		if cidr.Contains(ip) {
			return false
		}
	}

	return true
}

// IsPublicOrFakeIP 判断 DNS 解析结果是否可连接。
//
// 与 IsPublicIP 的区别：Clash/Mihomo 的 fake-IP 会把公网域名解析到 198.18.0.0/15，
// 该段由 TUN/透明代理接管，实际不是内网。这里只对**解析结果**放行，
// URL 字面量仍走 IsPublicIP 的严格校验。
func IsPublicOrFakeIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil && fakeIPCIDR.Contains(v4) {
		return true
	}
	return IsPublicIP(ip)
}

func isNAT64IPv4(ip net.IP) bool {
	if len(ip) != net.IPv6len {
		return false
	}
	return bytes.HasPrefix(ip, dns64WellKnownPrefix)
}

func normalizeHostname(hostname string) string {
	trimmed := strings.ToLower(strings.TrimSpace(hostname))
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	trimmed = strings.TrimSuffix(trimmed, ".")
	return trimmed
}
