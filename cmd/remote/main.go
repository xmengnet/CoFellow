// Command remote 是「桌面远控宿主」的独立入口，用于在没有 GUI 的情况下
// 跑起内嵌 web 服务并连上网关——联调与服务器部署都用它。
//
// # 它为什么存在
//
// 联调阶段需要一条「不开 GUI 也能验证整条链路」的路径。GUI 接线涉及窗口、
// 托盘、设置页，一套改下来才看到「手机能不能连」；这里只要一条命令就能验证。
//
// # 与 cmd/app 的关系
//
// 两者都从 ~/.cofellow 读同一份 remote.json，因此**不能同时运行**：
// 它们各自持有 agent.Runtime，而 internal/session 的落盘只有进程内互斥，
// 同时跑会 last-write-wins（手机发的消息覆盖桌面回复之类的静默丢数据）。
// 本命令启动时会打印这条提醒。
//
// 这也是它用 webapi.NewServer（自建 Runtime）而不是 NewServerWithRuntime 的原因：
// 本进程没有宿主 Runtime 可复用，自己就是宿主。
//
// 用法：
//
//	cofellow-remote -workspace /path/to/repo \
//	  -gateway wss://cofellow-gateway.your-domain.example/agent
//
// 首次运行会生成一台设备与它的 capability，并打印配对链接。
// 网关不需要任何预置凭据——capability 本身就是唯一凭据（见 internal/gateway/auth.go）。
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/im"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/remotehost"
	"liyp.cc/cofellow/internal/webapi"
)

func main() {
	workspaceFlag := flag.String("workspace", ".", "工作区目录（会话与终端的默认根）")
	gatewayFlag := flag.String("gateway", remotehost.DefaultGatewayURL, "网关控制端点")
	staticFlag := flag.String("static-dir", "", "外部前端构建产物目录（可选，为空用内嵌）")
	listenFlag := flag.String("listen", "127.0.0.1:0", "本地 web 监听地址（0 端口表示自动分配）")
	flag.Parse()

	// 无头宿主的运行日志：部署在服务器时 stderr 常进 journald，
	// 但内核结算（轮次/模型/工具）只有落到 ~/.cofellow/logs 才能按会话查。
	closeLog := logging.Init(logging.Options{Dir: filepath.Join(config.AppHome(), "logs")})
	defer closeLog()
	// 无头宿主通常由 systemd/脚本托管：stderr 照旧，另落一份文件。
	log.SetOutput(io.MultiWriter(logging.StdLogWriter(), os.Stderr))
	logging.New("remote").Info("host.started", "Remote host starting", logging.Fields{
		Context: map[string]any{
			"listen":    *listenFlag,
			"workspace": *workspaceFlag,
			"gateway":   *gatewayFlag,
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1) 读凭据状态，确保有配对码（一码多设备；设备在首次请求时自动登记）。
	st, err := loadOrInitState(*gatewayFlag)
	if err != nil {
		log.Fatalf("❌ 初始化凭据失败: %v", err)
	}

	// 设备白名单的进程内登记器：把 remote.State 包一层锁，供鉴权闸门与隧道使用。
	reg := newDeviceRegistry(st)

	// 2) 起 web（自建 Runtime：本进程就是宿主）。
	ln, err := net.Listen("tcp", *listenFlag)
	if err != nil {
		log.Fatalf("❌ 监听 %s 失败: %v", *listenFlag, err)
	}
	addr := ln.Addr().String()

	srv, err := webapi.NewServer(ctx, webapi.ServerConfig{
		Host:          "127.0.0.1",
		Port:          0,
		WorkspacePath: *workspaceFlag,
		StaticDir:     *staticFlag,
		// 无头宿主同样挂配对码 + 设备白名单鉴权：经隧道转发的手机请求来自回环，
		// 必须靠隧道标记与设备批准来区分「本机浏览器」与「远程设备」。
		Auth: webapi.NewDeviceGate(reg.PairingCode, reg.Devices, reg.Register),
	})
	if err != nil {
		log.Fatalf("❌ 初始化 Web 服务失败: %v", err)
	}
	go func() {
		if err := srv.Serve(ln); err != nil {
			log.Printf("web serve: %v", err)
		}
	}()

	localBase := "http://" + addr
	_ = remotehost.WriteEndpointFile(remotehost.Endpoint{
		Addr:      addr,
		BaseURL:   localBase,
		PID:       os.Getpid(),
		StartedAt: time.Now().UTC(),
	})

	// 2.5) IM 适配器：复用本进程的 Service。
	//
	// 无头宿主没有 ChatApp，Service 由 webapi.Server 持有；各建一份会让
	// bot 与会话 API 同时写 ~/.cofellow，表现为静默丢数据。
	// 未配置平台时零副作用（不建锁、不起 goroutine、不打日志）。
	imHost, imErr := startIMHost(srv.Service())
	if imErr != nil {
		log.Printf("im: 适配器未能启动：%v", imErr)
	}

	// 3) 起隧道（连网关）。
	if st.Gateway != "" {
		host, _ := os.Hostname()
		tunnel := &remote.TunnelClient{
			GatewayURL:  st.Gateway,
			InstanceID:  host,
			Label:       host,
			LocalBase:   localBase,
			PairingCode: reg.PairingCode,
		}
		go func() {
			if err := tunnel.Run(ctx); err != nil {
				log.Printf("tunnel: %v", err)
			}
		}()
	}

	printPairingInfo(reg.Snapshot(), localBase)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	fmt.Println("\n👋 正在关闭...")
	remotehost.RemoveEndpointFile()
	// 先停适配器再停 web：适配器还在 long-poll 时关掉它的 Service 会
	// 让最后一条消息落到半个轮次上（Stop 内部保证先 cancel 再放锁）。
	if imHost != nil {
		imCtx, imCancel := context.WithTimeout(context.Background(), 12*time.Second)
		_ = imHost.Stop(imCtx)
		imCancel()
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = srv.Stop(shutdownCtx)
}

// startIMHost 按磁盘配置拉起 IM 适配器；无平台启用时返回 nil 且零副作用。
//
// 返回 (*im.Host, nil) 便于调用方在退出时 Stop；err 只表示「配置了但起不来」
// （锁文件不可写等），调用方记日志即可，不影响 web/tunnel。
//
// 刻意不在这里再挂一个 ConfigWatcher：webapi.NewServer 已经为 Runtime 起了
// 一个 800ms 轮询，同一份 config.json 再监听一遍会把读盘成本翻倍，而收益只是
// 「改 token 少重启一次」——无头宿主本来就由 systemd/脚本托管，重启是常态。
func startIMHost(svc *service.Service) (*im.Host, error) {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil || !cfg.Bots.AnyReady() {
		// 读盘失败也让 web 照常起来：无头宿主的主要职责是远控，不是 IM。
		return nil, nil
	}
	host := im.NewHost(im.HostConfig{Bots: cfg.Bots, Service: svc})
	if err := host.Start(); err != nil {
		return host, err
	}
	return host, nil
}

// loadOrInitState 读 remote.json；缺配对码就生成，缺网关地址就写入。
func loadOrInitState(gatewayURL string) (remote.State, error) {
	st, err := remote.Load()
	if err != nil {
		return remote.State{}, err
	}
	changed := false
	if _, created, err := remote.EnsurePairingCode(st); err != nil {
		return remote.State{}, err
	} else if created {
		st, _, _ = remote.EnsurePairingCode(st)
		changed = true
	}
	if st.Gateway == "" && gatewayURL != "" {
		// 与桌面设置页同一套规范化：`-gateway https://host` 也要能连上，
		// 而隧道只认 ws/wss（见 remotehost.NormalizeGatewayURL）。
		normalized, err := remotehost.NormalizeGatewayURL(gatewayURL)
		if err != nil {
			return remote.State{}, err
		}
		st.Gateway = normalized
		changed = true
	}
	if changed {
		if err := remote.Save(st); err != nil {
			return remote.State{}, err
		}
	}
	return st, nil
}

// deviceRegistry 是 cmd/remote 的进程内设备白名单。
//
// 它把 remote.State 包一层锁，提供鉴权闸门与隧道需要的三个取值/回调：
// PairingCode（路由键）、Devices（白名单快照）、Register（upsert 设备）。
// 与桌面版 Controller 的职责相同，只是无头宿主没有 UI 生命周期要协调。
type deviceRegistry struct {
	mu    sync.Mutex
	state remote.State
}

func newDeviceRegistry(st remote.State) *deviceRegistry {
	return &deviceRegistry{state: st}
}

// PairingCode 返回当前配对码。
func (r *deviceRegistry) PairingCode() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.PairingCode
}

// Devices 返回设备白名单副本。
func (r *deviceRegistry) Devices() []remote.Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]remote.Device, len(r.state.Devices))
	copy(out, r.state.Devices)
	return out
}

