package buddy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// task_run.go：委派任务最近一次运行的可读进度（落盘事实）。
//
// 用途：桌面端「伙伴任务」胶囊与任务卡在重启后仍能列出最近任务与终态。
// 边界：这里只存**事实快照**（状态、步数、最后动作、起止时间、摘要/错误）；
// 「是否有轮次正在跑」「是否在等审批」这类实时信号仍以运行时（Seat / 审批表）
// 为准，不落盘——落盘会在异常退出后留下永远亮着的假运行（同 SessionActivity 口径）。

// 任务运行状态取值（与 UI 的进度 fold 共用同一组字符串）。
const (
	TaskRunQueued    = "queued"
	TaskRunRunning   = "running"
	TaskRunAwaiting  = "awaiting"
	TaskRunRetrying  = "retrying"
	TaskRunCompleted = "completed"
	TaskRunFailed    = "failed"
	TaskRunStopped   = "stopped"
)

// TaskRun 是一个委派任务的最近一次运行快照。
type TaskRun struct {
	TaskSessionID string    `json:"taskSessionId"`
	BuddyID       string    `json:"buddyId"`
	Title         string    `json:"title,omitempty"`
	Status        string    `json:"status"`
	Step          int       `json:"step,omitempty"`
	Activity      string    `json:"activity,omitempty"`
	ActivityCode  bool      `json:"activityCode,omitempty"`
	StartedAt     time.Time `json:"startedAt,omitempty"`
	FinishedAt    time.Time `json:"finishedAt,omitempty"`
	Error         string    `json:"error,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt,omitempty"`
}

// Terminal 报告该状态是否已结束（不会再有实时进度）。
func (r *TaskRun) Terminal() bool {
	if r == nil {
		return true
	}
	switch r.Status {
	case TaskRunCompleted, TaskRunFailed, TaskRunStopped:
		return true
	}
	return false
}

func taskTimePtr(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.UnixNano(), Valid: true}
}

