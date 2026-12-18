package ui

import (
	"os"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestMain 把整个 ui 包的应用根目录钉在一个临时目录里。
//
// 背景：此前只有部分用例各自 SetCustomAppHome，其余用例（NewChatApp 相关）
// 会把 projects.json / ui-state.json 直接写进真实的 ~/.cofellow；
// 且 rememberProjectExecutionLocked 等项目偏好用后台 goroutine 落盘，
// 会在用例 cleanup 还原 AppHome 之后才真正写入，逐用例隔离也兜不住。
//
// 因此退出前不还原 AppHome：还原的瞬间正好会打开「写回真实目录」的窗口，
// 仍在运行的落盘 goroutine 就趁机写进 ~/.cofellow（实测每分钟级的残留）。
// 进程马上退出，钉死的临时路径不还原也不会影响任何后续测试进程。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cofellow-ui-test-home-*")
	if err != nil {
		panic(err)
	}
	config.SetCustomAppHome(dir)
	// 打开插件市场时自动拉远程目录会开后台 goroutine 写 UI 状态
	// （测试的 dispatcher 是同步直通，写就落在非渲染线程上），并与真实
	// 网络耦合。整包关掉；需要验证拉取的用例自己调 FetchCatalogs。
	autoFetchCatalogsOnOpen = false

	code := m.Run()

	// 等全部后台异步写盘真正完成再删临时目录。
	// 曾经用固定 time.Sleep(100ms) 兜底，一旦某个写盘路径变慢（例如
	// 退出时多做一次 WAL checkpoint），就会在 RemoveAll 之后仍往里写，
	// 表现为 TempDir cleanup 报 "directory not empty" 的偶发失败。
	// WaitBackgroundWrites 是按完成信号等待，不依赖时长。
	WaitBackgroundWrites()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
