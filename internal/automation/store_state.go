package automation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ClaimedManualRun 表示被认领待执行的手动触发 run 与所属任务快照。
type ClaimedManualRun struct {
	Automation *Automation
	Run        *AutomationRun
}

// SetEnabled 切换任务启停（仅允许 active <-> paused；终态 completed / failed 禁止复活）。
func (s *Store) SetEnabled(id string, enabled bool, workspaceScope string, now time.Time) (AutomationStatus, error) {
	scope := NormalizeWorkspacePath(workspaceScope)
	var finalStatus AutomationStatus
	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		cur, err := getAutomationRow(ctx, q, id, scope)
		if err != nil {
			return err
		}
		if cur == nil {
			return fmt.Errorf("%w: %q", ErrAutomationNotFound, id)
		}
		if cur.Status == StatusCompleted || cur.Status == StatusFailed {
			return fmt.Errorf("%w: cannot toggle %s automation", ErrInvalidLifecycle, cur.Status)
		}
		if enabled {
			cur.Status = StatusActive
			cur.Enabled = true
			if cur.NextRun.IsZero() || !cur.NextRun.After(now) {
				if next, ok := ComputeAutomationNextRunAt(cur, now); ok {
					cur.NextRun = next
				} else {
					cur.NextRun = now.Add(time.Minute)
				}
			}
		} else {
			cur.Status = StatusPaused
			cur.Enabled = false
		}
		cur.UpdatedAt = now
		finalStatus = cur.Status
		return upsertAutomationExec(ctx, q, cur)
	})
	return finalStatus, err
}

// PauseActive 仅供执行轮 CronPauseSelf 使用：仅当任务处于 active 且 enabled 时转为 paused。
func (s *Store) PauseActive(id, workspaceScope string, now time.Time) (bool, error) {
	scope := NormalizeWorkspacePath(workspaceScope)
	var paused bool
	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		res, err := q.ExecContext(ctx, `
		UPDATE automations
		SET enabled = 0, status = 'paused', updated_at = ?, updated_at_ms = ?
		WHERE id = ? AND (? = '' OR workspace_path = ?) AND status = 'active' AND enabled = 1
		`, now, now.UnixMilli(), id, scope, scope)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		paused = n > 0
		return nil
	})
	return paused, err
}

// Restart 重排失败任务（仅 status == failed 允许重启，回到 active 并清空计数与重试态）。
func (s *Store) Restart(id, workspaceScope string, now time.Time) (*Automation, error) {
	scope := NormalizeWorkspacePath(workspaceScope)
	var updated *Automation
	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		cur, err := getAutomationRow(ctx, q, id, scope)
		if err != nil {
			return err
		}
		if cur == nil {
			return fmt.Errorf("%w: %q", ErrAutomationNotFound, id)
		}
		if cur.Status != StatusFailed {
			return fmt.Errorf("%w: only failed automation can be restarted (got %s)", ErrInvalidLifecycle, cur.Status)
		}
		next, ok := ComputeAutomationNextRunAt(cur, now)
		if !ok {
			return fmt.Errorf("cannot recompute next run for automation %q", id)
		}
		cur.Status = StatusActive
		cur.Enabled = true
		cur.RunCount = 0
		cur.ScheduledRunCount = 0
		cur.DispatchAttempts = 0
		cur.RetryAt = nil
		cur.DispatchStatus = DispatchIdle
		cur.Running = false
		cur.ClaimedAt = nil
		cur.LastError = ""
		cur.NextRun = next
		cur.UpdatedAt = now
		if err := upsertAutomationExec(ctx, q, cur); err != nil {
			return err
		}
		updated = cur
		return nil
	})
	return updated, err
}

