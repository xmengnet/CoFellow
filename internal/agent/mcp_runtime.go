package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/mcp"
)

// mcpLog 记录 MCP 连接生命周期。设置页能看到的只有最终状态，
// 失败原因与耗时只在连接协程里可得；不落日志时用户报「MCP 连不上」
// 只能靠复现。
var mcpLog = logging.New("adapters.mcp")

// MCP 运行态管理。
//
// 设计目标（2026-11-29）：
//  1. 配置改动（设置页保存 / 外部改写 config.json）必须热生效，不必重启；
//  2. 设置页展示的是真实连接状态，而不是「Disabled=false 就叫运行中」；
//  3. 启动不阻塞窗口：连接在后台协程完成，失败可重连；
//  4. workspace 作用域真正按当前项目过滤；
//  5. 工具名带 mcp__<server>__<tool> 命名空间，避免多个 server 同名工具互相覆盖。

// MCPStatusState 是一个 MCP server 的运行状态。
type MCPStatusState string

const (
	MCPStateConnecting MCPStatusState = "connecting"
	MCPStateConnected  MCPStatusState = "connected"
	MCPStateFailed     MCPStatusState = "failed"
	MCPStateDisabled   MCPStatusState = "disabled"
	MCPStateOutOfScope MCPStatusState = "out_of_scope"
	// MCPStateNeedsAuth 表示远程 MCP 因 401/403 拒绝：需要填写请求头或完成授权，
	// 与「连不上 / 协议不兼容」区分开，UI 才给得出正确的下一步动作。
	MCPStateNeedsAuth MCPStatusState = "needs_auth"
)

// MCPServerStatus 是 MCP server 运行状态快照，供设置页展示。
type MCPServerStatus struct {
	Name      string         `json:"name"`
	State     MCPStatusState `json:"state"`
	ToolCount int            `json:"toolCount"`
	Tools     []string       `json:"tools,omitempty"`
	Error     string         `json:"error,omitempty"`
}

const (
	mcpMountConcurrency = 4
	mcpMaxToolNameLen   = 64
)

// mountableMCPServers 去掉停用项，**不按项目过滤**。
//
// workspace 作用域的 server 仍要全部连接：不同项目的会话可能同时运行，
// 只连当前项目会让另一项目的会话看不到自己的工具。项目内可见性由
// 各会话的注册表只注入可见的工具；连接本身按 server
// 配置（含各自 cwd/env）建立，互不影响。
func mountableMCPServers(servers map[string]config.MCPServerConfig) map[string]config.MCPServerConfig {
	out := make(map[string]config.MCPServerConfig, len(servers))
	for name, cfg := range servers {
		if cfg.Disabled {
			continue
		}
		out[name] = cfg
	}
	return out
}

// mcpServerAvailableInProject 判断 workspace 作用域的 server 是否属于当前项目。
//
// 旧配置只有 ProjectID、没有 ProjectPath：无法在运行时反查项目路径，
// 此时按用户级处理（保持升级前行为），由设置页在用户重新保存时补齐路径。
func mcpServerAvailableInProject(cfg config.MCPServerConfig, projectRoot string) bool {
	scope := strings.ToLower(strings.TrimSpace(cfg.Scope))
	if scope != "workspace" && scope != "project" {
		return true
	}
	target := strings.TrimSpace(cfg.ProjectPath)
	if target == "" {
		return true
	}
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return false
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		targetAbs = target
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		rootAbs = root
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(targetAbs), filepath.Clean(rootAbs))
	}
	return filepath.Clean(targetAbs) == filepath.Clean(rootAbs)
}

// defaultMCPIdleGrace 是用户级 MCP 连接的空闲回收阈值。
//
// 连接关闭后工具绑定仍在，下一次执行会按配置重新连接；因此回收只影响
// 进程/内存占用，不影响工具面。
const defaultMCPIdleGrace = 10 * time.Minute

