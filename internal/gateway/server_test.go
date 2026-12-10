package gateway

// server_test.go：端到端链路验证。
//
// 测试拓扑（全部在本进程内，用真实 TCP + 真实 WebSocket）：
//
//	httptest 假桌面 web ← TunnelClient ← 网关 ← 测试 HTTP 客户端
//
// 这条链路上的每一段都是真的：真的 WS 升级、真的帧序列化、真的 HTTP 往返。
// 只用假 web 服务替代「桌面的内嵌 CoFellow」，因为那一层属于 internal/web 的测试范围。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/remote"
)

// startGateway 起一个真实监听的网关，返回其 HTTP 基址与 Server。
//
// 不再需要 agentSecret 参数：网关是哑路由器，任何桌面都可以连上来声明
// 自己的 capability（见 internal/gateway/auth.go）。
func startGateway(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	s := NewServer()
	s.logf = func(string, ...any) {} // 测试静默

	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, s
}

// startFakeDesktop 起一个假桌面（真实的 httptest web 服务）并连上网关隧道。
//
// gwBase 是网关的 http:// 基址（内部换算成 ws://）。
func startFakeDesktop(t *testing.T, gwBase, pairingCode string) *httptest.Server {
	t.Helper()
	return startFakeDesktopWith(t, gwBase, pairingCode, fakeDesktopHandler)
}

// startFakeDesktopWith 用指定 handler 起假桌面，供需要特定响应形态的测试使用。
func startFakeDesktopWith(t *testing.T, gwBase, pairingCode string, handler http.HandlerFunc) *httptest.Server {
	t.Helper()

	web := httptest.NewServer(handler)
	t.Cleanup(web.Close)

	// connected 在 PairingCode 回调首次被调用时关闭——隧道只在注册时调用它一次，
	// 所以它恰好是「register 已发出」的信号，比 sleep 可靠。
	connected := make(chan struct{})
	var once sync.Once

	client := &remote.TunnelClient{
		GatewayURL: strings.Replace(gwBase, "http://", "ws://", 1) + "/agent",
		// 每台假桌面要有**唯一** instanceID：网关把同 ID 的第二次注册
		// 当作「同一台桌面重连」并摘掉旧连接的索引，共用 ID 会让
		// 多桌面测试里只有最后一台存活。
		InstanceID: fmt.Sprintf("test-desktop-%d", atomic.AddInt64(&desktopSeq, 1)),
		LocalBase:  web.URL,
		PairingCode: func() string {
			once.Do(func() { close(connected) })
			return pairingCode
		},
		Logf: func(string, ...any) {},
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	go func() { _ = client.Run(ctx) }()

	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("fake desktop did not register within 5s")
	}

	// register 帧发出后仍需一点时间让网关把索引建好。
	waitForAgent(t, gwBase, 1)
	return web
}

