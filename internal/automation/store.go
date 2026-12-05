package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"liyp.cc/cofellow/internal/sqliteutil"
)

// Store 是基于 SQLite (~/.cofellow/db.sqlite) 的自动化任务权威存储。
// 所有读写与状态流转均以事务数据库为唯一真源；旧版 automations.json 仅做一次性幂等导入。
type Store struct {
	mu       sync.Mutex
	filePath string
	dbPath   string
	db       *sql.DB
}

// NewStore 初始化或打开自动化任务 SQLite 存储（共享同目录下的 db.sqlite）。
func NewStore(filePath string) (*Store, error) {
	dir := filepath.Dir(filePath)
	dbPath := filepath.Join(dir, "db.sqlite")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create automation db dir: %w", err)
	}

	db, err := sql.Open("sqlite", sqliteutil.DSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open automation sqlite: %w", err)
	}
	// 单连接池配合外部 busy_timeout：同进程内避免连接竞争锁，跨进程由 WAL + busy_timeout 串行化。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{
		filePath: filePath,
		dbPath:   dbPath,
		db:       db,
	}
	if err := s.initDB(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// DB 返回底层数据库连接，供同库协作模块（如归档联动、闲时队列）复用。
func (s *Store) DB() *sql.DB {
	return s.db
}

// DBPath 返回 SQLite 数据库文件路径。
func (s *Store) DBPath() string {
	return s.dbPath
}

// Close 关闭底层数据库连接。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}

// sqlExecer 统一 *sql.DB / *sql.Conn 查询与执行接口，让 BEGIN IMMEDIATE 事务可直接复用查询助手。
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) runImmediateTx(fn func(ctx context.Context, q sqlExecer) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return fmt.Errorf("automation store is closed")
	}
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire sqlite conn: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin immediate tx: %w", err)
	}
	if err := fn(ctx, conn); err != nil {
		_, _ = conn.ExecContext(ctx, "ROLLBACK")
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		_, _ = conn.ExecContext(ctx, "ROLLBACK")
		return fmt.Errorf("commit immediate tx: %w", err)
	}
	return nil
}

