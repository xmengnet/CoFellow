package gateway

// phone.go：手机侧的两种入口——HTTP（含 SSE 长连接）与 WebSocket。
//
// 两者都通过隧道把字节送进桌面，但形态不同：
//
//   - HTTP：网关扮演「给手机看的服务器」，逐字节回刷响应。
//     对 SSE 尤其重要：桌面送来的 chunk 必须立刻 Flush，否则手机会看到
//     「连接建立了但什么都没显示」，这正是 Nginx 侧也必须关 buffering 的原因。
//
//   - WebSocket：手机那条连接本身是 WS，桌面侧的 web 服务也是 WS。
//     网关不能真的建立一条到桌面的 WS（到达不了），而是把 WS 消息当
//     HTTP 升级请求转发给桌面，再把桌面回送的帧转回手机的 WS 连接。
//     R1 阶段先**不支持**手机 WS 透传（终端 WS 是 R2/R3 的事），
//     端点返回 501 并说明原因——比默默失败更容易排查。

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/remote"
)

// httpRequestTimeout 是普通 HTTP 请求的等待上限。
//
// SSE 例外（见 isStreamingRequest）：长连接不能用这个值限制，
// 否则「任务跑十分钟」的流式响应会被网关提前掐断。
const httpRequestTimeout = 60 * time.Second

// responseHeaderTimeout 是等待桌面回「响应头已就绪」的上限。
// 比正文超时短：桌面若连响应头都给不出来，多半是内嵌服务没起来。
const responseHeaderTimeout = 15 * time.Second

