package knowledge

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// ImportJob 是一次异步导入的状态快照。
type ImportJob struct {
	ID     string `json:"id"`
	KBID   string `json:"kbid"`
	Total  int    `json:"total"`
	Done   int    `json:"done"`
	Failed int    `json:"failed"`
	// Message 是最近一次错误或阶段说明（界面直接展示）。
	Message string `json:"message"`
	// Running 为 false 表示已结束；终态不会再变。
	Running    bool      `json:"running"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
}

// importQueue 串行执行导入任务。
//
// 为什么串行而不是并发：SQLite 单写者，并发导入会互相等锁；
// 嵌入服务也通常按并发限流。串行让进度与失败原因都能归属到单个任务。
type importQueue struct {
	mu   sync.Mutex
	jobs map[string]*ImportJob
	// running 当前任务；同一时间最多一个。
	running *ImportJob
	// cancel 取消当前任务（应用退出或用户主动取消）。
	cancel context.CancelFunc
	// done 在当前任务结束时关闭；Close 用它等待后台协程退出，
	// 避免进程退出时导入协程继续写已关闭的数据库。
	done chan struct{}
	// notify 任务状态变化时回调（宿主切回 UI 线程再改状态）。
	notify func(ImportJob)
}

func newImportQueue() *importQueue {
	return &importQueue{jobs: make(map[string]*ImportJob)}
}

// SetNotifier 注册任务状态回调。传 nil 取消。
func (s *Service) SetImportNotifier(fn func(ImportJob)) {
	s.queue.mu.Lock()
	s.queue.notify = fn
	s.queue.mu.Unlock()
}

// Jobs 返回全部导入任务的快照（按开始时间倒序由调用方决定）。
func (s *Service) Jobs() []ImportJob {
	s.queue.mu.Lock()
	defer s.queue.mu.Unlock()
	out := make([]ImportJob, 0, len(s.queue.jobs))
	for _, job := range s.queue.jobs {
		out = append(out, *job)
	}
	return out
}

// Job 按 ID 取任务快照。
func (s *Service) Job(id string) (ImportJob, bool) {
	s.queue.mu.Lock()
	defer s.queue.mu.Unlock()
	job, ok := s.queue.jobs[id]
	if !ok {
		return ImportJob{}, false
	}
	return *job, true
}

// CancelImport 取消指定任务（或当前任务，id 为空时）。
func (s *Service) CancelImport(id string) bool {
	s.queue.mu.Lock()
	defer s.queue.mu.Unlock()
	job := s.queue.running
	if job == nil || (id != "" && job.ID != id) {
		return false
	}
	if s.queue.cancel != nil {
		s.queue.cancel()
	}
	return true
}

// StartImport 异步导入一组路径，立即返回任务快照。
//
// 任务状态与条目进度都落在 SQLite：进程被关掉后重启，recoverInterruptedIndexing
// 会把「做了一半」的条目改成 interrupted，界面提示重建——不会静默丢进度，也不会
// 自动重跑付费的嵌入调用。
func (s *Service) StartImport(ctx context.Context, kbID string, paths []string) (ImportJob, error) {
	if len(paths) == 0 {
		return ImportJob{}, fmt.Errorf("no paths to import")
	}
	if _, err := s.store.getBase(ctx, kbID); err != nil {
		return ImportJob{}, err
	}

	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	job := &ImportJob{
		ID:        newID("kj"),
		KBID:      kbID,
		Total:     len(paths),
		Running:   true,
		StartedAt: time.Now(),
	}

	s.queue.mu.Lock()
	if s.queue.running != nil {
		s.queue.mu.Unlock()
		cancel()
		return ImportJob{}, fmt.Errorf("another import is already running")
	}
	s.queue.jobs[job.ID] = job
	s.queue.running = job
	s.queue.cancel = cancel
	s.queue.done = make(chan struct{})
	notify := s.queue.notify
	// 快照必须在锁内取：后台协程启动后会持续修改同一个 *ImportJob，
	// 锁外读字段就是数据竞争（-race 实测）。
	snapshot := *job
	s.queue.mu.Unlock()

	if notify != nil {
		notify(snapshot)
	}

	go s.runImport(jobCtx, job, paths, cancel)
	return snapshot, nil
}

func (s *Service) runImport(ctx context.Context, job *ImportJob, paths []string, cancel context.CancelFunc) {
	defer cancel()

	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			s.finishJob(job, "已取消")
			return
		}
		if _, err := s.ImportFile(ctx, job.KBID, path); err != nil {
			s.updateJob(job, func(j *ImportJob) {
				j.Failed++
				j.Message = err.Error()
			})
			continue
		}
		s.updateJob(job, func(j *ImportJob) { j.Done++ })
	}
	s.finishJob(job, "")
}

// updateJob 在锁内修改任务并回调；回调拿到的是一份快照。
func (s *Service) updateJob(job *ImportJob, mutate func(*ImportJob)) {
	s.queue.mu.Lock()
	mutate(job)
	snapshot := *job
	notify := s.queue.notify
	s.queue.mu.Unlock()
	if notify != nil {
		notify(snapshot)
	}
}

func (s *Service) finishJob(job *ImportJob, message string) {
	s.queue.mu.Lock()
	job.Running = false
	job.FinishedAt = time.Now()
	if message != "" {
		job.Message = message
	}
	if s.queue.running == job {
		s.queue.running = nil
		s.queue.cancel = nil
		if s.queue.done != nil {
			close(s.queue.done)
			s.queue.done = nil
		}
	}
	snapshot := *job
	notify := s.queue.notify
	// 任务只保留最近 20 条：导入任务不是历史记录，留太多只会占内存。
	if len(s.queue.jobs) > 20 {
		var oldest *ImportJob
		for _, j := range s.queue.jobs {
			if j.Running {
				continue
			}
			if oldest == nil || j.StartedAt.Before(oldest.StartedAt) {
				oldest = j
			}
		}
		if oldest != nil {
			delete(s.queue.jobs, oldest.ID)
		}
	}
	s.queue.mu.Unlock()
	if notify != nil {
		notify(snapshot)
	}
}

// RecoverInterrupted 在启动时调用，把上次中断的索引标成可重试。
//
// 返回被标记的条目数，宿主可据此提示「上次有 N 条资料索引中断」。
func (s *Service) RecoverInterrupted(ctx context.Context) (int, error) {
	return s.store.recoverInterruptedIndexing(ctx)
}

// closeWaitTimeout 是 Close 等待导入协程退出的上限。
// 嵌入请求本身有 120s 超时，但取消后协程会在下一个批次边界退出，
// 正常远小于这个值；设上限只是防止极端情况下退出流程卡死。
const closeWaitTimeout = 5 * time.Second

// waitRunning 取消当前导入并等待后台协程退出。
//
// 为什么必须等：runImport 会持续写 SQLite；Close 先关库再让协程继续跑，
// 会得到「database is closed」并丢掉任务终态。
func (s *Service) waitRunning() {
	s.queue.mu.Lock()
	cancel := s.queue.cancel
	done := s.queue.done
	s.queue.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(closeWaitTimeout):
	}
}
