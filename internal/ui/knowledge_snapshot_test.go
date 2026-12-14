package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/knowledge"
)

// TestKnowledgePageSnapshot 导出知识库列表页与条目页快照，用于版式回归与视觉验收。
func TestKnowledgePageSnapshot(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "员工手册", "公司制度、差旅与假期")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "差旅制度.md",
		"# 差旅制度\n\n员工出差住宿费标准为每晚 600 元，需提前在 OA 提交申请。\n\n# 年假制度\n\n入职满一年的员工享有 5 天年假。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc

	app.OpenKnowledgePage()
	list := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	list.Frame()
	time.Sleep(30 * time.Millisecond)
	list.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_list.png"), list.Image())

	app.OpenKnowledgeBase(base.ID)
	app.KnowledgePage.Query = "住宿费标准"
	app.SearchKnowledge()
	detail := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	detail.Frame()
	time.Sleep(30 * time.Millisecond)
	detail.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_detail.png"), detail.Image())
}

// TestKnowledgeRecallSnapshot 导出召回测试页签的快照：命中卡片是调参主界面，
// 版式回归需要单独覆盖（列表页/资料页由 TestKnowledgePageSnapshot 覆盖）。
func TestKnowledgeRecallSnapshot(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "员工手册", "公司制度、差旅与假期")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	for _, doc := range []struct{ title, content string }{
		{"差旅制度.md", "# 差旅制度\n\n员工出差住宿费标准为每晚 600 元，需提前在 OA 提交申请。"},
		{"年假制度.md", "# 年假制度\n\n入职满一年的员工享有 5 天年假，可跨年顺延。"},
		{"报销流程.md", "# 报销流程\n\n差旅结束后 10 个工作日内提交发票与行程单。"},
	} {
		if _, err := svc.ImportText(ctx, base.ID, doc.title, doc.content); err != nil {
			t.Fatalf("ImportText(%s): %v", doc.title, err)
		}
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	app.OpenKnowledgeBase(base.ID)
	app.KnowledgePage.DetailTab = 1
	app.KnowledgePage.Query = "住宿费标准"
	app.SearchKnowledge()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_recall.png"), tt.Image())
}

// TestKnowledgeListGridSnapshot 多库时的卡片网格快照：验证 2~3 列布局与卡片等高。
func TestKnowledgeListGridSnapshot(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	specs := []struct{ name, desc string }{
		{"员工手册", "公司制度、差旅与假期"},
		{"产品文档", "需求说明、接口约定与版本记录"},
		{"技术规范", ""},
		{"客户案例", "行业解决方案与交付复盘"},
	}
	for _, spec := range specs {
		base, err := svc.CreateBase(ctx, spec.name, spec.desc)
		if err != nil {
			t.Fatalf("CreateBase(%s): %v", spec.name, err)
		}
		if _, err := svc.ImportText(ctx, base.ID, "示例.md", "# 示例\n\n这是一段用于占位的正文内容。"); err != nil {
			t.Fatalf("ImportText(%s): %v", spec.name, err)
		}
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	app.OpenKnowledgePage()

	tt := ui.NewTesterWith(app.View, 1440, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_grid.png"), tt.Image())
}

// TestKnowledgeChunksSnapshot 分块列表视图快照：验证序号徽标、token 数与卡片布局。
func TestKnowledgeChunksSnapshot(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "金三WMS", "仓储系统操作手册")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	var b strings.Builder
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&b, "## 1.%d 新增单据\n\n创建线下手工单时，单据类型下拉列表是空的。原因：已选工厂未关联物流单类型。解决方案：进入页面「基础数据-工厂管理-工厂物流单关系」，查询工厂是否已配置物流单关系。\n\n", i+1)
	}
	item, err := svc.ImportText(ctx, base.ID, "金三系统 QA.md", b.String())
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	app.OpenKnowledgeBase(base.ID)
	app.OpenKnowledgeChunks(item.ID)
	// 首块展开全文：快照同时覆盖折叠态与展开态的卡片布局。
	for _, tab := range app.SidePaneTabs {
		if data, ok := tab.Data.(*KnowledgeChunksTabData); ok && len(data.Chunks) > 0 {
			data.Expanded = map[string]bool{data.Chunks[0].ID: true}
		}
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_chunks.png"), tt.Image())
}

// TestKnowledgePlusMenuSnapshot 「+」菜单里的知识库分组：验证行样式与勾选态。
func TestKnowledgePlusMenuSnapshot(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	first, _ := svc.CreateBase(ctx, "员工手册", "")
	second, _ := svc.CreateBase(ctx, "产品文档", "")

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	app.ReloadKnowledgeBases()
	app.KnowledgePage.EnabledBaseIDs = []string{first.ID}
	app.KnowledgePage.KnowledgeMenuOpen = true
	app.PlusMenuOpen = true
	_ = second

	tt := ui.NewTesterWith(app.View, 900, 700, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_plusmenu2.png"), tt.Image())
}

// TestKnowledgeItemProgressSnapshot 条目行内进度：验证「转圈 + 嵌入中 N%」。
func TestKnowledgeItemProgressSnapshot(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "金三WMS", "仓储系统操作手册")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "金三系统 QA.md", "# 单据\n\n创建线下手工单时，单据类型下拉列表是空的。")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	app.OpenKnowledgeBase(base.ID)
	// 模拟嵌入进行中：40% 且正在重新索引。
	app.KnowledgePage.ItemProgress = map[string]int{item.ID: 40}
	app.KnowledgePage.ReindexingItemID = item.ID

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_progress.png"), tt.Image())
}

// TestKnowledgeLightThemeSnapshots 浅色主题下的列表页与详情页快照。
// 深色主题看不出边框对比度问题，两套主题都要有基线。
func TestKnowledgeLightThemeSnapshots(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "金三WMS", "仓储系统操作手册、单据流程与常见问题")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	for _, doc := range []struct{ title, content string }{
		{"金三系统 QA.md", "# 单据\n\n创建线下手工单时，单据类型下拉列表是空的。原因：已选工厂未关联物流单类型。"},
		{"出库流程.md", "# 出库\n\n要撤单需要把出入库单都回退到已接单状态。"},
		{"入库规范.md", "# 入库\n\n入库单有完成单据需要先反冲再回退。"},
	} {
		if _, err := svc.ImportText(ctx, base.ID, doc.title, doc.content); err != nil {
			t.Fatalf("ImportText(%s): %v", doc.title, err)
		}
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc

	app.OpenKnowledgePage()
	list := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: false})
	list.Frame()
	time.Sleep(30 * time.Millisecond)
	list.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_light_list.png"), list.Image())

	app.OpenKnowledgeBase(base.ID)
	detail := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: false})
	detail.Frame()
	time.Sleep(30 * time.Millisecond)
	detail.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_light_detail.png"), detail.Image())
}