// UpdateDefinition 原子更新任务定义并重算下次触发时间与生命周期。
func (s *Store) UpdateDefinition(id, workspaceScope string, opts UpdateOptions, now time.Time) (*Automation, error) {
	scope := NormalizeWorkspacePath(workspaceScope)
	if opts.IntervalUnit != nil || opts.Interval != nil {
		if (opts.IntervalUnit == nil) != (opts.Interval == nil) {
			return nil, fmt.Errorf("interval_unit and interval must be set together")
		}
		if *opts.Interval < 1 || *opts.Interval > MaxSessionInterval {
			return nil, fmt.Errorf("interval must be between 1 and %d", MaxSessionInterval)
		}
		if opts.Recurring != nil && !*opts.Recurring {
			return nil, fmt.Errorf("interval_unit carrier requires recurring=true")
		}
		if opts.MaxRuns != nil && *opts.MaxRuns > 0 {
			return nil, fmt.Errorf("interval_unit carrier cannot combine with finite max_runs")
		}
	}
	if opts.ClearMaxRuns && opts.Recurring != nil && !*opts.Recurring {
		return nil, fmt.Errorf("clearing max_runs requires recurring=true")
	}
	if opts.Recurring != nil && *opts.Recurring && opts.MaxRuns != nil && *opts.MaxRuns > 0 {
		return nil, fmt.Errorf("recurring=true cannot combine with numeric max_runs")
	}
	if opts.ScheduleRule != nil {
		if err := ValidateScheduleRule(opts.ScheduleRule); err != nil {
			return nil, err
		}
	}

	var updated *Automation
	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		cur, err := getAutomationRow(ctx, q, id, scope)
		if err != nil {
			return err
		}
		if cur == nil {
			return fmt.Errorf("%w: %q", ErrAutomationNotFound, id)
		}

		if opts.Title != nil {
			t := strings.TrimSpace(*opts.Title)
			if t != "" {
				cur.Title = t
			}
		}
		if opts.Prompt != nil {
			p := strings.TrimSpace(*opts.Prompt)
			if p == "" {
				return fmt.Errorf("prompt cannot be empty")
			}
			cur.Prompt = p
		}
		if opts.PermissionMode != nil {
			cur.PermissionMode = strings.TrimSpace(*opts.PermissionMode)
		}
		if opts.ClearModelSelection {
			cur.ModelSelection = nil
		} else if opts.ModelSelection != nil {
			cur.ModelSelection = opts.ModelSelection.Clone()
		}
		if opts.TimeoutMinutes != nil {
			cur.TimeoutMinutes = *opts.TimeoutMinutes
		}

		// 重新绑定归属：工作区变了就让旧执行会话失效（它属于旧目录），
		// 否则下一次执行仍会往旧工作区的会话里写。
		if opts.ProjectID != nil {
			cur.ProjectID = strings.TrimSpace(*opts.ProjectID)
		}
		if opts.ExecutionScope != nil {
			cur.ExecutionScope = NormalizeExecutionScope(*opts.ExecutionScope)
		}
		if opts.WorkspacePath != nil {
			nextWs := NormalizeWorkspacePath(*opts.WorkspacePath)
			if nextWs == "" {
				return fmt.Errorf("workspace_path cannot be empty")
			}
			if nextWs != NormalizeWorkspacePath(cur.WorkspacePath) {
				cur.WorkspacePath = nextWs
				cur.SessionID = ""
			}
		}

		hasRelative := opts.DelayMinutes != nil
		hasCarrier := opts.IntervalUnit != nil && opts.Interval != nil
		if hasRelative && (hasCarrier || opts.ScheduleRule != nil || opts.Cron != nil) {
			return fmt.Errorf("delay_minutes cannot combine with cron, interval_unit or schedule_rule")
		}
		if hasRelative && *opts.DelayMinutes < 1 {
			return fmt.Errorf("delay_minutes must be >= 1")
		}
		if hasRelative && *opts.DelayMinutes > MaxRelativeDelayMinutes {
			return fmt.Errorf("delay_minutes must be <= %d", MaxRelativeDelayMinutes)
		}

		if hasCarrier {
			cur.Recurring = true
			cur.MaxRuns = 0
		} else if hasRelative {
			// 一次性语义：确定目标时刻，固定只跑一次。
			cur.Recurring = false
			cur.MaxRuns = 1
		} else {
			if opts.Recurring != nil {
				cur.Recurring = *opts.Recurring
				if *opts.Recurring && opts.MaxRuns == nil {
					cur.MaxRuns = 0
				}
			}
			if opts.ClearMaxRuns {
				cur.MaxRuns = 0
			} else if opts.MaxRuns != nil {
				cur.MaxRuns = *opts.MaxRuns
			}
		}

		if opts.ClearEndAt {
			cur.EndAt = nil
		} else if opts.EndAt != nil {
			t := *opts.EndAt
			cur.EndAt = &t
		}

		cronChanged := false
		if opts.Cron != nil {
			trimmed := strings.TrimSpace(*opts.Cron)
			if trimmed != "" && !IsValidCronExpr(trimmed) {
				return fmt.Errorf("invalid cron expression %q", trimmed)
			}
			cronChanged = trimmed != cur.Cron
			cur.Cron = trimmed
		}

		scheduleChanged := cronChanged || opts.ClearScheduleRule || opts.ScheduleRule != nil ||
			hasCarrier || hasRelative || opts.EndAt != nil || opts.ClearEndAt

		if hasRelative {
			compatCron, rule := BuildRelativeDelaySchedule(*opts.DelayMinutes, now)
			cur.Cron = compatCron
			cur.ScheduleRule = rule
			cur.DelayMinutes = *opts.DelayMinutes
			cur.IntervalMinutes = 0
		} else if hasCarrier {
			compatCron := cur.Cron
			if compatCron == "" {
				compatCron = "* * * * *"
			}
			rule, err := BuildIntervalScheduleRule(*opts.IntervalUnit, *opts.Interval, compatCron, now)
			if err != nil {
				return err
			}
			cur.ScheduleRule = rule
			cur.Cron = compatCron
			if *opts.IntervalUnit == UnitMinute {
				cur.IntervalMinutes = *opts.Interval
			}
		} else if opts.ClearScheduleRule {
			cur.ScheduleRule = nil
		} else if opts.ScheduleRule != nil {
			nextRule := opts.ScheduleRule.Clone()
			if cur.ScheduleRule != nil && scheduleRuleDefinitionKey(cur.ScheduleRule) == scheduleRuleDefinitionKey(nextRule) {
				nextRule.AnchorAt = cur.ScheduleRule.AnchorAt
			} else {
				nextRule.AnchorAt = now.UnixMilli()
			}
			cur.ScheduleRule = nextRule
		} else if cronChanged {
			cur.ScheduleRule = InferMinuteIntervalScheduleRule(cur.Cron, now)
		}

		if scheduleChanged {
			if next, ok := ComputeAutomationNextRunAt(cur, now); ok {
				cur.NextRun = next
			}
			cur.DispatchAttempts = 0
			cur.RetryAt = nil
			cur.DispatchStatus = DispatchIdle
		}

		if cur.EndAt != nil && !cur.NextRun.IsZero() && cur.NextRun.After(*cur.EndAt) {
			cur.NextRun = time.Time{}
			cur.Status = StatusCompleted
			cur.Enabled = false
		} else if (opts.EndAt != nil || opts.ClearEndAt) && (cur.Status == StatusCompleted || cur.Status == StatusFailed) {
			cur.Status = StatusActive
			cur.Enabled = true
		}

		if opts.Recurring != nil || opts.MaxRuns != nil || opts.ClearMaxRuns || hasCarrier {
			limit := cur.MaxRuns
			if !cur.Recurring && limit <= 0 {
				limit = 1
			}
			reachedMax := !cur.Recurring && cur.ScheduledRunCount >= limit
			if reachedMax {
				cur.Status = StatusCompleted
				cur.Enabled = false
			} else if cur.Status == StatusCompleted || cur.Status == StatusFailed {
				cur.Status = StatusActive
				cur.Enabled = true
				if cur.NextRun.IsZero() || !cur.NextRun.After(now) {
					if next, ok := ComputeAutomationNextRunAt(cur, now); ok {
						cur.NextRun = next
					}
				}
			}
		}

		cur.UpdatedAt = now
		if err := upsertAutomationExec(ctx, q, cur); err != nil {
			return err
		}
		updated = cur
		return nil
	})
	return updated, err
}

