package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 宿主没有启用知识库时，页面必须给出明确说明，而不是空白或可点但无结果的按钮。
func TestKnowledgePage_UnavailableService(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = nil
	app.OpenKnowledgePage()

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")

	if !strings.Contains(joined, "知识库不可用") {
		t.Fatalf("expected an unavailable notice, got: %s", joined)
	}
	for _, text := range tt.Texts() {
		if text == "新建知识库" {
			t.Fatal("服务缺席时不应渲染新建入口")
		}
	}
}
