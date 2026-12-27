package browser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

// 单次动作的时间预算（对齐原版 ZCode：普通动作 30s、导航 120s）。
//
// 为什么必须有：chromedp 的元素等待（Click 的 NodeVisible、WaitReady 等）
// 用「每 retryInterval 轮询一次，直到条件满足或 ctx 取消」实现——条件永不
// 满足时会无限轮询。没有预算时，一次点错 ref 的 click 会永久挂住。
const (
	ActionTimeout   = 30 * time.Second
	NavigateTimeout = 120 * time.Second
)

// Session 是一个隔离的浏览器会话。
//
// 每个会话持有自己的浏览器进程（或 CDP 连接）与 tab；会话之间不共享
// cookies/storage。默认会话沿用历史 browser-profile 目录，其它会话用
// browser-sessions/<name>。
type Session struct {
	name string
	opts LaunchOptions

	mu          sync.Mutex
	tabCtx      context.Context
	tabCancel   context.CancelFunc
	allocCancel context.CancelFunc
	headless    bool
	targetID    string
	lastUsed    time.Time
	inflight    int
	idleTimer   *time.Timer
	idleTimeout time.Duration
	onIdle      func(name string)
}

// NewSession 创建一个会话；浏览器在第一次动作时惰性启动。
func NewSession(name string, opts LaunchOptions) *Session {
	opts.Normalize()
	if name == "" {
		name = opts.SessionName
	}
	return &Session{
		name:        name,
		opts:        opts,
		idleTimeout: 3 * time.Minute,
	}
}

// Name 返回会话名。
func (s *Session) Name() string { return s.name }

// SetIdleTimeout 设置空闲回收时长；<=0 表示不回收。
func (s *Session) SetIdleTimeout(d time.Duration) {
	s.mu.Lock()
	s.idleTimeout = d
	s.mu.Unlock()
}

// SetOnIdle 设置空闲回收回调（Manager 用来从会话表里移除）。
func (s *Session) SetOnIdle(fn func(name string)) {
	s.mu.Lock()
	s.onIdle = fn
	s.mu.Unlock()
}

// LastUsed 返回最后一次动作时间。
func (s *Session) LastUsed() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastUsed
}

// Headless 返回当前是否 headless（未启动时按配置推断）。
func (s *Session) Headless() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tabCtx != nil {
		return s.headless
	}
	return !s.opts.EffectiveHeaded()
}

// ensure 惰性启动浏览器与首个 tab。
//
// 浏览器进程可能被用户手动关闭（或崩溃）：此时 tab context 会被取消，
// 但会话仍持有旧句柄。必须先检查 ctx 是否还活着，失效就丢弃重启。
func (s *Session) ensure() (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tabCtx != nil {
		if s.tabCtx.Err() == nil {
			s.stopIdleLocked()
			return s.tabCtx, nil
		}
		s.stopIdleLocked()
		tabCancel, allocCancel := s.detachLocked()
		if tabCancel != nil {
			tabCancel()
		}
		if allocCancel != nil {
			allocCancel()
		}
	}

	tabCtx, tabCancel, allocCancel, headless, err := s.launchLocked()
	if err != nil {
		return nil, err
	}
	s.tabCtx = tabCtx
	s.tabCancel = tabCancel
	s.allocCancel = allocCancel
	s.headless = headless
	return tabCtx, nil
}

