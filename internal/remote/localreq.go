package remote

// localreq.go：判定「一条请求是不是本机浏览器直接发来的」。
//
// 内嵌 web 可能绑在 0.0.0.0（局域网开启），也可能只绑回环。无论哪种，
// 用户在自己机器上用浏览器调试时不该还要配对码；而经隧道转发进来的手机
// 请求、以及其他设备的局域网请求，都必须走鉴权。
//
// 判据三者缺一不可（任意一条都能被单独伪造）：
//
//  1. 不是隧道转发：隧道客户端给每条转发请求盖 ViaTunnelHeader。它来自回环，
//     单看对端地址无法把它和本机浏览器区分开——所以这条标记必须最先看。
//  2. TCP 对端地址是回环或本机网卡：**不能用 Host 头代替**，那是客户端可伪造的。
//  3. Host 必须是回环名 / 本机网卡地址（防 DNS rebinding：evil.com 解析到
//     127.0.0.1 时，判决 2 成立但 Host 是 evil.com，应拒绝）。带 Origin 时它也必须是本机。

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// IsLocalRequest 报告这条请求是否来自本机（浏览器/本机工具），可免鉴权。
func IsLocalRequest(r *http.Request) bool {
	// 快路径：隧道转发一律不算本机。
	if r.Header.Get(ViaTunnelHeader) != "" {
		return false
	}
	peer := peerIP(r.RemoteAddr)
	if peer == nil || !isLoopbackOrLocal(peer) {
		return false
	}
	// 防 DNS rebinding：Host 必须是回环名或本机地址。
	hostName := stripPort(r.Host)
	if hostName != "" && !isLocalHostName(hostName) {
		return false
	}
	// 带 Origin 时它也必须是本机（防跨站从公网页发起的同源伪装）。
	if origin := r.Header.Get("Origin"); origin != "" && !originIsLocal(origin) {
		return false
	}
	return true
}

// peerIP 解析 RemoteAddr（host:port）里的 IP；失败返回 nil。
func peerIP(remoteAddr string) net.IP {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr // 可能是不带端口的裸地址
	}
	return net.ParseIP(host)
}

// isLoopbackOrLocal 报告 ip 是否回环或本机网卡地址。
func isLoopbackOrLocal(ip net.IP) bool {
	if ip.IsLoopback() {
		return true
	}
	return ipIsLocalAddr(ip)
}

// isLocalHostName 报告 host（已去端口）是否是回环名或本机网卡地址。
func isLocalHostName(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return isLoopbackOrLocal(ip)
}

// originIsLocal 报告 Origin（如 http://192.168.1.5:5735）的 host 是否本机。
func originIsLocal(origin string) bool {
	i := strings.Index(origin, "://")
	if i < 0 {
		return false
	}
	rest := origin[i+3:]
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		rest = rest[:j]
	}
	return isLocalHostName(stripPort(rest))
}

// stripPort 去掉 host:port 里的端口（IPv6 方括号由 SplitHostPort 处理）。
func stripPort(s string) string {
	if host, _, err := net.SplitHostPort(s); err == nil {
		return host
	}
	return s
}

// localAddrCache 缓存本机网卡地址集合。
//
// 网卡枚举不算贵，但每条请求都做一遍没意义；地址变化（换 WiFi）时 5 秒内
// 仍按旧集合判断，换来的是「不必每条请求都枚举网卡」。
var localAddrCache struct {
	mu      sync.Mutex
	addrs   []net.IP
	expires time.Time
}

// localAddrs 返回本机所有非回环网卡地址（带 5s TTL 缓存）。
func localAddrs() []net.IP {
	localAddrCache.mu.Lock()
	defer localAddrCache.mu.Unlock()
	if time.Now().Before(localAddrCache.expires) && localAddrCache.addrs != nil {
		return localAddrCache.addrs
	}
	var out []net.IP
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if ipnet, ok := a.(*net.IPNet); ok {
					out = append(out, ipnet.IP)
				}
			}
		}
	}
	localAddrCache.addrs = out
	localAddrCache.expires = time.Now().Add(5 * time.Second)
	return out
}

// ipIsLocalAddr 报告 ip 是否在本机网卡地址集合里。
func ipIsLocalAddr(ip net.IP) bool {
	for _, a := range localAddrs() {
		if a.Equal(ip) {
			return true
		}
	}
	return false
}
