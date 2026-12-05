package loop

import (
	"context"
	"encoding/base64"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// fakeImageClient 同时实现 ModelClient 与 ImageGenerator；Chat 被调用即视为
// 路由错误（纯图片模型不应走对话路径）。
type fakeImageClient struct {
	chatCalled bool
	prompt     string
}

func (f *fakeImageClient) Chat(_ context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	f.chatCalled = true
	return &ModelStepResponse{Text: "chat"}, nil
}

func (f *fakeImageClient) GenerateImages(_ context.Context, prompt string) ([]types.ContentBlock, error) {
	f.prompt = prompt
	payload := base64.StdEncoding.EncodeToString([]byte("generated-image"))
	return []types.ContentBlock{{
		Type:      types.BlockImage,
		MediaType: "image/png",
		DataURL:   "data:image/png;base64," + payload,
		Name:      "cat.png",
	}}, nil
}

// TestTurnLoop_ImageOnlyModelUsesImageEndpoint 验证实现 ImageGenerator 的客户端
// 会让 TurnLoop 走独立图片端点：不调用 Chat、不进入工具循环，产出的图片挂到
// assistant 消息的 Artifacts 上。
func TestTurnLoop_ImageOnlyModelUsesImageEndpoint(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	client := &fakeImageClient{}
	l := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{MaxSteps: 3})
	history, err := l.ExecuteTurn(context.Background(), "画只猫", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	if client.chatCalled {
		t.Fatal("纯图片模型不应调用 Chat")
	}
	if client.prompt != "画只猫" {
		t.Errorf("prompt = %q", client.prompt)
	}
	last := history[len(history)-1]
	if last.Role != types.RoleAssistant {
		t.Fatalf("last = %+v", last)
	}
	if last.Content.Text != "" {
		t.Errorf("图片不应写入正文: %q", last.Content.Text)
	}
	if len(last.Artifacts) != 1 || last.Artifacts[0].Kind != "image" {
		t.Fatalf("artifacts = %+v", last.Artifacts)
	}
}
