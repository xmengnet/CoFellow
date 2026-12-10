package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/mcp"
)

func newMCPTestRuntime(reg *tools.Registry) *Runtime {
	return &Runtime{
		Registry:        reg,
		mcpClients:      make(map[string]*mcp.Client),
		mcpToolNames:    make(map[string][]string),
		mcpFingerprints: make(map[string]string),
		mcpStatuses:     make(map[string]MCPServerStatus),
	}
}

// fakeMCPHTTPServer 是一个可动态改变工具列表的 HTTP MCP。
type fakeMCPHTTPServer struct {
	server *httptest.Server
	mu     sync.Mutex
	tools  []string
	authOK atomic.Bool
	inits  atomic.Int32
}

func newFakeMCPHTTPServer(t *testing.T, tools ...string) *fakeMCPHTTPServer {
	t.Helper()
	fake := &fakeMCPHTTPServer{tools: append([]string(nil), tools...)}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer mount-test" {
			fake.authOK.Store(true)
		}
		var req mcp.JSONRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			fake.inits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mcp.JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"protocolVersion":"2024-11-05"}`),
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			fake.mu.Lock()
			items := make([]map[string]any, 0, len(fake.tools))
			for _, name := range fake.tools {
				items = append(items, map[string]any{
					"name":        name,
					"description": name + " desc",
					"inputSchema": map[string]any{"type": "object"},
				})
			}
			fake.mu.Unlock()
			payload, _ := json.Marshal(map[string]any{"tools": items})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mcp.JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  payload,
			})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeMCPHTTPServer) initCount() int { return int(f.inits.Load()) }

func (f *fakeMCPHTTPServer) setTools(tools ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools = append([]string(nil), tools...)
}

func (f *fakeMCPHTTPServer) config() config.MCPServerConfig {
	return config.MCPServerConfig{
		Type:      "http",
		URL:       f.server.URL,
		Headers:   map[string]string{"Authorization": "Bearer mount-test"},
		TimeoutMS: 5000,
	}
}

// TestMountMCPServer_HTTP 验证仅填 URL/Headers 的 HTTP MCP 能完成握手，
// 工具以 mcp__<server>__<tool> 注册，鉴权头进入真实请求。
func TestMountMCPServer_HTTP(t *testing.T) {
	fake := newFakeMCPHTTPServer(t, "remote_echo")
	client, discovered, err := mountMCPServer(context.Background(), fake.config())
	if err != nil {
		t.Fatalf("mountMCPServer: %v", err)
	}
	defer func() { _ = client.Close() }()

	if len(discovered) != 1 || discovered[0].Name != "remote_echo" {
		t.Fatalf("discovered = %+v, want remote_echo", discovered)
	}
	if !fake.authOK.Load() {
		t.Fatal("expected custom Authorization header on MCP requests")
	}

	reg := tools.NewRegistry()
	rt := newMCPTestRuntime(reg)
	names, adapters := rt.buildMCPTools("remote-search", discovered)
	if len(names) != 1 || names[0] != "mcp__remote-search__remote_echo" {
		t.Fatalf("built names = %+v", names)
	}
	if len(adapters) != 1 {
		t.Fatalf("built adapters = %d, want 1", len(adapters))
	}
	// P3：MCP 工具不再进全局 Registry，而是挂在会话作用域里。
	if _, ok := reg.Get("mcp__remote-search__remote_echo"); ok {
		t.Fatal("MCP tool must not be registered in the global registry")
	}
}

// TestMCPTransportInference 验证历史配置只有 URL 时按 HTTP 处理。
func TestMCPTransportInference(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.MCPServerConfig
		want string
	}{
		{"explicit-http", config.MCPServerConfig{Type: "http", URL: "https://example.com"}, "http"},
		{"streamable-http", config.MCPServerConfig{Type: "streamable-http", URL: "https://example.com"}, "http"},
		{"explicit-sse", config.MCPServerConfig{Type: "sse", URL: "https://example.com"}, "sse"},
		{"url-only", config.MCPServerConfig{URL: "https://example.com"}, "http"},
		{"command", config.MCPServerConfig{Command: "npx"}, "stdio"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mcpTransport(tc.cfg); got != tc.want {
				t.Fatalf("mcpTransport() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestReloadMCPServers_HotReloadAndStatus 验证配置改动后无需重启：
// 工具集合差分更新、状态真实反映连接结果、停用后工具立刻下线。
func TestReloadMCPServers_HotReloadAndStatus(t *testing.T) {
	fake := newFakeMCPHTTPServer(t, "alpha")
	reg := tools.NewRegistry()
	rt := newMCPTestRuntime(reg)
	servers := map[string]config.MCPServerConfig{"srv": fake.config()}
	rt.Config = &config.AppConfig{MCPServers: servers}

	rt.reloadMCPServers(context.Background(), servers, "")
	if _, ok := rt.registryForWorkspace("", "").Get("mcp__srv__alpha"); !ok {
		t.Fatal("alpha tool not registered after initial mount")
	}
	status := rt.MCPStatus()
	if len(status) != 1 || status[0].State != MCPStateConnected || status[0].ToolCount != 1 {
		t.Fatalf("status after mount = %+v", status)
	}

	// server 工具集变化 + 配置指纹不变：主动重连才会重新拉取工具。
	fake.setTools("alpha", "beta")
	rt.ReconnectMCPServer("srv")
	if _, ok := rt.registryForWorkspace("", "").Get("mcp__srv__beta"); !ok {
		t.Fatal("beta tool not registered after reconnect")
	}
	status = rt.MCPStatus()
	if len(status) != 1 || status[0].ToolCount != 2 {
		t.Fatalf("status after reconnect = %+v", status)
	}

	// 停用：连接关闭、工具从 Registry 移除，状态是 disabled（而不是「运行中」）。
	disabled := fake.config()
	disabled.Disabled = true
	rt.reloadMCPServers(context.Background(), map[string]config.MCPServerConfig{"srv": disabled}, "")
	if _, ok := rt.registryForWorkspace("", "").Get("mcp__srv__alpha"); ok {
		t.Fatal("alpha tool must be removed after disabling server")
	}
	status = rt.MCPStatus()
	if len(status) != 1 || status[0].State != MCPStateDisabled {
		t.Fatalf("status after disable = %+v", status)
	}
}

// TestReloadMCPServers_FailureStatus 连接失败必须记录真实错误，而不是静默跳过。
func TestReloadMCPServers_FailureStatus(t *testing.T) {
	reg := tools.NewRegistry()
	rt := newMCPTestRuntime(reg)
	rt.reloadMCPServers(context.Background(), map[string]config.MCPServerConfig{
		"broken": {Type: "http", URL: "http://127.0.0.1:1", TimeoutMS: 100},
	}, "")

	status := rt.MCPStatus()
	if len(status) != 1 || status[0].State != MCPStateFailed {
		t.Fatalf("status = %+v, want failed", status)
	}
	if strings.TrimSpace(status[0].Error) == "" {
		t.Fatal("failed server must carry an error message")
	}
}

// TestMCPServerAvailableInProject: 状态展示按当前项目判断归属；
// 工具可见性另由会话注册表过滤（连接对全部项目保持）。
func TestMCPServerAvailableInProject(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	cases := []struct {
		name string
		cfg  config.MCPServerConfig
		want bool
	}{
		{"user", config.MCPServerConfig{Scope: "user"}, true},
		{"this", config.MCPServerConfig{Scope: "workspace", ProjectPath: root}, true},
		{"other", config.MCPServerConfig{Scope: "workspace", ProjectPath: other}, false},
		{"legacy", config.MCPServerConfig{Scope: "workspace"}, true},
	}
	for _, c := range cases {
		if got := mcpServerAvailableInProject(c.cfg, root); got != c.want {
			t.Errorf("%s: available = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestMCPExposedToolName 工具名必须 sanitize 且不超过 64 字符。
func TestMCPExposedToolName(t *testing.T) {
	if got := mcpExposedToolName("my server", "do/thing"); got != "mcp__my_server__do_thing" {
		t.Fatalf("exposed name = %q", got)
	}
	longServer := strings.Repeat("s", 50)
	longTool := strings.Repeat("t", 50)
	firstName := mcpExposedToolName(longServer, longTool)
	secondName := mcpExposedToolName(longServer, longTool+"x")
	if len(firstName) > mcpMaxToolNameLen || len(secondName) > mcpMaxToolNameLen {
		t.Fatalf("tool name exceeds %d: %q / %q", mcpMaxToolNameLen, firstName, secondName)
	}
	if firstName == secondName {
		t.Fatal("long tool names must stay distinct after truncation")
	}
}

// TestMCPToolAnnotations 只采纳服务端明确声明的注解，未声明时保持旧语义。
func TestMCPToolAnnotations(t *testing.T) {
	ro := true
	destructive := true

	readOnlyAdapter := mcp.NewToolAdapterAs(nil, "ro", mcp.DiscoveredTool{
		Name:        "search",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: &ro},
	})
	roMeta := readOnlyAdapter.Metadata()
	if !roMeta.ReadOnly || !roMeta.ConcurrentSafe || roMeta.Destructive {
		t.Fatalf("read-only annotations not applied: %+v", roMeta)
	}

	destructiveAdapter := mcp.NewToolAdapterAs(nil, "del", mcp.DiscoveredTool{
		Name:        "delete",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	})
	dMeta := destructiveAdapter.Metadata()
	if !dMeta.Destructive || dMeta.ReadOnly || dMeta.ConcurrentSafe {
		t.Fatalf("destructive annotations not applied: %+v", dMeta)
	}

	plainAdapter := mcp.NewToolAdapterAs(nil, "plain", mcp.DiscoveredTool{Name: "plain"})
	plainMeta := plainAdapter.Metadata()
	if plainMeta.ReadOnly || plainMeta.Destructive || plainMeta.ConcurrentSafe {
		t.Fatalf("unannotated tool must keep legacy safe defaults: %+v", plainMeta)
	}
}

// TestMountableMCPServersKeepsEveryProject: 运行时要连接所有启用项，
// 不能只连当前项目——另一个项目的会话同时在跑时也要有自己的工具。
// 项目内可见性由 registryForWorkspace 按 mcpScopes 过滤。
func TestMountableMCPServersKeepsEveryProject(t *testing.T) {
	servers := map[string]config.MCPServerConfig{
		"user":  {Scope: "user"},
		"projA": {Scope: "workspace", ProjectPath: "/projects/a"},
		"projB": {Scope: "workspace", ProjectPath: "/projects/b"},
		"off":   {Disabled: true},
	}
	got := mountableMCPServers(servers)
	for _, name := range []string{"user", "projA", "projB"} {
		if _, ok := got[name]; !ok {
			t.Errorf("mountableMCPServers dropped %q: another project's session would lose it", name)
		}
	}
	if _, ok := got["off"]; ok {
		t.Error("a disabled server must not be mounted")
	}

	if scope := mcpProjectScope(servers["projA"]); scope != "/projects/a" {
		t.Errorf("workspace scope = %q, want its ProjectPath", scope)
	}
	if scope := mcpProjectScope(servers["user"]); scope != "" {
		t.Errorf("a user-scoped server must have no project scope, got %q", scope)
	}
}

// TestMCPToolsAreScopedPerProject: 用户级 server 对所有项目可见，
// workspace 级只对自己的项目可见；工具不再进全局 Registry。
func TestMCPToolsAreScopedPerProject(t *testing.T) {
	rt := newMCPTestRuntime(tools.NewRegistry())
	wsA, wsB := t.TempDir(), t.TempDir()
	rt.mcpToolsByServer = map[string][]tools.Tool{
		"user":  {stubTool{name: "mcp__user__shared"}},
		"projA": {stubTool{name: "mcp__projA__only"}},
	}
	rt.mcpScopes = map[string]string{"user": "", "projA": wsA}

	has := func(reg *tools.Registry, name string) bool {
		if reg == nil {
			return false
		}
		_, ok := reg.Get(name)
		return ok
	}
	regA := rt.registryForWorkspace(wsA, wsA)
	regB := rt.registryForWorkspace(wsB, wsB)
	if !has(regA, "mcp__user__shared") || !has(regA, "mcp__projA__only") {
		t.Error("project A should see the user server and its own workspace server")
	}
	if !has(regB, "mcp__user__shared") || has(regB, "mcp__projA__only") {
		t.Error("project B should see the user server but not project A's")
	}
	if has(rt.Registry, "mcp__user__shared") || has(rt.Registry, "mcp__projA__only") {
		t.Error("MCP tools must not be registered in the global registry")
	}
}

// TestMCPIdleEvictionReconnectsOnDemand: 空闲回收关闭连接后，工具绑定仍在，
// 下一次执行按配置重新连接（P3b）。
func TestMCPIdleEvictionReconnectsOnDemand(t *testing.T) {
	fake := newFakeMCPHTTPServer(t, "alpha")
	rt := newMCPTestRuntime(tools.NewRegistry())
	servers := map[string]config.MCPServerConfig{"srv": fake.config()}
	rt.Config = &config.AppConfig{MCPServers: servers}
	rt.reloadMCPServers(context.Background(), servers, "")

	if fake.initCount() != 1 {
		t.Fatalf("initial connects = %d, want 1", fake.initCount())
	}
	rt.evictIdleMCPClients(time.Nanosecond)
	rt.mcpMu.Lock()
	_, still := rt.mcpClients["srv"]
	rt.mcpMu.Unlock()
	if still {
		t.Fatal("idle eviction should close the connection")
	}

	client, err := rt.acquireMCPClient(context.Background(), "srv")
	if err != nil || client == nil {
		t.Fatalf("acquire after eviction: %v", err)
	}
	if fake.initCount() != 2 {
		t.Fatalf("connects after reacquire = %d, want 2", fake.initCount())
	}
	// 工具面不因回收消失。
	if _, ok := rt.registryForWorkspace("", "").Get("mcp__srv__alpha"); !ok {
		t.Error("tool binding must survive idle eviction")
	}
}

// TestDisablingMCPServerUpdatesRunningSessionRegistry: 只停用（没有新连接）时
// 也必须把新注册表推给已创建会话，否则模型仍能看到一个调用必失败的工具。
func TestDisablingMCPServerUpdatesRunningSessionRegistry(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	fake := newFakeMCPHTTPServer(t, "alpha")
	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()
	servers := map[string]config.MCPServerConfig{"srv": fake.config()}
	rt.reloadMCPServers(context.Background(), servers, "")

	ws := t.TempDir()
	sess, err := rt.SessStore.CreateSessionWithProject(ws, "mcp scope", "", "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	runner := rt.NewSessionRunner(sess.ID, ws)
	tl, ok := runner.(*loop.TurnLoop)
	if !ok {
		t.Fatalf("runner is not a TurnLoop: %T", runner)
	}
	if _, ok := tl.Registry().Get("mcp__srv__alpha"); !ok {
		t.Fatal("alpha tool should be in the session registry after mount")
	}

	disabled := fake.config()
	disabled.Disabled = true
	rt.reloadMCPServers(context.Background(), map[string]config.MCPServerConfig{"srv": disabled}, "")
	if _, ok := tl.Registry().Get("mcp__srv__alpha"); ok {
		t.Fatal("disabling the server must remove its tool from the running session registry")
	}
}

// TestMCPEvictionSkipsInFlightCalls: 正在执行的 MCP 调用不能被空闲回收中断。
func TestMCPEvictionSkipsInFlightCalls(t *testing.T) {
	fake := newFakeMCPHTTPServer(t, "alpha")
	rt := newMCPTestRuntime(tools.NewRegistry())
	servers := map[string]config.MCPServerConfig{"srv": fake.config()}
	rt.Config = &config.AppConfig{MCPServers: servers}
	rt.reloadMCPServers(context.Background(), servers, "")

	client, release, err := rt.acquireMCPClientLease(context.Background(), "srv")
	if err != nil || client == nil {
		t.Fatalf("lease: %v", err)
	}
	rt.evictIdleMCPClients(time.Nanosecond)
	rt.mcpMu.Lock()
	_, still := rt.mcpClients["srv"]
	rt.mcpMu.Unlock()
	if !still {
		t.Fatal("an in-flight MCP call must keep its connection alive")
	}

	release()
	time.Sleep(2 * time.Millisecond)
	rt.evictIdleMCPClients(time.Millisecond)
	rt.mcpMu.Lock()
	_, still = rt.mcpClients["srv"]
	rt.mcpMu.Unlock()
	if still {
		t.Fatal("after release, an idle connection should be evicted")
	}
}

// TestMCPDisableDefersCloseForInFlight: 配置移除时仍有调用在途，
// 连接先退役，最后一个调用释放后再关闭（对齐原版 lease 归零语义）。
func TestMCPDisableDefersCloseForInFlight(t *testing.T) {
	fake := newFakeMCPHTTPServer(t, "alpha")
	rt := newMCPTestRuntime(tools.NewRegistry())
	servers := map[string]config.MCPServerConfig{"srv": fake.config()}
	rt.Config = &config.AppConfig{MCPServers: servers}
	rt.reloadMCPServers(context.Background(), servers, "")

	_, release, err := rt.acquireMCPClientLease(context.Background(), "srv")
	if err != nil || release == nil {
		t.Fatalf("lease: %v", err)
	}
	disabled := fake.config()
	disabled.Disabled = true
	rt.reloadMCPServers(context.Background(), map[string]config.MCPServerConfig{"srv": disabled}, "")

	rt.mcpMu.Lock()
	_, active := rt.mcpClients["srv"]
	retired := len(rt.mcpRetired["srv"])
	rt.mcpMu.Unlock()
	if active {
		t.Fatal("a disabled server must leave the active client map")
	}
	if retired != 1 {
		t.Fatalf("retired clients = %d, want 1 while a call is in flight", retired)
	}

	release()
	rt.mcpMu.Lock()
	retired = len(rt.mcpRetired["srv"])
	rt.mcpMu.Unlock()
	if retired != 0 {
		t.Fatalf("retired clients = %d, want 0 after the last call released", retired)
	}
}