// acquireMCPClient 取该 server 的连接；空闲回收后按配置重新建立。
func (r *Runtime) acquireMCPClient(ctx context.Context, server string) (*mcp.Client, error) {
	client, release, err := r.acquireMCPClientLease(ctx, server)
	if release != nil {
		release()
	}
	return client, err
}

// acquireMCPClientLease 取连接并登记一次在途调用；release 必须在调用结束后执行。
//
// 空闲回收据此跳过正在使用的连接：一次 MCP 调用可能超过空闲阈值，
// 只看 lastUsed 会把它中途关掉。
func (r *Runtime) acquireMCPClientLease(ctx context.Context, server string) (*mcp.Client, func(), error) {
	r.mcpMu.Lock()
	if client := r.mcpClients[server]; client != nil {
		if r.mcpLastUsed == nil {
			r.mcpLastUsed = make(map[string]time.Time)
		}
		r.mcpLastUsed[server] = time.Now()
		release := r.trackMCPInFlightLocked(server)
		r.mcpMu.Unlock()
		return client, release, nil
	}
	cfg, ok := r.mcpServers[server]
	closed := r.mcpClosed
	r.mcpMu.Unlock()
	if closed {
		return nil, nil, fmt.Errorf("MCP runtime is closed")
	}
	if !ok || cfg.Disabled {
		return nil, nil, fmt.Errorf("MCP server %q is not enabled; ask the user to enable it in settings", server)
	}

	// 同一 server 的并发重连串行化；拿到锁后先复查，避免重复建连。
	r.mcpApplyMu.Lock()
	defer r.mcpApplyMu.Unlock()
	r.mcpMu.Lock()
	if client := r.mcpClients[server]; client != nil {
		r.mcpLastUsed[server] = time.Now()
		release := r.trackMCPInFlightLocked(server)
		r.mcpMu.Unlock()
		return client, release, nil
	}
	r.mcpMu.Unlock()

	client, discovered, err := mountMCPServer(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	names, adapters := r.buildMCPTools(server, discovered)

	r.mcpMu.Lock()
	if r.mcpClosed {
		r.mcpMu.Unlock()
		_ = client.Close()
		return nil, nil, fmt.Errorf("MCP runtime is closed")
	}
	if r.mcpClients == nil {
		r.mcpClients = make(map[string]*mcp.Client)
	}
	if r.mcpToolNames == nil {
		r.mcpToolNames = make(map[string][]string)
	}
	if r.mcpToolsByServer == nil {
		r.mcpToolsByServer = make(map[string][]tools.Tool)
	}
	if r.mcpLastUsed == nil {
		r.mcpLastUsed = make(map[string]time.Time)
	}
	if r.mcpScopes == nil {
		r.mcpScopes = make(map[string]string)
	}
	if r.mcpFingerprints == nil {
		r.mcpFingerprints = make(map[string]string)
	}
	r.mcpScopes[server] = mcpProjectScope(cfg)
	r.mcpFingerprints[server] = mcpServerFingerprint(cfg)
	r.mcpClients[server] = client
	r.mcpToolNames[server] = names
	r.mcpToolsByServer[server] = adapters
	r.mcpLastUsed[server] = time.Now()
	r.mcpStatuses[server] = MCPServerStatus{
		Name:      server,
		State:     MCPStateConnected,
		ToolCount: len(names),
		Tools:     append([]string(nil), names...),
	}
	release := r.trackMCPInFlightLocked(server)
	r.mcpMu.Unlock()
	r.pushScopeRegistries()
	r.notifyMCPStatus()
	return client, release, nil
}

// trackMCPInFlightLocked 登记一次在途调用，返回幂等的释放函数。调用方需持有 mcpMu。
func (r *Runtime) trackMCPInFlightLocked(server string) func() {
	if r.mcpInFlight == nil {
		r.mcpInFlight = make(map[string]int)
	}
	r.mcpInFlight[server]++
	var once atomic.Bool
	return func() {
		if once.Swap(true) {
			return
		}
		r.mcpMu.Lock()
		if r.mcpInFlight[server] > 0 {
			r.mcpInFlight[server]--
			if r.mcpInFlight[server] == 0 {
				delete(r.mcpInFlight, server)
			}
		}
		if r.mcpLastUsed == nil {
			r.mcpLastUsed = make(map[string]time.Time)
		}
		r.mcpLastUsed[server] = time.Now()
		var retired []*mcp.Client
		if r.mcpInFlight[server] == 0 {
			if list := r.mcpRetired[server]; len(list) > 0 {
				retired = list
				delete(r.mcpRetired, server)
			}
		}
		r.mcpMu.Unlock()
		for _, client := range retired {
			_ = client.Close()
		}
	}
}

// evictIdleMCPClients 关闭空闲超过 idle 的连接。工具绑定保留，执行时重连。
func (r *Runtime) evictIdleMCPClients(idle time.Duration) {
	if r == nil || idle <= 0 {
		return
	}
	now := time.Now()
	var closed []*mcp.Client
	r.mcpMu.Lock()
	for server, client := range r.mcpClients {
		if r.mcpInFlight[server] > 0 {
			continue
		}
		last, ok := r.mcpLastUsed[server]
		if !ok || now.Sub(last) >= idle {
			delete(r.mcpClients, server)
			closed = append(closed, client)
		}
	}
	r.mcpMu.Unlock()
	for _, client := range closed {
		_ = client.Close()
	}
}

// mcpProjectScope 返回 server 的项目归属：workspace 作用域返回 ProjectPath，
// 用户级返回空串（不限项目）。
func mcpProjectScope(cfg config.MCPServerConfig) string {
	scope := strings.ToLower(strings.TrimSpace(cfg.Scope))
	if scope != "workspace" && scope != "project" {
		return ""
	}
	return strings.TrimSpace(cfg.ProjectPath)
}

// mcpServersFingerprint 是整组配置的稳定摘要（encoding/json 会按 map key 排序）。
func mcpServersFingerprint(servers map[string]config.MCPServerConfig) string {
	if len(servers) == 0 {
		return ""
	}
	data, err := json.Marshal(servers)
	if err != nil {
		return fmt.Sprintf("%v", servers)
	}
	return string(data)
}

func mcpServerFingerprint(cfg config.MCPServerConfig) string {
	data, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Sprintf("%v", cfg)
	}
	return string(data)
}

