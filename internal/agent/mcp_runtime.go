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
// 这里产出的是 catalog 池（设置页状态 + 工具目录）的候选：所有启用 server
// 都连一次，不同项目的会话仍能看到自己的工具。会话执行连接由
// ensureMCPForSession 按 mcpPoolKey（默认 session 隔离）另建，不复用 catalog。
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

// mcpIsolationOf 返回 server 的连接隔离级别，对齐原版
// `config.isolation === "workspace" ? "workspace" : "session"`：默认会话隔离。
func mcpIsolationOf(cfg config.MCPServerConfig) string {
	if strings.EqualFold(strings.TrimSpace(cfg.Isolation), "workspace") {
		return "workspace"
	}
	return "session"
}

// mcpPoolKey 是「一个 server 的一条连接」的池键：
//   - session（默认）：sessionID 维度，不同会话不复用连接；
//   - workspace：项目/工作区维度，同一项目的会话共享（仅无状态 server 使用）。
//
// 与原版 connections.ts/pool.ts 的 connectionKey 同构：server + scope + configHash
// 中的 configHash 由 mcpFingerprints 在配置变更时整体重建池代替。
func mcpPoolKey(server string, cfg config.MCPServerConfig, sessionID, projectRoot string) string {
	scope := "session:" + sessionID
	if mcpIsolationOf(cfg) == "workspace" {
		scope = "workspace:" + mcpNormalizeScopePath(projectRoot)
	}
	return server + "\x00" + scope
}

// mcpCatalogPoolKey 是设置页/工具目录专用的池：只负责拉取 tools/list 与
// 展示连接状态，不参与任何会话的工具执行。会话执行永远走自己的
// mcpPoolKey，避免「看到工具却共享了别的会话的连接内状态」。
func mcpCatalogPoolKey(server string) string { return server + "\x00catalog" }

func mcpNormalizeScopePath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

// defaultMCPIdleGrace 是用户级 MCP 连接的空闲回收阈值。
//
// 连接关闭后工具绑定仍在，下一次执行会按配置重新连接；因此回收只影响
// 进程/内存占用，不影响工具面。会话分池后每个会话独占一套子进程
// （每个 stdio server 约 20MB 匿名页），阈值必须短：原版 ZCode 的
// McpConnectionPool 在租约引用归零后挂 30s 定时器（DEFAULT_IDLE_GRACE_MS
// = 30_000）就关闭连接，这里对齐同一口径。
const defaultMCPIdleGrace = 30 * time.Second

// mcpIdleSweepInterval 是空闲连接的巡检周期。
//
// 原版是「租约引用归零时挂一个 30s 的 setTimeout」；Go 侧没有租约对象，
// 用定时巡检等价：连接最迟在阈值 + 一个周期后被关闭。
// 早先只在回合入口（OnTurnStart → RefreshMCPToolsAsync）巡检，
// 用户不发新消息就永远不回收，空闲态会一直挂着 N 对 MCP 子进程。
const mcpIdleSweepInterval = 15 * time.Second

// acquireMCPClient 取该 server 的 catalog 连接；空闲回收后按配置重新建立。
// 会话工具执行走 acquireMCPClientLeaseForPool，不复用 catalog 连接。
func (r *Runtime) acquireMCPClient(ctx context.Context, server string) (*mcp.Client, error) {
	client, release, err := r.acquireMCPClientLease(ctx, server)
	if release != nil {
		release()
	}
	return client, err
}

// acquireMCPClientLease 取 catalog 连接并登记一次在途调用（测试/诊断入口）。
func (r *Runtime) acquireMCPClientLease(ctx context.Context, server string) (*mcp.Client, func(), error) {
	return r.acquireMCPClientLeaseForPool(ctx, server, mcpCatalogPoolKey(server), "")
}

// mcpServerLock 取某个 server 的连接锁（懒创建；map 只在 Close 时清空）。
func (r *Runtime) mcpServerLock(server string) *sync.Mutex {
	r.mcpServerLocksMu.Lock()
	defer r.mcpServerLocksMu.Unlock()
	if r.mcpServerLocks == nil {
		r.mcpServerLocks = make(map[string]*sync.Mutex)
	}
	lock := r.mcpServerLocks[server]
	if lock == nil {
		lock = &sync.Mutex{}
		r.mcpServerLocks[server] = lock
	}
	return lock
}

