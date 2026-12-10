package remote

// tunnel_proto.go：桌面 ↔ 网关之间的隧道协议（共享类型）。
//
// 为什么需要「隧道」而不是简单反向代理：
// 桌面在家用 NAT 后面，网关**无法主动连它**。所以必须由桌面**出站**拨到网关，
// 再由网关把手机的每条 HTTP 请求封装成帧送进这条已建立的连接——这正是 paseo
// 让 daemon 出站连 relay 的原因（packages/server/src/server/relay-transport.ts）。
//
// 协议只做「HTTP 请求/响应」的搬运，不解析路径语义：
// 网关按配对码找到对应桌面，把请求帧发过去，桌面用本机 http.Client
// 打自己的内嵌服务，再把响应流回送。因此加新接口时隧道层永不需要改。

import (
	"encoding/json"
	"fmt"
)

// TunnelFrameType 是隧道上的帧类型。
type TunnelFrameType string

const (
	// FrameRegister 桌面 → 网关：声明本桌面的配对码。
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

// ViaTunnelHeader 是隧道客户端为每条转发请求加的标记头。
//
// 内嵌 web 服务只监听回环，隧道客户端从 127.0.0.1 打进来——单看对端地址
// 无法区分「本机浏览器（应免鉴权）」与「经隧道转发进来的手机请求（必须鉴权）」。
// 隧道客户端给每条转发的请求盖上这个头，webapi 据此把隧道流量当作「远程」，
// 与绑定在局域网上的外部请求一视同仁。
const ViaTunnelHeader = "X-CoFellow-Via-Tunnel"

// PairingCodeHeader 是转发请求里携带配对码的头。
//
// 网关剥掉 `/c/<code>` 前缀后再转发（前缀改写是它做 HTML/CSS 重写的同一套机制），
// 于是桌面侧看不到路径里的码。网关把码放进这个头，桌面侧的鉴权与局域网模式
// 用同一套「从路径 / cookie / 头取码」逻辑，两种接入形态不再分叉。
const PairingCodeHeader = "X-CoFellow-Pairing-Code"

// DeviceIDHeader 是客户端上报的稳定安装标识（手机 installationId / 浏览器 clientId）。
const DeviceIDHeader = "X-CoFellow-Device-Id"

// DeviceNameHeader 是客户端上报的设备展示名（手机型号/设备名；Web 端可省略，服务端用 UA）。
const DeviceNameHeader = "X-CoFellow-Device-Name"

// DeviceKindHeader 是客户端上报的设备类型（mobile / web）。
const DeviceKindHeader = "X-CoFellow-Device-Kind"

// TunnelFrame 是隧道上的每条消息。
//
// 与 gateway 的 ControlFrame 一样用扁平结构：帧类型少、字段重叠，
// 扁平让收发两侧都容易审阅，也避免 interface + 类型断言在解码时出错丢帧。
type TunnelFrame struct {
	Type TunnelFrameType `json:"type"`

	// PairingCode 仅 FrameRegister 使用：本桌面当前的配对码。
	// 网关用它建路由索引（`/c/<code>/` → 这条连接）。
	PairingCode string `json:"pairingCode,omitempty"`
	// InstanceID 仅 FrameRegister 使用：桌面自己上报的稳定标识。
	//
	// 它**不参与授权**（授权由配对码 + 设备白名单承担），只用于两件事：
	//   - 运维展示「现在有几台桌面连着」；
	//   - 同一桌面重连时让网关先摘掉旧连接的索引。
	InstanceID string `json:"instanceId,omitempty"`
	// Label 是桌面上报的人读名称（如「liyp 的 MacBook」），仅供运维展示。
	Label string `json:"label,omitempty"`

	// ID 是本次请求的关联键（网关生成）。除 FrameRegister 外都必须存在。
	ID string `json:"id,omitempty"`

	// Method / Path / Headers / Body 仅 FrameHTTPRequest 使用。
	Method  string              `json:"method,omitempty"`
	Path    string              `json:"path,omitempty"`
	Headers map[string][]string `json:"headers,omitempty"`
	// Body 是 base64 编码的请求正文（可能为空）。
	Body []byte `json:"body,omitempty"`

	// Status 仅 FrameHTTPResponseStart 使用。
	Status int `json:"status,omitempty"`

	// Chunk 仅 FrameHTTPResponseChunk 使用：base64 编码的正文片段。
	Chunk []byte `json:"chunk,omitempty"`

	// Error 仅 FrameHTTPResponseError 使用。
	Error string `json:"error,omitempty"`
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