// startMCPMount 在后台建立用户配置的全部 MCP 连接。
//
// 不在 NewRuntime 里同步挂载：每个 server 的握手预算是 30s，串行时
// 几个不可达的 server 就能把窗口拖到几十秒后才出现。
func (r *Runtime) startMCPMount() {
	if r == nil || r.Config == nil || len(r.Config.MCPServers) == 0 {
		return
	}
	servers := cloneMCPServers(r.Config.MCPServers)
	r.mcpMu.Lock()
	r.mcpServers = servers
	r.mcpProjectRoot = r.workspacePath
	projectRoot := r.mcpProjectRoot
	r.mcpMu.Unlock()
	go r.reloadMCPServers(context.Background(), servers, projectRoot)
}

// ApplyMCPServers 用一份最新配置替换 MCP 运行态快照，并在有变化时异步重挂。
//
// 所有配置来源（设置页保存、外部改写、模型/权限等进程内写盘）最终都走这里：
// 即使配置文件监听器的基线被其它热更新路径提前推进，MCP 变更也不会被吞掉。
func (r *Runtime) ApplyMCPServers(servers map[string]config.MCPServerConfig) {
	if r == nil {
		return
	}
	snapshot := cloneMCPServers(servers)

	r.mcpMu.Lock()
	if r.mcpClosed {
		r.mcpMu.Unlock()
		return
	}
	same := mcpServersFingerprint(r.mcpServers) == mcpServersFingerprint(snapshot)
	if same {
		r.mcpMu.Unlock()
		return
	}
	r.mcpServers = snapshot
	projectRoot := r.mcpProjectRoot
	r.mcpMu.Unlock()

	go r.reloadMCPServers(context.Background(), snapshot, projectRoot)
}

