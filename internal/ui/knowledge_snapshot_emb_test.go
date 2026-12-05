package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/knowledge"
)

// TestKnowledgePageEmbeddingSnapshot 导出「混合检索」状态下的条目页快照。
func TestKnowledgePageEmbeddingSnapshot(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	svc.SetEmbedder(newHashEmbedderForUI())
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
	app.OpenKnowledgeBase(base.ID)
	app.KnowledgePage.Query = "住宿费标准"
	app.SearchKnowledge()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_knowledge_hybrid.png"), tt.Image())
}

// hashEmbedderForUI 是 UI 快照用的确定性嵌入器，避免测试联网。
type hashEmbedderForUI struct{}

func newHashEmbedderForUI() *hashEmbedderForUI { return &hashEmbedderForUI{} }

func (hashEmbedderForUI) ModelID() string { return "demo-embed-16" }
func (hashEmbedderForUI) Dims() int       { return 16 }

func (hashEmbedderForUI) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		vec := make([]float32, 16)
		for _, r := range text {
			vec[int(r)%16] += 1
		}
		out[i] = vec
	}
	return out, nil
}
