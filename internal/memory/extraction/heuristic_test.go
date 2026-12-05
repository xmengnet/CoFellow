package extraction

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

func TestHeuristicExtractor(t *testing.T) {
	ext := NewHeuristicExtractor()
	transcript := "[user]: 请记住以后都使用纯 Go 编写工具\n[assistant]: 好的，已记录。"

	entries, err := ext.Extract(context.Background(), transcript, nil)
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("expected extracted entries, got 0")
	}
	if entries[0].Type != store.TypeFeedback {
		t.Errorf("expected feedback type, got %s", entries[0].Type)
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

func TestModelExtractor(t *testing.T) {
	mockM := &mockEchoModel{
		reply: `[{"name":"rule-go","title":"Go Rule","description":"Always use Go","type":"feedback","content":"Rule content"}]`,
	}
	ext := NewModelExtractor(mockM)

	entries, err := ext.Extract(context.Background(), "some transcript", nil)
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "rule-go" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestModelExtractor_StripsTurnSink(t *testing.T) {
	mockM := &mockEchoModel{
		reply: `[{"name":"rule-go","title":"Go Rule","description":"Always use Go","type":"feedback","content":"Rule content"}]`,
	}
	ext := NewModelExtractor(mockM)

	ctx := types.WithTurnSink(context.Background(), &types.SeqSink{})
	entries, err := ext.Extract(ctx, "some transcript", nil)
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "rule-go" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	if mockM.sawTurnSink {
		t.Fatal("ModelExtractor leaked parent TurnSink into Chat ctx")
	}
}
