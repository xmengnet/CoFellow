package remotehost

// manager_test.go：Manager 的并发安全与隧道生命周期。
//
// 这个文件里的两条测试都来自真实的 bug：
//
//  1. TestManager_StartDoesNotDeadlock —— Start 持 m.mu 后又调用了会再次
//     取锁的 instanceID()。sync.Mutex 不可重入，开启远控时界面直接卡死。
//  2. TestManager_TunnelSurvivesBeyondStartupWindow —— 隧道 ctx 曾绑定在
//     调用方的 20 秒启动超时上，20 秒后连接悄悄断掉，界面显示「网关离线」
//     而网关侧 agents 归零。
//
// 两者都难以靠人工复现（一个卡死、一个要等），所以固化成测试。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"net/http"
	"net/http/httptest"

	"liyp.cc/cofellow/internal/gateway"
	"liyp.cc/cofellow/internal/remote"
)

// TestManager_StartDoesNotDeadlock 验证 Start 不会因锁重入卡死。
//
// 只需证明 Start 能在限定时间内返回：它有 web 服务与隧道两段，
// 前者需要真实 Runtime（这里用 nil Mounted 会失败），
// 所以本测试只覆盖**持锁路径**——直接调 startTunnelLocked 之外，
// 用一个超时观察 Start 是否会卡住。
//
// 真正的防线是 instanceIDLocked 的存在：任何人把持锁路径里的
// instanceIDLocked 改回 instanceID，这里就会超时失败。
func TestManager_StartDoesNotDeadlock(t *testing.T) {
	isolateRemoteState(t)
	gwBase := startFakeGatewayOrSkip(t)

	mgr := New(Config{
		GatewayURL: strings.Replace(gwBase, "http://", "ws://", 1) + "/agent",
		InstanceID: "deadlock-test",
		Label:      "deadlock",
		Devices:    func() []remote.RegisteredDevice { return nil },
		Logf:       func(string, ...any) {},
	})

	done := make(chan struct{})
	go func() {
		// 只启隧道（Start 需要 Runtime，这里跳过它）：
		// 死锁发生在 startTunnelLocked 内部调 instanceID 上。
		mgr.mu.Lock()
		mgr.baseURL = "http://127.0.0.1:1"
		mgr.startTunnelLocked()
		mgr.running = true
		mgr.mu.Unlock()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("startTunnelLocked did not return within 3s: mutex re-entrancy deadlock " +
			"(held m.mu then called instanceID, which locks m.mu again)")
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = mgr.Stop(ctx)
	})
}

// TestManager_TunnelSurvivesBeyondStartupWindow 验证隧道不绑定调用方的启动超时。
func TestManager_TunnelSurvivesBeyondStartupWindow(t *testing.T) {
	isolateRemoteState(t)
	if testing.Short() {
		t.Skip("需要真实等待，-short 下跳过")
	}

	gwBase := startFakeGatewayOrSkip(t)
	dev, _ := deviceForRemote(t)

	mgr := New(Config{
		GatewayURL: strings.Replace(gwBase, "http://", "ws://", 1) + "/agent",
		InstanceID: "lifetime-test",
		Label:      "lifetime",
		Devices: func() []remote.RegisteredDevice {
			return []remote.RegisteredDevice{{
				DeviceID:   dev.DeviceID,
				Capability: dev.Capability,
				Generation: dev.Generation,
			}}
		},
		Logf: func(string, ...any) {},
	})

	mgr.mu.Lock()
	mgr.baseURL = "http://127.0.0.1:1"
	mgr.startTunnelLocked()
	mgr.running = true
	mgr.mu.Unlock()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = mgr.Stop(ctx)
	})

	waitAgents(t, gwBase, 1, 5*time.Second)

	// 等足够久，连接必须还活着（被修的 bug 会在短期 ctx 取消时断开）。
	time.Sleep(2 * time.Second)

	if agents := agentCount(t, gwBase); agents < 1 {
		t.Fatalf("agents = %d after the startup window, want >= 1 "+
			"(the tunnel must not be bound to a caller-owned short-lived context)", agents)
	}
}

// isolateRemoteState 把 remote.json 重定向到临时目录。
//
// **每个碰 Manager/Controller 的测试都必须先调它。**
// 曾经漏掉过：manager_test 直接用了真实的 ~/.cofellow/remote.json，
// 把测试的 gateway 地址与假设备写进了生产配置——用户界面因此显示
// 错误的网关（http://127.0.0.1:随机端口）且二维码生成失败。
//
// 用 SetStatePath 而不是 t.Setenv("COFELLOW_HOME")：config.AppHome()
// 会把首次解析结果缓存进包级变量，后续测试看到的仍是同一个 home。
func isolateRemoteState(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), remote.RemoteFileName)
	restore := remote.SetStatePath(path)
	t.Cleanup(restore)
}

// startFakeGatewayOrSkip 起一个真实网关（真 WS 升级 + 真帧序列化）。
//
// 用真实 gateway.Server 而不是手搓假服务：被测的正是「隧道与网关之间的
// 连接生命周期」，换成假服务等于把被测层也替换掉。
func startFakeGatewayOrSkip(t *testing.T) string {
	t.Helper()
	gw := gateway.NewServer()
	mux := http.NewServeMux()
	gw.RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// deviceForRemote 造一台真实设备声明。
func deviceForRemote(t *testing.T) (remote.Device, string) {
	t.Helper()
	capability, err := remote.GenerateCapability()
	if err != nil {
		t.Fatalf("GenerateCapability: %v", err)
	}
	return remote.Device{
		DeviceID:   "dev_lifetime",
		Capability: capability,
		Generation: 1,
	}, capability
}

// agentCount 查询网关的在线桌面数。
func agentCount(t *testing.T, baseURL string) int {
	t.Helper()
	resp, err := http.Get(baseURL + "/healthz")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var body struct {
		Agents int `json:"agents"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return 0
	}
	return body.Agents
}

// waitAgents 轮询直到达到 want 或超时。
func waitAgents(t *testing.T, baseURL string, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if agentCount(t, baseURL) >= want {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("gateway never reported %d agent(s) within %v", want, timeout)
}

// TestManager_IgnoresStaleTunnelConnState 钉住「旧隧道的断开不能覆盖新隧道」。
//
// RestartTunnel（轮换凭据、改网关、批准设备）先 cancel 旧隧道再起新的。
// 旧隧道的 goroutine 晚一拍退出，它的 setConnected(false) 会落在一个
// 已经由新隧道置 true 的 Manager 上——界面从此永远显示「网关离线」，
// 而手机其实还能用。现场症状就是：手机正常、桌面红字离线。
func TestManager_IgnoresStaleTunnelConnState(t *testing.T) {
	isolateRemoteState(t)

	m := New(Config{})
	stale := &remote.TunnelClient{}
	current := &remote.TunnelClient{}
	m.tunnel = current

	staleHook := m.connStateHook(stale)
	currentHook := m.connStateHook(current)

	// 旧隧道迟到的断开：不能把「未知」改成 false，也不能覆盖 true。
	staleHook(false)
	if m.AgentConnected() {
		t.Fatal("stale tunnel set connected=true")
	}

	currentHook(true)
	if !m.AgentConnected() {
		t.Fatal("current tunnel state was not recorded")
	}

	staleHook(false)
	if !m.AgentConnected() {
		t.Fatal("stale tunnel callback clobbered the current connection state")
	}

	// 新隧道自己断开才作数。
	currentHook(false)
	if m.AgentConnected() {
		t.Fatal("current tunnel disconnect was ignored")
	}
}
