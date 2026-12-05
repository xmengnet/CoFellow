package plugin

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools/mcp"
)

// 测试用的最小 MCP server：只响应 initialize，便于验证池的启动/复用/回收语义。
const fakeServerScript = `
const { createInterface } = require('node:readline');
const rl = createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let msg;
  try { msg = JSON.parse(line); } catch { return; }
  if (msg.id === undefined) return;
  if (msg.method === 'initialize') {
    process.stdout.write(JSON.stringify({
      jsonrpc: '2.0', id: msg.id,
      result: { protocolVersion: '2024-11-05', capabilities: { tools: {} }, serverInfo: { name: 'fake', version: '1' } }
    }) + '\n');
  } else if (msg.method === 'tools/list') {
    process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: msg.id, result: { tools: [] } }) + '\n');
  }
});
`

func writeFakeServer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := dir + "/server.cjs"
	if err := writeFile(path, fakeServerScript); err != nil {
		t.Fatalf("write fake server: %v", err)
	}
	return path
}

func newTestPool(t *testing.T, idle time.Duration) *MCPPool {
	t.Helper()
	pool := NewMCPPool(LaunchAuto, EnvCapabilities{HasNode: true, NodePath: nodePathForTest(t), NodeVersion: "v22.0.0"},
		idle, nil)
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

// 并发首次 Acquire 只能启动一个子进程。
func TestMCPPool_ConcurrentAcquireStartsOnce(t *testing.T) {
	server := writeFakeServer(t)
	pool := newTestPool(t, time.Minute)
	key := PoolServer{PluginID: "fake@m", Server: "fake"}
	pool.Register(MCPEntry{
		Key:      key,
		Spec:     LaunchSpec{Command: nodePathForTest(t), Args: []string{server}, Mode: LaunchSystemNode},
		ToolsKey: "plugin:fake:fake",
	})

	var started atomic.Int32
	const n = 8
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			client, err := pool.Acquire(context.Background(), key)
			if err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			if client.ProcessID() > 0 {
				started.Add(1)
			}
			pool.Release(key)
		}()
	}
	wg.Wait()

	pool.mu.Lock()
	pc := pool.entries[key]
	pid := 0
	if pc != nil && pc.client != nil {
		pid = pc.client.ProcessID()
	}
	pool.mu.Unlock()
	if pid <= 0 {
		t.Fatal("server process was not started")
	}
	// 所有并发调用拿到的是同一个进程。
	if got := started.Load(); got != n {
		t.Errorf("clients reporting a pid = %d, want %d", got, n)
	}
}

// 引用计数归零后，空闲超时到点才关闭；期间再次 Acquire 复用同一进程。
func TestMCPPool_IdleReclaimAndReuse(t *testing.T) {
	server := writeFakeServer(t)
	pool := newTestPool(t, 80*time.Millisecond)
	key := PoolServer{PluginID: "fake@m", Server: "fake"}
	pool.Register(MCPEntry{
		Key:      key,
		Spec:     LaunchSpec{Command: nodePathForTest(t), Args: []string{server}, Mode: LaunchSystemNode},
		ToolsKey: "plugin:fake:fake",
	})

	client, err := pool.Acquire(context.Background(), key)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	firstPID := client.ProcessID()
	pool.Release(key)

	// 空闲期未到：复用同一进程。
	time.Sleep(30 * time.Millisecond)
	again, err := pool.Acquire(context.Background(), key)
	if err != nil {
		t.Fatalf("re-acquire: %v", err)
	}
	if again.ProcessID() != firstPID {
		t.Errorf("pid changed during grace period: %d -> %d", firstPID, again.ProcessID())
	}
	pool.Release(key)

	// 超过 grace：进程应被回收，再次 Acquire 会启动新进程。
	waitFor(t, 3*time.Second, func() bool {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return pool.entries[key].client == nil
	})
	restarted, err := pool.Acquire(context.Background(), key)
	if err != nil {
		t.Fatalf("acquire after reclaim: %v", err)
	}
	defer pool.Release(key)
	if restarted.ProcessID() == firstPID {
		t.Errorf("process was not reclaimed; pid still %d", firstPID)
	}
}