func (s *Store) initDB() error {
	schema := `
	CREATE TABLE IF NOT EXISTS automations (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		prompt TEXT NOT NULL,
		recurring INTEGER NOT NULL DEFAULT 0,
		delay_minutes INTEGER NOT NULL DEFAULT 0,
		interval_minutes INTEGER NOT NULL DEFAULT 0,
		cron_expr TEXT NOT NULL DEFAULT '',
		schedule_rule_json TEXT,
		max_runs INTEGER NOT NULL DEFAULT 0,
		end_at_ms INTEGER,
		run_count INTEGER NOT NULL DEFAULT 0,
		scheduled_run_count INTEGER NOT NULL DEFAULT 0,
		enabled INTEGER NOT NULL DEFAULT 1,
		status TEXT NOT NULL DEFAULT 'active',
		next_run_at_ms INTEGER,
		last_run_at_ms INTEGER,
		running INTEGER NOT NULL DEFAULT 0,
		claimed_at_ms INTEGER,
		dispatch_status TEXT NOT NULL DEFAULT 'idle',
		dispatch_attempts INTEGER NOT NULL DEFAULT 0,
		retry_at_ms INTEGER,
		last_output TEXT NOT NULL DEFAULT '',
		last_error TEXT NOT NULL DEFAULT '',
		permission_mode TEXT NOT NULL DEFAULT '',
		model_selection_json TEXT,
		workspace_path TEXT NOT NULL DEFAULT '',
		project_id TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		origin_session_id TEXT NOT NULL DEFAULT '',
		execution_scope TEXT NOT NULL DEFAULT '',
		template TEXT NOT NULL DEFAULT '',
		timeout_minutes INTEGER NOT NULL DEFAULT 0,
		payload_json TEXT NOT NULL DEFAULT '{}',
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		created_at_ms INTEGER NOT NULL DEFAULT 0,
		updated_at_ms INTEGER NOT NULL DEFAULT 0
	);

	CREATE TABLE IF NOT EXISTS automation_runs (
		run_id TEXT PRIMARY KEY,
		automation_id TEXT NOT NULL,
		workspace_path TEXT NOT NULL DEFAULT '',
		scheduled_at_ms INTEGER,
		trigger TEXT NOT NULL DEFAULT 'schedule',
		model_selection_json TEXT,
		dispatch_status TEXT NOT NULL DEFAULT 'claimed',
		outcome TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		output TEXT NOT NULL DEFAULT '',
		error TEXT NOT NULL DEFAULT '',
		attempts INTEGER NOT NULL DEFAULT 0,
		created_at_ms INTEGER NOT NULL,
		updated_at_ms INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_automation_runs_by_auto ON automation_runs(automation_id, created_at_ms DESC);

	CREATE TABLE IF NOT EXISTS scheduler_owner (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		owner_id TEXT NOT NULL,
		lease_until_ms INTEGER NOT NULL,
		version INTEGER NOT NULL DEFAULT 1,
		updated_at_ms INTEGER NOT NULL
	);

	CREATE TABLE IF NOT EXISTS off_peak_tasks (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		prompt TEXT NOT NULL,
		permission_mode TEXT NOT NULL DEFAULT '',
		model_selection_json TEXT,
		workspace_path TEXT NOT NULL DEFAULT '',
		project_id TEXT NOT NULL DEFAULT '',
		origin_session_id TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'queued',
		claim_running INTEGER NOT NULL DEFAULT 0,
		claimed_at_ms INTEGER,
		attempt_count INTEGER NOT NULL DEFAULT 0,
		retry_at_ms INTEGER,
		output TEXT NOT NULL DEFAULT '',
		error TEXT NOT NULL DEFAULT '',
		created_at_ms INTEGER NOT NULL,
		started_at_ms INTEGER,
		finished_at_ms INTEGER,
		updated_at_ms INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_off_peak_pick ON off_peak_tasks(status, created_at_ms ASC);

	CREATE TABLE IF NOT EXISTS storage_migrations (
		id TEXT PRIMARY KEY,
		applied_at TIMESTAMP NOT NULL
	);
	`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("init automation schema: %w", err)
	}

	// 兼容已有旧版 automations 表（仅含 9 列）：幂等补充新列后再建索引。
	alterCols := []string{
		"ALTER TABLE automations ADD COLUMN delay_minutes INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN interval_minutes INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN schedule_rule_json TEXT",
		"ALTER TABLE automations ADD COLUMN max_runs INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN end_at_ms INTEGER",
		"ALTER TABLE automations ADD COLUMN run_count INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN scheduled_run_count INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1",
		"ALTER TABLE automations ADD COLUMN next_run_at_ms INTEGER",
		"ALTER TABLE automations ADD COLUMN last_run_at_ms INTEGER",
		"ALTER TABLE automations ADD COLUMN running INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN claimed_at_ms INTEGER",
		"ALTER TABLE automations ADD COLUMN dispatch_status TEXT NOT NULL DEFAULT 'idle'",
		"ALTER TABLE automations ADD COLUMN dispatch_attempts INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN retry_at_ms INTEGER",
		"ALTER TABLE automations ADD COLUMN last_output TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN last_error TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN permission_mode TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN model_selection_json TEXT",
		"ALTER TABLE automations ADD COLUMN workspace_path TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN project_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN session_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN origin_session_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN execution_scope TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN template TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN timeout_minutes INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE off_peak_tasks ADD COLUMN project_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE automations ADD COLUMN created_at_ms INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE automations ADD COLUMN updated_at_ms INTEGER NOT NULL DEFAULT 0",
	}
	for _, stmt := range alterCols {
		_, _ = s.db.Exec(stmt)
	}

	indexes := []string{
		"CREATE INDEX IF NOT EXISTS idx_automations_due ON automations(enabled, next_run_at_ms)",
		"CREATE INDEX IF NOT EXISTS idx_automations_retry ON automations(enabled, retry_at_ms)",
		"CREATE INDEX IF NOT EXISTS idx_automations_workspace ON automations(workspace_path)",
	}
	for _, idx := range indexes {
		if _, err := s.db.Exec(idx); err != nil {
			return fmt.Errorf("create automation index: %w", err)
		}
	}

	if err := s.backfillLegacyRows(); err != nil {
		return fmt.Errorf("backfill legacy automations: %w", err)
	}
	if err := s.importLegacyJSONOnce(); err != nil {
		return fmt.Errorf("import legacy automations.json: %w", err)
	}
	return nil
}

