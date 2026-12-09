// lanaddr.go：局域网访问用的本机地址探测与链接生成。
//
// 为什么需要单独一个文件：局域网模式下用户要在手机上**手输或扫码**一个
// `http://<ip>:<port>/c/<cap>/` 链接，而本机可能有多个 IPv4 地址
// （有线 + 无线 + 容器网桥 + VPN）。自动挑一个猜错，用户会以为功能坏了；
// 所以这里只负责「如实列出候选」，选哪个交给界面。
package remotehost

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/remote"
)

// DefaultLANPort 是局域网模式的默认端口。
//
// 与回环模式的「端口 0 让内核分配」不同：局域网下端口要能被用户输入到
// 手机里，随机端口没法用。选 5735 与 cmd/web 的默认值一致。
const DefaultLANPort = 5735

// LANPairingURL 拼一条局域网可用的配对链接。
//
// 形态与网关模式刻意一致（`/c/<cap>/`）：手机端的配对链接解析
// （mobile/src/api/link.ts）因此不需要区分两种连接方式，
// 同一套「粘贴链接」入口对局域网与网关都成立。
//
// 地址取第一个候选；多网卡时界面应展示全部候选供用户自己拼。
func LANPairingURL(st remote.State, capability string) string {
	if capability == "" {
		return ""
	}
	addrs := LANIPv4Addrs()
	if len(addrs) == 0 {
		return ""
	}
	port := st.LANPort
	if port <= 0 {
		port = DefaultLANPort
	}
	return fmt.Sprintf("http://%s:%d/c/%s/", addrs[0], port, capability)
}

// LANIPv4Addrs 返回本机可用于局域网访问的 IPv4 地址。
//
// 过滤规则：
//   - 跳过回环（127.0.0.0/8）：手机连不到；
//   - 跳过链路本地（169.254.0.0/16）：那是 DHCP 失败时的占位地址；
//   - 跳过未启用（down）的网卡与没有地址的网卡。
//
// 不按「私有网段」过滤：企业网、校园网常用公网地址段的内网，
// 按 RFC1918 过滤会漏掉这些用户的可用地址。
func LANIPv4Addrs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To4()
			if ip == nil {
				continue
			}
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, ip.String())
		}
	}
	// 排序让界面的展示顺序稳定：网卡枚举顺序在不同系统上不一致，
	// 不排序会出现「每次打开设置页顺序都不一样」。
	sort.Strings(out)
	return out
}

// LANURLsFor 返回给定端口下、针对所有候选地址的完整访问链接。
//
// 界面用它列出「用这个地址访问」，用户在手机上挑一个能通的。
func LANURLsFor(port int, capability string) []string {
	if capability == "" {
		return nil
	}
	if port <= 0 {
		port = DefaultLANPort
	}
	addrs := LANIPv4Addrs()
	out := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, fmt.Sprintf("http://%s:%d/c/%s/", addr, port, capability))
	}
	return out
}

// IsLoopbackHost 判断 host 是否只在本机可达。
//
// 用途：webapi 用它决定「没配鉴权时是否可以安全地不校验」。
// 空串按回环处理（沿用 ServerConfig 的默认行为）。
func IsLoopbackHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" || host == "localhost" {
		return true
	}
	// 绑 0.0.0.0 / :: 表示所有网卡，绝不是回环。
	if host == "0.0.0.0" || host == "::" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
