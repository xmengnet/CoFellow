package ui

import (
	"os"
	"testing"
	"time"

	"zcode-go/internal/config"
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

	code := m.Run()

	// 兜底吞掉退出瞬间仍在排队的写盘：给后台 goroutine 一点时间落完，
	// 免得它们在下一次运行里落到别的路径。
	time.Sleep(100 * time.Millisecond)
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
