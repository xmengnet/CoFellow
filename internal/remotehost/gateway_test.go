package remotehost

import "testing"

// TestNormalizeGatewayURL 钉住「用户怎么填都能连上」的口径。
//
// 为什么这条口径必须由测试守住：隧道用 gorilla/websocket 拨号，而它只认
// ws/wss —— 用户从浏览器地址栏复制来的 `https://host` 会直接变成
// errMalformedURL，随后是 30s 一次的无限退避，界面只会说「网关离线」。
// 这个失败模式（地址格式错 vs 服务器没起）在 UI 上无法区分，
// 所以必须在写盘前就把格式统一掉。
func TestNormalizeGatewayURL(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"裸域名补 wss 与默认路径":  {"cofellow-gateway.example.com", "wss://cofellow-gateway.example.com/agent"},
		"https 转 wss":     {"https://cofellow-gateway.example.com", "wss://cofellow-gateway.example.com/agent"},
		"http 转 ws":       {"http://127.0.0.1:8080", "ws://127.0.0.1:8080/agent"},
		"wss 原样保留":        {"wss://gw.example/agent", "wss://gw.example/agent"},
		"反代子路径原样保留":       {"https://gw.example/cofellow/agent", "wss://gw.example/cofellow/agent"},
		"带尾斜杠仍补默认路径":      {"https://gw.example/", "wss://gw.example/agent"},
		"显式带协议不带路径":       {"ws://127.0.0.1:9000", "ws://127.0.0.1:9000/agent"},
		"首尾空白被裁掉":         {"  https://gw.example  ", "wss://gw.example/agent"},
		"空串表示不连网关":        {"", ""},
		"只有空白表示不连网关":      {"   ", ""},
		"大写协议也能识别":        {"HTTPS://gw.example", "wss://gw.example/agent"},
		"域名带端口且无协议":       {"gw.example:443", "wss://gw.example:443/agent"},
		"域名带端口与自定义路径":     {"gw.example:8080/custom", "wss://gw.example:8080/custom"},
		"已带 agent 路径不重复补": {"https://gw.example/agent", "wss://gw.example/agent"},
	}

	for name, tc := range cases {
		got, err := NormalizeGatewayURL(tc.in)
		if err != nil {
			t.Errorf("%s: NormalizeGatewayURL(%q) error: %v", name, tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: NormalizeGatewayURL(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
	}
}

// TestNormalizeGatewayURL_RejectsUnsupportedScheme 非 ws/wss/http/https 必须报错。
//
// 静默接受 `ftp://host` 只会把问题推迟到隧道拨号时，那里只有日志没有界面。
func TestNormalizeGatewayURL_RejectsUnsupportedScheme(t *testing.T) {
	for _, in := range []string{
		"ftp://gw.example",
		"file:///tmp/x",
		"grpc://gw.example",
		"https://",
		"://gw.example",
	} {
		if got, err := NormalizeGatewayURL(in); err == nil {
			t.Errorf("NormalizeGatewayURL(%q) = %q, want error", in, got)
		}
	}
}
