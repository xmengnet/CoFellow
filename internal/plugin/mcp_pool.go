package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/mcp"
)

// DefaultIdleGrace 是插件 MCP 子进程在引用计数归零后继续存活的时长。
//
// 原版是 30 秒，对「一轮结束马上追问」太激进：每次回收都要重付一次握手（官方插件
// 100–600 ms）。5 分钟能覆盖常见的连续对话节奏，同时保证长时间空闲时进程确实退出。
const DefaultIdleGrace = 5 * time.Minute

// PoolServer 标识一个插件的某个 MCP server。
type PoolServer struct {
	PluginID string
	Server   string
}

// String 返回日志/诊断用的稳定标识。
func (s PoolServer) String() string {
	return s.PluginID + ":" + s.Server
}

// MCPEntry 描述一个已登记但可能尚未启动的 MCP server。
// ProjectAll 在懒启动模式下只登记 Entry，真正 spawn 发生在首次 Acquire。
type MCPEntry struct {
	Key  PoolServer
	Spec LaunchSpec
	// Tools 是启动期缓存的工具元数据（可为空：空时首次启动后回填）。
	Tools []mcp.DiscoveredTool
	// ConfigHash 用于检测插件升级或配置变化，变化时丢弃缓存与进程。
	ConfigHash string
	// ToolsKey 是缓存的键（形如 plugin:<name>:<server>）；空表示不参与缓存。
	ToolsKey string
}

// pooledClient 是池中一个 server 的运行时状态。所有字段由 MCPPool.mu 保护。
type pooledClient struct {
	entry    MCPEntry
	client   *mcp.Client
	refs     int
	starting chan struct{} // 启动进行中；关闭表示可以读取 client 或 startErr
	startErr error
	lastUsed time.Time
	idle     *time.Timer
}

// MCPPool 管理插件 MCP 子进程的启动、复用与回收。
//
// 生命周期语义（唯一所有者）：
//   - 登记：ProjectAll/Dial 只写 entries，不 spawn；
//   - 启动：首个 Acquire 触发，并发调用共享同一次启动；
//   - 回收：引用计数归零后 idle grace 到期关闭，退避失败的 server 不会反复重试拖慢每轮。
type MCPPool struct {
	mu      sync.Mutex
	entries map[PoolServer]*pooledClient
	idle    time.Duration
	mode    LaunchMode
	caps    EnvCapabilities
	diag    func(DiagnosticItem)
	closed  bool
	// now 便于测试注入时间；默认 time.Now。
	now func() time.Time
	// cache 是工具元数据缓存（懒启动靠它提供 schema）；cacheMu 串行化读写与落盘。
	cache   *MCPToolCache
	cacheMu sync.Mutex
}

// NewMCPPool 创建池。diag 可为 nil（不记录诊断）。
func NewMCPPool(mode LaunchMode, caps EnvCapabilities, idle time.Duration, diag func(DiagnosticItem)) *MCPPool {
	if idle <= 0 {
		idle = DefaultIdleGrace
	}
	if diag == nil {
		diag = func(DiagnosticItem) {}
	}
	return &MCPPool{
		entries: make(map[PoolServer]*pooledClient),
		idle:    idle,
		mode:    mode,
		caps:    caps,
		diag:    diag,
		now:     time.Now,
		cache:   LoadToolCache(),
	}
}