// PauseForArchivedSession 在会话归档时暂停绑定该会话的所有 active 任务。
func (s *Store) PauseForArchivedSession(sessionID string, now time.Time) (int, error) {
	if sessionID == "" {
		return 0, nil
	}
	var count int
	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		n, err := PauseSessionAutomationsExec(ctx, q, sessionID, now)
		count = n
		return err
	})
	return count, err
}

// PauseSessionAutomationsExec 供 Store 与外部事务（如会话归档同库事务）共用的原子暂停助手。
func PauseSessionAutomationsExec(ctx context.Context, q sqlExecer, sessionID string, now time.Time) (int, error) {
	if sessionID == "" {
		return 0, nil
	}
	res, err := q.ExecContext(ctx, `
	UPDATE automations
	SET enabled = 0, status = 'paused', updated_at = ?, updated_at_ms = ?
	WHERE (session_id = ? OR origin_session_id = ?) AND enabled = 1 AND status = 'active'
	`, now, now.UnixMilli(), sessionID, sessionID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// HasSessionBinding 检查当前会话是否已经绑定到某个自动化任务（阻止在自动化会话内再建递归任务）。
func (s *Store) HasSessionBinding(workspacePath, sessionID string) (bool, error) {
	if sessionID == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return false, fmt.Errorf("automation store is closed")
	}
	scope := NormalizeWorkspacePath(workspacePath)
	var bound int
	err := s.db.QueryRow(
		`SELECT 1 FROM automations WHERE (session_id = ? OR origin_session_id = ?) AND (? = '' OR workspace_path = ?) LIMIT 1`,
		sessionID, sessionID, scope, scope,
	).Scan(&bound)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bound == 1, nil
}

// ClaimDue 在 BEGIN IMMEDIATE 事务中回收僵尸认领并原子认领所有到期可执行任务（running 0->1）。
func (s *Store) ClaimDue(now time.Time) ([]*Automation, error) {
	nowMs := now.UnixMilli()
	staleMs := now.Add(-DefaultClaimStale).UnixMilli()
	var claimed []*Automation

	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		// 1. 超过截止日期的任务先转 completed 终态。
		if _, err := q.ExecContext(ctx, `
		UPDATE automations
		SET status = 'completed', enabled = 0, next_run_at_ms = NULL,
		    retry_at_ms = NULL, running = 0, claimed_at_ms = NULL,
		    updated_at = ?, updated_at_ms = ?
		WHERE enabled = 1 AND end_at_ms IS NOT NULL AND end_at_ms < ?
		`, now, nowMs, nowMs); err != nil {
			return err
		}

		// 2. 回收持有者异常崩溃遗留的僵尸认领。
		if _, err := q.ExecContext(ctx, `
		UPDATE automations
		SET running = 0, claimed_at_ms = NULL
		WHERE running = 1 AND claimed_at_ms IS NOT NULL AND claimed_at_ms <= ?
		`, staleMs); err != nil {
			return err
		}

		// 3. 查询到期或到达退避重试时刻的任务。
		rows, err := q.QueryContext(ctx, automationSelectSQL+`
		WHERE enabled = 1 AND status = 'active' AND running = 0
		  AND (
		    (retry_at_ms IS NOT NULL AND retry_at_ms <= ?)
		    OR (retry_at_ms IS NULL AND next_run_at_ms IS NOT NULL AND next_run_at_ms <= ?)
		  )
		ORDER BY COALESCE(retry_at_ms, next_run_at_ms) ASC
		`, nowMs, nowMs)
		if err != nil {
			return err
		}
		var due []*Automation
		for rows.Next() {
			if a, err := scanAutomationRow(rows); err == nil && a != nil {
				due = append(due, a)
			}
		}
		rows.Close()

		for _, a := range due {
			res, err := q.ExecContext(ctx, `
			UPDATE automations
			SET running = 1, claimed_at_ms = ?, dispatch_status = 'claimed', updated_at = ?, updated_at_ms = ?
			WHERE id = ? AND running = 0
			`, nowMs, now, nowMs, a.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				a.Running = true
				t := now
				a.ClaimedAt = &t
				a.DispatchStatus = DispatchClaimed
				claimed = append(claimed, a)
			}
		}
		return nil
	})
	return claimed, err
}

