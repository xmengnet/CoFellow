package ui

import (
	"strings"
	"testing"
)

// NotifySecondInstance 必须把一条提示排进队列，且不 panic。
//
// 这是单实例体验的一环：第二个实例被合并后，如果前台毫无反馈，
// 用户会以为程序没启动。宿主在 App.OnSecondInstance 里调用它。
func TestNotifySecondInstanceQueuesToast(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	if len(app.toasts) != 0 {
		t.Fatalf("新应用不应有排队提示，得到 %d 条", len(app.toasts))
	}

	app.NotifySecondInstance()

	if len(app.toasts) != 1 {
		t.Fatalf("应排入 1 条提示，得到 %d 条", len(app.toasts))
	}
	got := app.toasts[0]
	if got.title == "" {
		t.Fatal("提示标题不能为空：它是用户唯一能看到的反馈")
	}
	if !strings.Contains(got.description, "前台") {
		t.Fatalf("描述应说明已切到前台，实际为 %q", got.description)
	}
	// 「没有重复启动」之类的措辞是进程层面的实现细节，用户不需要知道。
	for _, banned := range []string{"重复启动", "进程"} {
		if strings.Contains(got.description, banned) {
			t.Fatalf("描述不应包含实现细节 %q，实际为 %q", banned, got.description)
		}
	}
}
