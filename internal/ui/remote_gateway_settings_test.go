package ui

// remote_gateway_settings_test.go：设置页「网关地址」可编辑行的行为。
//
// 为什么这条路径值得单独测：它是**唯一**让用户改网关地址的入口
// （此前只能重新编译或手改 remote.json），而它有三个容易写错的地方：
//
//  1. 草稿同步：设置页每秒刷新一次远控状态，若每次都把磁盘值灌回输入框，
//     用户打字打到一半的内容会被冲掉；删空输入框（合法操作：不连网关）
//     又会被「看起来像没填」的磁盘值刷回来。
//  2. 落盘格式：必须存成隧道能拨的 ws/wss，而不是用户原样输入的
//     `https://host`（gorilla 只认 ws/wss，否则无限重连失败）。
//  3. 校验失败不能污染已保存配置。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/remotehost"
)

// newRemoteSettingsTestApp 构造一个只接线了远控控制器的测试 App。
//
// 不注入 RemoteCtrl 时设置页也能渲染（renderSettingsRemote 只是读缓存），
// 但「保存地址」按钮需要控制器才有效——这里只覆盖渲染与草稿同步，
// 落盘语义由 internal/remotehost 的 SetGateway 测试负责。
func newRemoteSettingsTestApp(t *testing.T) *ChatApp {
	t.Helper()
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionRemote)
	return app
}

// TestRemoteGatewaySettings_RendersEditableRow 设置页必须有可编辑的网关地址行。
//
// 曾经的实现只有一行只读的「网关」+ 复制按钮，用户看到「网关离线」
// 却没有任何地方能改地址。
func TestRemoteGatewaySettings_RendersEditableRow(t *testing.T) {
	app := newRemoteSettingsTestApp(t)
	app.mu.Lock()
	app.RemoteStatus = remotehost.Status{GatewayURL: "wss://gw.example/agent"}
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("网关地址"); !ok {
		t.Fatalf("expected editable 网关地址 row; texts: %v", tt.Texts())
	}
	if _, ok := tt.Find("保存"); !ok {
		t.Fatalf("expected 保存 button next to the gateway input; texts: %v", tt.Texts())
	}
}

// TestRemoteGatewaySettings_DraftFollowsSavedValue 用户没动过时，草稿跟随磁盘值。
//
// 地址可能被另一个入口改掉（cli/另一窗口/手改文件），设置页要能反映出来。
func TestRemoteGatewaySettings_DraftFollowsSavedValue(t *testing.T) {
	app := newRemoteSettingsTestApp(t)

	app.syncRemoteGatewayDraft("wss://a.example/agent")
	app.mu.Lock()
	got := app.RemoteGatewayDraft
	app.mu.Unlock()
	if got != "wss://a.example/agent" {
		t.Fatalf("draft = %q, want the saved value", got)
	}

	app.syncRemoteGatewayDraft("wss://b.example/agent")
	app.mu.Lock()
	got = app.RemoteGatewayDraft
	app.mu.Unlock()
	if got != "wss://b.example/agent" {
		t.Fatalf("draft = %q, want to follow the new saved value", got)
	}
}

// TestRemoteGatewaySettings_DraftDoesNotClobberEditing 正在编辑的草稿不能被刷新冲掉。
//
// 这是本行最容易出的 bug：设置页 1 秒一次完整刷新（remoteStatusRefresh），
// 若同步逻辑不看脏状态，用户打到一半的地址会被磁盘值覆盖。
func TestRemoteGatewaySettings_DraftDoesNotClobberEditing(t *testing.T) {
	app := newRemoteSettingsTestApp(t)

	app.syncRemoteGatewayDraft("wss://a.example/agent")

	// 用户开始改：草稿与「已保存值」脱钩。
	app.mu.Lock()
	app.RemoteGatewayDraft = "wss://partially-typ"
	app.mu.Unlock()

	app.syncRemoteGatewayDraft("wss://a.example/agent")
	app.mu.Lock()
	got := app.RemoteGatewayDraft
	app.mu.Unlock()
	if got != "wss://partially-typ" {
		t.Fatalf("draft = %q, want the user's in-progress text", got)
	}
}