func cloneMCPServers(servers map[string]config.MCPServerConfig) map[string]config.MCPServerConfig {
	if len(servers) == 0 {
		return nil
	}
	out := make(map[string]config.MCPServerConfig, len(servers))
	for name, cfg := range servers {
		out[name] = cfg
	}
	return out
}

// ReloadMCPServers 按当前快照异步重挂全部 MCP server（新增/删除/改地址都会差分处理）。
func (r *Runtime) ReloadMCPServers() {
	if r == nil {
		return
	}
	r.mcpMu.Lock()
	servers := cloneMCPServers(r.mcpServers)
	projectRoot := r.mcpProjectRoot
	r.mcpMu.Unlock()
	if len(servers) == 0 {
		return
	}
	go r.reloadMCPServers(context.Background(), servers, projectRoot)
}

// RefreshMCPToolsAsync 在回合边界重新探测已连接 server 的 tools/list。
//
// 配置没变但 server 端工具集变了（远端 MCP 升级、插件热更新了工具声明）时，
// 旧实现只有手动「重连」才能看到新工具。回合边界做一次异步刷新，
// 模型下一轮就能拿到最新工具面，不必重启应用。
//
// 不阻塞轮次：网络探测在后台协程完成；同一时刻只允许一次刷新。
func (r *Runtime) RefreshMCPToolsAsync() {
	if r == nil {
		return
	}
	// 回合边界顺带回收空闲连接：工具绑定会按需重连，回收不会让工具消失。
	r.evictIdleMCPClients(defaultMCPIdleGrace)
	r.mcpMu.Lock()
	if r.mcpClosed || r.mcpRefreshing || len(r.mcpClients) == 0 {
		r.mcpMu.Unlock()
		return
	}
	clients := make(map[string]*mcp.Client, len(r.mcpClients))
	for name, client := range r.mcpClients {
		clients[name] = client
	}
	r.mcpRefreshing = true
	r.mcpMu.Unlock()

	go func() {
		defer func() {
			r.mcpMu.Lock()
			r.mcpRefreshing = false
			r.mcpMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		r.refreshMCPTools(ctx, clients)
	}()
}

// refreshMCPTools 并发探测各 server 的工具清单；单个失败不影响其它 server。
func (r *Runtime) refreshMCPTools(ctx context.Context, clients map[string]*mcp.Client) {
	type refreshResult struct {
		name   string
		client *mcp.Client
		tools  []mcp.DiscoveredTool
		err    error
	}
	results := make(chan refreshResult, len(clients))
	sem := make(chan struct{}, mcpMountConcurrency)
	var wg sync.WaitGroup
	for name, client := range clients {
		name, client := name, client
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			discovered, err := client.ListTools(ctx)
			results <- refreshResult{name: name, client: client, tools: discovered, err: err}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	for res := range results {
		if res.err != nil {
			// 探测失败不改状态：连接本身还在，下一次回合边界会再试。
			mcpLog.Warn("mcp.tools.refresh_failed", "MCP tools/list refresh failed", logging.Fields{
				Status: "failed",
				Context: map[string]any{
					"server": res.name,
					"error":  res.err.Error(),
				},
			})
			continue
		}
		r.applyRefreshedMCPTools(res.name, res.client, res.tools)
	}
	// 所有 server 刷新完统一推一次：每个 server 各推一轮会让
	// 会话注册表被重建 servers × sessions 次。
	r.pushScopeRegistries()
}

// applyRefreshedMCPTools 把一次 tools/list 的结果差量写回注册表与状态快照。
//
// 先 Replace 再 Remove：刷新窗口内同名工具始终可用；只有真正消失的
// 工具才会被摘掉，不会出现「先清空再补」的空档。
func (r *Runtime) applyRefreshedMCPTools(server string, client *mcp.Client, discovered []mcp.DiscoveredTool) {
	if r.Registry == nil {
		return
	}
	names := make([]string, 0, len(discovered))
	seen := make(map[string]bool, len(discovered))
	for _, dt := range discovered {
		exposed := mcpExposedToolName(server, dt.Name)
		if seen[exposed] {
			continue
		}
		seen[exposed] = true
		names = append(names, exposed)
	}

	r.mcpMu.Lock()
	if r.mcpClients[server] != client {
		r.mcpMu.Unlock()
		return
	}
	old := append([]string(nil), r.mcpToolNames[server]...)
	r.mcpMu.Unlock()

	// 名字没变也要 Replace：工具描述/参数 schema 可能在 server 端改过，
	// 下一轮请求必须拿到最新定义。只有名字集合变化才更新状态并通知 UI。
	nameSetChanged := !sameStringSet(old, names)

	names, adapters := r.buildMCPTools(server, discovered)

	r.mcpMu.Lock()
	if r.mcpClosed || r.mcpClients[server] != client {
		r.mcpMu.Unlock()
		return
	}
	if r.mcpToolsByServer == nil {
		r.mcpToolsByServer = make(map[string][]tools.Tool)
	}
	r.mcpToolsByServer[server] = adapters
	r.mcpMu.Unlock()

	nextSet := make(map[string]bool, len(names))
	for _, name := range names {
		nextSet[name] = true
	}
	var removed []string
	for _, name := range old {
		if !nextSet[name] {
			removed = append(removed, name)
		}
	}
	if !nameSetChanged {
		return
	}
	oldSet := make(map[string]bool, len(old))
	for _, name := range old {
		oldSet[name] = true
	}
	var added []string
	for _, name := range names {
		if !oldSet[name] {
			added = append(added, name)
		}
	}

	r.mcpMu.Lock()
	// 连接可能在探测期间被重连替换；不要用旧 client 的结果覆盖新快照。
	if r.mcpClosed || r.mcpClients[server] != client {
		r.mcpMu.Unlock()
		return
	}
	r.mcpToolNames[server] = append([]string(nil), names...)
	r.mcpStatuses[server] = MCPServerStatus{
		Name:      server,
		State:     MCPStateConnected,
		ToolCount: len(names),
		Tools:     append([]string(nil), names...),
	}
	r.mcpMu.Unlock()
	r.notifyMCPStatus()
	mcpLog.Info("mcp.tools.refreshed", "MCP tool list refreshed", logging.Fields{
		Status: "completed",
		Context: map[string]any{
			"server":  server,
			"added":   len(added),
			"removed": len(removed),
		},
	})
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]bool, len(a))
	for _, s := range a {
		set[s] = true
	}
	for _, s := range b {
		if !set[s] {
			return false
		}
	}
	return true
}