// backfillLegacyRows 把旧版只写 payload_json 的 SQLite 行同步展开到结构化列。
func (s *Store) backfillLegacyRows() error {
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		rows, err := q.QueryContext(ctx, `SELECT id, payload_json FROM automations WHERE created_at_ms = 0`)
		if err != nil {
			return err
		}
		type legacyRow struct {
			id      string
			payload string
		}
		var todo []legacyRow
		for rows.Next() {
			var r legacyRow
			if err := rows.Scan(&r.id, &r.payload); err == nil {
				todo = append(todo, r)
			}
		}
		rows.Close()

		for _, item := range todo {
			var a Automation
			if err := json.Unmarshal([]byte(item.payload), &a); err != nil || a.ID == "" {
				continue
			}
			a.Enabled = a.Status == StatusActive
			if a.CreatedAt.IsZero() {
				a.CreatedAt = time.Now()
			}
			if a.UpdatedAt.IsZero() {
				a.UpdatedAt = a.CreatedAt
			}
			if a.DispatchStatus == "" {
				a.DispatchStatus = DispatchIdle
			}
			a.WorkspacePath = NormalizeWorkspacePath(a.WorkspacePath)
			if err := upsertAutomationExec(ctx, q, &a); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) importLegacyJSONOnce() error {
	var done int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM storage_migrations WHERE id = 'automations_json_imported'`).Scan(&done)
	if done > 0 {
		return nil
	}
	data, err := os.ReadFile(s.filePath)
	if err == nil && len(data) > 0 {
		var list []*Automation
		if json.Unmarshal(data, &list) == nil && len(list) > 0 {
			_ = s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
				var count int
				if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM automations`).Scan(&count); err != nil {
					return err
				}
				if count == 0 {
					for _, a := range list {
						if a == nil || a.ID == "" {
							continue
						}
						if a.Status == "" {
							a.Status = StatusActive
						}
						a.Enabled = a.Status == StatusActive
						if a.DispatchStatus == "" {
							a.DispatchStatus = DispatchIdle
						}
						if a.CreatedAt.IsZero() {
							a.CreatedAt = time.Now()
						}
						if a.UpdatedAt.IsZero() {
							a.UpdatedAt = a.CreatedAt
						}
						a.WorkspacePath = NormalizeWorkspacePath(a.WorkspacePath)
						if err := upsertAutomationExec(ctx, q, a); err != nil {
							return err
						}
					}
				}
				return nil
			})
		}
	}
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO storage_migrations (id, applied_at) VALUES ('automations_json_imported', ?)`, time.Now())
	return nil
}

// NormalizeWorkspacePath 统一规范化工作区路径，保证不同写法（"."、尾斜杠）命中同一作用域。
func NormalizeWorkspacePath(ws string) string {
	trimmed := strings.TrimSpace(ws)
	if trimmed == "" {
		return ""
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(trimmed)
}

func normalizeAutomationForWrite(a *Automation) *Automation {
	cp := a.Clone()
	now := time.Now()
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = now
	}
	if cp.Status == "" {
		cp.Status = StatusActive
	}
	cp.Enabled = cp.Status == StatusActive
	if cp.DispatchStatus == "" {
		cp.DispatchStatus = DispatchIdle
	}
	cp.WorkspacePath = NormalizeWorkspacePath(cp.WorkspacePath)
	return cp
}

// Add 直接写入一条任务记录（不做 20 条上限拦截，主要供底层存储测试与迁移用；业务创建走 CreateWithLimit）。
func (s *Store) Add(a *Automation) error {
	if a == nil || strings.TrimSpace(a.ID) == "" {
		return fmt.Errorf("automation ID cannot be empty")
	}
	cp := normalizeAutomationForWrite(a)
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		return upsertAutomationExec(ctx, q, cp)
	})
}

// CreateWithLimit 在 BEGIN IMMEDIATE 写事务内校验 20 条全生命周期全局上限后原子落库。
func (s *Store) CreateWithLimit(a *Automation) error {
	if a == nil || strings.TrimSpace(a.ID) == "" {
		return fmt.Errorf("automation ID cannot be empty")
	}
	cp := normalizeAutomationForWrite(a)
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		var total int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM automations`).Scan(&total); err != nil {
			return err
		}
		if total >= AutomationCreateLimit {
			return ErrAutomationCreateLimit
		}
		return upsertAutomationExec(ctx, q, cp)
	})
}