// TestRemoteGatewaySettings_EmptyDraftSurvivesRefresh 删空是合法编辑，不能被刷回。
//
// 空串的语义是「不连网关，只保留本机服务」。如果同步逻辑只判断
// 「草稿 == 已保存值」，用户清空后草稿会立刻被磁盘值填回去，
// 表现为「删不掉」。
func TestRemoteGatewaySettings_EmptyDraftSurvivesRefresh(t *testing.T) {
	app := newRemoteSettingsTestApp(t)

	app.syncRemoteGatewayDraft("wss://a.example/agent")

	// 用户选中全部内容并按 Delete。
	app.mu.Lock()
	app.RemoteGatewayDraft = ""
	app.mu.Unlock()

	app.syncRemoteGatewayDraft("wss://a.example/agent")
	app.mu.Lock()
	got := app.RemoteGatewayDraft
	app.mu.Unlock()
	if got != "" {
		t.Fatalf("draft = %q, want empty (user cleared it)", got)
	}
}

// TestRemoteGatewaySettings_ReopenDiscardsUnsavedEdit 重新打开设置要丢弃未保存的编辑。
//
// 场景：用户清空输入框 → 不保存 → 离开 → 再进来。若草稿被保留，
// 输入框看起来是空的（像是「没配网关」），而磁盘上仍有地址；
// 用户随手点保存就会把可用配置清掉。
func TestRemoteGatewaySettings_ReopenDiscardsUnsavedEdit(t *testing.T) {
	app := newRemoteSettingsTestApp(t)

	app.syncRemoteGatewayDraft("wss://a.example/agent")
	app.mu.Lock()
	app.RemoteGatewayDraft = "wss://unsaved-typo"
	app.mu.Unlock()

	// 关闭再打开设置：OpenSettings 会置哨兵，下一帧按磁盘值重灌。
	app.CloseSettings()
	app.OpenSettings(SettingsSectionRemote)
	app.syncRemoteGatewayDraft("wss://a.example/agent")

	app.mu.Lock()
	got := app.RemoteGatewayDraft
	app.mu.Unlock()
	if got != "wss://a.example/agent" {
		t.Fatalf("draft = %q, want the saved value after reopening settings", got)
	}
}

// TestRemoteGatewaySettings_LayoutInsidePanel 地址行必须画在可视区内、不被裁掉。
//
// 曾经的坑（设置页 §10）：内容超长时底部元素被裁到窗口外，既点不到也滚不到。
// 这一行是远控页里唯一需要用户输入的地方，被裁等于「地址改不了」——
// 而它的位置在卡片中部，窗口一矮就最先遭殃。
func TestRemoteGatewaySettings_LayoutInsidePanel(t *testing.T) {
	app := newRemoteSettingsTestApp(t)
	app.mu.Lock()
	app.RemoteStatus = remotehost.Status{GatewayURL: "wss://gw.example/agent"}
	app.mu.Unlock()

	const winW, winH = 1180, 720
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	rect, ok := tt.Find("网关地址")
	if !ok {
		t.Fatalf("网关地址 row not found; texts: %v", tt.Texts())
	}
	if rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("网关地址 row has empty rect: %+v", rect)
	}
	if rect.X < 0 || rect.Y < 0 || rect.X+rect.W > winW || rect.Y+rect.H > winH {
		t.Fatalf("网关地址 row at %+v is outside the %dx%d window", rect, winW, winH)
	}

	saveRect, ok := tt.Find("保存")
	if !ok {
		t.Fatalf("保存 button not found; texts: %v", tt.Texts())
	}
	if saveRect.X+saveRect.W > winW || saveRect.Y+saveRect.H > winH {
		t.Fatalf("保存 button at %+v is clipped by the window", saveRect)
	}
}

// TestRemoteGatewaySettings_ErrorIsShown 校验失败时错误要落在页面上。
//
// 只弹一次 toast 不够：toast 几秒后消失，用户回头看这一行时
// 已经不知道刚才为什么没保存。
func TestRemoteGatewaySettings_ErrorIsShown(t *testing.T) {
	app := newRemoteSettingsTestApp(t)
	app.mu.Lock()
	app.RemoteStatus = remotehost.Status{GatewayURL: "wss://gw.example/agent"}
	app.RemoteGatewayError = "remotehost: 网关地址必须是 ws/wss/http/https"
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	found := false
	for _, text := range tt.Texts() {
		if strings.Contains(text, "网关地址必须是 ws/wss") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected gateway error text on page; texts: %v", tt.Texts())
	}
}