// acquireMCPClientLeaseForPool 取指定池的连接并登记一次在途调用；
// release 必须在调用结束后执行。
//
// poolKey 由 mcpPoolKey 按会话项目/isolation 计算：默认 session 隔离下
// 每个会话有自己的连接，只有 Isolation=workspace 的 server 才共享。
// 同一 server 的并发重连按 server 串行化，不同 server 互不阻塞。
func (r *Runtime) acquireMCPClientLeaseForPool(ctx context.Context, server, poolKey, sessionID string) (*mcp.Client, func(), error) {
	r.mcpMu.Lock()
	if client := r.mcpClients[poolKey]; client != nil {
		if r.mcpLastUsed == nil {
			r.mcpLastUsed = make(map[string]time.Time)
		}
		r.mcpLastUsed[poolKey] = time.Now()
		release := r.trackMCPInFlightLocked(poolKey)
		r.mcpMu.Unlock()
		return client, release, nil
	}
	closed := r.mcpClosed
	r.mcpMu.Unlock()
	if closed {
		return nil, nil, fmt.Errorf("MCP runtime is closed")
	}

	// 同一 server 的并发重连串行化；拿到锁后先复查，避免重复建连。
	serverLock := r.mcpServerLock(server)
	serverLock.Lock()

	r.mcpMu.Lock()
	if client := r.mcpClients[poolKey]; client != nil {
		r.mcpLastUsed[poolKey] = time.Now()
		release := r.trackMCPInFlightLocked(poolKey)
		r.mcpMu.Unlock()
		serverLock.Unlock()
		return client, release, nil
	}
	cfg, ok := r.mcpServersForSessionLocked(sessionID)[server]
	closed = r.mcpClosed
	r.mcpMu.Unlock()
	if closed {
		serverLock.Unlock()
		return nil, nil, fmt.Errorf("MCP runtime is closed")
	}
	if !ok || cfg.Disabled {
		serverLock.Unlock()
		return nil, nil, fmt.Errorf("MCP server %q is not enabled; ask the user to enable it in settings", server)
	}

	client, discovered, err := mountMCPServer(ctx, cfg)
	if err != nil {
		// 只有该 server 没有任何可用连接时才把状态改成失败；别的会话的连接
		// 仍然健康时，设置页不应被一次会话级失败改成红色。
		r.setMCPFailureIfDisconnected(server, cfg, err)
		serverLock.Unlock()
		return nil, nil, err
	}

	r.mcpMu.Lock()
	if r.mcpClosed {
		r.mcpMu.Unlock()
		serverLock.Unlock()
		_ = client.Close()
		return nil, nil, fmt.Errorf("MCP runtime is closed")
	}
	// 建连期间配置可能已被热更新：旧配置的连接不能再装回快照，否则下一次
	// pushScopeRegistries 会把别的会话的新工具面覆盖成旧定义。
	if current, ok := r.mcpServersForSessionLocked(sessionID)[server]; !ok || current.Disabled ||
		mcpServerFingerprint(current) != mcpServerFingerprint(cfg) {
		r.mcpMu.Unlock()
		serverLock.Unlock()
		_ = client.Close()
		return nil, nil, fmt.Errorf("MCP server %q configuration changed; retry after reload", server)
	}
	if r.mcpClients == nil {
		r.mcpClients = make(map[string]*mcp.Client)
	}
	if r.mcpPoolServer == nil {
		r.mcpPoolServer = make(map[string]string)
	}
	if r.mcpDiscovered == nil {
		r.mcpDiscovered = make(map[string][]mcp.DiscoveredTool)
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
	r.mcpClients[poolKey] = client
	r.mcpPoolServer[poolKey] = server
	r.mcpDiscovered[server] = append([]mcp.DiscoveredTool(nil), discovered...)
	r.mcpToolNames[server] = mcpToolNamesOf(server, discovered)
	r.mcpLastUsed[poolKey] = time.Now()
	r.mcpStatuses[server] = MCPServerStatus{
		Name:      server,
		State:     MCPStateConnected,
		ToolCount: len(r.mcpToolNames[server]),
		Tools:     append([]string(nil), r.mcpToolNames[server]...),
	}
	release := r.trackMCPInFlightLocked(poolKey)
	r.mcpMu.Unlock()
	serverLock.Unlock()
	r.pushScopeRegistries()
	r.notifyMCPStatus()
	return client, release, nil
}

// setMCPFailureIfDisconnected 在没有其它可用连接时记录失败状态。
func (r *Runtime) setMCPFailureIfDisconnected(server string, cfg config.MCPServerConfig, err error) {
	state := MCPStateFailed
	if _, isAuth := mcp.IsAuthError(err); isAuth {
		state = MCPStateNeedsAuth
	}
	r.mcpMu.Lock()
	hasOther := false
	for key, srv := range r.mcpPoolServer {
		if srv == server && r.mcpClients[key] != nil {
			hasOther = true
			break
		}
	}
	if !hasOther {
		if r.mcpStatuses == nil {
			r.mcpStatuses = make(map[string]MCPServerStatus)
		}
		r.mcpStatuses[server] = MCPServerStatus{Name: server, State: state, Error: err.Error()}
	}
	r.mcpMu.Unlock()
	mcpLog.Error("mcp.server.failed", "MCP server failed to connect", err, logging.Fields{
		Status: string(state),
		Context: map[string]any{
			"server":    server,
			"transport": mcpTransport(cfg),
		},
	})
	if !hasOther {
		r.notifyMCPStatus()
	}
}

// mcpToolNamesOf 从 tools/list 结果生成对外的工具名（带 server 前缀、去重）。
func mcpToolNamesOf(server string, discovered []mcp.DiscoveredTool) []string {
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
	return names
}

// SetSessionMCPServers 注入客户端按会话指定的 MCP server（ACP 的 session/new）。
//
// 与全局配置合并，同名时以会话级为准。为避免「两个会话注入同名但不同命令的
// server 互相覆盖工具目录」，与全局同名的注入项在内部加会话后缀
// （工具名会带后缀，但只在冲突时出现）。
//
// 传空 map 等价于 ClearSessionMCPServers。
func (r *Runtime) SetSessionMCPServers(sessionID string, servers map[string]config.MCPServerConfig) {
	if r == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	r.mcpMu.Lock()
	if len(servers) == 0 {
		delete(r.sessionMCP, sessionID)
	} else {
		if r.sessionMCP == nil {
			r.sessionMCP = make(map[string]map[string]config.MCPServerConfig)
		}
		r.sessionMCP[sessionID] = cloneMCPServers(servers)
	}
	projectRoot := r.mcpProjectRoot
	r.mcpMu.Unlock()

	// 立刻按新视图补连接：客户端刚要求连的 server 不该等到下一轮才可用。
	r.ensureMCPForSession(sessionID, projectRoot)
	r.RefreshMCPToolsAsync()
}

// ClearSessionMCPServers 清掉某会话的注入项（会话关闭/删除时调用）。
//
// 只删覆盖层，不主动关连接：连接池按 sessionID 隔离，空闲巡检会回收。
func (r *Runtime) ClearSessionMCPServers(sessionID string) {
	if r == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	r.mcpMu.Lock()
	_, had := r.sessionMCP[sessionID]
	delete(r.sessionMCP, sessionID)
	r.mcpMu.Unlock()
	if had {
		r.RefreshMCPToolsAsync()
	}
}

// mcpServersForSessionLocked 返回「全局 + 会话注入」的合并视图。
//
// 调用方必须持有 mcpMu。没有注入时直接返回全局快照（零分配）。
// 同名冲突时：全局项从视图里移除，注入项以「name@sessionID」为键加入——
// 这样本会话只看到客户端指定的那个 server，别的会话仍看到全局定义。
func (r *Runtime) mcpServersForSessionLocked(sessionID string) map[string]config.MCPServerConfig {
	injected := r.sessionMCP[sessionID]
	if len(injected) == 0 {
		return r.mcpServers
	}
	merged := make(map[string]config.MCPServerConfig, len(r.mcpServers)+len(injected))
	for k, v := range r.mcpServers {
		merged[k] = v
	}
	for name, cfg := range injected {
		if _, conflict := r.mcpServers[name]; conflict {
			delete(merged, name)
			merged[name+"@"+sessionID] = cfg
			continue
		}
		merged[name] = cfg
	}
	return merged
}

// mcpToolsForSessionProject 返回本项目可见、绑定到该会话 isolation scope 的
// MCP 工具。默认 session 隔离下工具实例绑定本会话的连接池；只有
// Isolation=workspace 的 server 才与其他会话共用同一个池键。
func (r *Runtime) mcpToolsForSessionProject(sessionID, projectRoot string) []tools.Tool {
	type view struct {
		server     string
		poolKey    string
		discovered []mcp.DiscoveredTool
	}
	var views []view
	r.mcpMu.Lock()
	for server, cfg := range r.mcpServersForSessionLocked(sessionID) {
		if cfg.Disabled || !mcpServerAvailableInProject(cfg, projectRoot) {
			continue
		}
		discovered := r.mcpDiscovered[server]
		if len(discovered) == 0 {
			// 还没连过（catalog 也尚未就绪）：等连接完成后 pushScopeRegistries。
			continue
		}
		views = append(views, view{
			server:     server,
			poolKey:    mcpPoolKey(server, cfg, sessionID, projectRoot),
			discovered: append([]mcp.DiscoveredTool(nil), discovered...),
		})
	}
	r.mcpMu.Unlock()

	var out []tools.Tool
	for _, v := range views {
		out = append(out, r.buildMCPTools(v.server, v.poolKey, sessionID, v.discovered)...)
	}
	return out
}

// ensureMCPForSession 为会话按需建立 session-isolated 连接。
//
// 工具目录来自 catalog/任一已连接池，因此工具面在连接建立前就已可见；
// 这里只保证「本会话自己的执行连接」在后台补齐。默认会话隔离下每个会话
// 一条连接，只有 Isolation=workspace 的 server 会按项目共享。
func (r *Runtime) ensureMCPForSession(sessionID, projectRoot string) {
	if r == nil || sessionID == "" {
		return
	}
	type target struct {
		server  string
		cfg     config.MCPServerConfig
		poolKey string
	}
	var targets []target
	r.mcpMu.Lock()
	if r.mcpClosed {
		r.mcpMu.Unlock()
		return
	}
	for server, cfg := range r.mcpServersForSessionLocked(sessionID) {
		if cfg.Disabled || !mcpServerAvailableInProject(cfg, projectRoot) {
			continue
		}
		poolKey := mcpPoolKey(server, cfg, sessionID, projectRoot)
		if r.mcpClients[poolKey] != nil {
			// 会话正在提交：把这条连接标记为刚用过，别让空闲巡检在回合
			// 中途把它收掉（等价于原版「会话持有租约期间不回收」）。
			if r.mcpLastUsed == nil {
				r.mcpLastUsed = make(map[string]time.Time)
			}
			r.mcpLastUsed[poolKey] = time.Now()
			continue
		}
		if r.mcpPending[poolKey] {
			continue
		}
		if r.mcpPending == nil {
			r.mcpPending = make(map[string]bool)
		}
		r.mcpPending[poolKey] = true
		targets = append(targets, target{server: server, cfg: cfg, poolKey: poolKey})
	}
	r.mcpMu.Unlock()

	for _, t := range targets {
		t := t
		go r.mountSessionPool(t.server, t.cfg, t.poolKey, sessionID)
	}
}

// mountSessionPool 为一个会话建立一条连接。失败只影响该会话的池；
// 状态页只在没有任何健康连接时才转红。
func (r *Runtime) mountSessionPool(server string, cfg config.MCPServerConfig, poolKey, sessionID string) {
	defer func() {
		r.mcpMu.Lock()
		delete(r.mcpPending, poolKey)
		r.mcpMu.Unlock()
	}()

	serverLock := r.mcpServerLock(server)
	serverLock.Lock()

	r.mcpMu.Lock()
	if r.mcpClosed || r.mcpClients[poolKey] != nil {
		r.mcpMu.Unlock()
		serverLock.Unlock()
		return
	}
	current, ok := r.mcpServersForSessionLocked(sessionID)[server]
	r.mcpMu.Unlock()
	if !ok || current.Disabled || mcpServerFingerprint(current) != mcpServerFingerprint(cfg) {
		serverLock.Unlock()
		return
	}

	client, discovered, err := mountMCPServer(context.Background(), cfg)
	if err != nil {
		r.setMCPFailureIfDisconnected(server, cfg, err)
		serverLock.Unlock()
		return
	}

	r.mcpMu.Lock()
	if r.mcpClosed || r.mcpClients[poolKey] != nil {
		r.mcpMu.Unlock()
		serverLock.Unlock()
		_ = client.Close()
		return
	}
	// 建连期间配置又变了：不要装回旧配置。
	if latest, ok := r.mcpServersForSessionLocked(sessionID)[server]; !ok || latest.Disabled ||
		mcpServerFingerprint(latest) != mcpServerFingerprint(cfg) {
		r.mcpMu.Unlock()
		serverLock.Unlock()
		_ = client.Close()
		return
	}
	if r.mcpClients == nil {
		r.mcpClients = make(map[string]*mcp.Client)
	}
	if r.mcpPoolServer == nil {
		r.mcpPoolServer = make(map[string]string)
	}
	if r.mcpDiscovered == nil {
		r.mcpDiscovered = make(map[string][]mcp.DiscoveredTool)
	}
	if r.mcpLastUsed == nil {
		r.mcpLastUsed = make(map[string]time.Time)
	}
	r.mcpClients[poolKey] = client
	r.mcpPoolServer[poolKey] = server
	r.mcpDiscovered[server] = append([]mcp.DiscoveredTool(nil), discovered...)
	r.mcpToolNames[server] = mcpToolNamesOf(server, discovered)
	r.mcpLastUsed[poolKey] = time.Now()
	if _, ok := r.mcpStatuses[server]; !ok || r.mcpStatuses[server].State != MCPStateConnected {
		r.mcpStatuses[server] = MCPServerStatus{
			Name:      server,
			State:     MCPStateConnected,
			ToolCount: len(r.mcpToolNames[server]),
			Tools:     append([]string(nil), r.mcpToolNames[server]...),
		}
	}
	r.mcpMu.Unlock()
	serverLock.Unlock()
	r.pushScopeRegistries()
	r.notifyMCPStatus()
}

// trackMCPInFlightLocked 登记一次在途调用，返回幂等的释放函数。调用方需持有 mcpMu。
//
// poolKey 是「server + isolation scope」的连接池键：同一会话/工作区的连接
// 共享计数，最后一个调用释放后才关闭被替换/移除的连接（对齐原版 refs 语义）。
func (r *Runtime) trackMCPInFlightLocked(poolKey string) func() {
	if r.mcpInFlight == nil {
		r.mcpInFlight = make(map[string]int)
	}
	r.mcpInFlight[poolKey]++
	var once atomic.Bool
	return func() {
		if once.Swap(true) {
			return
		}
		r.mcpMu.Lock()
		if r.mcpInFlight[poolKey] > 0 {
			r.mcpInFlight[poolKey]--
			if r.mcpInFlight[poolKey] == 0 {
				delete(r.mcpInFlight, poolKey)
			}
		}
		if r.mcpLastUsed == nil {
			r.mcpLastUsed = make(map[string]time.Time)
		}
		r.mcpLastUsed[poolKey] = time.Now()
		var retired []*mcp.Client
		if r.mcpInFlight[poolKey] == 0 {
			if list := r.mcpRetired[poolKey]; len(list) > 0 {
				retired = list
				delete(r.mcpRetired, poolKey)
			}
		}
		r.mcpMu.Unlock()
		for _, client := range retired {
			_ = client.Close()
		}
	}
}

// evictIdleMCPClients 关闭空闲超过 idle 的连接。工具绑定保留，执行时重连。
//
// catalog 连接不参与回收：它是设置页/工具目录的常驻视角，等价于原版进程级
// 的 `protocol-settings` 租约（整条进程生命周期都在）。会话/工作区池才会
// 随空闲关闭——这也让空闲态稳定收敛到「每个 server 一条 catalog 连接」。
func (r *Runtime) evictIdleMCPClients(idle time.Duration) {
	if r == nil || idle <= 0 {
		return
	}
	now := time.Now()
	var closed []*mcp.Client
	r.mcpMu.Lock()
	if r.mcpClosed {
		r.mcpMu.Unlock()
		return
	}
	for poolKey, client := range r.mcpClients {
		if r.mcpInFlight[poolKey] > 0 || isMCPCatalogPoolKey(poolKey) {
			continue
		}
		last, ok := r.mcpLastUsed[poolKey]
		if !ok || now.Sub(last) >= idle {
			delete(r.mcpClients, poolKey)
			closed = append(closed, client)
		}
	}
	r.mcpMu.Unlock()
	for _, client := range closed {
		_ = client.Close()
	}
	if len(closed) > 0 {
		// 与排障直接相关：没这条日志就分不清「子进程是被回收了」还是「崩了」。
		mcpLog.Debug("mcp.pool.idle_evicted", "MCP idle connections evicted", logging.Fields{
			Context: map[string]any{"count": len(closed), "idleSeconds": idle.Seconds()},
		})
	}
}

// isMCPCatalogPoolKey 判断池键是否属于 catalog（设置页）连接。
func isMCPCatalogPoolKey(poolKey string) bool {
	return strings.HasSuffix(poolKey, "\x00catalog")
}

// startMCPIdleSweeper 启动空闲连接巡检协程（幂等）。
//
// 单独的可停止协程而不是挂在回合入口：没有新回合时也必须能回收，
// 否则 idle 状态下会话池子进程会一直挂着。ctx 结束时一并退出，
// Close 也会显式停掉，避免测试进程留下永久 ticker。
func (r *Runtime) startMCPIdleSweeper(ctx context.Context) {
	if r == nil {
		return
	}
	r.mcpSweepOnce.Do(func() {
		stop := make(chan struct{})
		r.mcpMu.Lock()
		if r.mcpClosed {
			r.mcpMu.Unlock()
			return
		}
		r.mcpSweepStop = stop
		r.mcpMu.Unlock()

		var ctxDone <-chan struct{}
		if ctx != nil {
			ctxDone = ctx.Done()
		}

		go func() {
			ticker := time.NewTicker(mcpIdleSweepInterval)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ctxDone:
					return
				case <-ticker.C:
					r.evictIdleMCPClients(defaultMCPIdleGrace)
				}
			}
		}()
	})
}

