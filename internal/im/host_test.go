package im

// host_test.go：生命周期、监督与单实例锁的验收。
//
// 这些测试都用假适配器：真适配器要连平台，既慢又不可重复。
// 假适配器故意做成「可数、可阻塞、可报错」，才能断言退避、幂等与拆解。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// fakeAdapter 是一个可观测的假适配器。
type fakeAdapter struct {
	platform string
	// block 为 true 时 Run 阻塞到 ctx 取消；false 时立即返回 runErr。
	block  bool
	runErr error
	// started 每次 Run 进入时加一。
	started *int32
	// stopped 每次 Run 因 ctx 取消退出时加一。
	stopped *int32
	// runs 记录每次构建出的实例，供「重启换实例」类断言使用。
	runs *[]*fakeAdapter
}

func (f *fakeAdapter) Platform() string { return f.platform }

func (f *fakeAdapter) Run(ctx context.Context) error {
	atomic.AddInt32(f.started, 1)
	if !f.block {
		return f.runErr
	}
	<-ctx.Done()
	atomic.AddInt32(f.stopped, 1)
	return ctx.Err()
}

// fakeFactory 造一个总是指向同一组计数器的工厂。
func fakeFactory(platform string, block bool, runErr error) (AdapterFactory, *int32, *int32, *[]*fakeAdapter) {
	var started, stopped int32
	var runs []*fakeAdapter
	var mu sync.Mutex
	f := func(spec AdapterSpec) (Adapter, error) {
		a := &fakeAdapter{
			platform: spec.Platform,
			block:    block,
			runErr:   runErr,
			started:  &started,
			stopped:  &stopped,
		}
		mu.Lock()
		runs = append(runs, a)
		mu.Unlock()
		return a, nil
	}
	return f, &started, &stopped, &runs
}

// botCfg 构造一份「TG 已就绪」的配置（凭据是假的，不影响假适配器）。
func botCfg() config.BotsConfig {
	return config.BotsConfig{
		Telegram: config.BotPlatformConfig{
			Enabled: true,
			Token:   "123:fake",
		},
	}
}

// waitFor 轮询等待条件成立，超时则失败。
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

// TestHost_NoPlatformsIsZeroSideEffect 未启用任何平台时，宿主不建目录、
// 不写锁文件、不记日志——默认配置启动桌面不该有任何 IM 痕迹。
func TestHost_NoPlatformsIsZeroSideEffect(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "bots.lock")

	host := NewHost(HostConfig{Bots: config.BotsConfig{}, LockPath: lockPath})
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if host.Running() {
		t.Fatal("未启用任何平台时 Running 必须为 false")
	}
	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("未启用时不得创建锁文件，stat err = %v", err)
	}
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// TestHost_IdempotentStartStop 重复 Start/Stop 不重复起适配器、不报错。
func TestHost_IdempotentStartStop(t *testing.T) {
	factory, started, _, _ := fakeFactory(PlatformTelegram, true, nil)
	host := NewHost(HostConfig{
		Bots:     botCfg(),
		LockPath: filepath.Join(t.TempDir(), "bots.lock"),
		Factory:  factory,
	})

	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := host.Start(); err != nil {
		t.Fatalf("第二次 Start 必须幂等: %v", err)
	}
	waitFor(t, "适配器起跑", func() bool { return atomic.LoadInt32(started) == 1 })

	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("第二次 Stop 必须幂等: %v", err)
	}
	if host.Running() {
		t.Fatal("Stop 之后 Running 必须为 false")
	}
	// 幂等性最硬的一条：只起过一个实例（不是「起了两个、停了一个」）。
	if got := atomic.LoadInt32(started); got != 1 {
		t.Fatalf("适配器被启动 %d 次，want 1", got)
	}
}