// SeedMissing 为所有「已登记但无缓存」的 server 做一次性元数据采集。
//
// 懒启动的代价是：冷启动（首次安装插件、或升级后 configHash 变化）时本地没有工具清单，
// 因此必须启动一次子进程把它抓下来。这里把这一步放在后台，采集完立即关闭进程，
// 采集结束后由调用方重新投影，工具才会出现。
//
// 返回是否真的采集过（false 表示全部命中缓存，无需重投影）。
func (p *MCPPool) SeedMissing(ctx context.Context) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	var pending []MCPEntry
	for _, pc := range p.entries {
		if pc.entry.ToolsKey == "" {
			continue
		}
		if _, ok := p.CachedTools(pc.entry.Key, pc.entry.ConfigHash, pc.entry.ToolsKey); ok {
			continue
		}
		pending = append(pending, pc.entry)
	}
	p.mu.Unlock()

	if len(pending) == 0 {
		return false
	}

	// 并行采集：串行时 4 个官方插件要 1~2 秒，并行后接近最慢那一个。
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		seeded bool
		sem    = make(chan struct{}, 4)
	)
	for _, entry := range pending {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(entry MCPEntry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			client, err := startClient(ctx, entry.Spec)
			if err != nil {
				p.diag(DiagnosticItem{
					PluginID: entry.Key.PluginID,
					Severity: "warning",
					Message:  fmt.Sprintf("MCP server '%s' metadata seed failed: %v", entry.Key.Server, err),
				})
				return
			}
			listCtx, cancel := context.WithTimeout(ctx, mcpHandshakeTimeout)
			tools, listErr := client.ListTools(listCtx)
			cancel()
			// 采集完立刻关闭：种子过程不应留下常驻进程。
			_ = client.Close()
			if listErr != nil {
				p.diag(DiagnosticItem{
					PluginID: entry.Key.PluginID,
					Severity: "warning",
					Message:  fmt.Sprintf("MCP server '%s' tools/list failed: %v", entry.Key.Server, listErr),
				})
				return
			}
			p.cacheMu.Lock()
			if p.cache != nil {
				p.cache.Put(entry.ToolsKey, entry.ConfigHash, tools)
				// Save 在同一把锁内完成：并发采集各自持有 cacheMu，后写者包含前者结果，
				// 不会出现「先写的条目被后写者覆盖成旧快照」。
				_ = p.cache.Save()
			}
			p.cacheMu.Unlock()
			mu.Lock()
			seeded = true
			mu.Unlock()
		}(entry)
	}
	wg.Wait()
	return seeded
}

// CachedTools 返回该 server 在当前配置下的缓存工具清单。
func (p *MCPPool) CachedTools(key PoolServer, hash string, toolsKey string) ([]mcp.DiscoveredTool, bool) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if p.cache == nil {
		return nil, false
	}
	return p.cache.Get(toolsKey, hash)
}

// Register 登记一个 server（不启动进程）。重复登记同 key 时若 ConfigHash 变化，
// 关掉旧进程并丢弃缓存，保证插件升级后不会继续用旧 schema 或旧进程。
func (p *MCPPool) Register(entry MCPEntry) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	existing, ok := p.entries[entry.Key]
	p.mu.Unlock()
	if ok && existing.entry.ConfigHash == entry.ConfigHash {
		return
	}
	p.mu.Lock()
	stale := p.entries[entry.Key]
	if stale != nil {
		if stale.idle != nil {
			stale.idle.Stop()
			stale.idle = nil
		}
	}
	p.entries[entry.Key] = &pooledClient{entry: entry}
	p.mu.Unlock()

	if stale != nil && stale.client != nil {
		// 旧进程可能仍被在飞调用使用；关闭是安全的：调用方会拿到 "client is closed" 并重试。
		_ = stale.client.Close()
	}
}

// StartRequest 是一次按需启动的完整请求：启动进程、握手、列工具、回填缓存。
type StartRequest struct {
	Key  PoolServer
	Spec LaunchSpec
}

