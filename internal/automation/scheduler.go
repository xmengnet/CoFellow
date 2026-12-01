package automation

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// TaskRunner 兼容旧版简单执行闭包 (单测与轻量调用使用)。
type TaskRunner func(ctx context.Context, auto *Automation) (string, error)

// RunDispatchRequest 描述一次已认领待执行的自动化 run 派发载荷。
type RunDispatchRequest struct {
	RunID          string
	Trigger        RunTrigger
	ScheduledAt    *time.Time
	Automation     *Automation
	ModelSelection *ModelSelection
}

// RunDispatchResult 描述一次执行的结果。
type RunDispatchResult struct {
	SessionID string
	Output    string
	Err       error
	// Permanent 为 true 时不再重试（如目标工作区丢失或权限配置非法）。
	Permanent bool
	// Stopped 表示被用户/关闭上下文打断，不记作错误重试。
	Stopped bool
}

// RunExecutor 生产级执行器接口（接通 service.Service、模型快照固定与工具隔离）。
type RunExecutor func(ctx context.Context, req RunDispatchRequest) RunDispatchResult

// OffPeakExecutor 闲时任务执行器接口。
type OffPeakExecutor func(ctx context.Context, task *OffPeakTask) (sessionID, output string, permanent bool, err error)

// Scheduler 持久化自动化调度引擎：
//   - 通过 SQLite owner 租约保证同一数据目录仅一个实例运行调度循环；
//   - 维护 misfire 宽限跳过、single-flight 认领、run 台账幂等结算与指数退避重试；
//   - 可同时托管闲时任务的自动消费。
type Scheduler struct {
	mu            sync.Mutex
	store         *Store
	runner        TaskRunner
	runExecutor   RunExecutor
	offPeakQueue  *OffPeakQueue
	offPeakExec   OffPeakExecutor
	canRunIdle    func() bool
	checkInterval time.Duration
	misfireGrace  time.Duration
	leaseTTL      time.Duration
	ownerID       string
	maxConcurrent int
	sem           chan struct{}

	stopChan chan struct{}
	running  bool
	wg       sync.WaitGroup
	runCtx   context.Context
	cancel   context.CancelFunc
	taskWG   sync.WaitGroup
	wakeCh   chan struct{}
	// onFinished 在每次任务结算后回调（宿主发桌面通知用）。nil 时静默。
	// 保留在调度器上而不是另立回调链：run 台账的终态是唯一结算点，
	// 通知必须挂在同一个点上，否则会出现「通知说完成、台账仍是 running」。
	onFinished func(a *Automation, output string, err error)
}

// NewScheduler 创建调度器。
func NewScheduler(store *Store, runner TaskRunner) *Scheduler {
	maxConc := DefaultMaxConcurrentRuns
	return &Scheduler{
		store:         store,
		runner:        runner,
		checkInterval: 5 * time.Second,
		misfireGrace:  DefaultMisfireGrace,
		leaseTTL:      30 * time.Second,
		ownerID:       fmt.Sprintf("sched_%s", randomHex(6)),
		maxConcurrent: maxConc,
		sem:           make(chan struct{}, maxConc),
		stopChan:      make(chan struct{}),
		wakeCh:        make(chan struct{}, 1),
	}
}

// SetRunner 注入兼容旧签名的任务执行器。
func (s *Scheduler) SetRunner(runner TaskRunner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runner = runner
}

