package remotehost

// main_test.go：包级测试隔离——任何测试都不可能写到真实的 remote.json。
//
// # 为什么需要这道防线
//
// 曾经发生过一次真实事故：一个测试（后已删除）直接
// `ctrl.state.Gateway = httptestServer.URL` 后写盘，而它没调 SetStatePath，
// 于是把 `http://127.0.0.1:<随机端口>` 与一台假设备写进了用户的
// ~/.cofellow/remote.json。后果：
//
//   - 桌面界面把网关显示成那个假地址；
//   - 配对 URL 拼不出来（http:// 的网关地址在当时不被接受）→ 二维码失败；
//   - 状态永远「网关离线」，因为那个端口上根本没有网关。
//
// 逐个测试加 SetStatePath 是靠不住的：新加的测试很容易漏。
// TestMain 在**所有测试运行前**就把路径重定向到临时目录，
// 从根上让「写真实文件」变成不可能。
//
// 如果某个测试需要自己的临时文件，它仍可调 SetStatePath（会覆盖这里的值，
// 并在 t.Cleanup 里恢复到这里设定的路径）。

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/remote"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cofellow-remotehost-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "remotehost: create temp dir: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)

	restore := remote.SetStatePath(filepath.Join(dir, remote.RemoteFileName))
	defer restore()

	os.Exit(m.Run())
}
