package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

// OffPeakStatus 闲时任务状态。
type OffPeakStatus string

const (
	OffPeakQueued    OffPeakStatus = "queued"
	OffPeakPaused    OffPeakStatus = "paused"
	OffPeakRunning   OffPeakStatus = "running"
	OffPeakCompleted OffPeakStatus = "completed"
	OffPeakFailed    OffPeakStatus = "failed"
	OffPeakCancelled OffPeakStatus = "cancelled"

	offPeakMaxAttempts = 3
)

// OffPeakTask 闲时排队任务定义与执行状态。
type OffPeakTask struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Prompt         string          `json:"prompt"`
	PermissionMode string          `json:"permission_mode,omitempty"`
	ModelSelection *ModelSelection `json:"model_selection,omitempty"`
	WorkspacePath  string          `json:"workspace_path,omitempty"`
	// ProjectID 是任务归属项目；执行时工作区根目录来自项目路径快照。
	ProjectID       string        `json:"project_id,omitempty"`
	OriginSessionID string        `json:"origin_session_id,omitempty"`
	SessionID       string        `json:"session_id,omitempty"`
	Status          OffPeakStatus `json:"status"`
	ClaimRunning    bool          `json:"claim_running,omitempty"`
	ClaimedAt       *time.Time    `json:"claimed_at,omitempty"`
	AttemptCount    int           `json:"attempt_count,omitempty"`
	RetryAt         *time.Time    `json:"retry_at,omitempty"`
	Output          string        `json:"output,omitempty"`
	Error           string        `json:"error,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	StartedAt       *time.Time    `json:"started_at,omitempty"`
	FinishedAt      *time.Time    `json:"finished_at,omitempty"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

// Clone 返回闲时任务的独立快照。
func (t *OffPeakTask) Clone() *OffPeakTask {
	if t == nil {
		return nil
	}
	cp := *t
	cp.ModelSelection = t.ModelSelection.Clone()
	if t.ClaimedAt != nil {
		v := *t.ClaimedAt
		cp.ClaimedAt = &v
	}
	if t.RetryAt != nil {
		v := *t.RetryAt
		cp.RetryAt = &v
	}
	if t.StartedAt != nil {
		v := *t.StartedAt
		cp.StartedAt = &v
	}
	if t.FinishedAt != nil {
		v := *t.FinishedAt
		cp.FinishedAt = &v
	}
	return &cp
}

// OffPeakEnqueueOptions 闲时任务入队参数（权限、模型、工作区与来源会话由宿主注入）。
type OffPeakEnqueueOptions struct {
	Title           string
	Prompt          string
	PermissionMode  string
	ModelSelection  *ModelSelection
	WorkspacePath   string
	ProjectID       string
	OriginSessionID string
}

// OffPeakQueue 闲时任务队列管理器。
// 生产环境通过 NewOffPeakQueueWithStore 持久化在 SQLite off_peak_tasks 表中；
// 无参数 NewOffPeakQueue() 保留纯内存模式供独立单测使用。
type OffPeakQueue struct {
	mu    sync.RWMutex
	store *Store
	tasks []*OffPeakTask
}

// NewOffPeakQueue 创建纯内存闲时队列（测试或无数据库降级路径）。
func NewOffPeakQueue() *OffPeakQueue {
	return &OffPeakQueue{
		tasks: make([]*OffPeakTask, 0),
	}
}

// NewOffPeakQueueWithStore 创建基于 SQLite 权威存储的闲时队列。
func NewOffPeakQueueWithStore(store *Store) *OffPeakQueue {
	return &OffPeakQueue{
		store: store,
		tasks: make([]*OffPeakTask, 0),
	}
}

// OffPeakTaskEdit 是闲时任务可编辑字段（仅排队中/已暂停的任务接受编辑）。
type OffPeakTaskEdit struct {
	Title          string
	Prompt         string
	PermissionMode string
}