// TestHost_StopCancelsAdapterAndDropsLock Stop 必须让适配器的 ctx 结束，
// 并且释放锁文件，使另一个宿主可以接手。
func TestHost_StopCancelsAdapterAndDropsLock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "bots.lock")
	factory, started, stopped, _ := fakeFactory(PlatformTelegram, true, nil)
	host := NewHost(HostConfig{Bots: botCfg(), LockPath: lockPath, Factory: factory})

	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "适配器起跑", func() bool { return atomic.LoadInt32(started) == 1 })

	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := atomic.LoadInt32(stopped); got != 1 {
		t.Fatalf("适配器因取消退出 %d 次，want 1（说明 ctx 没被取消）", got)
	}
	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stop 之后锁文件必须删除，stat err = %v", err)
	}

	// 锁已释放：第二个宿主能起来。
	factory2, started2, _, _ := fakeFactory(PlatformTelegram, true, nil)
	host2 := NewHost(HostConfig{Bots: botCfg(), LockPath: lockPath, Factory: factory2})
	if err := host2.Start(); err != nil {
		t.Fatalf("接手 Start: %v", err)
	}
	if !host2.Running() {
		t.Fatal("锁释放后第二个宿主应当能运行")
	}
	waitFor(t, "第二宿主适配器起跑", func() bool { return atomic.LoadInt32(started2) == 1 })
	if err := host2.Stop(context.Background()); err != nil {
		t.Fatalf("接手 Stop: %v", err)
	}
}

// TestHost_RefusesWhenAnotherProcessHoldsLock 锁被活进程持有时，宿主
// 不启动、不报错（桌面其余功能照常），且**不**删掉别人的锁文件。
func TestHost_RefusesWhenAnotherProcessHoldsLock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "bots.lock")
	// 用本进程的 pid 冒充「另一个活着的进程」：判活必然为真，且 pid 合法。
	if err := os.WriteFile(lockPath, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		t.Fatalf("预置锁文件: %v", err)
	}

	factory, started, _, _ := fakeFactory(PlatformTelegram, true, nil)
	host := NewHost(HostConfig{Bots: botCfg(), LockPath: lockPath, Factory: factory})
	if err := host.Start(); err != nil {
		t.Fatalf("被占用不该是可抛出的错误: %v", err)
	}
	if host.Running() {
		t.Fatal("锁被占用时 Running 必须为 false")
	}
	time.Sleep(50 * time.Millisecond)
	if got := atomic.LoadInt32(started); got != 0 {
		t.Fatalf("锁被占用时不得起适配器，实际起了 %d 次", got)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("别人的锁文件不得被删除: %v", err)
	}

	// Stop 也必须是无害的：本来就没跑，不能顺手删掉别人的锁。
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("Stop 之后别人的锁文件仍应存在: %v", err)
	}
}

// TestHost_StaleLockIsTakenOver 内容不可解析且足够旧的锁必须被接管，
// 否则一次异常退出会让机器人永久离线（只能靠用户手动删文件）。
func TestHost_StaleLockIsTakenOver(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "bots.lock")
	if err := os.WriteFile(lockPath, []byte("not-a-pid\n"), 0o600); err != nil {
		t.Fatalf("预置坏锁: %v", err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatalf("改 mtime: %v", err)
	}

	factory, started, _, _ := fakeFactory(PlatformTelegram, true, nil)
	host := NewHost(HostConfig{Bots: botCfg(), LockPath: lockPath, Factory: factory})
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !host.Running() {
		t.Fatal("陈旧锁必须被接管")
	}
	waitFor(t, "适配器起跑", func() bool { return atomic.LoadInt32(started) == 1 })
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// TestHost_FreshGarbageLockIsNotTakenOver 刚写入、还没写进 pid 的锁不能被抢：
// 那一瞬间另一个进程正在创建，抢了就双实例。
func TestHost_FreshGarbageLockIsNotTakenOver(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "bots.lock")
	if err := os.WriteFile(lockPath, []byte(""), 0o600); err != nil {
		t.Fatalf("预置空锁: %v", err)
	}

	host := NewHost(HostConfig{
		Bots:     botCfg(),
		LockPath: lockPath,
		Factory:  func(AdapterSpec) (Adapter, error) { return nil, errors.New("不应被调用") },
	})
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if host.Running() {
		t.Fatal("刚创建的锁不得被抢（那是别人正在写 pid 的瞬间）")
	}
}

// TestHost_SupervisesWithBackoff 适配器异常返回时宿主必须重启它，
// 且退避要增长（不能死循环刷平台接口）。
func TestHost_SupervisesWithBackoff(t *testing.T) {
	var builds int32
	factory := func(spec AdapterSpec) (Adapter, error) {
		n := atomic.AddInt32(&builds, 1)
		return &fakeAdapter{
			platform: spec.Platform,
			block:    false,
			runErr:   fmt.Errorf("boom %d", n),
			started:  new(int32),
			stopped:  new(int32),
		}, nil
	}
	host := NewHost(HostConfig{
		Bots:           botCfg(),
		LockPath:       filepath.Join(t.TempDir(), "bots.lock"),
		Factory:        factory,
		InitialBackoff: 10 * time.Millisecond,
		MaxBackoff:     40 * time.Millisecond,
	})

	start := time.Now()
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// 150ms 内：10+20+40+40+... ≈ 至少 5 次，但绝不会是「无退避的几百次」。
	time.Sleep(150 * time.Millisecond)
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	elapsed := time.Since(start)
	got := atomic.LoadInt32(&builds)
	if got < 2 {
		t.Fatalf("异常返回后必须重启适配器，实际构建 %d 次", got)
	}
	// 若没有退避，150ms 能跑到上千次；这里给一个宽松上限证明退避生效。
	if got > 30 {
		t.Fatalf("退避没生效：%s 内构建 %d 次", elapsed, got)
	}
}