// handlePhoneHTTP 处理手机/浏览器发来的 HTTP 请求。
//
// 路径重写：`/c/{code}/foo` → 转发给桌面的 `/foo`。
// 网关只按配对码找到对应桌面，不判断设备是否被批准——设备白名单在桌面
// 内嵌 web 那层校验：网关把配对码放进 `X-CoFellow-Pairing-Code` 头转发，
// 桌面侧据此走统一鉴权（与局域网模式同一套），并读取客户端上报的设备身份头。
func (s *Server) handlePhoneHTTP(w http.ResponseWriter, r *http.Request) {
	pairingCode := r.PathValue("cap")
	ac, ok := s.lookupAgent(pairingCode)
	if !ok {
		// 404：这条配对码没有任何在线桌面声明它（链接错了或桌面没开）。
		// 设备是否被批准不在这里判断，因此不会再出现「待批准」这一分支——
		// 那由桌面内嵌 web 回 403 device-pending-approval。
		http.NotFound(w, r)
		return
	}

	// 剥离配对码前缀，得到桌面侧的路径。
	rest := strings.TrimPrefix(r.URL.Path, "/c/"+pairingCode)
	if rest == "" {
		rest = "/"
	}
	if !strings.HasPrefix(rest, "/") {
		rest = "/" + rest
	}
	if r.URL.RawQuery != "" {
		rest += "?" + r.URL.RawQuery
	}

	body, err := readBodyLimited(r.Body, maxFrameBytes)
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}

	id := newRequestID()
	pending := s.registerPending(id, pairingCode)
	defer s.releasePending(id)

	// 组装并发送请求帧。
	var bodyField []byte
	if len(body) > 0 {
		bodyField = body // encoding/json 会把 []byte 编码为 base64
	}
	reqFrame := remote.TunnelFrame{
		Type:    remote.FrameHTTPRequest,
		ID:      id,
		Method:  r.Method,
		Path:    rest,
		Headers: r.Header.Clone(),
		Body:    bodyField,
	}
	if reqFrame.Headers == nil {
		reqFrame.Headers = make(http.Header)
	}
	// 去掉网关侧的 Host（对桌面无意义），补上转发协议与真实来源。
	delete(reqFrame.Headers, "Host")
	reqFrame.Headers["X-Forwarded-Proto"] = []string{schemeOf(r)}
	if ip := clientIP(r); ip != "" {
		reqFrame.Headers["X-Forwarded-For"] = []string{ip}
	}
	// 把配对码交给桌面侧鉴权：网关已按它路由，但桌面内嵌 web 看不见路径里的码
	// （前缀已被剥掉），必须显式转发，才能与局域网模式共用同一套「从路径/头取码」。
	// 设备身份头（Device-Id/Name/Kind）由 r.Header.Clone() 原样保留在这里。
	reqFrame.Headers[remote.PairingCodeHeader] = []string{pairingCode}

	if err := ac.send(reqFrame); err != nil {
		http.Error(w, "agent unavailable", http.StatusBadGateway)
		return
	}

	// 等响应头。这里同时监听手机断开：手机走了就没必要继续转发。
	ctx := r.Context()
	streaming := isStreamingRequest(rest, reqFrame.Headers)

	var headerTimer <-chan time.Time
	if streaming {
		headerTimer = never() // 流式请求不设头部超时
	} else {
		headerTimer = time.After(responseHeaderTimeout)
	}

	var start remote.TunnelFrame
	select {
	case <-ctx.Done():
		s.abortRequest(ac, id)
		return
	case <-headerTimer:
		s.abortRequest(ac, id)
		http.Error(w, "agent response timeout", http.StatusGatewayTimeout)
		return
	case start = <-pending.ch:
		if start.Type == remote.FrameHTTPResponseError {
			http.Error(w, "agent error: "+start.Error, http.StatusBadGateway)
			return
		}
		if start.Type != remote.FrameHTTPResponseStart {
			http.Error(w, "agent protocol error", http.StatusBadGateway)
			return
		}
	}

	// 若是 HTML，走「缓冲全文后改写」路径；否则保持逐块流式转发。
	//
	// 为什么 HTML 要改写：前端是 SPA，Vite 产出的 index.html 里资源引用
	// 是**绝对路径**（`/assets/index-xxx.js`）。手机经 `/c/<cap>/` 访问时，
	// 浏览器会把这些请求打到网关根（`/assets/...`）而不是 `/c/<cap>/assets/...`，
	// 网关根是 404 → JS/CSS 全加载失败 → 白屏。
	//
	// 为什么不能改前端构建：Vite 的 base 是编译期固定的，
	// 而每台手机的 capability 不同，无法预知前缀。只能在网关这层按请求改写。
	//
	// 为什么不能像其他代理那样只加 <base href>：Vite 产出的既有绝对路径
	// 又有动态 import 的相对路径，`<base>` 只对前者生效，不完整。
	// 直接替换前缀最可靠。
	if isHTMLResponse(start.Headers) {
		s.streamText(w, ctx, ac, id, pending, start, "html", pairingCode)
		return
	}
	if isCSSResponse(start.Headers) {
		// CSS 里的 `url(/assets/...)`（字体、图片）同样会丢前缀：
		// 手机上表现为「字体加载失败、图标缺失」，虽然不白屏但观感明显不对。
		s.streamText(w, ctx, ac, id, pending, start, "css", pairingCode)
		return
	}

	// 刷响应头。SSE 必须立刻可见，所以这里显式 Flush。
	copyResponseHeaders(w.Header(), http.Header(start.Headers))
	w.WriteHeader(start.Status)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	// 逐块转发正文。每个 chunk 都 Flush 一次——这是 SSE 能实时显示的唯一前提。
	var bodyTimer <-chan time.Time
	if streaming {
		bodyTimer = never()
	} else {
		bodyTimer = time.After(httpRequestTimeout)
	}

	for {
		select {
		case <-ctx.Done():
			s.abortRequest(ac, id)
			return
		case <-bodyTimer:
			// 超时不算「响应错误」：SSE 之外的请求正常应当很快结束，
			// 走到这里说明桌面侧卡住了，索性断开让手机重试。
			s.abortRequest(ac, id)
			return
		case f := <-pending.ch:
			switch f.Type {
			case remote.FrameHTTPResponseChunk:
				if _, err := w.Write(f.Chunk); err != nil {
					s.abortRequest(ac, id)
					return
				}
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
			case remote.FrameHTTPResponseEnd:
				return
			case remote.FrameHTTPResponseError:
				// 已经写过头/正文了，不能再改状态码；只能断开。
				log.Printf("gateway: agent error mid-response %s: %s", id, f.Error)
				return
			default:
				log.Printf("gateway: unexpected mid-response frame %q", f.Type)
			}
		}
	}
}