// UpdateEditableFields 修改排队中/已暂停任务的标题、指令与权限档位。
//
// 运行中的任务不接受编辑：模型已经读到旧 prompt，改它只会让「界面显示的」
// 与「实际执行的」分叉。
func (q *OffPeakQueue) UpdateEditableFields(id string, edit OffPeakTaskEdit) (*OffPeakTask, error) {
	prompt := strings.TrimSpace(edit.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("prompt cannot be empty")
	}
	title := strings.TrimSpace(edit.Title)
	if title == "" {
		return nil, fmt.Errorf("title cannot be empty")
	}
	perm := normalizeOffPeakPermission(edit.PermissionMode)
	now := time.Now()

	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, t := range q.tasks {
			if t.ID != id {
				continue
			}
			if t.Status != OffPeakQueued && t.Status != OffPeakPaused {
				return nil, fmt.Errorf("%w: cannot edit a %s off-peak task", ErrInvalidLifecycle, t.Status)
			}
			t.Title = title
			t.Prompt = prompt
			t.PermissionMode = perm
			t.UpdatedAt = now
			return t.Clone(), nil
		}
		return nil, fmt.Errorf("off-peak task %q not found", id)
	}

	var updated *OffPeakTask
	err := q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		res, err := exec.ExecContext(ctx, `
		UPDATE off_peak_tasks
		SET title = ?, prompt = ?, permission_mode = ?, updated_at_ms = ?
		WHERE id = ? AND status IN ('queued', 'paused')
		`, title, prompt, perm, now.UnixMilli(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: off-peak task %q is not editable (running or finished)", ErrInvalidLifecycle, id)
		}
		row := exec.QueryRowContext(ctx, offPeakSelectSQL+` WHERE id = ?`, id)
		item, err := scanOffPeakRow(row)
		if err == nil {
			updated = item
		}
		return err
	})
	return updated, err
}

// Enqueue 兼容旧签名的入队方法（默认使用安全的 build 档位，禁止空权限提权为 yolo）。
func (q *OffPeakQueue) Enqueue(title, prompt, permMode string) (*OffPeakTask, int) {
	task, pos, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title:          title,
		Prompt:         prompt,
		PermissionMode: permMode,
	})
	if err != nil {
		return nil, 0
	}
	return task, pos
}

// EnqueueWithOptions 按完整上下文入队闲时任务，返回任务快照与当前排队位次。
func (q *OffPeakQueue) EnqueueWithOptions(opts OffPeakEnqueueOptions) (*OffPeakTask, int, error) {
	prompt := strings.TrimSpace(opts.Prompt)
	if prompt == "" {
		return nil, 0, fmt.Errorf("prompt cannot be empty")
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "闲时任务 " + time.Now().Format("01-02 15:04")
	}
	permMode := normalizeOffPeakPermission(opts.PermissionMode)
	ws := NormalizeWorkspacePath(opts.WorkspacePath)
	now := time.Now()
	task := &OffPeakTask{
		ID:              generateOffPeakID(),
		Title:           title,
		Prompt:          prompt,
		PermissionMode:  permMode,
		ModelSelection:  opts.ModelSelection.Clone(),
		WorkspacePath:   ws,
		ProjectID:       strings.TrimSpace(opts.ProjectID),
		OriginSessionID: strings.TrimSpace(opts.OriginSessionID),
		Status:          OffPeakQueued,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		activeCount := 0
		for _, t := range q.tasks {
			if t.Status == OffPeakQueued || t.Status == OffPeakRunning || t.Status == OffPeakPaused {
				activeCount++
			}
		}
		if activeCount >= MaxOffPeakQueueActive {
			return nil, 0, fmt.Errorf("off-peak queue limit reached (%d)", MaxOffPeakQueueActive)
		}
		q.tasks = append(q.tasks, task)
		pos := 0
		for _, t := range q.tasks {
			if t.Status == OffPeakQueued {
				pos++
			}
		}
		return task.Clone(), pos, nil
	}

	var pos int
	err := q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		var activeCount int
		if err := exec.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM off_peak_tasks WHERE status IN ('queued', 'paused', 'running')`,
		).Scan(&activeCount); err != nil {
			return err
		}
		if activeCount >= MaxOffPeakQueueActive {
			return fmt.Errorf("off-peak queue limit reached (%d)", MaxOffPeakQueueActive)
		}
		if err := insertOffPeakExec(ctx, exec, task); err != nil {
			return err
		}
		return exec.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM off_peak_tasks WHERE status = 'queued'`,
		).Scan(&pos)
	})
	if err != nil {
		return nil, 0, err
	}
	return task.Clone(), pos, nil
}