// TestHost_BuildFailureKeepsHostRunning 构造器报错不该让宿主「假装没启用」：
// 它要保持 Running（用户看到的是「启用中但有问题」）并留下可诊断的原因。
func TestHost_BuildFailureKeepsHostRunning(t *testing.T) {
	host := NewHost(HostConfig{
		Bots:           botCfg(),
		LockPath:       filepath.Join(t.TempDir(), "bots.lock"),
		InitialBackoff: 5 * time.Millisecond,
		MaxBackoff:     10 * time.Millisecond,
		Factory: func(AdapterSpec) (Adapter, error) {
			return nil, errors.New("缺少凭据")
		},
	})
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = host.Stop(context.Background()) }()
	if !host.Running() {
		t.Fatal("构建失败时宿主仍应显示运行中（适配器在重试）")
	}
	waitFor(t, "记录构建失败原因", func() bool { return host.LastStartErr() != nil })
	if got := host.LastStartErr().Error(); got != "缺少凭据" {
		t.Fatalf("LastStartErr = %q", got)
	}
}

// TestHost_RestartOnlyTouchesChangedPlatform 热更只重启配置真正变化的平台：
// 改 TG token 不能顺带把飞书的重连一次。
func TestHost_RestartOnlyTouchesChangedPlatform(t *testing.T) {
	var tgBuilds, fsBuilds int32
	var zero int32
	factory := func(spec AdapterSpec) (Adapter, error) {
		var ctr *int32
		if spec.Platform == PlatformTelegram {
			ctr = &tgBuilds
		} else {
			ctr = &fsBuilds
		}
		atomic.AddInt32(ctr, 1)
		return &fakeAdapter{platform: spec.Platform, block: true, started: &zero, stopped: &zero}, nil
	}

	cfg := config.BotsConfig{
		Telegram: config.BotPlatformConfig{Enabled: true, Token: "1:a"},
		Feishu:   config.BotPlatformConfig{Enabled: true, AppID: "cli_x", AppSecret: "s"},
	}
	host := NewHost(HostConfig{
		Bots:     cfg,
		LockPath: filepath.Join(t.TempDir(), "bots.lock"),
		Factory:  factory,
	})
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "两个平台都起跑", func() bool {
		return atomic.LoadInt32(&tgBuilds) == 1 && atomic.LoadInt32(&fsBuilds) == 1
	})

	// 只轮换 TG token。
	next := cfg
	next.Telegram.Token = "2:b"
	if err := host.Restart(next); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	// 构建发生在监督协程里（Restart 不阻塞等它），所以要等而不是立刻断言。
	waitFor(t, "TG 重建", func() bool { return atomic.LoadInt32(&tgBuilds) == 2 })
	// 反向断言要给飞书一点时间去「错误地重建」：没等到就一直是一次。
	time.Sleep(50 * time.Millisecond)
	if got := atomic.LoadInt32(&fsBuilds); got != 1 {
		t.Fatalf("飞书配置没变，不该重建，构建次数 = %d", got)
	}

	// 关掉飞书：只停它，TG 保持。
	next.Feishu.Enabled = false
	next.Feishu = config.BotPlatformConfig{}
	if err := host.Restart(next); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	plats := host.Platforms()
	if len(plats) != 1 || plats[0] != PlatformTelegram {
		t.Fatalf("关闭飞书后平台应为 [telegram]，实际 %v", plats)
	}
	time.Sleep(50 * time.Millisecond)
	if got := atomic.LoadInt32(&tgBuilds); got != 2 {
		t.Fatalf("关飞书不该重启 TG，构建次数 = %d", got)
	}
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// TestHost_RestartWhileStoppedStartsIt 未运行时的 Restart 语义是「按新配置启动」，
// 对应「先关开关再打开」的界面操作。
func TestHost_RestartWhileStoppedStartsIt(t *testing.T) {
	var started int32
	factory := func(spec AdapterSpec) (Adapter, error) {
		return &fakeAdapter{platform: spec.Platform, block: true, started: &started, stopped: new(int32)}, nil
	}
	host := NewHost(HostConfig{
		LockPath: filepath.Join(t.TempDir(), "bots.lock"),
		Factory:  factory,
	})
	if err := host.Restart(botCfg()); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if !host.Running() {
		t.Fatal("Restart 未运行时应当启动")
	}
	waitFor(t, "适配器起跑", func() bool { return atomic.LoadInt32(&started) == 1 })
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// TestHost_StopWaitsGoroutines 用一个「必须先清理才放行」的适配器验证
// Stop 会等它退出（而不是 cancel 完立刻返回、让 goroutine 在退出期继续写盘）。
func TestHost_StopWaitsGoroutines(t *testing.T) {
	cleaned := make(chan struct{})
	var once sync.Once
	factory := func(spec AdapterSpec) (Adapter, error) {
		return &cleanupAdapter{platform: spec.Platform, cleaned: cleaned, once: &once}, nil
	}
	host := NewHost(HostConfig{
		Bots:      botCfg(),
		LockPath:  filepath.Join(t.TempDir(), "bots.lock"),
		Factory:   factory,
		StopGrace: 2 * time.Second,
	})
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case <-cleaned:
	default:
		t.Fatal("Stop 返回时适配器尚未完成清理（goroutine 泄漏到退出期）")
	}
}