// Get 按 ID 读取任务快照（跨工作区；管理端使用）。
func (s *Store) Get(id string) (*Automation, bool) {
	return s.GetInWorkspace(id, "")
}

// GetInWorkspace 按 ID 读取任务快照；workspacePath 非空时强制校验工作区归属。
func (s *Store) GetInWorkspace(id, workspacePath string) (*Automation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil || id == "" {
		return nil, false
	}
	a, err := getAutomationRow(context.Background(), s.db, id, NormalizeWorkspacePath(workspacePath))
	if err != nil || a == nil {
		return nil, false
	}
	return a, true
}

// Update 更新任务快照至 SQLite。
func (s *Store) Update(a *Automation) error {
	if a == nil || strings.TrimSpace(a.ID) == "" {
		return fmt.Errorf("automation ID cannot be empty")
	}
	cp := normalizeAutomationForWrite(a)
	cp.UpdatedAt = time.Now()
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		return upsertAutomationExec(ctx, q, cp)
	})
}

// Delete 删除指定任务（跨工作区；管理端使用）。
func (s *Store) Delete(id string) error {
	return s.DeleteInWorkspace(id, "")
}

// DeleteInWorkspace 删除任务；workspacePath 非空时只允许删所属工作区任务。
func (s *Store) DeleteInWorkspace(id, workspacePath string) error {
	scope := NormalizeWorkspacePath(workspacePath)
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		res, err := q.ExecContext(ctx,
			`DELETE FROM automations WHERE id = ? AND (? = '' OR workspace_path = ?)`,
			id, scope, scope,
		)
		if err != nil {
			return err
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			return fmt.Errorf("%w: %q", ErrAutomationNotFound, id)
		}
		_, _ = q.ExecContext(ctx, `DELETE FROM automation_runs WHERE automation_id = ?`, id)
		return nil
	})
}

// List 返回全部工作区的任务列表（按创建时间升序）。
func (s *Store) List() []*Automation {
	return s.ListByWorkspace("")
}

// ListByWorkspace 按工作区筛选任务（空串返回全部工作区）。
func (s *Store) ListByWorkspace(workspacePath string) []*Automation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	scope := NormalizeWorkspacePath(workspacePath)
	rows, err := s.db.Query(automationSelectSQL+` WHERE (? = '' OR workspace_path = ?) ORDER BY created_at_ms ASC, created_at ASC`, scope, scope)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var list []*Automation
	for rows.Next() {
		a, err := scanAutomationRow(rows)
		if err == nil && a != nil {
			list = append(list, a)
		}
	}
	return list
}

