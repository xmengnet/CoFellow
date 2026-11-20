package automation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// TaskRunner 自动化任务执行闭包 (对接 TurnLoop 或后台 Agent 执行)
type TaskRunner func(ctx context.Context, auto *Automation) (string, error)

// Scheduler 持续任务调度引擎
type Scheduler struct {
	mu            sync.Mutex
	store         *Store
	runner        TaskRunner
	checkInterval time.Duration
	stopChan      chan struct{}
	running       bool
	wg            sync.WaitGroup
	// runCtx/cancel 是调度器自己的生命周期：Stop 时取消所有在跑任务，避免等模型超时。
	runCtx       context.Context
	cancel       context.CancelFunc
	runningTasks map[string]bool
	taskWG       sync.WaitGroup
}

// NewScheduler 创建调度器
func NewScheduler(store *Store, runner TaskRunner) *Scheduler {
	return &Scheduler{
		store:         store,
		runner:        runner,
		checkInterval: 5 * time.Second,
		stopChan:      make(chan struct{}),
		runningTasks:  make(map[string]bool),
	}
}

// SetRunner 注入任务执行器。Runtime 在 TurnLoop 装配完成后调用。
func (s *Scheduler) SetRunner(runner TaskRunner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runner = runner
}

func (s *Scheduler) getRunner() TaskRunner {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runner
}

// SetCheckInterval 设置调度心跳间隔 (主要用于单元测试快速验证)
func (s *Scheduler) SetCheckInterval(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkInterval = d
}

// CreateAutomation 根据配置创建并登记自动化任务
func (s *Scheduler) CreateAutomation(opts CreateOptions) (*Automation, error) {
	if opts.Prompt == "" {
		return nil, fmt.Errorf("prompt cannot be empty")
	}
	if opts.Title == "" {
		opts.Title = "Untitled Automation"
	}

	now := time.Now()
	var nextRun time.Time

	if opts.DelayMinutes > 0 {
		nextRun = now.Add(time.Duration(opts.DelayMinutes) * time.Minute)
	} else if opts.IntervalMinutes > 0 {
		nextRun = now.Add(time.Duration(opts.IntervalMinutes) * time.Minute)
	} else {
		// 默认 1 分钟后触发
		nextRun = now.Add(1 * time.Minute)
	}

	maxRuns := opts.MaxRuns
	if maxRuns <= 0 {
		if opts.Recurring {
			maxRuns = 0 // 持续循环
		} else {
			maxRuns = 1 // 单次触发
		}
	}

	auto := &Automation{
		ID:              generateAutoID(),
		Title:           opts.Title,
		Prompt:          opts.Prompt,
		Recurring:       opts.Recurring,
		DelayMinutes:    opts.DelayMinutes,
		IntervalMinutes: opts.IntervalMinutes,
		Cron:            opts.Cron,
		MaxRuns:         maxRuns,
		RunCount:        0,
		NextRun:         nextRun,
		Status:          StatusActive,
		CreatedAt:       now,
		PermissionMode:  opts.PermissionMode,
		WorkspacePath:   opts.WorkspacePath,
		TimeoutMinutes:  opts.TimeoutMinutes,
		OriginSessionID: opts.OriginSessionID,
	}

	if err := s.store.Add(auto); err != nil {
		return nil, err
	}
	return auto, nil
}

// Start 启动调度器轮询协程
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.stopChan = make(chan struct{})
	s.runCtx, s.cancel = context.WithCancel(ctx)
	interval := s.checkInterval
	runCtx := s.runCtx
	stopChan := s.stopChan
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-stopChan:
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
				s.CheckAndRunDue(runCtx)
			}
		}
	}()
}

// Stop 停止调度器：先取消在跑任务，再等待它们退出，避免 Close 挂住。
func (s *Scheduler) Stop() {
	s.mu.Lock()
	wasRunning := s.running
	if wasRunning {
		s.running = false
		close(s.stopChan)
	}
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if wasRunning {
		s.wg.Wait()
	}
	s.taskWG.Wait()
}

