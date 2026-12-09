// host.go：IM 适配器的生命周期宿主。
//
// # 它解决什么问题
//
// 「让机器人上线」看起来只是起一个 goroutine 收消息，但真正上线后会遇到：
// 用户改了 token（要重连）、网络断了（要退避重试而不是疯狂重试）、
// 应用退出（要按序停掉，别留下半个轮次）、以及最麻烦的
// **两个 CoFellow 进程同时连同一个 bot token**（TG 会 409 并随机分走消息）。
//
// 这些都收在这一个文件里，平台协议实现（telegram.go / 飞书）只管收发。
//
// # 生命周期照抄 internal/remotehost.Manager
//
// 那份实现踩过两个坑，这里逐一避开：
//
//  1. Start() **不接收 ctx**。曾经传的是调用方的 `context.WithTimeout(20s)`，
//     20 秒后隧道退出而界面仍显示「已开启」。这里所有 goroutine 都绑在宿主
//     自己的 cancel 上，只有 Stop / Restart 能结束它们。
//  2. Stop 的顺序是「先取消适配器，再释放锁」。反了会让另一个进程在我们还在
//     long-poll 时就抢到锁，两个进程短暂并跑。
package im

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/config"
)

// 适配器监督的默认参数。
const (
	// defaultInitialBackoff 是首次异常重启前的等待。
	//
	// 1 秒够快（网络瞬断后几乎无感），又不至于在「凭据被吊销、每次请求都 401」
	// 时打出成千上万行日志。
	defaultInitialBackoff = time.Second
	// defaultMaxBackoff 是退避上限。
	//
	// 60 秒的意义：绝大多数故障（换网、平台抖动、本地断网）在 1 分钟内都会
	// 恢复；再长的等待只会让「恢复后第一条消息」迟到得让人以为机器人死了。
	defaultMaxBackoff = time.Minute
	// defaultHealthyAfter 是「这次运行算健康」的门槛。
	//
	// 运行超过这个时长的适配器再异常退出时，退避重置回 initialBackoff。
	// 否则「白天偶发断线」会把退避一路累加到 60 秒，第二天每次断线都要等一分钟。
	defaultHealthyAfter = 30 * time.Second
	// defaultStopGrace 是 Stop 等待单个适配器退出的上限。
	//
	// 不用无限等：适配器的收尾是「关 HTTP 客户端、发最后一句话」，正常是毫秒级。
	// 卡住说明它自己有问题，这时候挡住整个应用退出更糟。
	defaultStopGrace = 10 * time.Second
)

// HostConfig 是宿主的构造参数。
type HostConfig struct {
	// Bots 是平台配置。零值表示不启用任何平台（宿主不拉起任何东西、零副作用）。
	Bots config.BotsConfig
	// Service 是内核的唯一业务入口，必填（平台启用时）。
	Service *service.Service
	// Factory 构建平台适配器；nil 用 builtinAdapters。
	// 测试用它注入假适配器，不必碰真实网络。
	Factory AdapterFactory
	// LockPath 是单实例锁路径；空表示 AppHome/bots.lock。
	//
	// 显式传空串（""）无法表达「不要锁」，因此测试用临时目录下的路径。
	// 完全不想要锁的场景（单机调试）可以传 "-"。
	LockPath string
	// Logf 输出日志；nil 用标准库 log。
	Logf func(format string, args ...any)

	// 以下覆盖默认的监督参数，零值取上面的默认值。测试用来把退避压到毫秒级。
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	HealthyAfter   time.Duration
	StopGrace      time.Duration
}

// Host 管理所有已启用平台的适配器。
//
// 并发安全。零值不可用——用 NewHost。
type Host struct {
	cfg HostConfig

	mu      sync.Mutex
	running bool
	// base 是所有适配器 context 的父级。
	base   context.Context
	cancel context.CancelFunc
	// runs 是当前的适配器实例，按平台索引。
	runs map[string]*adapterRun
	// lock 是本进程持有的单实例锁；未启动或抢锁失败时为 nil。
	lock *instanceLock

	// diagMu 只保护 lastStartErr。
	//
	// 单独一把锁而不是复用 mu：监督协程会写这个字段，而 Restart/Stop 在
	// 持有 mu 的状态下等 run.done——监督协程若去抢 mu 就是死锁。
	diagMu       sync.Mutex
	lastStartErr error

	// guard 是机器人回声闸，全宿主共用一份。
	//
	// 放在宿主而不是适配器里：适配器会因网络抖动被退避重启反复重建，
	// 闸的静默期必须跨重建存活，否则「重连即放行」让闸形同虚设。
	// 全平台共用也合理——同一个 bot 可能在 TG 和飞书同时被回声卷入，
	// 但路由键本身就带平台前缀，不同路由互不干扰。
	guard *LoopGuard
}