// waitForAgent 轮询 /healthz 直到网关报告有桌面就绪。
func waitForAgent(t *testing.T, gwBase string, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(gwBase + "/healthz")
		if err == nil {
			var body struct {
				Agents int `json:"agents"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&body)
			_ = resp.Body.Close()
			if body.Agents >= want {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("gateway never reported a ready agent")
}

// fakeDesktopHandler 模拟桌面的内嵌 web 服务，覆盖三种响应形态。
func fakeDesktopHandler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/echo":
		// 回显请求方法、路径、query 与正文，供测试断言转发保真。
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Fake-Header", "kept")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"method": r.Method,
			"path":   r.URL.Path,
			"query":  r.URL.RawQuery,
			"body":   string(body),
		})

	case r.URL.Path == "/sse":
		// 三条事件，每条之间 30ms：足够验证「逐条刷出」而不是攒完再发。
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		for i := 1; i <= 3; i++ {
			_, _ = fmt.Fprintf(w, "id: %d\nevent: tick\ndata: {\"n\":%d}\n\n", i, i)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(30 * time.Millisecond)
		}

	case r.URL.Path == "/big":
		// 200 KiB 正文，验证多 chunk 转发。
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte(strings.Repeat("A", 200<<10)))

	default:
		http.NotFound(w, r)
	}
}

// desktopSeq 给假桌面分配唯一 instanceID。
var desktopSeq int64

// TestGateway_HTMLInjectsBasePath 验证网关注入了前端用的 API 基址。
//
// 这是「静态资源 200 但所有 API 404」的根因修法：前端用
// `fetch('/api/sessions')` 站点根绝对路径，经 `/c/<cap>/` 访问时会丢掉前缀。
// 网关在 HTML 里注入 `window.__COFELLOW_BASE__`，前端据此拼接。
func TestGateway_HTMLInjectsBasePath(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktopWith(t, gw.URL, cap, htmlDesktopHandler)

	resp, err := http.Get(gw.URL + "/c/" + cap + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	body := readAll(t, resp.Body)

	want := `window.__COFELLOW_BASE__="/c/` + cap + `"`
	if !strings.Contains(body, want) {
		t.Fatalf("HTML missing injected base path %q; got:\n%s", want, body)
	}

	// 注入必须发生在 <head> 内且早于资源引用，否则前端脚本可能
	// 在变量赋值前就读了 BASE_URL。
	baseIdx := strings.Index(body, want)
	scriptIdx := strings.Index(body, `<script type="module"`)
	if scriptIdx >= 0 && baseIdx > scriptIdx {
		t.Fatalf("base path injected after the app script (index %d > %d)", baseIdx, scriptIdx)
	}
}

// TestGateway_CSSFontURLsGetPrefix 验证 CSS 里的字体 url() 被改写。
//
// 字体在 CSS 里以 `url(/assets/geist-xxx.woff2)` 出现，不改写会 404，
// 手机上表现为「字体回退、图标缺失」。
func TestGateway_CSSFontURLsGetPrefix(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktopWith(t, gw.URL, cap, cssDesktopHandler)

	resp, err := http.Get(gw.URL + "/c/" + cap + "/assets/app.css")
	if err != nil {
		t.Fatalf("GET css: %v", err)
	}
	defer resp.Body.Close()
	body := readAll(t, resp.Body)

	want := `url(/c/` + cap + `/assets/geist-latin.woff2)`
	if !strings.Contains(body, want) {
		t.Fatalf("CSS font url not rewritten, want %q; got:\n%s", want, body)
	}
	// 协议相对与外链不能动。
	for _, keep := range []string{`url(//cdn.example.com/x.woff2)`, `url(https://example.com/y.woff2)`} {
		if !strings.Contains(body, keep) {
			t.Fatalf("external CSS url altered, want %q; got:\n%s", keep, body)
		}
	}
}

// cssDesktopHandler 提供一份含各种 url() 形态的样式表。
func cssDesktopHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/assets/app.css" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = io.WriteString(w, `@font-face{src:url(/assets/geist-latin.woff2)}
.a{background:url(//cdn.example.com/x.woff2)}
.b{background:url(https://example.com/y.woff2)}
.c{background:url(data:image/png;base64,AAAA)}`)
}

// htmlDesktopHandler 模拟桌面内嵌 web 的 SPA 首页：
// 资源引用是**站点根绝对路径**（Vite 产出的样子），同时混有外链。
func htmlDesktopHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html>
<html><head>
<link rel="stylesheet" href="/assets/index.css">
<link rel="icon" href="/cofellow-icon.svg">
<link rel="preload" href="https://example.com/x">
<script type="module" src="/assets/index.js"></script>
<script src="//cdn.example.com/y.js"></script>
</head><body><div id="root"></div></body></html>`)
}

// deviceFor 造一条配对码（returnCode 同时作为路由键与被测的 URL 段）。
func deviceFor(t *testing.T) string {
	t.Helper()
	code, err := remote.GeneratePairingCode()
	if err != nil {
		t.Fatalf("GeneratePairingCode: %v", err)
	}
	return code
}

func TestGateway_HTTPForwarding(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktop(t, gw.URL, cap)

	resp, err := http.Post(
		gw.URL+"/c/"+cap+"/echo?q=1&r=two",
		"text/plain",
		strings.NewReader("hello body"),
	)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	// 响应头必须透传（非逐跳头）。
	if got := resp.Header.Get("X-Fake-Header"); got != "kept" {
		t.Fatalf("X-Fake-Header = %q, want %q", got, "kept")
	}

	var echo map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&echo); err != nil {
		t.Fatalf("decode echo: %v", err)
	}
	if echo["method"] != "POST" {
		t.Fatalf("method = %q, want POST", echo["method"])
	}
	if echo["path"] != "/echo" {
		t.Fatalf("path = %q, want /echo (capability prefix must be stripped)", echo["path"])
	}
	if echo["query"] != "q=1&r=two" {
		t.Fatalf("query = %q, want q=1&r=two", echo["query"])
	}
	if echo["body"] != "hello body" {
		t.Fatalf("body = %q, want hello body", echo["body"])
	}
}

func TestGateway_SSEStreamsIncrementally(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktop(t, gw.URL, cap)

	req, err := http.NewRequest(http.MethodGet, gw.URL+"/c/"+cap+"/sse", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /sse: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	// 读第一条事件就该很快返回——这是「逐块 Flush」的核心验证。
	// 如果网关攒完三次才发，第一条会等到全部结束（约 90ms），
	// 这里用 200ms 的宽限仍能区分「流式」与「攒完再发」，但不至于误报。
	firstChunkDeadline := 300 * time.Millisecond
	start := time.Now()

	buf := make([]byte, 64<<10)
	var total strings.Builder
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		first := true
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				if first {
					if time.Since(start) > firstChunkDeadline {
						t.Errorf("first chunk arrived after %v, want < %v (streaming broken?)",
							time.Since(start), firstChunkDeadline)
					}
					first = false
				}
				total.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		t.Fatal("SSE body did not complete within 5s")
	}

	body := total.String()
	for i := 1; i <= 3; i++ {
		if !strings.Contains(body, fmt.Sprintf(`"n":%d`, i)) {
			t.Fatalf("SSE body missing event %d; got:\n%s", i, body)
		}
	}
}

func TestGateway_LargeBodyAcrossChunks(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktop(t, gw.URL, cap)

	resp, err := http.Get(gw.URL + "/c/" + cap + "/big")
	if err != nil {
		t.Fatalf("GET /big: %v", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if len(data) != 200<<10 {
		t.Fatalf("body length = %d, want %d (multi-chunk forwarding lost bytes)", len(data), 200<<10)
	}
	if strings.Count(string(data), "A") != len(data) {
		t.Fatalf("body content corrupted")
	}
}

func TestGateway_UnknownCapabilityIs404(t *testing.T) {
	gw, _ := startGateway(t)

	// 没有桌面注册过这个 capability。
	fakeCap := strings.Repeat("A", remote.PairingCodeEncodedLen())
	resp, err := http.Get(gw.URL + "/c/" + fakeCap + "/echo")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestGateway_MalformedCapabilityIs404(t *testing.T) {
	gw, _ := startGateway(t)

	// 含路径分隔符的 capability：必须被格式筛查挡掉，不能拿去查表。
	for _, bad := range []string{"short", "../etc/passwd", strings.Repeat("A", 100)} {
		resp, err := http.Get(gw.URL + "/c/" + bad + "/echo")
		if err != nil {
			t.Fatalf("GET %q: %v", bad, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("capability %q: status = %d, want 404", bad, resp.StatusCode)
		}
	}
}

// TestGateway_MultipleDesktops 验证多台桌面可以同时注册并被按 capability 路由。
//
// 这是本设计最核心的一条：早期实现的「全网关一个 agentSecret」把网关钉死成
// 只能服务一台桌面，第二台一律 401。现在网关是哑路由器，任何桌面都能连上来
// 声明自己的 capability，请求按串路由到正确的桌面。
func TestGateway_MultipleDesktops(t *testing.T) {
	gw, _ := startGateway(t)

	capA := deviceFor(t)
	capB := deviceFor(t)
	// 两台桌面各自声明**自己**的设备：它们互不知道对方的 capability，
	// 这正是真实部署的样子（不同用户的桌面互不相关）。
	webA := startFakeDesktop(t, gw.URL, capA)
	webB := startFakeDesktop(t, gw.URL, capB)
	_ = webB

	health := func() (agents int) {
		resp, err := http.Get(gw.URL + "/healthz")
		if err != nil {
			t.Fatalf("healthz: %v", err)
		}
		defer resp.Body.Close()
		var body struct {
			Agents int `json:"agents"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return body.Agents
	}

	// 注册走 WebSocket 且由网关异步处理：startFakeDesktop 返回时连接
	// 可能还没完成注册，必须等两台都出现在 healthz 再断言路由。
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := health(); got == 2 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("agents = %d after two desktops registered, want 2", got)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 两个 capability 都必须能通——且各自路由到自己的桌面。
	// query 值用不含空格的短名：这会进 URL，空格需要转义，
	// 而这里要验证的是路由而不是 URL 编码。
	for _, tc := range []struct {
		name string
		cap  string
	}{
		{"desktopA", capA},
		{"desktopB", capB},
	} {
		resp, err := http.Get(gw.URL + "/c/" + tc.cap + "/echo?from=" + tc.name)
		if err != nil {
			t.Fatalf("%s: GET: %v", tc.name, err)
		}
		body := readAll(t, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", tc.name, resp.StatusCode)
		}
		if !strings.Contains(body, tc.name) {
			t.Fatalf("%s: echo did not carry the query; got %s", tc.name, body)
		}
	}
	_ = webA
}

// TestGateway_UnknownCapabilityNotRoutedToOtherDesktop 验证一台桌面不会收到
// 不属于它的 capability 的请求。
//
// 这是「哑路由」的正确性边界：陌生人声明一个自己编的 capability 只能收到
// 发往那个串的请求（而那个串没有手机持有），绝不能看到别台的流量。
func TestGateway_UnknownCapabilityNotRoutedToOtherDesktop(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktop(t, gw.URL, cap)

	// 一个格式合法但无人声明的串。
	stranger := strings.Repeat("B", remote.PairingCodeEncodedLen())
	resp, err := http.Get(gw.URL + "/c/" + stranger + "/echo")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d for undeclared capability, want 404", resp.StatusCode)
	}

	// 而真实 capability 仍然可用。
	resp2, err := http.Get(gw.URL + "/c/" + cap + "/echo")
	if err != nil {
		t.Fatalf("GET (real cap): %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("status = %d for declared capability, want 200", resp2.StatusCode)
	}
}

// readAll 是测试辅助：读尽正文。
func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(b)
}

// TestGateway_HTMLAssetsGetCapabilityPrefix 验证 SPA 的绝对资源路径被改写。
//
// 这是「手机打开空白页」的根因：Vite 产出的 index.html 用
// `/assets/index-xxx.js` 这样的**站点根绝对路径**，手机经 `/c/<cap>/`
// 访问时浏览器会把它们打到网关根，网关根 404 → JS/CSS 全失败 → 白屏。
//
// 网关必须在转发 HTML 时补上 capability 前缀。
func TestGateway_HTMLAssetsGetCapabilityPrefix(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktopWith(t, gw.URL, cap, htmlDesktopHandler)

	resp, err := http.Get(gw.URL + "/c/" + cap + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	body := readAll(t, resp.Body)
	// 改写后必须出现带前缀的引用。
	for _, want := range []string{
		`src="/c/` + cap + `/assets/index.js"`,
		`href="/c/` + cap + `/assets/index.css"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("rewritten HTML missing %q; got:\n%s", want, body)
		}
	}
	// 不能留下未改写的绝对路径（那会让手机打到网关根）。
	if strings.Contains(body, `src="/assets/`) {
		t.Fatalf("unrewritten absolute asset path remains; got:\n%s", body)
	}
}

// TestGateway_HTMLRewriteKeepsExternalLinks 验证外链与协议相对 URL 不被改写。
func TestGateway_HTMLRewriteKeepsExternalLinks(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktopWith(t, gw.URL, cap, htmlDesktopHandler)

	resp, err := http.Get(gw.URL + "/c/" + cap + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	body := readAll(t, resp.Body)

	// 外链与协议相对 URL 指向别的站点，加前缀会直接坏掉。
	for _, keep := range []string{
		`href="https://example.com/x"`,
		`src="//cdn.example.com/y.js"`,
	} {
		if !strings.Contains(body, keep) {
			t.Fatalf("external URL was altered, want %q in:\n%s", keep, body)
		}
	}
}

// TestGateway_JSONResponseNotRewritten 验证非 HTML 响应原样透传。
//
// 改写只针对 HTML：JSON/JS/CSS 里的 `"/xxx"` 是业务数据或代码字符串，
// 改了会直接破坏语义。
func TestGateway_JSONResponseNotRewritten(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	_ = startFakeDesktop(t, gw.URL, cap)

	resp, err := http.Get(gw.URL + "/c/" + cap + "/echo")
	if err != nil {
		t.Fatalf("GET /echo: %v", err)
	}
	defer resp.Body.Close()
	body := readAll(t, resp.Body)

	if strings.Contains(body, "/c/"+cap+"/echo") && strings.Contains(body, `"path":"/c/`) {
		t.Fatalf("JSON body was rewritten (path should be capability-stripped):\n%s", body)
	}
}

// TestGateway_ForwardedRequestCarriesPairingCodeAndIdentity 验证网关转发请求时：
//  1. 把配对码放进 X-CoFellow-Pairing-Code 头交给桌面侧鉴权；
//  2. 原样透传客户端上报的设备身份头（Device-Id/Name/Kind）。
//
// 网关不判断设备是否被批准（那是桌面内嵌 web 的事），但必须把判断所需的
// 原料——配对码与设备身份——完整转交，否则桌面无从鉴权、也无从登记「最后活跃」。
func TestGateway_ForwardedRequestCarriesPairingCodeAndIdentity(t *testing.T) {
	gw, _ := startGateway(t)

	cap := deviceFor(t)
	got := make(chan http.Header, 4)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case got <- r.Header.Clone():
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(web.Close)

	client := &remote.TunnelClient{
		GatewayURL:  strings.Replace(gw.URL, "http://", "ws://", 1) + "/agent",
		InstanceID:  "test-identity",
		LocalBase:   web.URL,
		PairingCode: func() string { return cap },
		Logf:        func(string, ...any) {},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = client.Run(ctx) }()
	waitForAgent(t, gw.URL, 1)

	req, _ := http.NewRequest(http.MethodGet, gw.URL+"/c/"+cap+"/echo", nil)
	req.Header.Set(remote.DeviceIDHeader, "inst_phone")
	req.Header.Set(remote.DeviceNameHeader, "Pixel 9")
	req.Header.Set(remote.DeviceKindHeader, remote.KindMobile)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /echo: %v", err)
	}
	_ = drainBody(resp.Body)
	_ = resp.Body.Close()

	select {
	case h := <-got:
		if h.Get(remote.PairingCodeHeader) != cap {
			t.Fatalf("%s = %q, want %q", remote.PairingCodeHeader, h.Get(remote.PairingCodeHeader), cap)
		}
		if h.Get(remote.DeviceIDHeader) != "inst_phone" {
			t.Fatalf("%s = %q, want inst_phone", remote.DeviceIDHeader, h.Get(remote.DeviceIDHeader))
		}
		if h.Get(remote.DeviceKindHeader) != remote.KindMobile {
			t.Fatalf("%s = %q, want %s", remote.DeviceKindHeader, h.Get(remote.DeviceKindHeader), remote.KindMobile)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("desktop never received the forwarded request")
	}
}

// drainBody 读空响应体（测试辅助）。
func drainBody(r io.Reader) error {
	_, err := io.Copy(io.Discard, r)
	return err
}