// SetOnFinished 注册「一次任务结算结束」回调（宿主用它发桌面通知）。
//
// 为什么需要：定时任务是无人值守的，执行结果只写 LastOutput/LastError 字段，
// 用户不看列表就不知道跑没跑成功（automation-parity-spec A16）。
// 回调在任务协程上同步调用，实现方不得阻塞。
//
// 与新的 run 台账（MarkRunOutcome）同源：两处都在 executeRun 的结算点上调用，
// 保证「通知说完成」时台账也已经是终态。
func (s *Scheduler) SetOnFinished(fn func(a *Automation, output string, err error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onFinished = fn
}

func (s *Scheduler) getOnFinished() func(a *Automation, output string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.onFinished
}

// SetRunExecutor 注入完整执行器（包含 runId、固定模型快照与工作区路由）。
//
// 取代旧的 getRunner：执行器快照统一走 executorSnapshot，
// 新旧签名可以并存（旧 TaskRunner 仍由 SetRunner 注入，供兼容路径使用）。
func (s *Scheduler) SetRunExecutor(exec RunExecutor) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runExecutor = exec
}

// SetOffPeakExecutor 注入闲时任务队列、执行器与系统空闲判定函数。
func (s *Scheduler) SetOffPeakExecutor(q *OffPeakQueue, exec OffPeakExecutor, canRunIdle func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offPeakQueue = q
	s.offPeakExec = exec
	s.canRunIdle = canRunIdle
}

// SetCheckInterval 设置轮询心跳间隔。
func (s *Scheduler) SetCheckInterval(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d > 0 {
		s.checkInterval = d
	}
}

// SetMisfireGrace 设置错过窗口宽限期（主要供测试自定义）。
func (s *Scheduler) SetMisfireGrace(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d > 0 {
		s.misfireGrace = d
	}
}

// SetMaxConcurrent 设置最大并发自动化执行数。
func (s *Scheduler) SetMaxConcurrent(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n > 0 {
		s.maxConcurrent = n
		s.sem = make(chan struct{}, n)
	}
}

func (s *Scheduler) hasExecutor() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runExecutor != nil || s.runner != nil
}

func (s *Scheduler) executorSnapshot() (RunExecutor, TaskRunner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runExecutor, s.runner
}