// handlePhoneWS 在 R1 阶段返回 501。
//
// 为什么不现在实现：手机 WS 透传要求网关在「一条 WS 连接上跑 WS 协议」，
// 而当前隧道是帧化的 HTTP。两种做法：
//
//   - 把 WS 当成特殊 HTTP 请求转发（Upgrade 语义要完整透传），复杂度高；
//   - 或让桌面接受「隧道内 WS 帧」（新增隧道帧类型）。
//
// 终端 WS 是 R2/R3 的事，R1 只需要 REST + SSE 就能验证整条链路
// （会话列表、发消息、流式回复都不走 WS）。先明确 501 而不是半残实现。
func (s *Server) handlePhoneWS(w http.ResponseWriter, r *http.Request) {
	pairingCode := r.PathValue("cap")
	if _, ok := s.lookupAgent(pairingCode); !ok {
		http.NotFound(w, r)
		return
	}
	http.Error(w, "websocket passthrough is not implemented yet (R2)", http.StatusNotImplemented)
}

// registerPending 登记一条在途请求。
func (s *Server) registerPending(id, pairingCode string) *pendingRequest {
	p := &pendingRequest{
		ch:          make(chan remote.TunnelFrame, 8),
		pairingCode: pairingCode,
	}
	s.mu.Lock()
	s.pending[id] = p
	s.mu.Unlock()
	return p
}

