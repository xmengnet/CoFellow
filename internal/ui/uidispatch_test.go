package ui

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// testUIDispatcher 用生产的线程语义投递 UI 闭包：后台轮次协程只入队，
// 测试主协程在每次渲染前统一执行（等价于 win.Update 的 post 到 UI 循环）。
//
// 为什么需要它：无头测试常用 `app.Dispatcher = func(fn func()) { fn() }`，
// 这会让 OnStarted / OnFinished / 流式增量的闭包直接在轮次协程上执行；
// 而渲染（tt.Frame / tt.Click）在测试主协程上不持 app.mu 读 ChatMessageItem，
// 两者并发就会触发 -race 数据竞争。生产里两者都在 UI 事件循环上串行，
// 不存在这个问题，因此这类竞争是测试夹具的失真空，不是产品缺陷。
//
// 用法：
//
//	disp := &testUIDispatcher{}
//	app.Dispatcher = disp.Post
//	tt := ui.NewTesterWith(disp.View(app.View), w, h, opts)
//	waitForTurnIdlePumping(t, app, disp.Drain)
type testUIDispatcher struct {
	mu      sync.Mutex
	pending []func()
}

// Post 是 ChatApp.Dispatcher 的实现：只入队，不执行。
func (d *testUIDispatcher) Post(fn func()) {
	if fn == nil {
		return
	}
	d.mu.Lock()
	d.pending = append(d.pending, fn)
	d.mu.Unlock()
}

// Drain 在当前协程执行所有排队闭包。闭包内部可能继续 Post（例如收尾里
// 再派发一次重绘），循环到队列清空为止。
func (d *testUIDispatcher) Drain() {
	for {
		d.mu.Lock()
		fns := d.pending
		d.pending = nil
		d.mu.Unlock()
		if len(fns) == 0 {
			return
		}
		for _, fn := range fns {
			fn()
		}
	}
}

// View 包装 app.View：每帧构建前先排空投递队列，
// 保证「状态变更」与「渲染」永远在同一个协程上先后发生。
func (d *testUIDispatcher) View(view func(*ui.Context)) func(*ui.Context) {
	return func(c *ui.Context) {
		d.Drain()
		view(c)
	}
}

// WaitPending 等待后台协程把闭包投递进来并执行，直到队列为空。
// 用于「导入」这类真正在 goroutine 里干活、完成后才 dispatch 的路径：
// Drain 只消费此刻已入队的闭包，后台还没跑完时会立即返回。
func (d *testUIDispatcher) WaitPending(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		pending := len(d.pending)
		d.mu.Unlock()
		if pending > 0 {
			d.Drain()
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("timed out waiting for dispatched callback")
}