// ListByOriginSession 返回某个会话创建的定时任务（含其它工作区）。
//
// 助手创建跨项目任务后，CronList 只在当前工作区找会「看不见」它；
// 这个查询让创建者至少能读到自己的任务（更新/删除仍按工作区授权）。
func (s *Store) ListByOriginSession(sessionID string) []*Automation {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	all := s.List()
	out := make([]*Automation, 0, len(all))
	for _, a := range all {
		if a != nil && a.OriginSessionID == sessionID {
			out = append(out, a)
		}
	}
	return out
}

// TryAcquireOrRenewLease 使用 SQLite 租约保证同一数据目录只有一个进程运行调度循环。
func (s *Store) TryAcquireOrRenewLease(ownerID string, now time.Time, ttl time.Duration) (bool, error) {
	if ownerID == "" {
		return false, fmt.Errorf("ownerID cannot be empty")
	}
	nowMs := now.UnixMilli()
	untilMs := now.Add(ttl).UnixMilli()
	acquired := false
	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		var curOwner string
		var curUntil int64
		var curVer int64
		err := q.QueryRowContext(ctx, `SELECT owner_id, lease_until_ms, version FROM scheduler_owner WHERE id = 1`).
			Scan(&curOwner, &curUntil, &curVer)
		if err == sql.ErrNoRows {
			_, err = q.ExecContext(ctx,
				`INSERT INTO scheduler_owner (id, owner_id, lease_until_ms, version, updated_at_ms) VALUES (1, ?, ?, 1, ?)`,
				ownerID, untilMs, nowMs,
			)
			if err == nil {
				acquired = true
			}
			return err
		}
		if err != nil {
			return err
		}
		if curOwner == ownerID || curUntil <= nowMs {
			res, err := q.ExecContext(ctx,
				`UPDATE scheduler_owner SET owner_id = ?, lease_until_ms = ?, version = version + 1, updated_at_ms = ?
				 WHERE id = 1 AND (owner_id = ? OR lease_until_ms <= ?)`,
				ownerID, untilMs, nowMs, ownerID, nowMs,
			)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				acquired = true
			}
		}
		return nil
	})
	return acquired, err
}

// ReleaseLease 在进程优雅关闭时立即释放租约，让其它在线实例更快接管。
func (s *Store) ReleaseLease(ownerID string) error {
	if ownerID == "" {
		return nil
	}
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `DELETE FROM scheduler_owner WHERE id = 1 AND owner_id = ?`, ownerID)
		return err
	})
}