// ReconnectMCPServer 强制重连单个 server（设置页「重连」按钮）。
//
// 同步执行，调用方应在后台协程里调用，避免阻塞 UI 线程。
func (r *Runtime) ReconnectMCPServer(name string) {
	if r == nil {
		return
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	r.mcpApplyMu.Lock()
	defer r.mcpApplyMu.Unlock()

	r.mcpMu.Lock()
	delete(r.mcpFingerprints, name)
	servers := cloneMCPServers(r.mcpServers)
	// 兼容测试/极早期调用：快照还没建立时退回 Runtime.Config。
	if len(servers) == 0 && r.Config != nil {
		servers = cloneMCPServers(r.Config.MCPServers)
	}
	projectRoot := r.mcpProjectRoot
	r.mcpMu.Unlock()

	r.reloadMCPServersLocked(context.Background(), servers, projectRoot)
}

// SetMCPStatusCallback 注册「MCP 状态变化」通知（宿主用它触发设置页重绘）。
//
// 回调可能在后台连接协程里调用，实现方必须自行切回 UI 线程。
func (r *Runtime) SetMCPStatusCallback(fn func()) {
	if r == nil {
		return
	}
	r.mcpNotifyMu.Lock()
	r.mcpNotify = fn
	r.mcpNotifyMu.Unlock()
}

func (r *Runtime) notifyMCPStatus() {
	if r == nil {
		return
	}
	r.mcpNotifyMu.RLock()
	fn := r.mcpNotify
	r.mcpNotifyMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// MCPStatus 返回全部已配置 MCP server 的状态快照（按名称排序）。
func (r *Runtime) MCPStatus() []MCPServerStatus {
	if r == nil {
		return nil
	}
	r.mcpMu.Lock()
	defer r.mcpMu.Unlock()

	out := make([]MCPServerStatus, 0, len(r.mcpStatuses))
	for _, st := range r.mcpStatuses {
		st.Tools = append([]string(nil), st.Tools...)
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// reloadMCPServers 串行化所有重挂操作，避免两次配置变更并发关闭/建立同一 client。
func (r *Runtime) reloadMCPServers(ctx context.Context, servers map[string]config.MCPServerConfig, projectRoot string) {
	if r == nil {
		return
	}
	r.mcpApplyMu.Lock()
	defer r.mcpApplyMu.Unlock()
	r.reloadMCPServersLocked(ctx, servers, projectRoot)
}

func (r *Runtime) reloadMCPServersLocked(ctx context.Context, servers map[string]config.MCPServerConfig, projectRoot string) {
	if r == nil || r.Registry == nil {
		return
	}

	filtered := mountableMCPServers(servers)

	r.mcpMu.Lock()
	if r.mcpClosed {
		r.mcpMu.Unlock()
		return
	}
	r.mcpProjectRoot = projectRoot
	r.mcpServers = cloneMCPServers(servers)
	fingerprints := make(map[string]string, len(r.mcpFingerprints))
	for name, fp := range r.mcpFingerprints {
		fingerprints[name] = fp
	}
	oldStatuses := make(map[string]MCPServerStatus, len(r.mcpStatuses))
	for name, st := range r.mcpStatuses {
		oldStatuses[name] = st
	}
	connected := make(map[string]bool, len(r.mcpClients))
	for name := range r.mcpClients {
		connected[name] = true
	}
	r.mcpMu.Unlock()

	// 1. 计算需要新建/重建的 server。
	toMount := make(map[string]config.MCPServerConfig)
	for name, cfg := range filtered {
		if fingerprints[name] != mcpServerFingerprint(cfg) {
			toMount[name] = cfg
		}
	}

	// 2. 先下线即将重建的 server，以及已经不在配置里的 server。
	detached := false
	for name := range fingerprints {
		if _, keep := filtered[name]; !keep {
			r.detachMCPServer(name)
			detached = true
		}
	}
	for name := range toMount {
		r.detachMCPServer(name)
	}

	// 3. 先发布一轮状态：停用/不在当前项目/正在连接/保持原状态。
	nextStatuses := make(map[string]MCPServerStatus, len(servers))
	for name, cfg := range servers {
		_, mounting := toMount[name]
		switch {
		case cfg.Disabled:
			nextStatuses[name] = MCPServerStatus{Name: name, State: MCPStateDisabled}
		case !mcpServerAvailableInProject(cfg, projectRoot) && !connected[name]:
			// 属于其他项目、且那一边也还没连上：对本项目就是不可见。
			nextStatuses[name] = MCPServerStatus{
				Name:  name,
				State: MCPStateOutOfScope,
				Error: "该项目未启用此 MCP 服务器",
			}
		case mounting:
			nextStatuses[name] = MCPServerStatus{Name: name, State: MCPStateConnecting}
		default:
			if st, ok := oldStatuses[name]; ok && connected[name] {
				st.State = MCPStateConnected
				nextStatuses[name] = st
			} else if connected[name] {
				nextStatuses[name] = MCPServerStatus{Name: name, State: MCPStateConnected}
			} else if st, ok := oldStatuses[name]; ok {
				nextStatuses[name] = st
			} else {
				nextStatuses[name] = MCPServerStatus{Name: name, State: MCPStateConnecting}
			}
		}
	}
	r.mcpMu.Lock()
	r.mcpStatuses = nextStatuses
	r.mcpMu.Unlock()
	r.notifyMCPStatus()

	if len(toMount) == 0 {
		// 仅停用/删除（例如 server 被 disabled）时不会有新连接，但会话注册表
		// 里还留着旧工具绑定；必须推一次，否则模型能看到一个永远报
		// 「not enabled」的工具。
		if detached {
			r.pushScopeRegistries()
		}
		return
	}

	// 4. 并行连接。单个 server 的失败只影响它自己。
	type mountResult struct {
		name   string
		cfg    config.MCPServerConfig
		client *mcp.Client
		tools  []mcp.DiscoveredTool
		err    error
	}
	results := make(chan mountResult, len(toMount))
	sem := make(chan struct{}, mcpMountConcurrency)
	var wg sync.WaitGroup

	for name, cfg := range toMount {
		name, cfg := name, cfg
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			client, discovered, err := mountMCPServer(ctx, cfg)
			results <- mountResult{name: name, cfg: cfg, client: client, tools: discovered, err: err}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	for res := range results {
		if res.err != nil {
			// 401/403 单独归为 needs_auth：UI 据此提示「需要授权 / 填写 Token」，
			// 而不是笼统的「连接失败」让人以为命令写错。
			state := MCPStateFailed
			if _, isAuth := mcp.IsAuthError(res.err); isAuth {
				state = MCPStateNeedsAuth
			}
			mcpLog.Error("mcp.server.failed", "MCP server failed to connect", res.err, logging.Fields{
				Status: string(state),
				Context: map[string]any{
					"server":    res.name,
					"transport": mcpTransport(res.cfg),
				},
			})
			r.setMCPStatus(MCPServerStatus{Name: res.name, State: state, Error: res.err.Error()})
			r.notifyMCPStatus()
			continue
		}

		r.mcpMu.Lock()
		closed := r.mcpClosed
		r.mcpMu.Unlock()
		if closed {
			_ = res.client.Close()
			continue
		}

		names, adapters := r.buildMCPTools(res.name, res.tools)
		r.mcpMu.Lock()
		if r.mcpClosed {
			r.mcpMu.Unlock()
			_ = res.client.Close()
			continue
		}
		r.mcpClients[res.name] = res.client
		r.mcpToolNames[res.name] = append([]string(nil), names...)
		if r.mcpToolsByServer == nil {
			r.mcpToolsByServer = make(map[string][]tools.Tool)
		}
		r.mcpToolsByServer[res.name] = adapters
		r.mcpFingerprints[res.name] = mcpServerFingerprint(res.cfg)
		if r.mcpScopes == nil {
			r.mcpScopes = make(map[string]string)
		}
		r.mcpScopes[res.name] = mcpProjectScope(res.cfg)
		if r.mcpLastUsed == nil {
			r.mcpLastUsed = make(map[string]time.Time)
		}
		r.mcpLastUsed[res.name] = time.Now()
		r.mcpStatuses[res.name] = MCPServerStatus{
			Name:      res.name,
			State:     MCPStateConnected,
			ToolCount: len(names),
			Tools:     append([]string(nil), names...),
		}
		r.mcpMu.Unlock()
		mcpLog.Info("mcp.server.connected", "MCP server connected", logging.Fields{
			Status: "completed",
			Context: map[string]any{
				"server":    res.name,
				"transport": mcpTransport(res.cfg),
				"toolCount": len(names),
			},
		})
		r.notifyMCPStatus()
	}
	r.pushScopeRegistries()
}

// detachMCPServer 摘下该 server 的工具并关闭连接。
//
// 工具不在全局 Registry 里：下一次 pushScopeRegistries 会按新快照替换各会话
// 注册表，旧 adapter 随之不可见。
func (r *Runtime) detachMCPServer(name string) {
	r.mcpMu.Lock()
	client := r.mcpClients[name]
	delete(r.mcpClients, name)
	delete(r.mcpToolNames, name)
	delete(r.mcpToolsByServer, name)
	delete(r.mcpScopes, name)
	delete(r.mcpFingerprints, name)
	delete(r.mcpLastUsed, name)
	// 配置移除时如果还有调用在途，先退役，等最后一个调用释放后再关
	// （对齐原版：配置移除等 lease/refs 归零）。没有在途调用则立即关闭。
	if client != nil && r.mcpInFlight[name] > 0 {
		if r.mcpRetired == nil {
			r.mcpRetired = make(map[string][]*mcp.Client)
		}
		r.mcpRetired[name] = append(r.mcpRetired[name], client)
		client = nil
	}
	r.mcpMu.Unlock()
	if client != nil {
		_ = client.Close()
	}
}

// registerMCPTools 把服务端工具以 mcp__<server>__<tool> 的名字注册进 Registry。
// mcpToolBinding 是一个 MCP 工具在会话注册表里的绑定。
//
// 它不持有 client：空闲回收会关闭连接，下一次执行时按 server 名重新取/建，
// 因此工具面不会因为连接被回收而消失。
type mcpToolBinding struct {
	runtime *Runtime
	server  string
	exposed string
	dt      mcp.DiscoveredTool
	meta    tools.ToolMetadata
}

func (t *mcpToolBinding) Metadata() tools.ToolMetadata { return t.meta }

func (t *mcpToolBinding) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	client, release, err := t.runtime.acquireMCPClientLease(ctx, t.server)
	if err != nil {
		return "", err
	}
	defer release()
	return mcp.NewToolAdapterAs(client, t.exposed, t.dt).Execute(ctx, input)
}

// buildMCPTools 构造一个 server 的工具绑定（不注册到全局 Registry）。
//
// 工具按会话项目注入：同名工具在不同项目里可以各有实例，互不覆盖。
func (r *Runtime) buildMCPTools(serverName string, discovered []mcp.DiscoveredTool) ([]string, []tools.Tool) {
	names := make([]string, 0, len(discovered))
	adapters := make([]tools.Tool, 0, len(discovered))
	seen := make(map[string]bool, len(discovered))
	for _, dt := range discovered {
		exposed := mcpExposedToolName(serverName, dt.Name)
		if seen[exposed] {
			continue
		}
		seen[exposed] = true
		names = append(names, exposed)
		adapters = append(adapters, &mcpToolBinding{
			runtime: r,
			server:  serverName,
			exposed: exposed,
			dt:      dt,
			meta:    mcp.NewToolAdapterAs(nil, exposed, dt).Metadata(),
		})
	}
	return names, adapters
}

func (r *Runtime) setMCPStatus(st MCPServerStatus) {
	r.mcpMu.Lock()
	if r.mcpStatuses == nil {
		r.mcpStatuses = make(map[string]MCPServerStatus)
	}
	r.mcpStatuses[st.Name] = st
	r.mcpMu.Unlock()
}

// mountMCPServer 建立连接并完成 initialize + tools/list。
func mountMCPServer(ctx context.Context, cfg config.MCPServerConfig) (*mcp.Client, []mcp.DiscoveredTool, error) {
	client, err := openMCPClient(cfg)
	if err != nil {
		return nil, nil, err
	}

	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = defaultMCPTimeout
	}
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err := client.Initialize(initCtx); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("initialize: %w", err)
	}
	discovered, err := client.ListTools(initCtx)
	if err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("tools/list: %w", err)
	}
	return client, discovered, nil
}

// mcpExposedToolName 生成注册名。工具名限制 64 字符，超长时追加稳定哈希，
// 既满足 OpenAI/Anthropic 的命名约束，也不会让两个长名工具有相同前缀后互相覆盖。
func mcpExposedToolName(server, tool string) string {
	full := "mcp__" + sanitizeMCPToolName(server, "server") + "__" + sanitizeMCPToolName(tool, "tool")
	if len(full) <= mcpMaxToolNameLen {
		return full
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(full))
	suffix := fmt.Sprintf("_%08x", h.Sum32())
	keep := mcpMaxToolNameLen - len(suffix)
	if keep < 1 {
		keep = 1
	}
	return full[:keep] + suffix
}

func sanitizeMCPToolName(raw, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return fallback
	}
	return out
}