// adapterRun 是一个正在运行的适配器实例。
//
// 所有字段在创建时写入、之后只读：监督协程不取 h.mu（Stop/Restart 会在持锁
// 状态下等 done，取了就死锁），因此它需要的一切必须在这里预先快照好。
type adapterRun struct {
	platform string
	cfg      config.BotPlatformConfig
	service  *service.Service
	factory  AdapterFactory
	guard    *LoopGuard
	cancel   context.CancelFunc
	// done 在监督协程退出时关闭。
	done chan struct{}
}

// NewHost 构造宿主（不启动）。
func NewHost(cfg HostConfig) *Host {
	return &Host{
		cfg:   cfg,
		runs:  make(map[string]*adapterRun),
		guard: NewLoopGuard(LoopOptions{}),
	}
}

// Start 启动所有已启用平台的适配器。幂等。
//
// # 为什么不接收 ctx
//
// 见文件头。调用方若需要「启动是否成功」的结论，看返回的 error；
// 若只是想知道「有没有跑起来」，看 Running()。
//
// # 三种返回
//
//   - 无平台启用 / 已有别的进程持锁：返回 nil，Running() 为 false。
//     这两种都是**可预期**的状态，不该让桌面启动失败（用户只是想在两台机器上
//     各开一个 CoFellow，或者刚把 token 清空）。
//   - 配置缺失（无 Service）：返回 error，这是接线错误。
//   - 锁文件写不了（权限/磁盘）：返回 error，但这同样不是致命的——调用方
//     记日志即可（cmd/app 里就是 Logf，不影响 UI 起来）。
func (h *Host) Start() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.startLocked()
}

// startLocked 是 Start 的实现。调用方必须持有 h.mu。
func (h *Host) startLocked() error {
	if h == nil {
		return errors.New("im: nil host")
	}
	if h.running {
		return nil
	}
	platforms := h.cfg.Bots.EnabledPlatforms()
	if len(platforms) == 0 {
		// 刻意不记日志：默认配置就是这样，每次启动都打一行「未启用」是噪音。
		return nil
	}
	// 只有内置适配器必须拿到内核服务；注入的 Factory（测试）可以不要。
	// 用「Factory == nil」而不是单独一个 AllowNilService 开关：生产路径永远
	// 走内置适配器，把校验绑在它身上就不会出现「线上漏接线但测试全绿」。
	if h.cfg.Service == nil && h.cfg.Factory == nil {
		return errors.New("im: 平台已启用但没有接入内核服务")
	}

	lock, err := acquireInstanceLock(h.lockPath())
	if err != nil {
		if errors.Is(err, ErrHostBusy) {
			// 明确记一行：否则用户只会看到「机器人时不时不回话」，
			// 而真正的原因是另一个进程在抢 getUpdates。
			h.logf("%v；本进程不启动适配器（桌面其余功能正常）", err)
			return nil
		}
		return fmt.Errorf("im: 获取单实例锁: %w", err)
	}
	h.lock = lock

	h.base, h.cancel = context.WithCancel(context.Background())
	h.running = true
	h.setLastStartErr(nil)
	for _, p := range platforms {
		h.startAdapterLocked(p)
	}
	h.logf("im: 适配器已启动 %v（pid=%d）", platforms, os.Getpid())
	return nil
}

