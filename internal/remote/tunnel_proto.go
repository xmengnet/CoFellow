package remote

// tunnel_proto.go：桌面 ↔ 网关之间的隧道协议（共享类型）。
//
// 为什么需要「隧道」而不是简单反向代理：
// 桌面在家用 NAT 后面，网关**无法主动连它**。所以必须由桌面**出站**拨到网关，
// 再由网关把手机的每条 HTTP 请求封装成帧送进这条已建立的连接——这正是 paseo
// 让 daemon 出站连 relay 的原因（packages/server/src/server/relay-transport.ts）。
//
// 协议只做「HTTP 请求/响应」的搬运，不解析路径语义：
// 网关按 capability 找到对应桌面，把请求帧发过去，桌面用本机 http.Client
// 打自己的内嵌 web 服务，再把响应流回送。因此 web 端加新接口，隧道层永不需要改。

import (
	"encoding/json"
	"fmt"
)

// TunnelFrameType 是隧道上的帧类型。
type TunnelFrameType string

const (
	// FrameRegister 桌面 → 网关：声明本桌面持有的全部设备能力。
	// **必须是连接建立后的第一帧**；网关在收到它之前拒绝该桌面的所有请求。
	// 桌面重连后必须重发（网关不持久化，靠这一帧恢复）。
	FrameRegister TunnelFrameType = "register"

	// FrameHTTPRequest 网关 → 桌面：一条待转发的 HTTP 请求。
	FrameHTTPRequest TunnelFrameType = "http.request"
	// FrameHTTPResponseStart 桌面 → 网关：响应头已就绪（状态码 + headers）。
	// 单独一帧而不是与正文合并，是为了 SSE：有些端点永不结束正文，
	// 网关必须在收到首帧后立刻把响应头刷给手机，否则手机上什么都看不到。
	FrameHTTPResponseStart TunnelFrameType = "http.response.start"
	// FrameHTTPResponseChunk 桌面 → 网关：一段响应正文（base64）。
	FrameHTTPResponseChunk TunnelFrameType = "http.response.chunk"
	// FrameHTTPResponseEnd 桌面 → 网关：正文结束（正常完）。
	FrameHTTPResponseEnd TunnelFrameType = "http.response.end"
	// FrameHTTPResponseError 桌面 → 网关：本地请求失败，无法产生响应。
	FrameHTTPResponseError TunnelFrameType = "http.response.error"
	// FrameHTTPAbort 网关 → 桌面：手机已断开，取消对应请求。
	// 没有这一帧的话，一个被挂起的 SSE 会在手机离开后一直占着桌面侧连接。
	FrameHTTPAbort TunnelFrameType = "http.abort"
)

// TunnelFrame 是隧道上的每条消息。
//
// 与 gateway 的 ControlFrame 一样用扁平结构：帧类型少、字段重叠，
// 扁平让收发两侧都容易审阅，也避免 interface + 类型断言在解码时出错丢帧。
type TunnelFrame struct {
	Type TunnelFrameType `json:"type"`

	// Devices 仅 FrameRegister 使用。
	Devices []RegisteredDevice `json:"devices,omitempty"`
	// InstanceID 仅 FrameRegister 使用：桌面自己上报的稳定标识。
	//
	// 它**不参与授权**（授权完全由 capability 承担，见
	// internal/gateway/auth.go），只用于两件事：
	//   - 运维展示「现在有几台桌面连着」；
	//   - 同一桌面重连时让网关先摘掉旧连接的索引，
	//     避免两台连接互相覆盖对方的 capability 指向。
	InstanceID string `json:"instanceId,omitempty"`
	// Label 是桌面上报的人读名称（如「liyp 的 MacBook」），仅供运维展示。
	Label string `json:"label,omitempty"`

	// ID 是本次请求的关联键（网关生成）。除 FrameRegister 外都必须存在。
	ID string `json:"id,omitempty"`

	// DeviceID 仅 FrameHTTPRequest 使用：这条请求来自哪台设备。
	//
	// 网关从 capability 反查得到（register 帧里就有这张表）。桌面用它回写
	// 设备的「最后活跃」——桌面自己看不到 capability（请求路径已被网关
	// 剥掉前缀），没有这个字段就不知道是哪台手机在用。
	// 旧版网关不发它，空值表示未知，不影响转发。
	DeviceID string `json:"deviceId,omitempty"`

	// Method / Path / Headers / Body 仅 FrameHTTPRequest 使用。
	Method  string              `json:"method,omitempty"`
	Path    string              `json:"path,omitempty"`
	Headers map[string][]string `json:"headers,omitempty"`
	// Body 是 base64 编码的请求正文（可能为空）。
	Body []byte `json:"body,omitempty"`

	// Status / Headers 仅 FrameHTTPResponseStart、以及 FrameHTTPResponseChunk 不需要。
	Status int `json:"status,omitempty"`

	// Chunk 仅 FrameHTTPResponseChunk 使用：base64 编码的正文片段。
	Chunk []byte `json:"chunk,omitempty"`

	// Error 仅 FrameHTTPResponseError 使用。
	Error string `json:"error,omitempty"`
}