// stopMCPIdleSweeper 结束巡检协程；Close 时调用，重复调用安全。
func (r *Runtime) stopMCPIdleSweeper() {
	if r == nil {
		return
	}
	r.mcpMu.Lock()
	stop := r.mcpSweepStop
	r.mcpSweepStop = nil
	r.mcpMu.Unlock()
	if stop != nil {
		close(stop)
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

// refreshMCPTools 并发探测各连接池的工具清单；单个失败不影响其它池。
func (r *Runtime) refreshMCPTools(ctx context.Context, clients map[string]*mcp.Client) {
	r.mcpMu.Lock()
	poolServer := make(map[string]string, len(clients))
	for poolKey := range clients {
		poolServer[poolKey] = r.mcpPoolServer[poolKey]
	}
	r.mcpMu.Unlock()

	type refreshResult struct {
		poolKey string
		server  string
		client  *mcp.Client
		tools   []mcp.DiscoveredTool
		err     error
	}
	results := make(chan refreshResult, len(clients))
	sem := make(chan struct{}, mcpMountConcurrency)
	var wg sync.WaitGroup
	for poolKey, client := range clients {
		poolKey, client := poolKey, client
		server := poolServer[poolKey]
		if server == "" {
			server = mcpServerOfPoolKey(poolKey)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			discovered, err := client.ListTools(ctx)
			results <- refreshResult{poolKey: poolKey, server: server, client: client, tools: discovered, err: err}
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
					"server": res.server,
					"error":  res.err.Error(),
				},
			})
			continue
		}
		r.applyRefreshedMCPTools(res.server, res.poolKey, res.client, res.tools)
	}
	// 所有连接刷新完统一推一次：每个 server 各推一轮会让
	// 会话注册表被重建 servers × sessions 次。
	r.pushScopeRegistries()
}