// startAdapterLocked 为单个平台起一个监督协程。调用方必须持有 h.mu。
func (h *Host) startAdapterLocked(platform string) {
	if _, ok := h.runs[platform]; ok {
		return
	}
	runCtx, cancel := context.WithCancel(h.base)
	factory := h.cfg.Factory
	if factory == nil {
		factory = builtinAdapters
	}
	run := &adapterRun{
		platform: platform,
		cfg:      h.platformConfigLocked(platform),
		service:  h.cfg.Service,
		factory:  factory,
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	// 快照闸指针（NewHost 写一次后只读，但监督协程不取锁，按「预先快照」
	// 的约定放进来更不容易出错）。
	run.guard = h.guard
	h.runs[platform] = run
	go h.supervise(runCtx, run)
}

// supervise 是单个平台的监督循环：构建 → Run → 退避 → 重建。
//
// 只碰 run 自己的字段，**不取 h.mu**——Stop/Restart 会在持锁状态下等 run.done，
// 这里若取锁就会死锁。
func (h *Host) supervise(ctx context.Context, run *adapterRun) {
	defer close(run.done)
	defer run.cancel()

	backoff := h.initialBackoff()
	for {
		if ctx.Err() != nil {
			return
		}

		adapter, err := run.factory(AdapterSpec{
			Platform: run.platform,
			Config:   run.cfg,
			Service:  run.service,
			Logf:     h.logf,
			Guard:    run.guard,
		})
		if err != nil {
			h.setLastStartErr(err)
			h.logf("im/%s: 适配器构建失败：%v（%s 后重试）", run.platform, err, backoff)
			if !sleepCtx(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, h.maxBackoff())
			continue
		}

		startedAt := time.Now()
		err = adapter.Run(ctx)
		if ctx.Err() != nil {
			// 正常关闭：不是故障，不打日志（Stop 会记一行总的）。
			return
		}
		if time.Since(startedAt) >= h.healthyAfter() {
			backoff = h.initialBackoff()
		}
		h.logf("im/%s: 收发循环退出：%v（%s 后重启）", run.platform, err, backoff)
		if !sleepCtx(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff, h.maxBackoff())
	}
}

// Stop 停止所有适配器并释放单实例锁。幂等。
//
// 顺序不可交换：先 cancel 让适配器停住 long-poll，再释放锁。反过来会让另一个
// 进程在我们仍在收消息时抢到锁，两个进程各收一半。
func (h *Host) Stop(ctx context.Context) error {
	h.mu.Lock()
	if !h.running {
		h.mu.Unlock()
		return nil
	}
	cancel := h.cancel
	runs := make([]*adapterRun, 0, len(h.runs))
	for _, run := range h.runs {
		runs = append(runs, run)
	}
	lock := h.lock
	h.running = false
	h.base = nil
	h.cancel = nil
	h.runs = make(map[string]*adapterRun)
	h.lock = nil
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	grace := h.stopGrace()
	if _, ok := ctx.Deadline(); !ok {
		var stopCtx context.CancelFunc
		ctx, stopCtx = context.WithTimeout(ctx, grace)
		defer stopCtx()
	}
	for _, run := range runs {
		select {
		case <-run.done:
		case <-ctx.Done():
			h.logf("im/%s: 未在停止窗口内退出，放弃等待（已发出取消）", run.platform)
		}
	}
	// 释放锁放在适配器停稳之后（见方法注释）。
	if lock != nil {
		lock.release()
	}
	h.logf("im: 适配器已停止 %d 个", len(runs))
	return nil
}

// Restart 应用新配置：只重启真正变化的平台，其余保持在线。
//
// # 为什么不是「全停再全起」
//
// 配置热更的指纹是整段 Bots 序列化（见 internal/config/watch.go），改一个
// token 也会命中。若全停全起，改 TG token 会顺带把飞书的长连接断一次——
// 对用户是「什么都没做飞书也重连了」。按平台做差异，改动范围与用户操作一致。
func (h *Host) Restart(bots config.BotsConfig) error {
	h.mu.Lock()
	h.cfg.Bots = bots
	if !h.running {
		h.mu.Unlock()
		return h.Start()
	}
	platforms := h.cfg.Bots.EnabledPlatforms()
	desired := make(map[string]config.BotPlatformConfig, len(platforms))
	for _, p := range platforms {
		desired[p] = h.platformConfigLocked(p)
	}

	// 停掉「不再启用」与「配置变了」的。
	for platform, run := range h.runs {
		want, keep := desired[platform]
		if keep && want == run.cfg {
			continue
		}
		h.stopRunLocked(run, "配置变更")
		delete(h.runs, platform)
	}
	// 起「新出现」的（配置没变的已在上面 continue 保留）。
	for _, p := range platforms {
		if _, ok := h.runs[p]; ok {
			continue
		}
		h.startAdapterLocked(p)
	}
	// 日志用上面算出来的快照，不是再读一次 h.cfg：解锁后另一个 Restart
	// 可能正在改写它（读锁外字段是不加锁访问共享状态）。
	h.mu.Unlock()

	h.logf("im: 配置已应用，当前平台 %v", platforms)
	return nil
}

// stopRunLocked 取消并等待一个适配器退出。调用方必须持有 h.mu。
//
// 等待有上限（stopGrace）：卡住的适配器不该把整个应用退出流程拖死。
func (h *Host) stopRunLocked(run *adapterRun, reason string) {
	run.cancel()
	timer := time.NewTimer(h.stopGrace())
	defer timer.Stop()
	select {
	case <-run.done:
	case <-timer.C:
		h.logf("im/%s: %s后未退出（%s），继续", run.platform, h.stopGrace(), reason)
	}
}

// Running 报告适配器宿主是否在运行。
//
// 「已启用但被别的进程占着」返回 false——这是事实，也让热更能正确地
// 在对方退出后接班（下次 Restart 会重新尝试抢锁）。
func (h *Host) Running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running
}