// RunNow 抢占 single-flight 锁并创建 manual run，不改变原定时计划的 next_run 与 scheduled_run_count。
func (s *Store) RunNow(id, workspaceScope string, now time.Time) (*Automation, *AutomationRun, error) {
	scope := NormalizeWorkspacePath(workspaceScope)
	nowMs := now.UnixMilli()
	staleMs := now.Add(-DefaultClaimStale).UnixMilli()
	var (
		auto *Automation
		run  *AutomationRun
	)

	err := s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		if _, err := q.ExecContext(ctx, `
		UPDATE automations SET running = 0, claimed_at_ms = NULL
		WHERE running = 1 AND claimed_at_ms IS NOT NULL AND claimed_at_ms <= ?
		`, staleMs); err != nil {
			return err
		}

		cur, err := getAutomationRow(ctx, q, id, scope)
		if err != nil {
			return err
		}
		if cur == nil {
			return fmt.Errorf("%w: %q", ErrAutomationNotFound, id)
		}
		if cur.Status == StatusCompleted || cur.Status == StatusFailed {
			return fmt.Errorf("%w: cannot manually run %s automation", ErrInvalidLifecycle, cur.Status)
		}

		res, err := q.ExecContext(ctx, `
		UPDATE automations
		SET running = 1, claimed_at_ms = ?, updated_at = ?, updated_at_ms = ?
		WHERE id = ? AND running = 0 AND (? = '' OR workspace_path = ?)
		`, nowMs, now, nowMs, id, scope, scope)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fmt.Errorf("%w: %q", ErrAutomationRunning, id)
		}

		runID := fmt.Sprintf("%s:manual:%s", id, randomHex(6))
		if _, err := q.ExecContext(ctx, `
		INSERT INTO automation_runs (
			run_id, automation_id, workspace_path, scheduled_at_ms, trigger,
			dispatch_status, attempts, created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, 'manual', 'claimed', 1, ?, ?)
		`, runID, id, cur.WorkspacePath, nowMs, nowMs, nowMs); err != nil {
			return err
		}

		cur.Running = true
		t := now
		cur.ClaimedAt = &t
		auto = cur
		schedT := now
		run = &AutomationRun{
			RunID:          runID,
			AutomationID:   id,
			WorkspacePath:  cur.WorkspacePath,
			ScheduledAt:    &schedT,
			Trigger:        TriggerManual,
			DispatchStatus: RunDispatchClaimed,
			Attempts:       1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		return nil
	})
	return auto, run, err
}

