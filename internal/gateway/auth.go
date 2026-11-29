package gateway

// auth.go：网关的准入模型与凭据提取。
//
// # 为什么不再是「全网关一个 agentSecret」
//
// 早期实现让网关持有一个桌面级凭据（环境变量注入），所有桌面必须与之相同
// 才能连上。这是个真实的设计错误：它把网关钉死成「只能服务一台桌面」，
// 第二台桌面（同一用户的另一台机器，或完全另一个用户）一律 401，
// 每次都得到服务器改配置。
//
// 而且它换来的「防冒充桌面」**并不成立**：手机连接靠 capability（256 位
// 随机串，internal/remote/capability.go）。攻击者想劫持某台手机的转发，
// 必须先知道那串；而一旦知道串，他直接以手机身份连就够了——
// 「冒充桌面」并不比「知道串」多获得任何能力。预置桌面凭据只是
// 在已经需要「知道串」的前提下再加一道无效的门。
//
// # 现在的模型
//
// **capability 就是唯一凭据，网关是哑路由器。**
//
//   - 任何桌面都可以连 `/agent` 并声明它持有哪些 capability（register 帧）。
//   - 网关按 capability 路由请求；未声明的串一律 404。
//   - 陌生桌面声明一个串，只能收到发往那个串的请求——而那个串是他自己
//     造的，没有任何手机持有它，所以什么也拿不到。这是自限的，
//     不需要额外鉴权。
//   - 链路的保密性由 TLS 保证（`wss://`），capability 在网线上是密文。
//
// 这与 paseo 的 relay 一致（relay 侧零鉴权，URL 只有 serverId + role），
// 只是我们额外用 capability 作为路由键（paseo 的 serverId 只有 12 字符，
// 那只够路由、不够授权；我们的串同时承担两者，所以取了 32 字节）。
//
// # 如果将来要多租户
//
// 那时需要的是「账号 → 桌面」的绑定，而不是一个共享 secret。
// 具体形态见 docs/status/remote-control-implementation-plan-2026-11-27.md §8。

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// subtleEqual 恒定时间比较两条凭据串。
//
// 用 subtle.ConstantTimeCompare 而不是 == 的原因：普通字符串比较会提前返回，
// 攻击者可以按「比较耗时的差异」逐字节猜出凭据。对 capability 这种
// 等于完全控制权的串，这不是理论问题。
func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// wsBearerPrefix 是 WS subprotocol 里携带凭据的前缀。
const wsBearerPrefix = "cofellow.bearer."

// bearerToken 从请求里取出客户端提供的凭据串。
//
// 两种来源：
//
//  1. `Authorization: Bearer <token>` —— 原生客户端与 curl 用。
//  2. `Sec-WebSocket-Protocol: cofellow.bearer.<token>` —— 浏览器 WS 的
//     唯一选择（WebSocket 构造函数不能设自定义 header）。与 paseo 的
//     `paseo.bearer.<token>` 同一手法。
//
// 刻意**不支持** `?token=`：query 会进 Referer 与各级访问日志，
// 而本项目的 capability 等价于桌面完全控制权。
func bearerToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		const prefix = "Bearer "
		if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
			return strings.TrimSpace(h[len(prefix):])
		}
	}
	if proto := r.Header.Get("Sec-WebSocket-Protocol"); proto != "" {
		fields := strings.FieldsFunc(proto, func(c rune) bool { return c == ',' || c == ' ' })
		for _, f := range fields {
			if strings.HasPrefix(f, wsBearerPrefix) {
				return strings.TrimPrefix(f, wsBearerPrefix)
			}
		}
	}
	return ""
}