// CreateAutomation 校验调度规则、计算首次运行时间并在事务内检查 20 条上限后落库。
func (s *Scheduler) CreateAutomation(opts CreateOptions) (*Automation, error) {
	template := NormalizeTemplate(opts.Template)
	if strings.TrimSpace(opts.Template) != "" && template == "" {
		return nil, fmt.Errorf("unknown automation template %q", opts.Template)
	}
	scope := NormalizeExecutionScope(opts.ExecutionScope)
	if template == TemplateMemoryMaintenance {
		// 记忆整理必须以某个项目为作用域：没有项目就不知道读哪个记忆库、
		// 写哪个 MEMORY.md，绝不能落成「不归属项目」的后台任务。
		if strings.TrimSpace(opts.ProjectID) == "" {
			return nil, fmt.Errorf("memory-maintenance requires a project")
		}
		scope = ExecutionScopeProject
		opts.Prompt = TemplatePrompt(template)
	}
	prompt := strings.TrimSpace(opts.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("prompt cannot be empty")
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "Untitled Automation"
	}

	now := time.Now()
	recurring := opts.Recurring
	maxRuns := opts.MaxRuns
	cronExpr := strings.TrimSpace(opts.Cron)
	delayMinutes := opts.DelayMinutes
	intervalMinutes := opts.IntervalMinutes
	var rule *ScheduleRule

	// 1. 相对延迟模式校验与归一化
	if delayMinutes != 0 {
		if delayMinutes < 1 || delayMinutes > MaxRelativeDelayMinutes {
			return nil, fmt.Errorf("delay_minutes must be between 1 and %d", MaxRelativeDelayMinutes)
		}
		if recurring {
			return nil, fmt.Errorf("relative delay_minutes requires recurring=false")
		}
		if maxRuns > 1 {
			return nil, fmt.Errorf("relative delay_minutes runs once and cannot combine with max_runs > 1")
		}
		if opts.IntervalUnit != "" || opts.Interval != 0 || opts.ScheduleRule != nil {
			return nil, fmt.Errorf("delay_minutes cannot combine with interval_unit or schedule_rule")
		}
		cronExpr, rule = BuildRelativeDelaySchedule(delayMinutes, now)
		recurring = false
		maxRuns = 1
	} else if opts.IntervalUnit != "" || opts.Interval != 0 {
		// 2. 会话侧自定义间隔 carrier 归一化
		if opts.IntervalUnit == "" || opts.Interval == 0 {
			return nil, fmt.Errorf("interval_unit and interval must be set together")
		}
		if opts.ScheduleRule != nil {
			return nil, fmt.Errorf("interval_unit cannot combine with schedule_rule")
		}
		if !recurring && maxRuns == 0 && !opts.Recurring {
			// 未强制禁止时，若调用方显式传 recurring=false 则拒绝，否则 carrier 默认无限循环。
		}
		if cronExpr == "" {
			cronExpr = "* * * * *"
		}
		if !IsValidCronExpr(cronExpr) {
			return nil, fmt.Errorf("invalid cron expression %q", cronExpr)
		}
		built, err := BuildIntervalScheduleRule(opts.IntervalUnit, opts.Interval, cronExpr, now)
		if err != nil {
			return nil, err
		}
		rule = built
		recurring = true
		maxRuns = 0
		if opts.IntervalUnit == UnitMinute {
			intervalMinutes = opts.Interval
		}
	} else if opts.ScheduleRule != nil {
		if err := ValidateScheduleRule(opts.ScheduleRule); err != nil {
			return nil, err
		}
		rule = opts.ScheduleRule.Clone()
		rule.AnchorAt = now.UnixMilli()
		if cronExpr != "" && !IsValidCronExpr(cronExpr) {
			return nil, fmt.Errorf("invalid cron expression %q", cronExpr)
		}
	} else if cronExpr != "" {
		if !IsValidCronExpr(cronExpr) {
			return nil, fmt.Errorf("invalid cron expression %q", cronExpr)
		}
		rule = InferMinuteIntervalScheduleRule(cronExpr, now)
	}

	if !recurring && maxRuns <= 0 {
		maxRuns = 1
	}
	if recurring {
		maxRuns = 0
	}

	nextRun, err := ComputeInitialNextRunAt(cronExpr, recurring, rule, intervalMinutes, now)
	if err != nil {
		return nil, err
	}

	status := StatusActive
	enabled := true
	if opts.EndAt != nil && !opts.EndAt.IsZero() && nextRun.After(*opts.EndAt) {
		status = StatusCompleted
		enabled = false
		nextRun = time.Time{}
	}

	auto := &Automation{
		ID:              generateAutoID(),
		Title:           title,
		Prompt:          prompt,
		ExecutionScope:  scope,
		Template:        template,
		Recurring:       recurring,
		DelayMinutes:    delayMinutes,
		IntervalMinutes: intervalMinutes,
		Cron:            cronExpr,
		ScheduleRule:    rule,
		MaxRuns:         maxRuns,
		EndAt:           opts.EndAt,
		RunCount:        0,
		Enabled:         enabled,
		Status:          status,
		NextRun:         nextRun,
		DispatchStatus:  DispatchIdle,
		PermissionMode:  strings.TrimSpace(opts.PermissionMode),
		ModelSelection:  opts.ModelSelection.Clone(),
		WorkspacePath:   NormalizeWorkspacePath(opts.WorkspacePath),
		ProjectID:       strings.TrimSpace(opts.ProjectID),
		TimeoutMinutes:  opts.TimeoutMinutes,
		OriginSessionID: strings.TrimSpace(opts.OriginSessionID),
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := s.store.CreateWithLimit(auto); err != nil {
		return nil, err
	}
	return auto, nil
}

// Start 启动调度循环（仅在持有 SQLite owner 租约且执行器就绪后才认领到期任务）。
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

		// 启动后立即尝试一轮（若已拿到租约且执行器就绪）。
		s.tickWithLease(runCtx)

		for {
			select {
			case <-stopChan:
				return
			case <-runCtx.Done():
				return
			case <-s.wakeCh:
				s.tickWithLease(runCtx)
			case <-ticker.C:
				s.tickWithLease(runCtx)
			}
		}
	}()
}