// UpsertRunClaimed 写入或重试递增一条 run 台账记录。
func (s *Store) UpsertRunClaimed(runID, automationID, workspacePath string, scheduledAt *time.Time, trigger RunTrigger, now time.Time) error {
	nowMs := now.UnixMilli()
	var schedMs sql.NullInt64
	if scheduledAt != nil && !scheduledAt.IsZero() {
		schedMs = sql.NullInt64{Int64: scheduledAt.UnixMilli(), Valid: true}
	}
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `
		INSERT INTO automation_runs (
			run_id, automation_id, workspace_path, scheduled_at_ms, trigger,
			dispatch_status, attempts, created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, 'claimed', 1, ?, ?)
		ON CONFLICT(run_id) DO UPDATE SET
			dispatch_status = 'claimed',
			outcome = '',
			error = '',
			attempts = attempts + 1,
			updated_at_ms = excluded.updated_at_ms
		`, runID, automationID, NormalizeWorkspacePath(workspacePath), schedMs, string(trigger), nowMs, nowMs)
		return err
	})
}

// FixRunModelSelection 在首次派发时原子固化本次 run 使用的模型选择，同一 run 重试严格复用原选择。
func (s *Store) FixRunModelSelection(runID string, sel *ModelSelection, now time.Time) (*ModelSelection, error) {
	if runID == "" || sel == nil || !sel.IsValid() {
		return sel, nil
	}
	b, err := json.Marshal(sel)
	if err != nil {
		return nil, err
	}
	var fixed *ModelSelection
	err = s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		if _, err := q.ExecContext(ctx, `
		UPDATE automation_runs
		SET model_selection_json = COALESCE(NULLIF(model_selection_json, ''), ?), updated_at_ms = ?
		WHERE run_id = ?
		`, string(b), now.UnixMilli(), runID); err != nil {
			return err
		}
		var raw sql.NullString
		err := q.QueryRowContext(ctx, `SELECT model_selection_json FROM automation_runs WHERE run_id = ?`, runID).Scan(&raw)
		if err != nil {
			return err
		}
		if raw.Valid && raw.String != "" {
			var parsed ModelSelection
			if json.Unmarshal([]byte(raw.String), &parsed) == nil && parsed.IsValid() {
				fixed = &parsed
				return nil
			}
		}
		fixed = sel.Clone()
		return nil
	})
	return fixed, err
}

// MarkRunDispatch 回写单次 run 的派发结果与绑定会话 ID。
func (s *Store) MarkRunDispatch(runID string, status RunDispatchStatus, sessionID, output, errMsg string, now time.Time) error {
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `
		UPDATE automation_runs
		SET dispatch_status = ?,
		    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
		    output = CASE WHEN ? <> '' THEN ? ELSE output END,
		    error = ?,
		    updated_at_ms = ?
		WHERE run_id = ?
		`, string(status), sessionID, sessionID, output, output, errMsg, now.UnixMilli(), runID)
		return err
	})
}

// MarkRunOutcome 幂等更新单次 run 的执行终态（已终态记录不被迟到 running 覆盖）。
func (s *Store) MarkRunOutcome(runID string, outcome RunOutcome, sessionID, output, errMsg string, now time.Time) error {
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `
		UPDATE automation_runs
		SET outcome = CASE
		      WHEN ? = 'running' AND outcome IN ('succeeded', 'failed', 'stopped') THEN outcome
		      ELSE ?
		    END,
		    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
		    output = CASE WHEN ? <> '' THEN ? ELSE output END,
		    error = CASE
		      WHEN ? = 'running' AND outcome IN ('succeeded', 'failed', 'stopped') THEN error
		      WHEN ? <> '' THEN ?
		      ELSE error
		    END,
		    updated_at_ms = ?
		WHERE run_id = ?
		`, string(outcome), string(outcome), sessionID, sessionID, output, output, string(outcome), errMsg, errMsg, now.UnixMilli(), runID)
		return err
	})
}

