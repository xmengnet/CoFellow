package automation

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func newLeaseTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// 同一数据目录只能有一个调度 owner：第二个实例拿不到租约。
func TestSchedulerLeaseIsExclusive(t *testing.T) {
	storeA := newLeaseTestStore(t)
	dir := filepath.Dir(storeA.DBPath())
	storeB, err := NewStore(filepath.Join(dir, "automations.json"))
	if err != nil {
		t.Fatalf("second store: %v", err)
	}
	defer storeB.Close()

	now := time.Now()
	okA, err := storeA.TryAcquireOrRenewLease("owner_a", now, 30*time.Second)
	if err != nil || !okA {
		t.Fatalf("owner_a should acquire the lease: ok=%v err=%v", okA, err)
	}

	okB, err := storeB.TryAcquireOrRenewLease("owner_b", now, 30*time.Second)
	if err != nil {
		t.Fatalf("owner_b acquire: %v", err)
	}
	if okB {
		t.Fatal("second instance must not acquire a lease held by a live owner")
	}

	// 持有者可以续租（续租后有效期顺延到 now+40s）。
	renewed, err := storeA.TryAcquireOrRenewLease("owner_a", now.Add(10*time.Second), 30*time.Second)
	if err != nil || !renewed {
		t.Fatalf("owner_a renew should succeed: ok=%v err=%v", renewed, err)
	}

	// 租约过期后可以被接管（持有者崩溃场景）。
	taken, err := storeB.TryAcquireOrRenewLease("owner_b", now.Add(41*time.Second), 30*time.Second)
	if err != nil {
		t.Fatalf("owner_b takeover: %v", err)
	}
	if !taken {
		t.Fatal("expired lease must be takeable by another instance")
	}
}

// 错过触发窗口不补跑：一次性任务直接终态，循环任务推到下一周期并记 skipped 台账。
func TestSchedulerMisfireSkipsInsteadOfCatchingUp(t *testing.T) {
	now := time.Now()

	t.Run("one-shot becomes completed", func(t *testing.T) {
		store := newLeaseTestStore(t)
		auto := &Automation{
			ID: "auto_oneshot_missed", Title: "reminder", Prompt: "x",
			Recurring: false, MaxRuns: 1, Enabled: true, Status: StatusActive,
			// 目标时刻是一周前：关机一周后重开不能补跑。
			NextRun:   now.Add(-7 * 24 * time.Hour),
			CreatedAt: now.Add(-8 * 24 * time.Hour), UpdatedAt: now,
		}
		if err := store.CreateWithLimit(auto); err != nil {
			t.Fatalf("create: %v", err)
		}

		sched := NewScheduler(store, func(context.Context, *Automation) (string, error) {
			t.Fatal("misfired one-shot must not execute")
			return "", nil
		})
		sched.SetMisfireGrace(time.Minute)
		sched.CheckAndRunDue(context.Background())
		sched.taskWG.Wait()

		updated, _ := store.Get(auto.ID)
		if updated.Status != StatusCompleted {
			t.Fatalf("status = %s, want completed", updated.Status)
		}
		if updated.Enabled {
			t.Fatal("misfired one-shot must be disabled")
		}
		runs, _ := store.ListRuns(auto.ID, 10)
		if len(runs) != 1 || runs[0].DispatchStatus != RunDispatchSkipped {
			t.Fatalf("expected one skipped run record, got %+v", runs)
		}
	})

	t.Run("recurring jumps to next cycle", func(t *testing.T) {
		store := newLeaseTestStore(t)
		auto := &Automation{
			ID: "auto_recur_missed", Title: "daily", Prompt: "x",
			Recurring: true, Enabled: true, Status: StatusActive,
			ScheduleRule: &ScheduleRule{
				Unit: UnitMinute, Interval: 60,
				AnchorAt: now.Add(-3 * 24 * time.Hour).UnixMilli(),
			},
			NextRun:   now.Add(-3 * 24 * time.Hour),
			CreatedAt: now.Add(-4 * 24 * time.Hour), UpdatedAt: now,
		}
		if err := store.CreateWithLimit(auto); err != nil {
			t.Fatalf("create: %v", err)
		}

		sched := NewScheduler(store, func(context.Context, *Automation) (string, error) {
			t.Fatal("misfired recurring automation must not catch up")
			return "", nil
		})
		sched.SetMisfireGrace(time.Minute)
		sched.CheckAndRunDue(context.Background())
		sched.taskWG.Wait()

		updated, _ := store.Get(auto.ID)
		if updated.Status != StatusActive {
			t.Fatalf("status = %s, want active (recurring keeps running)", updated.Status)
		}
		if !updated.NextRun.After(now) {
			t.Fatalf("next run must be rescheduled into the future, got %s", updated.NextRun)
		}
		// 只跳一轮，不能把积压的三天全部补跑。
		if updated.NextRun.Sub(now) > 2*time.Hour {
			t.Fatalf("next run too far in the future: %s", updated.NextRun)
		}
		runs, _ := store.ListRuns(auto.ID, 10)
		if len(runs) != 1 || runs[0].DispatchStatus != RunDispatchSkipped {
			t.Fatalf("expected one skipped run record, got %+v", runs)
		}
	})
}

