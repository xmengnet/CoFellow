package automation

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestScheduler_OnFinishedReportsResult 验证执行结束后回调宿主（桌面通知的事实来源）：
// 定时任务是无人值守的，结果只写字段等于用户永远不知道跑成没跑成。
func TestScheduler_OnFinishedReportsResult(t *testing.T) {
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		return "built ok", nil
	}
	sched, store := newTestScheduler(t, runner)
	auto := dueOneShot(t, sched, store)

	type call struct {
		id, title string
		output    string
		err       error
	}
	calls := make(chan call, 1)
	sched.SetOnFinished(func(a *Automation, output string, err error) {
		calls <- call{id: a.ID, title: a.Title, output: output, err: err}
	})

	sched.CheckAndRunDue(context.Background())
	sched.taskWG.Wait()

	select {
	case got := <-calls:
		if got.id != auto.ID || got.title != auto.Title {
			t.Fatalf("callback identity mismatch: %+v", got)
		}
		if got.output != "built ok" || got.err != nil {
			t.Fatalf("callback result = %q / %v", got.output, got.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("onFinished was never called")
	}

	// 回调必须发生在落盘之后：通知说「已完成」时，列表里查到的状态也必须已完成。
	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusCompleted {
		t.Fatalf("status = %s, want completed", updated.Status)
	}
}

// TestScheduler_OnFinishedReportsFailure 失败任务同样回调，且带错误原因。
func TestScheduler_OnFinishedReportsFailure(t *testing.T) {
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		return "", errors.New("model unavailable")
	}
	sched, store := newTestScheduler(t, runner)
	auto := dueOneShot(t, sched, store)

	errCh := make(chan error, 1)
	sched.SetOnFinished(func(a *Automation, output string, err error) { errCh <- err })

	sched.CheckAndRunDue(context.Background())
	sched.taskWG.Wait()

	select {
	case err := <-errCh:
		if err == nil || err.Error() != "model unavailable" {
			t.Fatalf("callback err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("onFinished was never called for a failed run")
	}

	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusFailed {
		t.Fatalf("status = %s, want failed", updated.Status)
	}
}

// 应用关闭导致的停止不算任务结果：不应触发桌面通知。
//
// 用户是关掉了应用，不是任务跑完或跑挂了；此时弹「任务已停止」只会打扰人。
// 台账仍要写 OutcomeStopped（保留任务定义供下次恢复），只是不通知。
func TestScheduler_OnFinishedSilentOnShutdown(t *testing.T) {
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	sched, store := newTestScheduler(t, runner)
	_ = dueOneShot(t, sched, store)

	called := make(chan struct{}, 1)
	sched.SetOnFinished(func(a *Automation, output string, err error) { called <- struct{}{} })

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 模拟应用退出：上下文已取消
	sched.CheckAndRunDue(ctx)
	sched.taskWG.Wait()

	select {
	case <-called:
		t.Fatal("shutdown interruption must not notify the user")
	case <-time.After(300 * time.Millisecond):
		// 没有回调，符合预期。
	}
}
