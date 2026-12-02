package model

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestIdleWatchdog_FiresOnSilence 验证长时间无数据会取消派生 ctx。
// 看门狗是打断阻塞读取的唯一手段，必须真能触发。
func TestIdleWatchdog_FiresOnSilence(t *testing.T) {
	ctx, w := newIdleWatchdog(context.Background(), 30*time.Millisecond)
	defer w.Close()
	w.Arm()

	select {
	case <-ctx.Done():
		if !w.TimedOut() {
			t.Fatal("ctx 已取消但看门狗未标记超时")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("看门狗没有在预期时间内触发")
	}
}

// TestIdleWatchdog_TouchKeepsAlive 验证持续有数据时不会误判超时。
// 慢推理模型会安静很久但持续吐字，判太紧会把正常轮次反复掐断。
func TestIdleWatchdog_TouchKeepsAlive(t *testing.T) {
	ctx, w := newIdleWatchdog(context.Background(), 60*time.Millisecond)
	defer w.Close()
	w.Arm()

	for i := 0; i < 5; i++ {
		time.Sleep(20 * time.Millisecond)
		w.touch()
	}
	if w.TimedOut() {
		t.Fatal("持续 touch 期间不应判定超时")
	}
	if ctx.Err() != nil {
		t.Fatal("ctx 不应被取消")
	}
}

// TestClassifyStreamReadError_DistinguishesIdleFromCancel 是最关键的不变量：
// 看门狗靠取消子 ctx 打断读取，底层错误与用户主动停止完全一样。
// 不区分就会把「用户按了停止」误判成断流并自动重开一次。
func TestClassifyStreamReadError_DistinguishesIdleFromCancel(t *testing.T) {
	t.Run("用户取消保持原样", func(t *testing.T) {
		_, w := newIdleWatchdog(context.Background(), time.Hour)
		defer w.Close()
		err := classifyStreamReadError(context.Canceled, w)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("用户取消应原样返回, got %v", err)
		}
		var idleErr *StreamIdleTimeoutError
		if errors.As(err, &idleErr) {
			t.Fatal("用户取消不应被判成空闲超时")
		}
		if isRetryableByKind(err) {
			t.Fatal("用户取消不应可恢复")
		}
	})

	t.Run("空闲超时标记为可恢复", func(t *testing.T) {
		ctx, w := newIdleWatchdog(context.Background(), 20*time.Millisecond)
		defer w.Close()
		w.Arm()
		<-ctx.Done()

		err := classifyStreamReadError(context.Canceled, w)
		var idleErr *StreamIdleTimeoutError
		if !errors.As(err, &idleErr) {
			t.Fatalf("应判成空闲超时, got %v", err)
		}
		if idleErr.StreamRecoveryKind() != "stream_idle_timeout" {
			t.Fatalf("恢复类别 = %q", idleErr.StreamRecoveryKind())
		}
		// 关键：空闲超时**不能**被 errors.Is 认成 context.Canceled，
		// 否则上层的取消判定会先命中、拒绝重开。
		if errors.Is(err, context.Canceled) {
			t.Fatal("空闲超时不能暴露 context.Canceled 到错误链")
		}
	})
}

// isRetryableByKind 模拟内核的判定：只认显式声明的可恢复语义。
func isRetryableByKind(err error) bool {
	var r interface{ StreamRecoverable() bool }
	return errors.As(err, &r) && r.StreamRecoverable()
}

// TestIdleWatchdog_Disabled 验证 timeout<=0 时完全不干预。
func TestIdleWatchdog_Disabled(t *testing.T) {
	ctx, w := newIdleWatchdog(context.Background(), 0)
	defer w.Close()
	w.Arm()
	time.Sleep(30 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("禁用时不应取消 ctx")
	}
	if w.TimedOut() {
		t.Fatal("禁用时不应标记超时")
	}
}