// 派发失败按指数退避重试；达到上限后一次性任务转 failed、循环任务跳下一周期。
func TestDispatchFailureBackoff(t *testing.T) {
	now := time.Now()

	if got := ComputeBackoff(1); got != 30*time.Second {
		t.Fatalf("backoff(1) = %s, want 30s", got)
	}
	if got := ComputeBackoff(2); got != 60*time.Second {
		t.Fatalf("backoff(2) = %s, want 60s", got)
	}
	if got := ComputeBackoff(10); got != DispatchRetryCap {
		t.Fatalf("backoff(10) = %s, want cap %s", got, DispatchRetryCap)
	}

	t.Run("transient retries then fails for one-shot", func(t *testing.T) {
		store := newLeaseTestStore(t)
		auto := &Automation{
			ID: "auto_backoff", Title: "t", Prompt: "x",
			Recurring: false, MaxRuns: 1, Enabled: true, Status: StatusActive,
			NextRun: now.Add(-time.Second), CreatedAt: now, UpdatedAt: now,
		}
		if err := store.CreateWithLimit(auto); err != nil {
			t.Fatalf("create: %v", err)
		}
		// 先认领一次，模拟派发失败。
		if _, err := store.ClaimDue(now); err != nil {
			t.Fatalf("claim: %v", err)
		}
		if err := store.MarkDispatchFailed(auto.ID, now, "no local host available", false, nil); err != nil {
			t.Fatalf("mark failed #1: %v", err)
		}
		after1, _ := store.Get(auto.ID)
		if after1.DispatchAttempts != 1 {
			t.Fatalf("attempts = %d, want 1", after1.DispatchAttempts)
		}
		if after1.RetryAt == nil || after1.Status != StatusActive {
			t.Fatalf("transient failure should schedule a retry, got %+v", after1)
		}
		// 退避期内不能被再次认领。
		claimed, _ := store.ClaimDue(now.Add(10 * time.Second))
		if len(claimed) != 0 {
			t.Fatalf("automation must not be reclaimed during backoff, got %d", len(claimed))
		}

		// 一路失败到上限。
		for i := 2; i <= DispatchMaxAttempts; i++ {
			cur, _ := store.Get(auto.ID)
			claimAt := *cur.RetryAt
			claimed, err := store.ClaimDue(claimAt)
			if err != nil {
				t.Fatalf("claim #%d: %v", i, err)
			}
			if len(claimed) != 1 {
				t.Fatalf("claim #%d returned %d automations", i, len(claimed))
			}
			if err := store.MarkDispatchFailed(auto.ID, claimAt, "no local host available", false, nil); err != nil {
				t.Fatalf("mark failed #%d: %v", i, err)
			}
		}

		final, _ := store.Get(auto.ID)
		if final.Status != StatusFailed {
			t.Fatalf("status = %s, want failed after exhausting retries", final.Status)
		}
		if final.Enabled {
			t.Fatal("failed automation must be disabled")
		}
		if final.RetryAt != nil {
			t.Fatal("failed automation must clear retry_at")
		}
	})

	t.Run("permanent failure fails immediately", func(t *testing.T) {
		store := newLeaseTestStore(t)
		auto := &Automation{
			ID: "auto_perm", Title: "t", Prompt: "x",
			Recurring: true, Enabled: true, Status: StatusActive,
			NextRun: now.Add(-time.Second), CreatedAt: now, UpdatedAt: now,
		}
		if err := store.CreateWithLimit(auto); err != nil {
			t.Fatalf("create: %v", err)
		}
		if _, err := store.ClaimDue(now); err != nil {
			t.Fatalf("claim: %v", err)
		}
		if err := store.MarkDispatchFailed(auto.ID, now, "workspace missing", true, nil); err != nil {
			t.Fatalf("mark permanent: %v", err)
		}
		final, _ := store.Get(auto.ID)
		if final.Status != StatusFailed {
			t.Fatalf("status = %s, want failed", final.Status)
		}
	})
}