// CheckAndRunDue 扫描并异步执行所有到期的任务，不阻塞 ticker。
func (s *Scheduler) CheckAndRunDue(ctx context.Context) {
	list := s.store.List()
	now := time.Now()

	for _, a := range list {
		if a.Status != StatusActive || a.NextRun.IsZero() || now.Before(a.NextRun) {
			continue
		}
		s.startTask(ctx, a)
	}
}

// Trigger 手动立即触发某个任务运行（异步；重复触发返回错误）。
func (s *Scheduler) Trigger(ctx context.Context, id string) error {
	a, ok := s.store.Get(id)
	if !ok {
		return fmt.Errorf("automation %q not found", id)
	}
	if !s.startTask(ctx, a) {
		return fmt.Errorf("automation %q is already running", id)
	}
	return nil
}

// startTask 启动一次异步执行；同一任务不允许重入。
func (s *Scheduler) startTask(ctx context.Context, a *Automation) bool {
	s.mu.Lock()
	if s.runningTasks[a.ID] {
		s.mu.Unlock()
		return false
	}
	s.runningTasks[a.ID] = true
	base := s.runCtx
	if base == nil {
		base = ctx
	}
	if base == nil {
		base = context.Background()
	}
	s.mu.Unlock()

	s.taskWG.Add(1)
	go func() {
		defer s.taskWG.Done()
		defer func() {
			s.mu.Lock()
			delete(s.runningTasks, a.ID)
			s.mu.Unlock()
		}()
		s.executeTask(base, a)
	}()
	return true
}

// executeTask 真正执行一次任务。runner 为空时明确记为失败，不再伪装成成功。
func (s *Scheduler) executeTask(ctx context.Context, a *Automation) {
	now := time.Now()
	a.LastRun = &now
	a.RunCount++

	var (
		output string
		err    error
	)
	if runner := s.getRunner(); runner == nil {
		err = fmt.Errorf("no runner attached")
	} else {
		timeout := time.Duration(a.TimeoutMinutes) * time.Minute
		if timeout <= 0 {
			timeout = 15 * time.Minute
		}
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		output, err = runner(runCtx, a)
		cancel()
	}

	if err != nil {
		a.LastError = err.Error()
		a.LastOutput = ""
	} else {
		a.LastOutput = output
		a.LastError = ""
	}

	// 计算后续计划
	if !a.Recurring {
		if a.MaxRuns > 0 && a.RunCount >= a.MaxRuns {
			if err != nil {
				a.Status = StatusFailed
			} else {
				a.Status = StatusCompleted
			}
		}
	} else {
		// 周期性任务安排下一次执行
		intv := a.IntervalMinutes
		if intv <= 0 {
			intv = 60
		}
		a.NextRun = time.Now().Add(time.Duration(intv) * time.Minute)
	}

	_ = s.store.Update(a)
}

// TogglePause 切换定时任务的启用/暂停状态，返回切换后的状态。
// 恢复运行时若下次触发时间已过期，则顺延到下一个周期，避免恢复瞬间立即补跑。
func (s *Scheduler) TogglePause(id string) (AutomationStatus, error) {
	a, ok := s.store.Get(id)
	if !ok {
		return "", fmt.Errorf("automation %q not found", id)
	}

	if a.Status == StatusPaused {
		a.Status = StatusActive
		if !a.NextRun.After(time.Now()) {
			intv := a.IntervalMinutes
			if intv <= 0 {
				intv = 60
			}
			if a.Recurring {
				a.NextRun = time.Now().Add(time.Duration(intv) * time.Minute)
			} else {
				a.NextRun = time.Now().Add(time.Minute)
			}
		}
	} else {
		a.Status = StatusPaused
	}

	if err := s.store.Update(a); err != nil {
		return "", err
	}
	return a.Status, nil
}

// Store 获取底层存储
func (s *Scheduler) Store() *Store {
	return s.store
}

// ListTasks 获取所有注册的调度任务列表
func (s *Scheduler) ListTasks() ([]*Automation, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.List(), nil
}

// DeleteTask 根据 ID 删除指定的调度任务
func (s *Scheduler) DeleteTask(id string) error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Delete(id)
}

func generateAutoID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("auto_%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("auto_%s", hex.EncodeToString(b))
}