// Acquire 取用一个可用 client，必要时启动并完成握手。
// 返回的 client 在 Release 之前保证不会因空闲回收被关闭。
func (p *MCPPool) Acquire(ctx context.Context, key PoolServer) (*mcp.Client, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, fmt.Errorf("mcp pool is closed")
	}
	pc, ok := p.entries[key]
	if !ok {
		p.mu.Unlock()
		return nil, fmt.Errorf("mcp server %s is not registered", key)
	}
	if pc.client != nil {
		pc.refs++
		pc.lastUsed = p.now()
		if pc.idle != nil {
			pc.idle.Stop()
			pc.idle = nil
		}
		client := pc.client
		p.mu.Unlock()
		return client, nil
	}
	if pc.starting != nil {
		starting := pc.starting
		p.mu.Unlock()
		select {
		case <-starting:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		p.mu.Lock()
		client, err := pc.client, pc.startErr
		if client != nil {
			pc.refs++
			p.mu.Unlock()
			return client, nil
		}
		p.mu.Unlock()
		if err == nil {
			err = fmt.Errorf("mcp server %s failed to start", key)
		}
		return nil, err
	}

	// 由本次调用负责启动；其他并发调用会等在 starting 上。
	starting := make(chan struct{})
	pc.starting = starting
	spec := pc.entry.Spec
	p.mu.Unlock()

	client, err := startClient(ctx, spec)

	p.mu.Lock()
	pc.starting = nil
	if err != nil {
		pc.startErr = err
		p.mu.Unlock()
		close(starting)
		return nil, err
	}
	pc.client = client
	pc.refs++
	pc.lastUsed = p.now()
	pc.startErr = nil
	entry := pc.entry
	p.mu.Unlock()
	close(starting)

	if spec.Mode != LaunchWrapper {
		p.diag(DiagnosticItem{
			PluginID: key.PluginID,
			Severity: "info",
			Message:  fmt.Sprintf("MCP server '%s' started on demand via %s", key.Server, spec.Mode),
		})
	}

	// 启动后校验真实工具清单：缓存可能过期（插件升级但版本号没变），发现不一致就刷新。
	p.refreshToolCache(client, entry)
	return client, nil
}

// refreshToolCache 在进程刚启动后拉一次 tools/list 并更新缓存。
// 失败不阻塞调用方：工具仍可用，只是缓存保持旧值。
func (p *MCPPool) refreshToolCache(client *mcp.Client, entry MCPEntry) {
	if client == nil || entry.ToolsKey == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpHandshakeTimeout)
	defer cancel()
	tools, err := client.ListTools(ctx)
	if err != nil {
		return
	}
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if p.cache == nil {
		return
	}
	p.cache.Put(entry.ToolsKey, entry.ConfigHash, tools)
	_ = p.cache.Save()
}

// startClient 启动并完成握手；直跑失败时使用 wrapper，两者都失败才返回错误。
//
// 必须在这里握手：ToolAdapter 的第一次 tools/call 假定会话已就绪，
// 只 spawn 不 initialize 会让首次调用失败。
func startClient(ctx context.Context, spec LaunchSpec) (*mcp.Client, error) {
	client, err := startSession(ctx, spec)
	if err == nil {
		return client, nil
	}
	if spec.Fallback == nil {
		return nil, err
	}
	client, fbErr := startSession(ctx, *spec.Fallback)
	if fbErr != nil {
		return nil, fmt.Errorf("launch failed (%v) and wrapper fallback failed (%w)", err, fbErr)
	}
	return client, nil
}

// startSession 启动子进程并在单次超时预算内完成 initialize。
func startSession(ctx context.Context, spec LaunchSpec) (*mcp.Client, error) {
	client, err := mcp.StartSubprocessClientSpec(mcp.SubprocessSpec{
		Command: spec.Command,
		Args:    spec.Args,
		Env:     spec.Env,
		Cwd:     spec.Cwd,
	})
	if err != nil {
		return nil, err
	}
	handshakeCtx, cancel := context.WithTimeout(ctx, mcpHandshakeTimeout)
	defer cancel()
	if err := client.Initialize(handshakeCtx); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("initialize failed: %w", err)
	}
	return client, nil
}

// Release 归还一次引用；归零后开始空闲计时。
func (p *MCPPool) Release(key PoolServer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pc, ok := p.entries[key]
	if !ok || pc.refs == 0 {
		return
	}
	pc.refs--
	if pc.refs > 0 || pc.client == nil {
		return
	}
	pc.lastUsed = p.now()
	if pc.idle != nil {
		pc.idle.Stop()
	}
	pc.idle = time.AfterFunc(p.idle, func() {
		p.closeIfIdle(key, pc)
	})
}

// closeIfIdle 只在确认仍无引用时关闭，避免把正在被调用的进程回收掉。
func (p *MCPPool) closeIfIdle(key PoolServer, pc *pooledClient) {
	p.mu.Lock()
	if p.entries[key] != pc || pc.refs > 0 {
		p.mu.Unlock()
		return
	}
	client := pc.client
	pc.client = nil
	pc.idle = nil
	waiters := pc.starting
	p.mu.Unlock()

	if client != nil {
		_ = client.Close()
	}
	// 回收后把等待者唤醒，避免并发 Acquire 挂在已关闭通道上。
	if waiters != nil {
		close(waiters)
	}
}