// releasePending 清理在途请求登记。幂等。
func (s *Server) releasePending(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

// abortRequest 通知桌面取消一条请求。
//
// 必须发：否则手机离开后，桌面上的 SSE 连接会一直挂着，
// 长时间积累会耗尽桌面的连接数（每个挂着的流都占一条到内嵌 web 的连接）。
func (s *Server) abortRequest(ac *agentConn, id string) {
	_ = ac.send(remote.TunnelFrame{Type: remote.FrameHTTPAbort, ID: id})
}

// readBodyLimited 读取请求正文并限制大小。
//
// 用自己实现的循环而不是 http.MaxBytesReader 的原因：
// 后者会关闭请求体，而我们需要在超限时仍能写出完整的 413 响应。
func readBodyLimited(body io.Reader, limit int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	buf := make([]byte, 0, 64<<10)
	chunk := make([]byte, 32<<10)
	var total int64
	for {
		n, err := body.Read(chunk)
		if n > 0 {
			total += int64(n)
			if total > limit {
				return nil, errBodyTooLarge
			}
			buf = append(buf, chunk[:n]...)
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

var errBodyTooLarge = &bodyTooLargeError{}

type bodyTooLargeError struct{}

func (*bodyTooLargeError) Error() string { return "body too large" }

// copyResponseHeaders 把桌面回送的响应头写进 ResponseWriter。
//
// 跳过头：网关自己的响应边界由 ResponseWriter 管，逐跳头（Connection 等）
// 不该透传；Content-Length 也要去掉——SSE 与分块传输下它是错的，
// 而 Go 的 ResponseWriter 会按实际写入长度自行处理。
func copyResponseHeaders(dst http.Header, src http.Header) {
	for k, vv := range src {
		switch http.CanonicalHeaderKey(k) {
		case "Connection", "Keep-Alive", "Transfer-Encoding",
			"Content-Length", "Upgrade", "Proxy-Authenticate",
			"Proxy-Authorization", "Te", "Trailer", "Set-Cookie":
			// Set-Cookie 也跳过：手机侧走原生 App/WebView，桌面侧的 cookie
			// 语义与网关的 capability 鉴权无关，透传只会造成混乱。
			continue
		}
		for _, v := range vv {
			// 用 Add 而不是 Set：同名多值头（如 Vary）必须全部保留。
			dst.Add(k, v)
		}
	}
}

// isStreamingRequest 判断一个请求是否可能是长连接流（SSE）。
//
// 判据是 Accept 头里的 text/event-stream。不看路径的原因：
// 桌面侧若新增流式端点，网关不需要跟着改——这是「网关不懂业务」的直接体现。
func isStreamingRequest(path string, headers http.Header) bool {
	_ = path
	for _, v := range headers["Accept"] {
		if strings.Contains(strings.ToLower(v), "text/event-stream") {
			return true
		}
	}
	return false
}

// schemeOf 推断网关为手机提供服务的协议。
func schemeOf(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	// 网关通常部署在 Nginx 后面：以反代传来的 X-Forwarded-Proto 为准，
	// 否则桌面侧会生成 http:// 的绝对 URL，手机上的混合内容会被浏览器拒绝。
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		return p
	}
	return "http"
}

// clientIP 取手机的真实来源地址，写进转发头供桌面展示。
//
// 网关在 Nginx 后面时对端是反代，真实 IP 在 X-Forwarded-For 的首段；
// 直连时退回 RemoteAddr。只是展示信息，不参与授权。
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i >= 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// never 返回一个永不触发的通道，用于「不设超时」的分支。
// 用 nil channel 不行（select 会永久阻塞且不可取消），
// 用一个空 channel 才能让 select 继续响应其它 case。
func never() <-chan time.Time {
	return make(chan time.Time)
}

// isCSSResponse 判断是否为需要改写 url() 的样式表。
func isCSSResponse(h http.Header) bool {
	ct := h.Get("Content-Type")
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.EqualFold(strings.TrimSpace(ct), "text/css")
}

// isHTMLResponse 判断响应是否为需要改写的 HTML。
//
// 只看 Content-Type，不看路径：桌面侧的 web 服务可能把任意路径映射到
// index.html（SPA 的 history 回退），按路径判断会漏掉那些情况。
func isHTMLResponse(h http.Header) bool {
	ct := h.Get("Content-Type")
	if ct == "" {
		return false
	}
	// 去掉 charset 等参数：`text/html; charset=utf-8` 也要命中。
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.EqualFold(strings.TrimSpace(ct), "text/html")
}

// textRewriteTimeout 是等待可改写响应（HTML/CSS）全文的上限。
//
// 这类响应通常几 KB、毫秒级返回；设超时只是为了不因异常桌面卡住连接。
const textRewriteTimeout = 20 * time.Second

// textRewriteMaxBytes 是允许缓冲的上限。
//
// 超过就不改写、直接透传：改写是「尽力而为」的体验优化，
// 不该为了它把大响应全部堆在网关内存里（也不会真的出现这么大的 index.html；
// 但 CSS 在开发态可能接近这个量级）。
const textRewriteMaxBytes = 8 << 20

// streamText 缓冲整段文本响应（HTML 或 CSS）、补上 capability 前缀，再写给手机。
//
// 只处理两种会被浏览器当作「站点根路径」的引用形式：
//
//	src="/..."  href="/..."        （script/link/img 等属性）
//	from="/..."  import("/...")    （较少见，但 vite 的预加载提示会用到）
//
// 不处理 `//host/...`（协议相对 URL，指向别的站点）与 `http(s)://...`（外链）。
// kind 决定用哪种改写：`html` 注入 base 变量并改 src/href，`css` 改 url()。
func (s *Server) streamText(
	w http.ResponseWriter,
	ctx context.Context,
	ac *agentConn,
	id string,
	pending *pendingRequest,
	start remote.TunnelFrame,
	kind, capability string,
) {
	prefix := "/c/" + capability

	var buf strings.Builder
	deadline := time.After(textRewriteTimeout)

	for {
		select {
		case <-ctx.Done():
			s.abortRequest(ac, id)
			return
		case <-deadline:
			s.abortRequest(ac, id)
			http.Error(w, "agent response timeout", http.StatusGatewayTimeout)
			return
		case f := <-pending.ch:
			switch f.Type {
			case remote.FrameHTTPResponseChunk:
				if buf.Len()+len(f.Chunk) > textRewriteMaxBytes {
					// 超限：放弃改写，把已缓冲的内容原样写出去并继续透传。
					// 保守处理——宁可前缀不对，也不要在网关里攒无界内存。
					writeTextPassthrough(w, start, buf.String())
					s.streamRest(w, ctx, ac, id, pending)
					return
				}
				buf.Write(f.Chunk)

			case remote.FrameHTTPResponseEnd:
				var rewritten string
				if kind == "css" {
					rewritten = rewriteCSSPaths(buf.String(), prefix)
				} else {
					rewritten = rewriteHTMLPaths(injectBasePath(buf.String(), prefix), prefix)
				}
				writeTextPassthrough(w, start, rewritten)
				return

			case remote.FrameHTTPResponseError:
				log.Printf("gateway: agent error mid-%s %s: %s", kind, id, f.Error)
				return

			default:
				log.Printf("gateway: unexpected frame in %s %q", kind, f.Type)
			}
		}
	}
}

// injectBasePath 在 <head> 最前面插入一个全局变量，供前端拼接 API 基址。
//
// # 为什么需要它（这是「静态资源 200 但 API 全 404」的根因）
//
// 前端用 `fetch('/api/sessions')` 这类**站点根绝对路径**。本地直连时页面
// 就在根路径，天然正确；但经 `/c/<cap>/` 访问时浏览器会把请求解析成
// `/api/sessions`（丢掉前缀），网关根路径是 404 —— 于是所有接口都挂。
//
// 让前端自己根据 `location.pathname` 猜前缀是不可靠的（页面可能因为
// SPA 回退落在 `/c/<cap>/index.html`，也可能落在别的路径），
// 所以由网关在这里显式注入，前端只读。
//
// `<head>` 不存在时插到 `<html>` 之后，都找不到则前置到文档开头——
// 静态文件不一定严格合规（HTML5 允许省略 head），三种情况都覆盖。
func injectBasePath(html, prefix string) string {
	script := `<script>window.__COFELLOW_BASE__=` + strconv.Quote(prefix) + `;</script>`

	if i := strings.Index(strings.ToLower(html), "<head>"); i >= 0 {
		at := i + len("<head>")
		return html[:at] + script + html[at:]
	}
	if i := strings.Index(strings.ToLower(html), "<html"); i >= 0 {
		// 找到 <html ...> 的闭合 '>'。
		if j := strings.IndexByte(html[i:], '>'); j >= 0 {
			at := i + j + 1
			return html[:at] + script + html[at:]
		}
	}
	return script + html
}

// rewriteCSSPaths 给 CSS 里的绝对 url() 补 capability 前缀。
//
// 字体文件（woff2）在 CSS 里以 `url(/assets/geist-xxx.woff2)` 出现，
// 与 HTML 里的一样会丢前缀。协议相对（`url(//host/...)`）与
// `data:` / `http(s):` 一律跳过。
func rewriteCSSPaths(css, prefix string) string {
	const needle = "url(/"
	var b strings.Builder
	b.Grow(len(css))

	for {
		i := strings.Index(css, needle)
		if i < 0 {
			b.WriteString(css)
			return b.String()
		}
		b.WriteString(css[:i])
		b.WriteString("url(")

		rest := css[i+len(needle):] // 第一个 '/' 之后
		if strings.HasPrefix(rest, "/") {
			// 协议相对 URL，原样保留。
			b.WriteByte('/')
			css = rest
			continue
		}
		b.WriteString(prefix)
		b.WriteByte('/')
		css = rest
	}
}

// rewriteHTMLPaths 把 HTML 里的站点根绝对路径补上 capability 前缀。
//
// 只改写**单斜杠**开头的路径（`"/assets/x.js"`）。必须显式排除：
//
//   - 协议相对 URL：`"//cdn.example.com/x.js"` —— 指向别的站点，
//     补前缀会变成 `/c/<cap>//cdn...`，直接坏掉。（这条曾经写错过，
//     被 TestGateway_HTMLRewriteKeepsExternalLinks 抓到。）
//   - 完整 URL：`"https://..."` —— 同上。
//
// 用字符串替换而不是 HTML 解析器：目标模式极其固定（Vite 产出的
// `src="/..."` / `href="/..."`），引入解析器反而会重排属性、
// 改变空白，让 diff 与调试变复杂。
func rewriteHTMLPaths(html, prefix string) string {
	// 逐属性扫描而不是 NewReplacer：需要「恰好一个斜杠」的条件，
	// 而字符串替换无法表达「后面不能紧跟第二个斜杠」。
	//
	// 正则是安全的：这里处理的是**可信来源**（桌面自己的内嵌静态文件），
	// 且模式固定为 `属性名="` 后跟单个 `/`。
	for _, attr := range []string{"src", "href", "from"} {
		html = singleSlashAttr(html, attr, prefix)
	}
	html = strings.ReplaceAll(html, `import("/`, `import("`+prefix+`/`)
	return html
}

// singleSlashAttr 给 `attr="/xxx"` 补前缀，但跳过 `attr="//xxx"`（协议相对 URL）
// 与 `attr="http..."`（绝对 URL）。
//
// 手工扫描而不是正则：需要看「斜杠后面是不是又一个斜杠」这个上下文，
// 用正则表达它只会更难读（负向断言 + 引号边界）。
func singleSlashAttr(html, attr, prefix string) string {
	needle := attr + `="/`
	var b strings.Builder
	b.Grow(len(html))

	for {
		i := strings.Index(html, needle)
		if i < 0 {
			b.WriteString(html)
			return b.String()
		}
		// 写入匹配点之前的内容 + 原样的 `attr="`。
		b.WriteString(html[:i])
		b.WriteString(attr)
		b.WriteString(`="`)

		rest := html[i+len(needle):] // 指向第一个 `/` 之后
		// 至少一个 `/` 已经写在 needle 里；若紧跟又一个 `/`，是协议相对 URL。
		if strings.HasPrefix(rest, "/") {
			// 协议相对：原样写回剩余的斜杠，不做前缀。
			b.WriteByte('/')
			html = rest
			continue
		}
		// 普通根路径：补前缀。
		b.WriteString(prefix)
		b.WriteByte('/')
		html = rest
	}
}

// writeTextPassthrough 写出改写后的响应体。
//
// 必须在写响应头之前调用：Content-Length 会因改写而变化，
// 因此删掉它让 Go 自行按实际写入长度处理（分块传输）。
func writeTextPassthrough(w http.ResponseWriter, start remote.TunnelFrame, body string) {
	h := make(http.Header, len(start.Headers))
	for k, vv := range http.Header(start.Headers) {
		if http.CanonicalHeaderKey(k) == "Content-Length" {
			continue
		}
		h[k] = vv
	}
	copyResponseHeaders(w.Header(), h)
	w.WriteHeader(start.Status)
	_, _ = io.WriteString(w, body)
}

// streamRest 在放弃改写后继续逐块透传剩余正文。
func (s *Server) streamRest(w http.ResponseWriter, ctx context.Context, ac *agentConn, id string, pending *pendingRequest) {
	for {
		select {
		case <-ctx.Done():
			s.abortRequest(ac, id)
			return
		case f := <-pending.ch:
			switch f.Type {
			case remote.FrameHTTPResponseChunk:
				if _, err := w.Write(f.Chunk); err != nil {
					s.abortRequest(ac, id)
					return
				}
			case remote.FrameHTTPResponseEnd:
				return
			case remote.FrameHTTPResponseError:
				return
			}
		}
	}
}