// MarkDispatched 结算一次定时派发成功：累计次数、保存输出、推进下次时间或收口 completed；
// 若窗口期内任务已被暂停，同一 UPDATE 内保持 paused 不复活。
func (s *Store) MarkDispatched(id string, dispatchedAt time.Time, nextRun *time.Time, sessionID, output string) error {
	nowMs := dispatchedAt.UnixMilli()
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		cur, err := getAutomationRow(ctx, q, id, "")
		if err != nil || cur == nil {
			return err
		}
		runCount := cur.RunCount + 1
		schedCount := cur.ScheduledRunCount + 1
		limit := cur.MaxRuns
		if !cur.Recurring && limit <= 0 {
			limit = 1
		}
		reachedMax := !cur.Recurring && schedCount >= limit
		reachedEnd := cur.EndAt != nil && (nextRun == nil || nextRun.IsZero() || nextRun.After(*cur.EndAt))
		completed := reachedMax || reachedEnd

		var nextMs sql.NullInt64
		if !completed && nextRun != nil && !nextRun.IsZero() {
			nextMs = sql.NullInt64{Int64: nextRun.UnixMilli(), Valid: true}
		}

		_, err = q.ExecContext(ctx, `
		UPDATE automations
		SET run_count = ?,
		    scheduled_run_count = ?,
		    last_run_at_ms = ?,
		    dispatch_status = 'dispatched',
		    dispatch_attempts = 0,
		    retry_at_ms = NULL,
		    last_output = ?,
		    last_error = '',
		    running = 0,
		    claimed_at_ms = NULL,
		    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
		    status = CASE
		      WHEN ? = 1 THEN 'completed'
		      WHEN enabled = 0 THEN status
		      ELSE 'active'
		    END,
		    enabled = CASE WHEN ? = 1 THEN 0 ELSE enabled END,
		    next_run_at_ms = CASE WHEN ? = 1 THEN NULL ELSE ? END,
		    updated_at = ?,
		    updated_at_ms = ?
		WHERE id = ?
		`,
			runCount, schedCount, nowMs, output, sessionID, sessionID,
			boolInt(completed), boolInt(completed), boolInt(completed), nextMs,
			dispatchedAt, nowMs, id,
		)
		return err
	})
}

// MarkManualRunDispatched 结算手动触发成功：仅累计 run_count、更新输出与会话绑定，不改变调度计划。
func (s *Store) MarkManualRunDispatched(id, runID string, dispatchedAt time.Time, sessionID, output string) error {
	nowMs := dispatchedAt.UnixMilli()
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		var dispatchStatus string
		err := q.QueryRowContext(ctx, `SELECT dispatch_status FROM automation_runs WHERE run_id = ?`, runID).Scan(&dispatchStatus)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if dispatchStatus == string(RunDispatchDispatched) {
			// 已结算过，幂等释放锁即可。
			_, err = q.ExecContext(ctx, `UPDATE automations SET running = 0, claimed_at_ms = NULL WHERE id = ?`, id)
			return err
		}
		if _, err := q.ExecContext(ctx, `
		UPDATE automation_runs
		SET dispatch_status = 'dispatched',
		    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
		    output = ?,
		    error = '',
		    updated_at_ms = ?
		WHERE run_id = ?
		`, sessionID, sessionID, output, nowMs, runID); err != nil {
			return err
		}
		_, err = q.ExecContext(ctx, `
		UPDATE automations
		SET run_count = run_count + 1,
		    last_run_at_ms = ?,
		    last_output = ?,
		    last_error = '',
		    session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END,
		    running = 0,
		    claimed_at_ms = NULL,
		    updated_at = ?,
		    updated_at_ms = ?
		WHERE id = ?
		`, nowMs, output, sessionID, sessionID, dispatchedAt, nowMs, id)
		return err
	})
}

// ComputeBackoff 计算指数退避时间间隔（30s -> 60s -> 120s -> 240s -> 480s，上限 15min）。
func ComputeBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := DispatchRetryBase
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= DispatchRetryCap {
			return DispatchRetryCap
		}
	}
	return d
}