// cleanupAdapter 在 ctx 取消后再等一小会儿才返回，模拟真实的收尾工作。
type cleanupAdapter struct {
	platform string
	cleaned  chan struct{}
	once     *sync.Once
}

func (c *cleanupAdapter) Platform() string { return c.platform }

func (c *cleanupAdapter) Run(ctx context.Context) error {
	<-ctx.Done()
	time.Sleep(10 * time.Millisecond) // 收尾：关连接、发最后一句话
	c.once.Do(func() { close(c.cleaned) })
	return ctx.Err()
}

// TestLockIsStale 钉住判活口径：pid 活着不算陈旧；坏内容按时间兜底。
func TestLockIsStale(t *testing.T) {
	dir := t.TempDir()

	alive := filepath.Join(dir, "alive.lock")
	if err := os.WriteFile(alive, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid, stale := lockIsStale(alive); pid != os.Getpid() || stale {
		t.Fatalf("活进程持锁：pid=%d stale=%v，want pid=%d stale=false", pid, stale, os.Getpid())
	}

	fresh := filepath.Join(dir, "fresh.lock")
	if err := os.WriteFile(fresh, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, stale := lockIsStale(fresh); stale {
		t.Fatal("刚写入的坏内容不得被判陈旧")
	}

	old := filepath.Join(dir, "old.lock")
	if err := os.WriteFile(old, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * lockGarbageTTL)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if _, stale := lockIsStale(old); !stale {
		t.Fatal("超过 TTL 的坏内容应被判陈旧")
	}

	// 不存在的目标 pid：当作陈旧（正常释放）。
	if _, stale := lockIsStale(filepath.Join(dir, "missing.lock")); !stale {
		t.Fatal("读不到的锁文件应当按陈旧处理")
	}
}

// TestLockReleaseOnlyOwn 释放时只删自己的锁：进程被夺锁后不能删掉新持有者的。
func TestLockReleaseOnlyOwn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bots.lock")
	lock, err := acquireInstanceLock(path)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	// 模拟「锁被别人接管」：内容改成另一个活 pid（这里是父进程不可得，
	// 用 pid 1——POSIX 下必然存在且不属于我们）。
	if err := os.WriteFile(path, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock.release()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("不得删除非本进程持有的锁: %v", err)
	}
}

// TestHost_LockPathDashDisablesLock "-" 显式关锁：单机调试跑两份不该被拦。
func TestHost_LockPathDashDisablesLock(t *testing.T) {
	factory, started, _, _ := fakeFactory(PlatformTelegram, true, nil)
	host := NewHost(HostConfig{Bots: botCfg(), LockPath: "-", Factory: factory})
	if err := host.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = host.Stop(context.Background()) }()
	if !host.Running() {
		t.Fatal("LockPath=- 时应当直接运行")
	}
	waitFor(t, "适配器起跑", func() bool { return atomic.LoadInt32(started) == 1 })
}
