package session

import (
	"fmt"
	"sync"

	"liyp.cc/cofellow/internal/tools"
)

// Registry 按 sessionID 管理 seat（kernel-ui-decoupling-spec.md §4 的 O2）。
//
// S2 阶段只提供「取或建 / 回收 / 查询」三件事，**不持有执行逻辑**：
// 每个 seat 自己管状态机，Registry 只负责身份到对象的映射。
// 「每 seat 一个 TurnLoop」在 S5 才接进来——那时 Registry 会同时持有 runner 工厂，
// 因此这里预留了 factory 字段但暂不使用。
type Registry struct {
	mu    sync.Mutex
	seats map[string]*Seat
	// preImages 会下发给每个新建 seat；nil 表示宿主不启用轮次撤销。
	preImages tools.PreImageSink
	// closed 之后不再创建新 seat。用于应用退出时明确「不再接单」，
	// 而不是让调用方在 shutdown 与 Submit 之间竞态。
	closed bool

	// maxRunning 是**同时**处于 running 的 seat 上限。
	//
	// 当前阶段为 1：ChatApp 只持有一个 TurnLoop，turnMu 串行化轮次。
	// 若允许两个 seat 同时 running，第二个会阻塞在 turnMu 上，
	// 表现为「界面停在 Thinking... 且没有任何提示」。
	// S5 每 seat 一个 TurnLoop 后，把这里放开（或改成按配置推导）。
	maxRunning int
}

// NewRegistry 创建 registry。maxRunning <= 0 时取 1（当前引擎上限）。
func NewRegistry(maxRunning int) *Registry {
	if maxRunning <= 0 {
		maxRunning = 1
	}
	return &Registry{
		seats:      make(map[string]*Seat),
		maxRunning: maxRunning,
	}
}

// Seat 取或建指定会话的 seat。
func (r *Registry) Seat(sessionID string) (*Seat, error) {
	if sessionID == "" {
		return nil, fmt.Errorf("session id is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrSeatClosed
	}
	if s, ok := r.seats[sessionID]; ok {
		return s, nil
	}
	s := NewSeat(sessionID)
	s.SetPreImageSink(r.preImages)
	r.seats[sessionID] = s
	return s, nil
}

// SetPreImageSink 配置写前镜像接收器，并同步到已创建的 seat。
//
// 已存在的 seat 也要设置：桌面端可能在恢复历史会话之后才拿到存储实例，
// 只作用于新建 seat 会让「先打开的会话」永远不可撤销。
func (r *Registry) SetPreImageSink(sink tools.PreImageSink) {
	r.mu.Lock()
	r.preImages = sink
	seats := make([]*Seat, 0, len(r.seats))
	for _, s := range r.seats {
		seats = append(seats, s)
	}
	r.mu.Unlock()
	for _, s := range seats {
		s.SetPreImageSink(sink)
	}
}

// Get 只取不建；不存在时返回 nil。
func (r *Registry) Get(sessionID string) *Seat {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seats[sessionID]
}

// RunningCount 返回处于 running 的 seat 数量。
func (r *Registry) RunningCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.seats {
		if s.State() == SeatRunning {
			n++
		}
	}
	return n
}

// CanStartAnother 报告是否还能再启动一个轮次。
//
// 这是「引擎上限」的唯一判定点：adapter 用它决定排隊还是拒绝，
// 而不是各自读一个全局 bool。当前 maxRunning=1，与 ChatApp 的单 TurnLoop 一致。
func (r *Registry) CanStartAnother() bool {
	r.mu.Lock()
	limit := r.maxRunning
	r.mu.Unlock()
	return r.RunningCount() < limit
}

// Close 回收指定会话的 seat：清空授权与队列，并从映射中移除。
//
// 会话删除 / 应用退出时调用。授权失效依赖这里——「本会话本次运行」的语义
// 由 seat 生命周期承载（不落盘、不跨 seat、不跨进程）。
func (r *Registry) Close(sessionID string) {
	r.mu.Lock()
	seat := r.seats[sessionID]
	delete(r.seats, sessionID)
	r.mu.Unlock()
	if seat != nil {
		seat.Close()
	}
}

// CloseAll 回收全部 seat 并停止接受新 seat。
func (r *Registry) CloseAll() {
	r.mu.Lock()
	seats := r.seats
	r.seats = make(map[string]*Seat)
	r.closed = true
	r.mu.Unlock()
	for _, s := range seats {
		s.Close()
	}
}

// SessionIDs 返回当前有 seat 的会话 ID 列表（诊断用）。
func (r *Registry) SessionIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.seats))
	for id := range r.seats {
		ids = append(ids, id)
	}
	return ids
}