// runId 幂等：同一 run 的重复结算只计一次，迟到 running 回报不覆盖终态。
func TestRunLedgerIdempotency(t *testing.T) {
	store := newLeaseTestStore(t)
	now := time.Now()

	auto := &Automation{
		ID: "auto_idem", Title: "t", Prompt: "x",
		Recurring: false, MaxRuns: 1, Enabled: true, Status: StatusActive,
		NextRun: now.Add(-time.Second), CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateWithLimit(auto); err != nil {
		t.Fatalf("create: %v", err)
	}

	schedAt := now.Add(-time.Minute)
	runID := auto.ID + ":" + itoa(schedAt.UnixMilli())
	if err := store.UpsertRunClaimed(runID, auto.ID, auto.WorkspacePath, &schedAt, TriggerSchedule, now); err != nil {
		t.Fatalf("upsert claimed: %v", err)
	}
	// 重试会命中同一 runId，只累加 attempts，不新建记录。
	if err := store.UpsertRunClaimed(runID, auto.ID, auto.WorkspacePath, &schedAt, TriggerSchedule, now); err != nil {
		t.Fatalf("upsert claimed retry: %v", err)
	}
	runs, _ := store.ListRuns(auto.ID, 10)
	if len(runs) != 1 {
		t.Fatalf("retry must reuse the same runId, got %d records", len(runs))
	}
	if runs[0].Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", runs[0].Attempts)
	}

	// 终态后再来一次迟到的 running 回报必须被忽略。
	if err := store.MarkRunOutcome(runID, OutcomeSucceeded, "sess_1", "ok", "", now); err != nil {
		t.Fatalf("mark succeeded: %v", err)
	}
	if err := store.MarkRunOutcome(runID, OutcomeRunning, "", "", "", now.Add(time.Second)); err != nil {
		t.Fatalf("late running: %v", err)
	}
	final, ok := store.GetRun(runID)
	if !ok {
		t.Fatal("run record disappeared")
	}
	if final.Outcome != OutcomeSucceeded {
		t.Fatalf("late running overwrote terminal outcome: %s", final.Outcome)
	}
}

// 模型选择在首次派发时固化，重试复用同一选择。
func TestRunModelSelectionIsPinned(t *testing.T) {
	store := newLeaseTestStore(t)
	now := time.Now()

	runID := "auto_pin:123"
	if err := store.UpsertRunClaimed(runID, "auto_pin", "", nil, TriggerSchedule, now); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	first := &ModelSelection{ProviderID: "p1", ModelID: "m1", ReasoningLevel: "high"}
	fixed, err := store.FixRunModelSelection(runID, first, now)
	if err != nil {
		t.Fatalf("fix selection: %v", err)
	}
	if fixed.ModelID != "m1" {
		t.Fatalf("fixed selection = %+v", fixed)
	}

	// 第二次（重试）传入不同选择：必须读回原值，不重新解释。
	second := &ModelSelection{ProviderID: "p2", ModelID: "m2", ReasoningLevel: "low"}
	fixed2, err := store.FixRunModelSelection(runID, second, now.Add(time.Second))
	if err != nil {
		t.Fatalf("second fix: %v", err)
	}
	if fixed2.ModelID != "m1" || fixed2.ProviderID != "p1" {
		t.Fatalf("retry must reuse the pinned selection, got %+v", fixed2)
	}
}

// 暂停期间到达的派发结算不得把任务复活。
func TestMarkDispatchedDoesNotResurrectPaused(t *testing.T) {
	store := newLeaseTestStore(t)
	now := time.Now()

	auto := &Automation{
		ID: "auto_paused_race", Title: "t", Prompt: "x",
		Recurring: true, Enabled: true, Status: StatusActive,
		ScheduleRule: &ScheduleRule{Unit: UnitMinute, Interval: 60, AnchorAt: now.UnixMilli()},
		NextRun:      now.Add(-time.Second), CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateWithLimit(auto); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := store.ClaimDue(now); err != nil {
		t.Fatalf("claim: %v", err)
	}
	// 派发窗口内用户暂停。
	if _, err := store.PauseActive(auto.ID, "", now); err != nil {
		t.Fatalf("pause: %v", err)
	}
	// 派发成功结算。
	next := now.Add(time.Hour)
	if err := store.MarkDispatched(auto.ID, now, &next, "sess_1", "ok"); err != nil {
		t.Fatalf("mark dispatched: %v", err)
	}

	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusPaused {
		t.Fatalf("dispatched settlement resurrected a paused automation: %s", updated.Status)
	}
	if updated.Enabled {
		t.Fatal("paused automation must stay disabled after settlement")
	}
	// 派发事实仍要记录（次数 / 时间 / 输出）。
	if updated.RunCount != 1 {
		t.Fatalf("run_count = %d, want 1 (dispatch fact must still be recorded)", updated.RunCount)
	}
	if updated.Running {
		t.Fatal("claim must be released")
	}
}

// 20 条上限达到时返回可识别的稳定错误码，供工具层锁定本轮工具面。
func TestCreateLimitErrorIsRecognizable(t *testing.T) {
	if !errors.Is(ErrAutomationCreateLimit, ErrAutomationCreateLimit) {
		t.Fatal("limit error must support errors.Is identity")
	}
	if AutomationCreateLimitErrorCode == "" {
		t.Fatal("limit error code must not be empty")
	}
	msg := ErrAutomationCreateLimit.Error()
	if !contains(msg, AutomationCreateLimitErrorCode) {
		t.Fatalf("limit error must carry the stable code, got %q", msg)
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