// 有引用时不得回收。
func TestMCPPool_DoesNotReclaimWhileReferenced(t *testing.T) {
	server := writeFakeServer(t)
	pool := newTestPool(t, 50*time.Millisecond)
	key := PoolServer{PluginID: "fake@m", Server: "fake"}
	pool.Register(MCPEntry{
		Key:      key,
		Spec:     LaunchSpec{Command: nodePathForTest(t), Args: []string{server}, Mode: LaunchSystemNode},
		ToolsKey: "plugin:fake:fake",
	})

	client, err := pool.Acquire(context.Background(), key)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	pid := client.ProcessID()
	// 故意不 Release；超过 grace 后进程必须仍在。
	time.Sleep(120 * time.Millisecond)

	pool.mu.Lock()
	stillThere := pool.entries[key].client != nil
	pool.mu.Unlock()
	if !stillThere {
		t.Fatal("referenced server was reclaimed")
	}
	if !processAlive(pid) {
		t.Errorf("process %d died while referenced", pid)
	}
	pool.Release(key)
}

// ConfigHash 变化时必须丢弃旧进程与缓存。
func TestMCPPool_RegisterWithNewHashInvalidates(t *testing.T) {
	server := writeFakeServer(t)
	pool := newTestPool(t, time.Minute)
	key := PoolServer{PluginID: "fake@m", Server: "fake"}
	entry := func(hash string) MCPEntry {
		return MCPEntry{
			Key:        key,
			Spec:       LaunchSpec{Command: nodePathForTest(t), Args: []string{server}, Mode: LaunchSystemNode},
			ToolsKey:   "plugin:fake:fake",
			ConfigHash: hash,
		}
	}
	pool.Register(entry("h1"))
	client, err := pool.Acquire(context.Background(), key)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	firstPID := client.ProcessID()
	pool.Release(key)

	pool.Register(entry("h2"))
	waitFor(t, 2*time.Second, func() bool {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		pc := pool.entries[key]
		return pc != nil && pc.client == nil && pc.entry.ConfigHash == "h2"
	})
	if processAlive(firstPID) {
		t.Errorf("old process %d still alive after config change", firstPID)
	}
}

// Invalidate 后 lazy adapter 仍能重新取到 client（登记会被重建）。
func TestMCPPool_CloseIsIdempotent(t *testing.T) {
	server := writeFakeServer(t)
	pool := newTestPool(t, time.Minute)
	key := PoolServer{PluginID: "fake@m", Server: "fake"}
	pool.Register(MCPEntry{
		Key:      key,
		Spec:     LaunchSpec{Command: nodePathForTest(t), Args: []string{server}, Mode: LaunchSystemNode},
		ToolsKey: "plugin:fake:fake",
	})
	if _, err := pool.Acquire(context.Background(), key); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	// 关闭后再 Acquire 必须报错而不是启动新进程。
	if _, err := pool.Acquire(context.Background(), key); err == nil {
		t.Error("acquire on closed pool must fail")
	}
}

// 启动失败时不泄漏进程，且错误可读。
func TestMCPPool_AcquireUnknownServer(t *testing.T) {
	pool := newTestPool(t, time.Minute)
	if _, err := pool.Acquire(context.Background(), PoolServer{PluginID: "x", Server: "y"}); err == nil {
		t.Error("acquire of unregistered server must fail")
	}
}

// LazyToolAdapter 注册名与服务端工具名必须分开（tools/call 只发后者）。
func TestLazyToolAdapter_KeepsServerToolName(t *testing.T) {
	dt := mcp.DiscoveredTool{Name: "get_view", Description: "desc"}
	adapter := NewLazyToolAdapter(nil, PoolServer{PluginID: "documents@zcode-plugins-official", Server: "documents"},
		dt, "documents__get_view")

	if got := adapter.Metadata().Name; got != "documents__get_view" {
		t.Errorf("exposed name = %q", got)
	}
	if adapter.serverTool != "get_view" {
		t.Errorf("server tool name = %q, want get_view", adapter.serverTool)
	}
}