// launchLocked 启动浏览器（调用方需持有 s.mu）。
func (s *Session) launchLocked() (context.Context, context.CancelFunc, context.CancelFunc, bool, error) {
	// 白名单校验放在启动入口而不是各调用方：工具参数、config.json、
	// CLI 三条路径都可能带 launchArgs，任何一条漏校验都会让
	// --no-sandbox / --disable-web-security 绕过安全边界。
	if err := ValidateLaunchArgs(s.opts.LaunchArgs); err != nil {
		return nil, nil, nil, true, err
	}
	if endpoint := strings.TrimSpace(s.opts.CDPEndpoint); endpoint != "" {
		allocCtx, allocCancel := remote.NewAllocator(context.Background(), endpoint)
		// DetachOnCancel 让命令退出时只断开连接、保留 tab，下一次命令
		// 还能接回来；连接已有 tab 时再加 WithTargetID，避免新建 about:blank。
		ctxOpts := []chromedp.ContextOption{chromedp.WithDetachOnCancel()}
		if id := strings.TrimSpace(s.opts.TargetID); id != "" {
			ctxOpts = append(ctxOpts, chromedp.WithTargetID(target.ID(id)))
		}
		tabCtx, tabCancel := chromedp.NewContext(allocCtx, ctxOpts...)
		if _, err := chromedp.Run(tabCtx, chromedp.Evaluate[int]("1")); err != nil {
			tabCancel()
			allocCancel()
			return nil, nil, nil, true, fmt.Errorf("连接 CDP endpoint %q 失败：%w", endpoint, err)
		}
		return tabCtx, tabCancel, allocCancel, true, nil
	}

	execPath, err := FindExecutable(s.opts.Executable)
	if err != nil {
		return nil, nil, nil, true, err
	}
	headless := !s.opts.EffectiveHeaded()

	launch := func(useHeadless bool) (context.Context, context.CancelFunc, context.CancelFunc, error) {
		opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
		opts = append(opts,
			chromedp.ExecPath(execPath),
			chromedp.UserDataDir(s.opts.ProfileDir),
			chromedp.Flag("headless", useHeadless),
		)
		if s.opts.MuteAudio {
			opts = append(opts, chromedp.Flag("mute-audio", true))
		} else {
			// DefaultExecAllocatorOptions 的 Headless 会设置 mute-audio=true，
			// 显式关闭时必须覆盖，否则「关闭静音」不生效。
			opts = append(opts, chromedp.Flag("mute-audio", false))
		}
		opts = applyLaunchArgs(opts, s.opts.LaunchArgs)
		if !useHeadless {
			opts = append(opts, chromedp.VisibleWindow)
		}
		allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
		tabCtx, tabCancel := chromedp.NewContext(allocCtx)
		if _, err := chromedp.Run(tabCtx, chromedp.Evaluate[int]("1")); err != nil {
			tabCancel()
			allocCancel()
			return nil, nil, nil, err
		}
		return tabCtx, tabCancel, allocCancel, nil
	}

	tabCtx, tabCancel, allocCancel, err := launch(headless)
	if err != nil && !headless {
		// 图形环境不可用（Wayland/X11 缺少兼容层等）时退回 headless：
		// 用户看不到窗口，但工具仍然可用，比直接失败好。
		tabCtx, tabCancel, allocCancel, err = launch(true)
		if err == nil {
			headless = true
		}
	}
	if err != nil {
		return nil, nil, nil, headless, fmt.Errorf("启动浏览器失败（%s）：%w", execPath, err)
	}
	return tabCtx, tabCancel, allocCancel, headless, nil
}

// applyLaunchArgs 把白名单参数转成 chromedp flag。
func applyLaunchArgs(opts []chromedp.ExecAllocatorOption, args []string) []chromedp.ExecAllocatorOption {
	for _, arg := range args {
		arg = strings.TrimSpace(arg)
		if arg == "" {
			continue
		}
		name := strings.TrimPrefix(arg, "--")
		var value any = true
		if i := strings.IndexByte(name, '='); i >= 0 {
			value = name[i+1:]
			name = name[:i]
		}
		opts = append(opts, chromedp.Flag(name, value))
	}
	return opts
}

// detachLocked 清空当前浏览器句柄并返回取消函数（调用方需持有 s.mu）。
func (s *Session) detachLocked() (tabCancel, allocCancel context.CancelFunc) {
	tabCancel = s.tabCancel
	allocCancel = s.allocCancel
	s.tabCtx = nil
	s.tabCancel = nil
	s.allocCancel = nil
	return tabCancel, allocCancel
}