// RecoverInterrupted 在调度器启动时把上次进程崩溃残留的 running 任务恢复为 queued（保留会话供续跑）。
func (q *OffPeakQueue) RecoverInterrupted(now time.Time) (int, error) {
	if q.store == nil {
		return 0, nil
	}
	var recovered int
	err := q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		res, err := exec.ExecContext(ctx, `
		UPDATE off_peak_tasks
		SET status = 'queued', claim_running = 0, claimed_at_ms = NULL, updated_at_ms = ?
		WHERE status = 'running'
		`, now.UnixMilli())
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		recovered = int(n)
		return nil
	})
	return recovered, err
}

// List 列出所有闲时任务（按创建时间升序）。
func (q *OffPeakQueue) List() []*OffPeakTask {
	return q.ListByWorkspace("")
}

// ListByWorkspace 按工作区列出闲时任务（空串表示全部）。
func (q *OffPeakQueue) ListByWorkspace(workspacePath string) []*OffPeakTask {
	scope := NormalizeWorkspacePath(workspacePath)
	if q.store == nil {
		q.mu.RLock()
		defer q.mu.RUnlock()
		res := make([]*OffPeakTask, 0, len(q.tasks))
		for _, t := range q.tasks {
			if scope != "" && NormalizeWorkspacePath(t.WorkspacePath) != scope {
				continue
			}
			res = append(res, t.Clone())
		}
		return res
	}

	q.store.mu.Lock()
	defer q.store.mu.Unlock()
	if q.store.db == nil {
		return nil
	}
	rows, err := q.store.db.Query(offPeakSelectSQL+` WHERE (? = '' OR workspace_path = ?) ORDER BY created_at_ms ASC`, scope, scope)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []*OffPeakTask
	for rows.Next() {
		if item, err := scanOffPeakRow(rows); err == nil && item != nil {
			list = append(list, item)
		}
	}
	return list
}

// Get 按 ID 获取闲时任务快照。
func (q *OffPeakQueue) Get(id string) (*OffPeakTask, bool) {
	if id == "" {
		return nil, false
	}
	if q.store == nil {
		q.mu.RLock()
		defer q.mu.RUnlock()
		for _, t := range q.tasks {
			if t.ID == id {
				return t.Clone(), true
			}
		}
		return nil, false
	}
	q.store.mu.Lock()
	defer q.store.mu.Unlock()
	if q.store.db == nil {
		return nil, false
	}
	row := q.store.db.QueryRow(offPeakSelectSQL+` WHERE id = ?`, id)
	item, err := scanOffPeakRow(row)
	if err != nil || item == nil {
		return nil, false
	}
	return item, true
}

// Cancel 取消尚未终态的闲时任务（queued / paused -> cancelled，内存旧模式则移除）。
func (q *OffPeakQueue) Cancel(id string) bool {
	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		for i, t := range q.tasks {
			if t.ID != id {
				continue
			}
			if t.Status != OffPeakQueued && t.Status != OffPeakPaused {
				return false
			}
			q.tasks = append(q.tasks[:i], q.tasks[i+1:]...)
			return true
		}
		return false
	}

	var cancelled bool
	now := time.Now()
	_ = q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		res, err := exec.ExecContext(ctx, `
		UPDATE off_peak_tasks
		SET status = 'cancelled', claim_running = 0, claimed_at_ms = NULL,
		    finished_at_ms = ?, updated_at_ms = ?
		WHERE id = ? AND status IN ('queued', 'paused')
		`, now.UnixMilli(), now.UnixMilli(), id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		cancelled = n > 0
		return nil
	})
	return cancelled
}