// Wake 立即唤醒调度循环（如创建/重启/立即运行后）。
func (s *Scheduler) Wake() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// Stop 优雅停止调度器：先停止认领、取消在途任务并等待退出，最后释放 owner 租约。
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
	if s.store != nil {
		_ = s.store.ReleaseLease(s.ownerID)
	}
}

func (s *Scheduler) tickWithLease(ctx context.Context) {
	if s.store == nil || !s.hasExecutor() {
		return
	}
	isOwner, err := s.store.TryAcquireOrRenewLease(s.ownerID, time.Now(), s.leaseTTL)
	if err != nil || !isOwner {
		return
	}
	s.CheckAndRunDue(ctx)
	s.tickOffPeak(ctx)
}

// CheckAndRunDue 扫描并认领所有到期的自动化任务（处理 misfire 跳过与并发上限）。
func (s *Scheduler) CheckAndRunDue(ctx context.Context) {
	if s.store == nil {
		return
	}
	now := time.Now()
	claimed, err := s.store.ClaimDue(now)
	if err != nil {
		return
	}

	s.mu.Lock()
	grace := s.misfireGrace
	s.mu.Unlock()

	for _, a := range claimed {
		isRetry := a.DispatchAttempts > 0
		if !isRetry && !a.NextRun.IsZero() && now.Sub(a.NextRun) > grace {
			// 错过触发窗口：记录 skipped 台账；一次性任务直接终态，循环任务推到下一周期。
			runID := fmt.Sprintf("%s:%d", a.ID, a.NextRun.UnixMilli())
			schedAt := a.NextRun
			oneShot := IsOneShotAutomation(a.Recurring, a.MaxRuns)
			var nextRun *time.Time
			if !oneShot {
				if next, ok := ComputeAutomationNextRunAt(a, now); ok {
					nextRun = &next
				}
			}
			_ = s.store.SkipAndReschedule(
				a.ID, runID, a.WorkspacePath, &schedAt,
				"missed_window_or_app_not_running", nextRun, oneShot, now,
			)
			continue
		}

		schedAt := a.NextRun
		if schedAt.IsZero() && a.RetryAt != nil {
			schedAt = *a.RetryAt
		}
		if schedAt.IsZero() {
			schedAt = now
		}
		runID := fmt.Sprintf("%s:%d", a.ID, schedAt.UnixMilli())
		_ = s.store.UpsertRunClaimed(runID, a.ID, a.WorkspacePath, &schedAt, TriggerSchedule, now)

		s.spawnDispatch(ctx, RunDispatchRequest{
			RunID:          runID,
			Trigger:        TriggerSchedule,
			ScheduledAt:    &schedAt,
			Automation:     a,
			ModelSelection: a.ModelSelection.Clone(),
		})
	}
}

// Trigger 手动立即触发一次执行（使用独立 manual runID 与 single-flight 锁，不破坏原定时节奏）。
func (s *Scheduler) Trigger(ctx context.Context, id string) error {
	if s.store == nil {
		return fmt.Errorf("automation store is nil")
	}
	now := time.Now()
	auto, run, err := s.store.RunNow(id, "", now)
	if err != nil {
		return err
	}
	s.spawnDispatch(ctx, RunDispatchRequest{
		RunID:          run.RunID,
		Trigger:        TriggerManual,
		ScheduledAt:    run.ScheduledAt,
		Automation:     auto,
		ModelSelection: auto.ModelSelection.Clone(),
	})
	return nil
}

