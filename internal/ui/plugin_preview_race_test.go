package ui

import (
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/plugin"
)

// 本文件回归「后台预览回填与界面渲染的数据竞争」。
//
// 现象（-race 检测到，2026-12-04 排查）：
//
//	Read at  app.PluginStoreState.PreviewLoading   (plugin_store_view.go:1192)
//	Write at app.PluginStoreState.PreviewLoading   (plugin_store.go:251)
//
// 根因不是「少了一把锁」，而是 Dispatcher 的语义在测试路径上被悄悄换掉了：
//
//   - 生产环境：Dispatcher = win.Update，闭包在主事件循环上执行，与渲染
//     同一条协程串行，所以凭空看是安全的；
//   - NewChatApp(..., nil)：回落到 func(fn func()) { fn() }，闭包**就地**
//     在后台 goroutine 里执行，与测试的渲染协程并发访问 PluginStoreState。
//
// 因此真实故障面是「任何没有传 dispatcher 的宿主」——它会直接读写渲染态。
// 修复方向是让后台回填不再依赖调度器语义：写入走一把专用锁，渲染侧在
// 取快照时持同一把锁。

// TestStartPluginPreview_ConcurrentRender 后台回填与渲染并发时不得有竞争。
//
// 用 nil dispatcher 复现最坏的宿主形态（闭包就地执行），并让渲染循环
// 持续跑帧，把「后台写入」与「读渲染态」强制重叠。
func TestStartPluginPreview_ConcurrentRender(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	defer WaitBackgroundWrites()

	app.OpenPluginStore()

	// 直接把状态推进「预览中」：这里要复现的是并发读写，
	// 不需要真的联网下载（startPluginPreview 会打网络，测试里不稳定）。
	app.setPluginPreviewLoading(true)

	stop := make(chan struct{})
	var wg sync.WaitGroup

	// 渲染协程：持续读 PluginStoreState（详情页每帧都会读这些字段）。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = app.pluginPreviewSnapshot()
		}
	}()

	// 写入协程：模拟后台预览回来后的回填。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			app.applyPluginPreview(pluginPreviewResult{
				Loading:  i%2 == 0,
				Commands: []string{"cmd"},
			})
			time.Sleep(time.Microsecond)
		}
	}()

	// 给两个协程足够的重叠时间。
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
}

// TestPluginPreviewSnapshot_MatchesState 快照必须反映当前状态（修复后引入的读锁不改变语义）。
func TestPluginPreviewSnapshot_MatchesState(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	app.applyPluginPreview(pluginPreviewResult{Loading: true, Error: "boom"})
	snap := app.pluginPreviewSnapshot()
	if !snap.Loading {
		t.Error("Loading = false, want true")
	}
	if snap.Error != "boom" {
		t.Errorf("Error = %q, want boom", snap.Error)
	}

	app.applyPluginPreview(pluginPreviewResult{Loading: false})
	snap = app.pluginPreviewSnapshot()
	if snap.Loading {
		t.Error("Loading = true after clear")
	}
	if snap.Error != "" {
		t.Errorf("Error = %q, want empty", snap.Error)
	}
}

// TestPluginPreviewTokenInvalidatedOnSwitch 切换插件后旧预览 token 必须失效。
//
// 串台判断从普通字段 SelectedPluginID 换成原子 previewToken：原字段读方是
// 后台协程、写方是主线程，nil dispatcher 下会被 -race 抓到（本包并发用例覆盖）。
func TestPluginPreviewTokenInvalidatedOnSwitch(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()

	entry := plugin.MarketplaceEntry{Name: "preview-token-fixture"}
	app.startPluginPreview(entry)
	staleToken := app.PluginStoreState.previewToken.Load()

	app.OpenPluginDetail(plugin.MarketplaceEntry{Name: "another-plugin"})
	if got := app.PluginStoreState.previewToken.Load(); got == staleToken {
		t.Fatal("switching plugins must invalidate the in-flight preview token")
	}
}
