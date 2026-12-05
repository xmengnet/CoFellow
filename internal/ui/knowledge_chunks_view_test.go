package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 分块面板渲染不应 panic；长正文被限制预览行数（靠渲染成功 + 存在条目名兜底）。
func TestKnowledgePage_ChunksViewRenders(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "库", "")
	long := strings.Repeat("差旅报销需在出差结束后七个工作日内提交审批，逾期需说明原因。", 40)
	item, err := svc.ImportText(ctx, base.ID, "长文", long)
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	app.OpenKnowledgeBase(base.ID)
	app.OpenKnowledgeChunks(item.ID)

	tt := ui.NewTester(app.View, 1180, 820)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "长文") {
		t.Fatalf("chunks view should show item title; got: %s", joined)
	}
}