// TogglePause 暂停或恢复排队中的闲时任务（queued <-> paused）。
func (q *OffPeakQueue) TogglePause(id string) (OffPeakStatus, error) {
	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, t := range q.tasks {
			if t.ID != id {
				continue
			}
			switch t.Status {
			case OffPeakQueued:
				t.Status = OffPeakPaused
			case OffPeakPaused:
				t.Status = OffPeakQueued
			default:
				return "", fmt.Errorf("%w: cannot pause/resume %s off-peak task", ErrInvalidLifecycle, t.Status)
			}
			t.UpdatedAt = time.Now()
			return t.Status, nil
		}
		return "", fmt.Errorf("off-peak task %q not found", id)
	}

	var nextStatus OffPeakStatus
	nowMs := time.Now().UnixMilli()
	err := q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		var curStatus string
		err := exec.QueryRowContext(ctx, `SELECT status FROM off_peak_tasks WHERE id = ?`, id).Scan(&curStatus)
		if err == sql.ErrNoRows {
			return fmt.Errorf("off-peak task %q not found", id)
		}
		if err != nil {
			return err
		}
		switch OffPeakStatus(curStatus) {
		case OffPeakQueued:
			nextStatus = OffPeakPaused
		case OffPeakPaused:
			nextStatus = OffPeakQueued
		default:
			return fmt.Errorf("%w: cannot pause/resume %s off-peak task", ErrInvalidLifecycle, curStatus)
		}
		_, err = exec.ExecContext(ctx, `UPDATE off_peak_tasks SET status = ?, updated_at_ms = ? WHERE id = ?`,
			string(nextStatus), nowMs, id)
		return err
	})
	return nextStatus, err
}

// Delete 删除已结束或已取消的闲时任务记录。
func (q *OffPeakQueue) Delete(id string) error {
	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		for i, t := range q.tasks {
			if t.ID == id {
				if t.Status == OffPeakRunning {
					return fmt.Errorf("cannot delete running off-peak task")
				}
				q.tasks = append(q.tasks[:i], q.tasks[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("off-peak task %q not found", id)
	}
	return q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		res, err := exec.ExecContext(ctx, `DELETE FROM off_peak_tasks WHERE id = ? AND status <> 'running'`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("off-peak task %q not found or still running", id)
		}
		return nil
	})
}

// ClaimNext 原子认领队首可调度的闲时任务（claim_running 0->1，同时回收超期僵尸认领）。
func (q *OffPeakQueue) ClaimNext(now time.Time) (*OffPeakTask, error) {
	nowMs := now.UnixMilli()
	staleMs := now.Add(-DefaultClaimStale).UnixMilli()

	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, t := range q.tasks {
			if t.Status == OffPeakQueued && (t.RetryAt == nil || !t.RetryAt.After(now)) {
				t.Status = OffPeakRunning
				t.ClaimRunning = true
				v := now
				t.ClaimedAt = &v
				if t.StartedAt == nil {
					t.StartedAt = &v
				}
				t.UpdatedAt = now
				return t.Clone(), nil
			}
		}
		return nil, nil
	}

	var claimed *OffPeakTask
	err := q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		// 回收认领超时僵尸锁。
		if _, err := exec.ExecContext(ctx, `
		UPDATE off_peak_tasks
		SET claim_running = 0, claimed_at_ms = NULL,
		    status = CASE WHEN status = 'running' THEN 'queued' ELSE status END
		WHERE claim_running = 1 AND claimed_at_ms IS NOT NULL AND claimed_at_ms <= ?
		`, staleMs); err != nil {
			return err
		}

		// 若已有正在运行的闲时任务，单并发串行消费，不抢占系统资源。
		var activeRunning int
		if err := exec.QueryRowContext(ctx, `SELECT COUNT(*) FROM off_peak_tasks WHERE status = 'running'`).Scan(&activeRunning); err != nil {
			return err
		}
		if activeRunning > 0 {
			return nil
		}

		row := exec.QueryRowContext(ctx, offPeakSelectSQL+`
		WHERE status = 'queued' AND claim_running = 0
		  AND (retry_at_ms IS NULL OR retry_at_ms <= ?)
		ORDER BY created_at_ms ASC
		LIMIT 1
		`, nowMs)
		item, err := scanOffPeakRow(row)
		if err == sql.ErrNoRows || item == nil {
			return nil
		}
		if err != nil {
			return err
		}

		res, err := exec.ExecContext(ctx, `
		UPDATE off_peak_tasks
		SET status = 'running', claim_running = 1, claimed_at_ms = ?,
		    started_at_ms = COALESCE(started_at_ms, ?), updated_at_ms = ?
		WHERE id = ? AND status = 'queued' AND claim_running = 0
		`, nowMs, nowMs, nowMs, item.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			item.Status = OffPeakRunning
			item.ClaimRunning = true
			t := now
			item.ClaimedAt = &t
			if item.StartedAt == nil {
				item.StartedAt = &t
			}
			item.UpdatedAt = now
			claimed = item
		}
		return nil
	})
	return claimed, err
}

