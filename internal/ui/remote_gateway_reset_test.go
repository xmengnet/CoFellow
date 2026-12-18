package ui

// remote_gateway_reset_test.go：网关地址「恢复默认」的显现条件与真实点击。
//
// 为什么这个按钮的**显现条件**比按钮本身更值得测：
//
//   - 拿草稿比较会让按钮在用户只是打字改了一半时冒出来，点一下就把输入丢掉；
//   - 拿未规范化的默认值比较，`GATEWAY_URL=域名` 与保存后的
//     `wss://域名/agent` 会被当成两个不同的值，按钮该隐藏时不隐藏（永远亮着）；
//   - 默认值为空（公开仓库、构建时没注入）时不该提供重置——没有「默认」可回。

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/remotehost"
	"liyp.cc/cofellow/internal/webapi"
)

// withBuiltinGateway 临时替换构建期默认网关地址（模拟不同打包方的产物）。
func withBuiltinGateway(t *testing.T, url string) {
	t.Helper()
	prev := remotehost.DefaultGatewayURL
	remotehost.DefaultGatewayURL = url
	t.Cleanup(func() { remotehost.DefaultGatewayURL = prev })
}

// renderRemoteSettingsWithGateway 渲染远控设置页并返回 tester。
func renderRemoteSettingsWithGateway(t *testing.T, gatewayURL string) (*ui.Tester, *ChatApp) {
	t.Helper()
	app := newRemoteSettingsTestApp(t)
	app.mu.Lock()
	app.RemoteStatus = remotehost.Status{GatewayURL: gatewayURL}
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	return tt, app
}

// TestRemoteGatewaySettings_ResetHiddenWhenAtDefault 已在默认值时不该显示重置。
func TestRemoteGatewaySettings_ResetHiddenWhenAtDefault(t *testing.T) {
	// 打包者只填域名：比较前必须规范化，否则永远判成「偏离默认」。
	withBuiltinGateway(t, "gw.example")

	tt, _ := renderRemoteSettingsWithGateway(t, "wss://gw.example/agent")
	if _, ok := tt.Find("恢复默认"); ok {
		t.Fatalf("恢复默认 must be hidden when the saved gateway already equals the default")
	}
}

// TestRemoteGatewaySettings_ResetShownWhenCustomized 偏离默认值时显示重置。
func TestRemoteGatewaySettings_ResetShownWhenCustomized(t *testing.T) {
	withBuiltinGateway(t, "wss://gw.example/agent")

	tt, _ := renderRemoteSettingsWithGateway(t, "wss://custom.example/agent")
	if _, ok := tt.Find("恢复默认"); !ok {
		t.Fatalf("expected 恢复默认 button when the saved gateway differs; texts: %v", tt.Texts())
	}
}

// TestRemoteGatewaySettings_ResetHiddenWithoutBuiltinDefault 没有默认值时不提供重置。
func TestRemoteGatewaySettings_ResetHiddenWithoutBuiltinDefault(t *testing.T) {
	withBuiltinGateway(t, "")

	tt, _ := renderRemoteSettingsWithGateway(t, "wss://custom.example/agent")
	if _, ok := tt.Find("恢复默认"); ok {
		t.Fatalf("恢复默认 must be hidden when the build has no default gateway")
	}
}

// TestRemoteGatewaySettings_ResetIgnoresInProgressDraft 只是改了一半草稿时按钮不冒出来。
//
// 重置的语义是「把已保存的配置改回默认」。若拿草稿比较，用户在输入框里
// 多打一个字符就会看到「恢复默认」跳出来，点一下把输入全丢掉。
func TestRemoteGatewaySettings_ResetIgnoresInProgressDraft(t *testing.T) {
	withBuiltinGateway(t, "wss://gw.example/agent")

	app := newRemoteSettingsTestApp(t)
	app.mu.Lock()
	app.RemoteStatus = remotehost.Status{GatewayURL: "wss://gw.example/agent"} // 已保存 = 默认
	app.RemoteGatewayDraft = "wss://gw.example/agent/typing"                   // 用户正在编辑
	app.remoteGatewayDraftFor = "wss://gw.example/agent"                       // 与已保存值对应
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("恢复默认"); ok {
		t.Fatalf("恢复默认 must depend on the saved value, not the in-progress draft")
	}
}

