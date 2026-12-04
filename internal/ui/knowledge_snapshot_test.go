package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/knowledge"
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