const automationSelectSQL = `
SELECT
	id, title, prompt, recurring, delay_minutes, interval_minutes, cron_expr,
	schedule_rule_json, max_runs, end_at_ms, run_count, scheduled_run_count,
	enabled, status, next_run_at_ms, last_run_at_ms, running, claimed_at_ms,
	dispatch_status, dispatch_attempts, retry_at_ms, last_output, last_error,
	permission_mode, model_selection_json, workspace_path, project_id,
	session_id, origin_session_id, execution_scope, template, timeout_minutes,
	created_at_ms, updated_at_ms
FROM automations`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAutomationRow(s rowScanner) (*Automation, error) {
	var (
		a           Automation
		recInt      int
		enabledInt  int
		runningInt  int
		ruleJSON    sql.NullString
		endAtMs     sql.NullInt64
		nextRunMs   sql.NullInt64
		lastRunMs   sql.NullInt64
		claimedAtMs sql.NullInt64
		retryAtMs   sql.NullInt64
		modelJSON   sql.NullString
		statusStr   string
		dispatchStr string
		createdAtMs int64
		updatedAtMs int64
	)
	err := s.Scan(
		&a.ID, &a.Title, &a.Prompt, &recInt, &a.DelayMinutes, &a.IntervalMinutes, &a.Cron,
		&ruleJSON, &a.MaxRuns, &endAtMs, &a.RunCount, &a.ScheduledRunCount,
		&enabledInt, &statusStr, &nextRunMs, &lastRunMs, &runningInt, &claimedAtMs,
		&dispatchStr, &a.DispatchAttempts, &retryAtMs, &a.LastOutput, &a.LastError,
		&a.PermissionMode, &modelJSON, &a.WorkspacePath, &a.ProjectID,
		&a.SessionID, &a.OriginSessionID, &a.ExecutionScope, &a.Template,
		&a.TimeoutMinutes, &createdAtMs, &updatedAtMs,
	)
	if err != nil {
		return nil, err
	}
	a.Recurring = recInt == 1
	a.Enabled = enabledInt == 1
	a.Running = runningInt == 1
	a.Status = AutomationStatus(statusStr)
	if a.Status == "" {
		a.Status = StatusActive
	}
	a.DispatchStatus = DispatchStatus(dispatchStr)
	if a.DispatchStatus == "" {
		a.DispatchStatus = DispatchIdle
	}
	if ruleJSON.Valid && ruleJSON.String != "" {
		var r ScheduleRule
		if json.Unmarshal([]byte(ruleJSON.String), &r) == nil {
			a.ScheduleRule = &r
		}
	}
	if modelJSON.Valid && modelJSON.String != "" {
		var m ModelSelection
		if json.Unmarshal([]byte(modelJSON.String), &m) == nil && m.IsValid() {
			a.ModelSelection = &m
		}
	}
	if endAtMs.Valid && endAtMs.Int64 > 0 {
		t := time.UnixMilli(endAtMs.Int64)
		a.EndAt = &t
	}
	if nextRunMs.Valid && nextRunMs.Int64 > 0 {
		a.NextRun = time.UnixMilli(nextRunMs.Int64)
	}
	if lastRunMs.Valid && lastRunMs.Int64 > 0 {
		t := time.UnixMilli(lastRunMs.Int64)
		a.LastRun = &t
	}
	if claimedAtMs.Valid && claimedAtMs.Int64 > 0 {
		t := time.UnixMilli(claimedAtMs.Int64)
		a.ClaimedAt = &t
	}
	if retryAtMs.Valid && retryAtMs.Int64 > 0 {
		t := time.UnixMilli(retryAtMs.Int64)
		a.RetryAt = &t
	}
	if createdAtMs > 0 {
		a.CreatedAt = time.UnixMilli(createdAtMs)
	}
	if updatedAtMs > 0 {
		a.UpdatedAt = time.UnixMilli(updatedAtMs)
	}
	return &a, nil
}

func getAutomationRow(ctx context.Context, q sqlExecer, id, workspaceScope string) (*Automation, error) {
	row := q.QueryRowContext(ctx,
		automationSelectSQL+` WHERE id = ? AND (? = '' OR workspace_path = ?)`,
		id, workspaceScope, workspaceScope,
	)
	a, err := scanAutomationRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return a, err
}