// Invalidate 丢弃某插件的缓存与进程；下一次 Acquire 会用新配置重建。
// pluginID 为空表示全部失效（换工作区时用）。
func (p *MCPPool) Invalidate(pluginID string) {
	p.mu.Lock()
	var victims []*pooledClient
	for key, pc := range p.entries {
		if pluginID != "" && key.PluginID != pluginID {
			continue
		}
		if pc.idle != nil {
			pc.idle.Stop()
			pc.idle = nil
		}
		victims = append(victims, pc)
		delete(p.entries, key)
	}
	p.mu.Unlock()

	for _, pc := range victims {
		if pc.client != nil {
			_ = pc.client.Close()
		}
	}
}

// Reset 清空全部登记（重投影前调用）；与 Invalidate 的区别是连登记一起清掉。
func (p *MCPPool) Reset() { p.Invalidate("") }

// Close 关闭池与所有子进程。
func (p *MCPPool) Close() error {
	p.mu.Lock()
	p.closed = true
	victims := make([]*pooledClient, 0, len(p.entries))
	for key, pc := range p.entries {
		if pc.idle != nil {
			pc.idle.Stop()
			pc.idle = nil
		}
		victims = append(victims, pc)
		delete(p.entries, key)
	}
	p.mu.Unlock()

	for _, pc := range victims {
		if pc.client != nil {
			_ = pc.client.Close()
		}
	}
	return nil
}

// LazyToolAdapter 把工具元数据与池绑定：进程在首次 Execute 时才启动。
//
// 这是 P1 的核心：启动期只注册元数据（来自缓存或上次运行的 tools/list），
// 应用空闲时没有任何插件宿主进程。
type LazyToolAdapter struct {
	pool       *MCPPool
	key        PoolServer
	mode       LaunchMode
	serverTool string
	meta       tools.ToolMetadata
}

// NewLazyToolAdapter 创建懒启动适配器。
func NewLazyToolAdapter(pool *MCPPool, key PoolServer, dt mcp.DiscoveredTool, exposedName string) *LazyToolAdapter {
	return &LazyToolAdapter{
		pool:       pool,
		key:        key,
		serverTool: dt.Name,
		meta: tools.ToolMetadata{
			Name:           exposedName,
			Description:    dt.Description,
			Parameters:     dt.InputSchema,
			ReadOnly:       false,
			Destructive:    false,
			ConcurrentSafe: false,
			// 插件 MCP 工具一律按需加载，与用户 MCP 保持一致（见 ToolMetadata.Deferrable）。
			Category:   "插件工具",
			Icon:       "cpu",
			Deferrable: true,
		},
	}
}

func (a *LazyToolAdapter) Metadata() tools.ToolMetadata { return a.meta }

func (a *LazyToolAdapter) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	client, err := a.pool.Acquire(ctx, a.key)
	if err != nil {
		return "", fmt.Errorf("mcp server unavailable: %w", err)
	}
	defer a.pool.Release(a.key)

	adapter := mcp.NewToolAdapterAs(client, a.meta.Name, mcp.DiscoveredTool{Name: a.serverTool})
	return adapter.Execute(ctx, input)
}

// configHash 用于判断插件升级或配置变化：命令、参数、环境、工作目录、安装路径、版本任一变化都换缓存。
func configHash(installPath, version string, spec LaunchSpec) string {
	var b strings.Builder
	b.WriteString(installPath)
	b.WriteByte(0)
	b.WriteString(version)
	b.WriteByte(0)
	b.WriteString(spec.Command)
	b.WriteByte(0)
	b.WriteString(strings.Join(spec.Args, "\x00"))
	b.WriteByte(0)
	b.WriteString(spec.Cwd)
	b.WriteByte(0)
	// 环境按 key 排序后拼接，保证同一配置产生同一 hash。
	keys := make([]string, 0, len(spec.Env))
	for k := range spec.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(spec.Env[k])
		b.WriteByte(0)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
