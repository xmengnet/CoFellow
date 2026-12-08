package remotehost

// gateway.go：「用户手填的网关地址」到「隧道能拨的 URL」之间的规范化。
//
// # 为什么必须规范化，而不是把用户输入原样交给隧道
//
// 隧道用 gorilla/websocket 的 Dialer 拨号，而它**只认 ws / wss**
// （client.go: switch u.Scheme { case "ws"… case "wss"… default: errMalformedURL }）。
// 用户在浏览器地址栏里看到的、在部署文档里抄到的，都是 `https://域名`
// 或干脆只有域名；原样存进 remote.json 后，隧道每次拨号都拿到
// errMalformedURL，退避重试到 30s 一次，界面永远「网关离线」——
// 而错误只在日志里，用户完全看不出是「地址格式」的问题。
//
// 网关的控制端点约定是 `<host>/agent`（见 internal/gateway/server.go），
// 所以「只填域名」这种最常见的输入也补上默认路径：它不改变语义，
// 只是把同一个端点写全。显式带路径的地址一律原样保留（可能挂在反代子路径下）。

import (
	"fmt"
	"strings"
)

// DefaultGatewayPath 是网关控制端点的默认路径。
//
// 与 cmd/gateway 的路由注册（mux.HandleFunc("/agent", s.handleAgent)）一致。
const DefaultGatewayPath = "/agent"

// NormalizedDefaultGatewayURL 返回构建期默认网关地址的规范化形态。
//
// 「当前地址是否等于默认值」这个判断在界面上要用（决定要不要显示「恢复默认」），
// 而 DefaultGatewayURL 是打包者填的**原始串**（`GATEWAY_URL=域名` 也合法）。
// 比较前必须和保存路径过同一套规范化，否则 `example.com` 与
// `wss://example.com/agent` 会被当成两个不同的值——按钮该出现时不出现。
//
// 默认值本身非法时返回空串：与「没有默认值」同义，界面就不提供重置。
func NormalizedDefaultGatewayURL() string {
	normalized, err := NormalizeGatewayURL(DefaultGatewayURL)
	if err != nil {
		return ""
	}
	return normalized
}

// NormalizeGatewayURL 把用户输入整理成隧道可直接拨号的 ws/wss 地址。
//
// 接受的形态：
//
//	cofellow-gateway.example.com          → wss://cofellow-gateway.example.com/agent
//	example.com/agent                     → wss://example.com/agent
//	https://example.com                   → wss://example.com/agent
//	http://127.0.0.1:8080                 → ws://127.0.0.1:8080/agent
//	wss://example.com/custom/agent        → 原样保留
//
// 空串是合法输入：语义是「不连网关，只在本机浏览器可用」。
// 其它协议（ftp://、file:// 等）返回错误——与其让它静默失败，不如让用户当场看到。
func NormalizeGatewayURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}

	// 未写协议时按「这是公网域名」处理：补 wss 而不是 ws。
	// 裸域名 + 明文 ws 会在反代后面静默失败，而 wss 至少会给出 TLS 错误。
	if !strings.Contains(s, "://") {
		s = "wss://" + s
	}

	scheme, rest, _ := strings.Cut(s, "://")
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", fmt.Errorf("remotehost: 网关地址缺少主机名: %q", raw)
	}

	switch strings.ToLower(scheme) {
	case "wss", "https":
		scheme = "wss"
	case "ws", "http":
		scheme = "ws"
	default:
		return "", fmt.Errorf("remotehost: 网关地址必须是 ws/wss/http/https: %q", raw)
	}

	// 去掉首尾多余的斜杠再判断是否已带路径。
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		return "", fmt.Errorf("remotehost: 网关地址缺少主机名: %q", raw)
	}
	host, path, hasPath := strings.Cut(rest, "/")
	if host == "" {
		return "", fmt.Errorf("remotehost: 网关地址缺少主机名: %q", raw)
	}
	if !hasPath || path == "" {
		path = strings.TrimPrefix(DefaultGatewayPath, "/")
	}

	return scheme + "://" + host + "/" + path, nil
}
