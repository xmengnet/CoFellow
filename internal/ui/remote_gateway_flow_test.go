package ui

// remote_gateway_flow_test.go：设置页「网关地址」的端到端行为（真点击）。
//
// 与 remote_gateway_settings_test.go 的分工：那边只验证草稿与渲染，
// 这里跑完整路径——点击输入框、打字、点保存，确认最终落盘 remote.json
// 的是**规范化后**的地址。这条路径串起了 UI 草稿、Controller.SetGateway
// 与隧道重启，任何一环写错都只会表现为界面「看起来保存了但连不上」。

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/remotehost"
	"liyp.cc/cofellow/internal/webapi"
)

// TestRemoteGatewaySettings_SavePersistsNormalizedURL 输入 `https://host` 保存后落盘 wss。
//
// 这是用户最真实的操作：从浏览器地址栏复制 `https://域名`，
// 而隧道只认 ws/wss（gorilla 的 Dialer 见到 https 直接 errMalformedURL）。
// 规范化必须在写盘前完成，否则用户会看到「保存成功」但永远连不上。
func TestRemoteGatewaySettings_SavePersistsNormalizedURL(t *testing.T) {
	useTempAppHome(t)

	// 独立的 remote.json：测试不碰真实凭据文件。
	path := filepath.Join(t.TempDir(), remote.RemoteFileName)
	restore := remote.SetStatePath(path)
	t.Cleanup(restore)

	ctrl := remotehost.NewController(webapi.Mounted{}, "", "", func(string, ...any) {})
	if _, err := ctrl.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.SetRemoteController(ctrl)
	app.OpenSettings(SettingsSectionRemote)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 点输入框本体：它没有 AutoFocus，点标签文字不会聚焦。
	// 输入框紧贴「保存」按钮左侧，宽度 280。
	saveRect, ok := tt.Find("保存")
	if !ok {
		t.Fatalf("保存 button not found; texts: %v", tt.Texts())
	}
	tt.ClickAt(saveRect.X-200, saveRect.Y+saveRect.H/2)
	tt.Frame()
	tt.Type("https://gw.example")
	tt.Frame()

	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click save: %v", err)
	}

	// 保存走后台协程 + dispatchUI：等到落盘为止（不依赖固定 sleep 时长）。
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := remote.Load()
		if err != nil {
			t.Fatalf("remote.Load: %v", err)
		}
		if st.Gateway != "" {
			if st.Gateway != "wss://gw.example/agent" {
				t.Fatalf("persisted Gateway = %q, want wss://gw.example/agent", st.Gateway)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gateway was not persisted; RemoteGatewayError = %q (draft %q)",
				app.RemoteGatewayError, app.RemoteGatewayDraft)
		}
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}

	// 输入框也要显示规范化后的值，否则用户以为没保存成功。
	app.mu.Lock()
	draft := app.RemoteGatewayDraft
	app.mu.Unlock()
	if draft != "wss://gw.example/agent" {
		t.Fatalf("draft after save = %q, want the normalized value", draft)
	}
}

// TestRemoteGatewaySettings_InvalidURLNotPersisted 非法地址不落盘、错误留在页面上。
func TestRemoteGatewaySettings_InvalidURLNotPersisted(t *testing.T) {
	useTempAppHome(t)

	path := filepath.Join(t.TempDir(), remote.RemoteFileName)
	restore := remote.SetStatePath(path)
	t.Cleanup(restore)

	ctrl := remotehost.NewController(webapi.Mounted{}, "", "", func(string, ...any) {})
	if _, err := ctrl.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	// 先放一个可用地址，验证失败时它不被破坏。
	if _, err := ctrl.SetGateway(t.Context(), "wss://good.example/agent"); err != nil {
		t.Fatalf("seed SetGateway: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.SetRemoteController(ctrl)
	app.OpenSettings(SettingsSectionRemote)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	saveRect, ok := tt.Find("保存")
	if !ok {
		t.Fatalf("保存 button not found; texts: %v", tt.Texts())
	}
	tt.ClickAt(saveRect.X-200, saveRect.Y+saveRect.H/2)
	tt.Frame()
	// 输入框里已有上一个可用地址：先全选再输入，否则是在末尾追加。
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Frame()
	tt.Type("ftp://bad.example")
	tt.Frame()

	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click save: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		app.mu.Lock()
		errMsg := app.RemoteGatewayError
		busy := app.RemoteGatewayBusy
		app.mu.Unlock()
		if errMsg != "" && !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected a validation error on the page; got %q", errMsg)
		}
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}

	st, err := remote.Load()
	if err != nil {
		t.Fatalf("remote.Load: %v", err)
	}
	if st.Gateway != "wss://good.example/agent" {
		t.Fatalf("persisted Gateway = %q, want the previous good value", st.Gateway)
	}

	// 错误必须落在页面上（toast 会消失，页面文案不会）。
	tt.Frame()
	found := false
	for _, text := range tt.Texts() {
		if text == "地址无效" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected 地址无效 row after failed save; texts: %v", tt.Texts())
	}
}