// MarkCompleted 结算闲时任务成功终态。
func (q *OffPeakQueue) MarkCompleted(id, sessionID, output string, now time.Time) (*OffPeakTask, error) {
	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, t := range q.tasks {
			if t.ID == id {
				t.Status = OffPeakCompleted
				t.ClaimRunning = false
				t.ClaimedAt = nil
				if sessionID != "" {
					t.SessionID = sessionID
				}
				t.Output = output
				t.Error = ""
				v := now
				t.FinishedAt = &v
				t.UpdatedAt = now
				return t.Clone(), nil
			}
		}
		return nil, fmt.Errorf("off-peak task %q not found", id)
	}

	var updated *OffPeakTask
	nowMs := now.UnixMilli()
	err := q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		_, err := exec.ExecContext(ctx, `
		UPDATE off_peak_tasks
		SET status = 'completed', claim_running = 0, claimed_at_ms = NULL,
		    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
		    output = ?, error = '', finished_at_ms = ?, updated_at_ms = ?
		WHERE id = ? AND status NOT IN ('completed', 'failed', 'cancelled')
		`, sessionID, sessionID, output, nowMs, nowMs, id)
		if err != nil {
			return err
		}
		row := exec.QueryRowContext(ctx, offPeakSelectSQL+` WHERE id = ?`, id)
		item, err := scanOffPeakRow(row)
		if err == nil {
			updated = item
		}
		return err
	})
	return updated, err
}

// MarkFailed 结算闲时任务失败：transient 且未达重试上限时退避重排队；否则终态 failed。
func (q *OffPeakQueue) MarkFailed(id, sessionID, errMsg string, permanent bool, now time.Time) (*OffPeakTask, error) {
	if q.store == nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, t := range q.tasks {
			if t.ID == id {
				t.AttemptCount++
				if sessionID != "" {
					t.SessionID = sessionID
				}
				t.ClaimRunning = false
				t.ClaimedAt = nil
				t.Error = errMsg
				t.UpdatedAt = now
				if permanent || t.AttemptCount >= offPeakMaxAttempts {
					t.Status = OffPeakFailed
					v := now
					t.FinishedAt = &v
				} else {
					t.Status = OffPeakQueued
					retry := now.Add(ComputeBackoff(t.AttemptCount))
					t.RetryAt = &retry
				}
				return t.Clone(), nil
			}
		}
		return nil, fmt.Errorf("off-peak task %q not found", id)
	}

	var updated *OffPeakTask
	nowMs := now.UnixMilli()
	err := q.store.runImmediateTx(func(ctx context.Context, exec sqlExecer) error {
		row := exec.QueryRowContext(ctx, offPeakSelectSQL+` WHERE id = ?`, id)
		cur, err := scanOffPeakRow(row)
		if err != nil {
			return err
		}
		if cur.Status == OffPeakCompleted || cur.Status == OffPeakFailed || cur.Status == OffPeakCancelled {
			updated = cur
			return nil
		}
		attempts := cur.AttemptCount + 1
		if permanent || attempts >= offPeakMaxAttempts {
			_, err = exec.ExecContext(ctx, `
			UPDATE off_peak_tasks
			SET status = 'failed', claim_running = 0, claimed_at_ms = NULL,
			    attempt_count = ?, retry_at_ms = NULL,
			    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
			    error = ?, finished_at_ms = ?, updated_at_ms = ?
			WHERE id = ?
			`, attempts, sessionID, sessionID, errMsg, nowMs, nowMs, id)
		} else {
			retryMs := now.Add(ComputeBackoff(attempts)).UnixMilli()
			_, err = exec.ExecContext(ctx, `
			UPDATE off_peak_tasks
			SET status = 'queued', claim_running = 0, claimed_at_ms = NULL,
			    attempt_count = ?, retry_at_ms = ?,
			    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
			    error = ?, updated_at_ms = ?
			WHERE id = ?
			`, attempts, retryMs, sessionID, sessionID, errMsg, nowMs, id)
		}
		if err != nil {
			return err
		}
		row2 := exec.QueryRowContext(ctx, offPeakSelectSQL+` WHERE id = ?`, id)
		item, err := scanOffPeakRow(row2)
		if err == nil {
			updated = item
		}
		return err
	})
	return updated, err
}