// RegisteredDevice 是桌面在 register 帧里声明的单台设备能力。
//
// 网关**必须**持有 capability 原文才能匹配手机请求路径（`/c/<cap>/`），
// 所以它随帧明文传输——这条链路是 TLS 保护的（wss），不是明文。
type RegisteredDevice struct {
	// DeviceID 用于 UI 展示与灰显「最后活跃」。
	DeviceID string `json:"deviceId"`
	// Capability 是手机连接 `/c/<cap>/` 时使用的串。网关用它建索引。
	Capability string `json:"capability"`
	// Generation 是轮换世代。桌面重复 register 时若世代变化，
	// 网关立即弃用旧串——这是「轮换立刻生效」的唯一实现点。
	Generation uint64 `json:"generation"`
	// Label 供运维展示，不参与授权。
	Label string `json:"label,omitempty"`
	// Pending 表示这台设备尚未在本机被批准。
	//
	// 网关据此把请求挡在桌面之前：未批准的设备连请求都进不了主机。
	// 批准之后桌面重新 register，这一位变 false。
	//
	// 用「未批准」而不是「已批准」上报，是为了让**旧版桌面**（不发这个字段）
	// 保持原行为：缺省 false 即视为已批准，升级网关不会打断它们。
	Pending bool `json:"pending,omitempty"`
}

// EncodeTunnelFrame 把隧道帧编码成单条 JSON 文本消息。
func EncodeTunnelFrame(f TunnelFrame) ([]byte, error) {
	b, err := json.Marshal(f)
	if err != nil {
		return nil, fmt.Errorf("remote: encode tunnel frame %q: %w", f.Type, err)
	}
	return b, nil
}

// DecodeTunnelFrame 解析隧道帧并做基本校验。
//
// 集中校验保证「未知类型一律拒绝」不被某个分支遗漏；
// 同时也把「除 register 外必须有 ID」这条不变量固化在一处。
func DecodeTunnelFrame(data []byte) (TunnelFrame, error) {
	var f TunnelFrame
	if err := json.Unmarshal(data, &f); err != nil {
		return TunnelFrame{}, fmt.Errorf("remote: decode tunnel frame: %w", err)
	}
	switch f.Type {
	case FrameRegister:
		return f, nil
	case FrameHTTPRequest, FrameHTTPAbort,
		FrameHTTPResponseStart, FrameHTTPResponseChunk,
		FrameHTTPResponseEnd, FrameHTTPResponseError:
		if f.ID == "" {
			return TunnelFrame{}, fmt.Errorf("remote: tunnel frame %q has no id", f.Type)
		}
		return f, nil
	case "":
		return TunnelFrame{}, fmt.Errorf("remote: tunnel frame has no type")
	default:
		return TunnelFrame{}, fmt.Errorf("remote: unknown tunnel frame type %q", f.Type)
	}
}
