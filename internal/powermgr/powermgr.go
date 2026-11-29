// Package powermgr 是「保持电脑唤醒」的行为层。
//
// 分层动机与 internal/notify 一致：Go 侧内核零 mygo 依赖，而「本机要不要
// 进入休眠」是宿主能力（mygo.Power.KeepAwake / Win32 SetThreadExecutionState /
// IOPMAssertion / d-bus inhibit），只在入口处装配。Web 与 CLI 传 nil Keeper
// 就整体惰性——它们没有「本机」可言。
//
// 本包只做一件事：把「开关状态」映射成「当前是否该持锁」，并保证持锁/放锁
// 恰好成对。多端复用点是 Keeper 接口：任何宿主都能提供自己的实现，
// 上层（UI、配置热更新、托盘菜单）只需调用 SetEnabled。
package powermgr

import "sync"

// Keeper 是宿主的「阻止休眠」能力。
//
// Acquire 返回的 release 必须幂等：重复调用只释放一次。宿主实现通常把
// refcount 交给平台 API（例如 Windows 的 SetThreadExecutionState 需要配合
// 自己维护计数），因此这里不假设 release 可以重复调用。
type Keeper interface {
	// Acquire 开始阻止休眠并返回释放函数。reason 会出现在系统电源面板里，
	// 让用户知道是什么在阻止休眠（例如「CoFellow 后台任务运行中」）。
	Acquire(reason string) (release func())
}

// Manager 是「保持电脑唤醒」开关的唯一状态持有者。
//
// 并发约定：SetEnabled 可来自 UI 线程、配置热重载协程或托盘回调，
// 因此内部加锁；release 在锁外调用，避免平台的同步回调反向调用 Manager。
type Manager struct {
	mu      sync.Mutex
	keeper  Keeper
	enabled bool
	// inited 区分「初始的零值 false」与「用户显式设置过 false」。
	// 没有它时首次 SetEnabled(false) 会被误判为状态变化，
	// 配置热更新每条路径都会误报一次「已变更」。
	inited  bool
	release func()
}

// New 建立 Manager。keeper 为 nil 时全部操作都是惰性的（Web / CLI / 无头测试）。
func New(keeper Keeper) *Manager {
	return &Manager{keeper: keeper}
}

// SetEnabled 应用开关状态：开启时持锁，关闭时放锁。
//
// 重复设置同一状态不产生任何平台调用——配置热更新每帧都可能走这条路径，
// 每次重新 Acquire 会让系统电源面板反复刷新、也可能让平台层的计数失真。
// 返回是否有实际状态变化。
func (m *Manager) SetEnabled(enabled bool) bool {
	if m == nil {
		return false
	}

	m.mu.Lock()
	if m.inited && m.enabled == enabled {
		m.mu.Unlock()
		return false
	}
	prevRelease := m.release
	m.enabled = enabled
	m.inited = true
	m.release = nil
	if enabled && m.keeper != nil {
		// 在锁内只记录 release；真正调用宿主能力放到锁外。
		release := m.keeper.Acquire("CoFellow 保持电脑唤醒")
		m.release = release
	}
	m.mu.Unlock()

	// 先放旧锁再拿新锁的顺序不需要：上面已经在锁内换掉了引用，
	// 这里只负责调用被替换下来的那个，保证成对释放。
	if prevRelease != nil {
		prevRelease()
	}
	return true
}

// Enabled 报告当前是否处于持锁状态。
func (m *Manager) Enabled() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled
}