// RunNext 消费队首就绪的闲时任务（兼容单测与手动消费）。
func (q *OffPeakQueue) RunNext(ctx context.Context, runner func(ctx context.Context, prompt string) (string, error)) (*OffPeakTask, error) {
	return q.RunNextTask(ctx, func(ctx context.Context, task *OffPeakTask) (string, string, error) {
		out, err := runner(ctx, task.Prompt)
		return task.SessionID, out, err
	})
}

// RunNextTask 消费队首就绪闲时任务并接收完整任务快照（含 WorkspacePath/OriginSessionID/PermissionMode/ModelSelection）。
func (q *OffPeakQueue) RunNextTask(ctx context.Context, runner func(ctx context.Context, task *OffPeakTask) (sessionID, output string, err error)) (*OffPeakTask, error) {
	if runner == nil {
		return nil, fmt.Errorf("off-peak runner is nil")
	}
	target, err := q.ClaimNext(time.Now())
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, nil
	}

	sessionID, out, runErr := runner(ctx, target)
	now := time.Now()
	if runErr != nil {
		permanent := !IsRetryableDispatchError(runErr)
		updated, _ := q.MarkFailed(target.ID, sessionID, runErr.Error(), permanent, now)
		if updated == nil {
			updated = target
		}
		return updated, runErr
	}
	updated, err := q.MarkCompleted(target.ID, sessionID, out, now)
	if err != nil {
		return target, err
	}
	return updated, nil
}

// IsRetryableDispatchError 判断是否属于可退避重试的瞬时派发故障。
func IsRetryableDispatchError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "busy") ||
		strings.Contains(msg, "not ready") ||
		strings.Contains(msg, "temporarily") ||
		strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "429")
}

func normalizeOffPeakPermission(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "yolo", "guarded", "build", "edit":
		return strings.ToLower(strings.TrimSpace(mode))
	case "plan":
		return "build"
	default:
		// 禁止空权限隐式提权为 yolo；默认走安全确认档位 build。
		return "build"
	}
}

func generateOffPeakID() string {
	return fmt.Sprintf("offpeak_%s", randomHex(6))
}

const offPeakSelectSQL = `
SELECT id, title, prompt, permission_mode, model_selection_json,
       workspace_path, project_id, origin_session_id, session_id, status,
       claim_running, claimed_at_ms, attempt_count, retry_at_ms,
       output, error, created_at_ms, started_at_ms, finished_at_ms, updated_at_ms
FROM off_peak_tasks`