func upsertAutomationExec(ctx context.Context, q sqlExecer, a *Automation) error {
	payloadBytes, err := json.Marshal(a)
	if err != nil {
		return err
	}
	var ruleJSON sql.NullString
	if a.ScheduleRule != nil {
		if b, err := json.Marshal(a.ScheduleRule); err == nil {
			ruleJSON = sql.NullString{String: string(b), Valid: true}
		}
	}
	var modelJSON sql.NullString
	if a.ModelSelection != nil && a.ModelSelection.IsValid() {
		if b, err := json.Marshal(a.ModelSelection); err == nil {
			modelJSON = sql.NullString{String: string(b), Valid: true}
		}
	}
	var endAtMs, nextRunMs, lastRunMs, claimedAtMs, retryAtMs sql.NullInt64
	if a.EndAt != nil && !a.EndAt.IsZero() {
		endAtMs = sql.NullInt64{Int64: a.EndAt.UnixMilli(), Valid: true}
	}
	if !a.NextRun.IsZero() {
		nextRunMs = sql.NullInt64{Int64: a.NextRun.UnixMilli(), Valid: true}
	}
	if a.LastRun != nil && !a.LastRun.IsZero() {
		lastRunMs = sql.NullInt64{Int64: a.LastRun.UnixMilli(), Valid: true}
	}
	if a.ClaimedAt != nil && !a.ClaimedAt.IsZero() {
		claimedAtMs = sql.NullInt64{Int64: a.ClaimedAt.UnixMilli(), Valid: true}
	}
	if a.RetryAt != nil && !a.RetryAt.IsZero() {
		retryAtMs = sql.NullInt64{Int64: a.RetryAt.UnixMilli(), Valid: true}
	}

	recInt := boolInt(a.Recurring)
	enabledInt := boolInt(a.Enabled)
	runningInt := boolInt(a.Running)
	createdMs := a.CreatedAt.UnixMilli()
	updatedMs := a.UpdatedAt.UnixMilli()

	_, err = q.ExecContext(ctx, `
	INSERT INTO automations (
		id, title, prompt, recurring, delay_minutes, interval_minutes, cron_expr,
		schedule_rule_json, max_runs, end_at_ms, run_count, scheduled_run_count,
		enabled, status, next_run_at_ms, last_run_at_ms, running, claimed_at_ms,
		dispatch_status, dispatch_attempts, retry_at_ms, last_output, last_error,
		permission_mode, model_selection_json, workspace_path, project_id,
		session_id, origin_session_id, execution_scope, template, timeout_minutes,
		payload_json, created_at, updated_at, created_at_ms, updated_at_ms
	) VALUES (
		?, ?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?,
		?, ?, ?, ?,
		?, ?,
		?, ?, ?, ?
	)
	ON CONFLICT(id) DO UPDATE SET
		title = excluded.title,
		prompt = excluded.prompt,
		recurring = excluded.recurring,
		delay_minutes = excluded.delay_minutes,
		interval_minutes = excluded.interval_minutes,
		cron_expr = excluded.cron_expr,
		schedule_rule_json = excluded.schedule_rule_json,
		max_runs = excluded.max_runs,
		end_at_ms = excluded.end_at_ms,
		run_count = excluded.run_count,
		scheduled_run_count = excluded.scheduled_run_count,
		enabled = excluded.enabled,
		status = excluded.status,
		next_run_at_ms = excluded.next_run_at_ms,
		last_run_at_ms = excluded.last_run_at_ms,
		running = excluded.running,
		claimed_at_ms = excluded.claimed_at_ms,
		dispatch_status = excluded.dispatch_status,
		dispatch_attempts = excluded.dispatch_attempts,
		retry_at_ms = excluded.retry_at_ms,
		last_output = excluded.last_output,
		last_error = excluded.last_error,
		permission_mode = excluded.permission_mode,
		model_selection_json = excluded.model_selection_json,
		workspace_path = excluded.workspace_path,
		project_id = excluded.project_id,
		session_id = excluded.session_id,
		origin_session_id = excluded.origin_session_id,
		execution_scope = excluded.execution_scope,
		template = excluded.template,
		timeout_minutes = excluded.timeout_minutes,
		payload_json = excluded.payload_json,
		updated_at = excluded.updated_at,
		updated_at_ms = excluded.updated_at_ms
	`,
		a.ID, a.Title, a.Prompt, recInt, a.DelayMinutes, a.IntervalMinutes, a.Cron,
		ruleJSON, a.MaxRuns, endAtMs, a.RunCount, a.ScheduledRunCount,
		enabledInt, string(a.Status), nextRunMs, lastRunMs, runningInt, claimedAtMs,
		string(a.DispatchStatus), a.DispatchAttempts, retryAtMs, a.LastOutput, a.LastError,
		a.PermissionMode, modelJSON, a.WorkspacePath, a.ProjectID,
		a.SessionID, a.OriginSessionID, a.ExecutionScope, a.Template,
		a.TimeoutMinutes, string(payloadBytes),
		a.CreatedAt, a.UpdatedAt, createdMs, updatedMs,
	)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