// Close 关闭当前浏览器进程与 tab。
func (s *Session) Close() {
	s.mu.Lock()
	s.stopIdleLocked()
	tabCancel, allocCancel := s.detachLocked()
	s.mu.Unlock()
	if tabCancel != nil {
		tabCancel()
	}
	if allocCancel != nil {
		allocCancel()
	}
}

// beginCall / endCall 包裹一次动作，让空闲回收知道「此刻有人在用」。
func (s *Session) beginCall() {
	s.mu.Lock()
	s.inflight++
	s.lastUsed = time.Now()
	s.stopIdleLocked()
	s.mu.Unlock()
}

func (s *Session) endCall() {
	s.mu.Lock()
	if s.inflight > 0 {
		s.inflight--
	}
	s.lastUsed = time.Now()
	if s.inflight == 0 {
		s.scheduleIdleLocked()
	}
	s.mu.Unlock()
}

// scheduleIdleLocked 为 headless 浏览器排一个空闲回收计时器（调用方需持有 s.mu）。
//
// 只回收 headless：可见窗口是用户能看见、可能正在接管的东西，
// 计时器关掉它会让窗口在眼前凭空消失，比多占内存更让人困惑。
func (s *Session) scheduleIdleLocked() {
	if s.tabCtx == nil || !s.headless || s.idleTimeout <= 0 {
		return
	}
	timeout := s.idleTimeout
	s.stopIdleLocked()
	s.idleTimer = time.AfterFunc(timeout, func() { s.closeIfIdle() })
}

// stopIdleLocked 停止空闲计时器（调用方需持有 s.mu）。
func (s *Session) stopIdleLocked() {
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

// closeIfIdle 在计时器到期且确认仍无调用时关闭浏览器。
func (s *Session) closeIfIdle() {
	s.mu.Lock()
	if s.tabCtx == nil || !s.headless || s.inflight > 0 {
		s.idleTimer = nil
		s.mu.Unlock()
		return
	}
	s.idleTimer = nil
	tabCancel, allocCancel := s.detachLocked()
	onIdle := s.onIdle
	name := s.name
	s.mu.Unlock()
	if tabCancel != nil {
		tabCancel()
	}
	if allocCancel != nil {
		allocCancel()
	}
	if onIdle != nil {
		onIdle(name)
	}
}

// actionContext 为一个动作派生「绑定调用方 ctx + 有单次预算」的上下文。
//
// 关键点：所有 chromedp 动作都必须跑在这个上下文上，而不是长期存活的 tab
// 上下文。tab 是跟随应用生命周期的，把动作直接绑在 tab 上会让「停止本轮」
// （取消轮次 ctx）完全失效：动作照样每 5ms 轮询下去，主/辅两个对话都卡死。
func ActionContext(caller, tab context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
	actCtx, cancel := context.WithTimeout(tab, budget)
	var stop func() bool
	if caller != nil && caller.Done() != nil {
		// 调用方（轮次）一取消，立刻中断正在轮询的动作。
		stop = context.AfterFunc(caller, cancel)
	}
	return actCtx, func() {
		if stop != nil {
			stop()
		}
		cancel()
	}
}

// ActionErrReason 把动作被取消的原因翻译成可读文案。
//
// 两种取消来源必须区分开，否则用户与模型都会误判：
//   - 调用方 ctx（用户按了停止）→ 明确说「已停止」，而不是让模型以为页面出错去重试；
//   - 动作自身的单次预算到（元素一直没出现）→ 说「页面没有响应」，引导重新 snapshot。
func ActionErrReason(caller context.Context, err error) error {
	if caller != nil && caller.Err() != nil {
		return fmt.Errorf("已停止（用户中断）：%w", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("页面在该动作的时间预算内没有响应（元素可能一直未出现）；请重新 snapshot 后再操作：%w", err)
	}
	return err
}