// MarkDispatchFailed 记录派发失败：permanent 直接 failed；transient 按退避写 retry_at，达上限后循环跳下一周期、一次性转 failed。
func (s *Store) MarkDispatchFailed(id string, failedAt time.Time, errMsg string, permanent bool, nextRunAfterExhaust *time.Time) error {
	nowMs := failedAt.UnixMilli()
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		cur, err := getAutomationRow(ctx, q, id, "")
		if err != nil || cur == nil {
			return err
		}
		if permanent {
			_, err = q.ExecContext(ctx, `
			UPDATE automations
			SET dispatch_status = 'failed_to_dispatch', status = 'failed', enabled = 0,
			    running = 0, claimed_at_ms = NULL, retry_at_ms = NULL,
			    last_output = '', last_error = ?, updated_at = ?, updated_at_ms = ?
			WHERE id = ?
			`, errMsg, failedAt, nowMs, id)
			return err
		}
		attempts := cur.DispatchAttempts + 1
		if attempts >= DispatchMaxAttempts {
			if cur.Recurring {
				var nextMs sql.NullInt64
				if nextRunAfterExhaust != nil && !nextRunAfterExhaust.IsZero() {
					nextMs = sql.NullInt64{Int64: nextRunAfterExhaust.UnixMilli(), Valid: true}
				}
				_, err = q.ExecContext(ctx, `
				UPDATE automations
				SET dispatch_status = 'idle', dispatch_attempts = 0, retry_at_ms = NULL,
				    running = 0, claimed_at_ms = NULL, next_run_at_ms = ?,
				    last_output = '', last_error = ?, updated_at = ?, updated_at_ms = ?
				WHERE id = ?
				`, nextMs, errMsg, failedAt, nowMs, id)
				return err
			}
			_, err = q.ExecContext(ctx, `
			UPDATE automations
			SET dispatch_status = 'failed_to_dispatch', status = 'failed', enabled = 0,
			    dispatch_attempts = ?, retry_at_ms = NULL,
			    running = 0, claimed_at_ms = NULL,
			    last_output = '', last_error = ?, updated_at = ?, updated_at_ms = ?
			WHERE id = ?
			`, attempts, errMsg, failedAt, nowMs, id)
			return err
		}

		retryAtMs := failedAt.Add(ComputeBackoff(attempts)).UnixMilli()
		_, err = q.ExecContext(ctx, `
		UPDATE automations
		SET dispatch_status = 'failed_to_dispatch', dispatch_attempts = ?,
		    retry_at_ms = ?, running = 0, claimed_at_ms = NULL,
		    last_output = '', last_error = ?, updated_at = ?, updated_at_ms = ?
		WHERE id = ?
		`, attempts, retryAtMs, errMsg, failedAt, nowMs, id)
		return err
	})
}

// SkipAndReschedule 处理错过窗口的任务：记一条 skipped run 台账，一次性直接 completed，循环任务推到下一个未来周期。
func (s *Store) SkipAndReschedule(id, runID, workspacePath string, scheduledAt *time.Time, reason string, nextRun *time.Time, finalize bool, now time.Time) error {
	nowMs := now.UnixMilli()
	var schedMs sql.NullInt64
	if scheduledAt != nil && !scheduledAt.IsZero() {
		schedMs = sql.NullInt64{Int64: scheduledAt.UnixMilli(), Valid: true}
	}
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		if _, err := q.ExecContext(ctx, `
		INSERT INTO automation_runs (
			run_id, automation_id, workspace_path, scheduled_at_ms, trigger,
			dispatch_status, error, attempts, created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, 'schedule', 'skipped', ?, 0, ?, ?)
		ON CONFLICT(run_id) DO UPDATE SET
			dispatch_status = 'skipped',
			error = excluded.error,
			updated_at_ms = excluded.updated_at_ms
		`, runID, id, NormalizeWorkspacePath(workspacePath), schedMs, reason, nowMs, nowMs); err != nil {
			return err
		}

		if finalize {
			_, err := q.ExecContext(ctx, `
			UPDATE automations
			SET status = 'completed', enabled = 0, next_run_at_ms = NULL,
			    running = 0, claimed_at_ms = NULL,
			    dispatch_status = 'idle', dispatch_attempts = 0, retry_at_ms = NULL,
			    updated_at = ?, updated_at_ms = ?
			WHERE id = ?
			`, now, nowMs, id)
			return err
		}
		var nextMs sql.NullInt64
		if nextRun != nil && !nextRun.IsZero() {
			nextMs = sql.NullInt64{Int64: nextRun.UnixMilli(), Valid: true}
		}
		_, err := q.ExecContext(ctx, `
		UPDATE automations
		SET next_run_at_ms = ?, running = 0, claimed_at_ms = NULL,
		    dispatch_status = 'idle', dispatch_attempts = 0, retry_at_ms = NULL,
		    updated_at = ?, updated_at_ms = ?
		WHERE id = ?
		`, nextMs, now, nowMs, id)
		return err
	})
}