// Platforms 返回当前在跑的平台标识。
func (h *Host) Platforms() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.runs))
	for p := range h.runs {
		out = append(out, p)
	}
	return out
}

// platformConfigLocked 取某平台的配置。调用方必须持有 h.mu（读 h.cfg）。
func (h *Host) platformConfigLocked(platform string) config.BotPlatformConfig {
	switch platform {
	case PlatformTelegram:
		return h.cfg.Bots.Telegram
	case PlatformFeishu:
		return h.cfg.Bots.Feishu
	}
	return config.BotPlatformConfig{}
}

// lockPath 解析单实例锁路径。
//
// "-" 表示不锁：单机调试时用户可能故意跑两份（例如对比两个 token 的行为），
// 那时锁只会让人困惑。刻意用显式哨兵而不是「空串=不锁」，因为空串是
// 最常见的「没配置」写法，误关掉锁的代价（双进程抢 getUpdates）比误开的代价大。
func (h *Host) lockPath() string {
	if h.cfg.LockPath == "-" {
		return ""
	}
	if p := h.cfg.LockPath; p != "" {
		return p
	}
	return filepath.Join(config.AppHome(), BotLockFileName)
}

func (h *Host) initialBackoff() time.Duration {
	if h.cfg.InitialBackoff > 0 {
		return h.cfg.InitialBackoff
	}
	return defaultInitialBackoff
}

func (h *Host) maxBackoff() time.Duration {
	if h.cfg.MaxBackoff > 0 {
		return h.cfg.MaxBackoff
	}
	return defaultMaxBackoff
}

func (h *Host) healthyAfter() time.Duration {
	if h.cfg.HealthyAfter > 0 {
		return h.cfg.HealthyAfter
	}
	return defaultHealthyAfter
}

func (h *Host) stopGrace() time.Duration {
	if h.cfg.StopGrace > 0 {
		return h.cfg.StopGrace
	}
	return defaultStopGrace
}

func (h *Host) logf(format string, args ...any) {
	if h.cfg.Logf != nil {
		h.cfg.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// setLastStartErr 记录构建失败原因。用独立锁：见 diagMu 的注释。
func (h *Host) setLastStartErr(err error) {
	h.diagMu.Lock()
	h.lastStartErr = err
	h.diagMu.Unlock()
}

// LastStartErr 返回最近一次「适配器构建失败」的原因（诊断用）。
func (h *Host) LastStartErr() error {
	h.diagMu.Lock()
	defer h.diagMu.Unlock()
	return h.lastStartErr
}

// nextBackoff 加倍退避并夹到上限。
func nextBackoff(cur, max time.Duration) time.Duration {
	next := cur * 2
	if next > max {
		return max
	}
	return next
}

// sleepCtx 睡 d，ctx 取消则提前返回 false。
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