// mcpServerOfPoolKey 从池键还原 server 名（key = server + "\x00" + scope）。
func mcpServerOfPoolKey(poolKey string) string {
	if i := strings.Index(poolKey, "\x00"); i >= 0 {
		return poolKey[:i]
	}
	return poolKey
}

// applyRefreshedMCPTools 把一次 tools/list 的结果写回工具目录与状态快照。
//
// 工具实例由各会话注册表按目录即时构造，刷新只更新 server 级目录；
// 下一次请求会重新投影，描述/参数 schema 随之更新。
func (r *Runtime) applyRefreshedMCPTools(server, poolKey string, client *mcp.Client, discovered []mcp.DiscoveredTool) {
	names := mcpToolNamesOf(server, discovered)

	r.mcpMu.Lock()
	// 连接可能在探测期间被重连替换；不要用旧 client 的结果覆盖新快照。
	if r.mcpClosed || r.mcpClients[poolKey] != client {
		r.mcpMu.Unlock()
		return
	}
	old := append([]string(nil), r.mcpToolNames[server]...)
	nameSetChanged := !sameStringSet(old, names)
	if r.mcpDiscovered == nil {
		r.mcpDiscovered = make(map[string][]mcp.DiscoveredTool)
	}
	r.mcpDiscovered[server] = append([]mcp.DiscoveredTool(nil), discovered...)
	r.mcpToolNames[server] = append([]string(nil), names...)
	if nameSetChanged {
		r.mcpStatuses[server] = MCPServerStatus{
			Name:      server,
			State:     MCPStateConnected,
			ToolCount: len(names),
			Tools:     append([]string(nil), names...),
		}
	}
	r.mcpMu.Unlock()

	if !nameSetChanged {
		return
	}
	oldSet := make(map[string]bool, len(old))
	for _, name := range old {
		oldSet[name] = true
	}
	nextSet := make(map[string]bool, len(names))
	for _, name := range names {
		nextSet[name] = true
	}
	added := 0
	for _, name := range names {
		if !oldSet[name] {
			added++
		}
	}
	removed := 0
	for _, name := range old {
		if !nextSet[name] {
			removed++
		}
	}
	r.notifyMCPStatus()
	mcpLog.Info("mcp.tools.refreshed", "MCP tool list refreshed", logging.Fields{
		Status: "completed",
		Context: map[string]any{
			"server":  server,
			"added":   added,
			"removed": removed,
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
	for poolKey := range r.mcpClients {
		server := r.mcpPoolServer[poolKey]
		if server == "" {
			server = mcpServerOfPoolKey(poolKey)
		}
		connected[server] = true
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
	//    配置变更会同时清掉 catalog 池与该 server 的所有会话/工作区池；
	//    会话的工具绑定仍在，下一次执行按新配置重连。
	detached := false
	for name := range fingerprints {
		if _, keep := filtered[name]; !keep {
			r.detachMCPServerPools(name)
			detached = true
		}
	}
	for name := range toMount {
		r.detachMCPServerPools(name)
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
			r.setMCPFailureIfDisconnected(res.name, res.cfg, res.err)
			continue
		}

		r.mcpMu.Lock()
		closed := r.mcpClosed
		r.mcpMu.Unlock()
		if closed {
			_ = res.client.Close()
			continue
		}

		catalogKey := mcpCatalogPoolKey(res.name)
		names := mcpToolNamesOf(res.name, res.tools)
		serverLock := r.mcpServerLock(res.name)
		serverLock.Lock()
		r.mcpMu.Lock()
		if r.mcpClosed {
			r.mcpMu.Unlock()
			serverLock.Unlock()
			_ = res.client.Close()
			continue
		}
		// 建连期间配置又变了：不要把旧配置装回快照。
		if current, ok := r.mcpServers[res.name]; !ok || current.Disabled ||
			mcpServerFingerprint(current) != mcpServerFingerprint(res.cfg) {
			r.mcpMu.Unlock()
			serverLock.Unlock()
			_ = res.client.Close()
			continue
		}
		if existing := r.mcpClients[catalogKey]; existing != nil {
			// 并发路径已经建立了 catalog 连接：保留先到的那条。
			r.mcpMu.Unlock()
			serverLock.Unlock()
			_ = res.client.Close()
			continue
		}
		r.mcpClients[catalogKey] = res.client
		r.mcpPoolServer[catalogKey] = res.name
		r.mcpDiscovered[res.name] = append([]mcp.DiscoveredTool(nil), res.tools...)
		r.mcpToolNames[res.name] = append([]string(nil), names...)
		r.mcpFingerprints[res.name] = mcpServerFingerprint(res.cfg)
		if r.mcpScopes == nil {
			r.mcpScopes = make(map[string]string)
		}
		r.mcpScopes[res.name] = mcpProjectScope(res.cfg)
		if r.mcpLastUsed == nil {
			r.mcpLastUsed = make(map[string]time.Time)
		}
		r.mcpLastUsed[catalogKey] = time.Now()
		r.mcpStatuses[res.name] = MCPServerStatus{
			Name:      res.name,
			State:     MCPStateConnected,
			ToolCount: len(names),
			Tools:     append([]string(nil), names...),
		}
		r.mcpMu.Unlock()
		serverLock.Unlock()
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

// detachMCPServerPools 摘下该 server 的所有连接池（catalog + 会话/工作区）
// 并关闭连接。配置变更/删除时调用。
//
// 工具绑定仍在各会话注册表里：下一次执行会按新配置重新建连；下一次
// pushScopeRegistries 会按新目录替换注册表，旧绑定随之不可见。
func (r *Runtime) detachMCPServerPools(name string) {
	// 与该 server 的建连串行化：配置变更不能和一次正在进行的 mount 交叉，
	// 否则旧配置的连接可能在 detach 之后才装回快照。
	serverLock := r.mcpServerLock(name)
	serverLock.Lock()
	defer serverLock.Unlock()

	var closeNow []*mcp.Client
	r.mcpMu.Lock()
	for poolKey, client := range r.mcpClients {
		server := r.mcpPoolServer[poolKey]
		if server == "" {
			server = mcpServerOfPoolKey(poolKey)
		}
		if server != name {
			continue
		}
		delete(r.mcpClients, poolKey)
		delete(r.mcpPoolServer, poolKey)
		delete(r.mcpLastUsed, poolKey)
		// 配置移除时如果还有调用在途，先退役，等最后一个调用释放后再关
		// （对齐原版：配置移除等 lease/refs 归零）。没有在途调用则立即关闭。
		if client != nil && r.mcpInFlight[poolKey] > 0 {
			if r.mcpRetired == nil {
				r.mcpRetired = make(map[string][]*mcp.Client)
			}
			r.mcpRetired[poolKey] = append(r.mcpRetired[poolKey], client)
			continue
		}
		if r.mcpInFlight[poolKey] == 0 {
			delete(r.mcpInFlight, poolKey)
		}
		closeNow = append(closeNow, client)
	}
	for poolKey := range r.mcpPending {
		if mcpServerOfPoolKey(poolKey) == name {
			delete(r.mcpPending, poolKey)
		}
	}
	delete(r.mcpDiscovered, name)
	delete(r.mcpToolNames, name)
	delete(r.mcpScopes, name)
	delete(r.mcpFingerprints, name)
	r.mcpMu.Unlock()
	for _, client := range closeNow {
		_ = client.Close()
	}
}

// mcpToolBinding 是一个 MCP 工具在会话注册表里的绑定。
//
// 它不持有 client：poolKey 跟随创建它的会话/工作区，空闲回收或配置变更
// 关闭连接后，下一次执行按同一池键重新取/建，因此工具面不会因为回收而消失。
type mcpToolBinding struct {
	runtime *Runtime
	server  string
	poolKey string
	// sessionID 用于执行时按会话的合并视图校验配置（会话级注入的 server
	// 不在全局 mcpServers 里，只按全局查会报「未启用」）。
	sessionID string
	exposed   string
	dt        mcp.DiscoveredTool
	meta      tools.ToolMetadata
}

func (t *mcpToolBinding) Metadata() tools.ToolMetadata { return t.meta }

func (t *mcpToolBinding) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	client, release, err := t.runtime.acquireMCPClientLeaseForPool(ctx, t.server, t.poolKey, t.sessionID)
	if err != nil {
		return "", err
	}
	defer release()
	return mcp.NewToolAdapterAs(client, t.exposed, t.dt).Execute(ctx, input)
}

// buildMCPTools 构造一个连接池可见的工具绑定（不注册到全局 Registry）。
//
// 工具按会话项目与 isolation scope 注入：默认 session 隔离下，不同会话
// 拿到的是不同连接上的工具实例；workspace 隔离的 server 才共享连接。
func (r *Runtime) buildMCPTools(serverName, poolKey, sessionID string, discovered []mcp.DiscoveredTool) []tools.Tool {
	adapters := make([]tools.Tool, 0, len(discovered))
	seen := make(map[string]bool, len(discovered))
	for _, dt := range discovered {
		exposed := mcpExposedToolName(serverName, dt.Name)
		if seen[exposed] {
			continue
		}
		seen[exposed] = true
		adapters = append(adapters, &mcpToolBinding{
			runtime:   r,
			server:    serverName,
			poolKey:   poolKey,
			sessionID: sessionID,
			exposed:   exposed,
			dt:        dt,
			meta:      mcp.NewToolAdapterAs(nil, exposed, dt).Metadata(),
		})
	}
	return adapters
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

// releaseSessionMCP 关闭某个会话独占的连接池（session isolation）。
// workspace isolation 的池可能仍被同项目其他会话使用，不能动。
func (r *Runtime) releaseSessionMCP(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	suffix := "\x00session:" + sessionID
	var closeNow []*mcp.Client
	r.mcpMu.Lock()
	for poolKey, client := range r.mcpClients {
		if !strings.HasSuffix(poolKey, suffix) {
			continue
		}
		delete(r.mcpClients, poolKey)
		delete(r.mcpPoolServer, poolKey)
		delete(r.mcpLastUsed, poolKey)
		if client != nil && r.mcpInFlight[poolKey] > 0 {
			if r.mcpRetired == nil {
				r.mcpRetired = make(map[string][]*mcp.Client)
			}
			r.mcpRetired[poolKey] = append(r.mcpRetired[poolKey], client)
			continue
		}
		if r.mcpInFlight[poolKey] == 0 {
			delete(r.mcpInFlight, poolKey)
		}
		closeNow = append(closeNow, client)
	}
	for poolKey := range r.mcpPending {
		if strings.HasSuffix(poolKey, suffix) {
			delete(r.mcpPending, poolKey)
		}
	}
	r.mcpMu.Unlock()
	for _, client := range closeNow {
		_ = client.Close()
	}
}