// SaveTaskRun 写入/覆盖任务的运行快照（按 task_session_id upsert）。
func (s *Store) SaveTaskRun(ctx context.Context, r *TaskRun) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("buddy store: closed")
	}
	if r == nil || r.TaskSessionID == "" || r.BuddyID == "" {
		return fmt.Errorf("buddy store: task run needs task session and buddy ids")
	}
	updated := r.UpdatedAt
	if updated.IsZero() {
		updated = time.Now()
		r.UpdatedAt = updated
	}
	code := 0
	if r.ActivityCode {
		code = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO buddy_task_runs
		(task_session_id, buddy_id, title, status, step, activity, activity_code,
		 started_at, finished_at, error, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_session_id) DO UPDATE SET
			buddy_id = excluded.buddy_id,
			title = excluded.title,
			status = excluded.status,
			step = excluded.step,
			activity = excluded.activity,
			activity_code = excluded.activity_code,
			started_at = excluded.started_at,
			finished_at = excluded.finished_at,
			error = excluded.error,
			updated_at = excluded.updated_at`,
		r.TaskSessionID, r.BuddyID, r.Title, r.Status, r.Step, r.Activity, code,
		taskTimePtr(r.StartedAt), taskTimePtr(r.FinishedAt), r.Error, updated.UnixNano())
	if err != nil {
		return fmt.Errorf("buddy store: save task run: %w", err)
	}
	return nil
}

const taskRunColumns = `task_session_id, buddy_id, title, status, step, activity, activity_code,
	started_at, finished_at, error, updated_at`

func scanTaskRun(scanner interface{ Scan(...any) error }) (*TaskRun, error) {
	var (
		r          TaskRun
		code       int
		started    sql.NullInt64
		finished   sql.NullInt64
		updatedRaw int64
	)
	if err := scanner.Scan(&r.TaskSessionID, &r.BuddyID, &r.Title, &r.Status, &r.Step,
		&r.Activity, &code, &started, &finished, &r.Error, &updatedRaw); err != nil {
		return nil, err
	}
	r.ActivityCode = code != 0
	if started.Valid {
		r.StartedAt = time.Unix(0, started.Int64)
	}
	if finished.Valid {
		r.FinishedAt = time.Unix(0, finished.Int64)
	}
	if updatedRaw != 0 {
		r.UpdatedAt = time.Unix(0, updatedRaw)
	}
	return &r, nil
}

// TaskRuns 返回某伙伴最近的委派任务运行快照（按更新时间的倒序，最多 limit 条）。
func (s *Store) TaskRuns(ctx context.Context, buddyID string, limit int) ([]*TaskRun, error) {
	if s == nil || s.db == nil || buddyID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskRunColumns+` FROM buddy_task_runs
		WHERE buddy_id = ? ORDER BY updated_at DESC LIMIT ?`, buddyID, limit)
	if err != nil {
		return nil, fmt.Errorf("buddy store: task runs: %w", err)
	}
	defer rows.Close()
	var out []*TaskRun
	for rows.Next() {
		r, err := scanTaskRun(rows)
		if err != nil {
			return nil, fmt.Errorf("buddy store: scan task run: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// TaskRunFor 按任务会话 ID 读取最近一次运行快照。
func (s *Store) TaskRunFor(ctx context.Context, sessionID string) (*TaskRun, error) {
	if s == nil || s.db == nil || sessionID == "" {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRowContext(ctx, `SELECT `+taskRunColumns+` FROM buddy_task_runs
		WHERE task_session_id = ?`, sessionID)
	r, err := scanTaskRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("buddy store: task run: %w", err)
	}
	return r, nil
}

// TaskBuddyID 反查某个会话是否是伙伴的委派任务，并返回所属伙伴 ID。
func (s *Store) TaskBuddyID(ctx context.Context, sessionID string) (string, bool) {
	if s == nil || s.db == nil || sessionID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var buddyID string
	err := s.db.QueryRowContext(ctx, `SELECT buddy_id FROM buddy_session_links
		WHERE session_id = ? AND role = 'delegation' AND archived_at IS NULL LIMIT 1`,
		sessionID).Scan(&buddyID)
	if err != nil || buddyID == "" {
		return "", false
	}
	return buddyID, true
}

// DelegatedTaskIDs 返回某伙伴的全部有效委派任务会话 ID（按建立时间正序）。
func (s *Store) DelegatedTaskIDs(ctx context.Context, buddyID string) ([]string, error) {
	links, err := s.Links(ctx, buddyID, RoleDelegation)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(links))
	for _, l := range links {
		if l != nil && l.SessionID != "" {
			out = append(out, l.SessionID)
		}
	}
	return out, nil
}

// ---- Service 包装层：UI 只持有 *buddy.Service，不直接碰 Store ----

// TaskBuddyID 报告某个会话是否是委派任务，是则返回所属伙伴 ID。
func (s *Service) TaskBuddyID(sessionID string) (string, bool) {
	if s == nil || s.store == nil {
		return "", false
	}
	return s.store.TaskBuddyID(context.Background(), sessionID)
}

// DelegatedTaskIDs 返回某伙伴的委派任务会话 ID 列表。
func (s *Service) DelegatedTaskIDs(ctx context.Context, buddyID string) ([]string, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.DelegatedTaskIDs(ctx, buddyID)
}

// SaveTaskRun 写入任务的最近一次运行进度快照。
func (s *Service) SaveTaskRun(ctx context.Context, r *TaskRun) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("buddy service: unavailable")
	}
	return s.store.SaveTaskRun(ctx, r)
}

// TaskRuns 读取某伙伴最近的委派任务运行快照。
func (s *Service) TaskRuns(ctx context.Context, buddyID string, limit int) ([]*TaskRun, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.TaskRuns(ctx, buddyID, limit)
}
