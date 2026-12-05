package recall

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

func TestHeuristicSelector(t *testing.T) {
	manifest := []store.MemoryManifestItem{
		{
			Filename:    "prefer-pure-go.md",
			Name:        "prefer-pure-go",
			Description: "使用纯 Go 与 CGO_ENABLED=0 编译",
			Type:        store.TypeFeedback,
		},
		{
			Filename:    "project-database.md",
			Name:        "project-database",
			Description: "采用 SQLite 与 BadgerDB 本地存储",
			Type:        store.TypeProject,
		},
	}

	sel := NewHeuristicSelector()
	ctx := context.Background()

	// 1. 匹配纯 Go
	res, err := sel.Select(ctx, "编译模式是怎样的？需要 pure go 吗？", manifest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) == 0 || res[0] != "prefer-pure-go.md" {
		t.Fatalf("expected prefer-pure-go.md, got %v", res)
	}

	// 2. 匹配数据库
	res, err = sel.Select(ctx, "我们使用了什么 database？", manifest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) == 0 || res[0] != "project-database.md" {
		t.Fatalf("expected project-database.md, got %v", res)
	}
}

type mockEchoModel struct {
	reply       string
	sawTurnSink bool
}

func (m *mockEchoModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	if types.TurnSinkFrom(ctx) != nil {
		m.sawTurnSink = true
	}
	return &loop.ModelStepResponse{Text: m.reply}, nil
}

func TestModelSelector(t *testing.T) {
	manifest := []store.MemoryManifestItem{
		{Filename: "doc1.md", Name: "doc1"},
		{Filename: "doc2.md", Name: "doc2"},
	}

	mockM := &mockEchoModel{reply: `["doc2.md"]`}
	sel := NewModelSelector(mockM)

	res, err := sel.Select(context.Background(), "query doc", manifest)
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if len(res) != 1 || res[0] != "doc2.md" {
		t.Fatalf("expected [doc2.md], got %v", res)
	}
}

func TestModelSelector_StripsTurnSink(t *testing.T) {
	manifest := []store.MemoryManifestItem{
		{Filename: "doc1.md", Name: "doc1"},
	}
	mockM := &mockEchoModel{reply: `["doc1.md"]`}
	sel := NewModelSelector(mockM)

	ctx := types.WithTurnSink(context.Background(), &types.SeqSink{})
	res, err := sel.Select(ctx, "query doc", manifest)
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if len(res) != 1 || res[0] != "doc1.md" {
		t.Fatalf("expected [doc1.md], got %v", res)
	}
	if mockM.sawTurnSink {
		t.Fatal("ModelSelector leaked parent TurnSink into Chat ctx")
	}
}
