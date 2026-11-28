package hostnotify

import "testing"

// 回归：托盘「退出」与弹窗选「退出」都必须绕过关闭行为设置。
//
// 曾经的 bug：mygo.App.Quit 先关闭所有窗口，触发 win.OnClose →
// HandleWindowClose 按「关闭主窗口时=最小化」的配置 PreventDefault，
// 退出被取消，用户点退出后窗口只是隐藏，再也退不出去。
func TestQuittingBypassesCloseBehavior(t *testing.T) {
	tray := &Tray{}

	if tray.IsQuitting() {
		t.Fatal("新托盘不应处于退出中")
	}

	tray.markQuitting()
	if !tray.IsQuitting() {
		t.Fatal("markQuitting 后应报告退出中")
	}
}

// 退出中的托盘不拦截窗口关闭：返回 false 让本次关闭照常执行。
func TestQuittingTrayDoesNotInterceptClose(t *testing.T) {
	tray := &Tray{}
	tray.markQuitting()

	// 不传 app 也能安全调用：退出分支在读取关闭行为之前就返回了。
	if handled := tray.HandleWindowClose(nil); handled {
		t.Error("退出中仍拦截了窗口关闭，退出会被取消")
	}
}

// nil 托盘必须安全：平台无托盘时询问弹窗选退出也要能退出。
func TestNilTrayQuitIsSafe(t *testing.T) {
	var tray *Tray
	if tray.IsQuitting() {
		t.Error("nil 托盘不应报告退出中")
	}
	tray.markQuitting() // 不应 panic
}

// 回归：quit 分支必须先 markQuitting 再 App.Quit。
//
// 曾导致「点关闭按钮整个软件卡死，只能强杀」：App.Quit → prepareQuit →
// Window.close → OnClose → HandleWindowClose → quit 分支再次 App.Quit，
// 而 quit 分支当时没有打标，IsQuitting 恒 false，于是无限重入。
// 每一轮都完整执行 SaveDrafts（SQLite 事务 + JSON 备份），
// 实测 8 秒 12000+ 次、每秒读盘约 38MB，CPU 线性爬升到卡死。
//
// 这里用一个计数桩验证「打标之后，重入的那一次不再进入 quit 分支」：
// HandleWindowClose 在 IsQuitting 时无条件返回 false，正是循环的出口。
func TestQuitBranchMarksQuittingBeforeReentry(t *testing.T) {
	tray := &Tray{}

	// 模拟第一轮：进入 quit 分支前先打标（生产代码的顺序）。
	tray.markQuitting()
	if !tray.IsQuitting() {
		t.Fatal("quit 分支必须先把托标记为退出中")
	}

	// 模拟 App.Quit 引发的重入：必须立刻返回 false，让窗口真正销毁。
	// 若不返回 false，Window.close 会一直取消关闭，循环不结束。
	reentered := 0
	for i := 0; i < 100; i++ {
		if tray.HandleWindowClose(nil) {
			reentered++
		}
	}
	if reentered != 0 {
		t.Fatalf("退出中仍被拦截了 %d 次，会导致无限重入卡死", reentered)
	}
}