// Register upsert 一台设备并落盘（新设备立即写入，老设备刷新描述）。
func (r *deviceRegistry) Register(info remote.DeviceInfo) remote.Device {
	if info.DeviceID == "" {
		return remote.Device{}
	}
	r.mu.Lock()
	st, dev, created := remote.RegisterDevice(r.state, info, time.Now())
	r.state = st
	r.mu.Unlock()
	// 无头宿主没有节流需求（请求量远小于桌面），直接落盘。
	if created || info.Name != "" {
		if err := remote.Save(st); err != nil {
			log.Printf("remote: save device: %v", err)
		}
	}
	return dev
}

// Snapshot 返回状态副本，供打印配对信息。
func (r *deviceRegistry) Snapshot() remote.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// printPairingInfo 打印手机扫码需要的全部信息（一码多设备：只打印一条链接）。
func printPairingInfo(st remote.State, localBase string) {
	fmt.Println("==================================================")
	fmt.Printf("🌐 本地 Web:  %s\n", localBase)
	fmt.Printf("🛰  网关:      %s\n", st.Gateway)
	fmt.Printf("📱 配对链接:  %s\n", pairingURL(st.Gateway, st.PairingCode))
	if n := len(st.Devices); n > 0 {
		fmt.Printf("   已登记设备: %d 台（在桌面/本进程批准后可用）\n", n)
	}
	fmt.Println("==================================================")
	fmt.Println("⚠️  本进程自建 Runtime，请勿与桌面版同时运行（会双写 ~/.cofellow）")
	fmt.Printf("   配置目录: %s\n", config.AppHome())
	fmt.Println("   按 Ctrl+C 退出")
}

// pairingURL 拼出手机扫描的完整 URL（网关域名 + 配对码路径）。
func pairingURL(gateway, pairingCode string) string {
	base := ""
	switch {
	case len(gateway) > 6 && gateway[:6] == "wss://":
		base = "https://" + trimSlash(gateway[6:])
	case len(gateway) > 5 && gateway[:5] == "ws://":
		base = "http://" + trimSlash(gateway[5:])
	}
	if base == "" {
		return "（未配置网关）"
	}
	if pairingCode == "" {
		return "（尚未生成配对码）"
	}
	return base + "/c/" + pairingCode + "/"
}

// trimSlash 截掉第一个 '/' 之后的部分。
func trimSlash(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			return s[:i]
		}
	}
	return s
}