func scanOffPeakRow(s rowScanner) (*OffPeakTask, error) {
	var (
		t          OffPeakTask
		modelJSON  sql.NullString
		statusStr  string
		claimInt   int
		claimedMs  sql.NullInt64
		retryMs    sql.NullInt64
		createdMs  int64
		startedMs  sql.NullInt64
		finishedMs sql.NullInt64
		updatedMs  int64
	)
	err := s.Scan(
		&t.ID, &t.Title, &t.Prompt, &t.PermissionMode, &modelJSON,
		&t.WorkspacePath, &t.ProjectID, &t.OriginSessionID, &t.SessionID, &statusStr,
		&claimInt, &claimedMs, &t.AttemptCount, &retryMs,
		&t.Output, &t.Error, &createdMs, &startedMs, &finishedMs, &updatedMs,
	)
	if err != nil {
		return nil, err
	}
	t.Status = OffPeakStatus(statusStr)
	t.ClaimRunning = claimInt == 1
	if modelJSON.Valid && modelJSON.String != "" {
		var m ModelSelection
		if json.Unmarshal([]byte(modelJSON.String), &m) == nil && m.IsValid() {
			t.ModelSelection = &m
		}
	}
	if claimedMs.Valid && claimedMs.Int64 > 0 {
		v := time.UnixMilli(claimedMs.Int64)
		t.ClaimedAt = &v
	}
	if retryMs.Valid && retryMs.Int64 > 0 {
		v := time.UnixMilli(retryMs.Int64)
		t.RetryAt = &v
	}
	if createdMs > 0 {
		t.CreatedAt = time.UnixMilli(createdMs)
	}
	if startedMs.Valid && startedMs.Int64 > 0 {
		v := time.UnixMilli(startedMs.Int64)
		t.StartedAt = &v
	}
	if finishedMs.Valid && finishedMs.Int64 > 0 {
		v := time.UnixMilli(finishedMs.Int64)
		t.FinishedAt = &v
	}
	if updatedMs > 0 {
		t.UpdatedAt = time.UnixMilli(updatedMs)
	}
	return &t, nil
}

