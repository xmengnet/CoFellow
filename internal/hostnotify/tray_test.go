package hostnotify

import (
	"testing"

	"liyp.cc/cofellow/internal/notify"
)

// TestTrayIconEmbedded 托盘图标必须嵌进二进制：单文件分发时不能依赖
// 资源目录存在，否则用户装到没有 assets/ 的位置就没有图标。
func TestTrayIconEmbedded(t *testing.T) {
	if len(trayIcon32) == 0 {
		t.Fatal("tray icon was not embedded")
	}
	// PNG magic：前 8 字节固定，嵌错文件（比如嵌成 SVG）时能立刻发现。
	if string(trayIcon32[:4]) != "\x89PNG" {
		t.Fatalf("embedded icon is not a PNG, first bytes %q", trayIcon32[:4])
	}
}

// TestParseNotificationIDForTrayClick 点击托盘里的任务后要能拿到会话 ID。
// 这里复用通知 ID 的解析（两条信道的路由信息格式一致）。
func TestParseNotificationIDForTrayClick(t *testing.T) {
	id := notify.NotificationID(notify.Message{
		SessionID: "sess_1",
	})
	parsed, ok := notify.ParseNotificationID(id)
	if !ok || parsed.SessionID != "sess_1" {
		t.Fatalf("notification id round trip failed: %q → %+v ok=%v", id, parsed, ok)
	}
}

// TestTrayTaskLimitIsSmall 托盘菜单的最近任务条数必须是小数字：
// 它是快捷入口而不是任务管理器，条数过多反而难找。
func TestTrayTaskLimitIsSmall(t *testing.T) {
	if TrayTaskLimit <= 0 || TrayTaskLimit > 8 {
		t.Fatalf("TrayTaskLimit = %d, want 1..8 (a short quick-access list)", TrayTaskLimit)
	}
}