func (s *Scheduler) spawnDispatch(ctx context.Context, req RunDispatchRequest) {
	s.mu.Lock()
	base := s.runCtx
	if base == nil {
		base = ctx
	}
	if base == nil {
		base = context.Background()
	}
	sem := s.sem
	s.mu.Unlock()

	s.taskWG.Add(1)
	go func() {
		defer s.taskWG.Done()
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		case <-base.Done():
			if req.Trigger == TriggerManual {
				_ = s.store.ReleaseManualClaim(req.Automation.ID, time.Now())
			} else {
				_ = s.store.ReleaseClaim(req.Automation.ID, time.Now())
			}
			_ = s.store.MarkRunOutcome(req.RunID, OutcomeStopped, "", "", "scheduler stopped before dispatch", time.Now())
			return
		}
		s.executeRun(base, req)
	}()
}

func (s *Scheduler) executeRun(ctx context.Context, req RunDispatchRequest) {
	a := req.Automation
	now := time.Now()
	_ = s.store.MarkRunOutcome(req.RunID, OutcomeRunning, "", "", "", now)

	// 手动 run 周期续租 single-flight 锁，防止长任务被僵尸回收。
	var stopHeartbeat func()
	if req.Trigger == TriggerManual {
		hbCtx, hbCancel := context.WithCancel(ctx)
		var hbWG sync.WaitGroup
		hbWG.Add(1)
		go func() {
			defer hbWG.Done()
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for {
				select {
				case <-hbCtx.Done():
					return
				case <-t.C:
					_ = s.store.TouchManualClaim(a.ID, time.Now())
				}
			}
		}()
		stopHeartbeat = func() {
			hbCancel()
			hbWG.Wait()
		}
		defer stopHeartbeat()
	}

	timeout := time.Duration(a.TimeoutMinutes) * time.Minute
	if timeout <= 0 {
		timeout = DefaultExecutionTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var res RunDispatchResult
	execFn, legacyRunner := s.executorSnapshot()
	switch {
	case execFn != nil:
		res = execFn(runCtx, req)
	case legacyRunner != nil:
		out, err := legacyRunner(runCtx, a.Clone())
		res = RunDispatchResult{
			SessionID: a.SessionID,
			Output:    out,
			Err:       err,
			Permanent: err != nil && !IsRetryableDispatchError(err),
			Stopped:   ctx.Err() != nil,
		}
	default:
		res = RunDispatchResult{
			Err:       fmt.Errorf("no runner attached"),
			Permanent: true,
		}
	}

	doneAt := time.Now()
	// 应用关闭导致的上下文取消：释放锁与标记 stopped，保留任务定义供下次恢复。
	if res.Stopped && ctx.Err() != nil {
		_ = s.store.MarkRunOutcome(req.RunID, OutcomeStopped, res.SessionID, res.Output, "interrupted on shutdown", doneAt)
		if req.Trigger == TriggerManual {
			_ = s.store.ReleaseManualClaim(a.ID, doneAt)
		} else {
			_ = s.store.ReleaseClaim(a.ID, doneAt)
		}
		return
	}

	if res.Err != nil {
		errMsg := res.Err.Error()
		outcome := OutcomeFailed
		if res.Stopped {
			outcome = OutcomeStopped
		}
		_ = s.store.MarkRunDispatch(req.RunID, RunDispatchFailed, res.SessionID, "", errMsg, doneAt)
		_ = s.store.MarkRunOutcome(req.RunID, outcome, res.SessionID, "", errMsg, doneAt)

		if req.Trigger == TriggerManual {
			_ = s.store.ReleaseManualClaim(a.ID, doneAt)
			s.notifyFinished(a, "", res.Err)
			return
		}
		var nextAfterExhaust *time.Time
		if a.Recurring {
			if next, ok := ComputeAutomationNextRunAt(a, doneAt); ok {
				nextAfterExhaust = &next
			}
		}
		_ = s.store.MarkDispatchFailed(a.ID, doneAt, errMsg, res.Permanent, nextAfterExhaust)
		s.notifyFinished(a, "", res.Err)
		return
	}

	_ = s.store.MarkRunOutcome(req.RunID, OutcomeSucceeded, res.SessionID, res.Output, "", doneAt)

	if req.Trigger == TriggerManual {
		// manual 路径由 MarkManualRunDispatched 在单事务内把 run 标为 dispatched 并累加 run_count，
		// 避免先写 dispatched 导致幂等守卫跳过 run_count 更新。
		_ = s.store.MarkManualRunDispatched(a.ID, req.RunID, doneAt, res.SessionID, res.Output)
		s.notifyFinished(a, res.Output, nil)
		return
	}

	_ = s.store.MarkRunDispatch(req.RunID, RunDispatchDispatched, res.SessionID, res.Output, "", doneAt)

	var nextRun *time.Time
	if a.Recurring || (!a.Recurring && a.MaxRuns > 1) {
		if next, ok := ComputeAutomationNextRunAt(a, doneAt); ok {
			nextRun = &next
		}
	}
	_ = s.store.MarkDispatched(a.ID, doneAt, nextRun, res.SessionID, res.Output)
	s.notifyFinished(a, res.Output, nil)
}

// notifyFinished 把一次任务的终态回传宿主（桌面通知）。
//
// 只在这三条「真正跑完」的路径上调用：成功、失败。应用关闭导致的
// OutcomeStopped（ctx 被取消）不算任务结果，不打扰用户。
// 调用点一律在台账已写终态之后：通知说「已完成」时，列表里查到的状态
// 必须已经是完成，否则用户点开看到的是旧状态。
// 回调在任务协程上同步调用，宿主实现负责切到自己的线程，不得阻塞。
func (s *Scheduler) notifyFinished(a *Automation, output string, err error) {
	if a == nil {
		return
	}
	if fn := s.getOnFinished(); fn != nil {
		fn(a, output, err)
	}
}

func (s *Scheduler) tickOffPeak(ctx context.Context) {
	s.mu.Lock()
	q := s.offPeakQueue
	exec := s.offPeakExec
	canIdle := s.canRunIdle
	s.mu.Unlock()

	if q == nil || exec == nil {
		return
	}
	if canIdle != nil && !canIdle() {
		return
	}
	task, err := q.ClaimNext(time.Now())
	if err != nil || task == nil {
		return
	}

	s.taskWG.Add(1)
	go func() {
		defer s.taskWG.Done()
		runCtx, cancel := context.WithTimeout(ctx, DefaultExecutionTimeout)
		defer cancel()
		sessID, out, perm, runErr := exec(runCtx, task)
		now := time.Now()
		if ctx.Err() != nil {
			// 应用退出中断：回置 queued 以便下次启动续跑。
			_, _ = q.RecoverInterrupted(now)
			return
		}
		if runErr != nil {
			_, _ = q.MarkFailed(task.ID, sessID, runErr.Error(), perm, now)
			return
		}
		_, _ = q.MarkCompleted(task.ID, sessID, out, now)
	}()
}

// TogglePause 切换定时任务的启用/暂停状态（completed / failed 终态禁止切换）。
func (s *Scheduler) TogglePause(id string) (AutomationStatus, error) {
	a, ok := s.store.Get(id)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrAutomationNotFound, id)
	}
	if a.Status == StatusCompleted || a.Status == StatusFailed {
		return "", fmt.Errorf("%w: cannot toggle %s automation", ErrInvalidLifecycle, a.Status)
	}
	return s.store.SetEnabled(id, a.Status == StatusPaused, "", time.Now())
}

// Store 获取底层存储。
func (s *Scheduler) Store() *Store {
	return s.store
}

// ListTasks 获取所有注册的调度任务列表（管理面跨工作区视角）。
func (s *Scheduler) ListTasks() ([]*Automation, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.List(), nil
}

// DeleteTask 根据 ID 删除指定的调度任务。
func (s *Scheduler) DeleteTask(id string) error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Delete(id)
}

func generateAutoID() string {
	return fmt.Sprintf("auto_%s", randomHex(6))
}