// TestRemoteGatewaySettings_ResetRowFitsNarrowWindows 加宽后的一行在窄窗口里仍放得下。
//
// 这一行现在是「输入框 + 恢复默认 + 保存」三个控件并排。设置面板在 900 宽的
// 窗口里内容列只有约 700，控件总宽一旦超了就会被压扁或挤出可视区——
// 而这是远控页里唯一需要用户输入的地方，挤坏等于改不了地址。
func TestRemoteGatewaySettings_ResetRowFitsNarrowWindows(t *testing.T) {
	withBuiltinGateway(t, "wss://gw.example/agent")

	for _, winW := range []int{900, 1000, 1180, 1440} {
		app := newRemoteSettingsTestApp(t)
		app.mu.Lock()
		app.RemoteStatus = remotehost.Status{GatewayURL: "wss://custom.example/agent"}
		app.mu.Unlock()

		tt := ui.NewTesterWith(app.View, winW, 800, ui.TesterOptions{Dark: true})
		tt.Frame()

		reset, ok := tt.Find("恢复默认")
		if !ok {
			t.Fatalf("winW=%d: 恢复默认 not found", winW)
		}
		save, ok := tt.Find("保存")
		if !ok {
			t.Fatalf("winW=%d: 保存 not found", winW)
		}
		// 两个按钮都要完整落在窗口内，且不能重叠。
		for _, r := range []struct {
			name string
			rect ui.Rect
		}{{"恢复默认", reset}, {"保存", save}} {
			if right := r.rect.X + r.rect.W; right > float32(winW) {
				t.Errorf("winW=%d: %s right edge %.1f exceeds window width", winW, r.name, right)
			}
		}
		if right := reset.X + reset.W; right > save.X {
			t.Errorf("winW=%d: 恢复默认 overlaps 保存 (%.1f > %.1f)", winW, right, save.X)
		}
	}
}

// TestRemoteGatewaySettings_ResetClickRestoresDefault 真点击：配置回到默认值并落盘。
func TestRemoteGatewaySettings_ResetClickRestoresDefault(t *testing.T) {
	useTempAppHome(t)
	withBuiltinGateway(t, "gw.example") // 打包者只填域名

	path := filepath.Join(t.TempDir(), remote.RemoteFileName)
	restore := remote.SetStatePath(path)
	t.Cleanup(restore)

	ctrl := remotehost.NewController(webapi.Mounted{}, "", "", func(string, ...any) {})
	if _, err := ctrl.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, err := ctrl.SetGateway(t.Context(), "wss://custom.example/agent"); err != nil {
		t.Fatalf("seed SetGateway: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.SetRemoteController(ctrl)
	app.OpenSettings(SettingsSectionRemote)
	// 用控制器的真实状态渲染，确保 showReset 的判定来自磁盘值。
	app.remoteRefreshNow()

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("恢复默认"); err != nil {
		t.Fatalf("click reset: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := remote.Load()
		if err != nil {
			t.Fatalf("remote.Load: %v", err)
		}
		if st.Gateway == "wss://gw.example/agent" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gateway not reset; persisted %q, error %q", st.Gateway, app.RemoteGatewayError)
		}
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}

	// 输入框也要显示默认值（用户要能看见「重置成了什么」）。
	//
	// 草稿不是点击那一刻直接赋值的：落盘先变，UI 由刷新链路
	// （syncRemoteGatewayDraft）跟上。这里按「刷新 → 再读」轮询，
	// 别赌后台刷新与断言谁先到——CI 上就是慢在这一步。
	deadline = time.Now().Add(3 * time.Second)
	for {
		app.remoteRefreshNow()
		app.mu.Lock()
		draft := app.RemoteGatewayDraft
		app.mu.Unlock()
		if draft == "wss://gw.example/agent" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("draft after reset = %q, want the default", draft)
		}
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}

	// 重置之后按钮应当消失（配置已回到默认）。等远控状态刷新到位。
	deadline = time.Now().Add(3 * time.Second)
	for {
		app.remoteRefreshNow()
		tt.Frame()
		if _, ok := tt.Find("恢复默认"); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("恢复默认 still visible after a successful reset")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