// ReleaseClaim 在进程退出取消在途派发时释放锁，保留原 next_run_at 不算失败也不推进周期。
func (s *Store) ReleaseClaim(id string, now time.Time) error {
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `
		UPDATE automations
		SET running = 0, claimed_at_ms = NULL, dispatch_status = 'idle',
		    updated_at = ?, updated_at_ms = ?
		WHERE id = ? AND running = 1
		`, now, now.UnixMilli(), id)
		return err
	})
}

// ReleaseManualClaim 释放手动运行持有的 single-flight 锁（不改调度状态）。
func (s *Store) ReleaseManualClaim(id string, now time.Time) error {
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `
		UPDATE automations SET running = 0, claimed_at_ms = NULL, updated_at = ?, updated_at_ms = ?
		WHERE id = ? AND running = 1
		`, now, now.UnixMilli(), id)
		return err
	})
}

// TouchManualClaim 续租手动运行锁，防止长任务被当作僵尸认领回收。
func (s *Store) TouchManualClaim(id string, now time.Time) error {
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `
		UPDATE automations SET claimed_at_ms = ?, updated_at = ?, updated_at_ms = ?
		WHERE id = ? AND running = 1
		`, now.UnixMilli(), now, now.UnixMilli(), id)
		return err
	})
}

// ListRuns 查询某自动化任务的运行历史台账（按时间倒序）。
func (s *Store) ListRuns(automationID string, limit int) ([]*AutomationRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, fmt.Errorf("automation store is closed")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`
	SELECT run_id, automation_id, workspace_path, scheduled_at_ms, trigger,
	       model_selection_json, dispatch_status, outcome, session_id, output, error,
	       attempts, created_at_ms, updated_at_ms
	FROM automation_runs
	WHERE automation_id = ?
	ORDER BY created_at_ms DESC
	LIMIT ?
	`, automationID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var runs []*AutomationRun
	for rows.Next() {
		r, err := scanRunRow(rows)
		if err == nil && r != nil {
			runs = append(runs, r)
		}
	}
	return runs, nil
}

// GetRun 按 runID 查询单条运行记录。
func (s *Store) GetRun(runID string) (*AutomationRun, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil || runID == "" {
		return nil, false
	}
	row := s.db.QueryRow(`
	SELECT run_id, automation_id, workspace_path, scheduled_at_ms, trigger,
	       model_selection_json, dispatch_status, outcome, session_id, output, error,
	       attempts, created_at_ms, updated_at_ms
	FROM automation_runs
	WHERE run_id = ?
	`, runID)
	r, err := scanRunRow(row)
	if err != nil || r == nil {
		return nil, false
	}
	return r, true
}

// DeleteRun 删除单条运行记录。
func (s *Store) DeleteRun(runID string) error {
	return s.runImmediateTx(func(ctx context.Context, q sqlExecer) error {
		_, err := q.ExecContext(ctx, `DELETE FROM automation_runs WHERE run_id = ?`, runID)
		return err
	})
}

func scanRunRow(s rowScanner) (*AutomationRun, error) {
	var (
		r          AutomationRun
		schedMs    sql.NullInt64
		trigStr    string
		modelJSON  sql.NullString
		dispStr    string
		outcomeStr string
		createdMs  int64
		updatedMs  int64
	)
	err := s.Scan(
		&r.RunID, &r.AutomationID, &r.WorkspacePath, &schedMs, &trigStr,
		&modelJSON, &dispStr, &outcomeStr, &r.SessionID, &r.Output, &r.Error,
		&r.Attempts, &createdMs, &updatedMs,
	)
	if err != nil {
		return nil, err
	}
	r.Trigger = RunTrigger(trigStr)
	r.DispatchStatus = RunDispatchStatus(dispStr)
	r.Outcome = RunOutcome(outcomeStr)
	if schedMs.Valid && schedMs.Int64 > 0 {
		t := time.UnixMilli(schedMs.Int64)
		r.ScheduledAt = &t
	}
	if modelJSON.Valid && modelJSON.String != "" {
		var m ModelSelection
		if json.Unmarshal([]byte(modelJSON.String), &m) == nil && m.IsValid() {
			r.ModelSelection = &m
		}
	}
	r.CreatedAt = time.UnixMilli(createdMs)
	r.UpdatedAt = time.UnixMilli(updatedMs)
	return &r, nil
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
