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

// 分块卡片的展开按钮只展开这一块：不能像旧实现那样改开「条目全文」页签。
func TestKnowledgePage_ChunkCardExpandTogglesOnlyThatChunk(t *testing.T) {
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

	var data *KnowledgeChunksTabData
	for _, tab := range app.SidePaneTabs {
		if tab.Kind == SidePaneTabKnowledgeChunks {
			data, _ = tab.Data.(*KnowledgeChunksTabData)
		}
	}
	if data == nil || len(data.Chunks) == 0 {
		t.Fatalf("分块页签缺失: %+v", app.SidePaneTabs)
	}
	first := data.Chunks[0]
	if data.Expanded[first.ID] {
		t.Fatalf("分块默认应为折叠态")
	}

	if err := tt.Click("Toggle chunk expansion"); err != nil {
		t.Fatalf("找不到分块展开按钮: %v", err)
	}
	tt.Frame()
	if !data.Expanded[first.ID] {
		t.Fatalf("点击展开按钮后应展开本块")
	}
	if len(app.SidePaneTabs) != 1 {
		t.Fatalf("展开应就地展开，不应新增页签；当前页签: %d 个", len(app.SidePaneTabs))
	}

	if err := tt.Click("Toggle chunk expansion"); err != nil {
		t.Fatalf("再次点击展开按钮失败: %v", err)
	}
	tt.Frame()
	if data.Expanded[first.ID] {
		t.Fatalf("再次点击应收起本块")
	}
}

// 知识库视图里打开的 Chunks 侧栏归属于知识库本身：
// 切到对话等其它功能时不能带过去，切回知识库时按快照恢复。
func TestKnowledgePage_ChunksPaneScopedToKnowledgeView(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "库", "")
	item, err := svc.ImportText(ctx, base.ID, "长文", strings.Repeat("分块正文。", 30))
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	app.OpenKnowledgeBase(base.ID)
	app.OpenKnowledgeChunks(item.ID)
	if !app.SidePaneOpen {
		t.Fatalf("打开 Chunks 后侧栏应展开")
	}

	tt := ui.NewTester(app.View, 1180, 820)
	tt.Frame()

	app.ActiveTab = 0 // 切到对话主视图
	tt.Frame()
	if app.SidePaneOpen {
		t.Fatalf("离开知识库后侧栏不应继续显示 Chunks")
	}
	if len(app.SidePaneTabs) != 0 {
		t.Fatalf("离开知识库后当前会话侧栏不应残留知识库页签")
	}

	app.ActiveTab = 3 // 回到知识库
	tt.Frame()
	if !app.SidePaneOpen {
		t.Fatalf("回到知识库应恢复之前打开的 Chunks 侧栏")
	}
	if len(app.SidePaneTabs) != 1 || app.SidePaneTabs[0].Kind != SidePaneTabKnowledgeChunks {
		t.Fatalf("恢复的页签不匹配: %+v", app.SidePaneTabs)
	}
}