func insertOffPeakExec(ctx context.Context, exec sqlExecer, t *OffPeakTask) error {
	var modelJSON sql.NullString
	if t.ModelSelection != nil && t.ModelSelection.IsValid() {
		if b, err := json.Marshal(t.ModelSelection); err == nil {
			modelJSON = sql.NullString{String: string(b), Valid: true}
		}
	}
	var claimedMs, retryMs, startedMs, finishedMs sql.NullInt64
	if t.ClaimedAt != nil && !t.ClaimedAt.IsZero() {
		claimedMs = sql.NullInt64{Int64: t.ClaimedAt.UnixMilli(), Valid: true}
	}
	if t.RetryAt != nil && !t.RetryAt.IsZero() {
		retryMs = sql.NullInt64{Int64: t.RetryAt.UnixMilli(), Valid: true}
	}
	if t.StartedAt != nil && !t.StartedAt.IsZero() {
		startedMs = sql.NullInt64{Int64: t.StartedAt.UnixMilli(), Valid: true}
	}
	if t.FinishedAt != nil && !t.FinishedAt.IsZero() {
		finishedMs = sql.NullInt64{Int64: t.FinishedAt.UnixMilli(), Valid: true}
	}
	_, err := exec.ExecContext(ctx, `
	INSERT INTO off_peak_tasks (
		id, title, prompt, permission_mode, model_selection_json,
		workspace_path, project_id, origin_session_id, session_id, status,
		claim_running, claimed_at_ms, attempt_count, retry_at_ms,
		output, error, created_at_ms, started_at_ms, finished_at_ms, updated_at_ms
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		t.ID, t.Title, t.Prompt, t.PermissionMode, modelJSON,
		t.WorkspacePath, t.ProjectID, t.OriginSessionID, t.SessionID, string(t.Status),
		boolInt(t.ClaimRunning), claimedMs, t.AttemptCount, retryMs,
		t.Output, t.Error, t.CreatedAt.UnixMilli(), startedMs, finishedMs, t.UpdatedAt.UnixMilli(),
	)
	return err
}

// OffPeakCreateTool 闲时任务创建工具（按工作区作用域，权限与模型由宿主注入，模型不可传 permission_mode）。
type OffPeakCreateTool struct {
	queue          *OffPeakQueue
	workspacePath  string
	contextCapture *ToolContextProviders
}

// NewOffPeakCreateTool 创建 OffPeakCreate 工具。
func NewOffPeakCreateTool(queue *OffPeakQueue, providers ...*ToolContextProviders) *OffPeakCreateTool {
	var cap *ToolContextProviders
	if len(providers) > 0 {
		cap = providers[0]
	}
	return &OffPeakCreateTool{queue: queue, contextCapture: cap}
}

// CloneWithRoot 实现 tools.WorkspaceCloner，绑定本轮工作区根目录。
func (t *OffPeakCreateTool) CloneWithRoot(root string) any {
	cp := *t
	cp.workspacePath = NormalizeWorkspacePath(root)
	return &cp
}

func (t *OffPeakCreateTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "OffPeakCreate",
		Category:     "计划自动化",
		DisplayTitle: "OffPeakCreate",
		Icon:         "moon",
		Description:  "创建一键闲时/低峰计算任务。在后台空闲时自动排队异步执行，适合耗时较长的重构、测试或分析工作。",
		ReadOnly:     false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"title": map[string]interface{}{
					"type":        "string",
					"description": "简短的任务标题 (如 '重构 utils 目录')",
				},
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "闲时执行时需要的完整详细指令",
				},
			},
			"required":             []string{"title", "prompt"},
			"additionalProperties": false,
		},
	}
}

// OffPeakCreateInput 模型调用 OffPeakCreate 的入参契约（不包含权限与来源字段）。
type OffPeakCreateInput struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

func (t *OffPeakCreateTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if tools.OffPeakIDFromContext(ctx) != "" {
		return "", fmt.Errorf("%w: OffPeakCreate is not allowed inside an off-peak execution turn", ErrRecursionDenied)
	}
	// 拒绝模型试图注入 permission_mode / origin_session_id 等越权字段。
	var rawMap map[string]json.RawMessage
	if len(rawInput) > 0 && json.Unmarshal(rawInput, &rawMap) == nil {
		if _, hasPerm := rawMap["permission_mode"]; hasPerm {
			return "", fmt.Errorf("permission_mode cannot be specified by the model")
		}
		if _, hasPermCamel := rawMap["permissionMode"]; hasPermCamel {
			return "", fmt.Errorf("permissionMode cannot be specified by the model")
		}
	}

	var input OffPeakCreateInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid OffPeakCreate input: %w", err)
	}
	if strings.TrimSpace(input.Prompt) == "" {
		return "", fmt.Errorf("prompt cannot be empty")
	}

	sessionID := tools.SessionFromContext(ctx)
	ws := t.workspacePath
	permMode := ""
	var modelSel *ModelSelection
	if t.contextCapture != nil {
		if ws == "" && t.contextCapture.DefaultWorkspace != nil {
			ws = t.contextCapture.DefaultWorkspace()
		}
		if t.contextCapture.PermissionForSession != nil {
			permMode = t.contextCapture.PermissionForSession(sessionID, ws)
		}
		if t.contextCapture.ModelForSession != nil {
			modelSel = t.contextCapture.ModelForSession(sessionID, ws)
		}
	}

	task, pos, err := t.queue.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title:           input.Title,
		Prompt:          input.Prompt,
		PermissionMode:  permMode,
		ModelSelection:  modelSel,
		WorkspacePath:   ws,
		OriginSessionID: sessionID,
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("OffPeak task [%s] %q successfully queued (Queue Position: #%d).\nWill run unattended when compute is idle.",
		task.ID, task.Title, pos), nil
}

// OffPeakListTool 闲时任务查看工具（按工作区作用域过滤）。
type OffPeakListTool struct {
	queue         *OffPeakQueue
	workspacePath string
}

func NewOffPeakListTool(queue *OffPeakQueue) *OffPeakListTool {
	return &OffPeakListTool{queue: queue}
}

// CloneWithRoot 实现 tools.WorkspaceCloner。
func (t *OffPeakListTool) CloneWithRoot(root string) any {
	cp := *t
	cp.workspacePath = NormalizeWorkspacePath(root)
	return &cp
}

func (t *OffPeakListTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "OffPeakList",
		Category:       "计划自动化",
		DisplayTitle:   "OffPeakList",
		Icon:           "list-ordered",
		Description:    "查看当前工作空间所有已排队、正在执行或已完成的闲时计算任务。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
	}
}

func (t *OffPeakListTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	list := t.queue.ListByWorkspace(t.workspacePath)
	if len(list) == 0 {
		return "No off-peak tasks in queue.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Off-Peak Tasks (%d):\n", len(list)))
	for idx, item := range list {
		sb.WriteString(fmt.Sprintf("#%d [%s] %q | Mode: %s | Status: %s\n",
			idx+1, item.ID, item.Title, item.PermissionMode, item.Status))
	}

	return strings.TrimRight(sb.String(), "\n"), nil
}
